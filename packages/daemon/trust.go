package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

// WorkspaceTrust manages the trustedWorkspaces list in the CLI settings file
// (~/.gandhi-gravity/cli/settings.json). Untrusted workspaces run in Restricted
// Mode: their .agents permission rules and other repo-controlled configs are
// ignored until the user explicitly trusts them (PRD-SEC-002).
type WorkspaceTrust struct {
	mu   sync.Mutex
	path string
}

type WorkspaceTrustOptions struct {
	SettingsPath string // default ~/.gandhi-gravity/cli/settings.json
}

func OpenWorkspaceTrust(opts WorkspaceTrustOptions) (*WorkspaceTrust, error) {
	path := strings.TrimSpace(opts.SettingsPath)
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("daemon: resolve home directory: %w", err)
		}
		path = filepath.Join(home, ".gandhi-gravity", "cli", "settings.json")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("daemon: resolve workspace trust settings path: %w", err)
	}
	return &WorkspaceTrust{path: abs}, nil
}

func (t *WorkspaceTrust) SettingsPath() string { return t.path }

// IsTrusted reports whether workspace exactly matches an entry in
// trustedWorkspaces. A corrupt settings file returns an error; callers must
// fail closed (treat the workspace as untrusted/restricted).
func (t *WorkspaceTrust) IsTrusted(workspace string) (bool, error) {
	canonical, err := canonicalWorkspacePath(workspace)
	if err != nil {
		return false, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	entries, err := t.readLocked()
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if sameWorkspacePath(entry, canonical) {
			return true, nil
		}
	}
	return false, nil
}

// Trust adds workspace to trustedWorkspaces. It returns the canonical path
// that was stored and requires the workspace to be an existing directory.
func (t *WorkspaceTrust) Trust(workspace string) (string, error) {
	canonical, err := requireWorkspaceDir(workspace)
	if err != nil {
		return "", err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	entries, err := t.readLocked()
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if sameWorkspacePath(entry, canonical) {
			return canonical, nil
		}
	}
	entries = append(entries, canonical)
	if err := t.writeLocked(entries); err != nil {
		return "", err
	}
	return canonical, nil
}

// Revoke removes workspace from trustedWorkspaces.
func (t *WorkspaceTrust) Revoke(workspace string) (string, error) {
	canonical, err := canonicalWorkspacePath(workspace)
	if err != nil {
		return "", err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	entries, err := t.readLocked()
	if err != nil {
		return "", err
	}
	kept := entries[:0]
	for _, entry := range entries {
		if !sameWorkspacePath(entry, canonical) {
			kept = append(kept, entry)
		}
	}
	if len(kept) == len(entries) {
		return canonical, nil
	}
	if err := t.writeLocked(kept); err != nil {
		return "", err
	}
	return canonical, nil
}

// List returns the stored trusted workspace paths.
func (t *WorkspaceTrust) List() ([]string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	entries, err := t.readLocked()
	if err != nil {
		return nil, err
	}
	out := append([]string(nil), entries...)
	return out, nil
}

func canonicalWorkspacePath(p string) (string, error) {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" || strings.ContainsRune(trimmed, 0) {
		return "", fmt.Errorf("%w: invalid workspace path", ErrInvalidInput)
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("%w: invalid workspace path", ErrInvalidInput)
	}
	return filepath.Clean(resolveSymlinksBestEffort(abs)), nil
}

func requireWorkspaceDir(p string) (string, error) {
	canonical, err := canonicalWorkspacePath(p)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(canonical)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("%w: workspace is not an existing directory: %s", ErrInvalidInput, canonical)
	}
	return canonical, nil
}

func sameWorkspacePath(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// readLocked reads and validates trustedWorkspaces while preserving other
// settings keys. Missing files and null/absent fields yield an empty list.
func (t *WorkspaceTrust) readLocked() ([]string, error) {
	raw, err := os.ReadFile(t.path)
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("daemon: read workspace trust settings: %w", err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("%w: workspace trust settings: %v", ErrCorrupt, err)
	}
	var entries []string
	field, ok := obj["trustedWorkspaces"]
	if ok && string(bytes.TrimSpace(field)) != "null" {
		if err := json.Unmarshal(field, &entries); err != nil {
			return nil, fmt.Errorf("%w: trustedWorkspaces: %v", ErrCorrupt, err)
		}
	}
	out := make([]string, 0, len(entries))
	seen := map[string]bool{}
	for _, entry := range entries {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" || strings.ContainsRune(trimmed, 0) || !filepath.IsAbs(trimmed) {
			return nil, fmt.Errorf("%w: invalid trustedWorkspaces entry %q", ErrCorrupt, entry)
		}
		canonical := filepath.Clean(trimmed)
		key := canonical
		if runtime.GOOS == "windows" {
			key = strings.ToLower(canonical)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, canonical)
	}
	return out, nil
}

// shortcut: cross-process trust edits are last-writer-wins; add a lock file if concurrent App/CLI trust changes become common.
func (t *WorkspaceTrust) writeLocked(entries []string) error {
	obj := map[string]json.RawMessage{}
	raw, err := os.ReadFile(t.path)
	if err == nil {
		if err := json.Unmarshal(raw, &obj); err != nil {
			return fmt.Errorf("%w: workspace trust settings: %v", ErrCorrupt, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("daemon: read workspace trust settings: %w", err)
	}
	cleaned := append([]string(nil), entries...)
	sort.Strings(cleaned)
	encoded, err := json.Marshal(cleaned)
	if err != nil {
		return err
	}
	obj["trustedWorkspaces"] = encoded
	data, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(t.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("daemon: create trust settings directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".settings.json.tmp-*")
	if err != nil {
		return fmt.Errorf("daemon: create temp settings.json: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("daemon: protect temp settings.json: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("daemon: write settings.json: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("daemon: sync settings.json: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, t.path); err != nil {
		return fmt.Errorf("daemon: replace settings.json: %w", err)
	}
	return nil
}
