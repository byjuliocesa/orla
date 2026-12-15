package library

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// MCPCheck is what a server answered when Orla asked it for its tools.
type MCPCheck struct {
	OK    bool   `json:"ok"`
	Tools int    `json:"tools"`
	Error string `json:"error,omitempty"`
}

// CheckMCP connects to a library server the way Claude would and counts its tools. A URL server
// is reached over HTTP; a command one is started here, asked, and stopped. SSE servers are not
// checked.
func (m *Manager) CheckMCP(ctx context.Context, name string) (MCPCheck, error) {
	m.mcpMu.Lock()
	list, err := m.readServers()
	var sec sealed
	ok := false
	if err == nil {
		sec, ok, err = m.openSecrets()
	}
	m.mcpMu.Unlock()
	if err != nil {
		return MCPCheck{}, err
	}
	var s *MCPServer
	for i := range list {
		if list[i].Name == name {
			s = &list[i]
		}
	}
	if s == nil {
		return MCPCheck{}, fmt.Errorf("the library has no server named %s", name)
	}
	if !ok && len(s.Headers)+len(s.Env) > 0 {
		return MCPCheck{}, ErrLocked
	}
	var n int
	switch s.Type {
	case "http":
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		n, err = probe(c, s.URL, sec.Servers[name].Headers)
	case "stdio":
		// The first run of a package runner may download the server, so it gets longer.
		c, cancel := context.WithTimeout(ctx, stdioWait)
		defer cancel()
		n, err = probeStdio(c, s.Command, s.Args, sec.Servers[name].Env)
	default:
		return MCPCheck{Error: "SSE servers are not checked"}, nil
	}
	if err != nil {
		return MCPCheck{Error: err.Error()}, nil
	}
	return MCPCheck{OK: true, Tools: n}, nil
}

// probe opens an MCP session over streamable HTTP and lists the tools.
func probe(ctx context.Context, url string, headers map[string]string) (int, error) {
	session := ""
	call := func(body map[string]any) (json.RawMessage, error) {
		b, _ := json.Marshal(body)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2025-06-18")
		if session != "" {
			req.Header.Set("Mcp-Session-Id", session)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return nil, errors.New("the server did not answer in 15 seconds")
			}
			return nil, errors.New("the server cannot be reached")
		}
		defer res.Body.Close()
		if sid := res.Header.Get("Mcp-Session-Id"); sid != "" {
			session = sid
		}
		switch {
		case res.StatusCode == http.StatusUnauthorized, res.StatusCode == http.StatusForbidden:
			return nil, fmt.Errorf("the server refused the key (%d)", res.StatusCode)
		case res.StatusCode == http.StatusNotFound:
			return nil, errors.New("no MCP server at that URL (404)")
		case res.StatusCode >= 300:
			return nil, fmt.Errorf("the server answered %d", res.StatusCode)
		}
		if _, notice := body["id"]; !notice {
			return nil, nil
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
			raw = firstEvent(raw)
		}
		var reply struct {
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(raw, &reply); err != nil {
			return nil, errors.New("the server's answer is not MCP")
		}
		if reply.Error != nil {
			return nil, errors.New(reply.Error.Message)
		}
		return reply.Result, nil
	}
	if _, err := call(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "orla", "version": "1"},
	}}); err != nil {
		return 0, err
	}
	if _, err := call(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}); err != nil {
		return 0, err
	}
	res, err := call(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
	if err != nil {
		return 0, err
	}
	var tools struct {
		Tools []json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(res, &tools); err != nil {
		return 0, errors.New("the server's tool list does not read")
	}
	return len(tools.Tools), nil
}

// firstEvent is the data of the first event in a server-sent stream.
func firstEvent(raw []byte) []byte {
	var data []byte
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		line := sc.Text()
		if d, ok := strings.CutPrefix(line, "data:"); ok {
			data = append(data, strings.TrimSpace(d)...)
		} else if line == "" && len(data) > 0 {
			return data
		}
	}
	return data
}

// stdioWait is how long a command server has to list its tools.
const stdioWait = 60 * time.Second

// probeStdio starts the command with the saved variables added to this process's, speaks MCP to
// it over stdin and stdout, and counts the tools.
func probeStdio(ctx context.Context, command string, args []string, env map[string]string) (int, error) {
	if _, err := exec.LookPath(command); err != nil {
		return 0, fmt.Errorf("the command %q was not found", command)
	}
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Env = os.Environ()
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	// Its own group, so stopping it reaches what a package runner started under it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	var tail lastLines
	cmd.Stderr = &tail
	in, err := cmd.StdinPipe()
	if err != nil {
		return 0, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return 0, err
	}
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("the command did not start: %w", err)
	}
	defer func() {
		_ = in.Close()
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	}()
	fail := func(err error) (int, error) {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("the server did not answer in %d seconds", int(stdioWait.Seconds()))
		} else {
			// Stderr is complete only once the command was waited for.
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			_ = cmd.Wait()
			t := tail.String()
			if t == "" {
				return 0, err
			}
			for _, v := range env {
				if v != "" {
					t = strings.ReplaceAll(t, v, "…")
				}
			}
			err = fmt.Errorf("%v: %s", err, t)
		}
		return 0, err
	}
	rd := bufio.NewReaderSize(out, 64<<10)
	send := func(body map[string]any) error {
		b, _ := json.Marshal(body)
		_, err := in.Write(append(b, '\n'))
		return err
	}
	// call sends a request and waits for the reply with its id; anything else the server
	// writes in between (logs, notifications) is skipped.
	call := func(id int, method string, params map[string]any) (json.RawMessage, error) {
		if err := send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
			return nil, errors.New("the command stopped")
		}
		for {
			line, err := rd.ReadBytes('\n')
			if len(bytes.TrimSpace(line)) > 0 {
				var reply struct {
					ID     *int            `json:"id"`
					Result json.RawMessage `json:"result"`
					Error  *struct {
						Message string `json:"message"`
					} `json:"error"`
				}
				if json.Unmarshal(line, &reply) == nil && reply.ID != nil && *reply.ID == id {
					if reply.Error != nil {
						return nil, errors.New(reply.Error.Message)
					}
					return reply.Result, nil
				}
			}
			if err != nil {
				return nil, errors.New("the command stopped before it answered")
			}
		}
	}
	if _, err := call(1, "initialize", map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "orla", "version": "1"},
	}); err != nil {
		return fail(err)
	}
	if err := send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}); err != nil {
		return fail(errors.New("the command stopped"))
	}
	res, err := call(2, "tools/list", map[string]any{})
	if err != nil {
		return fail(err)
	}
	var tools struct {
		Tools []json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(res, &tools); err != nil {
		return 0, errors.New("the server's tool list does not read")
	}
	return len(tools.Tools), nil
}

// lastLines keeps the end of what a command wrote to stderr, to say why it failed.
type lastLines struct {
	mu  sync.Mutex
	buf []byte
}

func (l *lastLines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, p...)
	if len(l.buf) > 2048 {
		l.buf = l.buf[len(l.buf)-2048:]
	}
	return len(p), nil
}

func (l *lastLines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	lines := strings.Split(strings.TrimSpace(string(l.buf)), "\n")
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	s := strings.TrimSpace(strings.Join(lines, " "))
	if len(s) > 200 {
		s = s[len(s)-200:]
	}
	return s
}
