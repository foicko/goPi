package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopi/tools/env"
)

// grep / find / ls 和 glob 匹配的测试，按 pi 的 grep.ts / find.ts / ls.ts 的行为逐条检查，都跑在 env.Memory 上。

func TestMatchGlob(t *testing.T) {
	cases := []struct {
		pattern, name string
		fold, want    bool
	}{
		{"*.go", "main.go", false, true},
		{"*.go", ".hidden.go", false, true}, // * 也匹配以 . 开头的名字
		{"*.go", "dir/main.go", false, false},
		{"src/**/*.ts", "src/a.ts", false, true},
		{"src/**/*.ts", "src/x/y/a.ts", false, true},
		{"src/**/*.ts", "pkg/src/a.ts", false, false},
		{"**/src/*.ts", "pkg/src/a.ts", false, true},
		{"*.{ts,tsx}", "a.tsx", false, true},
		{"[ab]?.txt", "b1.txt", false, true},
		{"[!ab]?.txt", "a1.txt", false, false},
		{"README*", "readme.md", true, true},
		{"README*", "readme.md", false, false},
		{`a\*b`, "a*b", false, true},
		{"src/**/*", "src", false, false},
	}
	for _, c := range cases {
		if got := matchGlob(c.pattern, c.name, c.fold); got != c.want {
			t.Errorf("matchGlob(%q, %q, %v) = %v, want %v", c.pattern, c.name, c.fold, got, c.want)
		}
	}
}

func searchEnv() *env.Memory {
	return env.NewMemory("/work", map[string]string{
		"/work/.git/HEAD":         "ref",
		"/work/.gitignore":        "dist/\n*.log\n!keep.log\n",
		"/work/main.go":           "package main\n\nfunc main() {\n\tprintln(\"hello\")\n}\n",
		"/work/README.md":         "# Hello\nhello world\n",
		"/work/src/a.ts":          "export const a = 1\n",
		"/work/src/sub/b.ts":      "export const b = 2 // hello\n",
		"/work/src/.env":          "SECRET=1\n",
		"/work/dist/out.js":       "hello from dist\n",
		"/work/debug.log":         "hello log\n",
		"/work/keep.log":          "hello kept\n",
		"/work/node_modules/x.js": "hello dep\n",
		"/work/bin.dat":           "hello\x00binary",
	})
}

func TestLs(t *testing.T) {
	e := searchEnv()
	got := callText(t, NewLsTool(e), map[string]any{})
	// 按名字排序（不分大小写），目录带 /，包括以 . 开头的；ls 不看 .gitignore。
	want := ".git/\n.gitignore\nbin.dat\ndebug.log\ndist/\nkeep.log\nmain.go\nnode_modules/\nREADME.md\nsrc/"
	if got != want {
		t.Fatalf("ls =\n%s", got)
	}
	got = callText(t, NewLsTool(e), map[string]any{"path": "src", "limit": 1})
	if !strings.HasPrefix(got, ".env\n\n[1 entries limit reached. Use limit=2 for more]") {
		t.Fatalf("limited ls = %q", got)
	}
	_, err := call(t, NewLsTool(e), map[string]any{"path": "main.go"})
	wantErr(t, err, "Not a directory: /work/main.go")
	_, err = call(t, NewLsTool(e), map[string]any{"path": "nope"})
	wantErr(t, err, "Path not found: /work/nope")
}

func TestFind(t *testing.T) {
	e := searchEnv()
	find := NewFindTool(e)
	// 没有 / 的模式在任意深度匹配文件名；遵守 .gitignore（dist/、*.log，但 !keep.log），跳过 .git 和 node_modules。
	if got := callText(t, find, map[string]any{"pattern": "*.ts"}); got != "src/a.ts\nsrc/sub/b.ts" {
		t.Fatalf("*.ts = %q", got)
	}
	if got := callText(t, find, map[string]any{"pattern": "*.log"}); got != "keep.log" {
		t.Fatalf("*.log = %q", got)
	}
	// 有 / 的模式从搜索目录开始；./ 去掉；src/** 不包括 src 本身；目录带 /。
	if got := callText(t, find, map[string]any{"pattern": "./src/*.ts"}); got != "src/a.ts" {
		t.Fatalf("./src/*.ts = %q", got)
	}
	if got := callText(t, find, map[string]any{"pattern": "src/**"}); got != "src/.env\nsrc/a.ts\nsrc/sub/\nsrc/sub/b.ts" {
		t.Fatalf("src/** = %q", got)
	}
	// 全小写的模式不分大小写。
	if got := callText(t, find, map[string]any{"pattern": "readme*"}); got != "README.md" {
		t.Fatalf("readme* = %q", got)
	}
	// path 换搜索目录，结果相对它。
	if got := callText(t, find, map[string]any{"pattern": "*.ts", "path": "src/sub"}); got != "b.ts" {
		t.Fatalf("in src/sub = %q", got)
	}
	got := callText(t, find, map[string]any{"pattern": "*.ts", "limit": 1})
	if got != "src/a.ts\n\n[1 results limit reached. Use limit=2 for more, or refine pattern]" {
		t.Fatalf("limited = %q", got)
	}
	if got := callText(t, find, map[string]any{"pattern": "*.ts", "limit": 2}); strings.Contains(got, "limit reached") {
		t.Fatalf("exactly 2 results must not say the limit was reached: %q", got)
	}
	if got := callText(t, find, map[string]any{"pattern": "*.rs"}); got != "No files found matching pattern" {
		t.Fatalf("no match = %q", got)
	}
}

