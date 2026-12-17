//go:build windows

package shell

import (
	"os"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func setProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP,
	}
}

type processTree struct {
	proc *os.Process
	job  windows.Handle
}

func attachTree(p *os.Process) *processTree {
	t := &processTree{proc: p}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return t
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		windows.CloseHandle(job)
		return t
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(p.Pid))
	if err != nil {
		windows.CloseHandle(job)
		return t
	}
	defer windows.CloseHandle(h)
	if err := windows.AssignProcessToJobObject(job, h); err != nil {
		windows.CloseHandle(job)
		return t
	}
	t.job = job
	return t
}

func (t *processTree) kill() {
	if t.job != 0 {
		if err := windows.TerminateJobObject(t.job, 1); err == nil {
			return
		}
	}
	_ = t.proc.Kill()
}

func (t *processTree) close() {
	if t.job != 0 {
		// A completed command may have intentionally left background work.
		var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		_, _ = windows.SetInformationJobObject(t.job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
		windows.CloseHandle(t.job)
		t.job = 0
	}
}

func systemCodepage() int { return int(windows.GetACP()) }
