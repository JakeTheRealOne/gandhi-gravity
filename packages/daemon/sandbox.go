package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

var ErrSandboxUnavailable = errors.New("daemon: sandbox unavailable")

// SandboxOptions configures OS-level command confinement (PRD-SEC-002):
// macOS Seatbelt, Linux bubblewrap, or Windows AppContainer.
type SandboxOptions struct {
	Workspace string // required existing directory
	HomeDir   string // optional; defaults to os.UserHomeDir (used for masking)
	TempDir   string // optional dedicated writable temp dir; created when empty
	GOOS      string // optional override for tests
	LookPath  func(string) (string, error)
	ExtraDirs []string // additional directories mounted read/write in the sandbox (--add-dir)
}

type Sandbox struct {
	workspace string
	homeDir   string
	tempDir   string
	tempOwned bool
	goos      string
	closed    bool
	extraDirs []string
	platform  sandboxPlatform
}

type sandboxRunRequest struct {
	Shell   ShellSpec
	Command string
	Cwd     string
	Stdout  io.Writer
	Stderr  io.Writer
	Env     []string
}

type sandboxPlatform interface {
	kind() string
	run(ctx context.Context, req sandboxRunRequest) (exitCode int, timedOut bool, err error)
	close() error
}

// NewSandbox resolves the platform sandbox backend or returns
// ErrSandboxUnavailable (callers must fail closed rather than run unsandboxed).
func NewSandbox(opts SandboxOptions) (*Sandbox, error) {
	goos := strings.TrimSpace(opts.GOOS)
	if goos == "" {
		goos = runtime.GOOS
	}
	ws := strings.TrimSpace(opts.Workspace)
	if ws == "" {
		return nil, fmt.Errorf("%w: workspace is required", ErrInvalidInput)
	}
	absWS, err := filepath.Abs(ws)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid workspace", ErrInvalidInput)
	}
	resolvedWS := filepath.Clean(resolveSymlinksBestEffort(absWS))
	info, err := os.Stat(resolvedWS)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%w: workspace is not an existing directory", ErrInvalidInput)
	}
	look := opts.LookPath
	if look == nil {
		look = exec.LookPath
	}
	home := strings.TrimSpace(opts.HomeDir)
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = h
		}
	}
	if home != "" {
		if abs, err := filepath.Abs(home); err == nil {
			home = filepath.Clean(resolveSymlinksBestEffort(abs))
		}
	}
	temp := strings.TrimSpace(opts.TempDir)
	tempOwned := false
	if temp == "" {
		dir, err := os.MkdirTemp("", "gg-sandbox-*")
		if err != nil {
			return nil, fmt.Errorf("daemon: create sandbox temp dir: %w", err)
		}
		temp = dir
		tempOwned = true
	} else {
		if err := os.MkdirAll(temp, 0o700); err != nil {
			return nil, fmt.Errorf("daemon: create sandbox temp dir: %w", err)
		}
		abs, err := filepath.Abs(temp)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid sandbox temp dir", ErrInvalidInput)
		}
		temp = filepath.Clean(resolveSymlinksBestEffort(abs))
	}
	var extraDirs []string
	for _, raw := range opts.ExtraDirs {
		dir := strings.TrimSpace(raw)
		if dir == "" {
			continue
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid extra directory", ErrInvalidInput)
		}
		resolved := filepath.Clean(resolveSymlinksBestEffort(abs))
		info, err := os.Stat(resolved)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("%w: extra directory is not an existing directory", ErrInvalidInput)
		}
		extraDirs = append(extraDirs, resolved)
	}
	s := &Sandbox{
		workspace: resolvedWS,
		homeDir:   home,
		tempDir:   temp,
		tempOwned: tempOwned,
		goos:      goos,
		extraDirs: extraDirs,
	}
	p, err := newPlatformSandbox(s, look)
	if err != nil {
		if tempOwned {
			_ = os.RemoveAll(temp)
		}
		return nil, err
	}
	s.platform = p
	return s, nil
}

func (s *Sandbox) Kind() string      { return s.platform.kind() }
func (s *Sandbox) Workspace() string { return s.workspace }
func (s *Sandbox) TempDir() string   { return s.tempDir }

func (s *Sandbox) Close() error {
	if s == nil || s.closed {
		return nil
	}
	s.closed = true
	var err error
	if s.platform != nil {
		err = s.platform.close()
	}
	if s.tempOwned {
		if rmErr := os.RemoveAll(s.tempDir); rmErr != nil && err == nil {
			err = rmErr
		}
	}
	return err
}

// Run executes the shell command inside the sandbox. Exit codes and timeouts
// are normalized like run_command; a non-nil error means the command could not
// be started or the sandbox itself failed.
func (s *Sandbox) Run(ctx context.Context, req sandboxRunRequest) (int, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.closed || s.platform == nil {
		return -1, false, fmt.Errorf("%w: sandbox is closed", ErrSandboxUnavailable)
	}
	if req.Cwd == "" {
		req.Cwd = s.workspace
	}
	if req.Env == nil {
		req.Env = os.Environ()
	}
	return s.platform.run(ctx, req)
}

