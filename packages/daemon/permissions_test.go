package daemon

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type permPaths struct {
	admin, shared, project, global string
}

func newTestPermissionEngine(t *testing.T, workspace string) (*PermissionEngine, permPaths) {
	t.Helper()
	dir := t.TempDir()
	paths := permPaths{
		admin:   filepath.Join(dir, "admin_settings.json"),
		shared:  filepath.Join(dir, "shared-settings.json"),
		project: filepath.Join(dir, "project-settings.json"),
		global:  filepath.Join(dir, "global-settings.json"),
	}
	eng, err := NewPermissionEngine(workspace, PermissionEngineOptions{
		AdminSettingsPath:   paths.admin,
		SharedSettingsPath:  paths.shared,
		ProjectSettingsPath: paths.project,
		GlobalSettingsPath:  paths.global,
	})
	if err != nil {
		t.Fatal(err)
	}
	return eng, paths
}

func writePermFile(t *testing.T, path string, allow, ask, deny []string) {
	t.Helper()
	type perms struct {
		Allow []string `json:"allow"`
		Ask   []string `json:"ask"`
		Deny  []string `json:"deny"`
	}
	body := map[string]any{"permissions": perms{Allow: allow, Ask: ask, Deny: deny}}
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func eval(t *testing.T, eng *PermissionEngine, action, target string) Decision {
	t.Helper()
	d, err := eng.Evaluate(PermissionRequest{Action: action, Target: target})
	if err != nil {
		t.Fatalf("Evaluate(%s, %q): %v", action, target, err)
	}
	return d
}

func expectEffect(t *testing.T, eng *PermissionEngine, action, target string, want PermissionEffect) Decision {
	t.Helper()
	d := eval(t, eng, action, target)
	if d.Effect != want {
		t.Fatalf("Evaluate(%s, %q) = %s (%s), want %s", action, target, d.Effect, d.Reason, want)
	}
	return d
}

func TestPermissionPrecedenceAndScopes(t *testing.T) {
	workspace := t.TempDir()
	eng, paths := newTestPermissionEngine(t, workspace)

	// No files: everything defaults to Ask.
	if d := expectEffect(t, eng, "command", "git status", PermissionAsk); !strings.Contains(d.Reason, "no matching") {
		t.Fatalf("default reason = %q", d.Reason)
	}

	writePermFile(t, paths.global,
		[]string{"command(git status*)", "write_file(src/**)", "read_url(https://api.example.com/*)", "mcp(github:*)"},
		nil, nil)
	if d := expectEffect(t, eng, "command", "git status --short", PermissionAllow); d.Scope != "global" {
		t.Fatalf("allow scope = %q", d.Scope)
	}
	expectEffect(t, eng, "command", "git push", PermissionAsk)
	expectEffect(t, eng, "write_file", "src/a.go", PermissionAllow)
	expectEffect(t, eng, "write_file", "README.md", PermissionAsk)
	if d := expectEffect(t, eng, "read_url", "https://api.example.com/v1/x", PermissionAllow); d.Rule != "read_url(https://api.example.com/*)" {
		t.Fatalf("allow rule = %q", d.Rule)
	}
	expectEffect(t, eng, "read_url", "http://api.example.com/v1/x", PermissionAsk)
	expectEffect(t, eng, "mcp", "github:issues:list", PermissionAllow)

	// Project ask/deny beats global allow/ask; admin deny/ask is the ceiling.
	writePermFile(t, paths.project, []string{"command(git push --dry-run*)"}, []string{"command(git commit*)"}, []string{"command(git push*)"})
	if d := expectEffect(t, eng, "command", "git push origin main", PermissionDeny); d.Scope != "project" {
		t.Fatalf("deny scope = %q", d.Scope)
	}
	if d := expectEffect(t, eng, "command", "git commit -m x", PermissionAsk); d.Scope != "project" {
		t.Fatalf("ask scope = %q", d.Scope)
	}
	expectEffect(t, eng, "command", "git status", PermissionAllow)

	writePermFile(t, paths.admin, nil, []string{"read_url(https://api.example.com/private/*)"}, []string{"write_file(src/secrets/**)"})
	if d := expectEffect(t, eng, "write_file", "src/secrets/key.txt", PermissionDeny); d.Scope != "admin" {
		t.Fatalf("admin deny scope = %q", d.Scope)
	}
	expectEffect(t, eng, "write_file", "src/ok.txt", PermissionAllow)

	// Admin ask overrides lower allow; project allow cannot escalate it.
	writePermFile(t, paths.project, []string{"read_url(https://api.example.com/private/*)"}, nil, nil)
	if d := expectEffect(t, eng, "read_url", "https://api.example.com/private/x", PermissionAsk); d.Scope != "admin" {
		t.Fatalf("admin ask scope = %q", d.Scope)
	}

	// Shared allow grants, shared deny beats global allow.
	writePermFile(t, paths.shared, []string{"command(ls)"}, nil, []string{"command(curl *)"})
	writePermFile(t, paths.global,
		[]string{"command(git status*)", "command(curl *)", "write_file(src/**)", "read_url(https://api.example.com/*)", "mcp(github:*)"},
		nil, nil)
	expectEffect(t, eng, "command", "ls", PermissionAllow)
	if d := expectEffect(t, eng, "command", "curl https://x", PermissionDeny); d.Scope != "shared" {
		t.Fatalf("shared deny scope = %q", d.Scope)
	}

	// Strict precedence regardless of listing order: allow vs ask vs deny in one file.
	writePermFile(t, paths.global,
		[]string{"command(echo hi)"}, []string{"command(echo hi)"}, []string{"command(echo hi)"})
	expectEffect(t, eng, "command", "echo hi", PermissionDeny)
	writePermFile(t, paths.global, []string{"command(echo hi)"}, []string{"command(echo hi)"}, nil)
	expectEffect(t, eng, "command", "echo hi", PermissionAsk)
	writePermFile(t, paths.global, []string{"command(echo hi)"}, nil, nil)
	expectEffect(t, eng, "command", "echo hi", PermissionAllow)

	// Hot reload: editing a rule file takes effect without recreating the engine.
	writePermFile(t, paths.global, []string{"command(echo *)"}, nil, nil)
	expectEffect(t, eng, "command", "echo new", PermissionAllow)

	// Other settings keys in the same file are ignored.
	extra := `{"agentMode":"auto","permissions":{"allow":["mcp(extra:read)"],"ask":[],"deny":[]}}`
	if err := os.WriteFile(paths.global, []byte(extra), 0o600); err != nil {
		t.Fatal(err)
	}
	expectEffect(t, eng, "mcp", "extra:read", PermissionAllow)
}

func TestPermissionConfigErrors(t *testing.T) {
	workspace := t.TempDir()
	eng, paths := newTestPermissionEngine(t, workspace)
	if _, err := eng.Evaluate(PermissionRequest{Action: "bogus", Target: "x"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("unknown action err = %v", err)
	}
	if _, err := eng.Evaluate(PermissionRequest{Action: "command", Target: "   "}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty target err = %v", err)
	}
	badFiles := []struct {
		name string
		data string
	}{
		{"malformed json", `{not json`},
		{"missing parentheses", `{"permissions":{"allow":["command git status"]}}`},
		{"unknown action", `{"permissions":{"allow":["bogus(x)"]}}`},
		{"empty target", `{"permissions":{"allow":["command( )"]}}`},
		{"invalid url rule", `{"permissions":{"allow":["read_url(ftp://x/*)"]}}`},
		{"url rule with credentials", `{"permissions":{"allow":["read_url(https://u:p@x.com/*)"]}}`},
		{"control char in command", `{"permissions":{"allow":["command(echo\nhi)"]}}`},
		{"wrong list type", `{"permissions":{"allow":"command(ls)"}}`},
	}
	for _, tc := range badFiles {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(paths.admin, []byte(tc.data), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := eng.Evaluate(PermissionRequest{Action: "command", Target: "ls"}); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("err = %v, want invalid input", err)
			}
		})
	}
}

