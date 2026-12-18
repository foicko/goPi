package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/image/bmp"

	"gopi/agent"
	"gopi/ai"
	"gopi/tools/env"
	"gopi/tools/shell"
)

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
	r, err = call(t, NewReadTool(e), map[string]any{"path": "broken.png"})
	if err != nil || len(r.Content) != 1 || !strings.Contains(textOf(r), "[Image omitted:") {
		t.Fatalf("broken image = %#v, %v", r.Content, err)
	}
	textOnly := func() ai.Model { return ai.Model{Input: []string{"text"}} }
	r, err = call(t, NewReadToolWith(e, ReadOptions{Model: textOnly}), map[string]any{"path": "shot.png"})
	if err != nil || !strings.HasSuffix(textOf(r), "[Current model does not support images. The image will be omitted from this request.]") {
		t.Fatalf("non-vision note missing: %q, %v", textOf(r), err)
	}
}

func TestProcessImageResizes(t *testing.T) {
	p := ProcessImage([]byte(pngOf(t, 3000, 1500)), "image/png", ImageResizeOptions{})
	if !p.OK || len(p.Hints) != 1 || p.Hints[0] != "[Image: original 3000x1500, displayed at 2000x1000. Multiply coordinates by 1.50 to map to original image.]" {
		t.Fatalf("processed = ok %v hints %v", p.OK, p.Hints)
	}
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
	e := env.NewMemory("/work", map[string]string{"q.txt": "keep me  \nsay “hi”  \nend\n"})
	_, err := edit(t, e, map[string]any{"path": "q.txt", "edits": one(`say "hi"`, `say "bye"`)})
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := e.File("q.txt"); c != "keep me  \nsay \"bye\"  \nend\n" {
		t.Errorf("file = %q", c)
	}
}

