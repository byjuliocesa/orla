package channel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	waStore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	waEvents "go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
	_ "modernc.org/sqlite"

	"github.com/byjuliocesa/orla/internal/events"
)

// WhatsAppConfig is what the owner sets: who may talk to the agent, and which session hears it.
type WhatsAppConfig struct {
	// Owner is the owner's phone number, digits with the country code. Only the owner's
	// messages become runs, and only the owner gets messages.
	Owner string `json:"owner"`
	// Session is the Orla session the owner's messages are sent to.
	Session string `json:"session"`
}

// WhatsAppStatus is what the client shows.
type WhatsAppStatus struct {
	WhatsAppConfig
	Connected bool `json:"connected"`
	// Phone is the agent's own number, once paired.
	Phone string `json:"phone,omitempty"`
	// Note says what went wrong last, if anything did.
	Note string `json:"note,omitempty"`
}

// ErrNotPaired is returned when the agent's number is not linked yet.
var ErrNotPaired = errors.New("WhatsApp is not connected; pair the agent's number first")

// ErrNoOwner is returned when there is nobody to send to.
var ErrNoOwner = errors.New("set the owner's number first")

// WhatsApp links a number of the agent's own as a WhatsApp Web device (whatsmeow) and carries
// messages between it and the owner: what the owner writes runs in a session, and its answer,
// or anything an automation sends, goes back to the owner. Messages from anyone else are left
// alone.
type WhatsApp struct {
	// DBPath is the SQLite file that keeps the device's keys. Nothing else reads it.
	DBPath string
	// Load and Save keep the config.
	Load func(ctx context.Context) (WhatsAppConfig, error)
	Save func(ctx context.Context, c WhatsAppConfig) error
	// Start runs a prompt in a session and returns the run's id; busy when one is running.
	Start func(ctx context.Context, session, prompt string) (string, error)
	Busy  error
	Bus   *events.Bus
	Log   *slog.Logger

	mu        sync.Mutex
	container *sqlstore.Container
	client    *whatsmeow.Client
	note      string
}

