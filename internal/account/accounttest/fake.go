// Package accounttest stands in for Claude Code's login in tests: a script that signs in, renews
// and reports usage with made-up credentials, in folders of the test's own.
package accounttest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/byjuliocesa/orla/internal/account"
	"github.com/byjuliocesa/orla/internal/engine/cli"
)

const script = `#!/bin/sh
# Everything it is asked is noted in calls, beside it, with the folder it worked on.
here=$(dirname "$0")
echo "$1 $2 dir=${CLAUDE_CONFIG_DIR:-machine} key=${ANTHROPIC_API_KEY:-none}" >> "$here/calls"
write() { # token, who
  umask 077
  exp=$(( ($(date +%s) + 28800) * 1000 ))
  printf '{"claudeAiOauth":{"accessToken":"%s","refreshToken":"refresh-%s","expiresAt":%s,"scopes":["user:inference","user:profile"],"subscriptionType":"max","rateLimitTier":"tier"}}' "$1" "$1" "$exp" > "$CLAUDE_CONFIG_DIR/.credentials.json"
  printf '{"oauthAccount":{"emailAddress":"%s@example.com","accountUuid":"u-%s","organizationUuid":"o-%s"}}' "$2" "$2" "$2" > "$CLAUDE_CONFIG_DIR/.claude.json"
}
case "$1 $2" in
"auth login")
  if [ -n "$CLAUDE_CODE_OAUTH_REFRESH_TOKEN" ]; then
    [ -e "$here/refuse" ] && exit 1
    who=$(sed 's/.*emailAddress":"\([^@]*\)@.*/\1/' "$CLAUDE_CONFIG_DIR/.claude.json")
    write "renewed-$CLAUDE_CODE_OAUTH_REFRESH_TOKEN" "$who"
    exit 0
  fi
  echo "visit: https://example.com/authorize?x=1"
  printf 'Paste code here if prompted > '
  read code
  [ "$code" = bad ] && { echo "Invalid code"; exit 1; }
  write "token-$code" "$code"
  echo "Login successful." ;;
"auth logout") rm -f "$CLAUDE_CONFIG_DIR/.credentials.json" ;;
"-p /usage")
  f="$here/usage-machine"; [ -n "$CLAUDE_CONFIG_DIR" ] && f="$here/usage-$(sed 's/.*emailAddress":"\([^@]*\)@.*/\1/' "$CLAUDE_CONFIG_DIR/.claude.json")"
  used=$(cat "$f" 2>/dev/null || echo 10)
  printf '{"result":"Current session: %s%% used\\nCurrent week (all models): 5%% used"}' "$used" ;;
esac
`

// Fake is the accounts of a machine whose Claude Code is the script.
type Fake struct {
	*account.Manager
	Bin  string
	Dir  string
	Home string
	t    testing.TB
}

// New opens the accounts of a made-up machine, signed in as owner@example.com.
func New(t testing.TB) *Fake {
	t.Helper()
	f := &Fake{Bin: t.TempDir(), Dir: filepath.Join(t.TempDir(), "accounts"), Home: t.TempDir(), t: t}
	f.write(filepath.Join(f.Bin, "claude"), script, 0o755)
	f.write(filepath.Join(f.Home, ".claude.json"), `{"oauthAccount":{"emailAddress":"owner@example.com","accountUuid":"u-owner","organizationUuid":"o-owner"}}`, 0o600)
	f.Reopen()
	return f
}

// Reopen reads the accounts from disk again, as a restart does.
func (f *Fake) Reopen() {
	f.t.Helper()
	m, err := account.Open(f.Dir, f.Home, func() string { return filepath.Join(f.Bin, "claude") },
		func(context.Context) cli.Status {
			return cli.Status{Installed: true, LoggedIn: true, Account: "owner@example.com"}
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		f.t.Fatal(err)
	}
	f.Manager = m
}

func (f *Fake) write(path, text string, mode os.FileMode) {
	f.t.Helper()
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		f.t.Fatal(err)
	}
}

// SetUsage sets the share of the 5-hour window /usage reports for who ("machine" or a name).
func (f *Fake) SetUsage(who string, percent int) {
	f.write(filepath.Join(f.Bin, "usage-"+who), fmt.Sprint(percent), 0o600)
}

// RefuseRenewals has the next renewals fail.
func (f *Fake) RefuseRenewals() { f.write(filepath.Join(f.Bin, "refuse"), "", 0o600) }

// Calls is what Claude Code was asked so far, a line each.
func (f *Fake) Calls() string {
	b, _ := os.ReadFile(filepath.Join(f.Bin, "calls"))
	return string(b)
}

// Join adds an account signed in as who, whose token ends after left.
func (f *Fake) Join(who string, left time.Duration) string {
	f.t.Helper()
	in, err := f.SignIn("")
	if err != nil {
		f.t.Fatal(err)
	}
	creds, _ := json.Marshal(map[string]any{"claudeAiOauth": map[string]any{
		"accessToken": "token-" + who, "refreshToken": "refresh-" + who, "expiresAt": time.Now().Add(left).UnixMilli(),
		"scopes": []string{"user:inference", "user:profile"}, "subscriptionType": "max", "rateLimitTier": "tier",
	}})
	f.write(filepath.Join(in.Dir, ".credentials.json"), string(creds), 0o600)
	f.write(filepath.Join(in.Dir, ".claude.json"), fmt.Sprintf(`{"oauthAccount":{"emailAddress":"%s@example.com","accountUuid":"u-%s","organizationUuid":"o-%s"}}`, who, who, who), 0o600)
	acct, err := f.Add(in, who)
	if err != nil {
		f.t.Fatal(err)
	}
	return acct
}
