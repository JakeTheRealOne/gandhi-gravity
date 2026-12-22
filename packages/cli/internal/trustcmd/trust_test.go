package trustcmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runTrust(t *testing.T, cwd string, args ...string) (int, string, string) {
	t.Helper()
	var out, errBuf bytes.Buffer
	code := Run(args, cwd, strings.NewReader(""), &out, &errBuf)
	return code, out.String(), errBuf.String()
}

func TestTrustCommandFlow(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	ws := t.TempDir()

	code, out, errOut := runTrust(t, ws, "status")
	if code != 0 || !strings.Contains(out, "restricted: "+ws) || !strings.Contains(out, "Restricted Mode") {
		t.Fatalf("status restricted exit=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runTrust(t, ws, "list")
	if code != 0 || !strings.Contains(out, "No trusted workspaces") {
		t.Fatalf("list empty exit=%d out=%q err=%q", code, out, errOut)
	}

	code, out, errOut = runTrust(t, ws, "add")
	if code != 0 || !strings.Contains(out, "trusted: "+ws) {
		t.Fatalf("add exit=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runTrust(t, ws, "status", ".")
	if code != 0 || !strings.Contains(out, "trusted: "+ws) {
		t.Fatalf("status trusted exit=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runTrust(t, ws, "list")
	if code != 0 || strings.TrimSpace(out) != ws {
		t.Fatalf("list exit=%d out=%q err=%q", code, out, errOut)
	}
	// Settings file exists under the CLI config dir and records the workspace.
	raw, err := os.ReadFile(filepath.Join(home, ".gandhi-gravity", "cli", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		TrustedWorkspaces []string `json:"trustedWorkspaces"`
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		t.Fatal(err)
	}
	if len(settings.TrustedWorkspaces) != 1 || settings.TrustedWorkspaces[0] != ws {
		t.Fatalf("settings.json = %s", raw)
	}

	// Remove with a relative path resolves against cwd.
	other := t.TempDir()
	code, _, errOut = runTrust(t, ws, "add", other)
	if code != 0 {
		t.Fatalf("add other err=%q", errOut)
	}
	rel, err := filepath.Rel(ws, other)
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runTrust(t, ws, "remove", rel)
	if code != 0 || !strings.Contains(out, "restricted: ") {
		t.Fatalf("remove exit=%d out=%q err=%q", code, out, errOut)
	}
	code, out, _ = runTrust(t, ws, "status", other)
	if code != 0 || !strings.Contains(out, "restricted: ") {
		t.Fatalf("other still trusted: %q", out)
	}

	// Errors.
	if code, _, errOut = runTrust(t, ws, "add", filepath.Join(ws, "missing")); code != 1 || !strings.Contains(errOut, "gg trust:") {
		t.Fatalf("add missing exit=%d err=%q", code, errOut)
	}
	if code, _, _ = runTrust(t, ws, "bogus"); code != 2 {
		t.Fatalf("bogus exit=%d", code)
	}
	if code, _, _ = runTrust(t, ws); code != 2 {
		t.Fatalf("no args exit=%d", code)
	}
	if code, _, _ = runTrust(t, ws, "list", "extra"); code != 2 {
		t.Fatalf("list extra exit=%d", code)
	}
	if code, out, _ = runTrust(t, ws, "status", "--help"); code != 0 || !strings.Contains(out, "Usage: gg trust") {
		t.Fatalf("help exit=%d out=%q", code, out)
	}
	// Corrupt trust settings fail closed.
	if err := os.WriteFile(filepath.Join(home, ".gandhi-gravity", "cli", "settings.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, _ = runTrust(t, ws, "status"); code != 1 {
		t.Fatalf("corrupt status exit=%d", code)
	}
}
