package library

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeClaude records each `claude mcp` call in a file and answers the script's path.
func fakeClaude(t *testing.T) (func() string, string) {
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	exe := filepath.Join(dir, "claude")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + log + "\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return func() string { return exe }, log
}

func keyed(t *testing.T, root string) *Manager {
	t.Helper()
	data := t.TempDir()
	m := &Manager{Root: root, Home: t.TempDir(), Settings: filepath.Join(data, "library.json"), Keys: filepath.Join(data, "ssh")}
	if _, err := m.GenerateKey(context.Background()); err != nil {
		t.Skip("ssh-keygen:", err)
	}
	return m
}

func TestMCPSecretsTravelEncrypted(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	a := keyed(t, root)
	claude, calls := fakeClaude(t)
	a.Claude = claude

	err := a.SaveMCP(ctx, MCPInput{Name: "tracker", Type: "http", URL: "https://work.example/v1/mcp", Headers: map[string]string{"Authorization": "Bearer s3cret"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{mcpServers, mcpSecrets, mcpMachines} {
		b, err := os.ReadFile(a.mcpPath(f))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "s3cret") {
			t.Fatalf("%s holds the token in the clear", f)
		}
	}
	got, _ := os.ReadFile(calls)
	if !strings.Contains(string(got), `add-json -s user tracker {"headers":{"Authorization":"Bearer s3cret"},"type":"http","url":"https://work.example/v1/mcp"}`) {
		t.Fatalf("claude was told:\n%s", got)
	}

	// An empty value keeps the saved one.
	if err := a.SaveMCP(ctx, MCPInput{Name: "tracker", Type: "http", URL: "https://work.example/v2/mcp", Headers: map[string]string{"Authorization": ""}}); err != nil {
		t.Fatal(err)
	}
	sec, ok, err := a.openSecrets()
	if err != nil || !ok || sec.Servers["tracker"].Headers["Authorization"] != "Bearer s3cret" {
		t.Fatalf("kept value: %+v %v %v", sec, ok, err)
	}

	// A second machine with its own key cannot read the values until the first opens them to it.
	b := keyed(t, root)
	if err := b.enroll(); err != nil {
		t.Fatal(err)
	}
	if list, _ := b.MCP(ctx); !list.Locked || list.Servers[0].State != "locked" {
		t.Fatalf("second machine before: %+v", list)
	}
	if err := a.ApplyMCP(ctx); err != nil {
		t.Fatal(err)
	}
	if list, _ := b.MCP(ctx); list.Locked {
		t.Fatalf("second machine after: %+v", list)
	}

	if err := a.RemoveMCP(ctx, "tracker"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.mcpPath(mcpSecrets)); !os.IsNotExist(err) {
		t.Fatal("secrets.age outlived its last server")
	}
}

func TestEnrollListsEachMachineOnce(t *testing.T) {
	m := keyed(t, t.TempDir())
	for range 3 {
		if err := m.enroll(); err != nil {
			t.Fatal(err)
		}
	}
	// A file already holding the key twice is set straight.
	b, _ := os.ReadFile(m.mcpPath(mcpMachines))
	_ = os.WriteFile(m.mcpPath(mcpMachines), append(b, b...), 0o644)
	if err := m.enroll(); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(m.mcpPath(mcpMachines))
	if n := strings.Count(string(b), "\n"); n != 1 {
		t.Fatalf("machines has %d lines:\n%s", n, b)
	}
}

func TestProbeCountsTools(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var m struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&m)
		w.Header().Set("Mcp-Session-Id", "s1")
		switch m.Method {
		case "initialize":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{}}\n\n")
		case "tools/list":
			if r.Header.Get("Mcp-Session-Id") != "s1" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"a"},{"name":"b"}]}}`)
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	defer srv.Close()
	n, err := probe(context.Background(), srv.URL, map[string]string{"Authorization": "Bearer k"})
	if err != nil || n != 2 {
		t.Fatalf("probe = %d, %v", n, err)
	}
	if _, err := probe(context.Background(), srv.URL, nil); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("without the key: %v", err)
	}
}

func TestShareKeyHandsTheLibraryKeyToGit(t *testing.T) {
	if ownerSSH {
		t.Skip("GIT_SSH_COMMAND is set here; Orla leaves it alone")
	}
	t.Setenv("GIT_SSH_COMMAND", "")
	m := keyed(t, t.TempDir()) // GenerateKey shares it
	if got := os.Getenv("GIT_SSH_COMMAND"); !strings.Contains(got, m.keyPath()) {
		t.Fatalf("GIT_SSH_COMMAND = %q", got)
	}
	if err := m.RemoveKey(); err != nil {
		t.Fatal(err)
	}
	if _, set := os.LookupEnv("GIT_SSH_COMMAND"); set {
		t.Fatal("the removed key is still shared")
	}
}

// A new machine set up with the owner's key in ~/.ssh, which the library already lists, opens the
// sealed values without the owner putting the key in again; a key the library does not list is
// left alone.
func TestAdoptOwnerKeyTheLibraryLists(t *testing.T) {
	root, home, data := t.TempDir(), t.TempDir(), t.TempDir()
	ssh := filepath.Join(home, ".ssh")
	_ = os.MkdirAll(ssh, 0o700)
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", filepath.Join(ssh, "id_ed25519")).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	m := &Manager{Root: root, Home: home, Keys: filepath.Join(data, "ssh"), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}

	m.AdoptOwnerKey(context.Background())
	if k, _ := m.PublicKey(); k.Public != "" {
		t.Fatal("took a key the library does not list")
	}

	pub, _ := os.ReadFile(filepath.Join(ssh, "id_ed25519.pub"))
	_ = os.MkdirAll(filepath.Dir(m.mcpPath(mcpMachines)), 0o755)
	_ = os.WriteFile(m.mcpPath(mcpMachines), pub, 0o644)
	m.AdoptOwnerKey(context.Background())
	k, _ := m.PublicKey()
	if !k.Own || !strings.HasPrefix(string(pub), k.Public[:40]) {
		t.Fatalf("key after adopting = %+v", k)
	}
}

// fakeStdioServer writes a script that answers MCP over stdin and stdout, but only when TOKEN
// is "k", and returns its path.
func fakeStdioServer(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "server")
	script := `#!/bin/sh
