package acpcmd

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

const acpSecret = "sk-acp-secret-123456"

type acpEnv struct {
	ws     string
	server *httptest.Server
}

func setupACP(t *testing.T) *acpEnv {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	passFile := filepath.Join(t.TempDir(), "passphrase")
	if err := os.WriteFile(passFile, []byte("acp-test-passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GG_VAULT_PASSPHRASE_FILE", passFile)
	env := &acpEnv{ws: t.TempDir()}
	if err := os.WriteFile(filepath.Join(env.ws, "note.txt"), []byte("secret file body\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+acpSecret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		lastRole, userText := "", ""
		for _, m := range body.Messages {
			if s, ok := m.Content.(string); ok {
				if m.Role == "user" {
					userText = s
				}
				lastRole = m.Role
			}
		}
		usage := `"usage":{"prompt_tokens":100,"completion_tokens":20}`
		var content string
		if lastRole == "tool" {
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"final answer"},"finish_reason":"stop"}],`+usage+`}`)
			return
		}
		if strings.Contains(userText, "read file") {
			content = `{"choices":[{"message":{"content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"note.txt\"}"}}]},"finish_reason":"tool_calls"}],` + usage + `}`
		} else {
			content = `{"choices":[{"message":{"content":"hello acp"},"finish_reason":"stop"}],` + usage + `}`
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, content)
	}))
	t.Cleanup(env.server.Close)
	v, err := vault.New(vault.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Unlock(nil); err != nil {
		t.Fatal(err)
	}
	key, err := v.AddKey(vault.AddKeyInput{Provider: "openai", Secret: acpSecret, BaseURL: env.server.URL})
	if err != nil {
		t.Fatal(err)
	}
	reg, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Upsert(daemon.ModelProfile{
		ID: "openai/test-model", Label: "T", ProviderAdapter: "openai", VaultKeyID: key.KeyID, ModelSlug: "test-model",
		Capabilities: daemon.ModelCapabilities{Tools: true}, PricingPer1MTokensUSD: daemon.PricingPer1M{Input: 1, Output: 2},
	}); err != nil {
		t.Fatal(err)
	}
	return env
}

type acpClient struct {
	t      *testing.T
	in     *io.PipeWriter
	lines  chan string
	mu     sync.Mutex
	nextID int
}

func startACP(t *testing.T, env *acpEnv) (*acpClient, chan int) {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan int, 1)
	go func() {
		var errBuf bytes.Buffer
		done <- Run(nil, env.ws, inR, outW, &errBuf)
		_ = outW.Close()
	}()
	c := &acpClient{t: t, in: inW, lines: make(chan string, 128)}
	go func() {
		sc := bufio.NewScanner(outR)
		sc.Buffer(make([]byte, 64*1024), 16<<20)
		for sc.Scan() {
			c.lines <- sc.Text()
		}
		close(c.lines)
	}()
	return c, done
}

func (c *acpClient) sendRaw(v any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, err := json.Marshal(v)
	if err != nil {
		c.t.Fatal(err)
	}
	if _, err := c.in.Write(append(b, '\n')); err != nil {
		c.t.Fatal(err)
	}
}

func (c *acpClient) next() map[string]any {
	c.t.Helper()
	select {
	case line, ok := <-c.lines:
		if !ok {
			c.t.Fatal("server closed stdout")
		}
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			c.t.Fatalf("invalid json line %q: %v", line, err)
		}
		return msg
	case <-time.After(5 * time.Second):
		c.t.Fatal("timeout waiting for ACP message")
		return nil
	}
}

func (c *acpClient) request(method string, params any) map[string]any {
	c.t.Helper()
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	c.mu.Unlock()
	c.sendRaw(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	for {
		msg := c.next()
		if respID, ok := msg["id"].(float64); ok && int(respID) == id {
			return msg
		}
		if msg["method"] == "session/request_permission" {
			// Not expected for read-only-free requests; reject defensively.
			c.sendRaw(map[string]any{"jsonrpc": "2.0", "id": msg["id"], "result": map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}})
		}
	}
}

func TestACPProtocolFlow(t *testing.T) {
	env := setupACP(t)
	c, done := startACP(t, env)
	finished := false
	defer func() {
		if !finished {
			_ = c.in.Close()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
			}
		}
	}()

	initResp := c.request("initialize", map[string]any{})
	res := initResp["result"].(map[string]any)
	if res["protocolVersion"].(float64) != 1 || res["agentInfo"].(map[string]any)["name"] != "gandhi-gravity" {
		t.Fatalf("initialize = %+v", initResp)
	}
	newResp := c.request("session/new", map[string]any{"cwd": env.ws, "model": "openai/test-model"})
	sid, _ := newResp["result"].(map[string]any)["sessionId"].(string)
	if sid == "" {
		t.Fatalf("session/new = %+v", newResp)
	}
	// Prompt with plain text response; expect agent_message_chunk notification then result.
	c.sendRaw(map[string]any{"jsonrpc": "2.0", "id": 100, "method": "session/prompt", "params": map[string]any{
		"sessionId": sid, "prompt": []map[string]any{{"type": "text", "text": "say hello"}},
	}})
	sawChunk, sawPermission := false, false
	var promptResp map[string]any
	for promptResp == nil {
		msg := c.next()
		if msg["method"] == "session/request_permission" {
			sawPermission = true
		}
		if msg["method"] == "session/update" {
			u := msg["params"].(map[string]any)["update"].(map[string]any)
			if u["sessionUpdate"] == "agent_message_chunk" {
				sawChunk = true
			}
		}
		if id, ok := msg["id"].(float64); ok && int(id) == 100 {
			promptResp = msg
		}
	}
	if !sawChunk || sawPermission {
		t.Fatalf("simple prompt notifications chunk=%v perm=%v", sawChunk, sawPermission)
	}
	result := promptResp["result"].(map[string]any)
	if result["stopReason"] != "end_turn" || result["model"] != "openai/test-model" || result["costUsd"].(float64) != 0.00014 {
		t.Fatalf("prompt result = %+v", result)
	}
	usage := result["usage"].(map[string]any)
	if usage["inputTokens"].(float64) != 100 || usage["outputTokens"].(float64) != 20 {
		t.Fatalf("usage = %+v", usage)
	}

	// Tool call asks permission; client allows once.
	c.sendRaw(map[string]any{"jsonrpc": "2.0", "id": 101, "method": "session/prompt", "params": map[string]any{"sessionId": sid, "prompt": "read file"}})
	var permID any
	var updates []string
	var toolResp map[string]any
	for toolResp == nil {
		msg := c.next()
		switch msg["method"] {
		case "session/request_permission":
			permID = msg["id"]
			params := msg["params"].(map[string]any)
			if params["sessionId"] != sid || len(params["options"].([]any)) != 3 {
				t.Fatalf("permission params = %+v", params)
			}
			c.sendRaw(map[string]any{"jsonrpc": "2.0", "id": permID, "result": map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow_once"}}})
		case "session/update":
			u := msg["params"].(map[string]any)["update"].(map[string]any)
			updates = append(updates, u["sessionUpdate"].(string))
			if u["sessionUpdate"] == "agent_message_chunk" && u["content"].(map[string]any)["text"] != "final answer" {
				t.Fatalf("chunk = %+v", u)
			}
		}
		if id, ok := msg["id"].(float64); ok && int(id) == 101 {
			toolResp = msg
		}
	}
	if permID == nil {
		t.Fatal("expected permission request")
	}
	joined := strings.Join(updates, ",")
	if !strings.Contains(joined, "tool_call") || !strings.Contains(joined, "tool_call_update") || !strings.Contains(joined, "agent_message_chunk") {
		t.Fatalf("updates = %v", updates)
	}
	if toolResp["result"].(map[string]any)["stopReason"] != "end_turn" {
		t.Fatalf("tool prompt = %+v", toolResp)
	}

	// Fork, load, unknown method, error mapping.
	forkResp := c.request("session/fork", map[string]any{"sessionId": sid})
	forkID, _ := forkResp["result"].(map[string]any)["sessionId"].(string)
	if forkID == "" || forkID == sid {
		t.Fatalf("fork = %+v", forkResp)
	}
	loadResp := c.request("session/load", map[string]any{"sessionId": sid})
	if loadResp["result"].(map[string]any)["sessionId"] != sid {
		t.Fatalf("load = %+v", loadResp)
	}
	unknown := c.request("no/such", map[string]any{})
	if unknown["error"].(map[string]any)["code"].(float64) != -32601 {
		t.Fatalf("unknown = %+v", unknown)
	}
	badCwd := c.request("session/new", map[string]any{"cwd": t.TempDir()})
	if badCwd["error"] == nil {
		t.Fatalf("bad cwd = %+v", badCwd)
	}
	_ = c.in.Close()
	select {
	case code := <-done:
		finished = true
		if code != 0 {
			t.Fatalf("Run exit=%d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not exit on EOF")
	}
}

func TestACPOversizedMessageRejected(t *testing.T) {
	env := setupACP(t)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan int, 1)
	go func() {
		done <- Run(nil, env.ws, inR, outW, io.Discard)
		_ = outW.Close()
	}()
	go func() {
		_, _ = io.Copy(io.Discard, outR)
	}()
	go func() {
		_, _ = inW.Write([]byte(strings.Repeat("x", maxACPMessageBytes+10) + "\n"))
		_ = inW.Close()
	}()
	select {
	case code := <-done:
		if code != 1 {
			t.Fatalf("oversized input exit=%d want 1", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timeout waiting for oversized message rejection")
	}
}
