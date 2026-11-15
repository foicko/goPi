package shell

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// bash 找到本机的 bash；找不到时跳过测试（t.Skip），而不是让测试失败：CI 或别人的机器上未必装了 Git Bash。
func bash(t *testing.T) *Shell {
	t.Helper()
	s, err := DetectBash()
	if err != nil {
		t.Skipf("bash not available: %v", err)
	}
	return &s
}

// 最基本的情况：stdout 和 stderr 都被收集，退出码非 0 不算错误，只体现在 ExitCode 上。
func TestRunEchoAndExitCode(t *testing.T) {
	sh := bash(t)
	res, err := Run(context.Background(), Request{Command: "echo hello; echo oops >&2; exit 3", Shell: sh})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 3 || !strings.Contains(res.Output, "hello") || !strings.Contains(res.Output, "oops") {
		t.Fatalf("result = %+v", res)
	}
	if res.TimedOut || res.Cancelled {
		t.Fatalf("flags = %+v", res)
	}
}

// 中文输出：Git Bash 输出 UTF-8，原样保留。
func TestRunChineseOutput(t *testing.T) {
	res, err := Run(context.Background(), Request{Command: "echo 你好，世界", Shell: bash(t)})
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(res.Output) != "你好，世界" {
		t.Fatalf("output = %q", res.Output)
	}
}

func TestRunDirAndEnv(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "marker.txt"), []byte("x"), 0o644)
	res, err := Run(context.Background(), Request{Command: `ls; echo "v=$GOPI_TEST_VAR"`, Dir: dir, Env: []string{"GOPI_TEST_VAR=42"}, Shell: bash(t)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Output, "marker.txt") || !strings.Contains(res.Output, "v=42") {
		t.Fatalf("output = %q", res.Output)
	}
}

// 超时必须杀掉整棵进程树，而不只是 shell：
// 命令在后台启动一个孙进程，它 1.5 秒后写一个文件；shell 自己 sleep 30 秒。
// 300 毫秒超时后，再等 2 秒，如果文件出现了，说明孙进程逃过了一劫。
func TestRunTimeoutKillsTree(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.ToSlash(filepath.Join(dir, "late.txt"))
	start := time.Now()
	// 孙进程 1.5 秒后写文件；超时应该连它一起杀掉。
	res, err := Run(context.Background(), Request{
		Command: `(sleep 1.5; echo late > "` + marker + `") & sleep 30`,
		Timeout: 300 * time.Millisecond,
		Shell:   bash(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.TimedOut || res.ExitCode != -1 {
		t.Fatalf("result = %+v", res)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("Run took %v after timeout", d)
	}
	time.Sleep(2 * time.Second)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("grandchild survived the timeout: marker file was written")
	}
}

// ctx 取消（用户按了中断）：标记为 Cancelled 而不是 TimedOut。
func TestRunCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(200 * time.Millisecond); cancel() }()
	res, err := Run(ctx, Request{Command: "sleep 30", Shell: bash(t)})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Cancelled || res.TimedOut {
		t.Fatalf("result = %+v", res)
	}
}

// 反过来：命令正常结束时，不能杀掉用户故意放到后台的进程（例如 `npm run dev &`）。
// 后台进程的输出重定向到了 /dev/null，所以它不占着管道，Run 能立即返回。
func TestRunLeavesBackgroundProcessOnNormalExit(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.ToSlash(filepath.Join(dir, "bg.txt"))
	res, err := Run(context.Background(), Request{
		Command: `(sleep 0.5; echo bg > "` + marker + `") >/dev/null 2>&1 & echo started`,
		Shell:   bash(t),
	})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(marker); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("background process was killed after a normal exit")
}

