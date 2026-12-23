package agentcmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/trustcmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

const testSecret = "sk-headless-secret-123456"

type headlessEnv struct {
	ws     string
	server *httptest.Server
	mu     sync.Mutex
	hits   int
	toolMs []string
}

func setupHeadless(t *testing.T) *headlessEnv {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GG_OFFLINE", "")
	passFile := filepath.Join(t.TempDir(), "passphrase")
	if err := os.WriteFile(passFile, []byte("headless-test-passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(passFile, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GG_VAULT_PASSPHRASE_FILE", passFile)

	env := &headlessEnv{ws: t.TempDir()}
	if err := os.WriteFile(filepath.Join(env.ws, "note.txt"), []byte("hello tool\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env.server = httptest.NewServer(http.HandlerFunc(env.handle))
	t.Cleanup(env.server.Close)

	// Store a real key in the encrypted vault pointing at the fake provider.
	v, err := vault.New(vault.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Unlock(nil); err != nil {
		t.Fatal(err)
	}
	key, err := v.AddKey(vault.AddKeyInput{Provider: "openai", Secret: testSecret, BaseURL: env.server.URL})
	if err != nil {
		t.Fatal(err)
	}
	reg, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = reg.Upsert(daemon.ModelProfile{
		ID:              "openai/test-model",
		Label:           "Test Model",
		ProviderAdapter: "openai",
		VaultKeyID:      key.KeyID,
		ModelSlug:       "test-model",
		Capabilities:    daemon.ModelCapabilities{Tools: true},
		PricingPer1MTokensUSD: daemon.PricingPer1M{
			Input: 1, Output: 2,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func (e *headlessEnv) handle(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+testSecret {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var body struct {
		Model    string `json:"model"`
		Messages []struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	e.mu.Lock()
	e.hits++
	hit := e.hits
	e.mu.Unlock()

	userText := ""
	lastRole, lastContent := "", ""
	for _, m := range body.Messages {
		if s, ok := m.Content.(string); ok {
			if m.Role == "user" && userText == "" {
				userText = s
			}
			lastRole, lastContent = m.Role, s
		}
	}
	w.Header().Set("Content-Type", "application/json")
	usage := `"usage":{"prompt_tokens":100,"completion_tokens":20}`
	if lastRole == "tool" {
		e.mu.Lock()
		e.toolMs = append(e.toolMs, lastContent)
		e.mu.Unlock()
		if strings.Contains(lastContent, "hello tool") && strings.Contains(lastContent, `"isError":false`) {
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"final answer"},"finish_reason":"stop"}],`+usage+`}`)
		} else {
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"denied final"},"finish_reason":"stop"}],`+usage+`}`)
		}
		return
	}
	switch {
	case userText == "read note" || userText == "deny read":
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"note.txt\"}"}}]},"finish_reason":"tool_calls"}],`+usage+`}`)
	case userText == "structured":
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"ok\":true}"},"finish_reason":"stop"}],`+usage+`}`)
	case userText == "write note":
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"note.txt\",\"content\":\"new\"}"}}]},"finish_reason":"tool_calls"}],`+usage+`}`)
	case userText == "slow":
		time.Sleep(300 * time.Millisecond)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"slow answer"},"finish_reason":"stop"}],`+usage+`}`)
	default:
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"hello json"},"finish_reason":"stop"}],`+usage+`}`)
	}
	_ = hit
}

func runHeadless(t *testing.T, cwd string, args ...string) (int, string, string) {
	t.Helper()
	var out, errBuf bytes.Buffer
	code := Run(args, cwd, strings.NewReader(""), &out, &errBuf)
	return code, out.String(), errBuf.String()
}

func TestHeadlessToolFlowText(t *testing.T) {
	env := setupHeadless(t)
	code, out, errOut := runHeadless(t, env.ws, "-p", "read note", "--model", "openai/test-model", "--dangerously-skip-permissions")
	if code != 0 {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if out != "final answer\n" {
		t.Fatalf("stdout = %q", out)
	}
	for _, want := range []string{"Model -> openai/test-model", "tokens in=200 out=40", "cost=$0.000280"} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("stderr missing %q: %q", want, errOut)
		}
	}
	if strings.Contains(out+errOut, testSecret) {
		t.Fatal("secret leaked in output")
	}
	env.mu.Lock()
	msgs := append([]string(nil), env.toolMs...)
	env.mu.Unlock()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "hello tool") {
		t.Fatalf("tool messages = %q", msgs)
	}

	// Transcript persists user, tool, assistant entries with no secret leak.
	home := os.Getenv("HOME")
	var transcript []byte
	err := filepath.Walk(filepath.Join(home, ".gandhi-gravity", "data", "brain"), func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && info.Name() == "transcript.jsonl" {
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			transcript = raw
		}
		return nil
	})
	if err != nil || len(transcript) == 0 {
		t.Fatalf("read transcript: %v (len=%d)", err, len(transcript))
	}
	for _, want := range []string{`"role":"user"`, `"role":"tool"`, `"role":"assistant"`, "final answer"} {
		if !strings.Contains(string(transcript), want) {
			t.Fatalf("transcript missing %q: %s", want, transcript)
		}
	}
	if strings.Contains(string(transcript), testSecret) {
		t.Fatal("secret leaked into transcript")
	}
	modelsRaw, err := os.ReadFile(filepath.Join(home, ".gandhi-gravity", "config", "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(modelsRaw), testSecret) {
		t.Fatal("secret leaked into models.json")
	}
}

func TestHeadlessApprovalDeniedAndSkipped(t *testing.T) {
	env := setupHeadless(t)
	code, out, errOut := runHeadless(t, env.ws, "-p", "deny read", "--model", "openai/test-model")
	if code != 0 || out != "denied final\n" {
		t.Fatalf("denied run exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	env.mu.Lock()
	msgs := append([]string(nil), env.toolMs...)
	env.mu.Unlock()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "approval required") || strings.Contains(msgs[0], "hello tool") {
		t.Fatalf("denied tool message = %q", msgs)
	}

	env.mu.Lock()
	env.toolMs = nil
	env.mu.Unlock()
	code, out, errOut = runHeadless(t, env.ws, "-p", "deny read", "--model", "openai/test-model", "--dangerously-skip-permissions")
	if code != 0 || out != "final answer\n" {
		t.Fatalf("skipped run exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if strings.Contains(out+errOut, testSecret) {
		t.Fatal("secret leaked")
	}
}

func TestHeadlessJSONOutput(t *testing.T) {
	env := setupHeadless(t)
	code, out, errOut := runHeadless(t, env.ws, "--print", "say hi", "--model", "openai/test-model", "--output-format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("exit=%d stderr=%q", code, errOut)
	}
	var res daemon.TurnResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("json output: %v: %s", err, out)
	}
	if res.Text != "hello json" || res.ModelID != "openai/test-model" || res.Provider != "openai" ||
		res.Iterations != 1 || res.Usage.InputTokens != 100 || res.Usage.OutputTokens != 20 ||
		math.Abs(res.CostUSD-0.00014) > 1e-12 || len(res.Checkpoints) != 1 {
		t.Fatalf("result = %+v", res)
	}
	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	conv, err := store.GetConversation(res.ConversationID)
	if err != nil {
		t.Fatalf("conversation not persisted: %v", err)
	}
	if conv.Model != "openai/test-model" || conv.Title != "say hi" {
		t.Fatalf("conversation = %+v", conv)
	}
	if !strings.Contains(out, `"conversationId"`) || strings.Contains(out, testSecret) {
		t.Fatalf("json output shape/leak: %s", out)
	}
}

func TestHeadlessRestrictedModeIgnoresWorkspaceRules(t *testing.T) {
	env := setupHeadless(t)
	agentsDir := filepath.Join(env.ws, ".agents")
	if err := os.MkdirAll(agentsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Repo-controlled rule tries to auto-allow reading note.txt.
	rule := `{"permissions":{"allow":["read_file(note.txt)"]}}`
	if err := os.WriteFile(filepath.Join(agentsDir, "settings.json"), []byte(rule), 0o600); err != nil {
		t.Fatal(err)
	}

	// Untrusted workspace: rule ignored, Ask denied headless.
	code, out, errOut := runHeadless(t, env.ws, "-p", "deny read", "--model", "openai/test-model")
	if code != 0 || out != "denied final\n" {
		t.Fatalf("restricted run exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(errOut, "restricted mode") {
		t.Fatalf("missing restricted mode notice: %q", errOut)
	}
	if strings.Contains(out+errOut, testSecret) {
		t.Fatal("secret leaked")
	}

	// Minimal JSON output includes the restrictedMode flag and no stderr notice.
	code, jsonOut, jsonErr := runHeadless(t, env.ws, "-p", "say hi", "--model", "openai/test-model", "--output-format", "json")
	if code != 0 || jsonErr != "" || !strings.Contains(jsonOut, `"restrictedMode": true`) {
		t.Fatalf("json restricted exit=%d stderr=%q out=%s", code, jsonErr, jsonOut)
	}

	// Trust the workspace via the CLI command: its allow rule now applies.
	var tOut, tErr bytes.Buffer
	if code := trustcmd.Run([]string{"add"}, env.ws, strings.NewReader(""), &tOut, &tErr); code != 0 {
		t.Fatalf("trust add exit=%d stderr=%q", code, tErr.String())
	}
	code, out, errOut = runHeadless(t, env.ws, "-p", "deny read", "--model", "openai/test-model")
	if code != 0 || out != "final answer\n" {
		t.Fatalf("trusted run exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if strings.Contains(errOut, "restricted mode") {
		t.Fatalf("trusted run still reported restricted mode: %q", errOut)
	}
}

func TestHeadlessSandboxFlag(t *testing.T) {
	env := setupHeadless(t)
	code, out, errOut := runHeadless(t, env.ws, "-p", "say hi", "--model", "openai/test-model", "--sandbox", "--output-format", "json")
	if code != 0 {
		if strings.Contains(errOut, "sandbox unavailable") || strings.Contains(errOut, "requires Windows 11 24H2") || strings.Contains(errOut, "not found") {
			t.Skipf("sandbox unavailable on this host: %s", errOut)
		}
		t.Fatalf("sandbox run exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	var parsed struct {
		daemon.TurnResult
		Sandbox string `json:"sandbox"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("json output: %v: %s", err, out)
	}
	if parsed.Sandbox == "" || parsed.Text != "hello json" || parsed.Usage.InputTokens != 100 {
		t.Fatalf("sandbox json = %s", out)
	}
}

