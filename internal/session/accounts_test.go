package session

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/byjuliocesa/orla/internal/account"
	"github.com/byjuliocesa/orla/internal/account/accounttest"
	"github.com/byjuliocesa/orla/internal/engine/cli"
	"github.com/byjuliocesa/orla/internal/events"
	"github.com/byjuliocesa/orla/internal/store"
)

// scripted answers each start of the CLI with the next refusal, "" being an answer.
type scripted struct {
	refusals []string
	specs    []cli.Spec
}

func (f *scripted) Run(_ context.Context, spec cli.Spec, emit func(cli.Out), native func(string)) cli.Outcome {
	refusal := f.refusals[min(len(f.specs), len(f.refusals)-1)]
	f.specs = append(f.specs, spec)
	native("native-1")
	emit(cli.Out{Type: events.Usage, Data: map[string]any{"scope": "account", "limits": map[string]any{
		"five_hour": map[string]any{"used": 0.5, "resets_at": time.Now().Add(time.Hour).Unix()},
	}}})
	if refusal != "" {
		emit(cli.Out{Type: events.MessageAssistant, Data: map[string]any{"text": "refused: " + refusal}, Refused: true})
		return cli.Outcome{NativeSession: "native-1", Status: store.RunFailed, Refusal: refusal}
	}
	emit(cli.Out{Type: events.MessageAssistant, Data: map[string]any{"text": "env: " + strings.Join(spec.Env, " ")}})
	return cli.Outcome{NativeSession: "native-1", Status: store.RunDone}
}

func (f *scripted) token(i int) string {
	for _, kv := range f.specs[i].Env {
		if v, ok := strings.CutPrefix(kv, account.TokenVar+"="); ok {
			return v
		}
	}
	return ""
}

// play runs one message on a session that picked an account, and returns its events as text.
func play(t *testing.T, f *accounttest.Fake, r *scripted, picked string) (string, []events.Event) {
	t.Helper()
	fx := setup(t, r)
	fx.svc.AccountsFrom(f.Manager)
	ctx := context.Background()
	s, err := fx.svc.Create(ctx, "claude", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.store.SetSessionAccount(ctx, s.ID, picked); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.svc.Start(ctx, s.ID, RunOptions{Prompt: "fix it"}); err != nil {
		t.Fatal(err)
	}
	evs := waitFinished(t, fx.bus, s.ID, 1)
	raw, _ := json.Marshal(evs)
	if strings.Contains(string(raw), "token-") || strings.Contains(string(raw), "refresh-") {
		t.Errorf("a login reached the timeline: %s", raw)
	}
	return string(raw), evs
}

func switches(evs []events.Event) (out []map[string]any) {
	for _, e := range evs {
		if e.Type == events.AccountSwitched {
			var d map[string]any
			_ = json.Unmarshal(e.Data, &d)
			out = append(out, d)
		}
	}
	return out
}

func TestARunHitsTheLimitAndGoesOnInAnotherAccount(t *testing.T) {
	f := accounttest.New(t)
	a := f.Join("ana", 8*time.Hour)
	_ = f.SetAutoSwitch(true)
	r := &scripted{refusals: []string{cli.RefusedLimit, ""}}
	raw, evs := play(t, f, r, "")

	if len(r.specs) != 2 || r.token(0) != "" || r.token(1) != "token-ana" {
		t.Fatalf("%d starts, tokens %q", len(r.specs), r.token(len(r.specs)-1))
	}
	if s := r.specs[1]; s.Resume != "native-1" || s.Fork || !cli.IsGoOn(s.Prompt) || !strings.Contains(s.Prompt, "fix it") {
		t.Errorf("went on with %+v", s)
	}
	if sw := switches(evs); len(sw) != 1 || sw[0]["from"] != "This machine" || sw[0]["to"] != "ana" {
		t.Errorf("switches = %v", sw)
	}
	if strings.Contains(raw, "refused:") {
		t.Error("the refusal shows though the run went on")
	}
	if status(t, evs[len(evs)-1]) != store.RunDone || f.Resolve("") != a {
		t.Errorf("ended %s with %s in use", status(t, evs[len(evs)-1]), f.Resolve(""))
	}
}

func TestTheLimitStopsTheRun(t *testing.T) {
	for name, c := range map[string]struct {
		auto   bool
		picked bool
		used   int
		notice int
	}{
		"switching off":              {used: 10},
		"the session picked its own": {auto: true, picked: true, used: 10},
		"no other has room":          {auto: true, used: 95, notice: 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := accounttest.New(t)
			f.Join("ana", 8*time.Hour)
			f.SetUsage("ana", c.used)
			_ = f.SetAutoSwitch(c.auto)
			picked := ""
			if c.picked {
				picked = account.Machine
			}
			r := &scripted{refusals: []string{cli.RefusedLimit}}
			raw, evs := play(t, f, r, picked)
			if len(r.specs) != 1 || !strings.Contains(raw, "refused: limit") || status(t, evs[len(evs)-1]) != store.RunFailed {
				t.Errorf("%d starts: %s", len(r.specs), raw)
			}
			if sw := switches(evs); len(sw) != c.notice || (c.notice == 1 && sw[0]["to"] != nil) {
				t.Errorf("switches = %v", sw)
			}
		})
	}
}

func TestALoginThatEndsMidwayIsRenewed(t *testing.T) {
	f := accounttest.New(t)
	a := f.Join("ana", 8*time.Hour)
	r := &scripted{refusals: []string{cli.RefusedLogin, ""}}
	raw, _ := play(t, f, r, a)
	if len(r.specs) != 2 || r.token(1) != "renewed-refresh-ana" {
		t.Fatalf("%d starts", len(r.specs))
	}
	if !strings.Contains(raw, "["+account.TokenVar+"]") || !strings.Contains(raw, `"account":"`+a+`"`) {
		t.Errorf("events = %s", raw)
	}
	if u, ok := f.Usage(a); !ok || u.Limits["five_hour"].Used != 0.5 {
		t.Errorf("usage = %+v", u)
	}
	if _, ok := f.Usage(account.Machine); ok {
		t.Error("the run's usage went to the machine's own account")
	}
}

func TestASignedOutAccountSaysSo(t *testing.T) {
	f := accounttest.New(t)
	a := f.Join("ana", -time.Hour)
	f.RefuseRenewals()
	r := &scripted{refusals: []string{""}}
	raw, _ := play(t, f, r, a)
	if len(r.specs) != 0 || !strings.Contains(raw, "The account ana is signed out") {
		t.Errorf("%d starts: %s", len(r.specs), raw)
	}
}
