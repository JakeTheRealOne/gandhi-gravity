//go:build windows

package daemon

import (
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
)

type processGroup struct {
	cmd *exec.Cmd
	job windows.Handle
}

func newProcessGroup() *processGroup {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return &processGroup{}
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(
		job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)),
	)
	if err != nil {
		_ = windows.CloseHandle(job)
		return &processGroup{}
	}
	return &processGroup{job: job}
}

func (p *processGroup) configure(cmd *exec.Cmd) { p.cmd = cmd }

func (p *processGroup) onStart(cmd *exec.Cmd) error {
	if p.job == 0 || cmd.Process == nil {
		return nil
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.AssignProcessToJobObject(p.job, h)
}

func (p *processGroup) kill() {
	if p.job != 0 {
		_ = windows.TerminateJobObject(p.job, 1)
		return
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
}

func (p *processGroup) close() {
	if p.job != 0 {
		_ = windows.CloseHandle(p.job)
		p.job = 0
	}
}

// attachJobToHandle creates a kill-on-close job object and assigns an existing
// process handle to it (used for AppContainer child processes).
func attachJobToHandle(proc windows.Handle) windows.Handle {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	return job
}
