package account_test

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/byjuliocesa/orla/internal/account"
	"github.com/byjuliocesa/orla/internal/account/accounttest"
)

var ctx = context.Background()

func TestARunGetsOnlyTheLoginOfItsAccount(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "key-of-orla")
	f := accounttest.New(t)
	a := f.Join("ana", 8*time.Hour)

	own, err := f.Login(ctx, account.Machine)
	if err != nil || own.Token != "" || len(own.Env) != 0 {
		t.Fatalf("the machine's own login = %+v, %v; want nothing", own, err)
	}
	l, err := f.Login(ctx, a)
	if err != nil || l.Token != "token-ana" {
		t.Fatalf("login = %+v, %v", l, err)
	}
	for _, want := range []string{"CLAUDE_CODE_OAUTH_TOKEN=token-ana", "CLAUDE_CODE_SUBSCRIPTION_TYPE=max", "ANTHROPIC_API_KEY="} {
		if !slices.Contains(l.Env, want) {
			t.Errorf("env %v lacks %s", l.Env, want)
		}
	}
	for _, kv := range l.Env {
		if strings.Contains(kv, "CONFIG_DIR") || strings.Contains(kv, "refresh-") {
			t.Errorf("a run must not get %s", kv)
		}
	}
	if f.Calls() != "" {
		t.Errorf("a login with hours left asked Claude Code: %s", f.Calls())
	}
}

func TestALoginAboutToEndIsRenewed(t *testing.T) {
	f := accounttest.New(t)
	a := f.Join("ana", 10*time.Minute)
	l, err := f.Login(ctx, a)
	if err != nil || l.Token != "renewed-refresh-ana" {
		t.Fatalf("login = %+v, %v", l, err)
	}
	if !strings.Contains(f.Calls(), "dir="+filepath.Join(f.Dir, a)+" key=none") {
		t.Errorf("renewed outside the account's folder: %s", f.Calls())
	}
	// One run found out it was refused; the next, with the same old token, gets the new one.
	n := strings.Count(f.Calls(), "auth login")
	if l, err = f.Renew(ctx, a, "token-ana"); err != nil || l.Token != "renewed-refresh-ana" {
		t.Fatalf("renew = %+v, %v", l, err)
	}
	if got := strings.Count(f.Calls(), "auth login"); got != n {
		t.Errorf("renewed again though a newer login was there")
	}
}

func TestARenewalRefused(t *testing.T) {
	f := accounttest.New(t)
	a, b := f.Join("ana", 10*time.Minute), f.Join("bia", -time.Minute)
	f.RefuseRenewals()
	if l, err := f.Login(ctx, a); err != nil || l.Token != "token-ana" {
		t.Errorf("a token still good = %+v, %v", l, err)
	}
	if _, err := f.Login(ctx, b); !errors.Is(err, account.ErrSignedOut) {
		t.Errorf("an ended one = %v, want signed out", err)
	}
	if _, err := f.Renew(ctx, a, "token-ana"); !errors.Is(err, account.ErrSignedOut) {
		t.Errorf("a refused one = %v, want signed out", err)
	}
}

func TestAccountsArePrivateAndNeverListTheirLogin(t *testing.T) {
	f := accounttest.New(t)
	a := f.Join("ana", 8*time.Hour)
	if err := f.Select(a); err != nil {
		t.Fatal(err)
	}
	f.Reopen()
	list := f.List(ctx)
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "token-") || strings.Contains(string(raw), "refresh-") {
		t.Fatalf("the list carries a credential: %s", raw)
	}
	if len(list) != 2 || !list[0].Machine || list[0].Email != "owner@example.com" ||
		list[1].Email != "ana@example.com" || !list[1].Current || !list[1].SignedIn {
		t.Fatalf("list = %s", raw)
	}
	_ = filepath.WalkDir(f.Dir, func(p string, d fs.DirEntry, err error) error {
		if info, err := d.Info(); err != nil || info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s is open to others: %v", p, info.Mode())
		}
		return nil
	})
}

func TestTheSameAccountIsKeptOnce(t *testing.T) {
	f := accounttest.New(t)
	a := f.Join("ana", -time.Hour)
	if again := f.Join("ana", 8*time.Hour); again != a || len(f.List(ctx)) != 2 {
		t.Errorf("signing in again made %s beside %s", again, a)
	}
	in, _ := f.SignIn("")
	_ = os.WriteFile(filepath.Join(in.Dir, ".credentials.json"), []byte(`{"claudeAiOauth":{"accessToken":"x"}}`), 0o600)
	own, _ := os.ReadFile(filepath.Join(f.Home, ".claude.json"))
	_ = os.WriteFile(filepath.Join(in.Dir, ".claude.json"), own, 0o600)
	if _, err := f.Add(in, ""); !errors.Is(err, account.ErrSame) {
		t.Errorf("the machine's own account = %v", err)
	}
	if _, err := os.Stat(in.Dir); err == nil {
		t.Error("a refused login stayed on disk")
	}
}

func TestRemove(t *testing.T) {
	f := accounttest.New(t)
	a := f.Join("ana", 8*time.Hour)
	_ = f.Select(a)
	done := f.Use(a)
	if err := f.Remove(ctx, a); !errors.Is(err, account.ErrInUse) {
		t.Fatalf("removed under a run: %v", err)
	}
	done()
	if err := f.Remove(ctx, a); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(f.Dir, a)); err == nil {
		t.Error("its login stayed on disk")
	}
	if !strings.Contains(f.Calls(), "auth logout dir="+filepath.Join(f.Dir, a)) {
		t.Errorf("not signed out: %s", f.Calls())
	}
	if f.Resolve(a) != account.Machine || f.Resolve("") != account.Machine {
		t.Error("the machine's own login is not back in use")
	}
	if err := f.Remove(ctx, account.Machine); !errors.Is(err, account.ErrMachine) {
		t.Errorf("the machine's own = %v", err)
	}
}

func TestNextPicksTheAccountWithTheMostRoom(t *testing.T) {
	f := accounttest.New(t)
	a, b, c := f.Join("ana", 8*time.Hour), f.Join("bia", 8*time.Hour), f.Join("caio", 8*time.Hour)
	f.SetUsage("ana", 60)
	f.SetUsage("bia", 20)
	f.SetUsage("caio", 95)
	if _, ok := f.Next(ctx, account.Machine, []string{account.Machine}); ok {
		t.Fatal("switched while the option is off")
	}
	_ = f.SetAutoSwitch(true)
	if to, ok := f.Next(ctx, account.Machine, []string{account.Machine}); !ok || to != b || f.Resolve("") != b {
		t.Fatalf("next = %s, %v; want bia (%s)", to, ok, b)
	}
	// Another session that hit the same limit goes where the first one went.
	if to, ok := f.Next(ctx, account.Machine, []string{account.Machine}); !ok || to != b {
		t.Fatalf("second session = %s, %v", to, ok)
	}
	if to, ok := f.Next(ctx, b, []string{account.Machine, b}); !ok || to != a {
		t.Fatalf("after bia = %s, %v; want ana", to, ok)
	}
	if to, ok := f.Next(ctx, a, []string{account.Machine, b, a}); ok {
		t.Fatalf("switched to %s, which has no room (caio is %s)", to, c)
	}
}
