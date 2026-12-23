package daemon

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// seatbeltProfile builds a macOS sandbox-exec (SBPL) profile that confines
// writes to the workspace and temp directories and masks sensitive paths.
func seatbeltProfile(workspace, tempDir string, hidden []sensitivePath) string {
	return seatbeltProfileWithRoots(workspace, tempDir, nil, hidden)
}

func seatbeltProfileWithRoots(workspace, tempDir string, extraDirs []string, hidden []sensitivePath) string {
	var b strings.Builder
	b.WriteString("(version 1)\n")
	b.WriteString("(deny default)\n")
	b.WriteString("(allow process*)\n")
	b.WriteString("(allow signal (target self))\n")
	b.WriteString("(allow sysctl-read)\n")
	b.WriteString("(allow mach-lookup)\n")
	b.WriteString("(allow network*)\n")
	b.WriteString("(allow file-read*)\n")
	writable := fmt.Sprintf("(allow file-write* (subpath %s) (subpath %s) (subpath \"/private/tmp\") (subpath \"/tmp\")", quoteSBPL(workspace), quoteSBPL(tempDir))
	for _, extra := range extraDirs {
		writable += " (subpath " + quoteSBPL(extra) + ")"
	}
	writable += ")\n"
	b.WriteString(writable)
	for _, h := range hidden {
		filter := "literal"
		if h.IsDir {
			filter = "subpath"
		}
		fmt.Fprintf(&b, "(deny file-read* file-write* (%s %s))\n", filter, quoteSBPL(h.Path))
	}
	return b.String()
}

func quoteSBPL(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			if r < 0x20 || r == 0x7f {
				continue
			}
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// bwrapArgs builds the bubblewrap invocation that gives the workspace and temp
// dir read/write access, an isolated /tmp, and masks sensitive paths.
func bwrapArgs(workspace, tempDir, cwd string, shell ShellSpec, command string, hidden []sensitivePath) []string {
	return bwrapArgsWithRoots(workspace, tempDir, cwd, shell, command, nil, hidden)
}

func bwrapArgsWithRoots(workspace, tempDir, cwd string, shell ShellSpec, command string, extraDirs []string, hidden []sensitivePath) []string {
	args := []string{
		"--die-with-parent",
		"--ro-bind", "/", "/",
		"--dev", "/dev",
		"--proc", "/proc",
		"--tmpfs", "/tmp",
		"--bind", tempDir, tempDir,
		"--bind", workspace, workspace,
		"--chdir", cwd,
	}
	for _, extra := range extraDirs {
		args = append(args, "--bind", extra, extra)
	}
	for _, h := range hidden {
		if h.IsDir {
			args = append(args, "--tmpfs", h.Path)
		} else {
			args = append(args, "--ro-bind", "/dev/null", h.Path)
		}
	}
	args = append(args, "--", shell.Path)
	args = append(args, shell.CommandArgs(command)...)
	return args
}

// runOSCommand executes cmd and normalizes exit code/timeout semantics shared
// by the Seatbelt and bubblewrap backends.
func runOSCommand(ctx context.Context, cmd *exec.Cmd) (int, bool, error) {
	pg := newProcessGroup()
	pg.configure(cmd)
	if err := cmd.Start(); err != nil {
		pg.close()
		return -1, false, err
	}
	_ = pg.onStart(cmd)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		pg.kill()
		err = <-done
	}
	pg.close()
	timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
	if err == nil {
		return 0, false, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code := exitErr.ExitCode()
		if code == 0 && timedOut {
			code = -1
		}
		return code, timedOut, nil
	}
	if timedOut {
		return -1, true, nil
	}
	if ctx.Err() != nil {
		return -1, false, ctx.Err()
	}
	return -1, false, err
}
