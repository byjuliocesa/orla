package library

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecretNames(t *testing.T) {
	for name, ok := range map[string]bool{
		"CLOUDFLARE_API_TOKEN": true, "GITHUB_TOKEN": true, "_X1": true,
		"": false, "1TOKEN": false, "github_token": false, "GITHUB-TOKEN": false, "A B": false, "A=B": false, "A\n": false,
		"PATH": false, "HOME": false, "ORLA_RUN": false, "CLAUDECODE": false,
	} {
		if err := CheckSecretName(name); (err == nil) != ok {
			t.Errorf("CheckSecretName(%q) = %v, want ok %v", name, err, ok)
		}
	}
}

func TestSecretsAreSealedKeptAndTravel(t *testing.T) {
	root := t.TempDir()
	a := keyed(t, root)
	const value = "made-up-value-1"
	if err := a.SaveSecret("GITHUB_TOKEN", ""); err == nil {
		t.Fatal("a new secret was saved without a value")
	}
	if err := a.SaveSecret("GITHUB_TOKEN", value+"\n"); err != nil {
		t.Fatal(err)
	}
	if err := a.SaveSecret("CLOUDFLARE_API_TOKEN", "made-up-value-2"); err != nil {
		t.Fatal(err)
	}
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if b, _ := os.ReadFile(p); strings.Contains(string(b), "made-up-value") {
				t.Errorf("%s holds a value in the clear", p)
			}
		}
		return nil
	})

	// Empty keeps it, and saving the other kinds of secret leaves these alone.
	if err := a.SaveSecret("GITHUB_TOKEN", ""); err != nil {
		t.Fatal(err)
	}
	if err := a.SaveEnv(context.Background(), "dev", EnvInput{Values: map[string]string{"MODE": "dev"}}); err != nil {
		t.Fatal(err)
	}
	if err := a.RemoveEnv("dev"); err != nil {
		t.Fatal(err)
	}
	got, err := a.SecretValues([]string{"GITHUB_TOKEN", "MISSING"})
	if err != nil || len(got) != 1 || got["GITHUB_TOKEN"] != value {
		t.Fatalf("values: %d of them, %v", len(got), err)
	}

	// Another machine on the same library waits for its key, and reads once one that can syncs.
	b := keyed(t, root)
	list, err := b.Secrets()
	if err != nil || !list.Locked || len(list.Secrets) != 2 || list.Secrets[0].Ready {
		t.Fatalf("a new machine sees %+v, %v", list, err)
	}
	if err := b.SaveSecret("GITHUB_TOKEN", "x"); err != ErrLocked {
		t.Fatalf("a locked machine saved: %v", err)
	}
	if err := b.RemoveSecret("GITHUB_TOKEN"); err != ErrLocked {
		t.Fatalf("a locked machine removed: %v", err)
	}
	if err := b.ApplyMCP(context.Background()); err != nil {
		t.Fatal(err)
	}
	claude, _ := fakeClaude(t)
	a.Claude = claude
	if err := a.ApplyMCP(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, _ := b.SecretValues([]string{"GITHUB_TOKEN"}); got["GITHUB_TOKEN"] != value {
		t.Fatal("the new machine still cannot read the secret")
	}

	if err := a.RemoveSecret("GITHUB_TOKEN"); err != nil {
		t.Fatal(err)
	}
	if err := a.RemoveSecret("GITHUB_TOKEN"); err == nil {
		t.Fatal("removed twice")
	}
	if got, _ := b.SecretValues([]string{"GITHUB_TOKEN"}); len(got) != 0 {
		t.Fatal("a removed secret is still handed out")
	}
}