// OnOutput 按完整的行实时回调，最后一段没有换行的输出在结束时补上；回调内容拼起来等于 Output。
func TestRunStreamsLines(t *testing.T) {
	var mu sync.Mutex
	var got []string
	res, err := Run(context.Background(), Request{
		Command:  "echo one; sleep 0.2; echo two; printf three",
		Shell:    bash(t),
		OnOutput: func(s string) { mu.Lock(); got = append(got, s); mu.Unlock() },
	})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	joined := strings.Join(got, "")
	if strings.ReplaceAll(joined, "\r", "") != "one\ntwo\nthree" || len(got) < 2 {
		t.Fatalf("chunks = %q", got)
	}
	if res.Output != joined {
		t.Fatalf("Output %q != streamed %q", res.Output, joined)
	}
}

// 输出超过上限时只保留尾部，并标记 OutputCapped。
func TestRunOutputCap(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("TMP", os.Getenv("TMPDIR"))
	out := collector{max: 8, spillPrefix: "gopi-output"}
	for _, part := range []string{"begin", " middle ", "end"} {
		out.Write([]byte(part))
	}
	if out.spillErr != nil {
		t.Fatal(out.spillErr)
	}
	if err := out.spill.Close(); err != nil {
		t.Fatal(err)
	}
	full, err := os.ReadFile(out.spill.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !out.capped || out.text() != "ddle end" || string(full) != "begin middle end" {
		t.Fatalf("capped=%v tail=%q full=%q", out.capped, out.text(), full)
	}
}

func TestRunStripsANSI(t *testing.T) {
	res, err := Run(context.Background(), Request{Command: `printf '\033[31mred\033[0m plain'`, Shell: bash(t)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != "red plain" {
		t.Fatalf("output = %q", res.Output)
	}
}

// 命令根本没能启动（工作目录不存在）时才返回 error。
func TestRunBadDirIsError(t *testing.T) {
	if _, err := Run(context.Background(), Request{Command: "echo x", Dir: filepath.Join(t.TempDir(), "missing"), Shell: bash(t)}); err == nil {
		t.Fatal("expected start error for missing dir")
	}
}

// PowerShell 加了 UTF-8 输出编码的前缀之后，中文不会变成 GBK 乱码。
func TestPowerShellUTF8(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows only")
	}
	ps, err := DetectPowerShell()
	if err != nil {
		t.Skip(err)
	}
	res, err := Run(context.Background(), Request{Command: "Write-Output '你好'; exit 2", Shell: &ps})
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(res.Output) != "你好" || res.ExitCode != 2 {
		t.Fatalf("result = %+v", res)
	}
}

// 同一段输出里一行 UTF-8、一行 GBK（模拟 cmd 的中文错误信息），按行分别解码。
// 把 legacyCodepage 换成返回 936 的函数，这个测试在任何系统上都能跑。
func TestDecodeMixedGBKAndUTF8(t *testing.T) {
	old := legacyCodepage
	legacyCodepage = func() int { return 936 }
	defer func() { legacyCodepage = old }()

	gbk, _ := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("系统找不到指定的文件。\r\n"))
	in := append([]byte("utf8 行：正常\n"), gbk...)
	if got := Decode(in); got != "utf8 行：正常\n系统找不到指定的文件。\r\n" {
		t.Fatalf("decode = %q", got)
	}

	legacyCodepage = func() int { return 0 }
	if got := Decode([]byte{'a', 0xff, 'b'}); got != "a�b" {
		t.Fatalf("invalid bytes = %q", got)
	}
}

func TestSanitize(t *testing.T) {
	if got := Sanitize("a\x00b\x07c\td\ne\r￺f"); got != "abc\td\ne\rf" {
		t.Fatalf("sanitize = %q", got)
	}
}

// Default 不能选中 WSL 的 bash 启动器。
func TestDefaultShell(t *testing.T) {
	s, err := Default()
	if err != nil {
		t.Skip(err)
	}
	t.Logf("default shell: %s %s", s.Kind, s.Path)
	if runtime.GOOS == "windows" && strings.Contains(strings.ToLower(s.Path), `\system32\bash.exe`) {
		t.Fatal("must not pick the WSL launcher")
	}
}
