// 构建约束：这个文件只在 Windows 上编译；Unix 上用 proc_unix.go。两个文件定义同名的
// setProcAttr / processTree / attachTree / systemCodepage，shell.go 不用关心当前是哪个平台。
//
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
	// 1. 创建一个匿名的 Job Object（两个 nil：默认安全属性、不起名字）。
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return t
	}
	// 2. 按 pid 打开 shell 进程，拿到一个句柄。AssignProcessToJobObject 要求句柄有这两个权限。
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(p.Pid))
	if err != nil {
		windows.CloseHandle(job)
		return t
	}
	// 句柄是要手动释放的系统资源，用完就关；关闭进程句柄不会影响进程本身。
	defer windows.CloseHandle(h)
	// 3. 把 shell 放进 Job。之后 shell 创建的子进程、孙进程都会自动加入同一个 Job。
	if err := windows.AssignProcessToJobObject(job, h); err != nil {
		windows.CloseHandle(job)
		return t
	}
	t.job = job
	return t
}

func (t *processTree) kill() {
	if t.job != 0 {
		// 一次调用结束 Job 里的所有进程（退出码 1），不管它们之间的父子关系如何。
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
