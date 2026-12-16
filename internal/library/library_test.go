package library

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitT(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func skill(t *testing.T, dir, name, desc string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: " + name + "\ndescription: " + desc + "\n---\n\nBody.\n"
	if err := os.WriteFile(filepath.Join(dir, name, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// machine is one computer running Orla: a home with Claude Code and Codex, and its library.
func machine(t *testing.T) *Manager {
	t.Helper()
	home := t.TempDir()
	for _, d := range []string{".claude/skills", ".codex"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return &Manager{Root: filepath.Join(home, "lib"), Home: home, Settings: filepath.Join(home, "lib.json")}
}

func TestLibraryTravelsBetweenMachines(t *testing.T) {
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@t")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@t")
	ctx := context.Background()
	remote := filepath.Join(t.TempDir(), "remote.git")
	gitT(t, "", "init", "--bare", "-b", "main", remote)

	a := machine(t)
	skill(t, filepath.Join(a.Home, ".claude/skills"), "taste", "Design taste.")
	skill(t, filepath.Join(a.Home, ".claude/skills"), "only-claude", "Claude's own.")

	s, err := a.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.State != "off" || len(s.Outside) != 2 {
		t.Fatalf("before connecting: state %q, outside %+v", s.State, s.Outside)
	}
	if err := Adopt(a.Root, a.Home, "claude", "taste", Shared); err != nil {
		t.Fatal(err)
	}
	if err := Adopt(a.Root, a.Home, "claude", "only-claude", "claude"); err != nil {
		t.Fatal(err)
	}
	// Shared reaches both agents; an agent's own reaches only it.
	for _, p := range []string{".claude/skills/taste", ".codex/skills/taste", ".claude/skills/only-claude"} {
		if _, err := os.Stat(filepath.Join(a.Home, p, "SKILL.md")); err != nil {
			t.Fatalf("%s not linked: %v", p, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(a.Home, ".codex/skills/only-claude")); err == nil {
		t.Fatal("Claude's own skill reached Codex")
	}

	if err := a.Connect(ctx, remote); err != nil {
		t.Fatal(err)
	}
	if s, _ := a.Status(ctx); s.State != "synced" || s.Remote != remote {
		t.Fatalf("after connecting: %+v", s)
	}

	// A second machine joins with an empty library and gets everything, linked.
	b := machine(t)
	if err := b.Connect(ctx, remote); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(b.Home, ".codex/skills/taste/SKILL.md")); err != nil {
		t.Fatalf("taste did not reach the second machine: %v", err)
	}

	// An edit on b, through the agent's link, travels back to a; a deletion too.
	skill(t, filepath.Join(b.Home, ".claude/skills"), "taste", "Design taste, revised.")
	if err := os.RemoveAll(filepath.Join(b.Root, "claude", "only-claude")); err != nil {
		t.Fatal(err)
	}
	if err := b.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(a.Home, ".claude/skills/taste/SKILL.md"))
	if want := "Design taste, revised."; !strings.Contains(string(got), want) {
		t.Fatalf("a has %q", got)
	}
	if _, err := os.Lstat(filepath.Join(a.Home, ".claude/skills/only-claude")); err == nil {
		t.Fatal("the deleted skill's link stayed on a")
	}

	// Both change the same line: the sync stops and names the file, touching nothing.
	skill(t, filepath.Join(a.Root, Shared), "taste", "From a.")
	skill(t, filepath.Join(b.Root, Shared), "taste", "From b.")
	if err := a.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	err = b.Sync(ctx)
	var c *ConflictError
	if !errors.As(err, &c) || len(c.Files) != 1 || c.Files[0] != "shared/taste/SKILL.md" {
		t.Fatalf("conflict: %v", err)
	}
	if s, _ := b.Status(ctx); s.State != "conflict" {
		t.Fatalf("state after conflict: %q", s.State)
	}
	got, _ = os.ReadFile(filepath.Join(b.Root, Shared, "taste", "SKILL.md"))
	if !strings.Contains(string(got), "From b.") {
		t.Fatalf("b's file changed: %q", got)
	}
}

func TestConnectRefusesAddressesThatAreOptions(t *testing.T) {
	m := machine(t)
	for _, bad := range []string{"", "--upload-pack=touch /tmp/x", "ext::sh -c touch% /tmp/x", "a b"} {
		if err := m.Connect(context.Background(), bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestRedact(t *testing.T) {
	if got := redact("https://user:tok@github.com/o/r.git"); got != "https://github.com/o/r.git" {
		t.Fatal(got)
	}
	if got := redact("git@github.com:o/r.git"); got != "git@github.com:o/r.git" {
		t.Fatal(got)
	}
}

func TestLibraryKeyIsMadeOnRequestOrTheOwnersOwn(t *testing.T) {
	ctx := context.Background()
	m := machine(t)
	m.Keys = filepath.Join(m.Home, "keys")
	if none, err := m.PublicKey(); err != nil || none.Public != "" {
		t.Fatalf("before any: %+v %v", none, err)
	}
	a, err := m.GenerateKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := m.PublicKey()
	if !strings.HasPrefix(a.Public, "ssh-ed25519 ") || a != b || a.Own {
		t.Fatalf("keys %+v then %+v", a, b)
	}
	if _, err := m.GenerateKey(ctx); err == nil {
		t.Fatal("a second key replaced the first")
	}
	if c := m.sshCommand(); !strings.Contains(c, "-i '"+m.keyPath()+"'") || !strings.Contains(c, "StrictHostKeyChecking=accept-new") {
		t.Fatalf("ssh command: %s", c)
	}

	// The owner's own key replaces it; its public half is derived, never sent in.
	mine := filepath.Join(t.TempDir(), "mine")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "me", "-f", mine).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	priv, _ := os.ReadFile(mine)
	pub, _ := os.ReadFile(mine + ".pub")
	got, err := m.SetKey(ctx, string(priv))
	if err != nil || !got.Own || got.Public != strings.TrimSpace(string(pub)) {
		t.Fatalf("own key: %+v %v", got, err)
	}
	if again, _ := m.PublicKey(); again != got {
		t.Fatalf("after setting: %+v", again)
	}
	lines := strings.Split(strings.TrimSpace(string(priv)), "\n")
	if bare, err := m.SetKey(ctx, strings.Join(lines[1:len(lines)-1], "\n")); err != nil || bare.Public != got.Public {
		t.Fatalf("a key without its BEGIN and END lines: %+v %v", bare, err)
	}
	if _, err := m.SetKey(ctx, "not a key"); err == nil {
		t.Fatal("text that is no key was taken")
	}
	locked := filepath.Join(t.TempDir(), "locked")
	exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "secret", "-f", locked).Run()
	lb, _ := os.ReadFile(locked)
	if _, err := m.SetKey(ctx, string(lb)); err == nil || !strings.Contains(err.Error(), "passphrase") {
		t.Fatalf("a key with a passphrase: %v", err)
	}

	if err := m.RemoveKey(); err != nil {
		t.Fatal(err)
	}
	if gone, _ := m.PublicKey(); gone.Public != "" {
		t.Fatalf("after removing: %+v", gone)
	}
}

func TestExplainSkipsGitsClosingAdvice(t *testing.T) {
	got := explain("Host key verification failed.\nfatal: Could not read from remote repository.\n\nPlease make sure you have the correct access rights\nand the repository exists.\n", errors.New("exit 128"))
	if got != "the repository's host did not prove who it is to this machine" {
		t.Fatal(got)
	}
	got = explain("fatal: something odd\nPlease make sure you have the correct access rights\nand the repository exists.", errors.New("x"))
	if got != "something odd" {
		t.Fatal(got)
	}
}

func TestRefusalIsAnAccessErrorAndABadAddressIsNot(t *testing.T) {
	m := machine(t)
	// A local path that is no repository: git says it "does not appear to be a git repository",
	// which a host hiding a private repository says too.
	err := m.Connect(context.Background(), filepath.Join(t.TempDir(), "nothing.git"))
	var a *AccessError
	if !errors.As(err, &a) {
		t.Fatalf("not an access error: %v", err)
	}
	err = m.Connect(context.Background(), "git@nowhere.invalid:me/lib.git")
	if errors.As(err, &a) {
		t.Fatalf("an unreachable host counted as a refusal: %v", err)
	}
}

func TestReleaseLeavesTheSkillOnThisMachine(t *testing.T) {
	m := machine(t)
	skills := filepath.Join(m.Home, ".claude/skills")
	skill(t, skills, "taste", "Design taste.")
	if err := Adopt(m.Root, m.Home, "claude", "taste", Shared); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(filepath.Join(skills, "taste")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("after adopt, not a link: %v", err)
	}
	if err := Release(m.Root, m.Home, Shared, "taste"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(filepath.Join(skills, "taste", "SKILL.md")); err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("the skill did not come back: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.Root, Shared, "taste")); !os.IsNotExist(err) {
		t.Fatal("the library still has it")
	}
	if _, err := os.Lstat(filepath.Join(m.Home, ".codex/skills", "taste")); !os.IsNotExist(err) {
		t.Fatal("Codex still links to it")
	}
}

// A new machine that wrote its key before joining must not stop on the list of machines.
func TestMachinesListsFromBothSidesAreJoined(t *testing.T) {
	ctx := context.Background()
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@t")
	}
	remote := filepath.Join(t.TempDir(), "remote.git")
	if out, err := exec.Command("git", "init", "--bare", "-b", "main", remote).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	write := func(m *Manager, line string) {
		if err := os.MkdirAll(filepath.Dir(m.mcpPath(mcpMachines)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(m.mcpPath(mcpMachines), []byte(line+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a, b := machine(t), machine(t)
	write(a, "ssh-ed25519 AAAAa a")
	if err := a.Connect(ctx, remote); err != nil {
		t.Fatal(err)
	}
	write(b, "ssh-ed25519 AAAAb b")
	if err := b.Connect(ctx, remote); err != nil {
		t.Fatal(err)
	}
	keys := b.readMachines()
	if len(keys) != 2 {
		t.Fatalf("machines: %v", keys)
	}
}
