package env

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopi/tools/shell"
)

func eachEnv(t *testing.T, fn func(t *testing.T, e Env)) {
	t.Run("Local", func(t *testing.T) {
		l, err := NewLocal(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		fn(t, l)
	})
	t.Run("Memory", func(t *testing.T) { fn(t, NewMemory("", nil)) })
}

func TestEnvFileOps(t *testing.T) {
	ctx := context.Background()
	eachEnv(t, func(t *testing.T, e Env) {
		if _, err := e.ReadFile(ctx, "missing.txt"); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("missing read: %v", err)
		}
		if _, err := e.Stat(ctx, "missing.txt"); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("missing stat: %v", err)
		}
		if err := e.WriteFile(ctx, "a/b/c.txt", []byte("hi\r\n")); err != nil {
			t.Fatal(err)
		}
		data, err := e.ReadFile(ctx, e.Abs("a/b/c.txt"))
		if err != nil || string(data) != "hi\r\n" {
			t.Fatalf("read back %q %v", data, err)
		}
		info, err := e.Stat(ctx, "a/b")
		if err != nil || !info.IsDir() {
			t.Fatalf("stat dir: %v %v", info, err)
		}
		info, err = e.Stat(ctx, "a/b/c.txt")
		if err != nil || info.IsDir() || info.Size() != 4 {
			t.Fatalf("stat file: %v %v", info, err)
		}
		e.WriteFile(ctx, "a/z.txt", nil)
		entries, err := e.ReadDir(ctx, "a")
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, d := range entries {
			n := d.Name()
			if d.IsDir() {
				n += "/"
			}
			names = append(names, n)
		}
		if strings.Join(names, ",") != "b/,z.txt" {
			t.Fatalf("readdir = %v", names)
		}
		if _, err := e.ReadFile(ctx, "a"); err == nil {
			t.Fatal("reading a directory should fail")
		}
		if err := e.WriteFile(ctx, "a/z.txt/x", []byte("x")); err == nil {
			t.Fatal("writing under a file should fail")
		}
		if _, err := e.ReadDir(ctx, "nope"); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("readdir missing: %v", err)
		}
	})
}

func TestEnvCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	eachEnv(t, func(t *testing.T, e Env) {
		if err := e.WriteFile(ctx, "x", nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestMemoryPaths(t *testing.T) {
	m := NewMemory(`C:\work`, map[string]string{"src/main.go": "package main"})
	if m.Cwd() != "/C:/work" {
		t.Fatalf("cwd = %q", m.Cwd())
	}
	if got := m.Abs(`src\..\src\main.go`); got != "/C:/work/src/main.go" {
		t.Fatalf("abs = %q", got)
	}
	if s, ok := m.File("src/main.go"); !ok || s != "package main" {
		t.Fatal("seeded file missing")
	}
	m.MkdirAll("empty")
	if info, err := m.Stat(context.Background(), "empty"); err != nil || !info.IsDir() {
		t.Fatalf("empty dir: %v", err)
	}
}

func TestMemoryExec(t *testing.T) {
	m := NewMemory("/work", nil)
	if _, err := m.Exec(context.Background(), shell.Request{Command: "ls"}); err == nil {
		t.Fatal("expected error without ExecFunc")
	}
	m.ExecFunc = func(_ context.Context, req shell.Request) (shell.Result, error) {
		return shell.Result{Output: "ran " + req.Command + " in " + req.Dir}, nil
	}
	res, err := m.Exec(context.Background(), shell.Request{Command: "ls", Dir: "sub"})
	if err != nil || res.Output != "ran ls in /work/sub" || len(m.Execs) != 2 {
		t.Fatalf("res=%+v err=%v execs=%d", res, err, len(m.Execs))
	}
}

func TestLocalExecUsesCwd(t *testing.T) {
	if _, err := shell.Default(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "here.txt"), nil, 0o644)
	l, _ := NewLocal(dir)
	res, err := l.Exec(context.Background(), shell.Request{Command: "ls"})
	if err != nil || !strings.Contains(res.Output, "here.txt") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestLocalReplaceConflictAndLink(t *testing.T) {
	dir := t.TempDir()
	e, err := NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = e.WriteFile(t.Context(), "target", []byte("external")); err != nil {
		t.Fatal(err)
	}
	if err = e.ReplaceIfUnchanged(t.Context(), "target", []byte("replacement"), []byte("old")); err == nil {
		t.Fatal("overwrote external changes")
	}
	b, err := e.ReadFile(t.Context(), "target")
	if err != nil || string(b) != "external" {
		t.Fatal(err, string(b))
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatal(entries)
	}
	link := filepath.Join(dir, "link")
	if err = os.Symlink("target", link); err != nil {
		t.Skip(err)
	}
	if err = e.ReplaceIfUnchanged(t.Context(), link, []byte("new"), b); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Readlink(link); err != nil {
		t.Fatal(err)
	}
	b, err = e.ReadFile(t.Context(), "target")
	if err != nil || string(b) != "new" {
		t.Fatal(err, string(b))
	}
}