// Open loads the stored device and connects it, if one is paired.
func (w *WhatsApp) Open(ctx context.Context) error {
	db, err := sql.Open("sqlite", "file:"+w.DBPath+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	w.container = sqlstore.NewWithDB(db, "sqlite3", waLog.Noop)
	if err := w.container.Upgrade(ctx); err != nil {
		return fmt.Errorf("whatsapp store: %w", err)
	}
	device, err := w.container.GetFirstDevice(ctx)
	if err != nil {
		return err
	}
	if device.ID == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.client = w.newClient(device)
	return w.client.Connect()
}

func (w *WhatsApp) newClient(device *waStore.Device) *whatsmeow.Client {
	c := whatsmeow.NewClient(device, waLog.Noop)
	c.AddEventHandler(func(raw any) {
		switch e := raw.(type) {
		case *waEvents.Connected:
			w.setNote("")
		case *waEvents.LoggedOut:
			w.setNote("the phone unlinked this device; pair again")
		case *waEvents.TemporaryBan:
			w.setNote("WhatsApp suspended the number for a while")
		case *waEvents.ClientOutdated:
			w.setNote("WhatsApp refused this version of the connector; update Orla")
		case *waEvents.Message:
			if text, ok := w.fromOwner(e); ok {
				go w.answer(context.Background(), text)
			}
		}
	})
	return c
}

func (w *WhatsApp) setNote(s string) {
	w.mu.Lock()
	w.note = s
	w.mu.Unlock()
}

// Status reports the link and the config.
func (w *WhatsApp) Status(ctx context.Context) WhatsAppStatus {
	cfg, _ := w.Load(ctx)
	w.mu.Lock()
	defer w.mu.Unlock()
	st := WhatsAppStatus{WhatsAppConfig: cfg, Note: w.note}
	if w.client != nil && w.client.Store.ID != nil {
		st.Phone = w.client.Store.ID.User
		st.Connected = w.client.IsConnected() && w.client.IsLoggedIn()
	}
	return st
}

// Pair links the agent's number by code: the phone, in Linked devices › Link with phone number,
// types the code this returns.
func (w *WhatsApp) Pair(ctx context.Context, phone string) (string, error) {
	phone = digits(phone)
	if len(phone) < 10 {
		return "", errors.New("the number has the country code and area code, digits only")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.client != nil {
		w.client.Disconnect()
	}
	w.client = w.newClient(w.container.NewDevice())
	if err := w.client.Connect(); err != nil {
		return "", err
	}
	return w.client.PairPhone(ctx, phone, true, whatsmeow.PairClientChrome, "Chrome (Linux)")
}

// Logout unlinks the number from the phone and forgets the device here.
func (w *WhatsApp) Logout(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.client == nil {
		return nil
	}
	defer func() { w.client.Disconnect(); w.client = nil }()
	if w.client.Store.ID == nil {
		return nil
	}
	if err := w.client.Logout(ctx); err != nil {
		return w.container.DeleteDevice(ctx, w.client.Store)
	}
	return nil
}

// Send writes text to the owner.
func (w *WhatsApp) Send(ctx context.Context, text string) error {
	cfg, err := w.Load(ctx)
	if err != nil {
		return err
	}
	if digits(cfg.Owner) == "" {
		return ErrNoOwner
	}
	w.mu.Lock()
	c := w.client
	w.mu.Unlock()
	if c == nil || c.Store.ID == nil {
		return ErrNotPaired
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// Asked first: the server answers with the account's real address, which for a number
	// registered before a country added a digit is not the one people write down.
	found, err := c.IsOnWhatsApp(ctx, []string{"+" + digits(cfg.Owner)})
	if err != nil {
		return fmt.Errorf("looking the owner up: %w", err)
	}
	if len(found) == 0 || !found[0].IsIn {
		return errors.New("the owner's number is not on WhatsApp")
	}
	_, err = c.SendMessage(ctx, found[0].JID, &waE2E.Message{Conversation: proto.String(clip(text))})
	return err
}

// fromOwner keeps the owner's own direct text messages.
func (w *WhatsApp) fromOwner(e *waEvents.Message) (string, bool) {
	info := e.Info
	if info.IsFromMe || info.IsGroup || e.Message == nil {
		return "", false
	}
	cfg, err := w.Load(context.Background())
	if err != nil || digits(cfg.Owner) == "" {
		return "", false
	}
	phone := ""
	switch {
	case info.Sender.Server == types.DefaultUserServer:
		phone = info.Sender.User
	case info.SenderAlt.Server == types.DefaultUserServer:
		phone = info.SenderAlt.User
	}
	if !SamePhone(phone, cfg.Owner) {
		w.Log.Info("whatsapp message from someone other than the owner, left alone")
		return "", false
	}
	text := e.Message.GetConversation()
	if x := e.Message.GetExtendedTextMessage(); x != nil {
		text = x.GetText()
	}
	text = strings.TrimSpace(text)
	return text, text != ""
}

// answer runs the owner's message in the configured session and sends its answer back. A busy
// session is tried again until it is free.
func (w *WhatsApp) answer(ctx context.Context, text string) {
	cfg, err := w.Load(ctx)
	if err != nil || cfg.Session == "" {
		_ = w.Send(ctx, "Orla has no session set for WhatsApp messages yet.")
		return
	}
	prompt := "[WhatsApp, from the owner] " + text
	var run string
	told := false
	for deadline := time.Now().Add(time.Hour); ; {
		run, err = w.Start(ctx, cfg.Session, prompt)
		if err == nil {
			break
		}
		if !errors.Is(err, w.Busy) || time.Now().After(deadline) {
			_ = w.Send(ctx, "Could not start: "+err.Error())
			return
		}
		if !told {
			told = true
			_ = w.Send(ctx, "Got it. I am finishing something else in this session; yours goes next.")
		}
		time.Sleep(15 * time.Second)
	}
	reply := w.awaitSummary(ctx, cfg.Session, run)
	if reply == "" {
		reply = "Done, with nothing to say."
	}
	if err := w.Send(ctx, reply); err != nil {
		w.Log.Warn("whatsapp reply", "err", err)
	}
}

func (w *WhatsApp) awaitSummary(ctx context.Context, session, run string) string {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Hour)
	defer cancel()
	for e := range w.Bus.Subscribe(ctx, session, 0) {
		if e.Run != run || e.Type != events.RunFinished {
			continue
		}
		var d struct{ Status, Summary string }
		_ = json.Unmarshal(e.Data, &d)
		if d.Summary == "" && d.Status != "done" {
			return "The run ended: " + d.Status
		}
		return d.Summary
	}
	return ""
}

var nonDigit = regexp.MustCompile(`\D`)

func digits(s string) string { return nonDigit.ReplaceAllString(s, "") }

// SamePhone says whether two numbers are the same Brazilian or foreign number, with or without
// the country code 55 and the mobile 9 after the area code, which older WhatsApp accounts lack.
func SamePhone(a, b string) bool {
	na, nb := local(digits(a)), local(digits(b))
	return na != "" && na == nb
}

func local(d string) string {
	d = strings.TrimPrefix(d, "55")
	if len(d) == 11 && d[2] == '9' {
		d = d[:2] + d[3:]
	}
	return d
}

// clip keeps a message under WhatsApp's practical length.
func clip(s string) string {
	const max = 3800
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}
