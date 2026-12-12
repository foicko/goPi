package env

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"gopi/tools/shell"
)

type Local struct {
	dir   string
	Shell *shell.Shell
}

var _ Env = (*Local)(nil)

func NewLocal(dir string) (*Local, error) {
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		dir = wd
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	return &Local{dir: abs}, nil
}

func (l *Local) Cwd() string { return l.dir }

func (l *Local) Abs(path string) string {
	if path == "" {
		return l.dir
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(l.dir, path)
}

func (l *Local) ReadFile(ctx context.Context, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return os.ReadFile(l.Abs(path))
}

func (l *Local) Open(ctx context.Context, path string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return os.Open(l.Abs(path))
}

func (l *Local) WriteFile(ctx context.Context, path string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p := l.Abs(path)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(p); err == nil {
		mode = info.Mode().Perm()
	}
	return os.WriteFile(p, data, mode)
}

func (l *Local) Stat(ctx context.Context, path string) (fs.FileInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return os.Stat(l.Abs(path))
}

func (l *Local) ReadDir(ctx context.Context, path string) ([]fs.DirEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return os.ReadDir(l.Abs(path))
}

func (l *Local) Exec(ctx context.Context, req shell.Request) (shell.Result, error) {
	req.Dir = l.Abs(req.Dir)
	if req.Shell == nil {
		req.Shell = l.Shell
	}
	return shell.Run(ctx, req)
}