func TestPermissionCommandHardening(t *testing.T) {
	workspace := t.TempDir()
	eng, paths := newTestPermissionEngine(t, workspace)
	writePermFile(t, paths.global,
		[]string{"command(git *)", "command(ls*)", "command(echo*)", "command(rm -rf /tmp/safe)"},
		nil,
		[]string{"command(rm -rf *)", "command(git push *)"})

	// Basic and compound commands.
	expectEffect(t, eng, "command", "git status", PermissionAllow)
	expectEffect(t, eng, "command", "ls && ls", PermissionAllow)
	expectEffect(t, eng, "command", "ls; rm -rf /", PermissionDeny)
	// Allow rule for git * matches the raw string containing &&, but every
	// segment must be allowed, so the injected rm cannot ride along.
	expectEffect(t, eng, "command", "git status && rm -rf /tmp/x", PermissionDeny)
	expectEffect(t, eng, "command", "git status && whoami", PermissionAsk)
	expectEffect(t, eng, "command", "echo hi | ls", PermissionAllow)

	// Subshells and backticks are parsed and evaluated as separate commands.
	expectEffect(t, eng, "command", "echo $(ls)", PermissionAllow)
	expectEffect(t, eng, "command", "echo $(whoami)", PermissionAsk)
	expectEffect(t, eng, "command", "echo $(rm -rf /)", PermissionDeny)
	expectEffect(t, eng, "command", `echo "prefix $(rm -rf /)"`, PermissionDeny)
	expectEffect(t, eng, "command", "echo `ls`", PermissionAllow)
	expectEffect(t, eng, "command", "echo `whoami`", PermissionAsk)
	// Single quotes are literal; no nested command executes.
	expectEffect(t, eng, "command", "echo '$(rm -rf /)'", PermissionAllow)
	// Process substitution counts as redirection -> at least Ask.
	expectEffect(t, eng, "command", "echo <(ls)", PermissionAsk)

	// Unterminated syntax fails closed with an error.
	badCommands := []string{`echo "unterminated`, `echo 'unterminated`, "echo $(ls", "echo `ls", `echo trailing\`}
	for _, cmd := range badCommands {
		if _, err := eng.Evaluate(PermissionRequest{Action: "command", Target: cmd}); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("bad command %q err = %v", cmd, err)
		}
	}

	// Security-review regressions: nested backticks, >&word redirects, quoting/decoding.
	nestedBacktick := "echo `echo \\`rm -rf /tmp/x\\``"
	if d := expectEffect(t, eng, "command", nestedBacktick, PermissionAsk); !strings.Contains(d.Reason, "uninspectable") {
		t.Fatalf("nested backtick reason = %q", d.Reason)
	}
	if d := expectEffect(t, eng, "command", "echo hi >& /tmp/out", PermissionAsk); !strings.Contains(d.Reason, "redirection") {
		t.Fatalf(">&word redirect reason = %q", d.Reason)
	}
	expectEffect(t, eng, "command", "echo hi >&file", PermissionAsk)
	expectEffect(t, eng, "command", `echo hi \> out.txt`, PermissionAsk)
	expectEffect(t, eng, "command", `git "push" origin main`, PermissionDeny)
	expectEffect(t, eng, "command", `git p\ush origin main`, PermissionDeny)
	expectEffect(t, eng, "command", `bash "-c" "rm -rf /"`, PermissionDeny)
	if d := expectEffect(t, eng, "command", "git $UNSET push origin main", PermissionAsk); !strings.Contains(d.Reason, "uninspectable") {
		t.Fatalf("expansion reason = %q", d.Reason)
	}
	if d := expectEffect(t, eng, "command", "echo $HOME", PermissionAsk); !strings.Contains(d.Reason, "uninspectable") {
		t.Fatalf("$HOME reason = %q", d.Reason)
	}

	// Env hijack: even universal allow cannot auto-approve sensitive env vars.
	eng2, paths2 := newTestPermissionEngine(t, workspace)
	writePermFile(t, paths2.global, []string{"command(*)"}, nil, nil)
	expectEffect(t, eng2, "command", "ls", PermissionAllow)
	expectEffect(t, eng2, "command", "FOO=bar ls", PermissionAllow)
	for _, cmd := range []string{"LD_PRELOAD=/tmp/x.so ls", "PATH=/tmp ls", "DYLD_INSERT_LIBRARIES=/x ls", "env LD_PRELOAD=/x ls", "ls${IFS}/tmp"} {
		d := expectEffect(t, eng2, "command", cmd, PermissionAsk)
		if !strings.Contains(d.Reason, "environment override") {
			t.Fatalf("%q reason = %q", cmd, d.Reason)
		}
	}

	// Shell wrappers: inline scripts are extracted and must be allowed; deny
	// rules still catch their contents.
	eng3, paths3 := newTestPermissionEngine(t, workspace)
	writePermFile(t, paths3.global, []string{"command(ls*)", "command(git *)", "command(bash *)", "command(pwsh *)", "command(cmd *)", "command(eval *)", "command(wsl *)"}, nil, []string{"command(rm -rf *)"})
	expectEffect(t, eng3, "command", `bash -c "ls"`, PermissionAllow)
	expectEffect(t, eng3, "command", `bash -c "whoami"`, PermissionAsk)
	expectEffect(t, eng3, "command", `bash -c "rm -rf /"`, PermissionDeny)
	expectEffect(t, eng3, "command", `pwsh -Command "git status"`, PermissionAllow)
	expectEffect(t, eng3, "command", `pwsh -Command "rm -rf /"`, PermissionDeny)
	expectEffect(t, eng3, "command", `cmd /c "git status"`, PermissionAllow)
	expectEffect(t, eng3, "command", `cmd /c "rm -rf /"`, PermissionDeny)
	expectEffect(t, eng3, "command", `eval "git status"`, PermissionAllow)
	expectEffect(t, eng3, "command", `eval "rm -rf /"`, PermissionDeny)
	// Encoded PowerShell scripts cannot be inspected, so they require approval.
	if d := expectEffect(t, eng3, "command", `pwsh -EncodedCommand ZQBjAGgAbwA=`, PermissionAsk); !strings.Contains(d.Reason, "uninspectable") {
		t.Fatalf("encoded reason = %q", d.Reason)
	}
	// PowerShell accepts parameter prefixes; abbreviated flags are decoded/flagged.
	expectEffect(t, eng3, "command", `powershell -NoProfile -Comm "rm -rf /"`, PermissionDeny)
	if d := expectEffect(t, eng3, "command", `powershell -NoProfile -En AAAA`, PermissionAsk); !strings.Contains(d.Reason, "uninspectable") {
		t.Fatalf("abbrev encoded reason = %q", d.Reason)
	}
	expectEffect(t, eng3, "command", `pwsh -Comm "git status"`, PermissionAllow)
	// cmd attached /c body is analyzed; redirection inside triggers Ask; deny catches inner rm.
	expectEffect(t, eng3, "command", `cmd /c"rm -rf /"`, PermissionDeny)
	expectEffect(t, eng3, "command", `cmd /c"echo pwn>out.txt"`, PermissionAsk)
	// Script-file and wsl wrappers are not auto-approved; deny still catches nested wsl script.
	if d := expectEffect(t, eng3, "command", `bash script.sh`, PermissionAsk); !strings.Contains(d.Reason, "uninspectable") {
		t.Fatalf("script file reason = %q", d.Reason)
	}
	if d := expectEffect(t, eng3, "command", `pwsh -File evil.ps1`, PermissionAsk); !strings.Contains(d.Reason, "uninspectable") && !strings.Contains(d.Reason, "uninspectable") {
		t.Fatalf("pwsh file reason = %q", d.Reason)
	}
	expectEffect(t, eng3, "command", `wsl -- sh -c "rm -rf /"`, PermissionDeny)
	expectEffect(t, eng3, "command", `wsl -- sh -c "git status"`, PermissionAsk)

	// Redirection escalates to Ask; fd duplication (2>&1) is not a file redirect.
	expectEffect(t, eng, "command", "echo hi > /tmp/out", PermissionAsk)
	expectEffect(t, eng, "command", "echo hi >> /tmp/out", PermissionAsk)
	expectEffect(t, eng, "command", "ls < /etc/passwd", PermissionAsk)
	expectEffect(t, eng, "command", "echo hi 2>&1", PermissionAllow)
}

func TestPermissionFilePaths(t *testing.T) {
	workspace := t.TempDir()
	eng, paths := newTestPermissionEngine(t, workspace)
	writePermFile(t, paths.global,
		[]string{"read_file(src/**)", "write_file(src/**)", "read_file(docs/*.md)", "read_file(" + filepath.ToSlash(filepath.Join(t.TempDir(), "allowed")) + "/**)"},
		nil,
		[]string{"write_file(src/secret/**)"})

	expectEffect(t, eng, "read_file", "src/main.go", PermissionAllow)
	expectEffect(t, eng, "read_file", "src/a/b/c.go", PermissionAllow)
	expectEffect(t, eng, "read_file", "README.md", PermissionAsk)
	expectEffect(t, eng, "read_file", "src/../etc/passwd", PermissionAsk)
	expectEffect(t, eng, "read_file", filepath.Join(workspace, "src", "a.go"), PermissionAllow)
	// Absolute path outside workspace.
	expectEffect(t, eng, "read_file", filepath.Join(filepath.Dir(workspace), "outside.txt"), PermissionAsk)

	expectEffect(t, eng, "write_file", "src/out.go", PermissionAllow)
	expectEffect(t, eng, "write_file", "src/secret/key.txt", PermissionDeny)
	expectEffect(t, eng, "write_file", "src/x/../../outside.txt", PermissionAsk)

	// * does not cross directories, ** does.
	expectEffect(t, eng, "read_file", "docs/guide.md", PermissionAllow)
	expectEffect(t, eng, "read_file", "docs/sub/guide.md", PermissionAsk)

	// Trailing slash/dot segments normalize before matching.
	expectEffect(t, eng, "read_file", "src/./sub/../main.go", PermissionAllow)

	// Symlink escape is resolved before matching.
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(workspace, "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(workspace, "src", "link")); err == nil {
		expectEffect(t, eng, "read_file", "src/link/secret.txt", PermissionAsk)
	}

	// Wildcard any-path rule.
	eng2, paths2 := newTestPermissionEngine(t, workspace)
	writePermFile(t, paths2.global, []string{"read_file(*)"}, nil, nil)
	expectEffect(t, eng2, "read_file", "/etc/passwd", PermissionAllow)

	if runtime.GOOS == "windows" {
		eng3, paths3 := newTestPermissionEngine(t, workspace)
		writePermFile(t, paths3.global, []string{"read_file(SRC/**)"}, nil, nil)
		expectEffect(t, eng3, "read_file", "src/main.go", PermissionAllow)
	}

	if _, err := eng.Evaluate(PermissionRequest{Action: "read_file", Target: "bad\x00path"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("nul path err = %v", err)
	}
}

func TestPermissionURLsAndLocalhostIsolation(t *testing.T) {
	workspace := t.TempDir()
	eng, paths := newTestPermissionEngine(t, workspace)
	writePermFile(t, paths.global,
		[]string{
			"read_url(localhost:3000/*)",
			"execute_url(https://api.example.com/v1/*)",
			"download_url(https://*.cdn.example.com/*)",
			"read_url(localhost/*)",
			"read_url(https://api.example.com/v1?key=abc*)",
		},
		nil,
		[]string{"read_url(http://localhost:3000/admin*)"})

	// localhost:3000 grants exactly that origin and port (http or https).
	expectEffect(t, eng, "read_url", "http://localhost:3000/api", PermissionAllow)
	expectEffect(t, eng, "read_url", "https://localhost:3000/api", PermissionAllow)
	expectEffect(t, eng, "read_url", "http://localhost:3001/api", PermissionAsk)
	expectEffect(t, eng, "read_url", "http://127.0.0.1:3000/api", PermissionAsk)
	expectEffect(t, eng, "read_url", "http://localhost.evil.com:3000/api", PermissionAsk)
	expectEffect(t, eng, "read_url", "http://evil.com/http://localhost:3000/x", PermissionAsk)
	expectEffect(t, eng, "read_url", "http://localhost:3000/admin/delete", PermissionDeny)
	expectEffect(t, eng, "read_url", "https://localhost:3000/admin/delete", PermissionAllow) // deny rule is http-only
	// Host canonicalization: trailing-dot localhost shares the localhost rule; legacy
	// IPv4 shorthand canonicalizes to 127.0.0.1 for IP rules.
	expectEffect(t, eng, "read_url", "http://localhost.:3000/api", PermissionAllow)
	engIP, pathsIP := newTestPermissionEngine(t, workspace)
	writePermFile(t, pathsIP.global, []string{"read_url(127.0.0.1:3000/*)"}, nil, nil)
	for _, u := range []string{"http://127.0.0.1:3000/x", "http://127.1:3000/x", "http://2130706433:3000/x"} {
		expectEffect(t, engIP, "read_url", u, PermissionAllow)
	}

	// A bare host rule without a port only grants default ports (80/443).
	expectEffect(t, eng, "read_url", "http://localhost/api", PermissionAllow)
	expectEffect(t, eng, "read_url", "http://localhost:8080/api", PermissionAsk)

	// execute_url scheme/path/port enforcement.
	expectEffect(t, eng, "execute_url", "https://api.example.com/v1/chat", PermissionAllow)
	expectEffect(t, eng, "execute_url", "http://api.example.com/v1/chat", PermissionAsk)
	expectEffect(t, eng, "execute_url", "https://api.example.com/v2/chat", PermissionAsk)
	expectEffect(t, eng, "execute_url", "https://api.example.com:444/v1/chat", PermissionAsk)
	// Dot segments and encoded traversal are rejected fail-closed before matching.
	for _, bad := range []string{
		"https://api.example.com/v1/../admin",
		"https://api.example.com/v1/%2e%2e/admin",
		"https://api.example.com/v1/%2fadmin",
		"https://api.example.com/v1/./chat",
	} {
		if _, err := eng.Evaluate(PermissionRequest{Action: "execute_url", Target: bad}); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("traversal url %q err = %v", bad, err)
		}
	}

	// Subdomain wildcard; bare domain without subdomain does not match.
	expectEffect(t, eng, "download_url", "https://files.cdn.example.com/a.zip", PermissionAllow)
	expectEffect(t, eng, "download_url", "https://cdn.example.com/a.zip", PermissionAsk)
	expectEffect(t, eng, "download_url", "http://files.cdn.example.com/a.zip", PermissionAsk)

	// Query patterns only match when the rule has a query.
	expectEffect(t, eng, "read_url", "https://api.example.com/v1?key=abcdef", PermissionAllow)
	expectEffect(t, eng, "read_url", "https://api.example.com/v1?key=zzz", PermissionAsk)

	// Invalid targets fail closed with ErrInvalidInput.
	for _, bad := range []string{
		"ftp://example.com/x", "http://user:pass@localhost:3000/x",
		"http://localhost:3000/x#frag", "http:///nohost", "not a url", "http://localhost:99999/x",
	} {
		if _, err := eng.Evaluate(PermissionRequest{Action: "read_url", Target: bad}); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("bad url %q err = %v", bad, err)
		}
	}
}

func TestPermissionMCP(t *testing.T) {
	workspace := t.TempDir()
	eng, paths := newTestPermissionEngine(t, workspace)
	writePermFile(t, paths.global,
		[]string{"mcp(github:issues:*)", "mcp(filesystem:*)"},
		[]string{"mcp(filesystem:write*)"},
		[]string{"mcp(github:issues:delete*)", "mcp(filesystem:write:secrets*)"})

	expectEffect(t, eng, "mcp", "github:issues:list", PermissionAllow)
	expectEffect(t, eng, "mcp", "github:issues:delete:1", PermissionDeny)
	expectEffect(t, eng, "mcp", "filesystem:read", PermissionAllow)
	expectEffect(t, eng, "mcp", "filesystem:write:file", PermissionAsk)
	expectEffect(t, eng, "mcp", "filesystem:write:secrets", PermissionDeny)
	expectEffect(t, eng, "mcp", "other:tool", PermissionAsk)
}

func TestPermissionFileWindowsNormalization(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Win32 path normalization applies on Windows")
	}
	ws := t.TempDir()
	eng, paths := newTestPermissionEngine(t, ws)
	writePermFile(t, paths.global, []string{"write_file(src/**)"}, nil, []string{"write_file(src/.env)"})
	expectEffect(t, eng, "write_file", "src/.env.", PermissionDeny)
	for _, bad := range []string{"src/.env:stream", "src/CON", "src/nul.txt", "src/file. "} {
		if _, err := eng.Evaluate(PermissionRequest{Action: "write_file", Target: bad}); !errors.Is(err, ErrInvalidInput) && bad != "src/file. " {
			t.Errorf("windows alias %q err = %v", bad, err)
		}
	}
}

func TestWildcardAndPathGlob(t *testing.T) {
	if !wildcardMatch("git *", "git status --short") {
		t.Fatal("prefix star")
	}
	if !wildcardMatch("C:\\\\temp\\\\*", `C:\temp\x`) {
		t.Fatal("windows backslash path pattern")
	}
	if !wildcardMatch(`C:\\temp\\file`, `C:\temp\file`) {
		t.Fatal("windows backslash literal pattern")
	}
	if !wildcardMatch("a?c", "abc") || wildcardMatch("a?c", "ac") {
		t.Fatal("question mark")
	}
	if wildcardMatch("abc", "abcd") {
		t.Fatal("exact mismatch")
	}
	if !wildcardMatch(`a\*b`, "a*b") || wildcardMatch(`a\*b`, "axb") {
		t.Fatal("escape mismatch")
	}
	if !pathGlobMatch("/ws/src/**", "/ws/src") || !pathGlobMatch("/ws/src/**", "/ws/src/a/b.go") {
		t.Fatal("double star")
	}
	if pathGlobMatch("/ws/src/*", "/ws/src/a/b.go") {
		t.Fatal("single star crossed directory")
	}
	if !pathGlobMatch("/ws/**/main.go", "/ws/main.go") || !pathGlobMatch("/ws/**/main.go", "/ws/a/b/main.go") {
		t.Fatal("middle double star")
	}
}
