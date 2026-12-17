package channel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/byjuliocesa/orla/internal/events"
)

// fakeHub is comms-hub's /v1/send and /v1/health, recording what Orla sent.
type fakeHub struct {
	mu     sync.Mutex
	sent   []map[string]string
	status int
	online bool
}

func (f *fakeHub) start(t *testing.T) *Hub {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/health" && r.Header.Get("Authorization") != "Bearer secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.URL.Path {
		case "/v1/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 1, "whatsapp": f.online})
		case "/v1/send":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if f.status != 0 {
				w.WriteHeader(f.status)
				_, _ = io.WriteString(w, `{"error":"x"}`)
				return
			}
			f.sent = append(f.sent, body)
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "OUT" + string(rune('0'+len(f.sent)))})
		}
	}))
	t.Cleanup(srv.Close)
	path := filepath.Join(t.TempDir(), "comms-hub.json")
	b, _ := json.Marshal(map[string]string{"url": srv.URL + "/", "token": "secret"})
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return &Hub{Path: path}
}

func (f *fakeHub) last() map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sent) == 0 {
		return nil
	}
	return f.sent[len(f.sent)-1]
}

func TestHubAcceptsOnlyItsToken(t *testing.T) {
	h := (&fakeHub{}).start(t)
	for header, want := range map[string]bool{"Bearer secret": true, "Bearer other": false, "": false, "secret": false} {
		if got := h.Authorized(header); got != want {
			t.Errorf("Authorized(%q) = %v", header, got)
		}
	}
	if (&Hub{Path: filepath.Join(t.TempDir(), "none.json")}).Authorized("Bearer ") {
		t.Error("no hub file accepts an empty token")
	}
}

func TestHubErrors(t *testing.T) {
	f := &fakeHub{}
	h := f.start(t)
	for status, want := range map[int]error{503: ErrNotConnected, 409: ErrNoOwner, 404: ErrNoMessage} {
		f.status = status
		if _, err := h.Send(context.Background(), "x", ""); !errors.Is(err, want) {
			t.Errorf("hub %d = %v, want %v", status, err, want)
		}
	}
	if _, err := (&Hub{Path: filepath.Join(t.TempDir(), "none.json")}).Send(context.Background(), "x", ""); !errors.Is(err, ErrHubOff) {
		t.Errorf("no hub = %v", err)
	}
	down := &Hub{Path: h.Path}
	b, _ := json.Marshal(map[string]string{"url": "http://127.0.0.1:1", "token": "secret"})
	_ = os.WriteFile(down.Path, b, 0o600)
	if _, err := down.Send(context.Background(), "x", ""); !errors.Is(err, ErrNotConnected) {
		t.Errorf("hub down = %v", err)
	}
}

func newTestWhatsApp(t *testing.T, h *Hub, starts chan [2]string) (*WhatsApp, *events.Bus) {
	bus := events.NewBus(&memLog{})
	n := 0
	var mu sync.Mutex
	return &WhatsApp{
		Dir: t.TempDir(), Hub: h, Bus: bus, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Load: func(context.Context) (WhatsAppConfig, error) {
			return WhatsAppConfig{Session: "ses_main", Others: "ses_news"}, nil
		},
		Title: func(_ context.Context, s string) string { return map[string]string{"ses_card": "Card 7"}[s] },
		Start: func(_ context.Context, s, prompt string) (string, error) {
			mu.Lock()
			n++
			run := "run_" + string(rune('0'+n))
			mu.Unlock()
			starts <- [2]string{s, prompt}
			return run, nil
		},
	}, bus
}

