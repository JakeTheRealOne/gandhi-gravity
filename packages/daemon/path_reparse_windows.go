//go:build windows

package daemon

import (
	"os"
	"syscall"
)

const fileAttributeReparsePoint = 0x400

// isReparseOrSymlink reports symlinks and Windows reparse points (junctions,
// mount points, etc.) so workspace traversal never follows them.
func isReparseOrSymlink(info os.FileInfo) bool {
	if info.Mode()&os.ModeSymlink != 0 {
		return true
	}
	if data, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		return data.FileAttributes&fileAttributeReparsePoint != 0
	}
	return false
}
