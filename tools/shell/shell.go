// Package shell 执行一条 shell 命令：选择 shell、超时和取消、杀掉整棵进程树、把输出解码成 UTF-8。
// 它只是"管道"，不认识模型：输出怎么截断、怎么告诉模型，是 bash 工具（tools 包）的事。
//
// 对应 pi 的 packages/coding-agent/src/utils/shell.ts（getShellConfig、getPowerShellConfig、killProcessTree）
// 和 study/04-tools/bash-executor.ts。和 pi 的区别：
//   - Windows 上用 Job Object 杀进程树（pi 用 taskkill /F /T）：已经脱离父进程的孙进程也能杀掉；
//   - 命令正常结束时不杀后台进程（和 pi 一样，例如 `npm run dev &` 会继续运行），只在超时或取消时杀；
//   - 中文 Windows 上原生程序的输出是 GBK，按行判断：合法 UTF-8 的行原样保留，否则按系统代码页解码。
package shell

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// Kind 是 shell 的种类，决定命令怎么传进去。
type Kind string

const (
	Bash       Kind = "bash"
	PowerShell Kind = "powershell"
	Sh         Kind = "sh"
)

// Shell 是一个可用的 shell。
type Shell struct {
	Kind Kind
	Path string
}

// powerShellArgs 和 pi 的 POWERSHELL_ARGS 一样。
var powerShellArgs = []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command"}

// argv 返回执行 command 的完整命令行。
// 例：bash 执行 `ls -la` 时是 [C:\Program Files\Git\bin\bash.exe -c "ls -la"]。
// 整条命令作为一个参数交给 shell 自己解析（管道、重定向、&& 都由 shell 处理），我们不做任何拆分。
func (s Shell) argv(command string) []string {
	switch s.Kind {
	case PowerShell:
		// 不设置输出编码的话，中文 Windows 上 PowerShell 的输出是 GBK（pi 的 powershell.ts 也这样做）。
		prefix := "[Console]::OutputEncoding=[System.Text.Encoding]::UTF8; $OutputEncoding=[System.Text.Encoding]::UTF8; "
		// -NoProfile 不加载用户的配置脚本（又慢又不可预测），-NonInteractive 让需要输入的命令直接失败而不是卡住等待，
		// -ExecutionPolicy Bypass 允许运行脚本，-Command 后面跟要执行的命令。
		return append(append([]string{s.Path}, powerShellArgs...), prefix+command)
	default:
		return []string{s.Path, "-c", command}
	}
}

// sync.Once 保证 Default 里的检测只做一次，并发调用也安全；之后每次调用直接返回缓存的结果。
var (
	defaultOnce  sync.Once
	defaultShell Shell
	defaultErr   error
)

// Default 返回默认的 shell：优先 bash（Windows 上是 Git Bash），找不到时 Windows 退回 PowerShell，Unix 退回 sh。
// 结果会被缓存。
func Default() (Shell, error) {
	defaultOnce.Do(func() {
		switch os.Getenv("GOPI_SHELL") {
		case "powershell":
			defaultShell, defaultErr = DetectPowerShell()
			return
		case "bash":
			defaultShell, defaultErr = DetectBash()
			return
		}
		if s, err := DetectBash(); err == nil {
			if runtime.GOOS != "windows" || canStartShell(s) {
				defaultShell = s
				return
			}
		}
		if runtime.GOOS == "windows" {
			defaultShell, defaultErr = DetectPowerShell()
			if defaultErr != nil {
				defaultErr = errors.New("no shell found: install Git for Windows (https://git-scm.com/download/win) or PowerShell")
			}
			return
		}
		if p, err := exec.LookPath("sh"); err == nil {
			defaultShell = Shell{Kind: Sh, Path: p}
			return
		}
		defaultErr = errors.New("no shell found")
	})
	return defaultShell, defaultErr
}

// canStartShell 试着跑一次 `bash -c "exit 0"`：Git Bash 装了但在当前环境里起不来（例如沙箱里 MSYS2 报
// NtCreateDirectoryObject 0xC0000022）时返回 false，Default 就退回 PowerShell。pi 没有这一步，只认 shellPath 设置；
// GOPI_SHELL（bash / powershell）相当于那个设置。
func canStartShell(sh Shell) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sh.Path, "-c", "exit 0")
	setProcAttr(cmd)
	return cmd.Run() == nil
}

