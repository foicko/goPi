//go:build !windows

package shell

import (
	"os"
	"os/exec"
	"syscall"
)

// 新进程组：之后用 kill(-pgid) 一次杀掉 shell 和它的所有子进程。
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
