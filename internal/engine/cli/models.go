package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Model is one the account can run. A family is an alias such as "opus", which Claude Code
// resolves to its newest version; the others are versions, whose ID never moves.
type Model struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Resolved is the version a family runs now.
	Resolved string `json:"resolved,omitempty"`
}

// Models is what the prompt box offers.
type Models struct {
	Families []Model `json:"families"`
	Versions []Model `json:"versions"`
	// CLI is the Claude Code that gave the list; Newer, a release of it that is not installed.
	CLI   string `json:"cli,omitempty"`
	Newer string `json:"newer,omitempty"`
	// Reserve says Claude Code never answered, and this is the list written below.
	Reserve bool `json:"reserve,omitempty"`
}

// reserve is offered only until Claude Code answers for the first time. Families carry no
// version: which one they run is only known from Claude Code.
var reserve = Models{
	Reserve: true,
	Families: []Model{
		{ID: "opus", Name: "Opus"}, {ID: "fable", Name: "Fable"}, {ID: "sonnet", Name: "Sonnet"}, {ID: "haiku", Name: "Haiku"},
	},
	Versions: []Model{
		{ID: "claude-opus-5-6", Name: "Opus 5.6"}, {ID: "claude-opus-5-5", Name: "Opus 5.5"},
		{ID: "claude-fable-5-2", Name: "Fable 5.2"}, {ID: "claude-fable-5-1", Name: "Fable 5.1"},
		{ID: "claude-sonnet-5-6", Name: "Sonnet 5.6"}, {ID: "claude-sonnet-5-5", Name: "Sonnet 5.5"},
		{ID: "claude-haiku-5-5", Name: "Haiku 5.5"},
	},
}

// Models asks Claude Code which models the account can use, with the request its Agent SDK opens
// a session with (supportedModels there). No prompt is sent, so it costs nothing. The owner's
// settings are read, as they can restrict the models or move a family; hooks and MCP servers
// are left out.
func (c Claude) Models(ctx context.Context) (Models, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.exe(), "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--no-session-persistence", "--setting-sources", "user", "--settings", `{"disableAllHooks":true}`, "--strict-mcp-config", "--tools", "")
	cmd.Stdin = strings.NewReader(`{"type":"control_request","request_id":"models","request":{"subtype":"initialize"}}` + "\n")
	cmd.Dir = os.TempDir()
	cmd.Env = headlessEnv()
	// A child that outlives a killed CLI would hold the pipe open.
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	m, perr := parseModels(string(out))
	if perr != nil && err != nil {
		return Models{}, fmt.Errorf("claude did not list its models: %w", err)
	}
	return m, perr
}

func parseModels(out string) (Models, error) {
	lines := bufio.NewReader(strings.NewReader(out))
	for {
		line, err := readLine(lines)
		var msg struct {
			Type     string `json:"type"`
			Response struct {
				Error    string `json:"error"`
				Response struct {
					Version string `json:"claude_code_version"`
					Models  []struct {
						Value    string `json:"value"`
						Resolved string `json:"resolvedModel"`
						Name     string `json:"displayName"`
					} `json:"models"`
				} `json:"response"`
			} `json:"response"`
		}
		if json.Unmarshal(line, &msg) == nil && msg.Type == "control_response" {
			if msg.Response.Error != "" {
				return Models{}, errors.New(msg.Response.Error)
			}
			res := msg.Response.Response
			m := Models{CLI: res.Version, Families: []Model{}, Versions: []Model{}}
			seen := map[string]bool{}
			version := func(id, name string) {
				if id != "" && !seen[id] {
					seen[id] = true
					m.Versions = append(m.Versions, Model{ID: id, Name: name})
				}
			}
			for _, x := range res.Models {
				switch {
				case x.Value == "" || x.Value == "default":
				case alias.MatchString(x.Value):
					m.Families = append(m.Families, Model{ID: x.Value, Name: x.Name, Resolved: x.Resolved})
					version(x.Resolved, x.Name)
				default:
					version(x.Value, x.Name)
				}
			}
			if len(m.Families)+len(m.Versions) == 0 {
				return Models{}, errors.New("claude listed no models")
			}
			return m, nil
		}
		if err != nil {
			return Models{}, errors.New("claude did not list its models")
		}
	}
}

