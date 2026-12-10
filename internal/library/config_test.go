package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func linked(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Readlink(path); err != nil {
		t.Fatalf("%s is not a link", path)
	}
}

func TestConfigOffWithoutFolder(t *testing.T) {
	m := machine(t)
	write(t, filepath.Join(m.Home, ".claude/settings.json"), "{}")
	if err := LinkConfig(m.Root, m.Home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Readlink(filepath.Join(m.Home, ".claude/settings.json")); err == nil {
		t.Fatal("linked without config/claude in the library")
	}
}

func TestConfigAdoptsThenTravels(t *testing.T) {
	// The first machine holds the setup: it moves into the library.
	a := machine(t)
	if err := os.MkdirAll(filepath.Join(a.Root, "config/claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(a.Home, ".claude/projects", projectFolder(a.Home))
	write(t, filepath.Join(a.Home, ".claude/settings.json"), `{"a":1}`)
	write(t, filepath.Join(proj, "memory/MEMORY.md"), "home memory")
	write(t, filepath.Join(proj+"-work-api", "memory/x.md"), "api memory")
	write(t, filepath.Join(a.Home, ".claude/projects/-tmp/memory/y.md"), "tmp memory")
	if err := LinkConfig(a.Root, a.Home); err != nil {
		t.Fatal(err)
	}
	linked(t, filepath.Join(a.Home, ".claude/settings.json"))
	linked(t, filepath.Join(proj, "memory"))
	if got := read(t, filepath.Join(a.Root, "config/claude/memory/~/MEMORY.md")); got != "home memory" {
		t.Fatalf("home memory = %q", got)
	}
	if got := read(t, filepath.Join(a.Root, "config/claude/memory/~-work-api/x.md")); got != "api memory" {
		t.Fatalf("project memory = %q", got)
	}
	if _, err := os.Stat(filepath.Join(a.Root, "config/claude/memory/~-tmp")); err == nil {
		t.Fatal("a project outside home went into the library")
	}

	// Claude writes through the link: the library has it.
	write(t, filepath.Join(proj, "memory/new.md"), "learned")
	if got := read(t, filepath.Join(a.Root, "config/claude/memory/~/new.md")); got != "learned" {
		t.Fatalf("new memory = %q", got)
	}

	// Claude replaces settings.json instead of writing through the link: the new file wins.
	s := filepath.Join(a.Home, ".claude/settings.json")
	if err := os.Remove(s); err != nil {
		t.Fatal(err)
	}
	write(t, s, `{"a":2}`)
	if err := LinkConfig(a.Root, a.Home); err != nil {
		t.Fatal(err)
	}
	linked(t, s)
	if got := read(t, filepath.Join(a.Root, "config/claude/settings.json")); got != `{"a":2}` {
		t.Fatalf("settings after rewrite = %q", got)
	}

	// A second machine, another home, its own old settings and an empty memory: the library wins,
	// the old file is kept aside, and the project's memory follows the new home.
	b := machine(t)
	if err := os.Rename(a.Root, b.Root); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(b.Home, ".claude/settings.json"), `{"old":true}`)
	bproj := filepath.Join(b.Home, ".claude/projects", projectFolder(b.Home)+"-work-api")
	if err := os.MkdirAll(filepath.Join(bproj, "memory"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := LinkConfig(b.Root, b.Home); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(b.Home, ".claude/settings.json")); got != `{"a":2}` {
		t.Fatalf("settings on b = %q", got)
	}
	if got := read(t, filepath.Join(bproj, "memory/x.md")); got != "api memory" {
		t.Fatalf("memory on b = %q", got)
	}
	items, _ := os.ReadDir(filepath.Join(b.Home, ".claude"))
	kept := false
	for _, it := range items {
		if strings.HasPrefix(it.Name(), "settings.json.orla-") {
			kept = true
		}
	}
	if !kept {
		t.Fatal("b's old settings were not kept aside")
	}
}

func TestConfigMergesMemoriesBothMachinesHad(t *testing.T) {
	m := machine(t)
	write(t, filepath.Join(m.Root, "config/claude/memory/~/a.md"), "from library")
	mem := filepath.Join(m.Home, ".claude/projects", projectFolder(m.Home), "memory")
	write(t, filepath.Join(mem, "a.md"), "local a")
	write(t, filepath.Join(mem, "b.md"), "local b")
	if err := LinkConfig(m.Root, m.Home); err != nil {
		t.Fatal(err)
	}
	linked(t, mem)
	if got := read(t, filepath.Join(mem, "a.md")); got != "from library" {
		t.Fatalf("a = %q", got)
	}
	if got := read(t, filepath.Join(mem, "b.md")); got != "local b" {
		t.Fatalf("b = %q", got)
	}
}
