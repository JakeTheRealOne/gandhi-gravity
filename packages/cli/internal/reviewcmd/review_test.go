package reviewcmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

const testSecret = "sk-review-secret-123456"

type reviewEnv struct {
	ws       string
	server   *httptest.Server
	mu       sync.Mutex
	hits     int
	lastReqs []string
	override string
}

func (e *reviewEnv) handle(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+testSecret {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var body struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	e.mu.Lock()
	e.hits++
	for _, m := range body.Messages {
		e.lastReqs = append(e.lastReqs, m.Content)
	}
	e.mu.Unlock()
	sys := ""
	for _, m := range body.Messages {
		if m.Role == "system" {
			sys = m.Content
		}
	}
	e.mu.Lock()
	override := e.override
	e.mu.Unlock()
	var content string
	if override != "" {
		content = override
	} else if strings.Contains(sys, "application security auditor") {
		content = `{"mode":"security-review","summary":"Found 1 issue","findings":[{"id":"SEC-001","severity":"critical","category":"injection","cwe":"CWE-89","owasp":"A03:2021-Injection","file":"app.go","startLine":3,"endLine":3,"title":"SQL injection","explanation":"tainted query"}]}`
	} else {
		content = "```json\n" + `{"mode":"review","summary":"Found 1 bug","findings":[{"id":"REV-001","severity":"high","category":"logic","file":"app.go","startLine":3,"endLine":3,"title":"Wrong return","explanation":"returns two","suggestedReplacement":"return 1"}]}` + "\n```"
	}
	payload, _ := json.Marshal(map[string]any{
		"choices": []map[string]any{{"message": map[string]any{"content": content}, "finish_reason": "stop"}},
		"usage":   map[string]int{"prompt_tokens": 50, "completion_tokens": 20},
	})
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(payload)
}

func setupReviewCLI(t *testing.T) *reviewEnv {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	passFile := filepath.Join(t.TempDir(), "passphrase")
	if err := os.WriteFile(passFile, []byte("review-test-passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GG_VAULT_PASSPHRASE_FILE", passFile)
	env := &reviewEnv{}
	env.server = httptest.NewServer(http.HandlerFunc(env.handle))
	t.Cleanup(env.server.Close)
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
	if _, err := reg.Upsert(daemon.ModelProfile{
		ID: "openai/test-model", Label: "Test", ProviderAdapter: "openai", VaultKeyID: key.KeyID, ModelSlug: "test-model",
	}); err != nil {
		t.Fatal(err)
	}
	env.ws = t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", env.ws}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q")
	git("config", "user.email", "test@example.com")
	git("config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(env.ws, "app.go"), []byte("return 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "app.go")
	git("commit", "-q", "-m", "init")
	if err := os.WriteFile(filepath.Join(env.ws, "app.go"), []byte("return 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return env
}

func runReview(t *testing.T, env *reviewEnv, mode string, args ...string) (int, string, string) {
	t.Helper()
	var out, errBuf bytes.Buffer
	code := Run(args, mode, env.ws, strings.NewReader(""), &out, &errBuf)
	return code, out.String(), errBuf.String()
}

func TestReviewCLITextJSONAndSecurity(t *testing.T) {
	env := setupReviewCLI(t)
	code, out, errOut := runReview(t, env, "review", "app.go", "--model", "openai/test-model")
	if code != 0 || errOut != "" {
		t.Fatalf("text exit=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{"review: Found 1 bug", "[HIGH] REV-001 app.go:3-3 Wrong return", "category: logic", "returns two", "suggested replacement:", "return 1"} {
		if !strings.Contains(out, want) {
			t.Fatalf("text output missing %q:\n%s", want, out)
		}
	}
	code, out, errOut = runReview(t, env, "review", "--json", "--model", "openai/test-model")
	if code != 0 || errOut != "" {
		t.Fatalf("json exit=%d stderr=%q", code, errOut)
	}
	var rep daemon.ReviewReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("json: %v: %s", err, out)
	}
	if rep.Mode != "review" || rep.Summary != "Found 1 bug" || len(rep.Findings) != 1 || rep.Findings[0].ID != "REV-001" {
		t.Fatalf("report = %+v", rep)
	}
	code, out, errOut = runReview(t, env, "security-review", "--json", "--model", "openai/test-model")
	if code != 0 || errOut != "" {
		t.Fatalf("security exit=%d stderr=%q", code, errOut)
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("security json: %v", err)
	}
	if rep.Mode != "security-review" || len(rep.Findings) != 1 || rep.Findings[0].CWE != "CWE-89" ||
		!strings.Contains(rep.Summary, daemon.SecurityReviewScopeFooter) {
		t.Fatalf("security report = %+v", rep)
	}
	// No changes: provider not called.
	cmd := exec.Command("git", "-C", env.ws, "commit", "-qam", "change")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	if outB, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("commit: %v %s", err, outB)
	}
	before := env.hits
	code, out, _ = runReview(t, env, "review", "--json", "--model", "openai/test-model")
	if code != 0 || !strings.Contains(out, `"No changes to review."`) || env.hits != before {
		t.Fatalf("clean exit=%d out=%q hits=%d/%d", code, out, env.hits, before)
	}
	if strings.Contains(out, testSecret) {
		t.Fatal("secret leaked")
	}
}

func TestReviewCLIErrors(t *testing.T) {
	env := setupReviewCLI(t)
	if code, _, _ := runReview(t, env, "review", "--nope"); code != 2 {
		t.Fatalf("bad flag exit=%d", code)
	}
	if code, _, _ := runReview(t, env, "review", "--branch", "-bad"); code != 2 {
		t.Fatalf("bad branch exit=%d", code)
	}
	if code, _, _ := runReview(t, env, "review", "a", "b"); code != 2 {
		t.Fatalf("two paths exit=%d", code)
	}
	var out bytes.Buffer
	if code := Run([]string{"--help"}, "review", env.ws, strings.NewReader(""), &out, &out); code != 0 || !strings.Contains(out.String(), "Usage: gg review") {
		t.Fatalf("help exit=%d out=%q", code, out.String())
	}
}

func TestReviewCLIFixPermissionGated(t *testing.T) {
	env := setupReviewCLI(t)
	env.mu.Lock()
	env.override = `{"mode":"review","summary":"Found 1 bug","findings":[{"id":"REV-001","severity":"high","category":"logic","file":"app.go","startLine":1,"endLine":1,"title":"Wrong return","explanation":"returns two","suggestedReplacement":"return 3"}]}`
	env.mu.Unlock()
	settingsDir := filepath.Join(os.Getenv("HOME"), ".gandhi-gravity", "cli")
	if err := os.MkdirAll(settingsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	settingsPath := filepath.Join(settingsDir, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"toolPermission":"strict"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Strict denies the edit; file unchanged.
	code, out, errOut := runReview(t, env, "review", "--fix", "--model", "openai/test-model")
	if code != 0 || !strings.Contains(out, "Applied 0 fix(es), skipped 1.") {
		t.Fatalf("strict fix exit=%d out=%q stderr=%q", code, out, errOut)
	}
	if got, _ := os.ReadFile(filepath.Join(env.ws, "app.go")); string(got) != "return 2\n" {
		t.Fatalf("strict edited file: %q", got)
	}
	// always-proceed applies the replacement.
	if err := os.WriteFile(settingsPath, []byte(`{"toolPermission":"always-proceed"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runReview(t, env, "review", "--fix", "--model", "openai/test-model", "--json")
	if code != 0 || !strings.Contains(errOut, "Applied 1 fix(es), skipped 0.") {
		t.Fatalf("fix exit=%d out=%q stderr=%q", code, out, errOut)
	}
	if got, _ := os.ReadFile(filepath.Join(env.ws, "app.go")); string(got) != "return 3\n" {
		t.Fatalf("fixed file = %q", got)
	}
	var rep daemon.ReviewReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil || rep.Findings[0].ID != "REV-001" {
		t.Fatalf("json report=%+v err=%v", rep, err)
	}
	// Plan mode blocks writes even with always-proceed.
	if err := os.WriteFile(filepath.Join(env.ws, "app.go"), []byte("return 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settingsPath, []byte(`{"toolPermission":"always-proceed","agentMode":"plan"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ = runReview(t, env, "review", "--fix", "--model", "openai/test-model")
	if code != 0 || !strings.Contains(out, "Applied 0 fix(es), skipped 1.") || !strings.Contains(out, "plan mode") {
		t.Fatalf("plan fix exit=%d out=%q", code, out)
	}
	if got, _ := os.ReadFile(filepath.Join(env.ws, "app.go")); string(got) != "return 2\n" {
		t.Fatalf("plan mode edited file: %q", got)
	}
}

func TestReviewCLIStack(t *testing.T) {
	env := setupReviewCLI(t)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", env.ws}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	initial := git("rev-parse", "HEAD")
	git("commit", "-qam", "change app")
	if err := os.WriteFile(filepath.Join(env.ws, "other.go"), []byte("package app\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "other.go")
	git("commit", "-qm", "add other")
	env.mu.Lock()
	env.override = `{"mode":"review","summary":"Commit issue","findings":[{"id":"REV-001","severity":"low","category":"logic","file":"app.go","startLine":1,"endLine":1,"title":"Issue","explanation":"explain"}]}`
	env.mu.Unlock()
	code, out, errOut := runReview(t, env, "review", "--stack", "--branch", initial, "--model", "openai/test-model", "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("stack exit=%d stderr=%q", code, errOut)
	}
	var rep daemon.ReviewReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("json: %v: %s", err, out)
	}
	if len(rep.Findings) != 2 || rep.Findings[0].ID == rep.Findings[1].ID || !strings.Contains(rep.Summary, "[") || strings.Count(rep.Summary, "\n") < 1 {
		t.Fatalf("stack report = %+v", rep)
	}
	if env.hits != 2 {
		t.Fatalf("provider hits = %d (want 2)", env.hits)
	}
	// Second commit only touched other.go, but each commit diff is sent.
	env.mu.Lock()
	reqs := append([]string(nil), env.lastReqs...)
	env.mu.Unlock()
	foundOther := false
	for _, r := range reqs {
		if strings.Contains(r, "other.go") {
			foundOther = true
		}
	}
	if !foundOther {
		t.Fatal("stack request missing second commit diff")
	}
}
