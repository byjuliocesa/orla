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

// A session writes the owner; the owner's reply quoting it runs in that session, with the quote,
// and the answer goes back through the hub. The same event delivered again is ignored.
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
	if got[0] != "ses_card" || !strings.Contains(got[1], `replying to: "*Card 7*`) || !strings.Contains(got[1], "] pode") {
		t.Fatalf("ran %q in %s", got[1], got[0])
	}
	publish(t, bus, "ses_card", "run_1", events.MessageAssistant, text("Subi."))
	publish(t, bus, "ses_card", "run_1", events.RunFinished, map[string]any{"status": "done"})
	deadline := time.Now().Add(2 * time.Second)
	for f.last()["text"] != "*Card 7*\nSubi." {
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