type sensitivePath struct {
	Path  string
	IsDir bool
}

var sandboxEnvAllowed = map[string]bool{
	"PATH": true, "PATHEXT": true, "HOME": true, "USERPROFILE": true, "USER": true, "USERNAME": true,
	"LOGNAME": true, "TEMP": true, "TMP": true, "TMPDIR": true, "SYSTEMROOT": true, "WINDIR": true,
	"COMSPEC": true, "LANG": true, "LC_ALL": true, "TERM": true, "SHELL": true,
	"XDG_RUNTIME_DIR": true, "GIT_CONFIG_NOSYSTEM": true, "SYSTEMDRIVE": true, "PROGRAMFILES": true,
	"PROGRAMFILES(X86)": true, "PROGRAMDATA": true, "APPDATA": true, "LOCALAPPDATA": true,
}

var sandboxEnvAllowedGG = map[string]bool{
	"GG_LS_ADDRESS": true, "GG_CSRF_TOKEN": true, "GG_CONVERSATION_ID": true, "GG_PROJECT_ID": true,
}

// sandboxChildEnv keeps only required OS/tool variables (plus injected GG_*
// variables) so unrelated parent secrets are not exposed to sandboxed commands.
func sandboxChildEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		idx := strings.IndexByte(kv, '=')
		if idx <= 0 {
			continue
		}
		key := kv[:idx]
		upper := strings.ToUpper(key)
		if sandboxEnvAllowed[upper] || sandboxEnvAllowedGG[upper] {
			out = append(out, kv)
		}
	}
	return out
}

// sensitivePaths lists existing secrets to mask from sandboxed commands:
// ~/.ssh, ~/.git-credentials, vault.enc, and .env/.env.*/.git-credentials files
// inside the workspace. Symlinks/reparse points are never followed.
func sensitivePaths(workspace, home string) ([]sensitivePath, error) {
	return sensitivePathsForRoots(workspace, home, nil)
}

func sensitivePathsForRoots(workspace, home string, extraRoots []string) ([]sensitivePath, error) {
	seen := map[string]sensitivePath{}
	add := func(p string, isDir bool) {
		p = filepath.Clean(p)
		key := p
		if runtime.GOOS == "windows" {
			key = strings.ToLower(p)
		}
		if _, ok := seen[key]; !ok {
			seen[key] = sensitivePath{Path: p, IsDir: isDir}
		}
	}
	if passPath := strings.TrimSpace(os.Getenv("GG_VAULT_PASSPHRASE_FILE")); passPath != "" {
		if abs, err := filepath.Abs(passPath); err == nil {
			resolved := filepath.Clean(resolveSymlinksBestEffort(abs))
			if info, err := os.Lstat(abs); err == nil && !isReparseOrSymlink(info) && !info.IsDir() {
				add(resolved, false)
			}
		}
	}
	if home != "" {
		for _, name := range []string{".ssh"} {
			p := filepath.Join(home, name)
			if info, err := os.Lstat(p); err == nil && !isReparseOrSymlink(info) {
				add(p, info.IsDir())
			}
		}
		for _, name := range []string{".git-credentials", ".env", ".env.local", ".env.production", ".env.development", ".env.test", filepath.Join(".gandhi-gravity", "vault.enc"), filepath.Join(".gandhi-gravity", "cli", "daemon", "server.json")} {
			p := filepath.Join(home, name)
			if info, err := os.Lstat(p); err == nil && !isReparseOrSymlink(info) && !info.IsDir() {
				add(p, false)
			}
		}
	}
	roots := append([]string{workspace}, extraRoots...)
	var walkErr error
	for _, root := range roots {
		root := root
		walkErr = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if p == root {
				return nil
			}
			name := d.Name()
			info, infoErr := d.Info()
			if infoErr != nil {
				return infoErr
			}
			if isReparseOrSymlink(info) {
				if info.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if info.IsDir() {
				if name == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			if name == ".env" || strings.HasPrefix(name, ".env.") || name == ".git-credentials" {
				add(p, false)
			}
			return nil
		})
		if walkErr != nil {
			break
		}
	}
	if walkErr != nil {
		return nil, fmt.Errorf("daemon: scan workspace sensitive files: %w", walkErr)
	}
	out := make([]sensitivePath, 0, len(seen))
	for _, v := range seen {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// sandboxEnv returns env with temp variables pointing at the sandbox temp dir.
func sandboxEnv(env []string, tempDir string) []string {
	override := map[string]bool{"TEMP": true, "TMP": true, "TMPDIR": true}
	out := make([]string, 0, len(env)+3)
	for _, kv := range env {
		key, _, ok := strings.Cut(kv, "=")
		if ok && override[strings.ToUpper(key)] {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "TEMP="+tempDir, "TMP="+tempDir, "TMPDIR="+tempDir)
	return out
}
