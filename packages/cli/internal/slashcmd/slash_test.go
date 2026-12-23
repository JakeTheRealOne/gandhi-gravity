package slashcmd

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
)

func setupSlash(t *testing.T) (Env, *daemon.Store) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	reg, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Upsert(daemon.ModelProfile{ID: "openai/test-model", Label: "T", ProviderAdapter: "openai", VaultKeyID: "11111111-1111-4111-8111-111111111111", ModelSlug: "m"}); err != nil {
		t.Fatal(err)
	}
	return Env{Cwd: t.TempDir(), Store: store, Registry: reg}, store
}

func runSlash(t *testing.T, env Env, input string) (int, string, string) {
	t.Helper()
	var out, errBuf bytes.Buffer
	env.Stdout, env.Stderr = &out, &errBuf
	code, _ := Dispatch(context.Background(), env, input)
	return code, out.String(), errBuf.String()
}

func TestSlashParseAliases(t *testing.T) {
	cases := []struct {
		in   string
		name string
		args []string
		ok   bool
	}{
		{"/code-review --fix", "review", []string{"--fix"}, true},
		{"/sec-review main.go", "security-review", []string{"main.go"}, true},
		{"/usage --json", "cost", []string{"--json"}, true},
		{"/keys list", "vault", []string{"list"}, true},
		{"/undo c1", "rewind", []string{"c1"}, true},
		{"/quit", "exit", nil, true},
		{"/", "", nil, false},
		{"hello", "", nil, false},
		{"/help", "help", nil, true},
	}
	for _, tc := range cases {
		name, args, ok := Parse(tc.in)
		if ok != tc.ok || name != tc.name || strings.Join(args, ",") != strings.Join(tc.args, ",") {
			t.Errorf("Parse(%q) = %q %v %v", tc.in, name, args, ok)
		}
	}
}

