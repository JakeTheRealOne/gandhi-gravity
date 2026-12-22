package daemon

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// ShellSpec describes a resolved execution shell and the prefix arguments
// needed before the command string (PRD-SEC-001 configurable execution shell).
type ShellSpec struct {
	Name string
	Path string
	Args []string
}

func (s ShellSpec) CommandArgs(command string) []string {
	args := make([]string, 0, len(s.Args)+1)
	args = append(args, s.Args...)
	args = append(args, command)
	return args
}

type ShellResolverOptions struct {
	GOOS     string
	LookPath func(string) (string, error)
}

// ResolveShell maps the user's `shell` setting (auto, pwsh, powershell, bash,
// zsh, sh, cmd, wsl, or an explicit path) to an executable. Never hardcodes
// Windows PowerShell 5.1.
func ResolveShell(preference string, opts ShellResolverOptions) (ShellSpec, error) {
	goos := opts.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	look := opts.LookPath
	if look == nil {
		look = exec.LookPath
	}
	raw := strings.TrimSpace(preference)
	lower := strings.ToLower(raw)
	if lower == "" || lower == "auto" {
		return resolveAutoShell(goos, look)
	}
	switch lower {
	case "pwsh", "powershell", "bash", "zsh", "sh", "wsl", "cmd":
		return resolveNamedShell(lower, goos, look)
	}
	if strings.ContainsAny(raw, `/\`) || strings.Contains(raw, ".") {
		return resolveCustomShell(raw, look)
	}
	return ShellSpec{}, fmt.Errorf("%w: unsupported shell %q (use auto, pwsh, powershell, bash, zsh, wsl, cmd, or a path)", ErrInvalidInput, preference)
}

func resolveAutoShell(goos string, look func(string) (string, error)) (ShellSpec, error) {
	var candidates []string
	if goos == "windows" {
		candidates = []string{"pwsh", "powershell", "cmd"}
	} else {
		candidates = []string{"bash", "zsh", "sh"}
	}
	for _, name := range candidates {
		if spec, err := resolveNamedShell(name, goos, look); err == nil {
			return spec, nil
		}
	}
	return ShellSpec{}, fmt.Errorf("daemon: no supported shell found for auto (tried %s)", strings.Join(candidates, ", "))
}

func resolveNamedShell(name, goos string, look func(string) (string, error)) (ShellSpec, error) {
	var candidates []string
	switch name {
	case "pwsh":
		candidates = []string{"pwsh"}
		if goos == "windows" {
			candidates = append(candidates, "pwsh.exe")
		}
	case "powershell":
		if goos != "windows" {
			return ShellSpec{}, fmt.Errorf("%w: powershell is only supported on Windows", ErrInvalidInput)
		}
		candidates = []string{"powershell", "powershell.exe"}
	case "cmd":
		if goos != "windows" {
			return ShellSpec{}, fmt.Errorf("%w: cmd is only supported on Windows", ErrInvalidInput)
		}
		candidates = []string{"cmd", "cmd.exe"}
	case "wsl":
		if goos != "windows" {
			return ShellSpec{}, fmt.Errorf("%w: wsl is only supported on Windows", ErrInvalidInput)
		}
		candidates = []string{"wsl", "wsl.exe"}
	case "bash", "zsh", "sh":
		candidates = []string{name}
	default:
		return ShellSpec{}, fmt.Errorf("%w: unsupported shell %q", ErrInvalidInput, name)
	}
	for _, c := range candidates {
		if p, err := look(c); err == nil && strings.TrimSpace(p) != "" {
			return specForShell(name, p), nil
		}
	}
	return ShellSpec{}, fmt.Errorf("daemon: shell %q not found on PATH", name)
}

func specForShell(name, path string) ShellSpec {
	switch name {
	case "pwsh", "powershell":
		return ShellSpec{Name: name, Path: path, Args: []string{"-NoProfile", "-NonInteractive", "-Command"}}
	case "cmd":
		return ShellSpec{Name: "cmd", Path: path, Args: []string{"/d", "/s", "/c"}}
	case "wsl":
		return ShellSpec{Name: "wsl", Path: path, Args: []string{"--", "sh", "-c"}}
	default:
		return ShellSpec{Name: name, Path: path, Args: []string{"-c"}}
	}
}

func resolveCustomShell(path string, look func(string) (string, error)) (ShellSpec, error) {
	resolved := path
	if p, err := look(path); err == nil && strings.TrimSpace(p) != "" {
		resolved = p
	} else if !filepath.IsAbs(path) {
		return ShellSpec{}, fmt.Errorf("daemon: shell %q not found", path)
	}
	base := strings.ToLower(filepathBase(resolved))
	base = strings.TrimSuffix(base, ".exe")
	switch base {
	case "pwsh", "powershell", "cmd", "bash", "zsh", "sh":
		return specForShell(base, resolved), nil
	default:
		return ShellSpec{Name: base, Path: resolved, Args: []string{"-c"}}, nil
	}
}
