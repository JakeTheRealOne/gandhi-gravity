package daemon

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	blameShellMaxFiles = 2000
	blameShellMaxFile  = 2 << 20  // 2 MiB per file
	blameShellMaxTotal = 32 << 20 // 32 MiB total snapshot
)

// snapshotWorkspaceForBlame captures regular workspace file contents before /
// after an approved shell command so changed hunks can be attributed.
// shortcut: skips .git, symlinks/reparse points, binary files, files >2 MiB,
// and stops at 2000 files / 32 MiB; ignores extra --add-dir roots.
func snapshotWorkspaceForBlame(workspace string) map[string][]byte {
	out := map[string][]byte{}
	total := 0
	_ = filepath.WalkDir(workspace, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if path != workspace && d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil || isReparseOrSymlink(info) || !info.Mode().IsRegular() {
			return nil
		}
		if info.Size() > blameShellMaxFile || total+int(info.Size()) > blameShellMaxTotal || len(out) >= blameShellMaxFiles {
			return nil
		}
		rel, err := filepath.Rel(workspace, path)
		if err != nil {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil || bytesLookBinary(data) {
			return nil
		}
		out[filepath.ToSlash(rel)] = data
		total += len(data)
		return nil
	})
	return out
}

func bytesLookBinary(b []byte) bool {
	limit := len(b)
	if limit > 8192 {
		limit = 8192
	}
	for i := 0; i < limit; i++ {
		if b[i] == 0 {
			return true
		}
	}
	return false
}

// recordCommandBlame diffs the before/after snapshots and records provenance
// hunks for files changed by an approved run_command.
func (e *ToolExecutor) recordCommandBlame(ctx context.Context, before, after map[string][]byte) {
	if e.provenance == nil {
		return
	}
	if _, ok := blameContextFromContext(ctx); !ok {
		return
	}
	for rel, oldData := range before {
		newData, exists := after[rel]
		if !exists || string(oldData) == string(newData) {
			continue
		}
		e.recordFileBlame(ctx, filepath.Join(e.workspace, filepath.FromSlash(rel)), string(oldData), string(newData))
	}
	for rel, newData := range after {
		if _, existed := before[rel]; existed {
			continue
		}
		if len(newData) == 0 {
			continue
		}
		e.recordFileBlame(ctx, filepath.Join(e.workspace, filepath.FromSlash(rel)), "", string(newData))
	}
}

func shouldSnapshotCommand(ctx context.Context, e *ToolExecutor) bool {
	if e.provenance == nil {
		return false
	}
	if _, ok := blameContextFromContext(ctx); !ok {
		return false
	}
	return !strings.ContainsRune(e.workspace, 0)
}
