package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type runCommandArgs struct {
	Command   string `json:"command"`
	Cwd       string `json:"cwd,omitempty"`
	TimeoutMs int    `json:"timeoutMs,omitempty"`
}

type runCommandOutput struct {
	Command         string `json:"command"`
	Cwd             string `json:"cwd"`
	Shell           string `json:"shell"`
	Sandbox         string `json:"sandbox,omitempty"`
	ExitCode        int    `json:"exitCode"`
	Stdout          string `json:"stdout"`
	Stderr          string `json:"stderr"`
	StdoutTruncated bool   `json:"stdoutTruncated,omitempty"`
	StderrTruncated bool   `json:"stderrTruncated,omitempty"`
	TimedOut        bool   `json:"timedOut,omitempty"`
	DurationMs      int64  `json:"durationMs"`
}

func (e *ToolExecutor) runCommand(ctx context.Context, raw json.RawMessage) ToolResult {
	var args runCommandArgs
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolError(err.Error())
	}
	if strings.TrimSpace(args.Command) == "" || strings.ContainsRune(args.Command, 0) {
		return toolError("run_command: command is required")
	}
	timeout := defaultCommandTimeout
	if args.TimeoutMs != 0 {
		d := time.Duration(args.TimeoutMs) * time.Millisecond
		if d < minCommandTimeout || d > maxCommandTimeout {
			return toolError("run_command: timeoutMs out of range")
		}
		timeout = d
	}
	cwd, err := e.workspaceCwd(args.Cwd)
	if err != nil {
		return toolError(fmt.Sprintf("run_command: %v", err))
	}
	if denied, msg := e.authorize(ctx, PermissionRequest{Action: "command", Target: args.Command}); denied {
		return toolDenied(msg)
	}
	shell, err := ResolveShell(e.shell, e.shellResolver)
	if err != nil {
		return toolError(fmt.Sprintf("run_command: %v", err))
	}

	var blameBefore map[string][]byte
	if shouldSnapshotCommand(ctx, e) {
		blameBefore = snapshotWorkspaceForBlame(e.workspace)
	}
	cmdCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	stdout := &limitedBuffer{limit: maxCommandOutputBytes}
	stderr := &limitedBuffer{limit: maxCommandOutputBytes}
	sandboxKind := ""
	var exitCode int
	var timedOut bool
	start := e.now()
	if e.sandbox != nil {
		sandboxKind = e.sandbox.Kind()
		// shortcut: sandboxed timeout terminates only the direct shell process; child processes may survive until their job/handle closes.
		var runErr error
		exitCode, timedOut, runErr = e.sandbox.Run(cmdCtx, sandboxRunRequest{
			Shell:   shell,
			Command: args.Command,
			Cwd:     cwd,
			Stdout:  stdout,
			Stderr:  stderr,
			Env:     e.mergedCommandEnv(ctx),
		})
		if runErr != nil {
			if ctx.Err() != nil {
				return toolError(fmt.Sprintf("run_command: %v", ctx.Err()))
			}
			return toolError(fmt.Sprintf("run_command: failed to start sandbox: %v", runErr))
		}
		if exitCode == 0 && timedOut {
			exitCode = -1
		}
	} else {
		// shortcut: CommandContext kills only the direct shell process; process groups/job objects need platform-specific cleanup if daemons spawn children.
		cmd := exec.CommandContext(cmdCtx, shell.Path, shell.CommandArgs(args.Command)...)
		cmd.Dir = cwd
		cmd.Env = e.mergedCommandEnv(ctx)
		cmd.Stdout = stdout
		cmd.Stderr = stderr
		runErr := cmd.Run()
		timedOut = errors.Is(cmdCtx.Err(), context.DeadlineExceeded)
		if runErr != nil {
			var exitErr *exec.ExitError
			if errors.As(runErr, &exitErr) {
				exitCode = exitErr.ExitCode()
			} else if !timedOut {
				if ctx.Err() != nil {
					return toolError(fmt.Sprintf("run_command: %v", ctx.Err()))
				}
				return toolError(fmt.Sprintf("run_command: failed to start: %v", runErr))
			}
			if exitCode == 0 && timedOut {
				exitCode = -1
			}
		}
	}
	if blameBefore != nil && !timedOut {
		e.recordCommandBlame(ctx, blameBefore, snapshotWorkspaceForBlame(e.workspace))
	}
	duration := e.now().Sub(start).Milliseconds()
	out := runCommandOutput{
		Command:         args.Command,
		Cwd:             cwd,
		Shell:           shell.Name,
		Sandbox:         sandboxKind,
		ExitCode:        exitCode,
		Stdout:          stdout.String(),
		Stderr:          stderr.String(),
		StdoutTruncated: stdout.truncated,
		StderrTruncated: stderr.truncated,
		TimedOut:        timedOut,
		DurationMs:      duration,
	}
	payload, _ := json.Marshal(out)
	return ToolResult{
		Output:  string(payload),
		IsError: exitCode != 0 || timedOut,
	}
}

// workspaceCwd resolves a working directory and refuses to leave the workspace.
func (e *ToolExecutor) workspaceCwd(dir string) (string, error) {
	d := strings.TrimSpace(dir)
	if d == "" {
		return e.workspace, nil
	}
	if strings.ContainsRune(d, 0) {
		return "", fmt.Errorf("%w: invalid cwd", ErrInvalidInput)
	}
	var joined string
	if filepath.IsAbs(d) {
		joined = d
	} else {
		joined = filepath.Join(e.workspace, d)
	}
	abs, err := filepath.Abs(joined)
	if err != nil {
		return "", fmt.Errorf("%w: invalid cwd", ErrInvalidInput)
	}
	resolved := resolveSymlinksBestEffort(abs)
	inside := false
	for _, root := range append([]string{e.workspace}, e.extraRoots...) {
		rel, err := filepath.Rel(root, resolved)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			inside = true
			break
		}
	}
	if !inside {
		return "", fmt.Errorf("%w: cwd must stay inside the workspace", ErrInvalidInput)
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("cwd is not an existing directory")
	}
	return resolved, nil
}

type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len() < b.limit {
		remain := b.limit - b.buf.Len()
		if len(p) > remain {
			b.buf.Write(p[:remain])
			b.truncated = true
		} else {
			b.buf.Write(p)
		}
	} else if len(p) > 0 {
		b.truncated = true
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return b.buf.String() }
