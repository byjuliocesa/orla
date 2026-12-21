package cli

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

const listed = `{"type":"system","subtype":"hook_started"}
` +
	`{"type":"control_response","response":{"subtype":"success","request_id":"models","response":{"claude_code_version":"2.1.354","models":[` +
	`{"value":"default","resolvedModel":"claude-opus-9-1","displayName":"Default (recommended)"},` +
	`{"value":"opus","resolvedModel":"claude-opus-9-1","displayName":"Opus 9.1"},` +
	`{"value":"sonnet[1m]","resolvedModel":"claude-sonnet-9[1m]","displayName":"Sonnet 9 (1M context)"},` +
	`{"value":"claude-opus-9-1","resolvedModel":"claude-opus-9-1","displayName":"Opus 9.1"},` +
	`{"value":"claude-opus-9","resolvedModel":"claude-opus-9","displayName":"Opus 9"}]}}}
`

func TestParseModels(t *testing.T) {
	m, err := parseModels(listed)
	if err != nil {
		t.Fatal(err)
	}
	if m.CLI != "2.1.354" || len(m.Families) != 2 || m.Families[0] != (Model{"opus", "Opus 9.1", "claude-opus-9-1"}) || m.Families[1].ID != "sonnet[1m]" {
		t.Fatalf("families = %+v", m)
	}
	// The version a family runs can be pinned too, and is listed once.
	if len(m.Versions) != 3 || m.Versions[0].ID != "claude-opus-9-1" || m.Versions[2].Name != "Opus 9" {
		t.Fatalf("versions = %+v", m.Versions)
	}
	for _, bad := range []string{"", "not json\n", `{"type":"control_response","response":{"subtype":"error","error":"no"}}`, `{"type":"control_response","response":{"response":{"models":[]}}}`} {
		if _, err := parseModels(bad); err == nil {
			t.Errorf("parseModels(%q) gave no error", bad)
		}
	}
}

func TestModelsAsksTheCLI(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "answer"), []byte(listed), 0o600)
	exe := filepath.Join(dir, "claude")
	os.WriteFile(exe, []byte("#!/bin/sh\ngrep -q '\"subtype\":\"initialize\"' && cat "+dir+"/answer\n"), 0o700)
	m, err := Claude{Path: exe}.Models(t.Context())
	if err != nil || len(m.Versions) != 3 {
		t.Fatalf("Models = %+v, %v", m, err)
	}
	if _, err := (Claude{Path: filepath.Join(dir, "missing")}).Models(t.Context()); err == nil {
		t.Fatal("a missing CLI gave a list")
	}
}

func TestModelListFallsBackAndRecovers(t *testing.T) {
	var asked atomic.Int32
	var broken atomic.Bool
	broken.Store(true)
	exe := filepath.Join(t.TempDir(), "claude")
	os.WriteFile(exe, []byte("one"), 0o700)
	l := &ModelList{
		Exe:    func() string { return exe },
		Latest: func(context.Context) (string, error) { return "2.1.400", nil },
		Ask: func(context.Context) (Models, error) {
			asked.Add(1)
			if broken.Load() {
				return Models{}, errors.New("signed out")
			}
			return Models{CLI: "2.1.354", Families: []Model{{"opus", "Opus 9.1", "claude-opus-9-1"}}}, nil
		},
	}
	if m := l.Get(t.Context(), false); !m.Reserve || len(m.Families) != 4 || m.Newer != "" {
		t.Fatalf("while it fails = %+v", m)
	}
	l.Get(t.Context(), false)
	if n := asked.Load(); n != 1 {
		t.Fatalf("asked %d times right after a failure", n)
	}
	broken.Store(false)
	if m := l.Get(t.Context(), true); m.Reserve || m.Families[0].Resolved != "claude-opus-9-1" || m.Newer != "2.1.400" {
		t.Fatalf("once it answers = %+v", m)
	}
	// What it said last stays when it stops answering.
	broken.Store(true)
	if m := l.Get(t.Context(), true); m.Reserve || m.Families[0].Name != "Opus 9.1" {
		t.Fatalf("after a later failure = %+v", m)
	}
	// Another executable is asked without being told to.
	broken.Store(false)
	l.Get(t.Context(), true)
	before := asked.Load()
	next := exe + "-next"
	os.WriteFile(next, []byte("two"), 0o700)
	os.Remove(exe)
	os.Symlink(next, exe)
	l.Get(t.Context(), false)
	if asked.Load() != before+1 {
		t.Fatal("an updated Claude Code was not asked")
	}
}

func TestLatestRelease(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			w.Write([]byte("2.1.354\n"))
		case "/stable":
			w.Write([]byte("<html>"))
		}
	}))
	defer srv.Close()
	old := releases
	releases = srv.URL + "/"
	defer func() { releases = old }()
	if v, err := LatestRelease(t.Context()); err != nil || v != "2.1.354" {
		t.Fatalf("latest = %q, %v", v, err)
	}
	os.MkdirAll(filepath.Join(home, ".claude"), 0o700)
	os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(`{"autoUpdatesChannel":"stable"}`), 0o600)
	if v, err := LatestRelease(t.Context()); err == nil {
		t.Fatalf("a page that is no version read as %q", v)
	}
}

func TestNewerVersion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"2.1.10", "2.1.9", true}, {"2.1.9", "2.1.10", false}, {"2.1.9", "2.1.9", false}, {"3.0.0", "2.9.9", true}, {"", "2.1.9", false}, {"2.1.9", "", false}} {
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
