package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"strings"
	"sync"
	"testing"
	"time"

	"gopi/agent"
	"gopi/ai"
	"gopi/tools/env"
	"gopi/tools/shell"
)

// 这些测试按 pi 的行为逐条检查四个工具，全部跑在 env.Memory 上（只有最后一个用真实的 shell）。

// call 像 agent 循环那样调用工具：先 PrepareArguments，再按 schema 校验，再 Execute。
func call(t *testing.T, tool *agent.Tool, args any) (agent.ToolResult, error) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	if tool.PrepareArguments != nil {
		raw = tool.PrepareArguments(raw)
	}
	validated, err := ai.ValidateToolArguments(tool.Tool, ai.ToolCall{Name: tool.Name, Arguments: raw})
	if err != nil {
		return agent.ToolResult{}, err
	}
	return tool.Execute(context.Background(), "call_1", validated, func(agent.ToolResult) {})
}

func textOf(r agent.ToolResult) string {
	var b strings.Builder
	for _, c := range r.Content {
		if t, ok := c.(ai.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

func callText(t *testing.T, tool *agent.Tool, args any) string {
	t.Helper()
	r, err := call(t, tool, args)
	return mustText(t, r, err)
}

func mustText(t *testing.T, r agent.ToolResult, err error) string {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return textOf(r)
}

func wantErr(t *testing.T, err error, substr string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), substr) {
		t.Errorf("error = %v, want one containing %q", err, substr)
	}
}

// --- truncate ---

func TestTruncateHead(t *testing.T) {
	r := TruncateHead("a\nb\nc\n", TruncationOptions{})
	if r.Truncated || r.TotalLines != 3 || r.Content != "a\nb\nc\n" {
		t.Errorf("no truncation expected: %+v", r)
	}

	r = TruncateHead("1\n2\n3\n4\n5", TruncationOptions{MaxLines: 2})
	if !r.Truncated || r.TruncatedBy != TruncatedByLines || r.Content != "1\n2" || r.OutputLines != 2 || r.TotalLines != 5 {
		t.Errorf("by lines: %+v", r)
	}

	r = TruncateHead("aaaa\nbbbb\ncccc", TruncationOptions{MaxBytes: 9})
	if r.TruncatedBy != TruncatedByBytes || r.Content != "aaaa\nbbbb" {
		t.Errorf("by bytes: %+v", r)
	}

	r = TruncateHead("toolongline\nx", TruncationOptions{MaxBytes: 5})
	if !r.FirstLineExceedsLimit || r.Content != "" {
		t.Errorf("first line exceeds: %+v", r)
	}
}

func TestTruncateTail(t *testing.T) {
	r := TruncateTail("1\n2\n3\n4\n5", TruncationOptions{MaxLines: 2})
	if r.Content != "4\n5" || r.TruncatedBy != TruncatedByLines {
		t.Errorf("by lines: %+v", r)
	}
	// 最后一行超过上限：只保留它的结尾，并且不切开多字节字符（"中" 是 3 个字节）。
	r = TruncateTail("x\n中中中中", TruncationOptions{MaxBytes: 7})
	if !r.LastLinePartial || r.Content != "中中" {
		t.Errorf("partial last line: %+v", r)
	}
}

func TestFormatSize(t *testing.T) {
	for in, want := range map[int]string{512: "512B", 1536: "1.5KB", 50 * 1024: "50.0KB", 3 * 1024 * 1024: "3.0MB"} {
		if got := FormatSize(in); got != want {
			t.Errorf("FormatSize(%d) = %q, want %q", in, got, want)
		}
	}
}

// --- read ---

func TestRead(t *testing.T) {
	e := env.NewMemory("/work", map[string]string{"a.txt": "one\ntwo\nthree\nfour\n"})
	read := NewReadTool(e)

	if got := callText(t, read, map[string]any{"path": "a.txt"}); got != "one\ntwo\nthree\nfour\n" {
		t.Errorf("full read = %q", got)
	}
	// @ 前缀会被去掉；limit 只读一部分时提示还剩几行。文件有 5 "行"（结尾换行后面算一个空行，和 pi 相同）。
	got := callText(t, read, map[string]any{"path": "@a.txt", "offset": 2, "limit": 2})
	if got != "two\nthree\n\n[2 more lines in file. Use offset=4 to continue.]" {
		t.Errorf("offset/limit = %q", got)
	}
	_, err := call(t, read, map[string]any{"path": "a.txt", "offset": 10})
	wantErr(t, err, "Offset 10 is beyond end of file (5 lines total)")
	_, err = call(t, read, map[string]any{"path": "missing.txt"})
	wantErr(t, err, "ENOENT")
}

func TestReadTruncated(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 2500; i++ {
		b.WriteString("line\n")
	}
	e := env.NewMemory("/work", map[string]string{"big.txt": b.String()})
	r, err := call(t, NewReadTool(e), map[string]any{"path": "big.txt"})
	got := mustText(t, r, err)
	if !strings.HasSuffix(got, "[Showing lines 1-2000 of 2501. Use offset=2001 to continue.]") {
		t.Errorf("hint = %q", got[len(got)-80:])
	}
	if d, ok := r.Details.(ReadDetails); !ok || d.Truncation == nil || !d.Truncation.Truncated {
		t.Errorf("details = %#v", r.Details)
	}
}

func TestReadLongLine(t *testing.T) {
	e := env.NewMemory("/work", map[string]string{"min.js": strings.Repeat("x", 60*1024)})
	got := callText(t, NewReadTool(e), map[string]any{"path": "min.js"})
	if got != "[Line 1 is 60.0KB, exceeds 50.0KB limit. Use bash: sed -n '1p' min.js | head -c 51200]" {
		t.Errorf("got %q", got)
	}
}

func pngOf(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	// 伪随机的像素，PNG 压缩不了多少，才能测到"大小超限"。
	x := uint32(1)
	for i := range img.Pix {
		x = x*1664525 + 1013904223
		img.Pix[i] = byte(x >> 24)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestReadImage(t *testing.T) {
	e := env.NewMemory("/work", map[string]string{"shot.png": pngOf(t, 4, 3), "broken.png": "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"})
	r, err := call(t, NewReadTool(e), map[string]any{"path": "shot.png"})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Content) != 2 || textOf(r) != "Read image file [image/png]" {
		t.Fatalf("content = %#v", r.Content)
	}
	if img, ok := r.Content[1].(ai.ImageContent); !ok || img.MimeType != "image/png" || img.Data == "" {
		t.Errorf("image block = %#v", r.Content[1])
	}
	// 解码不了的图片：只有说明，没有图片块（pi 的 processImage 失败时也是这样）。
	r, err = call(t, NewReadTool(e), map[string]any{"path": "broken.png"})
	if err != nil || len(r.Content) != 1 || !strings.Contains(textOf(r), "[Image omitted:") {
		t.Fatalf("broken image = %#v, %v", r.Content, err)
	}
	// 当前模型不能看图：照样读，加一句说明。
	textOnly := func() ai.Model { return ai.Model{Input: []string{"text"}} }
	r, err = call(t, NewReadToolWith(e, ReadOptions{Model: textOnly}), map[string]any{"path": "shot.png"})
	if err != nil || !strings.HasSuffix(textOf(r), "[Current model does not support images. The image will be omitted from this request.]") {
		t.Fatalf("non-vision note missing: %q, %v", textOf(r), err)
	}
}

// 超过 2000 像素的图缩到 2000 以内，提示里说明原图大小和坐标比例。
func TestProcessImageResizes(t *testing.T) {
	p := ProcessImage([]byte(pngOf(t, 3000, 1500)), "image/png", ImageResizeOptions{})
	if !p.OK || len(p.Hints) != 1 || p.Hints[0] != "[Image: original 3000x1500, displayed at 2000x1000. Multiply coordinates by 1.50 to map to original image.]" {
		t.Fatalf("processed = ok %v hints %v", p.OK, p.Hints)
	}
	// 大小超限时继续缩小，直到放得下。
	small, ok := ResizeImage([]byte(pngOf(t, 300, 300)), "image/png", ImageResizeOptions{MaxBytes: 4000})
	if !ok || small.Width >= 300 || len(small.Data) >= 4000 {
		t.Fatalf("resized = %dx%d, %d bytes, ok %v", small.Width, small.Height, len(small.Data), ok)
	}
	if p := ProcessImage([]byte("BM...."), "image/bmp", ImageResizeOptions{}); p.OK || !strings.Contains(p.Message, "supported inline image format") {
		t.Fatalf("bmp = %+v", p)
	}
}

// --- write ---

func TestWrite(t *testing.T) {
	e := env.NewMemory("/work", nil)
	got := callText(t, NewWriteTool(e), map[string]any{"path": "deep/dir/new.go", "content": "package x\n"})
	if got != "Successfully wrote to deep/dir/new.go" {
		t.Errorf("result = %q", got)
	}
	if c, ok := e.File("deep/dir/new.go"); !ok || c != "package x\n" {
		t.Errorf("file = %q, %v", c, ok)
	}
}

// --- edit ---

func edit(t *testing.T, e *env.Memory, args map[string]any) (agent.ToolResult, error) {
	t.Helper()
	return call(t, NewEditTool(e), args)
}

func one(old, new string) []map[string]any {
	return []map[string]any{{"oldText": old, "newText": new}}
}

func TestEditBasic(t *testing.T) {
	e := env.NewMemory("/work", map[string]string{"m.go": "a := 1\nb := 2\nc := 3\n"})
	r, err := edit(t, e, map[string]any{"path": "m.go", "edits": []map[string]any{
		{"oldText": "a := 1", "newText": "a := 10"},
		{"oldText": "c := 3", "newText": "c := 30"},
	}})
	if got := mustText(t, r, err); got != "Successfully replaced 2 block(s) in m.go." {
		t.Errorf("result = %q", got)
	}
	if c, _ := e.File("m.go"); c != "a := 10\nb := 2\nc := 30\n" {
		t.Errorf("file = %q", c)
	}
	d := r.Details.(EditDetails)
	if d.FirstChangedLine != 1 || !strings.Contains(d.Diff, "-1 a := 1") || !strings.HasPrefix(d.Patch, "--- m.go\n+++ m.go\n") {
		t.Errorf("details = %+v", d)
	}
}

func TestEditErrors(t *testing.T) {
	e := env.NewMemory("/work", map[string]string{"m.go": "x\nx\ny\n"})
	cases := []struct {
		edits any
		want  string
	}{
		{one("zzz", "q"), "Could not find the exact text in m.go."},
		{one("x", "q"), "Found 2 occurrences of the text in m.go."},
		{one("", "q"), "oldText must not be empty in m.go."},
		{one("y", "y"), "No changes made to m.go."},
		{[]map[string]any{{"oldText": "x\ny", "newText": "1"}, {"oldText": "y\n", "newText": "2"}}, "edits[0] and edits[1] overlap in m.go."},
		{[]map[string]any{}, "edits must contain at least one replacement"},
	}
	for _, c := range cases {
		_, err := edit(t, e, map[string]any{"path": "m.go", "edits": c.edits})
		wantErr(t, err, c.want)
	}
	_, err := edit(t, e, map[string]any{"path": "nope.go", "edits": one("a", "b")})
	wantErr(t, err, "Could not edit file: nope.go. Error code: ENOENT.")
}

func TestEditKeepsCRLFAndBOM(t *testing.T) {
	e := env.NewMemory("/work", map[string]string{"w.txt": utf8BOM + "first\r\nsecond\r\nthird\r\n"})
	_, err := edit(t, e, map[string]any{"path": "w.txt", "edits": one("second\nthird", "2\n3")})
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := e.File("w.txt"); c != utf8BOM+"first\r\n2\r\n3\r\n" {
		t.Errorf("file = %q", c)
	}
}

func TestEditFuzzyOnlyTouchesEditedLines(t *testing.T) {
	// 文件用的是弯引号，并且有行尾空格；模型写的是直引号、没有行尾空格。
	// 宽松匹配能找到它，而且没被编辑的第一行（也有行尾空格）原样保留。
	e := env.NewMemory("/work", map[string]string{"q.txt": "keep me  \nsay “hi”  \nend\n"})
	_, err := edit(t, e, map[string]any{"path": "q.txt", "edits": one(`say "hi"`, `say "bye"`)})
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := e.File("q.txt"); c != "keep me  \nsay \"bye\"\nend\n" {
		t.Errorf("file = %q", c)
	}
}

func TestPrepareEditArguments(t *testing.T) {
	cases := map[string]string{
		// 旧版顶层参数
		`{"path":"a","oldText":"x","newText":"y"}`: `{"edits":[{"newText":"y","oldText":"x"}],"path":"a"}`,
		// edits 写成了 JSON 字符串
		`{"path":"a","edits":"[{\"oldText\":\"x\",\"newText\":\"y\"}]"}`: `{"edits":[{"newText":"y","oldText":"x"}],"path":"a"}`,
		// edits 是单个对象
		`{"path":"a","edits":{"oldText":"x","newText":"y"}}`: `{"edits":[{"newText":"y","oldText":"x"}],"path":"a"}`,
	}
	for in, want := range cases {
		if got := string(prepareEditArguments(json.RawMessage(in))); got != want {
			t.Errorf("prepare(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestConcurrentEditsToSameFileAreQueued(t *testing.T) {
	e := env.NewMemory("/work", map[string]string{"n.txt": "a\nb\nc\nd\n"})
	tool := NewEditTool(e)
	var wg sync.WaitGroup
	for _, line := range []string{"a", "b", "c", "d"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := call(t, tool, map[string]any{"path": "n.txt", "edits": one(line+"\n", strings.ToUpper(line)+"\n")}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if c, _ := e.File("n.txt"); c != "A\nB\nC\nD\n" {
		t.Errorf("file = %q (an edit was lost)", c)
	}
}

// --- bash ---

var testBash = shell.Shell{Kind: shell.Bash, Path: "bash"}

func bashEnv(fn func(ctx context.Context, req shell.Request) (shell.Result, error)) *env.Memory {
	e := env.NewMemory("/work", nil)
	e.MkdirAll("/work")
	e.ExecFunc = fn
	return e
}

func TestBashResults(t *testing.T) {
	cases := []struct {
		res     shell.Result
		want    string
		isError bool
	}{
		{shell.Result{Output: "hello\n", ExitCode: 0}, "hello\n", false},
		{shell.Result{Output: "", ExitCode: 0}, "(no output)", false},
		{shell.Result{Output: "boom\n", ExitCode: 2}, "boom\n\n\nCommand exited with code 2", true},
	}
	for _, c := range cases {
		e := bashEnv(func(context.Context, shell.Request) (shell.Result, error) { return c.res, nil })
		r, err := call(t, NewShellTool(e, testBash), map[string]any{"command": "x"})
		if got := mustText(t, r, err); got != c.want || r.IsError != c.isError {
			t.Errorf("result = %q (isError %v), want %q (%v)", got, r.IsError, c.want, c.isError)
		}
	}
}

func TestBashAbortAndTimeout(t *testing.T) {
	e := bashEnv(func(context.Context, shell.Request) (shell.Result, error) {
		return shell.Result{Output: "partial\n", Cancelled: true, ExitCode: -1}, nil
	})
	_, err := call(t, NewShellTool(e, testBash), map[string]any{"command": "sleep 100"})
	wantErr(t, err, "partial\n\n\nCommand aborted")

	var gotTimeout time.Duration
	e = bashEnv(func(_ context.Context, req shell.Request) (shell.Result, error) {
		gotTimeout = req.Timeout
		return shell.Result{TimedOut: true, ExitCode: -1}, nil
	})
	_, err = call(t, NewShellTool(e, testBash), map[string]any{"command": "sleep 100", "timeout": 1.5})
	wantErr(t, err, "Command timed out after 1.5 seconds")
	if gotTimeout != 1500*time.Millisecond {
		t.Errorf("timeout passed to shell = %v", gotTimeout)
	}

	_, err = call(t, NewShellTool(e, testBash), map[string]any{"command": "x", "timeout": -1})
	wantErr(t, err, "Invalid timeout")
}

func TestBashTruncatesAndSavesFullOutput(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 3000; i++ {
		b.WriteString("row\n")
	}
	full := b.String()
	e := bashEnv(func(context.Context, shell.Request) (shell.Result, error) { return shell.Result{Output: full}, nil })
	r, err := call(t, NewShellTool(e, testBash), map[string]any{"command": "seq"})
	got := mustText(t, r, err)
	d, ok := r.Details.(*BashDetails)
	if !ok || d.FullOutputPath == "" {
		t.Fatalf("details = %#v", r.Details)
	}
	if !strings.HasSuffix(got, "[Showing lines 1001-3000 of 3000. Full output: "+d.FullOutputPath+"]") {
		t.Errorf("hint = %q", got[len(got)-120:])
	}
	if saved, _ := e.File(d.FullOutputPath); saved != full {
		t.Errorf("saved output has %d bytes, want %d", len(saved), len(full))
	}
}

func TestBashStreamsThrottledUpdates(t *testing.T) {
	e := bashEnv(func(_ context.Context, req shell.Request) (shell.Result, error) {
		for i := 0; i < 50; i++ { // 50 行几乎同时到达：不应该产生 50 个更新
			req.OnOutput("tick\n")
		}
		return shell.Result{Output: strings.Repeat("tick\n", 50)}, nil
	})
	tool := NewShellTool(e, testBash)
	var mu sync.Mutex
	var updates []string
	_, err := tool.Execute(context.Background(), "c", json.RawMessage(`{"command":"x"}`), func(p agent.ToolResult) {
		mu.Lock()
		updates = append(updates, textOf(p))
		mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(updates) < 2 || len(updates) > 5 {
		t.Errorf("got %d updates, want a handful: %q", len(updates), updates)
	}
	if updates[0] != "" || updates[len(updates)-1] != strings.Repeat("tick\n", 50) {
		t.Errorf("first update %q, last update has %d bytes", updates[0], len(updates[len(updates)-1]))
	}
}

func TestBashRealShell(t *testing.T) {
	sh, err := shell.Default()
	if err != nil {
		t.Skip("no shell available:", err)
	}
	e, err := env.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cmd := "echo hello"
	r, err := NewShellTool(e, sh).Execute(context.Background(), "c", json.RawMessage(`{"command":"`+cmd+`"}`), nil)
	if got := mustText(t, r, err); strings.TrimSpace(got) != "hello" {
		t.Errorf("output = %q", got)
	}
}

func TestNormalizeWindowsShellPath(t *testing.T) {
	cases := map[string]string{
		"/c/Users/me":      `C:\Users\me`,
		"/mnt/d/src":       `D:\src`,
		"/c":               `C:\`,
		"/work/a.txt":      "/work/a.txt",
		"//server/share":   "//server/share",
		`C:\already\ok`:    `C:\already\ok`,
		"relative/path.go": "relative/path.go",
	}
	for in, want := range cases {
		if got := normalizeWindowsShellPath(in); got != want {
			t.Errorf("normalizeWindowsShellPath(%q) = %q, want %q", in, got, want)
		}
	}
}