// DetectBash 找 bash。Windows：Program Files 下的 Git Bash → 用户目录下的 Git → 从 git.exe 的位置推出来的 Git Bash
// → PATH 上的 bash.exe（跳过 System32 下的 WSL 启动器）。Unix：/bin/bash → PATH 上的 bash。
func DetectBash() (Shell, error) {
	if runtime.GOOS != "windows" {
		if fileExists("/bin/bash") {
			return Shell{Kind: Bash, Path: "/bin/bash"}, nil
		}
		if p, err := exec.LookPath("bash"); err == nil {
			return Shell{Kind: Bash, Path: p}, nil
		}
		return Shell{}, errors.New("bash not found")
	}

	var candidates []string
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432"} {
		if dir := os.Getenv(env); dir != "" {
			candidates = append(candidates, filepath.Join(dir, "Git", "bin", "bash.exe"))
		}
	}
	if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
		candidates = append(candidates, filepath.Join(dir, "Programs", "Git", "bin", "bash.exe"))
	}
	if git, err := exec.LookPath("git"); err == nil {
		// <Git>\cmd\git.exe 或 <Git>\mingw64\bin\git.exe → <Git>\bin\bash.exe
		root := filepath.Dir(filepath.Dir(git))
		candidates = append(candidates, filepath.Join(root, "bin", "bash.exe"), filepath.Join(filepath.Dir(root), "bin", "bash.exe"))
	}
	for _, c := range candidates {
		if fileExists(c) {
			return Shell{Kind: Bash, Path: c}, nil
		}
	}
	if p, err := exec.LookPath("bash.exe"); err == nil && !isWSLLauncher(p) {
		return Shell{Kind: Bash, Path: p}, nil
	}
	return Shell{}, fmt.Errorf("Git Bash not found (searched %s)", strings.Join(candidates, ", "))
}

// DetectPowerShell 找 PowerShell，优先 PowerShell 7（pwsh）。
func DetectPowerShell() (Shell, error) {
	if p, err := exec.LookPath("pwsh"); err == nil {
		return Shell{Kind: PowerShell, Path: p}, nil
	}
	if dir := os.Getenv("ProgramFiles"); dir != "" {
		if p := filepath.Join(dir, "PowerShell", "7", "pwsh.exe"); fileExists(p) {
			return Shell{Kind: PowerShell, Path: p}, nil
		}
	}
	if p, err := exec.LookPath("powershell"); err == nil {
		return Shell{Kind: PowerShell, Path: p}, nil
	}
	if root := os.Getenv("SystemRoot"); root != "" {
		if p := filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe"); fileExists(p) {
			return Shell{Kind: PowerShell, Path: p}, nil
		}
	}
	return Shell{}, errors.New("PowerShell not found")
}

