package session

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/byjuliocesa/orla/internal/engine/cli"
	"github.com/byjuliocesa/orla/internal/events"
	"github.com/byjuliocesa/orla/internal/store"
)

// leaky stands in for an agent that prints what it was given.
type leaky struct{ spec cli.Spec }

func (l *leaky) Run(ctx context.Context, spec cli.Spec, emit func(cli.Out), native func(string)) cli.Outcome {
	l.spec = spec
	printed := strings.Join(spec.Env, "\n")
	emit(cli.Out{Type: events.ToolResult, Data: map[string]any{"output": printed, "nested": []any{map[string]any{"x": printed}}}})
	return cli.Outcome{Status: store.RunDone, Summary: printed}
}

func TestSecretsReachOnlyTheSessionsTheyAreOnFor(t *testing.T) {
	ctx := context.Background()
	l := &leaky{}
	f := setup(t, l)
	f.svc.SecretsFrom(func(names []string) (map[string]string, error) {
		all := map[string]string{"GITHUB_TOKEN": `made"up<value`, "CLOUDFLARE_API_TOKEN": `made"up<value-longer`}
		out := map[string]string{}
		for _, n := range names {
			if v, ok := all[n]; ok {
				out[n] = v
			}
		}
		return out, nil
	})
	sess, err := f.svc.Create(ctx, "claude", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Start(ctx, sess.ID, RunOptions{Prompt: "hi"}); err != nil {
		t.Fatal(err)
	}
	waitFinished(t, f.bus, sess.ID, 1)
	if len(l.spec.Env) != 0 || l.spec.System != "" {
		t.Fatalf("a session with no secret on got %d", len(l.spec.Env))
	}

	if err := f.store.SetSessionSecrets(ctx, sess.ID, []string{"GITHUB_TOKEN", "CLOUDFLARE_API_TOKEN", "GONE"}); err != nil {
		t.Fatal(err)
	}
	// The first run is released after its last event; wait for that.
	f.svc.wg.Wait()
	if _, err := f.svc.Start(ctx, sess.ID, RunOptions{Prompt: "again"}); err != nil {
		t.Fatal(err)
	}
	evs := waitFinished(t, f.bus, sess.ID, 2)
	if !slices.Equal(l.spec.Env, []string{`CLOUDFLARE_API_TOKEN=made"up<value-longer`, `GITHUB_TOKEN=made"up<value`}) {
		t.Fatal("the run did not get its secrets")
	}
	if strings.Contains(l.spec.System, "made") || !strings.Contains(l.spec.System, "CLOUDFLARE_API_TOKEN, GITHUB_TOKEN") {
		t.Fatalf("what the agent is told: %q", l.spec.System)
	}
	var all strings.Builder
	for _, e := range evs {
		var v any
		if err := json.Unmarshal(e.Data, &v); err != nil {
			t.Fatal(err)
		}
		all.Write(e.Data)
	}
	if strings.Contains(all.String(), "made") || strings.Contains(all.String(), "-longer") {
		t.Fatal("an event holds a secret's value")
	}
	if !strings.Contains(all.String(), "GITHUB_TOKEN=[GITHUB_TOKEN]") {
		t.Fatal("the hidden value is not named")
	}
}

func TestApprovalsHideSecrets(t *testing.T) {
	f := setup(t, &fakeRunner{})
	f.svc.hideSecrets("run_1", map[string]string{"GITHUB_TOKEN": "made-up-value"})
	got := string(f.svc.redact("run_1", json.RawMessage(`{"command":"use made-up-value","n":12345678901234567890}`)))
	if got != `{"command":"use [GITHUB_TOKEN]","n":12345678901234567890}` {
		t.Fatalf("redacted: %s", got)
	}
	f.svc.forgetSecrets("run_1")
	if len(f.svc.redactors) != 0 {
		t.Fatal("the run's values stay in memory after it")
	}
}
