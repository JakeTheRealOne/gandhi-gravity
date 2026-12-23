//go:build windows

package vault

import (
	"os"
	"time"

	"golang.org/x/sys/windows"
)

func acquireOSLock(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	ov := new(windows.Overlapped)
	deadline := time.Now().Add(3 * time.Second)
	for {
		err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, ov)
		if err == nil {
			return func() {
				o := new(windows.Overlapped)
				_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, o)
				_ = f.Close()
			}, nil
		}
		if time.Now().After(deadline) {
			f.Close()
			return nil, ErrLockHeld
		}
		time.Sleep(25 * time.Millisecond)
	}
}
