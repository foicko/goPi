// 构建约束：除 Windows 以外的平台（Linux、macOS……）编译这个文件。
//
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
	// pid 取负数表示"整个进程组"。因为设置了 Setpgid，进程组号就等于 shell 的 pid，
	// shell 启动的子进程默认都在这个组里。SIGKILL 不能被捕获或忽略，保证能杀掉。
	if err := syscall.Kill(-t.proc.Pid, syscall.SIGKILL); err != nil {
		_ = t.proc.Kill()
	}
}

// Unix 上没有需要释放的句柄。
func (t *processTree) close() {}

// Unix 上的终端几乎都是 UTF-8，没有"系统代码页"的概念，返回 0 表示不做 GBK 解码。
func systemCodepage() int { return 0 }
