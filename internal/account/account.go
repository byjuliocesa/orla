// Package account keeps several Claude Code logins on this machine and says which one a run uses.
//
// Only the login of a run changes. Claude Code's own folder holds the skills, memory, MCP servers,
// settings and transcripts of every session, so a run on another account keeps that folder and
// gets the account's access token in its environment (CLAUDE_CODE_OAUTH_TOKEN), which Claude Code
// prefers to the login saved there and does not hand to the commands it runs.
//
// Each account has a private folder with a login of its own, made and renewed by Claude Code
// itself with CLAUDE_CONFIG_DIR pointing there. No session ever runs in it. The login this machine
// already had is an account too (Machine): its runs get nothing, and Orla never writes to it.
package account

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/byjuliocesa/orla/internal/childenv"
	"github.com/byjuliocesa/orla/internal/engine/cli"
	"github.com/byjuliocesa/orla/internal/id"
)

// Machine is the id of the login Claude Code already has on this machine.
const Machine = "machine"

// TokenVar is the variable that carries a run's login.
const TokenVar = "CLAUDE_CODE_OAUTH_TOKEN"

const (
	// renewBefore is how much life a token must have left to start a run: one that ends midway
	// stops the run until Orla renews it.
	renewBefore = time.Hour
	// fresh is how old a usage report may be and still decide a switch.
	fresh = 5 * time.Minute
	// roomBelow is the share of every window an account must be under to be switched to.
	roomBelow = 0.9
	// blockedFor keeps an account that refused a run out of the choice, for when its windows do
	// not show why it refused.
	blockedFor = 30 * time.Minute
	maxName    = 40
)

var (
	ErrUnknown   = errors.New("no such account")
	ErrSignedOut = errors.New("the account is signed out")
	ErrInUse     = errors.New("a session is running on this account; stop it first")
	ErrMachine   = errors.New("this is the machine's own login; sign out of it in Claude Code")
	ErrSame      = errors.New("this machine is already signed in to that account")
	ErrName      = fmt.Errorf("a name has 1 to %d characters", maxName)
)

// Window is how much of one of the plan's windows is used, from 0 to 1.
type Window struct {
	Used     float64 `json:"used"`
	ResetsAt int64   `json:"resets_at,omitempty"`
}

// Usage is an account's windows as last reported.
type Usage struct {
	Limits map[string]Window `json:"limits"`
	At     time.Time         `json:"at"`
}

// View is an account as the owner sees it. It never carries a credential.
type View struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
	Plan  string `json:"plan,omitempty"`
	// Machine marks the login this machine already had, which Orla cannot remove.
	Machine bool `json:"machine,omitempty"`
	// Current marks the account of every session that did not pick its own.
	Current  bool              `json:"current"`
	SignedIn bool              `json:"signed_in"`
	Limits   map[string]Window `json:"limits"`
	At       *time.Time        `json:"at,omitempty"`
}

// Login is what a run needs to use an account: nothing at all for the machine's own.
type Login struct {
	Env   []string
	Token string
}

type record struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type state struct {
	Accounts    []record         `json:"accounts"`
	MachineName string           `json:"machine_name,omitempty"`
	Current     string           `json:"current"`
	AutoSwitch  bool             `json:"auto_switch"`
	Usage       map[string]Usage `json:"usage"`
}

// Manager owns the accounts of this machine.
type Manager struct {
	dir     string
	home    string
	exe     func() string
	machine func(context.Context) cli.Status
	log     *slog.Logger

	mu      sync.Mutex
	st      state
	busy    map[string]int
	blocked map[string]time.Time
	// logins serializes, by account, what may renew its login: a refresh token works once.
	logins map[string]*sync.Mutex
	seen   struct {
		status cli.Status
		at     time.Time
	}

	// switching makes sessions that hit the limit together agree on one account.
	switching sync.Mutex
}

