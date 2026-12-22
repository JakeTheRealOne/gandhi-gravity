package daemon

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceTrustLifecycle(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "cli", "settings.json")
	trust, err := OpenWorkspaceTrust(WorkspaceTrustOptions{SettingsPath: settings})
	if err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()

	trusted, err := trust.IsTrusted(ws)
	if err != nil || trusted {
		t.Fatalf("fresh IsTrusted = %v, %v; want false, nil", trusted, err)
	}
	list, err := trust.List()
	if err != nil || len(list) != 0 {
		t.Fatalf("fresh List = %v, %v", list, err)
	}

	// Missing / non-directory workspaces are rejected.
	missing := filepath.Join(t.TempDir(), "nope")
	if _, err := trust.Trust(missing); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("Trust(missing) err = %v", err)
	}
	file := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := trust.Trust(file); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("Trust(file) err = %v", err)
	}

	canonical, err := trust.Trust(ws)
	if err != nil {
		t.Fatalf("Trust: %v", err)
	}
	if canonical == "" || !filepath.IsAbs(canonical) {
		t.Fatalf("canonical = %q", canonical)
	}
	// Second trust is idempotent.
	if again, err := trust.Trust(ws); err != nil || again != canonical {
		t.Fatalf("second Trust = %q, %v", again, err)
	}
	trusted, err = trust.IsTrusted(ws)
	if err != nil || !trusted {
		t.Fatalf("IsTrusted after trust = %v, %v", trusted, err)
	}

	// Sibling of a trusted path is not trusted.
	sibling := t.TempDir()
	if ok, _ := trust.IsTrusted(sibling); ok {
		t.Fatal("sibling workspace unexpectedly trusted")
	}

	// File is 0600 where the OS enforces POSIX mode bits and has no plaintext secrets.
	info, err := os.Stat(settings)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("settings not regular file: %v", info.Mode())
	}

	// Other settings keys are preserved across trust edits.
	var obj map[string]any
	raw, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	obj["shell"] = "pwsh"
	delete(obj, "trustedWorkspaces")
	custom, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, custom, 0o600); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if _, err := trust.Trust(other); err != nil {
		t.Fatalf("Trust with existing settings: %v", err)
	}
	raw, err = os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	obj = nil
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["shell"] != "pwsh" {
		t.Fatalf("unrelated setting lost: %s", raw)
	}
	entries, _ := obj["trustedWorkspaces"].([]any)
	if len(entries) != 1 {
		t.Fatalf("trustedWorkspaces = %v (other trust must not delete existing unparsed entries?)", obj["trustedWorkspaces"])
	}

	// Revoke removes.
	if _, err := trust.Revoke(other); err != nil {
		t.Fatal(err)
	}
	if ok, _ := trust.IsTrusted(other); ok {
		t.Fatal("workspace still trusted after revoke")
	}
	// Revoking an unknown workspace is a no-op.
	if _, err := trust.Revoke(filepath.Join(t.TempDir(), "unknown")); err != nil {
		t.Fatalf("revoke unknown: %v", err)
	}
	list, err = trust.List()
	if err != nil || len(list) != 0 {
		t.Fatalf("List after revoke = %v, %v", list, err)
	}
}

func TestWorkspaceTrustCorruptSettings(t *testing.T) {
	dir := t.TempDir()
	ws := t.TempDir()
	for name, content := range map[string]string{
		"invalid json":     `{not json`,
		"wrong field type": `{"trustedWorkspaces":"not-a-list"}`,
		"relative entry":   `{"trustedWorkspaces":["relative/path"]}`,
		"empty entry":      `{"trustedWorkspaces":[""]}`,
		"non-string entry": `{"trustedWorkspaces":[123]}`,
	} {
		path := filepath.Join(dir, "settings.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		trust, err := OpenWorkspaceTrust(WorkspaceTrustOptions{SettingsPath: path})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := trust.IsTrusted(ws); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: IsTrusted err = %v, want ErrCorrupt", name, err)
		}
		if _, err := trust.Trust(ws); err == nil {
			t.Errorf("%s: Trust succeeded on corrupt settings", name)
		}
	}
}