func TestSlashDispatchCoreCommands(t *testing.T) {
	env, store := setupSlash(t)
	conv, err := store.CreateConversation(daemon.CreateConversationInput{Title: "Original", Model: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	env.ConversationID = conv.ID

	code, out, _ := runSlash(t, env, "/help")
	if code != 0 || !strings.Contains(out, "/review") || !strings.Contains(out, "/rewind") {
		t.Fatalf("help code=%d out=%q", code, out)
	}
	if code, _, _ := runSlash(t, env, "/exit"); code != 0 {
		t.Fatalf("exit code=%d", code)
	}
	if code, _, _ := runSlash(t, env, "/clear"); code != 0 {
		t.Fatalf("clear code=%d", code)
	}
	if code, _, errOut := runSlash(t, env, "/plan do stuff"); code != 2 || !strings.Contains(errOut, "agent turn loop") {
		t.Fatalf("plan direct code=%d stderr=%q", code, errOut)
	}
	if code, _, errOut := runSlash(t, env, "/does-not-exist"); code != 2 || !strings.Contains(errOut, "unknown slash command") {
		t.Fatalf("unknown code=%d stderr=%q", code, errOut)
	}

	// /model
	if code, out, _ := runSlash(t, env, "/model openai/test-model"); code != 0 || !strings.Contains(out, "Model openai/test-model") {
		t.Fatalf("model validate code=%d out=%q", code, out)
	}
	if code, _, _ := runSlash(t, env, "/model missing/model"); code != 1 {
		t.Fatalf("model missing code=%d", code)
	}
	if code, out, _ := runSlash(t, env, "/model"); code != 0 || !strings.Contains(out, "openai/test-model") {
		t.Fatalf("model list code=%d out=%q", code, out)
	}

	// /context set, show, clear, invalid
	if code, out, _ := runSlash(t, env, "/context 256k"); code != 0 || !strings.Contains(out, "262144") {
		t.Fatalf("context set code=%d out=%q", code, out)
	}
	c, _ := store.GetConversation(conv.ID)
	if c.ContextCeiling != 262144 {
		t.Fatalf("context ceiling = %d", c.ContextCeiling)
	}
	if code, out, _ := runSlash(t, env, "/context"); code != 0 || !strings.Contains(out, "262144") {
		t.Fatalf("context show code=%d out=%q", code, out)
	}
	if code, _, _ := runSlash(t, env, "/context 5x"); code != 2 {
		t.Fatalf("context invalid code=%d", code)
	}
	if code, out, _ := runSlash(t, env, "/context 0"); code != 0 || !strings.Contains(out, "cleared") {
		t.Fatalf("context clear code=%d out=%q", code, out)
	}

	// /rename locks title.
	if code, out, _ := runSlash(t, env, "/rename My Locked Title"); code != 0 || !strings.Contains(out, "title locked") {
		t.Fatalf("rename code=%d out=%q", code, out)
	}
	c, _ = store.GetConversation(conv.ID)
	if c.Title != "My Locked Title" || !c.TitleLocked {
		t.Fatalf("renamed conv = %+v", c)
	}
	if code, _, _ := runSlash(t, env, "/rename"); code != 2 {
		t.Fatalf("rename no args code=%d", code)
	}

	// /resume --json and /cost --json delegate.
	if code, out, _ := runSlash(t, env, "/resume --json"); code != 0 || !strings.Contains(out, conv.ID) {
		t.Fatalf("resume code=%d out=%q", code, out)
	}
	if code, out, _ := runSlash(t, env, "/cost --json"); code != 0 || !strings.Contains(out, "totals") {
		t.Fatalf("cost code=%d out=%q", code, out)
	}
}

func TestSlashPermissionsAndDiff(t *testing.T) {
	env, _ := setupSlash(t)
	cliDir := filepath.Join(os.Getenv("HOME"), ".gandhi-gravity", "cli")
	if err := os.MkdirAll(cliDir, 0o700); err != nil {
		t.Fatal(err)
	}
	settingsPath := filepath.Join(cliDir, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"permissions":{"allow":["command(echo hi)"],"deny":["read_file(.env)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := runSlash(t, env, "/permissions")
	if code != 0 || !strings.Contains(out, "[global]") || !strings.Contains(out, "allow command(echo hi)") || !strings.Contains(out, "deny  read_file(.env)") {
		t.Fatalf("permissions code=%d out=%q", code, out)
	}
	if _, err := exec.LookPath("git"); err == nil {
		git := func(args ...string) {
			cmd := exec.Command("git", append([]string{"-C", env.Cwd}, args...)...)
			cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
			if o, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v %s", args, err, o)
			}
		}
		git("init", "-q")
		git("config", "user.email", "t@e.com")
		git("config", "user.name", "T")
		if err := os.WriteFile(filepath.Join(env.Cwd, "a.txt"), []byte("old\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		git("add", "a.txt")
		git("commit", "-qm", "init")
		if err := os.WriteFile(filepath.Join(env.Cwd, "a.txt"), []byte("new\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		code, out, _ := runSlash(t, env, "/diff")
		if code != 0 || !strings.Contains(out, "-old") || !strings.Contains(out, "+new") {
			t.Fatalf("diff code=%d out=%q", code, out)
		}
		code, out, _ = runSlash(t, env, "/diff --stat")
		if code != 0 || !strings.Contains(out, "a.txt") {
			t.Fatalf("diff stat code=%d out=%q", code, out)
		}
		if code, _, _ := runSlash(t, env, "/diff --bogus"); code != 2 {
			t.Fatalf("diff bad flag code=%d", code)
		}
	}
	// /rewind with no checkpoints still succeeds listing.
	if code, _, errOut := runSlash(t, env, "/rewind --json"); code != 0 {
		t.Fatalf("rewind list code=%d stderr=%q", code, errOut)
	}
	var arr []any
	if _, out, _ := runSlash(t, env, "/rewind --json"); json.Unmarshal([]byte(out), &arr) != nil {
		t.Fatalf("rewind json invalid: %q", out)
	}
}

func TestSlashPermissionsEditAndCostCap(t *testing.T) {
	env, _ := setupSlash(t)
	cliDir := filepath.Join(os.Getenv("HOME"), ".gandhi-gravity", "cli")
	if err := os.MkdirAll(cliDir, 0o700); err != nil {
		t.Fatal(err)
	}
	settingsPath := filepath.Join(cliDir, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"trustedWorkspaces":["/x"],"permissions":{"allow":["command(echo old)"]},"spendCaps":{"dailyUsd":5}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runSlash(t, env, "/permissions allow command(echo new)"); code != 0 || !strings.Contains(out, "Global rule allow(command(echo new))") {
		t.Fatalf("perm add code=%d out=%q", code, out)
	}
	if code, out, _ := runSlash(t, env, "/permissions remove command(echo old)"); code != 0 || !strings.Contains(out, "Removed global rule") {
		t.Fatalf("perm remove code=%d out=%q", code, out)
	}
	if code, _, _ := runSlash(t, env, "/permissions remove nope"); code != 1 {
		t.Fatalf("perm remove missing code=%d", code)
	}
	if code, out, _ := runSlash(t, env, "/cost cap 2.50"); code != 0 || !strings.Contains(out, "$2.50") {
		t.Fatalf("cost cap code=%d out=%q", code, out)
	}
	if code, _, _ := runSlash(t, env, "/cost cap -1"); code != 2 {
		t.Fatalf("cost cap bad code=%d", code)
	}
	if code, out, _ := runSlash(t, env, "/cost reset-cap"); code != 0 || !strings.Contains(out, "reset") {
		t.Fatalf("cost reset code=%d out=%q", code, out)
	}
	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		TrustedWorkspaces []string `json:"trustedWorkspaces"`
		Permissions       struct {
			Allow []string `json:"allow"`
		} `json:"permissions"`
		SpendCaps struct {
			DailyUSD      float64 `json:"dailyUsd"`
			PerSessionUSD float64 `json:"perSessionUsd"`
		} `json:"spendCaps"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("settings invalid: %v: %s", err, raw)
	}
	if len(doc.TrustedWorkspaces) != 1 || len(doc.Permissions.Allow) != 1 || doc.Permissions.Allow[0] != "command(echo new)" ||
		doc.SpendCaps.DailyUSD != 5 || doc.SpendCaps.PerSessionUSD != 0 {
		t.Fatalf("settings after edits = %s", raw)
	}
}

func TestSlashSettingsCorruptionBackup(t *testing.T) {
	env, _ := setupSlash(t)
	cliDir := filepath.Join(os.Getenv("HOME"), ".gandhi-gravity", "cli")
	if err := os.MkdirAll(cliDir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cliDir, "settings.json")
	if err := os.WriteFile(path, []byte(`{bad json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runSlash(t, env, "/permissions allow command(echo ok)"); code != 0 || !strings.Contains(out, "allow(command(echo ok))") {
		t.Fatalf("recover edit code=%d out=%q", code, out)
	}
	matches, _ := filepath.Glob(path + ".corrupted.*")
	if len(matches) != 1 {
		t.Fatalf("backup files = %v", matches)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), "command(echo ok)") {
		t.Fatalf("new settings = %s err=%v", raw, err)
	}
}

func FuzzParseSlash(f *testing.F) {
	f.Add("/code-review --fix")
	f.Add("/")
	f.Add("//")
	f.Add("plain prompt")
	f.Fuzz(func(t *testing.T, in string) {
		name, args, ok := Parse(in)
		if ok && name == "" {
			t.Fatalf("ok with empty name for %q", in)
		}
		_ = args
	})
}

func TestSlashPermissionsScopes(t *testing.T) {
	env, _ := setupSlash(t)
	if code, out, _ := runSlash(t, env, "/permissions project allow command(echo p)"); code != 0 || !strings.Contains(out, "Project rule") {
		t.Fatalf("project add code=%d out=%q", code, out)
	}
	projFile := filepath.Join(env.Cwd, ".agents", "settings.json")
	raw, err := os.ReadFile(projFile)
	if err != nil || !strings.Contains(string(raw), "command(echo p)") {
		t.Fatalf("project file=%s err=%v", raw, err)
	}
	if code, _, _ := runSlash(t, env, "/permissions shared deny read_file(secret.txt)"); code != 0 {
		t.Fatalf("shared add code=%d", code)
	}
	sharedFile := filepath.Join(env.Cwd, ".agents", "shared-settings.json")
	if raw, err := os.ReadFile(sharedFile); err != nil || !strings.Contains(string(raw), "read_file(secret.txt)") {
		t.Fatalf("shared file=%s err=%v", raw, err)
	}
	if code, out, _ := runSlash(t, env, "/permissions project remove command(echo p)"); code != 0 || !strings.Contains(out, "Removed project rule") {
		t.Fatalf("project remove code=%d out=%q", code, out)
	}
	if code, _, _ := runSlash(t, env, "/permissions bogus allow x"); code != 2 {
		t.Fatalf("bad scope code=%d", code)
	}
}
