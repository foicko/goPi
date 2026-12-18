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
			b.WriteString("e")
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

func TestLinesTrailingNewlineMatters(t *testing.T) {
	parts := Lines("a\nb", "a\nb\n")
	if len(parts) != 3 || parts[1].Kind != Delete || parts[1].Lines[0] != "b" || parts[2].Lines[0] != "b\n" {
		t.Fatalf("parts = %+v", parts)
	}
}

func TestDisplayMatchesPiFormat(t *testing.T) {
	old := numbered(20)
	nw := replaceLine(replaceLine(old, 3, "THREE\n"), 15, "FIFTEEN\n")
	got, first := Display(old, nw, 4)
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
	got, _ = Display("1\n2\n3\n4\n", "X\n2\n3\nY\n", 1)
	if got != "-1 1\n+1 X\n 2 2\n 3 3\n-4 4\n+4 Y" {
		t.Fatalf("short gap: %q", got)
	}
}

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
	merged := Unified("f", old, replaceLine(replaceLine(old, 3, "X\n"), 10, "Y\n"), 4)
	if strings.Count(merged, "@@ -") != 1 || !strings.Contains(merged, "@@ -1,14 +1,14 @@") {
		t.Fatalf("merged:\n%s", merged)
	}
}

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

func BenchmarkLargeFileSmallEdit(b *testing.B) {
	old := strings.Repeat("some line of code here\n", 20000)
	nw := old[:len(old)/2] + "changed\n" + old[len(old)/2:]
	for b.Loop() {
		Display(old, nw, 4)
	}
}

func TestLargeReplacement(t *testing.T) {
	a, b := strings.Repeat("before\n", 3000), strings.Repeat("after\n", 3000)
	parts := Lines(a, b)
	if len(parts) != 2 || parts[0].Kind != Delete || parts[1].Kind != Insert || len(parts[0].Lines) != 3000 || len(parts[1].Lines) != 3000 {
		t.Fatal("incomplete replacement")
	}
}
