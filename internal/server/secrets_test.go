package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/byjuliocesa/orla/internal/events"
	"github.com/byjuliocesa/orla/internal/library"
	"github.com/byjuliocesa/orla/internal/session"
	"github.com/byjuliocesa/orla/internal/store"
)

func TestSecretsOverTheAPI(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(ctx, filepath.Join(dir, "orla.db"))
	if err != nil {
		t.Fatal(err)
	}
	bus := events.NewBus(st)
	sessions := session.NewService(log, st, bus, map[string]session.Runner{"claude": fakeClaude(t)})
	shelf := &library.Manager{Root: filepath.Join(dir, "library"), Home: filepath.Join(dir, "home"), Settings: filepath.Join(dir, "library.json"), Keys: filepath.Join(dir, "ssh"), Log: log}
	if _, err := shelf.GenerateKey(ctx); err != nil {
		t.Skip("ssh-keygen:", err)
	}
	srv := httptest.NewServer(New(Deps{Log: log, Token: testToken, Store: st, Bus: bus, Sessions: sessions, Shelf: shelf}))
	t.Cleanup(func() { srv.Close(); sessions.Close(); st.Close() })

	put := func(name, value string) (int, string) {
		res := request(t, srv, "PUT", "/v1/secrets/"+name, testToken, map[string]string{"value": value})
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	for _, c := range []struct {
		name, value string
		code        int
	}{{"github-token", "made-up-value", 422}, {"GITHUB_TOKEN", "", 422}, {"GITHUB_TOKEN", "made-up-value", 200}, {"GITHUB_TOKEN", "", 200}} {
		code, body := put(c.name, c.value)
		if code != c.code || strings.Contains(body, "made-up-value") {
			t.Fatalf("PUT %s = %d, want %d: %s", c.name, code, c.code, body)
		}
	}

	var x store.Session
	res := request(t, srv, "POST", "/v1/sessions", testToken, map[string]string{"cwd": dir})
	_ = json.NewDecoder(res.Body).Decode(&x)
	if x.Secrets == nil || len(x.Secrets) != 0 {
		t.Fatalf("a new session receives %v", x.Secrets)
	}
	if res := request(t, srv, "PATCH", "/v1/sessions/"+x.ID, testToken, map[string]any{"secrets": []string{"no good"}}); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("a bad name = %d", res.StatusCode)
	}
	res = request(t, srv, "PATCH", "/v1/sessions/"+x.ID, testToken, map[string]any{"secrets": []string{"GITHUB_TOKEN"}})
	_ = json.NewDecoder(res.Body).Decode(&x)
	if !slices.Equal(x.Secrets, []string{"GITHUB_TOKEN"}) {
		t.Fatalf("after turning on: %v", x.Secrets)
	}

	// Deleting turns it off where it was on: one saved later under its name starts off.
	if res := request(t, srv, "DELETE", "/v1/secrets/GITHUB_TOKEN", testToken, nil); res.StatusCode != http.StatusOK {
		t.Fatalf("delete = %d", res.StatusCode)
	}
	if x, err = st.Session(ctx, x.ID); err != nil || len(x.Secrets) != 0 {
		t.Fatalf("after deleting: %v %v", x.Secrets, err)
	}
}
