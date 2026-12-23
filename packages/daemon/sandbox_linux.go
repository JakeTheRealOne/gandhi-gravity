//go:build linux

package daemon

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

type bwrapSandbox struct {
	bwrapPath string
	workspace string
	homeDir   string
	tempDir   string
	extraDirs []string
}

func newPlatformSandbox(s *Sandbox, look func(string) (string, error)) (sandboxPlatform, error) {
	path, err := look("bwrap")
	if err != nil || strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("%w: bubblewrap (bwrap) not found", ErrSandboxUnavailable)
	}
	return &bwrapSandbox{bwrapPath: path, workspace: s.workspace, homeDir: s.homeDir, tempDir: s.tempDir, extraDirs: append([]string(nil), s.extraDirs...)}, nil
}

func (p *bwrapSandbox) kind() string { return "bubblewrap" }
func (p *bwrapSandbox) close() error { return nil }

func (p *bwrapSandbox) run(ctx context.Context, req sandboxRunRequest) (int, bool, error) {
	// Recompute per command so .env files created after sandbox init are masked too.
	hidden, err := sensitivePathsForRoots(p.workspace, p.homeDir, p.extraDirs)
	if err != nil {
		return -1, false, err
	}
	args := bwrapArgsWithRoots(p.workspace, p.tempDir, req.Cwd, req.Shell, req.Command, p.extraDirs, hidden)
	cmd := exec.CommandContext(ctx, p.bwrapPath, args...)
	cmd.Dir = p.workspace
	cmd.Env = sandboxEnv(req.Env, p.tempDir)
	cmd.Stdout = req.Stdout
	cmd.Stderr = req.Stderr
	return runOSCommand(ctx, cmd)
}
