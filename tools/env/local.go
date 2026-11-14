package env

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"

	"gopi/tools/shell"
)

// Local 是本机实现：直接读写磁盘，用 shell.Run 执行命令。
type Local struct {
	dir string
	// Shell 为 nil 时用 shell.Default()（Windows 上优先 Git Bash）。
	Shell *shell.Shell
}

var _ Env = (*Local)(nil)

// NewLocal 以 dir 为工作目录；dir 为空时用进程当前目录。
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

func (l *Local) WriteFile(ctx context.Context, path string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p := l.Abs(path)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	// 保留已有文件的权限位（例如可执行脚本），新文件用 0644。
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
	return os.ReadDir(l.Abs(path)) // os.ReadDir 已按名字排序
}

func (l *Local) Exec(ctx context.Context, req shell.Request) (shell.Result, error) {
	req.Dir = l.Abs(req.Dir)
	if req.Shell == nil {
		req.Shell = l.Shell
	}
	return shell.Run(ctx, req)
}