// alias is a family's name, with the mark of its long context window: opus, sonnet[1m].
var alias = regexp.MustCompile(`^[a-z]+(\[1m\])?$`)

// ModelList keeps the last list Claude Code gave.
type ModelList struct {
	Ask func(ctx context.Context) (Models, error)
	// Exe is the executable asked: another one there, after an update, makes the list old.
	Exe func() string
	// Latest is the newest Claude Code released.
	Latest func(ctx context.Context) (string, error)

	asking sync.Mutex // one question at a time

	mu     sync.Mutex
	list   Models
	latest string
	exe    string
	tried  time.Time
	failed bool
	busy   bool
}

const (
	modelsEvery = time.Hour
	// After a failure, sooner: signing in is often what was missing.
	modelsRetry = time.Minute
)

// Get answers the list kept and renews an old one behind it. It waits for Claude Code when it was
// never asked, when it was updated since, and when now is set.
func (l *ModelList) Get(ctx context.Context, now bool) Models {
	exe := installed(l.Exe())
	l.mu.Lock()
	wait := now || exe != l.exe
	behind := !wait && l.old(exe) && !l.busy
	l.busy = l.busy || behind
	l.mu.Unlock()
	// Whoever asked may leave; the answer still serves the next one.
	ctx = context.WithoutCancel(ctx)
	if wait {
		l.refresh(ctx, exe, now)
	}
	if behind {
		go func() {
			l.refresh(ctx, exe, false)
			l.mu.Lock()
			l.busy = false
			l.mu.Unlock()
		}()
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	m := l.list
	if len(m.Families)+len(m.Versions) == 0 {
		m = reserve
	}
	if newerVersion(l.latest, m.CLI) {
		m.Newer = l.latest
	}
	return m
}

// old says the list is due another question. Call it with mu held.
func (l *ModelList) old(exe string) bool {
	every := modelsEvery
	if l.failed {
		every = modelsRetry
	}
	return exe != l.exe || time.Since(l.tried) > every
}

func (l *ModelList) refresh(ctx context.Context, exe string, now bool) {
	l.asking.Lock()
	defer l.asking.Unlock()
	l.mu.Lock()
	old := l.old(exe)
	l.mu.Unlock()
	if !old && !now {
		return // another request asked while this one waited
	}
	var latest string
	var wg sync.WaitGroup
	wg.Go(func() { latest, _ = l.Latest(ctx) })
	m, err := l.Ask(ctx)
	wg.Wait()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.tried, l.exe, l.failed = time.Now(), exe, err != nil
	if err == nil {
		l.list = m
	}
	if latest != "" {
		l.latest = latest
	}
}

// installed follows the links to the file that runs: the installer keeps each version in one of
// its own, and points the command at the newest.
func installed(exe string) string {
	path, err := exec.LookPath(exe)
	if err != nil {
		return exe
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	if fi, err := os.Stat(path); err == nil {
		return path + fi.ModTime().String()
	}
	return path
}

// releases is where Claude Code's own installer reads the version each channel is at.
var releases = "https://downloads.claude.ai/claude-code-releases/"

// LatestRelease is the newest Claude Code in the channel this machine updates from.
func LatestRelease(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	channel := "latest"
	if home, err := os.UserHomeDir(); err == nil {
		var s struct {
			Channel string `json:"autoUpdatesChannel"`
		}
		if b, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json")); err == nil && json.Unmarshal(b, &s) == nil && s.Channel == "stable" {
			channel = "stable"
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releases+channel, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "orla")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 100))
	v := strings.TrimSpace(string(b))
	if err != nil || res.StatusCode != http.StatusOK || versionOf(v) == nil {
		return "", fmt.Errorf("no Claude Code version at %s%s", releases, channel)
	}
	return v, nil
}

func newerVersion(a, b string) bool {
	x, y := versionOf(a), versionOf(b)
	if x == nil || y == nil {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

// versionOf reads 2.1.354 as its three numbers, or nil.
func versionOf(s string) []int {
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return nil
	}
	out := make([]int, 3)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil
		}
		out[i] = n
	}
	return out
}
