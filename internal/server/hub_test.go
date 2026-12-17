package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/byjuliocesa/orla/internal/automation"
	"github.com/byjuliocesa/orla/internal/channel"
	"github.com/byjuliocesa/orla/internal/events"
	"github.com/byjuliocesa/orla/internal/store"
)

// comms-hub delivers with its own token: Orla's does not open that door, and nothing else does.
func TestHubEventsTakeOnlyTheHubToken(t *testing.T) {
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "orla.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	creds := filepath.Join(t.TempDir(), "comms-hub.json")
	b, _ := json.Marshal(map[string]string{"url": "http://127.0.0.1:1", "token": "hub-secret"})
	if err := os.WriteFile(creds, b, 0o600); err != nil {
		t.Fatal(err)
	}
	wa := &channel.WhatsApp{
		Dir: t.TempDir(), Hub: &channel.Hub{Path: creds}, Bus: events.NewBus(st),
		Load: func(context.Context) (channel.WhatsAppConfig, error) { return channel.WhatsAppConfig{}, nil },
	}
	automations := &automation.Manager{Token: testToken}
	srv := httptest.NewServer(New(Deps{
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Token: testToken, Store: st, Bus: events.NewBus(st),
		Automations: automations, WhatsApp: wa,
	}))
	t.Cleanup(func() { srv.Close(); automations.Close() })

	unknown := map[string]any{"version": 1, "type": "presence", "id": "whatsapp:X"}
	for token, want := range map[string]int{"": 401, "wrong": 401, testToken: 401, "hub-secret": 200} {
		if res := request(t, srv, "POST", "/v1/hub/events", token, unknown); res.StatusCode != want {
			t.Errorf("token %q = %d, want %d", token, res.StatusCode, want)
		}
	}
	if res := request(t, srv, "POST", "/v1/whatsapp/send", testToken, map[string]string{"to": "5571900000000", "text": "x"}); res.StatusCode != http.StatusConflict {
		t.Errorf("send to a contact with the hub down = %d", res.StatusCode)
	}
	if res := request(t, srv, "POST", "/v1/whatsapp/earlier", testToken, map[string]string{"message": "x"}); res.StatusCode != http.StatusNotImplemented {
		t.Errorf("earlier = %d", res.StatusCode)
	}
	if res := request(t, srv, "POST", "/v1/whatsapp/send", testToken, map[string]string{"text": "x"}); res.StatusCode != http.StatusConflict {
		t.Errorf("send with the hub down = %d", res.StatusCode)
	}
}
