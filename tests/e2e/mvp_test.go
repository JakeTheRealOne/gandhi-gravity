package e2e

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const testKey = "sk-e2e-fake-secret-123456"

type env struct {
	t    *testing.T
	bin  string
	home string
	ws   string
}

func setup(t *testing.T) *env {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	binName := "gg-test-bin"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	bin := filepath.Join(t.TempDir(), binName)
	build := exec.Command("go", "build", "-o", bin, "./packages/cli/cmd/gg")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	home := t.TempDir()
	ws := t.TempDir()
	pass := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(pass, []byte("e2e-passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GG_VAULT_PASSPHRASE_FILE", pass)
	t.Setenv("GG_OFFLINE", "")
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", ws}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q")
	git("config", "user.email", "e2e@example.com")
	git("config", "user.name", "E2E")
	if err := os.WriteFile(filepath.Join(ws, "app.go"), []byte("package app\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "app.go")
	git("commit", "-qm", "init")
	return &env{t: t, bin: bin, home: home, ws: ws}
}

func (e *env) run(stdin string, args ...string) (int, string, string) {
	e.t.Helper()
	cmd := exec.Command(e.bin, args...)
	cmd.Dir = e.ws
	cmd.Env = os.Environ()
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			e.t.Fatalf("run %v: %v", args, err)
		}
	}
	return code, out.String(), errBuf.String()
}