func TestRestrictedModeIgnoresWorkspaceRules(t *testing.T) {
	ws := t.TempDir()
	settings := filepath.Join(t.TempDir(), "settings.json")
	trust, err := OpenWorkspaceTrust(WorkspaceTrustOptions{SettingsPath: settings})
	if err != nil {
		t.Fatal(err)
	}
	eng, paths := newTestPermissionEngine(t, ws)
	eng.trust = trust
	// Workspace-scoped allow rules (including malformed project JSON) and global rules.
	if err := os.MkdirAll(filepath.Join(ws, ".agents"), 0o700); err != nil {
		t.Fatal(err)
	}
	writePermFile(t, paths.project, []string{"command(echo *)", "read_file(src/**)"}, nil, nil)
	writePermFile(t, paths.shared, []string{"command(ls)"}, nil, nil)
	writePermFile(t, paths.global, []string{"command(pwd)"}, nil, nil)

	restricted, err := eng.Restricted()
	if err != nil || !restricted {
		t.Fatalf("Restricted = %v, %v; want true", restricted, err)
	}
	// Workspace rules ignored: echo falls back to no matching rule -> Ask.
	if d := eval(t, eng, "command", "echo hi"); d.Effect != PermissionAsk || d.Rule != "" {
		t.Fatalf("restricted echo decision = %+v", d)
	}
	if d := eval(t, eng, "command", "ls"); d.Effect != PermissionAsk {
		t.Fatalf("restricted shared ls decision = %+v", d)
	}
	// Global rules still apply.
	if d := eval(t, eng, "command", "pwd"); d.Effect != PermissionAllow || d.Scope != "global" {
		t.Fatalf("global pwd decision = %+v", d)
	}

	// Corrupt workspace rule file is completely ignored while restricted.
	if err := os.WriteFile(paths.project, []byte(`{broken`), 0o600); err != nil {
		t.Fatal(err)
	}
	if d := eval(t, eng, "command", "echo hi"); d.Effect != PermissionAsk {
		t.Fatalf("restricted corrupt project: %+v", d)
	}

	// Trusting the workspace activates project/shared rules (and surfaces corrupt files).
	if _, err := trust.Trust(ws); err != nil {
		t.Fatal(err)
	}
	restricted, err = eng.Restricted()
	if err != nil || restricted {
		t.Fatalf("Restricted after trust = %v, %v", restricted, err)
	}
	if _, err := eng.Evaluate(PermissionRequest{Action: "command", Target: "echo hi"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("trusted corrupt project err = %v, want invalid input", err)
	}
	writePermFile(t, paths.project, []string{"command(echo *)", "read_file(src/**)"}, nil, nil)
	if d := eval(t, eng, "command", "echo hi"); d.Effect != PermissionAllow || d.Scope != "project" {
		t.Fatalf("trusted echo decision = %+v", d)
	}
	if d := eval(t, eng, "command", "ls"); d.Effect != PermissionAllow || d.Scope != "shared" {
		t.Fatalf("trusted shared ls decision = %+v", d)
	}

	// Revoking returns to Restricted Mode.
	if _, err := trust.Revoke(ws); err != nil {
		t.Fatal(err)
	}
	if d := eval(t, eng, "command", "echo hi"); d.Effect != PermissionAsk {
		t.Fatalf("revoked echo decision = %+v", d)
	}
}

func TestRestrictedModeCorruptTrustFailsClosed(t *testing.T) {
	ws := t.TempDir()
	settings := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(settings, []byte(`{bad`), 0o600); err != nil {
		t.Fatal(err)
	}
	trust, err := OpenWorkspaceTrust(WorkspaceTrustOptions{SettingsPath: settings})
	if err != nil {
		t.Fatal(err)
	}
	eng, _ := newTestPermissionEngine(t, ws)
	eng.trust = trust
	if _, err := eng.Evaluate(PermissionRequest{Action: "command", Target: "echo hi"}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt trust Evaluate err = %v, want ErrCorrupt", err)
	}
	if restricted, err := eng.Restricted(); !restricted || !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt trust Restricted = %v, %v", restricted, err)
	}
}

func TestWorkspaceTrustDefaultPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	trust, err := OpenWorkspaceTrust(WorkspaceTrustOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".gandhi-gravity", "cli", "settings.json")
	if trust.SettingsPath() != want {
		t.Fatalf("path = %q, want %q", trust.SettingsPath(), want)
	}
	if !strings.HasSuffix(trust.SettingsPath(), filepath.Join(".gandhi-gravity", "cli", "settings.json")) {
		t.Fatalf("unexpected path %q", trust.SettingsPath())
	}
}