// Open reads the accounts kept in dir. machine reports the login Claude Code has in home.
func Open(dir, home string, exe func() string, machine func(context.Context) cli.Status, log *slog.Logger) (*Manager, error) {
	m := &Manager{
		dir: dir, home: home, exe: exe, machine: machine, log: log,
		busy: map[string]int{}, blocked: map[string]time.Time{}, logins: map[string]*sync.Mutex{},
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(m.file())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		if err := json.Unmarshal(raw, &m.st); err != nil {
			return nil, fmt.Errorf("%s: %w", m.file(), err)
		}
	}
	if m.st.Usage == nil {
		m.st.Usage = map[string]Usage{}
	}
	if !m.known(m.st.Current) {
		m.st.Current = Machine
	}
	// Sign-ins the last stop left halfway.
	left, _ := filepath.Glob(filepath.Join(dir, "login-*"))
	for _, d := range left {
		_ = os.RemoveAll(d)
	}
	return m, nil
}

func (m *Manager) file() string            { return filepath.Join(m.dir, "accounts.json") }
func (m *Manager) folder(id string) string { return filepath.Join(m.dir, id) }

// save writes the state; call it with mu held.
func (m *Manager) save() error {
	raw, err := json.MarshalIndent(m.st, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.file() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.file())
}

// known says whether id is an account; call it with mu held.
func (m *Manager) known(id string) bool {
	return id == Machine || slices.ContainsFunc(m.st.Accounts, func(r record) bool { return r.ID == id })
}

// Known says whether id is an account of this machine.
func (m *Manager) Known(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.known(id)
}

// Resolve is the account a session runs on: the one it picked, or the one in use.
func (m *Manager) Resolve(picked string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if picked != "" && m.known(picked) {
		return picked
	}
	return m.st.Current
}

// Name is what the owner calls an account.
func (m *Manager) Name(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.name(id)
}

func (m *Manager) name(id string) string {
	if id == Machine {
		return cmp.Or(m.st.MachineName, "This machine")
	}
	for _, r := range m.st.Accounts {
		if r.ID == id {
			return r.Name
		}
	}
	return id
}

// AutoSwitch says whether a run that hits its account's limit goes on in another.
func (m *Manager) AutoSwitch() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.st.AutoSwitch
}

func (m *Manager) SetAutoSwitch(on bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st.AutoSwitch = on
	return m.save()
}

// Select makes id the account of every session that did not pick its own.
func (m *Manager) Select(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.known(id) {
		return ErrUnknown
	}
	m.st.Current = id
	return m.save()
}

