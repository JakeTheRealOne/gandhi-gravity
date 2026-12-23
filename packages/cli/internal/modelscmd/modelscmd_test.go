package modelscmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

func setupHome(t *testing.T, pass string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	passFile := filepath.Join(t.TempDir(), "passphrase")
	if err := os.WriteFile(passFile, []byte(pass+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(passFile, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GG_VAULT_PASSPHRASE_FILE", passFile)
	return home
}

func runCLI(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errBuf bytes.Buffer
	code := Run(args, strings.NewReader(stdin), &out, &errBuf)
	return code, out.String(), errBuf.String()
}

func openTestVault(t *testing.T) *vault.Vault {
	t.Helper()
	v, err := vault.New(vault.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Unlock(nil); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestHelpAndUsageExitCodes(t *testing.T) {
	setupHome(t, "models-test-pass")

	code, out, errOut := runCLI(t, "")
	if code != 2 || out != "" || !strings.Contains(errOut, "Usage: gg models") {
		t.Fatalf("no args: code=%d out=%q err=%q", code, out, errOut)
	}
	helpCases := [][]string{
		{"help"}, {"-h"}, {"--help"},
		{"list", "--help"}, {"add", "-h"}, {"edit", "some/model", "--help"},
		{"sync", "--help"}, {"router", "--help"},
	}
	for _, args := range helpCases {
		code, out, errOut = runCLI(t, "", args...)
		if code != 0 || !strings.Contains(out, "Usage: gg models") || errOut != "" {
			t.Fatalf("help %v: code=%d out=%q err=%q", args, code, out, errOut)
		}
	}
	usageCases := [][]string{
		{"bogus"},
		{"add"},
		{"add", "a/b", "extra"},
		{"add", "a/b", "--bogus"},
		{"list", "extra"},
		{"edit"},
		{"edit", "a/b", "extra"},
		{"edit", "a/b", "--bogus"},
		{"sync", "a", "b"},
		{"sync", "--key"},
		{"router", "extra"},
		{"router", "--enable", "--disable"},
		{"router", "--bogus"},
	}
	for _, args := range usageCases {
		code, _, errOut = runCLI(t, "", args...)
		if code != 2 {
			t.Fatalf("usage %v: code=%d err=%q", args, code, errOut)
		}
	}
	code, _, errOut = runCLI(t, "", "bogus")
	if !strings.Contains(errOut, "unknown subcommand") {
		t.Fatalf("unknown subcommand err = %q", errOut)
	}
}

func TestAddListEdit(t *testing.T) {
	setupHome(t, "models-test-pass")
	id := "openrouter/anthropic/claude-test"
	keyID := "11111111-1111-4111-8111-111111111111"

	code, out, errOut := runCLI(t, "", "add", id,
		"--provider-adapter", "openrouter",
		"--model-slug", "anthropic/claude-test",
		"--vault-key-id", keyID,
		"--label", "Claude Test")
	if code != 0 || !strings.Contains(out, id) {
		t.Fatalf("add: code=%d out=%q err=%q", code, out, errOut)
	}

	code, out, errOut = runCLI(t, "", "list")
	if code != 0 {
		t.Fatalf("list: code=%d err=%q", code, errOut)
	}
	for _, want := range []string{id, "openrouter", "anthropic/claude-test", keyID, "Claude Test", "Auto router: enabled", "fast: -"} {
		if !strings.Contains(out, want) {
			t.Fatalf("list output missing %q: %q", want, out)
		}
	}

	code, out, errOut = runCLI(t, "", "list", "--json")
	if code != 0 {
		t.Fatalf("list --json: code=%d err=%q", code, errOut)
	}
	var listed daemon.ModelsConfig
	if err := json.Unmarshal([]byte(out), &listed); err != nil {
		t.Fatalf("list --json parse: %v (%q)", err, out)
	}
	if len(listed.Models) != 1 || listed.Models[0].ID != id || listed.Models[0].Label != "Claude Test" ||
		!listed.AutoRouter.Enabled {
		t.Fatalf("list --json = %+v", listed)
	}

	// Edit all supported fields.
	code, out, errOut = runCLI(t, "", "edit", id,
		"--label", "Renamed",
		"--context-length", "200000",
		"--max-output-tokens", "8192",
		"--temperature", "0.3",
		"--top-p", "0.9",
		"--thinking-mode", "token_budget",
		"--thinking-budget", "4096")
	if code != 0 {
		t.Fatalf("edit: code=%d out=%q err=%q", code, out, errOut)
	}
	for _, want := range []string{"ID: " + id, "Label: Renamed", "Effective context size: 200000", "Max output tokens: 8192",
		"Temperature: 0.3", "Top P: 0.9", "Thinking mode: token_budget", "Thinking budget: 4096"} {
		if !strings.Contains(out, want) {
			t.Fatalf("edit output missing %q: %q", want, out)
		}
	}

	// No edit flags shows the current profile.
	code, out, errOut = runCLI(t, "", "edit", id)
	if code != 0 || !strings.Contains(out, "Label: Renamed") || !strings.Contains(out, "Effective context size: 200000") {
		t.Fatalf("show: code=%d out=%q err=%q", code, out, errOut)
	}

	reg, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p, err := reg.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if p.MaxHardwareContext != 200000 || p.EffectiveContextSize != 200000 || p.MaxOutputTokens != 8192 ||
		p.Parameters.Temperature == nil || *p.Parameters.Temperature != 0.3 ||
		p.Parameters.TopP == nil || *p.Parameters.TopP != 0.9 ||
		p.Thinking.Mode != "token_budget" || p.Thinking.BudgetTokens != 4096 {
		t.Fatalf("edited profile = %+v", p)
	}

	// Edit --json.
	code, out, errOut = runCLI(t, "", "edit", id, "--label", "Json Label", "--json")
	if code != 0 {
		t.Fatalf("edit --json: code=%d err=%q", code, errOut)
	}
	var edited daemon.ModelProfile
	if err := json.Unmarshal([]byte(out), &edited); err != nil {
		t.Fatalf("edit --json parse: %v (%q)", err, out)
	}
	if edited.ID != id || edited.Label != "Json Label" {
		t.Fatalf("edit --json = %+v", edited)
	}

	// Validation errors from daemon exit 1 and leave the profile untouched.
	code, _, errOut = runCLI(t, "", "edit", id, "--label", "Broken", "--default-effort", "high")
	if code != 1 || !strings.Contains(errOut, "defaultEffort") {
		t.Fatalf("default-effort validation: code=%d err=%q", code, errOut)
	}
	code, _, errOut = runCLI(t, "", "edit", id, "--temperature", "3")
	if code != 1 {
		t.Fatalf("temperature validation: code=%d err=%q", code, errOut)
	}
	code, _, errOut = runCLI(t, "", "edit", "openrouter/missing", "--label", "X")
	if code != 1 {
		t.Fatalf("edit missing: code=%d err=%q", code, errOut)
	}
	p, err = reg.Get(id)
	if err != nil || p.Label != "Json Label" || p.Thinking.DefaultEffort != "" || *p.Parameters.Temperature != 0.3 {
		t.Fatalf("failed edits mutated profile: %+v, %v", p, err)
	}

	// Add validation errors.
	addErrs := [][]string{
		{"add", "claude", "--provider-adapter", "openrouter", "--model-slug", "claude", "--label", "X"},
		{"add", "openrouter/x", "--provider-adapter", "bogus", "--model-slug", "x", "--label", "X"},
		{"add", "openrouter/x", "--provider-adapter", "openrouter", "--model-slug", "x"},
	}
	for _, args := range addErrs {
		code, _, errOut = runCLI(t, "", args...)
		if code != 1 {
			t.Fatalf("add %v: code=%d err=%q", args, code, errOut)
		}
	}
	list, err := reg.List()
	if err != nil || len(list) != 1 {
		t.Fatalf("failed adds wrote models: %+v, %v", list, err)
	}

	code, out, errOut = runCLI(t, "", "add", "local/llama", "--provider-adapter", "ollama", "--model-slug", "llama3", "--label", "Llama", "--json")
	if code != 0 || !strings.Contains(out, `"id": "local/llama"`) {
		t.Fatalf("add --json: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, _ = runCLI(t, "", "list")
	if code != 0 || !strings.Contains(out, "local/llama") || !strings.Contains(out, "ollama") {
		t.Fatalf("list after second add: code=%d out=%q", code, out)
	}
}

func TestRouter(t *testing.T) {
	setupHome(t, "models-test-pass")
	for _, id := range []string{"openrouter/a", "openrouter/b"} {
		code, _, errOut := runCLI(t, "", "add", id, "--provider-adapter", "openrouter", "--model-slug", strings.TrimPrefix(id, "openrouter/"), "--label", strings.ToUpper(id))
		if code != 0 {
			t.Fatalf("add %s: code=%d err=%q", id, code, errOut)
		}
	}

	code, out, errOut := runCLI(t, "", "router")
	if code != 0 || !strings.Contains(out, "Auto router: enabled") || !strings.Contains(out, "fast: -") {
		t.Fatalf("router show: code=%d out=%q err=%q", code, out, errOut)
	}

	code, out, errOut = runCLI(t, "", "router",
		"--fast", "openrouter/a",
		"--coding", "openrouter/b",
		"--reasoning", "openrouter/a",
		"--local-private", "openrouter/b",
		"--fallback", "coding, fast",
		"--json")
	if code != 0 {
		t.Fatalf("router set: code=%d out=%q err=%q", code, out, errOut)
	}
	var ar daemon.AutoRouterConfig
	if err := json.Unmarshal([]byte(out), &ar); err != nil {
		t.Fatalf("router --json parse: %v (%q)", err, out)
	}
	if !ar.Enabled || ar.Slots["fast"] != "openrouter/a" || ar.Slots["coding"] != "openrouter/b" ||
		ar.Slots["reasoning"] != "openrouter/a" || ar.Slots["localPrivate"] != "openrouter/b" ||
		len(ar.FallbackOrder) != 2 || ar.FallbackOrder[0] != "coding" || ar.FallbackOrder[1] != "fast" {
		t.Fatalf("router config = %+v", ar)
	}

	// Disable/enable toggle.
	code, out, _ = runCLI(t, "", "router", "--disable", "--json")
	if code != 0 {
		t.Fatalf("router disable: code=%d out=%q", code, out)
	}
	ar = daemon.AutoRouterConfig{}
	if err := json.Unmarshal([]byte(out), &ar); err != nil || ar.Enabled {
		t.Fatalf("router disable config = %+v, %v", ar, err)
	}
	code, _, _ = runCLI(t, "", "router", "--enable")
	if code != 0 {
		t.Fatalf("router enable: code=%d", code)
	}

	// Empty values clear a slot and the fallback order.
	code, out, errOut = runCLI(t, "", "router", "--fast", "", "--fallback", "", "--json")
	if code != 0 {
		t.Fatalf("router clear: code=%d out=%q err=%q", code, out, errOut)
	}
	ar = daemon.AutoRouterConfig{}
	if err := json.Unmarshal([]byte(out), &ar); err != nil {
		t.Fatalf("router clear parse: %v (%q)", err, out)
	}
	if ar.Slots["fast"] != "" || len(ar.FallbackOrder) != 0 || ar.Slots["coding"] != "openrouter/b" {
		t.Fatalf("router clear = %+v", ar)
	}

	// Validation errors come from the daemon and exit 1.
	for _, args := range [][]string{
		{"router", "--fast", "openrouter/missing"},
		{"router", "--fallback", "bogus"},
		{"router", "--fallback", "fast,fast"},
	} {
		code, _, errOut = runCLI(t, "", args...)
		if code != 1 {
			t.Fatalf("%v: code=%d err=%q", args, code, errOut)
		}
	}
}

const catalogBody = `{"data":[
 {"id":"anthropic/claude-test","name":"Claude Test","context_length":200000,
  "top_provider":{"max_completion_tokens":8192},
  "pricing":{"prompt":"0.000003","completion":"0.000015"},
  "supported_parameters":["tools","response_format"],
  "architecture":{"input_modalities":["image"]}},
 {"id":"openai/gpt-test","context_length":128000}
]}`

func TestSyncCatalogWithVaultKey(t *testing.T) {
	home := setupHome(t, "models-test-pass")
	secret := "sk-or-v1-modelscmd-secret-42"

	// No keys yet.
	code, out, errOut := runCLI(t, "", "sync")
	if code != 0 || !strings.Contains(out, "No enabled vault keys") {
		t.Fatalf("sync empty: code=%d out=%q err=%q", code, out, errOut)
	}
	code, _, errOut = runCLI(t, "", "sync", "openrouter")
	if code != 1 || !strings.Contains(errOut, "no enabled vault key") {
		t.Fatalf("sync missing key: code=%d err=%q", code, errOut)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/broken/models":
			w.WriteHeader(http.StatusInternalServerError)
		case "/models":
			if r.Header.Get("Authorization") != "Bearer "+secret {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, catalogBody)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	v := openTestVault(t)
	meta, err := v.AddKey(vault.AddKeyInput{Provider: "openrouter", Secret: secret, BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}

	code, out, errOut = runCLI(t, "", "sync", "openrouter", "--json")
	if code != 0 {
		t.Fatalf("sync --json: code=%d out=%q err=%q", code, out, errOut)
	}
	if strings.Contains(out+errOut, secret) {
		t.Fatal("secret leaked in sync output")
	}
	var report syncReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("sync --json parse: %v (%q)", err, out)
	}
	if len(report.Results) != 1 || report.Results[0].Provider != "openrouter" ||
		report.Results[0].VaultKeyID != meta.KeyID || report.Results[0].Added != 2 {
		t.Fatalf("sync report = %+v", report)
	}

	raw, err := os.ReadFile(filepath.Join(home, ".gandhi-gravity", "config", "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(secret)) {
		t.Fatal("models.json leaks secret")
	}
	reg, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	synced, err := reg.Get("openrouter/anthropic/claude-test")
	if err != nil {
		t.Fatal(err)
	}
	if synced.Label != "Claude Test" || synced.VaultKeyID != meta.KeyID ||
		synced.MaxHardwareContext != 200000 || synced.EffectiveContextSize != 200000 ||
		synced.MaxOutputTokens != 8192 || !synced.Capabilities.Tools || !synced.Capabilities.Vision ||
		!synced.Capabilities.StructuredOutputs || synced.PricingPer1MTokensUSD.Input != 3 ||
		synced.PricingPer1MTokensUSD.Output != 15 || synced.Thinking.Mode != "off" {
		t.Fatalf("synced profile = %+v", synced)
	}
	second, err := reg.Get("openrouter/openai/gpt-test")
	if err != nil || second.Label != "openai/gpt-test" || second.EffectiveContextSize != 128000 {
		t.Fatalf("second synced profile = %+v, %v", second, err)
	}

	// Re-sync is idempotent and prints the added count.
	code, out, errOut = runCLI(t, "", "sync", "openrouter")
	if code != 0 || !strings.Contains(out, "openrouter: 0 model(s) added") {
		t.Fatalf("sync again: code=%d out=%q err=%q", code, out, errOut)
	}

	// --key alone infers the provider from the vault key.
	code, out, errOut = runCLI(t, "", "sync", "--key", meta.KeyID)
	if code != 0 || !strings.Contains(out, "openrouter: 0 model(s) added") {
		t.Fatalf("sync --key alone: code=%d out=%q err=%q", code, out, errOut)
	}

	// Argument/key errors.
	missingKey := "99999999-9999-4999-8999-999999999999"
	if code, _, errOut = runCLI(t, "", "sync", "openrouter", "--key", missingKey); code != 1 || !strings.Contains(errOut, "not found") {
		t.Fatalf("sync missing --key: code=%d err=%q", code, errOut)
	}
	if code, _, errOut = runCLI(t, "", "sync", "openai", "--key", meta.KeyID); code != 2 || !strings.Contains(errOut, "belongs to provider") {
		t.Fatalf("sync mismatched --key: code=%d err=%q", code, errOut)
	}

	// Multiple enabled keys for the same provider require --key.
	meta2, err := v.AddKey(vault.AddKeyInput{Provider: "openrouter", Secret: secret, Label: "second", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if code, _, errOut = runCLI(t, "", "sync", "openrouter"); code != 2 || !strings.Contains(errOut, "--key") {
		t.Fatalf("sync ambiguous: code=%d err=%q", code, errOut)
	}
	if code, out, errOut = runCLI(t, "", "sync", "openrouter", "--key", meta2.KeyID); code != 0 || !strings.Contains(out, "0 model(s) added") {
		t.Fatalf("sync --key disambiguated: code=%d out=%q err=%q", code, out, errOut)
	}

	// Disabled key is rejected.
	if _, err := v.SetKeyEnabled(meta2.KeyID, false); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut = runCLI(t, "", "sync", "openrouter", "--key", meta2.KeyID); code != 1 || !strings.Contains(errOut, "disabled") {
		t.Fatalf("sync disabled key: code=%d err=%q", code, errOut)
	}

	// Provider error exits 1 without leaking the secret.
	broken := srv.URL + "/broken"
	if _, err := v.UpdateKey(meta.KeyID, vault.UpdateKeyInput{BaseURL: &broken}); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI(t, "", "sync", "openrouter", "--key", meta.KeyID)
	if code != 1 || strings.Contains(out+errOut, secret) {
		t.Fatalf("sync broken endpoint: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestSyncAllProviders(t *testing.T) {
	setupHome(t, "models-test-pass")
	secret := "sk-all-secret-77"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"test-model","name":"Test Model","context_length":64000}]}`)
	}))
	defer srv.Close()

	v := openTestVault(t)
	if _, err := v.AddKey(vault.AddKeyInput{Provider: "openrouter", Secret: secret, BaseURL: srv.URL}); err != nil {
		t.Fatal(err)
	}
	if _, err := v.AddKey(vault.AddKeyInput{Provider: "openai", Secret: secret, BaseURL: srv.URL}); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := runCLI(t, "", "sync", "--json")
	if code != 0 {
		t.Fatalf("sync all: code=%d out=%q err=%q", code, out, errOut)
	}
	if strings.Contains(out+errOut, secret) {
		t.Fatal("secret leaked in sync output")
	}
	var report syncReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("sync all parse: %v (%q)", err, out)
	}
	if len(report.Results) != 2 {
		t.Fatalf("sync all results = %+v", report)
	}
	for i, want := range []string{"openrouter", "openai"} {
		r := report.Results[i]
		if r.Provider != want || r.Added != 1 || r.VaultKeyID == "" {
			t.Fatalf("result %d = %+v, want provider %s", i, r, want)
		}
	}
	reg, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"openrouter/test-model", "openai/test-model"} {
		if _, err := reg.Get(id); err != nil {
			t.Fatalf("missing synced model %s: %v", id, err)
		}
	}

	// Ambiguous keys across providers fail with guidance.
	if _, err := v.AddKey(vault.AddKeyInput{Provider: "openai", Secret: secret, Label: "second", BaseURL: srv.URL}); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = runCLI(t, "", "sync")
	if code != 2 || !strings.Contains(errOut, "multiple enabled vault keys") {
		t.Fatalf("sync ambiguous all: code=%d err=%q", code, errOut)
	}
}
