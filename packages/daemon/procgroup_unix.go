//go:build !windows

package daemon

import (
	"os/exec"
	"syscall"
)

type processGroup struct {
	cmd *exec.Cmd
}

func newProcessGroup() *processGroup { return &processGroup{} }

func (p *processGroup) configure(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	p.cmd = cmd
}

func (p *processGroup) onStart(*exec.Cmd) error { return nil }

func (p *processGroup) kill() {
	if p.cmd == nil || p.cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	_ = p.cmd.Process.Kill()
}

func (p *processGroup) close() {}