func (m *Manager) Rename(id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxName {
		return ErrName
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.known(id) {
		return ErrUnknown
	}
	if id == Machine {
		m.st.MachineName = name
	}
	for i := range m.st.Accounts {
		if m.st.Accounts[i].ID == id {
			m.st.Accounts[i].Name = name
		}
	}
	return m.save()
}

// List is every account, the machine's own first.
func (m *Manager) List(ctx context.Context) []View {
	st := m.machineStatus(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []View{{ID: Machine, Name: m.name(Machine), Email: st.Account, Machine: true, SignedIn: st.LoggedIn}}
	for _, r := range m.st.Accounts {
		who := readIdentity(m.folder(r.ID))
		c, err := readCredentials(m.folder(r.ID))
		out = append(out, View{ID: r.ID, Name: r.Name, Email: who.Email, Plan: c.Plan, SignedIn: err == nil})
	}
	for i := range out {
		out[i].Current = out[i].ID == m.st.Current
		if u, ok := m.st.Usage[out[i].ID]; ok {
			out[i].Limits, out[i].At = now(u.Limits), &u.At
		}
	}
	return out
}

func (m *Manager) machineStatus(ctx context.Context) cli.Status {
	m.mu.Lock()
	st, at := m.seen.status, m.seen.at
	m.mu.Unlock()
	if time.Since(at) < time.Minute && st.LoggedIn {
		return st
	}
	st = m.machine(ctx)
	m.mu.Lock()
	m.seen.status, m.seen.at = st, time.Now()
	m.mu.Unlock()
	return st
}

// now drops what windows that have reset since the report still say.
func now(limits map[string]Window) map[string]Window {
	out := maps.Clone(limits)
	for k, w := range out {
		if w.ResetsAt > 0 && w.ResetsAt <= time.Now().Unix() {
			out[k] = Window{}
		}
	}
	return out
}

// Usage is an account's windows as last reported; ok is false before any report.
func (m *Manager) Usage(id string) (u Usage, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok = m.st.Usage[id]
	u.Limits = now(u.Limits)
	return u, ok
}

// Note keeps the windows a run on an account reported.
func (m *Manager) Note(id string, limits map[string]Window) {
	if len(limits) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.known(id) {
		return
	}
	m.st.Usage[id] = Usage{Limits: limits, At: time.Now().UTC()}
	if err := m.save(); err != nil {
		m.log.Warn("saving the accounts' usage", "err", err)
	}
}

// Use marks a run in progress on an account until the returned function is called, so the
// account is not removed under it.
func (m *Manager) Use(id string) func() {
	m.mu.Lock()
	m.busy[id]++
	m.mu.Unlock()
	return sync.OnceFunc(func() {
		m.mu.Lock()
		m.busy[id]--
		m.mu.Unlock()
	})
}

func (m *Manager) lock(id string) func() {
	m.mu.Lock()
	l := m.logins[id]
	if l == nil {
		l = &sync.Mutex{}
		m.logins[id] = l
	}
	m.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// Login is what a run on an account needs, renewed first when it is about to end.
func (m *Manager) Login(ctx context.Context, id string) (Login, error) {
	return m.login(ctx, id, "")
}

// Renew is the login after used was refused: a newer one if there is, else a renewed one.
func (m *Manager) Renew(ctx context.Context, id, used string) (Login, error) {
	return m.login(ctx, id, used)
}

func (m *Manager) login(ctx context.Context, id, refused string) (Login, error) {
	if id == Machine {
		return Login{}, nil
	}
	if !m.Known(id) {
		return Login{}, ErrUnknown
	}
	defer m.lock(id)()
	c, err := readCredentials(m.folder(id))
	if err != nil {
		return Login{}, err
	}
	if c.Token == refused || time.Until(c.expires()) < renewBefore {
		old := c.Token
		if c, err = m.renew(ctx, id, c); err != nil {
			return Login{}, err
		}
		if c.Token == refused || (c.Token == old && time.Until(c.expires()) <= 0) {
			return Login{}, ErrSignedOut
		}
	}
	return Login{Env: c.env(), Token: c.Token}, nil
}

// renew has Claude Code exchange the refresh token for a new login in the account's folder. A
// token still good is kept when that fails. Call it with the account's lock held.
func (m *Manager) renew(ctx context.Context, id string, c credentials) (credentials, error) {
	// Not cut by the run that asked: a refresh token works once, and its answer must be saved.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	cmd := m.command(ctx, m.folder(id), "auth", "login")
	cmd.Env = append(cmd.Env, "CLAUDE_CODE_OAUTH_REFRESH_TOKEN="+c.Refresh, "CLAUDE_CODE_OAUTH_SCOPES="+strings.Join(c.Scopes, " "))
	if err := cmd.Run(); err != nil {
		m.log.Warn("renewing an account's login", "account", id, "err", err)
		if time.Until(c.expires()) <= 0 {
			// Claude Code also renews an ended login by itself, on its way to any answer.
			_, _ = m.command(ctx, m.folder(id), usageArgs...).Output()
		}
	}
	return readCredentials(m.folder(id))
}

// command is Claude Code working on the login in dir, away from every other login and setting.
func (m *Manager) command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, m.exe(), args...)
	cmd.Dir = dir
	cmd.Env = append(ownEnv(), "CLAUDE_CONFIG_DIR="+dir)
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

// ownEnv is Orla's environment without what would sign Claude Code in as someone else.
func ownEnv() []string {
	return slices.DeleteFunc(childenv.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return name == TokenVar || name == "ANTHROPIC_API_KEY" || name == "ANTHROPIC_AUTH_TOKEN" || name == "CLAUDE_CONFIG_DIR"
	})
}

// SignIn is a login under way, in a folder of its own until it is done.
type SignIn struct {
	ID   string
	Argv []string
	Env  []string
	Dir  string
}

// SignIn readies a login for a new account, or for one signed out, whose e-mail it fills in.
func (m *Manager) SignIn(again string) (SignIn, error) {
	argv := []string{m.exe(), "auth", "login"}
	if again != "" {
		if again == Machine || !m.Known(again) {
			return SignIn{}, ErrUnknown
		}
		if who := readIdentity(m.folder(again)); who.Email != "" {
			argv = append(argv, "--email", who.Email)
		}
	}
	s := SignIn{ID: id.New("login"), Argv: argv}
	s.Dir = filepath.Join(m.dir, "login-"+s.ID)
	if err := os.Mkdir(s.Dir, 0o700); err != nil {
		return SignIn{}, err
	}
	s.Env = append(ownEnv(), "CLAUDE_CONFIG_DIR="+s.Dir)
	return s, nil
}

// SignedIn says whether a login under way is done.
func (m *Manager) SignedIn(s SignIn) bool {
	_, err := readCredentials(s.Dir)
	return err == nil
}

// Drop forgets a login under way.
func (m *Manager) Drop(s SignIn) { _ = os.RemoveAll(s.Dir) }

// Add keeps a finished login as an account and returns its id. Signing in to an account already
// here renews that one instead.
func (m *Manager) Add(s SignIn, name string) (string, error) {
	defer m.Drop(s)
	if _, err := readCredentials(s.Dir); err != nil {
		return "", err
	}
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) > maxName {
		return "", ErrName
	}
	who := readIdentity(s.Dir)
	if who.same(readIdentity(m.home)) && m.machineStatus(context.Background()).LoggedIn {
		return "", ErrSame
	}

	m.mu.Lock()
	acct := id.New("acc")
	for _, r := range m.st.Accounts {
		if who.same(readIdentity(m.folder(r.ID))) {
			acct = r.ID
		}
	}
	m.mu.Unlock()

	defer m.lock(acct)()
	if err := os.RemoveAll(m.folder(acct)); err != nil {
		return "", err
	}
	if err := os.Rename(s.Dir, m.folder(acct)); err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.known(acct) {
		m.st.Accounts = append(m.st.Accounts, record{ID: acct, Name: cmp.Or(name, fmt.Sprintf("Account %d", len(m.st.Accounts)+2))})
	}
	delete(m.blocked, acct)
	return acct, m.save()
}

