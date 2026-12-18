package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"gopi/agent"
	"gopi/tools/env"
	"gopi/tools/shell"
)

func realShell(t *testing.T) (env.Env, shell.Shell) {
	t.Helper()
	sh, err := shell.DetectBash()
	if err != nil {
		t.Skip("bash not available:", err)
	}
	e, err := env.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return e, sh
}

func TestLongCommandMovesToBackground(t *testing.T) {
	old := ShellYield
	ShellYield = 300 * time.Millisecond
	t.Cleanup(func() { ShellYield = old })
	e, sh := realShell(t)

	r, err := NewShellTool(e, sh).Execute(context.Background(), "c", json.RawMessage(`{"command":"echo started; sleep 1; echo done"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := r.Details.(*BashDetails)
	if d == nil || d.Background == "" || !strings.Contains(textOf(r), "started") || !strings.Contains(textOf(r), "continuing in the background as "+d.Background) {
		t.Fatalf("result = %q %+v", textOf(r), r.Details)
	}
	proc := NewProcessTool()
	list, err := proc.Execute(context.Background(), "l", json.RawMessage(`{"action":"list"}`), nil)
	if err != nil || !strings.Contains(textOf(list), d.Background+"  running") {
		t.Fatalf("list = %q, %v", textOf(list), err)
	}
	var streamed []string
	w, err := proc.Execute(context.Background(), "w", json.RawMessage(`{"action":"wait","id":"`+d.Background+`","timeout":10}`), func(p agent.ToolResult) {
		streamed = append(streamed, textOf(p))
	})
	if err != nil || w.IsError || !strings.Contains(textOf(w), "done") || strings.Contains(textOf(w), "started") || !strings.Contains(textOf(w), "finished after") {
		t.Fatalf("wait = %q, %v", textOf(w), err)
	}
	if _, err := proc.Execute(context.Background(), "w2", json.RawMessage(`{"action":"wait","id":"`+d.Background+`"}`), nil); err == nil {
		t.Fatal("finished job was not forgotten")
	}
}

func TestProcessWaitTimesOutAndStop(t *testing.T) {
	old := ShellYield
	ShellYield = 200 * time.Millisecond
	t.Cleanup(func() { ShellYield = old })
	e, sh := realShell(t)
	r, err := NewShellTool(e, sh).Execute(context.Background(), "c", json.RawMessage(`{"command":"sleep 30"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	id := r.Details.(*BashDetails).Background
	proc := NewProcessTool()
	w, err := proc.Execute(context.Background(), "w", json.RawMessage(`{"action":"wait","id":"`+id+`","timeout":0.3}`), nil)
	if err != nil || !strings.Contains(textOf(w), "still running") {
		t.Fatalf("wait = %q, %v", textOf(w), err)
	}
	s, err := proc.Execute(context.Background(), "s", json.RawMessage(`{"action":"stop","id":"`+id+`"}`), nil)
	if err != nil || !s.IsError || !strings.Contains(textOf(s), "was stopped") {
		t.Fatalf("stop = %q, %v", textOf(s), err)
	}
}

func TestAbortDuringWaitStopsTheCommand(t *testing.T) {
	old := ShellYield
	ShellYield = 200 * time.Millisecond
	t.Cleanup(func() { ShellYield = old })
	e, sh := realShell(t)
	r, err := NewShellTool(e, sh).Execute(context.Background(), "c", json.RawMessage(`{"command":"sleep 30"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	id := r.Details.(*BashDetails).Background
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := NewProcessTool().Execute(ctx, "w", json.RawMessage(`{"action":"wait","id":"`+id+`"}`), nil); err == nil || !strings.Contains(err.Error(), "was stopped") {
		t.Fatalf("abort err = %v", err)
	}
	if _, err := background.get(id); err == nil {
		t.Fatal("stopped job still listed")
	}
}

func TestEditsInsideWorkspace(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	cases := map[string]bool{
		"src/a.go":                      true,
		"new/dir/file.txt":              true,
		filepath.Join(root, "b.txt"):    true,
		"../outside.txt":                false,
		"src/../../outside.txt":         false,
		".git/config":                   false,
		filepath.Join(t.TempDir(), "x"): false,
		"":                              false,
		".":                             false,
	}
	for p, want := range cases {
		args, _ := json.Marshal(map[string]string{"path": p})
		if got := EditsInsideWorkspace(root, args); got != want {
			t.Errorf("%q: got %v, want %v", p, got, want)
		}
	}
	outside := t.TempDir()
	link := filepath.Join(root, "link")
	if err := os.Symlink(outside, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Log("symlink not permitted:", err)
			return
		}
		t.Fatal(err)
	}
	if EditsInsideWorkspace(root, json.RawMessage(`{"path":"link/escape.txt"}`)) {
		t.Error("symlink leaving the workspace was treated as inside")
	}
}

func TestBackgroundSingleReaderAndShutdown(t *testing.T) {
	e, sh := realShell(t)
	res, err := shell.Run(t.Context(), shell.Request{Command: "sleep 10", Shell: &sh, Yield: 100 * time.Millisecond})
	if err != nil || res.Job == nil {
		t.Fatal(err)
	}
	id, err := background.add(res.Job, configFor(sh), e)
	if err != nil {
		t.Fatal(err)
	}
	defer StopBackgroundJobs()
	j, _ := background.get(id)
	j.reader.Lock()
	_, err = NewProcessTool().Execute(t.Context(), "w", json.RawMessage(`{"action":"wait","id":"`+id+`"}`), nil)
	j.reader.Unlock()
	if err == nil || !strings.Contains(err.Error(), "already waiting") {
		t.Fatal(err)
	}
	StopBackgroundJobs()
	if r, _ := res.Job.Result(); !r.Cancelled {
		t.Fatal("background job still active")
	}
}

func TestBackgroundTruncatedDeltaSaved(t *testing.T) {
	e, sh := realShell(t)
	res, err := shell.Run(t.Context(), shell.Request{Command: "sleep 0.4; printf '%060000d' 0", Shell: &sh, Yield: 50 * time.Millisecond, MaxOutputBytes: 2 * DefaultMaxBytes})
	if err != nil || res.Job == nil {
		t.Fatal(err)
	}
	<-res.Job.Done()
	j := bgJob{job: res.Job, env: e, shell: configFor(sh)}
	text := j.output("")
	_, path, ok := strings.Cut(text, "Full output: ")
	if !ok {
		t.Fatal("missing saved delta")
	}
	path = strings.TrimSuffix(path, "]")
	defer os.Remove(path)
	data, err := os.ReadFile(path)
	if err != nil || len(data) != 60000 {
		t.Fatal(len(data), err)
	}
}
