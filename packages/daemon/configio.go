package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// ErrConfigLocked is returned when an advisory config lock cannot be acquired.
var ErrConfigLocked = errors.New("daemon: config file is busy (another process holds the lock)")

// WithFileLock runs fn while holding an exclusive OS advisory lock on
// path+".lock" (flock on Unix, LockFileEx on Windows). The lock file is left
// in place; the OS releases the lock if the process exits.
func WithFileLock(path string, fn func() error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create lock directory: %w", err)
	}
	lockPath := path + ".lock"
	lock, err := acquireAdvisoryLock(lockPath)
	if err != nil {
		return err
	}
	defer lock.release()
	return fn()
}

// AtomicWriteFile writes data to a temp file in the same directory, fsyncs,
// and renames over path with permissions (0600 recommended for configs).
func AtomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// UpdateJSONFile performs a locked read-modify-write of a JSON object file.
// Unknown keys are preserved; a corrupt existing file is renamed to
// path+".corrupted.<unix>" and the update proceeds from an empty object.
func UpdateJSONFile(path string, mutate func(doc map[string]json.RawMessage) error) error {
	return WithFileLock(path, func() error {
		doc := map[string]json.RawMessage{}
		raw, err := os.ReadFile(path)
		switch {
		case err == nil:
			if err := json.Unmarshal(raw, &doc); err != nil {
				backup := fmt.Sprintf("%s.corrupted.%d", path, time.Now().Unix())
				if rerr := os.Rename(path, backup); rerr != nil {
					return fmt.Errorf("backup corrupt JSON file: %w", rerr)
				}
				doc = map[string]json.RawMessage{}
			}
		case errors.Is(err, os.ErrNotExist):
		default:
			return fmt.Errorf("read JSON file: %w", err)
		}
		if err := mutate(doc); err != nil {
			return err
		}
		data, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return err
		}
		return AtomicWriteFile(path, append(data, '\n'), 0o600)
	})
}
