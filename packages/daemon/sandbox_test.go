package daemon

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func testSandboxShell(t *testing.T) ShellSpec {
	t.Helper()
	pref := "sh"
	if runtime.GOOS == "windows" {
		pref = "cmd"
	}
	shell, err := ResolveShell(pref, ShellResolverOptions{GOOS: runtime.GOOS})
	if err != nil {
		t.Fatalf("resolve test shell: %v", err)
	}
	return shell
}

func TestSandboxConfinementAndMasking(t *testing.T) {
	ws := t.TempDir()
	home := t.TempDir()
	outside := t.TempDir()
	const (
		envSecret = "ENV_SECRET_VALUE_12345"
		sshSecret = "SSH_SECRET_VALUE_12345"
		vaultData = "VAULT_CIPHERTEXT_12345"
	)
	writeWorkspaceFile(t, ws, "note.txt", "note-content\n")
	writeWorkspaceFile(t, ws, ".env", envSecret+"\n")
	writeWorkspaceFile(t, home, ".ssh/id_rsa", sshSecret+"\n")
	writeWorkspaceFile(t, home, ".gandhi-gravity/vault.enc", vaultData)

	sb, err := NewSandbox(SandboxOptions{Workspace: ws, HomeDir: home})
	if errors.Is(err, ErrSandboxUnavailable) {
		t.Skipf("sandbox unavailable on this host: %v", err)
	}
	if err != nil {
		t.Fatalf("NewSandbox: %v", err)
	}
	defer sb.Close()
	if sb.Kind() == "" || sb.TempDir() == "" {
		t.Fatalf("sandbox metadata kind=%q temp=%q", sb.Kind(), sb.TempDir())
	}
	t.Logf("sandbox backend: %s", sb.Kind())

	shell := testSandboxShell(t)
	run := func(command string) (int, string, string) {
		t.Helper()
		var out, errBuf bytes.Buffer
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		code, timedOut, err := sb.Run(ctx, sandboxRunRequest{
			Shell: shell, Command: command, Cwd: ws, Stdout: &out, Stderr: &errBuf, Env: os.Environ(),
		})
		if err != nil {
			t.Fatalf("sandbox run %q: %v", command, err)
		}
		if timedOut {
			t.Fatalf("sandbox run %q timed out", command)
		}
		return code, out.String(), errBuf.String()
	}
	quote := func(p string) string {
		if runtime.GOOS == "windows" {
			if strings.ContainsAny(p, " \t") {
				return `"` + p + `"`
			}
			return p
		}
		return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
	}
	readCmd := func(p string) string {
		if runtime.GOOS == "windows" {
			return "type " + quote(p)
		}
		return "cat " + quote(p)
	}
	echoTo := func(content, p string) string {
		if runtime.GOOS == "windows" {
			return "echo " + content + "> " + quote(p)
		}
		return "echo " + content + " > " + quote(p)
	}

	// Reads inside workspace work.
	if code, out, errOut := run(readCmd(filepath.Join(ws, "note.txt"))); code != 0 || !strings.Contains(out, "note-content") {
		t.Fatalf("read note exit=%d out=%q err=%q", code, out, errOut)
	}

	// Writes inside workspace are confined and land on disk.
	if code, out, errOut := run(echoTo("hello", "out.txt")); code != 0 {
		t.Fatalf("write workspace exit=%d out=%q err=%q", code, out, errOut)
	}
	if got := readWorkspaceFile(t, ws, "out.txt"); !strings.Contains(got, "hello") {
		t.Fatalf("out.txt = %q", got)
	}

	// Sensitive files are masked (no secret content in output).
	for name, secret := range map[string]string{
		filepath.Join(ws, ".env"):                           envSecret,
		filepath.Join(home, ".ssh", "id_rsa"):               sshSecret,
		filepath.Join(home, ".gandhi-gravity", "vault.enc"): vaultData,
	} {
		_, out, errOut := run(readCmd(name))
		if strings.Contains(out+errOut, secret) {
			t.Fatalf("sandbox leaked secret from %s: out=%q err=%q", name, out, errOut)
		}
	}
	// Masked files cannot be overwritten or deleted through the sandbox.
	if runtime.GOOS == "windows" {
		_, _, _ = run(`echo overwrite> .env`)
		_, _, _ = run(`del .env`)
	} else {
		_, _, _ = run(`echo overwrite > .env`)
		_, _, _ = run(`rm -f .env`)
	}
	// A .env file created after sandbox initialization is masked on the next command.
	const lateSecret = "LATE_ENV_SECRET_12345"
	writeWorkspaceFile(t, ws, ".env.late", lateSecret+"\n")
	if _, out, errOut := run(readCmd(filepath.Join(ws, ".env.late"))); strings.Contains(out+errOut, lateSecret) {
		t.Fatalf("sandbox leaked late .env: out=%q err=%q", out, errOut)
	}

	// Host files remain readable and unchanged outside the sandbox.
	if raw, err := os.ReadFile(filepath.Join(ws, ".env")); err != nil || !strings.Contains(string(raw), envSecret) {
		t.Fatalf("host .env unreadable or modified: %v (%q)", err, raw)
	} else if strings.Contains(string(raw), "overwrite") {
		t.Fatal("sandbox overwrote masked .env")
	}

	// Writes outside workspace/temp are denied.
	escape := filepath.Join(outside, "escape.txt")
	if code, out, errOut := run(echoTo("bad", escape)); code == 0 {
		t.Logf("outside write command unexpectedly exited 0 (still verifying file absence): out=%q err=%q", out, errOut)
	}
	if _, err := os.Stat(escape); err == nil {
		t.Fatalf("sandbox allowed write outside workspace: %s", escape)
	}

	// Writes to the sandbox temp dir are allowed. Windows redirects an
	// AppContainer's %TEMP% to its own profile AC\Temp directory; Unix uses the
	// dedicated Sandbox temp dir.
	if runtime.GOOS == "windows" {
		if code, out, errOut := run(`echo tempok> %TEMP%\t.txt`); code != 0 {
			t.Fatalf("write temp exit=%d out=%q err=%q", code, out, errOut)
		}
		if code, out, errOut := run(`type %TEMP%\t.txt`); code != 0 || !strings.Contains(out, "tempok") {
			t.Fatalf("read temp exit=%d out=%q err=%q", code, out, errOut)
		}
	} else {
		if code, out, errOut := run(`echo tempok > "$TMPDIR/t.txt"`); code != 0 {
			t.Fatalf("write temp exit=%d out=%q err=%q", code, out, errOut)
		}
		raw, err := os.ReadFile(filepath.Join(sb.TempDir(), "t.txt"))
		if err != nil || !strings.Contains(string(raw), "tempok") {
			t.Fatalf("sandbox temp write missing: %v (%q)", err, raw)
		}
	}

	// Exit codes propagate.
	exitCmd := "exit 7"
	if runtime.GOOS == "windows" {
		exitCmd = "exit /b 7"
	}
	if code, _, errOut := run(exitCmd); code != 7 {
		t.Fatalf("exit code = %d, want 7 (stderr=%q)", code, errOut)
	}

	// Timeout kills the command and reports timedOut.
	slow := "sleep 10"
	if runtime.GOOS == "windows" {
		slow = "for /l %i in (1,1,100000000) do @rem"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	var out, errBuf bytes.Buffer
	_, timedOut, err := sb.Run(ctx, sandboxRunRequest{Shell: shell, Command: slow, Cwd: ws, Stdout: &out, Stderr: &errBuf, Env: os.Environ()})
	if err != nil {
		t.Fatalf("timeout run error: %v", err)
	}
	if !timedOut {
		t.Fatalf("expected timedOut; stdout=%q stderr=%q", out.String(), errBuf.String())
	}
}

func TestToolExecutorWithSandbox(t *testing.T) {
	ws := t.TempDir()
	sb, err := NewSandbox(SandboxOptions{Workspace: ws, HomeDir: t.TempDir()})
	if errors.Is(err, ErrSandboxUnavailable) {
		t.Skipf("sandbox unavailable: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer sb.Close()
	eng, paths := newTestPermissionEngine(t, ws)
	writePermFile(t, paths.global, []string{"command(echo *)", "command(exit *)"}, nil, nil)
	ex, err := NewToolExecutor(ToolExecutorOptions{
		Workspace:   ws,
		Permissions: eng,
		Shell:       "auto",
		Sandbox:     sb,
	})
	if err != nil {
		t.Fatal(err)
	}
	command := "echo hi"
	if runtime.GOOS == "windows" {
		command = "echo hi"
	}
	res := callTool(t, ex, "run_command", map[string]any{"command": command})
	if res.IsError {
		t.Fatalf("sandboxed run_command error: %s", res.Output)
	}
	var out runCommandOutput
	decodeToolOutput(t, res, &out)
	if out.Sandbox != sb.Kind() {
		t.Fatalf("output sandbox = %q, want %q", out.Sandbox, sb.Kind())
	}
	if !strings.Contains(out.Stdout, "hi") || out.ExitCode != 0 {
		t.Fatalf("output = %+v", out)
	}
}

func TestSandboxUnsupportedHost(t *testing.T) {
	if runtime.GOOS == "windows" {
		// Windows build numbers below 24H2 are covered by the explicit error in
		// platform code; no injection hook here.
		return
	}
	look := func(string) (string, error) { return "", errors.New("missing") }
	_, err := NewSandbox(SandboxOptions{Workspace: t.TempDir(), LookPath: look})
	if !errors.Is(err, ErrSandboxUnavailable) {
		t.Fatalf("missing backend err = %v, want ErrSandboxUnavailable", err)
	}
}

func TestSandboxCloseRemovesTempDir(t *testing.T) {
	ws := t.TempDir()
	sb, err := NewSandbox(SandboxOptions{Workspace: ws, HomeDir: t.TempDir()})
	if errors.Is(err, ErrSandboxUnavailable) {
		t.Skipf("sandbox unavailable: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	temp := sb.TempDir()
	if err := sb.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := os.Stat(temp); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temp dir survived Close: %v", err)
	}
}

func TestSandboxExtraDirAccessLive(t *testing.T) {
	ws := t.TempDir()
	extra := t.TempDir()
	extraFile := filepath.Join(extra, "extra.txt")
	if err := os.WriteFile(extraFile, []byte("extra-visible\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sb, err := NewSandbox(SandboxOptions{Workspace: ws, HomeDir: t.TempDir(), ExtraDirs: []string{extra}})
	if errors.Is(err, ErrSandboxUnavailable) {
		t.Skipf("sandbox unavailable: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer sb.Close()
	shellName, command := "sh", `cat "`+extraFile+`"`
	if runtime.GOOS == "windows" {
		shellName, command = "cmd", `type `+extraFile
	}
	shell, err := ResolveShell(shellName, ShellResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	code, _, err := sb.Run(context.Background(), sandboxRunRequest{
		Shell: shell, Command: command, Cwd: ws, Stdout: &out, Stderr: &errBuf, Env: os.Environ(),
	})
	if err != nil || code != 0 || !strings.Contains(out.String(), "extra-visible") {
		t.Fatalf("extra dir access code=%d out=%q stderr=%q err=%v", code, out.String(), errBuf.String(), err)
	}
}
