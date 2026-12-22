//go:build darwin

package daemon

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

type seatbeltSandbox struct {
	execPath  string
	workspace string
	homeDir   string
	tempDir   string
}

func newPlatformSandbox(s *Sandbox, look func(string) (string, error)) (sandboxPlatform, error) {
	path, err := look("sandbox-exec")
	if err != nil || strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("%w: macOS sandbox-exec not found", ErrSandboxUnavailable)
	}
	return &seatbeltSandbox{execPath: path, workspace: s.workspace, homeDir: s.homeDir, tempDir: s.tempDir}, nil
}

func (p *seatbeltSandbox) kind() string { return "seatbelt" }
func (p *seatbeltSandbox) close() error { return nil }

func (p *seatbeltSandbox) run(ctx context.Context, req sandboxRunRequest) (int, bool, error) {
	// Recompute per command so .env files created after sandbox init are masked too.
	hidden, err := sensitivePaths(p.workspace, p.homeDir)
	if err != nil {
		return -1, false, err
	}
	profile := seatbeltProfile(p.workspace, p.tempDir, hidden)
	args := []string{"-p", profile, req.Shell.Path}
	args = append(args, req.Shell.CommandArgs(req.Command)...)
	cmd := exec.CommandContext(ctx, p.execPath, args...)
	cmd.Dir = req.Cwd
	cmd.Env = sandboxEnv(req.Env, p.tempDir)
	cmd.Stdout = req.Stdout
	cmd.Stderr = req.Stderr
	return runOSCommand(ctx, cmd)
}
