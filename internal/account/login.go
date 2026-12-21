package account

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// credentials is the login Claude Code keeps in a folder. Its values go to the environment of
// Claude Code's own processes and nowhere else: never to a log, an event or an API answer.
type credentials struct {
	Token   string   `json:"accessToken"`
	Refresh string   `json:"refreshToken"`
	Expires int64    `json:"expiresAt"` // milliseconds
	Scopes  []string `json:"scopes"`
	Plan    string   `json:"subscriptionType"`
	Tier    string   `json:"rateLimitTier"`
}

func (c credentials) expires() time.Time { return time.UnixMilli(c.Expires) }

// env signs a run in. With the token alone Claude Code does not know the plan, and picks the
// default model of a smaller one; without the scopes it leaves out the account's connectors.
func (c credentials) env() []string {
	env := []string{TokenVar + "=" + c.Token}
	// An API key in Orla's own environment would come before the account.
	for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"} {
		if os.Getenv(k) != "" {
			env = append(env, k+"=")
		}
	}
	for _, kv := range [][2]string{
		{"CLAUDE_CODE_SUBSCRIPTION_TYPE", c.Plan},
		{"CLAUDE_CODE_RATE_LIMIT_TIER", c.Tier},
		{"CLAUDE_CODE_OAUTH_SCOPES", strings.Join(c.Scopes, " ")},
	} {
		if kv[1] != "" {
			env = append(env, kv[0]+"="+kv[1])
		}
	}
	return env
}

func readCredentials(dir string) (credentials, error) {
	raw, err := os.ReadFile(filepath.Join(dir, ".credentials.json"))
	if err != nil {
		return credentials{}, ErrSignedOut
	}
	var f struct {
		OAuth credentials `json:"claudeAiOauth"`
	}
	if json.Unmarshal(raw, &f) != nil || f.OAuth.Token == "" {
		return credentials{}, ErrSignedOut
	}
	return f.OAuth, nil
}

// identity is whose login a folder has, from Claude Code's config beside it.
type identity struct {
	Email   string `json:"emailAddress"`
	Account string `json:"accountUuid"`
	Org     string `json:"organizationUuid"`
}

func readIdentity(dir string) identity {
	var f struct {
		Account identity `json:"oauthAccount"`
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".claude.json"))
	if err == nil {
		_ = json.Unmarshal(raw, &f)
	}
	return f.Account
}

// same compares the organization too: one person's plans in two of them have separate limits.
func (a identity) same(b identity) bool {
	return a.Account != "" && a.Account == b.Account && a.Org == b.Org
}
