//go:build windows

package shell

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func setProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,                                                        // 不弹出黑窗口
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP, // 不和我们共用控制台，Ctrl+C 不会直接打到子进程
	}
}

// processTree 用 Job Object 管理整棵进程树：子进程创建的进程默认也在同一个 Job 里，
// 即使中间的父进程已经退出（"脱离"），TerminateJobObject 也能把它们一起杀掉。
//
// 进程启动后才放进 Job，中间有极短的窗口；shell 刚启动时还来不及创建子进程，实际影响很小。
// 放不进 Job（例如本进程所在的 Job 不允许嵌套）时，退回到只杀 shell 进程本身。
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

// close 只关闭句柄，不杀进程：没有设置 KILL_ON_JOB_CLOSE，命令正常结束后留下的后台进程会继续运行。
func (t *processTree) close() {
	if t.job != 0 {
		windows.CloseHandle(t.job)
		t.job = 0
	}
}

func systemCodepage() int { return int(windows.GetACP()) }