func TestGrep(t *testing.T) {
	e := searchEnv()
	grep := NewGrepTool(e)
	// 遵守 .gitignore，跳过二进制文件；匹配行是 "路径:行号: 内容"。
	got := callText(t, grep, map[string]any{"pattern": "hello"})
	// 遍历顺序是 env.ReadDir 的顺序（Memory 按字节排序，大写在前）。
	want := "README.md:2: hello world\nkeep.log:1: hello kept\nmain.go:4: \tprintln(\"hello\")\nnode_modules/x.js:1: hello dep\nsrc/sub/b.ts:1: export const b = 2 // hello"
	if got != want {
		t.Fatalf("grep hello =\n%s", got)
	}
	if got := callText(t, grep, map[string]any{"pattern": "HELLO", "ignoreCase": true, "glob": "*.md"}); got != "README.md:1: # Hello\nREADME.md:2: hello world" {
		t.Fatalf("ignoreCase + glob = %q", got)
	}
	if got := callText(t, grep, map[string]any{"pattern": "hello", "glob": "!node_modules"}); strings.Contains(got, "node_modules") {
		t.Fatalf("negated glob kept node_modules: %q", got)
	}
	if got := callText(t, grep, map[string]any{"pattern": "(", "literal": true}); got != "main.go:3: func main() {\nmain.go:4: \tprintln(\"hello\")" {
		t.Fatalf("literal = %q", got)
	}
	// 上下文行是 "路径-行号- 内容"。搜一个文件时路径只显示文件名。
	got = callText(t, grep, map[string]any{"pattern": "println", "path": "main.go", "context": 1})
	if got != "main.go-3- func main() {\nmain.go:4: \tprintln(\"hello\")\nmain.go-5- }" {
		t.Fatalf("context = %q", got)
	}
	// 到了上限：只有真的还有更多匹配时才提示。
	got = callText(t, grep, map[string]any{"pattern": "hello", "limit": 1})
	if got != "README.md:2: hello world\n\n[1 matches limit reached. Use limit=2 for more, or refine pattern]" {
		t.Fatalf("limit = %q", got)
	}
	if got := callText(t, grep, map[string]any{"pattern": "nomatch"}); got != "No matches found" {
		t.Fatalf("no match = %q", got)
	}
	_, err := call(t, grep, map[string]any{"pattern": "a(", "path": "."})
	wantErr(t, err, "regex parse error")
	_, err = call(t, grep, map[string]any{"pattern": "a", "path": "nope"})
	wantErr(t, err, "Path not found")
}

func TestGrepLongLinesAndTrailingContext(t *testing.T) {
	e := env.NewMemory("/work", map[string]string{
		"a.txt": "x1\nx2\ny\nx3\n" + strings.Repeat("z", 600) + "x\n",
	})
	grep := NewGrepTool(e)
	// 第 2 个匹配到了上限；它后文里的 x3 当作上下文显示，并证明结果被截掉了。
	got := callText(t, grep, map[string]any{"pattern": "x", "limit": 2, "context": 2})
	want := "a.txt:1: x1\na.txt:2: x2\na.txt-3- y\na.txt-4- x3\n\n[2 matches limit reached. Use limit=4 for more, or refine pattern]"
	if got != want {
		t.Fatalf("trailing context =\n%s", got)
	}
	got = callText(t, grep, map[string]any{"pattern": "zx"})
	if !strings.Contains(got, "... [truncated]") || !strings.Contains(got, "Some lines truncated to 500 chars. Use read tool to see full lines") {
		t.Fatalf("long line = %q", got)
	}
}

// 在真实的文件系统上（Windows 上是反斜杠路径）跑一遍：仓库根目录的 .gitignore 在子目录里搜索时也生效。
func TestSearchOnLocalFilesystem(t *testing.T) {
	root := t.TempDir()
	for path, content := range map[string]string{
		".git/HEAD":         "ref",
		".gitignore":        "build/\n",
		"pkg/a.go":          "package pkg // needle\n",
		"pkg/build/gen.go":  "package build // needle\n",
		"pkg/sub/b.go":      "package sub\n",
		"pkg/sub/notes.txt": "needle\n",
	} {
		p := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e, err := env.NewLocal(filepath.Join(root, "pkg"))
	if err != nil {
		t.Fatal(err)
	}
	if got := callText(t, NewFindTool(e), map[string]any{"pattern": "*.go"}); got != "a.go\nsub/b.go" {
		t.Fatalf("find = %q", got)
	}
	if got := callText(t, NewGrepTool(e), map[string]any{"pattern": "needle"}); got != "a.go:1: package pkg // needle\nsub/notes.txt:1: needle" {
		t.Fatalf("grep = %q", got)
	}
	if got := callText(t, NewLsTool(e), map[string]any{"path": "sub"}); got != "b.go\nnotes.txt" {
		t.Fatalf("ls = %q", got)
	}
}
