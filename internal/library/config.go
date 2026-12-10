package library

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Config holds Claude Code's own setup, so a new machine starts with the same instructions,
// settings and memories, and what Claude writes later lands in the library:
//
//	config/claude/CLAUDE.md          ~/.claude/CLAUDE.md
//	config/claude/settings.json      ~/.claude/settings.json
//	config/claude/hooks/             ~/.claude/hooks
//	config/claude/memory/<project>/  ~/.claude/projects/<project's folder>/memory
//
// <project> is the project's folder relative to the home folder ("~" for the home itself,
// "~-work-api" for ~/work/api), so memories follow a project to a machine whose home differs.
// The folder config/claude existing is the owner's opt-in: Orla never creates it.
const Config = "config"

// configItems are the files and folders linked from config/claude, by their path under ~/.claude.
var configItems = []string{"CLAUDE.md", "settings.json", "hooks"}

const memoryDir = "memory"

// configState is what this machine linked before, kept outside the library. A linked path that
// turns into a plain file was rewritten by Claude, so its content is the newest; a path never
// linked that holds a file is this machine's old setup, which the library replaces.
type configState struct {
	Linked map[string]bool `json:"linked"`
}

func configStatePath(home string) string { return filepath.Join(home, ".claude", "orla-config.json") }

func readConfigState(home string) configState {
	s := configState{Linked: map[string]bool{}}
	if b, err := os.ReadFile(configStatePath(home)); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	if s.Linked == nil {
		s.Linked = map[string]bool{}
	}
	return s
}

func writeConfigState(home string, s configState) error {
	b, _ := json.MarshalIndent(s, "", "  ")
	return os.WriteFile(configStatePath(home), b, 0o600)
}

// nonWord is what Claude Code turns into "-" when it names a project's folder after its path.
var nonWord = regexp.MustCompile(`[^A-Za-z0-9]`)

func projectFolder(path string) string { return nonWord.ReplaceAllString(path, "-") }

// configMu keeps a status read and a sync from moving the same files at once.
var configMu sync.Mutex

// LinkConfig links Claude's setup with the library, when the library holds config/claude.
func LinkConfig(root, home string) error {
	configMu.Lock()
	defer configMu.Unlock()
	src := filepath.Join(root, Config, "claude")
	if fi, err := os.Stat(src); err != nil || !fi.IsDir() {
		return nil
	}
	claude := filepath.Join(home, ".claude")
	if _, err := os.Stat(claude); err != nil {
		return nil // Claude Code is not on this machine
	}
	st := readConfigState(home)
	var errs []error
	for _, it := range configItems {
		if err := linkConfig(filepath.Join(src, it), filepath.Join(claude, it), st); err != nil {
			errs = append(errs, err)
		}
	}
	if err := linkMemories(filepath.Join(src, memoryDir), home, st); err != nil {
		errs = append(errs, err)
	}
	if err := writeConfigState(home, st); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// linkMemories links every project's memory folder both ways: the library's to this machine, and
// this machine's that the library lacks into it.
func linkMemories(lib, home string, st configState) error {
	projects := filepath.Join(home, ".claude", "projects")
	prefix := projectFolder(home)
	var errs []error
	// This machine's memories, adopted when the library has none for that project.
	items, _ := os.ReadDir(projects)
	for _, it := range items {
		name := it.Name()
		if !it.IsDir() || (name != prefix && !strings.HasPrefix(name, prefix+"-")) {
			continue // a project outside the home folder, such as /tmp, stays on this machine
		}
		dst := filepath.Join(projects, name, memoryDir)
		if !hasFiles(dst) {
			continue
		}
		key := "~" + strings.TrimPrefix(name, prefix)
		if err := linkConfig(filepath.Join(lib, key), dst, st); err != nil {
			errs = append(errs, err)
		}
	}
	// The library's memories, for projects this machine has not opened yet.
	keys, _ := os.ReadDir(lib)
	for _, k := range keys {
		if !k.IsDir() || !strings.HasPrefix(k.Name(), "~") {
			continue
		}
		dst := filepath.Join(projects, prefix+strings.TrimPrefix(k.Name(), "~"), memoryDir)
		if err := linkConfig(filepath.Join(lib, k.Name()), dst, st); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// linkConfig makes dst a link to src. What is at dst decides first:
//   - the link already: nothing to do;
//   - a file or folder the library lacks: it moves into the library;
//   - a plain file where Orla linked before: Claude rewrote it, so it replaces the library's;
//   - a folder where Orla linked before, or anything Orla never linked: the library's wins, and
//     what was here is kept beside it as <name>.orla-<time>, folders merged first.
func linkConfig(src, dst string, st configState) error {
	if cur, err := os.Readlink(dst); err == nil {
		if cur == src {
			st.Linked[dst] = true
			return nil
		}
		return fmt.Errorf("%s links elsewhere, to %s", dst, cur)
	}
	_, libErr := os.Lstat(src)
	inLib := libErr == nil
	fi, err := os.Lstat(dst)
	here := err == nil
	switch {
	case !here && !inLib:
		return nil
	case here && fi.IsDir() && !hasFiles(dst):
		if err := os.Remove(dst); err != nil {
			return err
		}
	case here && !inLib:
		if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
			return err
		}
		if err := os.Rename(dst, src); err != nil {
			return err
		}
	case here && !fi.IsDir() && st.Linked[dst]:
		if err := os.Rename(dst, src); err != nil {
			return err
		}
	case here:
		if fi.IsDir() {
			if err := mergeMissing(dst, src); err != nil {
				return err
			}
		}
		if err := os.Rename(dst, dst+".orla-"+time.Now().Format("20060102-150405")); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Symlink(src, dst); err != nil {
		return err
	}
	st.Linked[dst] = true
	return nil
}

// mergeMissing copies into dst the files of src it does not have; dst keeps its own.
func mergeMissing(src, dst string) error {
	items, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, it := range items {
		if it.IsDir() {
			continue
		}
		to := filepath.Join(dst, it.Name())
		if _, err := os.Lstat(to); err == nil {
			continue
		}
		if err := copyFile(filepath.Join(src, it.Name()), to); err != nil {
			return err
		}
	}
	return nil
}

func hasFiles(dir string) bool {
	items, err := os.ReadDir(dir)
	return err == nil && len(items) > 0
}