// Remove signs an account out and deletes its login from this machine.
func (m *Manager) Remove(ctx context.Context, id string) error {
	if id == Machine {
		return ErrMachine
	}
	m.mu.Lock()
	switch {
	case !m.known(id):
		m.mu.Unlock()
		return ErrUnknown
	case m.busy[id] > 0:
		m.mu.Unlock()
		return ErrInUse
	}
	// Gone from the list first, so nothing starts on it while it signs out.
	m.st.Accounts = slices.DeleteFunc(m.st.Accounts, func(r record) bool { return r.ID == id })
	delete(m.st.Usage, id)
	if m.st.Current == id {
		m.st.Current = Machine
	}
	err := m.save()
	m.mu.Unlock()
	if err != nil {
		return err
	}
	defer m.lock(id)()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	if err := m.command(ctx, m.folder(id), "auth", "logout").Run(); err != nil {
		m.log.Warn("signing an account out", "account", id, "err", err)
	}
	return os.RemoveAll(m.folder(id))
}

// Next is where a run goes on after from refused it for its limit: the account in use when it
// already changed, else the one with the most room, which becomes the one in use. ok is false
// when switching is off or no account has room. tried are the accounts this run already used.
func (m *Manager) Next(ctx context.Context, from string, tried []string) (to string, ok bool) {
	if !m.AutoSwitch() {
		return "", false
	}
	m.switching.Lock()
	defer m.switching.Unlock()
	m.mu.Lock()
	m.blocked[from] = time.Now().Add(blockedFor)
	current := m.st.Current
	ids := []string{Machine}
	for _, r := range m.st.Accounts {
		ids = append(ids, r.ID)
	}
	ids = slices.DeleteFunc(ids, func(id string) bool {
		return slices.Contains(tried, id) || time.Now().Before(m.blocked[id])
	})
	m.mu.Unlock()

	m.Check(ctx, ids, fresh)
	best, least := "", roomBelow
	for _, id := range ids {
		u, ok := m.Usage(id)
		if !ok || time.Since(u.At) > fresh {
			continue // what is not known to have room is not switched to
		}
		most := 0.0
		for _, w := range u.Limits {
			most = max(most, w.Used)
		}
		if most < roomBelow && id == current {
			return id, true
		}
		if most < least {
			best, least = id, most
		}
	}
	if best == "" || ctx.Err() != nil {
		return "", false
	}
	if err := m.Select(best); err != nil {
		return "", false
	}
	return best, true
}
