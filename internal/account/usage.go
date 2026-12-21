package account

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/byjuliocesa/orla/internal/childenv"
)

// usageArgs ask Claude Code for /usage, which it answers without a model call. No settings and no
// MCP servers: nothing of the owner's runs for it, and nothing is saved.
var usageArgs = []string{"-p", "/usage", "--no-session-persistence", "--output-format", "json", "--setting-sources", "", "--strict-mcp-config"}

// Check asks for the usage of the accounts whose report is older than age. One that cannot be
// read keeps its last report.
func (m *Manager) Check(ctx context.Context, ids []string, age time.Duration) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, id := range ids {
		if u, ok := m.Usage(id); ok && time.Since(u.At) < age {
			continue
		}
		wg.Go(func() {
			limits, err := m.ask(ctx, id)
			if err != nil {
				if !errors.Is(err, ErrSignedOut) {
					m.log.Warn("reading an account's usage", "account", id, "err", err)
				}
				return
			}
			m.Note(id, limits)
		})
	}
	wg.Wait()
}

// IDs are every account's id.
func (m *Manager) IDs() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := []string{Machine}
	for _, r := range m.st.Accounts {
		ids = append(ids, r.ID)
	}
	return ids
}

func (m *Manager) ask(ctx context.Context, id string) (map[string]Window, error) {
	var cmd *exec.Cmd
	if id == Machine {
		cmd = exec.CommandContext(ctx, m.exe(), usageArgs...)
		cmd.Dir = os.TempDir()
		cmd.Env = childenv.Environ()
		cmd.WaitDelay = 5 * time.Second
	} else {
		if !m.Known(id) {
			return nil, ErrUnknown
		}
		defer m.lock(id)()
		if _, err := readCredentials(m.folder(id)); err != nil {
			return nil, err
		}
		cmd = m.command(ctx, m.folder(id), usageArgs...)
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var res struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, errors.New("claude did not report its usage")
	}
	limits := parseUsage(res.Result, time.Now())
	if len(limits) == 0 {
		return nil, errors.New("claude reported no plan windows")
	}
	return limits, nil
}

var usageLine = regexp.MustCompile(`(?m)^Current (session|week \(([^)]+)\)): (\d+(?:\.\d+)?)% used(?: · resets ([^(\n]+?)(?: \(([^)]+)\))?)?\s*$`)

// parseUsage reads /usage's lines into the windows a run reports, by the same names.
func parseUsage(text string, now time.Time) map[string]Window {
	out := map[string]Window{}
	for _, l := range usageLine.FindAllStringSubmatch(text, -1) {
		name := "five_hour"
		if l[1] != "session" {
			name = "seven_day"
			if of := strings.ToLower(l[2]); of != "all models" {
				name += "_" + strings.ReplaceAll(strings.TrimSuffix(of, " only"), " ", "_")
			}
		}
		used, _ := strconv.ParseFloat(l[3], 64)
		out[name] = Window{Used: used / 100, ResetsAt: resetTime(l[4], l[5], now)}
	}
	return out
}

// resetTime reads "Dec 21, 11:15pm" or "11:15pm" in the named zone, as the next such moment; 0
// when it reads as neither.
func resetTime(at, zone string, now time.Time) int64 {
	loc, err := time.LoadLocation(zone)
	if err != nil || at == "" {
		return 0
	}
	now = now.In(loc)
	at = strings.Replace(at, " at ", ", ", 1)
	for _, layout := range []string{"Jan 2, 3:04pm", "Jan 2, 3pm"} {
		if t, err := time.ParseInLocation(layout, at, loc); err == nil {
			t = t.AddDate(now.Year(), 0, 0)
			if t.Before(now.AddDate(0, -6, 0)) {
				t = t.AddDate(1, 0, 0) // said in December, about January
			}
			return t.Unix()
		}
	}
	for _, layout := range []string{"3:04pm", "3pm"} {
		if t, err := time.ParseInLocation(layout, at, loc); err == nil {
			t = time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, loc)
			if t.Before(now) {
				t = t.AddDate(0, 0, 1)
			}
			return t.Unix()
		}
	}
	return 0
}
