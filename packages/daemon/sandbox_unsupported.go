//go:build !darwin && !linux && !windows

package daemon

import "fmt"

func newPlatformSandbox(_ *Sandbox, _ func(string) (string, error)) (sandboxPlatform, error) {
	return nil, fmt.Errorf("%w: no OS sandbox backend for this platform", ErrSandboxUnavailable)
}
