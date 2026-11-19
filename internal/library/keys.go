package library

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// The library's SSH key lives in Keys: one Orla makes for this machine, or the owner's own, put
// in its place. Only the public half ever leaves the machine.
const (
	keyFile = "key"
	// ownMark says the key is the owner's, not one Orla made.
	ownMark = "key.own"
)

func (m *Manager) keyPath() string { return filepath.Join(m.Keys, keyFile) }

// ownerSSH says whether GIT_SSH_COMMAND was already set when Orla started: the owner chose how
// git reaches its hosts, and Orla leaves that alone.
var _, ownerSSH = os.LookupEnv("GIT_SSH_COMMAND")

// ShareKey lets everything Orla starts (the agent's runs, terminals, automations, its own git)
// reach git hosts with the library's key, one key for everything. The key stays where it is:
// nothing is copied to ~/.ssh, and git run outside Orla does not see it.
func (m *Manager) ShareKey() {
	if ownerSSH {
		return
	}
	if _, err := os.Stat(m.keyPath()); m.Keys == "" || err != nil {
		_ = os.Unsetenv("GIT_SSH_COMMAND")
		return
	}
	// No BatchMode here, unlike syncing: in a terminal someone may answer a prompt.
	_ = os.Setenv("GIT_SSH_COMMAND", "ssh -o StrictHostKeyChecking=accept-new -o "+shellQuote("UserKnownHostsFile="+m.knownHosts())+" -i "+shellQuote(m.keyPath()))
}

// Key is the library's SSH key as the owner sees it.
type Key struct {
	Public string `json:"key"`
	// Own is true when the owner put their own key in; false for the one Orla made.
	Own bool `json:"own"`
}

// PublicKey answers the library's key; an empty one when there is none yet.
func (m *Manager) PublicKey() (Key, error) {
	if m.Keys == "" {
		return Key{}, errors.New("this Orla keeps no key of its own")
	}
	b, err := os.ReadFile(m.keyPath() + ".pub")
	if errors.Is(err, os.ErrNotExist) {
		return Key{}, nil
	}
	if err != nil {
		return Key{}, err
	}
	_, own := os.Stat(filepath.Join(m.Keys, ownMark))
	return Key{Public: strings.TrimSpace(string(b)), Own: own == nil}, nil
}

// GenerateKey makes a key for this machine, when it has none: the key the owner adds to the
// repository (on GitHub, as a deploy key with write access) to let this machine in.
func (m *Manager) GenerateKey(ctx context.Context) (Key, error) {
	if k, err := m.PublicKey(); err != nil || k.Public != "" {
		if err == nil {
			err = errors.New("this machine already has a key; remove it first")
		}
		return Key{}, err
	}
	if err := os.MkdirAll(m.Keys, 0o700); err != nil {
		return Key{}, err
	}
	host, _ := os.Hostname()
	cmd := exec.CommandContext(ctx, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "orla@"+host, "-f", m.keyPath())
	if out, err := cmd.CombinedOutput(); err != nil {
		return Key{}, fmt.Errorf("ssh-keygen: %s", strings.TrimSpace(string(out)))
	}
	m.ShareKey()
	return m.PublicKey()
}

// SetKey puts the owner's own private key in place of the library's, after checking it is one:
// for someone who uses a single key everywhere. A key with a passphrase cannot be used, since
// syncing runs with nobody to type it.
func (m *Manager) SetKey(ctx context.Context, private string) (Key, error) {
	if m.Keys == "" {
		return Key{}, errors.New("this Orla keeps no key of its own")
	}
	private = strings.TrimSpace(strings.ReplaceAll(private, "\r\n", "\n"))
	// Copied from a terminal, the BEGIN and END lines are easy to leave behind; an OpenSSH key's
	// body says what it is ("openssh-key-v1" in base64), so they are put back.
	if !strings.Contains(private, "PRIVATE KEY-----") && strings.HasPrefix(private, "b3BlbnNzaC1rZXktdjE") {
		private = "-----BEGIN OPENSSH PRIVATE KEY-----\n" + private + "\n-----END OPENSSH PRIVATE KEY-----"
	}
	private += "\n"
	if !strings.Contains(private, "PRIVATE KEY-----") {
		return Key{}, errors.New("that is not a private key: paste the whole file, from its BEGIN line to its END line")
	}
	if err := os.MkdirAll(m.Keys, 0o700); err != nil {
		return Key{}, err
	}
	tmp := m.keyPath() + ".new"
	if err := os.WriteFile(tmp, []byte(private), 0o600); err != nil {
		return Key{}, err
	}
	defer os.Remove(tmp)
	// -P "" refuses a passphrase instead of asking for one.
	out, err := exec.CommandContext(ctx, "ssh-keygen", "-y", "-P", "", "-f", tmp).CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "incorrect passphrase") {
			return Key{}, errors.New("that key has a passphrase; use one without, since syncing runs with nobody to type it")
		}
		return Key{}, errors.New("that key does not read: paste the whole file, from its BEGIN line to its END line")
	}
	pub := strings.TrimSpace(string(out))
	if err := os.WriteFile(m.keyPath()+".pub", []byte(pub+"\n"), 0o644); err != nil {
		return Key{}, err
	}
	if err := os.Rename(tmp, m.keyPath()); err != nil {
		return Key{}, err
	}
	if err := os.WriteFile(filepath.Join(m.Keys, ownMark), nil, 0o600); err != nil {
		return Key{}, err
	}
	m.ShareKey()
	return Key{Public: pub, Own: true}, nil
}

// RemoveKey deletes the library's key.
func (m *Manager) RemoveKey() error {
	if m.Keys == "" {
		return nil
	}
	var errs []error
	for _, f := range []string{keyFile, keyFile + ".pub", ownMark} {
		if err := os.Remove(filepath.Join(m.Keys, f)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	m.ShareKey()
	return errors.Join(errs...)
}

// AdoptOwnerKey fills an empty key slot with the owner's own SSH key from ~/.ssh when the
// library already lists that key as a machine's: on a new computer set up with the same key, git
// reaches the library through ~/.ssh on its own, but the sealed values (environments, MCP
// headers) open only with the key in this slot, so without this they stay locked.
func (m *Manager) AdoptOwnerKey(ctx context.Context) {
	if m.Keys == "" || m.Home == "" {
		return
	}
	if _, err := os.Stat(m.keyPath()); err == nil {
		return
	}
	enrolled, _ := m.machineLines()
	for _, name := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
		private := filepath.Join(m.Home, ".ssh", name)
		pub, err := os.ReadFile(private + ".pub")
		if err != nil {
			continue
		}
		fields := strings.Fields(string(pub))
		if len(fields) < 2 || !slices.Contains(enrolled, fields[0]+" "+fields[1]) {
			continue
		}
		b, err := os.ReadFile(private)
		if err != nil {
			continue
		}
		if _, err := m.SetKey(ctx, string(b)); err != nil {
			m.Log.Warn("the owner's key is the library's, but it cannot be used", "key", private, "err", err)
			return
		}
		m.Log.Info("using the owner's own key for the library, as the library already lists it", "key", private)
		return
	}
}
