package shell

import (
	"bytes"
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

func bash(t *testing.T) *Shell {
	t.Helper()
	s, err := DetectBash()
	if err != nil {
		t.Skipf("bash not available: %v", err)
	}
	return &s
}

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

func TestRunTimeoutKillsTree(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.ToSlash(filepath.Join(dir, "late.txt"))
	start := time.Now()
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

func TestRunBadDirIsError(t *testing.T) {
	if _, err := Run(context.Background(), Request{Command: "echo x", Dir: filepath.Join(t.TempDir(), "missing"), Shell: bash(t)}); err == nil {
		t.Fatal("expected start error for missing dir")
	}
}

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

func TestYieldDetachesAndJobFinishes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	res, err := Run(ctx, Request{Command: "echo first; sleep 1; echo second", Shell: bash(t), Yield: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if res.Job == nil || !strings.Contains(res.Output, "first") {
		t.Fatalf("result = %+v", res)
	}
	cancel() // the run ending must not stop a detached job
	select {
	case <-res.Job.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("job did not finish")
	}
	text, dropped := res.Job.Take()
	if dropped || !strings.Contains(text, "second") || strings.Contains(text, "first") {
		t.Fatalf("take = %q dropped=%v", text, dropped)
	}
	final, err := res.Job.Result()
	if err != nil || final.ExitCode != 0 || final.Cancelled {
		t.Fatalf("final = %+v, %v", final, err)
	}
	if again, _ := res.Job.Take(); again != "" {
		t.Fatalf("second take = %q", again)
	}
}

func TestJobStopAndTimeout(t *testing.T) {
	res, err := Run(context.Background(), Request{Command: "sleep 30", Shell: bash(t), Yield: 100 * time.Millisecond})
	if err != nil || res.Job == nil {
		t.Fatalf("res = %+v, %v", res, err)
	}
	start := time.Now()
	res.Job.Stop()
	<-res.Job.Done()
	if final, _ := res.Job.Result(); !final.Cancelled || time.Since(start) > 5*time.Second {
		t.Fatalf("stop = %+v", final)
	}

	res, err = Run(context.Background(), Request{Command: "sleep 30", Shell: bash(t), Yield: 100 * time.Millisecond, Timeout: 600 * time.Millisecond})
	if err != nil || res.Job == nil {
		t.Fatalf("res = %+v, %v", res, err)
	}
	select {
	case <-res.Job.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("timeout did not fire after detaching")
	}
	if final, _ := res.Job.Result(); !final.TimedOut {
		t.Fatalf("timeout = %+v", final)
	}
}

func TestCompleteUTF8HoldsBackPartialRune(t *testing.T) {
	b := []byte("ab你")
	if n := completeUTF8(b[:len(b)-1]); n != 2 {
		t.Fatalf("partial rune kept: %d", n)
	}
	if n := completeUTF8(b); n != len(b) {
		t.Fatalf("full rune cut: %d", n)
	}
}

func TestSnapshotOffsetAndCap(t *testing.T) {
	c := collector{max: 4}
	c.Write([]byte("oldAB"))
	c.Write([]byte("中")[:2])
	first, n, capped := c.snapshot()
	c.Write([]byte("中")[2:])
	rest, _, lost := c.since(n, true)
	if first != "AB" || rest != "中" || !capped || lost {
		t.Fatalf("%q %q %v %v", first, rest, capped, lost)
	}
}

func TestDeadlineBeforeYield(t *testing.T) {
	d := 100 * time.Millisecond
	res, err := Run(t.Context(), Request{Shell: bash(t), Command: "sleep 5", Timeout: d, Yield: d})
	if err != nil || !res.TimedOut || res.Job != nil {
		t.Fatal(res, err)
	}
}

func TestNativePowerShellStatus(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows only")
	}
	ps, err := DetectPowerShell()
	if err != nil {
		t.Skip(err)
	}
	res, err := Run(t.Context(), Request{Shell: &ps, Command: "cmd.exe /c exit 7"})
	if err != nil || res.ExitCode != 7 {
		t.Fatal(res, err)
	}
}

func TestLegacyChunkBoundary(t *testing.T) {
	old := legacyCodepage
	legacyCodepage = func() int { return 936 }
	defer func() { legacyCodepage = old }()
	var out strings.Builder
	c := collector{max: 100000, onLine: func(s string) { out.WriteString(s) }}
	encoded, _ := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("中文"))
	c.Write(append(bytes.Repeat([]byte("a"), 65536), encoded[:3]...))
	c.Write(append(encoded[3:], '\n'))
	if !strings.HasSuffix(out.String(), "中文\n") {
		t.Error("GBK split inside a character")
	}
}

func TestSpillLimit(t *testing.T) {
	c := collector{max: 1, spillPrefix: "gopi-test", total: maxSpillBytes}
	c.Write([]byte("ab"))
	if c.spill != nil || !c.capped {
		t.Fatal("log exceeded disk budget")
	}
}

func TestSetEnvDefault(t *testing.T) {
	got := setEnvDefault([]string{"PATH=x"}, "PYTHONUTF8", "1")
	if len(got) != 2 || got[1] != "PYTHONUTF8=1" {
		t.Fatalf("missing default: %v", got)
	}
	kept := setEnvDefault([]string{"pythonutf8=0"}, "PYTHONUTF8", "1")
	if len(kept) != 1 || kept[0] != "pythonutf8=0" {
		t.Fatalf("overrode explicit value: %v", kept)
	}
}

func TestRunWindowsUTF8EnvDefaults(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows only")
	}
	res, err := Run(t.Context(), Request{Command: `printf '%s|%s' "$PYTHONUTF8" "$PYTHONIOENCODING"`, Shell: bash(t)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != "1|utf-8" {
		t.Fatalf("got %q, want 1|utf-8", res.Output)
	}
}
