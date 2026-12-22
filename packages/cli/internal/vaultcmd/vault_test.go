package vaultcmd

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var uuidRe = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

func setupCLI(t *testing.T, pass string) string {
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

func runCLI(stdin string, args ...string) (int, string, string) {
	var out, errBuf bytes.Buffer
	code := Run(args, strings.NewReader(stdin), &out, &errBuf)
	return code, out.String(), errBuf.String()
}

func extractID(t *testing.T, output string) string {
	t.Helper()
	id := uuidRe.FindString(output)
	if id == "" {
		t.Fatalf("no key id in output: %q", output)
	}
	return id
}

func TestCLIVaultFlow(t *testing.T) {
	home := setupCLI(t, "cli-test-passphrase")
	secret := "sk-or-v1-cli-secret-9f2a"

	code, out, errOut := runCLI(secret+"\n", "add", "openrouter", "--label", "Personal", "--header", "X-Title=Gandhi")
	if code != 0 {
		t.Fatalf("add exit=%d stderr=%q", code, errOut)
	}
	if strings.Contains(out+errOut, secret) {
		t.Fatal("secret leaked in add output")
	}
	id := extractID(t, out)

	// Vault file must not contain plaintext secret or header value.
	raw, err := os.ReadFile(filepath.Join(home, ".gandhi-gravity", "vault.enc"))
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{secret, "Gandhi", "Personal"} {
		if bytes.Contains(raw, []byte(needle)) {
			t.Fatalf("vault.enc leaks plaintext %q", needle)
		}
	}

	code, out, errOut = runCLI("", "list")
	if code != 0 {
		t.Fatalf("list exit=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{id, "openrouter", "Personal", "sk-or-...9f2a", "enabled"} {
		if !strings.Contains(out, want) {
			t.Fatalf("list output missing %q: %q", want, out)
		}
	}
	for _, bad := range []string{secret, "Gandhi"} {
		if strings.Contains(out, bad) {
			t.Fatalf("list leaks %q", bad)
		}
	}

	// Edit label + disable, then re-enable.
	code, out, errOut = runCLI("", "edit", id, "--label", "Work", "--disable")
	if code != 0 || !strings.Contains(out, "Work") || !strings.Contains(out, "disabled") {
		t.Fatalf("edit disable exit=%d out=%q err=%q", code, out, errOut)
	}
	code, out, _ = runCLI("", "list")
	if code != 0 || !strings.Contains(out, "Work") || !strings.Contains(out, "disabled") {
		t.Fatalf("list after disable: exit=%d out=%q", code, out)
	}

	// Rotate secret.
	rotated := "sk-or-v1-cli-rotated-1234"
	code, out, errOut = runCLI(rotated+"\n", "rotate", id)
	if code != 0 {
		t.Fatalf("rotate exit=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "sk-or-...1234") || strings.Contains(out+errOut, rotated) {
		t.Fatalf("rotate output = %q", out)
	}

	// Point at a local test server and test connectivity.
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/reject/") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/models" {
			gotAuth = r.Header.Get("Authorization")
			if gotAuth != "Bearer "+rotated {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	code, out, errOut = runCLI("", "edit", id, "--base-url", srv.URL, "--enable")
	if code != 0 || !strings.Contains(out, "enabled") {
		t.Fatalf("edit base-url exit=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runCLI("", "test", id)
	if code != 0 {
		t.Fatalf("test exit=%d out=%q err=%q", code, out, errOut)
	}
	if !strings.Contains(out, "OK") || !strings.Contains(out, "valid") {
		t.Fatalf("test output = %q", out)
	}
	if gotAuth != "Bearer "+rotated {
		t.Fatalf("server saw auth header %q", gotAuth)
	}
	if strings.Contains(out+errOut, rotated) {
		t.Fatal("test output leaked secret")
	}

	// Rejected key -> invalid, exit 1.
	code, out, errOut = runCLI("", "edit", id, "--base-url", srv.URL+"/reject")
	if code != 0 {
		t.Fatalf("edit reject base-url exit=%d err=%q", code, errOut)
	}
	code, out, errOut = runCLI("", "test", id)
	if code != 1 || !strings.Contains(out, "invalid") || !strings.Contains(out, "401") {
		t.Fatalf("invalid test exit=%d out=%q err=%q", code, out, errOut)
	}

	// Remove key.
	code, out, errOut = runCLI("", "remove", id)
	if code != 0 || !strings.Contains(out, "Removed key") {
		t.Fatalf("remove exit=%d out=%q err=%q", code, out, errOut)
	}
	code, out, _ = runCLI("", "list")
	if code != 0 || !strings.Contains(out, "No keys in vault.") {
		t.Fatalf("list after remove: exit=%d out=%q", code, out)
	}

	// unlock / lock / help.
	if code, out, _ = runCLI("", "unlock"); code != 0 || !strings.Contains(out, "argon2id") {
		t.Fatalf("unlock exit=%d out=%q", code, out)
	}
	if code, out, _ = runCLI("", "lock"); code != 0 || !strings.Contains(out, "locked") {
		t.Fatalf("lock exit=%d out=%q", code, out)
	}
	if code, out, _ = runCLI("", "help"); code != 0 || !strings.Contains(out, "Usage: gg vault") {
		t.Fatalf("help exit=%d out=%q", code, out)
	}
	if code, _, _ = runCLI("", "bogus"); code != 2 {
		t.Fatalf("bogus exit=%d, want 2", code)
	}
}

func TestCLIErrors(t *testing.T) {
	setupCLI(t, "cli-error-passphrase")

	cases := []struct {
		name  string
		stdin string
		args  []string
		code  int
	}{
		{"add no provider", "", []string{"add"}, 2},
		{"unknown provider", "sk-secret-123456\n", []string{"add", "bogus"}, 1},
		{"empty secret", "\n", []string{"add", "openai"}, 1},
		{"missing base url", "sk-secret-123456\n", []string{"add", "openai-compatible"}, 1},
		{"bad header flag", "sk-secret-123456\n", []string{"add", "openai", "--header", "NoEquals"}, 1},
		{"bad base url", "sk-secret-123456\n", []string{"add", "openai", "--base-url", "ftp://bad.test"}, 1},
		{"edit no flags", "", []string{"edit", "00000000-0000-4000-8000-000000000000"}, 1},
		{"edit unknown key", "", []string{"edit", "00000000-0000-4000-8000-000000000000", "--label", "x"}, 1},
		{"edit conflicting flags", "", []string{"edit", "00000000-0000-4000-8000-000000000000", "--enable", "--disable"}, 2},
		{"test unknown key", "", []string{"test", "00000000-0000-4000-8000-000000000000"}, 1},
		{"remove unknown key", "", []string{"remove", "00000000-0000-4000-8000-000000000000"}, 1},
		{"rotate unknown key", "sk-secret-123456\n", []string{"rotate", "00000000-0000-4000-8000-000000000000"}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, out, errOut := runCLI(tc.stdin, tc.args...)
			if code != tc.code {
				t.Fatalf("exit=%d want %d (stdout=%q stderr=%q)", code, tc.code, out, errOut)
			}
			if strings.Contains(out+errOut, "sk-secret-123456") {
				t.Fatal("secret leaked in error output")
			}
		})
	}
}

func TestCLIListEmpty(t *testing.T) {
	setupCLI(t, "cli-empty-passphrase")
	code, out, errOut := runCLI("", "list")
	if code != 0 || !strings.Contains(out, "No keys in vault.") {
		t.Fatalf("list empty exit=%d out=%q err=%q", code, out, errOut)
	}
	code, out, _ = runCLI("", "test")
	if code != 0 || !strings.Contains(out, "No keys in vault.") {
		t.Fatalf("test empty exit=%d out=%q", code, out)
	}
}