// System32\bash.exe 是 WSL 的启动器，不是 Git Bash：它在 Linux 子系统里执行命令，
// 看到的路径（/mnt/c/...）和 Windows 程序不一样，所以必须跳过。
func isWSLLauncher(p string) bool {
	lower := strings.ToLower(filepath.Clean(p))
	return strings.HasSuffix(lower, `\system32\bash.exe`) || strings.HasSuffix(lower, `\sysnative\bash.exe`)
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// Request 是一次命令执行。
type Request struct {
	Command string
	Dir     string        // 工作目录；空表示当前进程的目录
	Timeout time.Duration // 0 表示不限时（仍然受 ctx 控制）
	Env     []string      // 追加的环境变量，形如 "KEY=value"
	Shell   *Shell        // nil 表示 Default()

	// OnOutput 在有新的完整行时被调用（已经解码成 UTF-8，含换行符），用于实时显示。
	// 在执行命令的 goroutine 里调用，不要阻塞。
	OnOutput func(text string)
	// MaxOutputBytes 限制保存在内存里的输出尾部，默认 64 MiB。
	MaxOutputBytes int
	// SpillPrefix 非空时，超出内存限制后把完整原始输出写入临时文件。
	SpillPrefix string
	// KeepANSI 为 true 时保留 ANSI 转义序列（默认去掉，模型看不懂颜色码）。
	KeepANSI bool
}

// Result 是执行结果。命令本身失败（退出码非 0）不是 error。
type Result struct {
	Output         string // stdout 和 stderr 按到达顺序合并，已解码、去掉控制字符
	ExitCode       int    // 被杀掉时为 -1
	TimedOut       bool
	Cancelled      bool // ctx 被取消（例如用户中断）
	OutputCapped   bool
	FullOutputPath string
	Shell          Shell
	Duration       time.Duration
}

// waitDelay：shell 退出后，最多再等这么久让输出管道关闭。后台进程继承了管道时，
// 不设这个 Wait 会一直等到后台进程结束。
const waitDelay = 2 * time.Second

// Run 执行命令，直到结束、超时或 ctx 被取消。超时和取消时杀掉整棵进程树。
// 只有命令根本没能启动（找不到 shell、目录不存在……）时返回 error。
func Run(ctx context.Context, req Request) (Result, error) {
	sh := Shell{}
	if req.Shell != nil {
		sh = *req.Shell
	} else {
		var err error
		if sh, err = Default(); err != nil {
			return Result{}, err
		}
	}
	argv := sh.argv(req.Command)
	// 用 exec.Command 而不是 exec.CommandContext：CommandContext 在取消时只杀 shell 进程本身，
	// 它启动的子进程（例如 go test 启动的测试二进制）会变成孤儿继续运行。这里自己监听 ctx，用 tree.kill 杀整棵树。
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = req.Dir
	// 继承当前进程的环境变量（PATH 等），再追加调用方指定的；同名变量后面的会覆盖前面的。
	cmd.Env = append(os.Environ(), req.Env...)
	cmd.WaitDelay = waitDelay
	setProcAttr(cmd)

	max := req.MaxOutputBytes
	if max <= 0 {
		max = 64 << 20
	}
	out := &collector{max: max, onLine: req.OnOutput, keepANSI: req.KeepANSI, spillPrefix: req.SpillPrefix}
	// stdout 和 stderr 写进同一个 collector：两者按真实发生的顺序交错，和在终端里看到的一样。
	// Go 的 os/exec 在 Stdout 和 Stderr 是同一个对象时只会建一个管道，所以顺序不会乱。
	cmd.Stdout = out
	cmd.Stderr = out

	// runCtx = 调用方的 ctx + 可选的超时。之后用 ctx.Err() 区分两种结束方式：
	// 调用方取消了（Cancelled），还是只是超时（TimedOut）。
	runCtx := ctx
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	// 还没启动就已经被取消或超时了：不启动进程，直接返回。
	if err := runCtx.Err(); err != nil {
		return Result{Shell: sh, ExitCode: -1, Cancelled: ctx.Err() != nil, TimedOut: ctx.Err() == nil}, nil
	}

	start := time.Now()
	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("start %s: %w", sh.Path, err)
	}
	// 进程启动后马上放进"进程树"管理（Windows 是 Job Object，Unix 是进程组，见 proc_*.go）。
	tree := attachTree(cmd.Process)
	defer tree.close()

	// Wait 会阻塞到进程结束，放进 goroutine 里，主流程用 select 同时等"进程结束"和"ctx 取消"。
	// channel 带 1 个缓冲：即使没人接收，这个 goroutine 也能写完退出，不会泄漏。
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	res := Result{Shell: sh}
	var waitErr error
	select {
	case waitErr = <-done:
	// 超时或取消：杀掉整棵进程树，再等 Wait 返回（进程被杀后 Wait 很快就会返回）。
	case <-runCtx.Done():
		tree.kill()
		waitErr = <-done
		res.ExitCode = -1
		if ctx.Err() != nil {
			res.Cancelled = true
		} else {
			res.TimedOut = true
		}
	}
	res.Duration = time.Since(start)
	// 把最后一段没有换行结尾的输出也交给 OnOutput。
	out.flush()
	res.Output = out.text()
	res.OutputCapped = out.capped
	if out.spill != nil {
		if err := out.spill.Close(); err == nil && out.spillErr == nil {
			res.FullOutputPath = out.spill.Name()
		}
	}

	if !res.TimedOut && !res.Cancelled {
		res.ExitCode = cmd.ProcessState.ExitCode()
		var exitErr *exec.ExitError
		// ExitError（退出码非 0）是命令自己的结果，不是我们的错误；ErrWaitDelay 表示后台进程还占着管道，
		// 等了 waitDelay 后被强制关闭，也算正常结束。除此之外的错误才返回。
		if waitErr != nil && !errors.As(waitErr, &exitErr) && !errors.Is(waitErr, exec.ErrWaitDelay) {
			return res, waitErr
		}
	}
	return res, nil
}

// collector 收集输出：保存原始字节（受 max 限制），并按完整的行实时回调。
// collector 实现了 io.Writer，exec 包会在后台 goroutine 里调用它的 Write，所以要加锁。
// raw 保存有界尾部；pending 是还没凑成完整一行的部分。对应 pi 的 OutputAccumulator。
type collector struct {
	mu          sync.Mutex
	raw         []byte
	max         int
	capped      bool
	pending     []byte
	onLine      func(string)
	spillPrefix string
	spill       *os.File
	spillErr    error
	keepANSI    bool
}