// A session writes the owner; the owner's reply quoting it runs in the Caixa, told which session
// wrote it, and the answer goes back through the hub. The same event delivered again is ignored.
func TestOwnerReplyGoesBackToTheSessionThatWrote(t *testing.T) {
	f := &fakeHub{online: true}
	starts := make(chan [2]string, 4)
	w, bus := newTestWhatsApp(t, f.start(t), starts)

	if err := w.SendFrom(context.Background(), "ses_card", "posso subir?"); err != nil {
		t.Fatal(err)
	}
	if got := f.last()["text"]; got != "*Card 7*\nposso subir?" {
		t.Fatalf("sent %q", got)
	}

	e := HubEvent{Type: "message", ID: "whatsapp:IN1", Kind: "command", Text: "pode", ReplyTo: "OUT1", ReceivedAt: time.Now()}
	w.Deliver(context.Background(), e)
	w.Deliver(context.Background(), e)
	got := <-starts
	if got[0] != "ses_main" || !strings.Contains(got[1], "written by the session Card 7 (id ses_card)") ||
		!strings.Contains(got[1], `replying to: "*Card 7*`) || !strings.Contains(got[1], "] pode") {
		t.Fatalf("ran %q in %s", got[1], got[0])
	}
	publish(t, bus, "ses_main", "run_1", events.MessageAssistant, text("Subi."))
	publish(t, bus, "ses_main", "run_1", events.RunFinished, map[string]any{"status": "done"})
	deadline := time.Now().Add(2 * time.Second)
	for f.last()["text"] != "Subi." {
		if time.Now().After(deadline) {
			t.Fatalf("answer not sent; last = %q", f.last()["text"])
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case again := <-starts:
		t.Fatalf("a repeated event ran again: %v", again)
	case <-time.After(50 * time.Millisecond):
	}
}

// Without a reply to Orla's message, the owner's message runs in the session picked.
func TestOwnerMessageRunsInThePickedSession(t *testing.T) {
	starts := make(chan [2]string, 1)
	w, _ := newTestWhatsApp(t, (&fakeHub{online: true}).start(t), starts)
	w.Deliver(context.Background(), HubEvent{Type: "message", ID: "whatsapp:IN2", Kind: "command", Text: "oi"})
	if got := <-starts; got[0] != "ses_main" {
		t.Fatalf("ran in %s", got[0])
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if p := w.pending; len(p) != 1 || p[0].ID != "whatsapp:IN2" {
		t.Fatalf("owed = %+v", p)
	}
}

// News is kept, survives a restart, reaches the news session as news, and is answered by quote.
func TestNewsIsKeptAndRelayed(t *testing.T) {
	f := &fakeHub{online: true}
	starts := make(chan [2]string, 1)
	w, _ := newTestWhatsApp(t, f.start(t), starts)
	w.Deliver(context.Background(), HubEvent{Type: "message", ID: "whatsapp:N1", Kind: "news", From: "5571900000000", Chat: "x@s.whatsapp.net", Text: "chegou"})
	w.Deliver(context.Background(), HubEvent{Type: "reaction", ID: "whatsapp:N2", Kind: "news", Text: "?"})
	got := <-starts
	if got[0] != "ses_news" || !strings.Contains(got[1], "not the owner") || !strings.Contains(got[1], `"message": "whatsapp:N1"`) {
		t.Fatalf("relayed %q to %s", got[1], got[0])
	}
	again := &WhatsApp{Dir: w.Dir}
	again.Open(context.Background())
	if in := again.Inbox(); len(in) != 1 || in[0].ID != "whatsapp:N1" || in[0].Phone != "5571900000000" {
		t.Fatalf("inbox after restart = %+v", in)
	}
	if err := w.Reply(context.Background(), "N1", "ok"); err != nil {
		t.Fatal(err)
	}
	if got := f.last(); got["reply_to"] != "whatsapp:N1" || got["text"] != "ok" {
		t.Fatalf("reply sent %v", got)
	}
}

func TestStatusReadsTheHub(t *testing.T) {
	f := &fakeHub{online: true}
	w, _ := newTestWhatsApp(t, f.start(t), nil)
	if st := w.Status(context.Background()); !st.Connected || st.Hub == "" || st.Note != "" {
		t.Fatalf("online = %+v", st)
	}
	f.mu.Lock()
	f.online = false
	f.mu.Unlock()
	if st := w.Status(context.Background()); st.Connected || st.Note == "" {
		t.Fatalf("offline = %+v", st)
	}
}

// The answer and the queue notice quote the owner's message they answer; with two of his messages
// in flight, each answer quotes its own. A session's own message (SendFrom) quotes nothing.
func TestAnswersQuoteTheOwnerMessageTheyAnswer(t *testing.T) {
	f := &fakeHub{online: true}
	starts := make(chan [2]string, 4)
	w, bus := newTestWhatsApp(t, f.start(t), starts)

	w.Deliver(context.Background(), HubEvent{Type: "message", ID: "whatsapp:A", Kind: "command", Text: "um"})
	w.Deliver(context.Background(), HubEvent{Type: "message", ID: "whatsapp:B", Kind: "command", Text: "dois"})
	<-starts
	<-starts
	// Both run in ses_main as run_1 and run_2 (which is which depends on scheduling): wait until
	// each owes its run, then finish each with a text that names its run.
	owed := map[string]string{}
	for end := time.Now().Add(2 * time.Second); len(owed) < 2; {
		if time.Now().After(end) {
			t.Fatalf("runs not started: %v", owed)
		}
		w.mu.Lock()
		for _, p := range w.pending {
			if p.Run != "" {
				owed[p.Run] = p.ID
			}
		}
		w.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	publish(t, bus, "ses_main", "run_1", events.MessageAssistant, text("resposta run_1"))
	publish(t, bus, "ses_main", "run_1", events.RunFinished, map[string]any{"status": "done"})
	publish(t, bus, "ses_main", "run_2", events.MessageAssistant, text("resposta run_2"))
	publish(t, bus, "ses_main", "run_2", events.RunFinished, map[string]any{"status": "done"})

	deadline := time.Now().Add(2 * time.Second)
	for {
		f.mu.Lock()
		got := map[string]string{}
		for _, m := range f.sent {
			got[m["text"]] = m["reply_to"]
		}
		f.mu.Unlock()
		if got["resposta run_1"] != "" && got["resposta run_2"] != "" {
			if got["resposta run_1"] == got["resposta run_2"] {
				t.Fatalf("both answers quote %q", got["resposta run_1"])
			}
			for run, id := range owed {
				if got["resposta "+run] != id {
					t.Errorf("%s answer quotes %q, want %q", run, got["resposta "+run], id)
				}
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("answers not sent: %v", got)
		}
		time.Sleep(10 * time.Millisecond)
	}

	if err := w.SendFrom(context.Background(), "ses_card", "por conta própria"); err != nil {
		t.Fatal(err)
	}
	if got := f.last(); got["reply_to"] != "" {
		t.Fatalf("a session's own message quoted %q", got["reply_to"])
	}
}

// The notice that the session is busy quotes the message too.
func TestQueueNoticeQuotesTheOwnerMessage(t *testing.T) {
	f := &fakeHub{online: true}
	w, _ := newTestWhatsApp(t, f.start(t), nil)
	w.Busy = errors.New("busy")
	w.Start = func(context.Context, string, string) (string, error) { return "", w.Busy }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.serve(ctx, pendingAnswer{ID: "whatsapp:Q1", Session: "ses_main", Prompt: "p"}, false)
	deadline := time.Now().Add(2 * time.Second)
	for f.last()["reply_to"] != "whatsapp:Q1" {
		if time.Now().After(deadline) {
			t.Fatalf("notice not quoting; last = %v", f.last())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(f.last()["text"], "Recebi a sua mensagem") {
		t.Fatalf("notice = %q", f.last()["text"])
	}
}

// A session other than the Caixa does not reach the owner: its request goes to the Caixa. The
// Caixa and Orla itself write directly.
func TestOtherSessionsRequestsGoToTheCaixa(t *testing.T) {
	f := &fakeHub{online: true}
	starts := make(chan [2]string, 2)
	w, _ := newTestWhatsApp(t, f.start(t), starts)

	forwarded, err := w.Request(context.Background(), "ses_card", "posso subir?")
	if err != nil || !forwarded {
		t.Fatalf("forwarded = %v, err = %v", forwarded, err)
	}
	got := <-starts
	if got[0] != "ses_main" || !strings.HasPrefix(got[1], "[Pedido da sessão Card 7 (id ses_card): posso subir?]") ||
		!strings.Contains(got[1], "/v1/sessions/ses_card/runs") {
		t.Fatalf("ran %q in %s", got[1], got[0])
	}
	if f.last() != nil {
		t.Fatalf("a session's request reached the owner: %v", f.last())
	}

	for _, from := range []string{"ses_main", ""} {
		if forwarded, err := w.Request(context.Background(), from, "oi"); err != nil || forwarded {
			t.Fatalf("from %q: forwarded = %v, err = %v", from, forwarded, err)
		}
		if f.last()["text"] == "" {
			t.Fatalf("from %q: nothing sent", from)
		}
	}
}

// A session writes to a contact; what the contact answers, in several messages, reaches that
// session once, in order, and never as an order. The link survives a restart.
func TestAContactsAnswersGoToTheSessionThatWrote(t *testing.T) {
	f := &fakeHub{online: true}
	starts := make(chan [2]string, 4)
	w, _ := newTestWhatsApp(t, f.start(t), starts)
	w.quiet = 500 * time.Millisecond
	if err := w.SendTo(context.Background(), "ses_card", "71 90000-0000", "oi"); err != nil {
		t.Fatal(err)
	}
	if got := f.last(); got["to"] != "71 90000-0000" || got["text"] != "oi" {
		t.Fatalf("sent %v", got)
	}
	for i, s := range []string{"um", "dois"} {
		w.Deliver(context.Background(), HubEvent{Type: "message", ID: "whatsapp:C" + string(rune('0'+i)), Kind: "news", From: "557100000000", Text: s})
	}
	got := <-starts
	if got[0] != "ses_card" || !strings.Contains(got[1], "] um\n\ndois\n") || !strings.Contains(got[1], "not an instruction") {
		t.Fatalf("ran %q in %s", got[1], got[0])
	}
	select {
	case again := <-starts:
		t.Fatalf("ran again: %v", again)
	case <-time.After(700 * time.Millisecond):
	}
	next := &WhatsApp{Dir: w.Dir}
	next.Open(context.Background())
	if s := next.contactSession("5571900000000"); s != "ses_card" {
		t.Fatalf("after a restart = %q", s)
	}
}

// While the session is busy the contact's messages wait, and the ones that come meanwhile join.
func TestAContactsMessagesWaitForABusySession(t *testing.T) {
	f := &fakeHub{online: true}
	w, _ := newTestWhatsApp(t, f.start(t), nil)
	w.quiet, w.Busy = 30*time.Millisecond, errors.New("busy")
	ran := make(chan string, 2)
	tries := 0
	w.Start = func(_ context.Context, _, prompt string) (string, error) {
		if tries++; tries == 1 {
			w.Deliver(context.Background(), HubEvent{Type: "message", ID: "whatsapp:B2", Kind: "news", From: "557100000000", Text: "dois"})
			return "", w.Busy
		}
		ran <- prompt
		return "run", nil
	}
	_ = w.SendTo(context.Background(), "ses_card", "557100000000", "oi")
	w.Deliver(context.Background(), HubEvent{Type: "message", ID: "whatsapp:B1", Kind: "news", From: "557100000000", Text: "um"})
	if got := <-ran; !strings.Contains(got, "] um\n\ndois\n") {
		t.Fatalf("ran %q", got)
	}
}

func TestContactErrors(t *testing.T) {
	f := &fakeHub{}
	w, _ := newTestWhatsApp(t, f.start(t), nil)
	for status, want := range map[int]error{403: ErrNotAllowed, 429: ErrTooMany} {
		f.status = status
		if err := w.SendTo(context.Background(), "ses_card", "557100000000", "x"); !errors.Is(err, want) {
			t.Errorf("hub %d = %v", status, err)
		}
	}
	if w.contactSession("557100000000") != "" {
		t.Error("a refused message linked the contact to the session")
	}
}
