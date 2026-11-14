package diff

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

func numbered(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line%02d\n", i)
	}
	return b.String()
}

func replaceLine(text string, n int, with string) string {
	lines := SplitLines(text)
	lines[n-1] = with
	return strings.Join(lines, "")
}

// rebuild 用 parts 还原两份文本，验证 diff 正确。
// rebuild 用 parts 还原两份文本：Equal 和 Delete 拼出旧文本，Equal 和 Insert 拼出新文本。
func rebuild(parts []Part) (a, b string) {
	var sa, sb strings.Builder
	for _, p := range parts {
		for _, l := range p.Lines {
			if p.Kind != Insert {
				sa.WriteString(l)
			}
			if p.Kind != Delete {
				sb.WriteString(l)
			}
		}
	}
	return sa.String(), sb.String()
}

// lcs 用动态规划求最长公共子序列的长度（O(nm)，只适合小输入），作为"最短编辑"的标准答案：
// 最短编辑脚本保留的行数一定等于 LCS 的长度。
func lcs(a, b []string) int {
	dp := make([][]int, len(a)+1)
	for i := range dp {
		dp[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	return dp[0][0]
}

// 随机测试（property-based testing 的简化版）：生成 2000 对随机文本，检查三条性质——
// 能还原两份文本、删除总在插入之前、保留的行数等于 LCS（即编辑次数最少）。
// 随机种子固定为 1，失败时可以复现。
func TestLinesIsCorrectAndMinimal(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	alphabet := []string{"a\n", "b\n", "c\n", "d\n", "e"}
	gen := func() string {
		var b strings.Builder
		for i, n := 0, r.Intn(12); i < n; i++ {
			l := alphabet[r.Intn(len(alphabet)-1)]
			b.WriteString(l)
		}
		if r.Intn(3) == 0 {
			b.WriteString("e") // 偶尔让最后一行没有换行
		}
		return b.String()
	}
	for i := 0; i < 2000; i++ {
		a, b := gen(), gen()
		parts := Lines(a, b)
		ra, rb := rebuild(parts)
		if ra != a || rb != b {
			t.Fatalf("rebuild mismatch for %q -> %q: %+v", a, b, parts)
		}
		equal := 0
		for j, p := range parts {
			if p.Kind == Equal {
				equal += len(p.Lines)
			}
			if j > 0 && p.Kind == Delete && parts[j-1].Kind == Insert {
				t.Fatalf("insert before delete in %+v", parts)
			}
		}
		if want := lcs(SplitLines(a), SplitLines(b)); equal != want {
			t.Fatalf("not minimal for %q -> %q: %d equal lines, LCS %d", a, b, equal, want)
		}
	}
}

// "b" 和 "b\n" 是不同的行：文件末尾加不加换行也是一处改动，和 jsdiff 一致。
func TestLinesTrailingNewlineMatters(t *testing.T) {
	parts := Lines("a\nb", "a\nb\n")
	if len(parts) != 3 || parts[1].Kind != Delete || parts[1].Lines[0] != "b" || parts[2].Lines[0] != "b\n" {
		t.Fatalf("parts = %+v", parts)
	}
}

// 展示格式逐字节对照 pi 的 generateDiffString：行号宽度、上下文行数、"..." 的位置。
func TestDisplayMatchesPiFormat(t *testing.T) {
	old := numbered(20)
	nw := replaceLine(replaceLine(old, 3, "THREE\n"), 15, "FIFTEEN\n")
	got, first := Display(old, nw, 4)
	// 宽度：max(21, 21) 行 → 2 位。第 3 行前面只有 2 行上下文；两处改动之间 11 行 > 8，中间省略；
	// 第 15 行后保留 4 行，剩下的省略。
	want := strings.Join([]string{
		"  1 line01",
		"  2 line02",
		"- 3 line03",
		"+ 3 THREE",
		"  4 line04",
		"  5 line05",
		"  6 line06",
		"  7 line07",
		"    ...",
		" 11 line11",
		" 12 line12",
		" 13 line13",
		" 14 line14",
		"-15 line15",
		"+15 FIFTEEN",
		" 16 line16",
		" 17 line17",
		" 18 line18",
		" 19 line19",
		"    ...",
	}, "\n")
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if first != 3 {
		t.Fatalf("firstChangedLine = %d", first)
	}
}

func TestDisplayInsertOnlyAndNoChange(t *testing.T) {
	got, first := Display("a\nb\n", "a\nx\ny\nb\n", 4)
	want := " 1 a\n+2 x\n+3 y\n 2 b"
	if got != want || first != 2 {
		t.Fatalf("got %q first=%d", got, first)
	}
	got, first = Display("same\n", "same\n", 4)
	if got != "" || first != 0 {
		t.Fatalf("no change: %q %d", got, first)
	}
	// 中间的上下文不超过 2*context 时全部显示。
	got, _ = Display("1\n2\n3\n4\n", "X\n2\n3\nY\n", 1)
	if got != "-1 1\n+1 X\n 2 2\n 3 3\n-4 4\n+4 Y" {
		t.Fatalf("short gap: %q", got)
	}
}

// 标准 unified patch 的格式，以及相邻改动合并成一个 hunk 的规则。
func TestUnified(t *testing.T) {
	old := numbered(20)
	nw := replaceLine(replaceLine(old, 3, "THREE\n"), 15, "FIFTEEN\n")
	got := Unified("f.txt", old, nw, 4)
	want := "--- f.txt\n+++ f.txt\n" +
		"@@ -1,7 +1,7 @@\n line01\n line02\n-line03\n+THREE\n line04\n line05\n line06\n line07\n" +
		"@@ -11,9 +11,9 @@\n line11\n line12\n line13\n line14\n-line15\n+FIFTEEN\n line16\n line17\n line18\n line19\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	// 间隔 ≤ 2*context 时合并成一个 hunk。
	merged := Unified("f", old, replaceLine(replaceLine(old, 3, "X\n"), 10, "Y\n"), 4)
	if strings.Count(merged, "@@ -") != 1 || !strings.Contains(merged, "@@ -1,14 +1,14 @@") {
		t.Fatalf("merged:\n%s", merged)
	}
}

// 边界情况：新建文件（-0,0）、文件末尾没有换行、没有改动、删除全部内容（+0,0）。
func TestUnifiedEdgeCases(t *testing.T) {
	if got := Unified("new.txt", "", "a\nb\n", 4); got != "--- new.txt\n+++ new.txt\n@@ -0,0 +1,2 @@\n+a\n+b\n" {
		t.Fatalf("create: %q", got)
	}
	if got := Unified("x", "a\nb", "a\nc", 4); got != "--- x\n+++ x\n@@ -1,2 +1,2 @@\n a\n-b\n\\ No newline at end of file\n+c\n\\ No newline at end of file\n" {
		t.Fatalf("no newline: %q", got)
	}
	if got := Unified("x", "a\n", "a\n", 4); got != "--- x\n+++ x\n" {
		t.Fatalf("no change: %q", got)
	}
	if got := Unified("x", "a\nb\n", "", 4); got != "--- x\n+++ x\n@@ -1,2 +0,0 @@\n-a\n-b\n" {
		t.Fatalf("delete all: %q", got)
	}
}

// 基准测试：2 万行的文件改一行。运行 go test ./tools/diff -bench .；
// b.Loop()（Go 1.24+）自动决定循环次数，并保证循环体不会被编译器优化掉。
func BenchmarkLargeFileSmallEdit(b *testing.B) {
	old := strings.Repeat("some line of code here\n", 20000)
	nw := old[:len(old)/2] + "changed\n" + old[len(old)/2:]
	for b.Loop() {
		Display(old, nw, 4)
	}
}