// Write 必须返回 len(p)，即使内容被丢弃了也一样：返回更少的字节数会让 exec 认为写入失败，进而中断输出拷贝。
func (c *collector) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.capped && len(c.raw)+len(p) > c.max {
		c.capped = true
		if c.spillPrefix != "" {
			c.spill, c.spillErr = os.CreateTemp("", c.spillPrefix+"-*.log")
			if c.spillErr == nil {
				_, c.spillErr = c.spill.Write(c.raw)
			}
		}
	}
	if c.spill != nil && c.spillErr == nil {
		_, c.spillErr = c.spill.Write(p)
	}
	c.raw = append(c.raw, p...)
	// 摊销复制，同时留下足够的尾部供最终截断。
	if len(c.raw) > 2*c.max {
		copy(c.raw, c.raw[len(c.raw)-c.max:])
		c.raw = c.raw[:c.max]
	}
	if c.onLine != nil {
		c.pending = append(c.pending, p...)
		// 只在换行处切：'\n' 不会出现在 UTF-8 多字节字符或 GBK 双字节字符的中间。
		if i := bytes.LastIndexByte(c.pending, '\n'); i >= 0 {
			c.onLine(c.clean(Decode(c.pending[:i+1])))
			c.pending = append(c.pending[:0], c.pending[i+1:]...)
		} else if len(c.pending) > 64<<10 { // 很长的一行：不再等换行
			c.onLine(c.clean(Decode(c.pending)))
			c.pending = c.pending[:0]
		}
	}
	return len(p), nil
}

func (c *collector) flush() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.onLine != nil && len(c.pending) > 0 {
		c.onLine(c.clean(Decode(c.pending)))
		c.pending = nil
	}
}

func (c *collector) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	raw := c.raw[max(0, len(c.raw)-c.max):]
	if c.capped {
		for len(raw) > 0 && raw[0]&0xc0 == 0x80 {
			raw = raw[1:]
		}
	}
	return c.clean(Decode(raw))
}

// clean 是给模型看之前的最后一道清理：去颜色码、去控制字符。
func (c *collector) clean(s string) string {
	if !c.keepANSI {
		s = StripANSI(s)
	}
	return Sanitize(s)
}

// legacyCodepage 返回系统的 ANSI 代码页（中文 Windows 是 936）；非 Windows 返回 0。测试里可以替换。
var legacyCodepage = systemCodepage

// Decode 把命令输出解码成 UTF-8。按行处理：合法 UTF-8 的行原样保留；否则，系统代码页是 936 时按 GBK 解码，
// 再不行就把非法字节替换成 U+FFFD。按行是因为同一段输出里可能混着 bash 自己（UTF-8）和 Windows 原生程序（GBK）的输出。
func Decode(b []byte) string {
	// 快速路径：绝大多数输出本来就是合法的 UTF-8，直接返回，不用逐行处理。
	if utf8.Valid(b) {
		return string(b)
	}
	var sb strings.Builder
	sb.Grow(len(b))
	for len(b) > 0 {
		line := b
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line = b[:i+1]
		}
		b = b[len(line):]
		switch {
		case utf8.Valid(line):
			sb.Write(line)
		case legacyCodepage() == 936:
			if dec, err := simplifiedchinese.GBK.NewDecoder().Bytes(line); err == nil {
				sb.Write(dec)
				continue
			}
			sb.WriteString(strings.ToValidUTF8(string(line), "�"))
		default:
			sb.WriteString(strings.ToValidUTF8(string(line), "�"))
		}
	}
	return sb.String()
}

// 三种 ANSI 转义序列：CSI（ESC [ ... 字母，颜色和光标移动）、OSC（ESC ] ... BEL，设置窗口标题）、
// 以及两个字符的短序列（ESC 加一个字符）。
var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[@-Z\\-_]`)

// StripANSI 去掉 ANSI 转义序列（颜色、光标移动、OSC 标题等）。
func StripANSI(s string) string {
	if !strings.Contains(s, "\x1b") {
		return s
	}
	return ansiRE.ReplaceAllString(s, "")
}

// Sanitize 去掉除 \t \n \r 以外的控制字符，以及 U+FFF9..U+FFFB（对应 pi 的 sanitizeBinaryOutput）。
func Sanitize(s string) string {
	// 先扫一遍看有没有要去掉的字符：大多数输出是干净的，这样可以避免 strings.Map 分配新字符串。
	clean := true
	for _, r := range s {
		if (r < 0x20 && r != '\t' && r != '\n' && r != '\r') || r == 0x7f || (r >= 0xFFF9 && r <= 0xFFFB) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	return strings.Map(func(r rune) rune {
		if (r < 0x20 && r != '\t' && r != '\n' && r != '\r') || r == 0x7f || (r >= 0xFFF9 && r <= 0xFFFB) {
			return -1
		}
		return r
	}, s)
}