func TestPrepareEditArguments(t *testing.T) {
	cases := map[string]string{
		`{"path":"a","oldText":"x","newText":"y"}`:                       `{"edits":[{"newText":"y","oldText":"x"}],"path":"a"}`,
		`{"path":"a","edits":"[{\"oldText\":\"x\",\"newText\":\"y\"}]"}`: `{"edits":[{"newText":"y","oldText":"x"}],"path":"a"}`,
		`{"path":"a","edits":{"oldText":"x","newText":"y"}}`:             `{"edits":[{"newText":"y","oldText":"x"}],"path":"a"}`,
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
		for i := 0; i < 50; i++ {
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

func TestEditFuzzyPreservesUnmatchedBytes(t *testing.T) {
	original := utf8BOM + "ＡＢＣ ① ㎏ e\u0301 “old” ㎏  \r\nkeep  \nlast “line”\n"
	e := env.NewMemory("/work", map[string]string{"x": original})
	_, err := edit(t, e, map[string]any{"path": "x", "edits": []Edit{
		{OldText: `"old"`, NewText: "new"}, {OldText: "①", NewText: "②"}, {OldText: `"line"`, NewText: "tail"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := utf8BOM + "ＡＢＣ ② ㎏ e\u0301 new ㎏  \r\nkeep  \nlast tail\n"
	if got, _ := e.File("x"); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestEditRejectsAmbiguousMatches(t *testing.T) {
	for _, tc := range []struct{ text, old string }{
		{"aaa", "aa"},
		{"ＡＡＡ", "AA"},
		{"e\u0301 e\u0301", "e"},
		{"   ", "  "},
	} {
		e := env.NewMemory("/work", map[string]string{"x": tc.text})
		_, err := edit(t, e, map[string]any{"path": "x", "edits": one(tc.old, "X")})
		if got, _ := e.File("x"); err == nil || got != tc.text {
			t.Errorf("ambiguous %q in %q: got %q, err=%v", tc.old, tc.text, got, err)
		}
	}
}

func TestEditRejectsPartialUnicodeExpansion(t *testing.T) {
	e := env.NewMemory("/work", map[string]string{"x": "5㎏"})
	if _, err := edit(t, e, map[string]any{"path": "x", "edits": one("k", "X")}); err == nil {
		t.Fatal("accepted half of a normalized character")
	}
	if got, _ := e.File("x"); got != "5㎏" {
		t.Fatal(got)
	}
}

type cancelOnWrite struct {
	*env.Memory
	cancel context.CancelFunc
}

func (e cancelOnWrite) WriteFile(ctx context.Context, path string, data []byte) error {
	err := e.Memory.WriteFile(ctx, path, data)
	e.cancel()
	return err
}

func TestMutationCancellationBoundary(t *testing.T) {
	for _, name := range []string{"write", "edit"} {
		for _, before := range []bool{true, false} {
			ctx, cancel := context.WithCancel(context.Background())
			e := cancelOnWrite{env.NewMemory("/work", map[string]string{"x": "before"}), cancel}
			tool := NewWriteTool(e)
			args := map[string]any{"path": "x", "content": "after"}
			if name == "edit" {
				tool = NewEditTool(e)
				args = map[string]any{"path": "x", "edits": one("before", "after")}
			}
			if before {
				cancel()
			}
			raw, _ := json.Marshal(args)
			_, err := tool.Execute(ctx, "test", raw, nil)
			cancel()
			got, _ := e.File("x")
			if before && (err == nil || got != "before") || !before && (err != nil || got != "after") {
				t.Errorf("%s cancelled before=%v: file=%q err=%v", name, before, got, err)
			}
		}
	}
}

func TestFuzzyMultilineBoundaryKeepsPrefixAndSuffix(t *testing.T) {
	e := env.NewMemory("/work", map[string]string{"x": "first  \r\n“second”  \r\n"})
	_, err := edit(t, e, map[string]any{"path": "x", "edits": one("\n\"second\"", "\nthird")})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := e.File("x"); got != "first  \r\nthird  \r\n" {
		t.Fatalf("unexpected text %q", got)
	}
}

func TestBoundedSearch(t *testing.T) {
	e, err := env.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	huge := 1e9
	if _, err := executeGrep(t.Context(), e, grepParams{Pattern: "foo", Context: &huge}); err == nil {
		t.Fatal("accepted excessive context")
	}
	pattern := strings.Repeat("{x,y}", 30)
	if _, err := executeFind(t.Context(), e, pattern, "", nil); err == nil {
		t.Fatal("accepted excessive brace expansion")
	}
	if got := expandBraces("{x,y}{a,b}"); len(got) != 4 {
		t.Fatal(got)
	}
}
func TestSaveCancelledOutput(t *testing.T) {
	e := env.NewMemory("/work", nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	output := strings.Repeat("x", DefaultMaxBytes+1)
	_, d := formatShellOutput(ctx, e, shellToolConfig{}, shell.Result{Cancelled: true, Output: output}, "")
	data, err := e.ReadFile(t.Context(), d.FullOutputPath)
	if err != nil || string(data) != output {
		t.Fatal(err, d.FullOutputPath)
	}
}

func TestReadBitmapConvertsToPNG(t *testing.T) {
	var b bytes.Buffer
	if err := bmp.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	e := env.NewMemory("/work", map[string]string{"shot.bmp": b.String()})
	r, err := call(t, NewReadTool(e), map[string]any{"path": "shot.bmp"})
	if err != nil || len(r.Content) != 2 {
		t.Fatal(err, r)
	}
	if img, ok := r.Content[1].(ai.ImageContent); !ok || img.MimeType != "image/png" || img.Data == "" {
		t.Fatal(r)
	}
}

func TestWorkspaceApprovalPaths(t *testing.T) {
	for _, tool := range []*agent.Tool{NewEditTool(nil), NewWriteTool(nil)} {
		if tool.ExecutionMode != agent.ToolExecutionSequential {
			t.Fatal("file operations must recheck approval after earlier commands")
		}
	}
	root := t.TempDir()
	t.Chdir(root)
	inside := func(path string) bool {
		args, _ := json.Marshal(map[string]string{"path": path})
		return EditsInsideWorkspace(".", args)
	}
	if !inside(filepath.Join(root, "new.txt")) || inside("../outside") || inside(".git/config") {
		t.Fatal("workspace mismatch")
	}
	if runtime.GOOS == "windows" {
		for _, p := range []string{".git./config", ".git /hooks/x", ".git:stream"} {
			if inside(p) {
				t.Error(p)
			}
		}
	}
}

func TestReadAndGrepLimits(t *testing.T) {
	e := env.NewMemory("/work", map[string]string{"huge": strings.Repeat("x", maxGrepLine+1) + "\nneedle\n", "binary": "abc\x00def"})
	got := callText(t, NewGrepTool(e), map[string]any{"pattern": "needle"})
	if !strings.Contains(got, "huge:2: needle") || !strings.Contains(got, "skipped") {
		t.Fatal(got)
	}
	_, err := call(t, NewReadTool(e), map[string]any{"path": "binary"})
	wantErr(t, err, "binary")
	if validImageSize(image.Config{Width: 10000, Height: 10000}) || validImageSize(image.Config{Width: 1}) || !validImageSize(image.Config{Width: 8000, Height: 4000}) {
		t.Fatal("pixel limit")
	}
}

func TestExactBeforeFuzzy(t *testing.T) {
	got, err := applyEditsToNormalizedContent("don't\ndon’t\nfoo\nfoo  ", []Edit{{OldText: "don't", NewText: "A"}, {OldText: "foo  ", NewText: "B"}}, "x")
	if err != nil || got.newContent != "A\ndon’t\nfoo\nB" {
		t.Fatal(got, err)
	}
}

func TestGlobSegmentsAndLiteralIgnore(t *testing.T) {
	if matchGlob(strings.Repeat("**/a/", 20)+"z", strings.Repeat("a/", 40)+"b", false) {
		t.Fatal("unexpected glob match")
	}
	r, _ := parseIgnoreLine("{x,y}", "{a,b}/")
	ig := ignoreRules{rules: []ignoreRule{r}}
	if ig.ignored("a/x", false) || !ig.ignored("{a,b}/{x,y}", false) {
		t.Fatal("braces expanded")
	}
	if runtime.GOOS == "windows" && !newGrepGlob("src\\*.go").matches("src/a.go") {
		t.Fatal("backslash glob")
	}
}