func fakeProvider(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testKey {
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
		system, lastRole, lastContent, userText := "", "", "", ""
		for _, m := range body.Messages {
			if m.Role == "system" {
				if s, ok := m.Content.(string); ok {
					system += s
				}
			}
			if s, ok := m.Content.(string); ok {
				if m.Role == "user" {
					userText = s
				}
				lastRole, lastContent = m.Role, s
			}
		}
		usage := `"usage":{"prompt_tokens":10,"completion_tokens":5}`
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(system, "code reviewer") && strings.Contains(system, "application security auditor"):
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"mode\":\"security-review\",\"summary\":\"ok\",\"findings\":[]}"},"finish_reason":"stop"}],`+usage+`}`)
		case strings.Contains(system, "code reviewer"):
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"mode\":\"review\",\"summary\":\"ok\",\"findings\":[]}"},"finish_reason":"stop"}],`+usage+`}`)
		case strings.Contains(system, "application security auditor"):
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"mode\":\"security-review\",\"summary\":\"ok\",\"findings\":[]}"},"finish_reason":"stop"}],`+usage+`}`)
		case lastRole == "tool":
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"tool done"},"finish_reason":"stop"}],`+usage+`}`)
		case strings.Contains(userText, "use tool"):
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"note.txt\",\"content\":\"hello e2e\\n\"}"}}]},"finish_reason":"tool_calls"}],`+usage+`}`)
		case strings.Contains(lastContent, "") && lastRole == "":
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"noop"},"finish_reason":"stop"}],`+usage+`}`)
		default:
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"hello e2e"},"finish_reason":"stop"}],`+usage+`}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCLIMVPFlow(t *testing.T) {
	e := setup(t)
	provider := fakeProvider(t)
	// Vault + model setup.
	if code, out, errOut := e.run(testKey+"\n", "vault", "add", "openai", "--label", "E2E", "--base-url", provider.URL); code != 0 {
		t.Fatalf("vault add exit=%d out=%q err=%q", code, out, errOut)
	}
	list := func() string {
		_, out, _ := e.run("", "models", "list")
		return out
	}
	if code, out, errOut := e.run("", "models", "list"); code != 0 {
		t.Fatalf("models list: %q %q", out, errOut)
	}
	// Find key id from models? vault list
	_, vout, _ := e.run("", "vault", "list")
	fields := strings.Fields(vout)
	keyID := ""
	for _, f := range fields {
		if len(f) == 36 && strings.Count(f, "-") == 4 {
			keyID = f
			break
		}
	}
	if keyID == "" {
		t.Fatalf("no key id in vault list: %q", vout)
	}
	if code, out, errOut := e.run("", "models", "add", "openai/test-model", "--provider-adapter", "openai", "--model-slug", "test-model", "--vault-key-id", keyID, "--label", "Test"); code != 0 {
		t.Fatalf("models add exit=%d out=%q err=%q", code, out, errOut)
	}
	if code, out, errOut := e.run("", "models", "router", "--enable", "--fast", "openai/test-model"); code != 0 {
		t.Fatalf("router exit=%d out=%q err=%q", code, out, errOut)
	}
	// models add leaves capabilities off; enable tool-calling for the fake provider.
	modelsPath := filepath.Join(e.home, ".gandhi-gravity", "config", "models.json")
	if data, err := os.ReadFile(modelsPath); err != nil {
		t.Fatalf("read models.json: %v", err)
	} else {
		var cfg map[string]any
		if err := json.Unmarshal(data, &cfg); err != nil {
			t.Fatal(err)
		}
		for _, raw := range cfg["models"].([]any) {
			m := raw.(map[string]any)
			if caps, ok := m["capabilities"].(map[string]any); ok {
				caps["tools"] = true
			}
		}
		encoded, _ := json.MarshalIndent(cfg, "", "  ")
		if err := os.WriteFile(modelsPath, encoded, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Headless JSON turn.
	code, out, errOut := e.run("", "-p", "hi", "--model", "openai/test-model", "--output-format", "json")
	if code != 0 || !strings.Contains(out, `"text": "hello e2e"`) {
		t.Fatalf("headless exit=%d out=%q err=%q", code, out, errOut)
	}
	// Tool turn + provenance + blame (trust the workspace first).
	if code, out, errOut := e.run("", "trust", "add"); code != 0 {
		t.Fatalf("trust add exit=%d out=%q err=%q", code, out, errOut)
	}
	if code, out, errOut := e.run("", "-p", "use tool", "--model", "openai/test-model", "--dangerously-skip-permissions"); code != 0 || !strings.Contains(out, "tool done") {
		t.Fatalf("tool turn exit=%d out=%q err=%q", code, out, errOut)
	}
	if data, err := os.ReadFile(filepath.Join(e.ws, "note.txt")); err != nil || !strings.Contains(string(data), "hello e2e") {
		t.Fatalf("tool file=%q err=%v", data, err)
	}
	if code, out, _ := e.run("", "blame", "note.txt", "--json"); code != 0 || !strings.Contains(out, "note.txt") {
		t.Fatalf("blame exit=%d out=%q", code, out)
	}
	// Review and security-review.
	if code, out, errOut := e.run("", "review", "app.go", "--model", "openai/test-model", "--json"); code != 0 || !strings.Contains(out, `"mode": "review"`) {
		t.Fatalf("review exit=%d out=%q err=%q", code, out, errOut)
	}
	if code, out, errOut := e.run("", "security-review", "app.go", "--model", "openai/test-model", "--json"); code != 0 || !strings.Contains(out, `"mode": "security-review"`) {
		t.Fatalf("security-review exit=%d out=%q err=%q", code, out, errOut)
	}
	// Conversations, cost, compact.
	_, cin, _ := e.run("", "conversations", "list", "--json")
	if !strings.Contains(cin, "hello e2e") && !strings.Contains(cin, `"id"`) {
		t.Fatalf("conversations list=%q", cin)
	}
	if code, out, errOut := e.run("", "cost", "--json"); code != 0 || !strings.Contains(out, `"totals"`) {
		t.Fatalf("cost exit=%d out=%q err=%q", code, out, errOut)
	}
	// ACP server flow.
	acp := exec.Command(e.bin, "acp")
	acp.Dir = e.ws
	acp.Env = os.Environ()
	inPipe, _ := acp.StdinPipe()
	outPipe, _ := acp.StdoutPipe()
	var acpErr bytes.Buffer
	acp.Stderr = &acpErr
	if err := acp.Start(); err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(outPipe)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	send := func(line string) { _, _ = inPipe.Write([]byte(line + "\n")) }
	readID := func(id int) string {
		for sc.Scan() {
			line := sc.Text()
			if strings.Contains(line, fmt.Sprintf(`"id":%d`, id)) || strings.Contains(line, fmt.Sprintf(`"id": %d`, id)) {
				return line
			}
		}
		t.Fatalf("acp eof waiting id %d: %s", id, acpErr.String())
		return ""
	}
	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	if line := readID(1); !strings.Contains(line, "gandhi-gravity") {
		t.Fatalf("acp init=%q", line)
	}
	send(`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":"` + strings.ReplaceAll(e.ws, `\`, `\\`) + `","model":"openai/test-model"}}`)
	line := readID(2)
	var newResp struct {
		Result struct {
			SessionID string `json:"sessionId"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(line), &newResp); err != nil || newResp.Result.SessionID == "" {
		t.Fatalf("acp new=%q err=%v", line, err)
	}
	send(`{"jsonrpc":"2.0","id":3,"method":"session/prompt","params":{"sessionId":"` + newResp.Result.SessionID + `","prompt":"hi"}}`)
	if line := readID(3); !strings.Contains(line, "end_turn") {
		t.Fatalf("acp prompt=%q", line)
	}
	_ = inPipe.Close()
	_ = acp.Wait()
	// Agent view and server attach.
	if code, out, _ := e.run("", "agentview", "--json"); code != 0 || !strings.Contains(out, "note.txt") && !strings.Contains(out, `"id"`) && !strings.Contains(out, "ACP session") {
		// Conversation titles vary; require valid JSON array with at least one item.
		var arr []any
		if json.Unmarshal([]byte(out), &arr) != nil || len(arr) == 0 {
			t.Fatalf("agentview exit=%d out=%q", code, out)
		}
	}
	if code, out, errOut := e.run("", "server", "start"); code != 0 {
		t.Fatalf("server start exit=%d out=%q err=%q", code, out, errOut)
	}
	t.Cleanup(func() { _, _, _ = e.run("", "server", "stop") })
	if code, out, errOut := e.run("", "-p", "server hi", "--server", "--model", "openai/test-model"); code != 0 || !strings.Contains(out, "hello e2e") {
		t.Fatalf("server attach exit=%d out=%q err=%q", code, out, errOut)
	}
	// Stream-json input.
	code, out, errOut = e.run(`{"type":"user","text":"hi"}`+"\n", "--input-format", "stream-json", "--model", "openai/test-model")
	if code != 0 || !strings.Contains(out, "hello e2e") {
		t.Fatalf("stream-json input exit=%d out=%q err=%q", code, out, errOut)
	}
	_ = list
}
