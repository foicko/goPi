//go:build !windows

package shell

import (
	"os"
	"os/exec"
	"syscall"
)

func setProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

type processTree struct{ proc *os.Process }

func attachTree(p *os.Process) *processTree { return &processTree{proc: p} }

func (t *processTree) kill() {
	if err := syscall.Kill(-t.proc.Pid, syscall.SIGKILL); err != nil {
		_ = t.proc.Kill()
	}
}

func (t *processTree) close() {}

func systemCodepage() int { return 0 }