func TestHeadlessTimeoutOfflineAndArgErrors(t *testing.T) {
	env := setupHeadless(t)

	code, out, errOut := runHeadless(t, env.ws, "-p", "slow", "--model", "openai/test-model", "--print-timeout", "50ms")
	if code != 1 || out != "" || !strings.Contains(errOut, "gg:") {
		t.Fatalf("timeout exit=%d stdout=%q stderr=%q", code, out, errOut)
	}

	env.mu.Lock()
	hitsBefore := env.hits
	env.mu.Unlock()
	code, out, errOut = runHeadless(t, env.ws, "-p", "say hi", "--model", "openai/test-model", "--offline")
	if code != 1 || !strings.Contains(errOut, "offline mode blocks") {
		t.Fatalf("offline exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	t.Setenv("GG_OFFLINE", "1")
	code, out, errOut = runHeadless(t, env.ws, "-p", "say hi", "--model", "openai/test-model")
	if code != 1 || !strings.Contains(errOut, "offline mode blocks") {
		t.Fatalf("env offline exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	t.Setenv("GG_OFFLINE", "")
	env.mu.Lock()
	hitsAfter := env.hits
	env.mu.Unlock()
	if hitsAfter != hitsBefore {
		t.Fatalf("offline mode contacted provider: %d -> %d", hitsBefore, hitsAfter)
	}

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"bad input format", []string{"-p", "hi", "--input-format", "xml"}, "invalid --input-format"},
		{"server conflict", []string{"-p", "hi", "--server", "--no-server"}, "mutually exclusive"},
		{"bad agent name", []string{"-p", "hi", "--agent", "../evil"}, "invalid --agent"},
		{"bad output format", []string{"-p", "hi", "--output-format", "xml"}, "invalid --output-format"},
		{"missing prompt", []string{"--model", "openai/test-model"}, "-p requires a prompt"},
		{"unknown flag", []string{"-p", "hi", "--nope"}, "flag provided but not defined"},
		{"extra arg", []string{"-p", "hi", "extra"}, "unexpected argument"},
		{"negative timeout", []string{"-p", "hi", "--print-timeout", "-1s"}, "must be >= 0"},
	}
	for _, tc := range cases {
		code, _, errOut := runHeadless(t, env.ws, tc.args...)
		if code != 2 || !strings.Contains(errOut, tc.want) {
			t.Errorf("%s: exit=%d stderr=%q (want %q)", tc.name, code, errOut, tc.want)
		}
	}
	code, out, errOut = runHeadless(t, env.ws, "--help")
	if code != 0 || out != "" || !strings.Contains(errOut, "Usage: gg -p") {
		t.Fatalf("help exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	code, _, errOut = runHeadless(t, env.ws, "-p", "hi", "--model", "openai/test-model", "--conversation", "missing")
	if code != 1 || !strings.Contains(errOut, "gg:") {
		t.Fatalf("bad conversation exit=%d stderr=%q", code, errOut)
	}
}

func TestHeadlessContinueResumesMostRecent(t *testing.T) {
	env := setupHeadless(t)
	code, _, errOut := runHeadless(t, env.ws, "-p", "hi", "--model", "openai/test-model", "-c")
	if code != 1 || !strings.Contains(errOut, "no conversation to continue") {
		t.Fatalf("empty continue exit=%d stderr=%q", code, errOut)
	}
	code, _, errOut = runHeadless(t, env.ws, "-p", "hi", "-c", "--conversation", "x")
	if code != 2 || !strings.Contains(errOut, "mutually exclusive") {
		t.Fatalf("mutual exclusion exit=%d stderr=%q", code, errOut)
	}

	code, out, errOut := runHeadless(t, env.ws, "-p", "first", "--model", "openai/test-model", "--output-format", "json")
	if code != 0 {
		t.Fatalf("first exit=%d stderr=%q", code, errOut)
	}
	var first daemon.TurnResult
	if err := json.Unmarshal([]byte(out), &first); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runHeadless(t, env.ws, "--continue", "-p", "second", "--model", "openai/test-model", "--output-format", "json")
	if code != 0 {
		t.Fatalf("continue exit=%d stderr=%q", code, errOut)
	}
	var second daemon.TurnResult
	if err := json.Unmarshal([]byte(out), &second); err != nil {
		t.Fatal(err)
	}
	if second.ConversationID != first.ConversationID {
		t.Fatalf("continue created a new conversation: %q != %q", second.ConversationID, first.ConversationID)
	}
	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	entries, err := store.ReadTranscript(first.ConversationID)
	if err != nil || len(entries) < 4 {
		t.Fatalf("transcript entries=%d err=%v", len(entries), err)
	}
}

func TestHeadlessCompactionFlagsAndModes(t *testing.T) {
	env := setupHeadless(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-p", "hi", "--model", "openai/test-model", "--auto-compact", "20%"}, "invalid --auto-compact"},
		{[]string{"-p", "hi", "--model", "openai/test-model", "--auto-compact", "always"}, "invalid --auto-compact"},
		{[]string{"-p", "hi", "--model", "openai/test-model", "--context-size", "-1"}, "contextCeiling"},
	} {
		code, _, errOut := runHeadless(t, env.ws, tc.args...)
		if code != 2 || !strings.Contains(errOut, tc.want) {
			t.Errorf("%v: exit=%d stderr=%q (want %q)", tc.args, code, errOut, tc.want)
		}
	}

	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	conv, err := store.CreateConversation(daemon.CreateConversationInput{Title: "Long thread", Model: "openai/test-model"})
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("history text ", 200)
	if _, err := store.AppendTranscript(conv.ID, "user", long); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendTranscript(conv.ID, "assistant", "reply "+long); err != nil {
		t.Fatal(err)
	}
	store.Close()

	env.mu.Lock()
	hitsBefore := env.hits
	env.mu.Unlock()
	// ask pauses cleanly before calling the provider.
	code, out, errOut := runHeadless(t, env.ws, "-p", "next", "--conversation", conv.ID, "--model", "openai/test-model", "--context-size", "100", "--auto-compact", "ask")
	if code != 1 || out != "" || !strings.Contains(errOut, "context threshold reached") {
		t.Fatalf("ask exit=%d out=%q err=%q", code, out, errOut)
	}
	env.mu.Lock()
	if env.hits != hitsBefore {
		t.Fatalf("ask mode called provider: %d -> %d", hitsBefore, env.hits)
	}
	env.mu.Unlock()

	// off continues without compacting.
	code, out, errOut = runHeadless(t, env.ws, "-p", "next", "--conversation", conv.ID, "--model", "openai/test-model", "--context-size", "100", "--auto-compact", "off")
	if code != 0 || !strings.Contains(out, "hello json") {
		t.Fatalf("off exit=%d out=%q err=%q", code, out, errOut)
	}

	// auto (env policy) compacts using the configured model, then answers.
	settingsDir := filepath.Join(os.Getenv("HOME"), ".gandhi-gravity", "cli")
	if err := os.MkdirAll(settingsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(settingsDir, "settings.json"), []byte(`{"compactionModel":"openai/test-model","trustedWorkspaces":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GG_AUTO_COMPACT", "85%")
	t.Setenv("GG_CONTEXT_SIZE", "100")
	code, out, errOut = runHeadless(t, env.ws, "-p", "final", "--conversation", conv.ID, "--model", "openai/test-model", "--output-format", "json")
	if code != 0 {
		t.Fatalf("auto exit=%d err=%q", code, errOut)
	}
	var res daemon.TurnResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("json: %v: %s", err, out)
	}
	if !res.Compacted || res.Text != "hello json" {
		t.Fatalf("auto result = %+v", res)
	}
	store, err = daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	entries, err := store.ReadTranscript(conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 || entries[0].Role != "summary" || entries[0].SummaryRange == nil || entries[1].Text != "final" {
		t.Fatalf("compacted transcript = %+v", entries)
	}
	if strings.Contains(out+errOut, testSecret) {
		t.Fatal("secret leaked")
	}
	// Invalid env value is a usage error.
	t.Setenv("GG_CONTEXT_SIZE", "abc")
	code, _, errOut = runHeadless(t, env.ws, "-p", "hi", "--model", "openai/test-model")
	if code != 2 || !strings.Contains(errOut, "GG_CONTEXT_SIZE") {
		t.Fatalf("bad env exit=%d stderr=%q", code, errOut)
	}
}

func TestHeadlessSpendCapsPauseWarnAndResume(t *testing.T) {
	env := setupHeadless(t)
	settingsDir := filepath.Join(os.Getenv("HOME"), ".gandhi-gravity", "cli")
	if err := os.MkdirAll(settingsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeSettings := func(raw string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(settingsDir, "settings.json"), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Invalid flag/env values are usage errors.
	if code, _, errOut := runHeadless(t, env.ws, "-p", "hi", "--model", "openai/test-model", "--max-spend", "-1"); code != 2 || !strings.Contains(errOut, "--max-spend") {
		t.Fatalf("negative --max-spend exit=%d stderr=%q", code, errOut)
	}
	t.Setenv("GG_MAX_SPEND_USD", "abc")
	if code, _, errOut := runHeadless(t, env.ws, "-p", "hi", "--model", "openai/test-model"); code != 2 || !strings.Contains(errOut, "GG_MAX_SPEND_USD") {
		t.Fatalf("bad env exit=%d stderr=%q", code, errOut)
	}
	t.Setenv("GG_MAX_SPEND_USD", "")
	t.Setenv("GG_OFFLINE", "")

	// $0.00014 per turn (100 in * $1/M + 20 out * $2/M).
	writeSettings(`{"spendCaps":{"perSessionUsd":0.00005}}`)
	if code, _, errOut := runHeadless(t, env.ws, "-p", "first", "--model", "openai/test-model"); code != 0 {
		t.Fatalf("first turn exit=%d stderr=%q", code, errOut)
	}
	code, _, errOut := runHeadless(t, env.ws, "-p", "second", "-c", "--model", "openai/test-model")
	if code != 1 || !strings.Contains(errOut, "spend cap reached (perSessionUsd)") {
		t.Fatalf("paused turn exit=%d stderr=%q", code, errOut)
	}
	// Raising the ephemeral cap resumes the same conversation; the flag beats env.
	t.Setenv("GG_MAX_SPEND_USD", "not-a-number")
	code, out, errOut := runHeadless(t, env.ws, "-p", "second", "-c", "--model", "openai/test-model", "--max-spend", "1")
	t.Setenv("GG_MAX_SPEND_USD", "")
	if code != 0 || !strings.Contains(out, "hello json") {
		t.Fatalf("resume exit=%d out=%q stderr=%q", code, out, errOut)
	}

	// 80% soft warning: $0.00014 is 87.5% of a $0.00016 per-turn cap.
	writeSettings(`{"spendCaps":{"perTurnUsd":0.00016}}`)
	code, out, errOut = runHeadless(t, env.ws, "-p", "warn text", "--model", "openai/test-model")
	if code != 0 || !strings.Contains(errOut, "spend warning: perTurnUsd") {
		t.Fatalf("warning text exit=%d out=%q stderr=%q", code, out, errOut)
	}
	code, out, errOut = runHeadless(t, env.ws, "-p", "warn json", "--model", "openai/test-model", "--output-format", "json")
	if code != 0 {
		t.Fatalf("warning json exit=%d stderr=%q", code, errOut)
	}
	var parsed daemon.TurnResult
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("json: %v", err)
	}
	if len(parsed.SpendWarnings) != 1 || parsed.SpendWarnings[0].Scope != "perTurnUsd" {
		t.Fatalf("spendWarnings=%+v", parsed.SpendWarnings)
	}
	if strings.Contains(out+errOut, testSecret) {
		t.Fatal("secret leaked")
	}
}

func TestPromptCompactionChoice(t *testing.T) {
	info := daemon.CompactionAskInfo{EstimatedTokens: 900, Ceiling: 1000, ThresholdPct: 85, EntryCount: 4}
	cases := []struct {
		name    string
		input   string
		want    daemon.CompactionDecision
		wantErr bool
	}{
		{"compact now", "1\n", daemon.CompactionDecision{Action: daemon.CompactionActionCompactNow}, false},
		{"continue", "3\n", daemon.CompactionDecision{Action: daemon.CompactionActionContinue}, false},
		{"partial", "2\n1-2\n", daemon.CompactionDecision{Action: daemon.CompactionActionSummarizePartial, FromIndex: 1, ToIndex: 2}, false},
		{"partial comma", "2\n0,3\n", daemon.CompactionDecision{Action: daemon.CompactionActionSummarizePartial, FromIndex: 0, ToIndex: 3}, false},
		{"unknown choice", "9\n", daemon.CompactionDecision{}, true},
		{"missing range", "2\n", daemon.CompactionDecision{}, true},
		{"reversed range", "2\n3-1\n", daemon.CompactionDecision{}, true},
		{"out of range", "2\n0-9\n", daemon.CompactionDecision{}, true},
		{"eof", "", daemon.CompactionDecision{}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			got, err := promptCompactionChoice(strings.NewReader(tc.input), &out, info)
			if tc.wantErr {
				if !errors.Is(err, daemon.ErrInvalidInput) {
					t.Fatalf("err=%v", err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got=%+v err=%v want=%+v", got, err, tc.want)
			}
			if !strings.Contains(out.String(), "Compact Now") || !strings.Contains(out.String(), "Summarize Partial Range") || !strings.Contains(out.String(), "Continue Without Compacting") {
				t.Fatalf("prompt=%q", out.String())
			}
		})
	}
}

func TestHeadlessA3FlagsAndSettings(t *testing.T) {
	env := setupHeadless(t)
	usageErr := [][]string{
		{"-p", "hi", "--effort", "extreme"},
		{"-p", "hi", "--mode", "turbo"},
		{"-p", "hi", "--thinking-budget", "-1"},
		{"-p", "hi", "--project", "x", "--new-project"},
		{"-p", "hi", "--json-schema", "not json"},
		{"-p", "hi", "--json-schema", `[1]`},
		{"-p", "hi", "--settings", `{"agentMode":"nope"}`},
	}
	for _, args := range usageErr {
		if code, _, errOut := runHeadless(t, env.ws, args...); code != 2 {
			t.Fatalf("%v exit=%d stderr=%q", args, code, errOut)
		}
	}

	// Inline --settings supplies the default model for this session.
	code, out, errOut := runHeadless(t, env.ws, "-p", "hello", "--settings", `{"model":"openai/test-model"}`)
	if code != 0 || out != "hello json\n" {
		t.Fatalf("inline settings exit=%d out=%q stderr=%q", code, out, errOut)
	}

	// --settings from a file: offlineMode blocks the cloud model.
	settingsPath := filepath.Join(t.TempDir(), "override.json")
	if err := os.WriteFile(settingsPath, []byte(`{"offlineMode":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runHeadless(t, env.ws, "-p", "hi", "--model", "openai/test-model", "--settings", settingsPath); code != 1 || !strings.Contains(errOut, "offline mode blocks") {
		t.Fatalf("offline settings exit=%d stderr=%q", code, errOut)
	}

	// Plan mode via settings blocks mutating tools and approves read-only tools.
	if code, out, errOut := runHeadless(t, env.ws, "-p", "write note", "--model", "openai/test-model", "--settings", `{"agentMode":"plan"}`); code != 0 || out != "denied final\n" {
		t.Fatalf("plan write exit=%d out=%q stderr=%q", code, out, errOut)
	}
	env.mu.Lock()
	msgs := append([]string(nil), env.toolMs...)
	env.mu.Unlock()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "plan mode") {
		t.Fatalf("plan tool result = %q", msgs)
	}
	code, out, errOut = runHeadless(t, env.ws, "-p", "deny read", "--model", "openai/test-model", "--settings", `{"agentMode":"plan"}`)
	if code != 0 || out != "final answer\n" {
		t.Fatalf("plan read exit=%d out=%q stderr=%q", code, out, errOut)
	}

	// strict toolPermission denies Ask even with --dangerously-skip-permissions.
	code, out, errOut = runHeadless(t, env.ws, "-p", "deny read", "--model", "openai/test-model", "--settings", `{"toolPermission":"strict"}`, "--dangerously-skip-permissions")
	if code != 0 || out != "denied final\n" {
		t.Fatalf("strict exit=%d out=%q stderr=%q", code, out, errOut)
	}
	// always-proceed approves Ask without the skip flag.
	code, out, errOut = runHeadless(t, env.ws, "-p", "read note", "--model", "openai/test-model", "--settings", `{"toolPermission":"always-proceed"}`)
	if code != 0 || out != "final answer\n" {
		t.Fatalf("always-proceed exit=%d out=%q stderr=%q", code, out, errOut)
	}

	// --json-schema validates the reply and rejects non-conforming text.
	schema := `{"type":"object","required":["ok"],"properties":{"ok":{"type":"boolean"}},"additionalProperties":false}`
	code, out, errOut = runHeadless(t, env.ws, "-p", "structured", "--model", "openai/test-model", "--json-schema", schema)
	if code != 0 || strings.TrimSpace(out) != `{"ok":true}` {
		t.Fatalf("json-schema ok exit=%d out=%q stderr=%q", code, out, errOut)
	}
	code, _, errOut = runHeadless(t, env.ws, "-p", "hello", "--model", "openai/test-model", "--json-schema", schema)
	if code != 1 || !strings.Contains(errOut, "does not match --json-schema") {
		t.Fatalf("json-schema mismatch exit=%d stderr=%q", code, errOut)
	}

	// checkpoints.enabled=false skips checkpoint creation.
	code, out, errOut = runHeadless(t, env.ws, "-p", "hello", "--model", "openai/test-model", "--output-format", "json", "--settings", `{"checkpoints":{"enabled":false}}`)
	if code != 0 {
		t.Fatalf("no checkpoints exit=%d stderr=%q", code, errOut)
	}
	var parsed daemon.TurnResult
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("json: %v", err)
	}
	if len(parsed.Checkpoints) != 0 {
		t.Fatalf("checkpoints = %v", parsed.Checkpoints)
	}

	// --new-project binds a new conversation to a created project.
	code, out, errOut = runHeadless(t, env.ws, "-p", "hello", "--model", "openai/test-model", "--new-project", "--output-format", "json")
	if code != 0 {
		t.Fatalf("new-project exit=%d stderr=%q", code, errOut)
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("json: %v", err)
	}
	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	conv, err := store.GetConversation(parsed.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if conv.ProjectID == "" {
		t.Fatal("conversation has no project id")
	}
	if _, err := store.GetProject(conv.ProjectID); err != nil {
		t.Fatalf("project missing: %v", err)
	}
	if strings.Contains(out+errOut, testSecret) {
		t.Fatal("secret leaked")
	}
}

func TestHeadlessA3Remainder(t *testing.T) {
	env := setupHeadless(t)
	// stream-json emits NDJSON init + result events.
	code, out, errOut := runHeadless(t, env.ws, "-p", "hello", "--model", "openai/test-model", "--output-format", "stream-json", "--no-server")
	if code != 0 {
		t.Fatalf("stream-json exit=%d stderr=%q", code, errOut)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 {
		t.Fatalf("stream-json lines=%d out=%q", len(lines), out)
	}
	var initEv, resultEv map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &initEv); err != nil || initEv["type"] != "system" || initEv["model"] != "openai/test-model" {
		t.Fatalf("init event=%v err=%v", initEv, err)
	}
	if err := json.Unmarshal([]byte(lines[1]), &resultEv); err != nil || resultEv["type"] != "result" {
		t.Fatalf("result event=%v err=%v", resultEv, err)
	}
	resObj, _ := resultEv["result"].(map[string]any)
	if resObj == nil || resObj["text"] != "hello json" {
		t.Fatalf("result payload=%v", resultEv)
	}

	// --log-file appends OK and ERROR summary lines without secrets.
	logPath := filepath.Join(t.TempDir(), "logs", "run.log")
	if code, _, errOut := runHeadless(t, env.ws, "-p", "hello", "--model", "openai/test-model", "--log-file", logPath); code != 0 {
		t.Fatalf("log run exit=%d stderr=%q", code, errOut)
	}
	if code, _, _ := runHeadless(t, env.ws, "-p", "hi", "--model", "openai/test-model", "--log-file", logPath, "--settings", `{"offlineMode":true}`); code != 1 {
		t.Fatalf("expected offline error with log")
	}
	logged, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(logged)
	if !strings.Contains(text, " OK model=openai/test-model") || !strings.Contains(text, " ERROR ") {
		t.Fatalf("log contents=%q", text)
	}
	if strings.Contains(text, testSecret) || strings.Contains(text, "hello") {
		t.Fatalf("log leaked prompt or secret: %q", text)
	}

	// --agent reads global agent prompt; unknown agent fails.
	agentsDir := filepath.Join(os.Getenv("HOME"), ".gandhi-gravity", "config", "agents")
	if err := os.MkdirAll(agentsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentsDir, "tester.md"), []byte("You are tester."), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := runHeadless(t, env.ws, "-p", "hello", "--model", "openai/test-model", "--agent", "tester"); code != 0 || out != "hello json\n" {
		t.Fatalf("agent run exit=%d out=%q stderr=%q", code, out, errOut)
	}
	if code, _, errOut := runHeadless(t, env.ws, "-p", "hello", "--model", "openai/test-model", "--agent", "missing"); code != 1 || !strings.Contains(errOut, "not found") {
		t.Fatalf("missing agent exit=%d stderr=%q", code, errOut)
	}

	// --add-dir validates path and mounts the directory.
	if code, _, errOut := runHeadless(t, env.ws, "-p", "hello", "--model", "openai/test-model", "--add-dir", filepath.Join(t.TempDir(), "nope")); code != 2 || !strings.Contains(errOut, "not an existing directory") {
		t.Fatalf("bad add-dir exit=%d stderr=%q", code, errOut)
	}
	extra := t.TempDir()
	if code, out, errOut := runHeadless(t, env.ws, "-p", "hello", "--model", "openai/test-model", "--add-dir", extra); code != 0 || out != "hello json\n" {
		t.Fatalf("add-dir run exit=%d out=%q stderr=%q", code, out, errOut)
	}
	if strings.Contains(out+errOut, testSecret) {
		t.Fatal("secret leaked")
	}
}

func TestHeadlessLocalConcurrencyEnv(t *testing.T) {
	env := setupHeadless(t)
	t.Setenv("GG_LOCAL_MAX_CONCURRENCY", "abc")
	if code, _, errOut := runHeadless(t, env.ws, "-p", "hi", "--model", "openai/test-model"); code != 2 || !strings.Contains(errOut, "GG_LOCAL_MAX_CONCURRENCY") {
		t.Fatalf("bad env exit=%d stderr=%q", code, errOut)
	}
	t.Setenv("GG_LOCAL_MAX_CONCURRENCY", "33")
	if code, _, _ := runHeadless(t, env.ws, "-p", "hi", "--model", "openai/test-model"); code != 2 {
		t.Fatalf("high env exit=%d", code)
	}
	t.Setenv("GG_LOCAL_MAX_CONCURRENCY", "2")
	if code, out, errOut := runHeadless(t, env.ws, "-p", "hello", "--model", "openai/test-model"); code != 0 || out != "hello json\n" {
		t.Fatalf("valid env exit=%d out=%q stderr=%q", code, out, errOut)
	}
	t.Setenv("GG_LOCAL_MAX_CONCURRENCY", "")
}

func TestLoadServerEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if env := loadServerEnv(); env != nil {
		t.Fatalf("missing state env = %v", env)
	}
	dir := filepath.Join(home, ".gandhi-gravity", "cli", "daemon")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "server.json")
	if err := os.WriteFile(path, []byte(`{"pid":1,"address":"127.0.0.1:1234","csrfToken":"tok-123"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	env := loadServerEnv()
	if env["GG_LS_ADDRESS"] != "127.0.0.1:1234" || env["GG_CSRF_TOKEN"] != "tok-123" {
		t.Fatalf("env = %v", env)
	}
	if err := os.WriteFile(path, []byte(`not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if env := loadServerEnv(); env != nil {
		t.Fatalf("corrupt state env = %v", env)
	}
}

func TestHeadlessModesProjectAndWorkspaceAgent(t *testing.T) {
	env := setupHeadless(t)
	// accept-edits approves write_file Ask without skip flag.
	code, out, errOut := runHeadless(t, env.ws, "-p", "write note", "--model", "openai/test-model", "--mode", "accept-edits")
	if code != 0 || out != "denied final\n" {
		t.Fatalf("accept-edits exit=%d out=%q stderr=%q", code, out, errOut)
	}
	env.mu.Lock()
	last := env.toolMs[len(env.toolMs)-1]
	env.mu.Unlock()
	if !strings.Contains(last, `"isError":false`) {
		t.Fatalf("accept-edits write result = %s", last)
	}
	// auto mode without a sandbox denies Ask tools.
	env.mu.Lock()
	env.toolMs = nil
	env.mu.Unlock()
	code, out, errOut = runHeadless(t, env.ws, "-p", "write note", "--model", "openai/test-model", "--mode", "auto")
	if code != 0 || out != "denied final\n" {
		t.Fatalf("auto no-sandbox exit=%d out=%q stderr=%q", code, out, errOut)
	}
	env.mu.Lock()
	last = env.toolMs[len(env.toolMs)-1]
	env.mu.Unlock()
	if !strings.Contains(last, `"isError":true`) || !strings.Contains(last, "approval denied") {
		t.Fatalf("auto no-sandbox result = %s", last)
	}
	// proceed-in-sandbox without a sandbox denies read.
	env.mu.Lock()
	env.toolMs = nil
	env.mu.Unlock()
	code, out, errOut = runHeadless(t, env.ws, "-p", "deny read", "--model", "openai/test-model", "--settings", `{"toolPermission":"proceed-in-sandbox"}`)
	if code != 0 || out != "denied final\n" {
		t.Fatalf("proceed-in-sandbox exit=%d out=%q stderr=%q", code, out, errOut)
	}
	env.mu.Lock()
	last = env.toolMs[len(env.toolMs)-1]
	env.mu.Unlock()
	if !strings.Contains(last, `"isError":true`) {
		t.Fatalf("proceed-in-sandbox result = %s", last)
	}

	// --project must exist; a valid project id binds new conversations.
	if code, _, errOut := runHeadless(t, env.ws, "-p", "hello", "--model", "openai/test-model", "--project", "00000000-0000-4000-8000-000000000000"); code != 1 || !strings.Contains(errOut, "not found") {
		t.Fatalf("missing project exit=%d stderr=%q", code, errOut)
	}
	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	project, err := store.CreateProject(daemon.CreateProjectInput{Name: "proj", Path: env.ws})
	if err != nil {
		store.Close()
		t.Fatal(err)
	}
	store.Close()
	code, out, errOut = runHeadless(t, env.ws, "-p", "hello", "--model", "openai/test-model", "--project", project.ID, "--output-format", "json")
	if code != 0 {
		t.Fatalf("project run exit=%d stderr=%q", code, errOut)
	}
	var res daemon.TurnResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	store, err = daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	conv, err := store.GetConversation(res.ConversationID)
	store.Close()
	if err != nil || conv.ProjectID != project.ID {
		t.Fatalf("conversation project = %+v err=%v", conv, err)
	}

	// Workspace agent persona is ignored while untrusted, then loaded once trusted.
	agentsDir := filepath.Join(env.ws, ".agents", "agents")
	if err := os.MkdirAll(agentsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentsDir, "local.md"), []byte("Workspace persona."), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runHeadless(t, env.ws, "-p", "hello", "--model", "openai/test-model", "--agent", "local"); code != 1 || !strings.Contains(errOut, "not found") {
		t.Fatalf("untrusted workspace agent exit=%d stderr=%q", code, errOut)
	}
	var trustBuf, trustErr bytes.Buffer
	if code := trustcmd.Run([]string{"add", env.ws}, env.ws, strings.NewReader(""), &trustBuf, &trustErr); code != 0 {
		t.Fatalf("trust add exit=%d stderr=%q", code, trustErr.String())
	}
	if code, out, errOut := runHeadless(t, env.ws, "-p", "hello", "--model", "openai/test-model", "--agent", "local"); code != 0 || out != "hello json\n" {
		t.Fatalf("trusted workspace agent exit=%d out=%q stderr=%q", code, out, errOut)
	}
	if strings.Contains(out+errOut, testSecret) {
		t.Fatal("secret leaked")
	}
}

func TestHeadlessBlameDisabledSetting(t *testing.T) {
	env := setupHeadless(t)
	code, _, errOut := runHeadless(t, env.ws, "-p", "write note", "--model", "openai/test-model", "--dangerously-skip-permissions", "--settings", `{"agentBlame":{"enabled":false}}`)
	if code != 0 {
		t.Fatalf("disabled blame exit=%d stderr=%q", code, errOut)
	}
	prov, err := daemon.OpenProvenance(daemon.ProvenanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if list, err := prov.ListHunks(daemon.BlameFilter{}); err != nil || len(list) != 0 {
		prov.Close()
		t.Fatalf("disabled blame recorded hunks: %+v err=%v", list, err)
	}
	prov.Close()
	// Default (enabled) records the overwrite hunk.
	if err := os.WriteFile(filepath.Join(env.ws, "note.txt"), []byte("hello tool\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = runHeadless(t, env.ws, "-p", "write note", "--model", "openai/test-model", "--dangerously-skip-permissions")
	if code != 0 {
		t.Fatalf("enabled blame exit=%d stderr=%q", code, errOut)
	}
	prov, err = daemon.OpenProvenance(daemon.ProvenanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer prov.Close()
	list, err := prov.ListHunks(daemon.BlameFilter{})
	if err != nil || len(list) != 1 || list[0].FilePath != "note.txt" || list[0].NormalizedLineHashes[0] != daemon.NormalizedLineHash("new") {
		t.Fatalf("enabled blame hunks = %+v err=%v", list, err)
	}
}

func TestHeadlessSlashCommandsAndPlan(t *testing.T) {
	env := setupHeadless(t)
	if code, out, errOut := runHeadless(t, env.ws, "-p", "/help", "--model", "openai/test-model"); code != 0 || !strings.Contains(out, "/review") || errOut != "" {
		t.Fatalf("/help exit=%d out=%q stderr=%q", code, out, errOut)
	}
	if code, _, errOut := runHeadless(t, env.ws, "-p", "/nope", "--model", "openai/test-model"); code != 2 || !strings.Contains(errOut, "unknown slash command") {
		t.Fatalf("/nope exit=%d stderr=%q", code, errOut)
	}
	if code, out, _ := runHeadless(t, env.ws, "-p", "/model openai/test-model"); code != 0 || !strings.Contains(out, "configured") {
		t.Fatalf("/model exit=%d out=%q", code, out)
	}
	if code, out, _ := runHeadless(t, env.ws, "-p", "/help", "--model", "openai/test-model", "--disable-slash-commands"); code != 0 || out != "hello json\n" {
		t.Fatalf("disable slash exit=%d out=%q", code, out)
	}
	// /plan forces read-only plan mode and blocks mutating tools.
	env.mu.Lock()
	env.toolMs = nil
	env.mu.Unlock()
	code, out, errOut := runHeadless(t, env.ws, "-p", "/plan write note", "--model", "openai/test-model")
	if code != 0 || out != "denied final\n" {
		t.Fatalf("/plan exit=%d out=%q stderr=%q", code, out, errOut)
	}
	env.mu.Lock()
	msgs := append([]string(nil), env.toolMs...)
	env.mu.Unlock()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "plan mode") {
		t.Fatalf("/plan tool results = %q", msgs)
	}
	if code, _, errOut := runHeadless(t, env.ws, "-p", "/plan", "--model", "openai/test-model"); code != 2 || !strings.Contains(errOut, "requires a task") {
		t.Fatalf("/plan empty exit=%d stderr=%q", code, errOut)
	}
}

func TestHeadlessInteractiveFlagValidation(t *testing.T) {
	env := setupHeadless(t)
	if code, _, errOut := runHeadless(t, env.ws, "-p", "hi", "-i", "hello"); code != 2 || !strings.Contains(errOut, "mutually exclusive") {
		t.Fatalf("-p/-i conflict exit=%d stderr=%q", code, errOut)
	}
}

func TestHeadlessInputFormatJSON(t *testing.T) {
	env := setupHeadless(t)
	var out, errBuf bytes.Buffer
	code := Run([]string{"--input-format", "json", "--model", "openai/test-model"}, env.ws, strings.NewReader(`{"prompt":"hello json"}`), &out, &errBuf)
	if code != 0 || out.String() != "hello json\n" {
		t.Fatalf("json input exit=%d out=%q stderr=%q", code, out.String(), errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	code = Run([]string{"--input-format", "json", "--model", "openai/test-model"}, env.ws, strings.NewReader(`not json`), &out, &errBuf)
	if code != 2 || !strings.Contains(errBuf.String(), "invalid --input-format json") {
		t.Fatalf("bad json input exit=%d stderr=%q", code, errBuf.String())
	}
}

func TestHeadlessInputStreamJSON(t *testing.T) {
	env := setupHeadless(t)
	var out, errBuf bytes.Buffer
	stdin := strings.NewReader("{\"type\":\"user\",\"text\":\"hello json\"}\n")
	code := Run([]string{"--input-format", "stream-json", "--model", "openai/test-model"}, env.ws, stdin, &out, &errBuf)
	if code != 0 || out.String() != "hello json\n" {
		t.Fatalf("stream-json input exit=%d out=%q stderr=%q", code, out.String(), errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	code = Run([]string{"--input-format", "stream-json", "--model", "openai/test-model"}, env.ws, strings.NewReader("{bad\n"), &out, &errBuf)
	if code != 2 || !strings.Contains(errBuf.String(), "invalid --input-format stream-json") {
		t.Fatalf("bad stream-json exit=%d stderr=%q", code, errBuf.String())
	}
	code = Run([]string{"--input-format", "stream-json", "--model", "openai/test-model"}, env.ws, strings.NewReader(""), &out, &errBuf)
	if code != 2 || !strings.Contains(errBuf.String(), "requires at least one") {
		t.Fatalf("empty stream-json exit=%d stderr=%q", code, errBuf.String())
	}
}

func TestHeadlessOneShotModelSlash(t *testing.T) {
	env := setupHeadless(t)
	code, out, errOut := runHeadless(t, env.ws, "-p", "/model openai/test-model hello json")
	if code != 0 || out != "hello json\n" {
		t.Fatalf("one-shot model exit=%d out=%q stderr=%q", code, out, errOut)
	}
	if code, _, errOut := runHeadless(t, env.ws, "-p", "/model missing/model hi"); code != 1 || !strings.Contains(errOut, "/model") {
		t.Fatalf("missing model exit=%d stderr=%q", code, errOut)
	}
}

func TestHeadlessServerAttach(t *testing.T) {
	env := setupHeadless(t)
	var got serverTurnPayload
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/turn" || r.Header.Get("X-Gandhi-CSRF-Token") != "tok-xyz" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if got.Prompt == "fail please" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"boom from server"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"result": daemon.TurnResult{
			ConversationID: "conv-remote", Text: "remote answer", ModelID: got.Model, Provider: "openai",
			Usage: vault.Usage{InputTokens: 10, OutputTokens: 2}, CostUSD: 0.001,
		}})
	}))
	t.Cleanup(srv.Close)
	dir := filepath.Join(os.Getenv("HOME"), ".gandhi-gravity", "cli", "daemon")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, _ := json.Marshal(map[string]any{"pid": 1, "address": strings.TrimPrefix(srv.URL, "http://"), "csrfToken": "tok-xyz"})
	if err := os.WriteFile(filepath.Join(dir, "server.json"), st, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runHeadless(t, env.ws, "-p", "hello server", "--server", "--model", "openai/test-model")
	if code != 0 || out != "remote answer\n" || !strings.Contains(errOut, "Model -> openai/test-model") {
		t.Fatalf("server attach exit=%d out=%q stderr=%q", code, out, errOut)
	}
	if got.Prompt != "hello server" || got.Model != "openai/test-model" || got.Workspace != env.ws {
		t.Fatalf("payload = %+v", got)
	}
	code, out, errOut = runHeadless(t, env.ws, "-p", "hello server", "--server", "--model", "openai/test-model", "--output-format", "json")
	if code != 0 || !strings.Contains(out, `"text": "remote answer"`) {
		t.Fatalf("server json exit=%d out=%q stderr=%q", code, out, errOut)
	}
	code, _, errOut = runHeadless(t, env.ws, "-p", "fail please", "--server", "--model", "openai/test-model")
	if code != 1 || !strings.Contains(errOut, "boom from server") {
		t.Fatalf("server error exit=%d stderr=%q", code, errOut)
	}
	if code, _, _ := runHeadless(t, env.ws, "-p", "/help", "--server"); code != 2 {
		t.Fatalf("server slash non-model exit=%d", code)
	}
	if code, _, errOut := runHeadless(t, env.ws, "-p", "hi", "--server", "--dangerously-skip-permissions"); code != 2 || !strings.Contains(errOut, "cannot be combined") {
		t.Fatalf("server skip-permissions exit=%d stderr=%q", code, errOut)
	}
	if code, _, errOut := runHeadless(t, env.ws, "-p", "hi", "--server", "--mode", "accept-edits"); code != 2 || !strings.Contains(errOut, "cannot be used with --server") {
		t.Fatalf("server accept-edits exit=%d stderr=%q", code, errOut)
	}
}