[ "$TOKEN" = k ] || { echo "bad token" >&2; exit 3; }
echo "starting" >&2
while read line; do
  case "$line" in
    *'"initialize"'*) echo '{"jsonrpc":"2.0","id":1,"result":{}}' ;;
    *'"tools/list"'*) echo '{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"a"},{"name":"b"},{"name":"c"}]}}' ;;
  esac
done
`
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestProbeStdioCountsTools(t *testing.T) {
	exe := fakeStdioServer(t)
	n, err := probeStdio(context.Background(), exe, []string{"stdio"}, map[string]string{"TOKEN": "k"})
	if err != nil || n != 3 {
		t.Fatalf("probe = %d, %v", n, err)
	}
	_, err = probeStdio(context.Background(), exe, nil, map[string]string{"TOKEN": "nope"})
	if err == nil || !strings.Contains(err.Error(), "bad token") {
		t.Fatalf("with a wrong value: %v", err)
	}
	_, err = probeStdio(context.Background(), "orla-no-such-command", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "was not found") {
		t.Fatalf("missing command: %v", err)
	}
}

func TestMCPCommandServerKeepsVariablesSealed(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	a := keyed(t, root)
	claude, calls := fakeClaude(t)
	a.Claude = claude
	exe := fakeStdioServer(t)

	in := MCPInput{Name: "deploys", Type: "stdio", Command: exe, Args: []string{"tool@latest", "stdio"}, Env: map[string]string{"TOKEN": "k", "BASE_URL": "https://deploys.example"}}
	if err := a.SaveMCP(ctx, in); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{mcpServers, mcpSecrets, mcpMachines} {
		b, _ := os.ReadFile(a.mcpPath(f))
		if strings.Contains(string(b), "deploys.example") {
			t.Fatalf("%s holds a variable's value in the clear", f)
		}
	}
	b, _ := os.ReadFile(a.mcpPath(mcpServers))
	if !strings.Contains(string(b), `"BASE_URL"`) || !strings.Contains(string(b), `"TOKEN"`) {
		t.Fatalf("servers.json lost the variable names:\n%s", b)
	}
	got, _ := os.ReadFile(calls)
	want := `add-json -s user deploys {"args":["tool@latest","stdio"],"command":"` + exe + `","env":{"BASE_URL":"https://deploys.example","TOKEN":"k"},"type":"stdio"}`
	if !strings.Contains(string(got), want) {
		t.Fatalf("claude was told:\n%s\nwant %s", got, want)
	}

	// Checked with the saved values, which the form never gets back.
	c, err := a.CheckMCP(ctx, "deploys")
	if err != nil || !c.OK || c.Tools != 3 {
		t.Fatalf("check = %+v, %v", c, err)
	}

	// An empty value keeps the saved one; a variable left out is dropped.
	in.Env = map[string]string{"TOKEN": ""}
	if err := a.SaveMCP(ctx, in); err != nil {
		t.Fatal(err)
	}
	sec, _, _ := a.openSecrets()
	if v := sec.Servers["deploys"].Env; len(v) != 1 || v["TOKEN"] != "k" {
		t.Fatalf("env after edit: %v", v)
	}

	// Another machine gets it once the first opens the library to it, and sets it up in its Claude.
	other := keyed(t, root)
	if err := other.enroll(); err != nil {
		t.Fatal(err)
	}
	if err := a.ApplyMCP(ctx); err != nil {
		t.Fatal(err)
	}
	var otherCalls string
	other.Claude, otherCalls = fakeClaude(t)
	if err := other.ApplyMCP(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(otherCalls)
	if !strings.Contains(string(got), `add-json -s user deploys {"args":["tool@latest","stdio"],"command":"`+exe+`","env":{"TOKEN":"k"},"type":"stdio"}`) {
		t.Fatalf("second machine's claude was told:\n%s", got)
	}
}

func TestAdoptCommandServer(t *testing.T) {
	ctx := context.Background()
	a := keyed(t, t.TempDir())
	a.Claude, _ = fakeClaude(t)
	cfg := `{"mcpServers":{"deploys":{"type":"stdio","command":"npx","args":["tool@latest","stdio"],"env":{"API_TOKEN":"s3cret"}}}}`
	if err := os.WriteFile(filepath.Join(a.Home, ".claude.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if list, _ := a.MCP(ctx); len(list.Outside) != 1 || list.Outside[0].Command != "npx" || len(list.Outside[0].Env) != 1 {
		t.Fatalf("outside: %+v", list.Outside)
	}
	if err := a.AdoptMCP(ctx, "deploys"); err != nil {
		t.Fatal(err)
	}
	sec, _, _ := a.openSecrets()
	if sec.Servers["deploys"].Env["API_TOKEN"] != "s3cret" {
		t.Fatalf("adopted env: %+v", sec.Servers)
	}
	b, _ := os.ReadFile(a.mcpPath(mcpServers))
	if strings.Contains(string(b), "s3cret") {
		t.Fatal("servers.json holds the value")
	}
}
