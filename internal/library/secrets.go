package library

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/byjuliocesa/orla/internal/childenv"
)

// Secrets are single tokens, each handed as an environment variable to the sessions the owner
// turns it on for. The library keeps their names in the clear and their values sealed:
//
//	secrets/secrets.json  the names
//	mcp/secrets.age       the values, beside the MCP servers' and the environments'
const (
	SecretsDir  = "secrets"
	secretsFile = "secrets.json"
)

// Secret is one token as the owner sees it, never with its value.
type Secret struct {
	Name string `json:"name"`
	// Ready is false when this machine has no value to hand out: it cannot read it yet, or a
	// machine with an Orla from before secrets sealed the file again without it.
	Ready bool `json:"ready"`
}

// SecretList is what the Secrets tab shows.
type SecretList struct {
	Secrets []Secret `json:"secrets"`
	Locked  bool     `json:"locked"`
}

var secretName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// CheckSecretName says why a name cannot be a secret's, or nil.
func CheckSecretName(name string) error {
	if !secretName.MatchString(name) {
		return errors.New("a name uses A-Z, 0-9 and _ only, and does not start with a digit")
	}
	// These are the run's own: a secret by that name would break it, or be dropped from it.
	if name == "PATH" || name == "HOME" || strings.HasPrefix(name, "ORLA_") || len(childenv.Clean([]string{name + "="})) == 0 {
		return fmt.Errorf("%s is reserved", name)
	}
	return nil
}

func (m *Manager) secretsPath() string { return filepath.Join(m.Root, SecretsDir, secretsFile) }

func (m *Manager) readSecretNames() ([]string, error) {
	b, err := os.ReadFile(m.secretsPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f struct {
		Secrets []string `json:"secrets"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(SecretsDir, secretsFile), err)
	}
	return f.Secrets, nil
}

func (m *Manager) writeSecretNames(names []string) error {
	slices.Sort(names)
	b, _ := json.MarshalIndent(struct {
		Secrets []string `json:"secrets"`
	}{names}, "", "  ")
	return writeFile(m.secretsPath(), append(b, '\n'), 0o644)
}

// Secrets lists the secrets by name.
func (m *Manager) Secrets() (SecretList, error) {
	m.mcpMu.Lock()
	defer m.mcpMu.Unlock()
	out := SecretList{Secrets: []Secret{}}
	names, err := m.readSecretNames()
	if err != nil {
		return out, err
	}
	sec, ok, err := m.openSecrets()
	if err != nil {
		return out, err
	}
	out.Locked = !ok
	for _, n := range names {
		_, has := sec.Secrets[n]
		out.Secrets = append(out.Secrets, Secret{Name: n, Ready: has})
	}
	return out, nil
}

// SaveSecret adds a secret or replaces its value. An empty value keeps the one saved before.
func (m *Manager) SaveSecret(name, value string) error {
	if err := CheckSecretName(name); err != nil {
		return err
	}
	value = strings.TrimSpace(value) // a token copied with its line break
	if strings.ContainsRune(value, 0) {
		return errors.New("the value cannot hold a null character")
	}
	m.mcpMu.Lock()
	defer m.mcpMu.Unlock()
	if m.own() == "" {
		return errors.New("the library has no key yet; set one in the library's sync menu")
	}
	if err := m.enroll(); err != nil {
		return err
	}
	sec, ok, err := m.openSecrets()
	if err != nil {
		return err
	}
	if !ok {
		return ErrLocked
	}
	if value == "" {
		if _, has := sec.Secrets[name]; !has {
			return errors.New("a value is needed")
		}
		return nil
	}
	names, err := m.readSecretNames()
	if err != nil {
		return err
	}
	sec.Secrets[name] = value
	if err := m.seal(sec); err != nil {
		return err
	}
	if slices.Contains(names, name) {
		return nil
	}
	return m.writeSecretNames(append(names, name))
}

// RemoveSecret deletes a secret from the library.
func (m *Manager) RemoveSecret(name string) error {
	m.mcpMu.Lock()
	defer m.mcpMu.Unlock()
	names, err := m.readSecretNames()
	if err != nil {
		return err
	}
	if !slices.Contains(names, name) {
		return fmt.Errorf("the library has no secret named %s", name)
	}
	sec, ok, err := m.openSecrets()
	if err != nil {
		return err
	}
	if !ok {
		return ErrLocked
	}
	if _, has := sec.Secrets[name]; has {
		delete(sec.Secrets, name)
		if err := m.seal(sec); err != nil {
			return err
		}
	}
	return m.writeSecretNames(slices.DeleteFunc(names, func(n string) bool { return n == name }))
}

// SecretValues are the values of the named secrets. Those this machine cannot hand out are left
// out: the run goes on without them.
func (m *Manager) SecretValues(names []string) (map[string]string, error) {
	m.mcpMu.Lock()
	defer m.mcpMu.Unlock()
	kept, err := m.readSecretNames()
	if err != nil {
		return nil, err
	}
	sec, _, err := m.openSecrets()
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, n := range names {
		// The names file is the one merged line by line, so it decides what still exists; and it
		// comes from a repository, so a name is checked again before it reaches a process.
		if v, has := sec.Secrets[n]; has && slices.Contains(kept, n) && CheckSecretName(n) == nil {
			out[n] = v
		}
	}
	return out, nil
}
