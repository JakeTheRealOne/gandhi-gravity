//go:build windows

package daemon

import (
	"os"
	"time"

	"golang.org/x/sys/windows"
)

type advisoryLock struct {
	f *os.File
}

func acquireAdvisoryLock(path string) (*advisoryLock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	overlapped := new(windows.Overlapped)
	deadline := time.Now().Add(3 * time.Second)
	for {
		err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, overlapped)
		if err == nil {
			return &advisoryLock{f: f}, nil
		}
		if time.Now().After(deadline) {
			f.Close()
			return nil, ErrConfigLocked
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func (l *advisoryLock) release() {
	if l == nil || l.f == nil {
		return
	}
	overlapped := new(windows.Overlapped)
	_ = windows.UnlockFileEx(windows.Handle(l.f.Fd()), 0, 1, 0, overlapped)
	_ = l.f.Close()
}
