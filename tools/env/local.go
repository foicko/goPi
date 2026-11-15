package env

import (
	"context"
	"io"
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

// 编译期断言 *Local 实现了 Env（见 anthropic.Client 里同样的写法）。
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
	// 存成绝对路径：之后进程即使 os.Chdir 了，工作目录也不会跟着变。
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
	// filepath.Join 会顺带 Clean：a/../b 变成 b，Windows 上把 / 换成 \。
	return filepath.Join(l.dir, path)
}

// ReadFile 读取整个文件。本地文件操作很快，不支持中途取消（其他方法也一样）；只在开始前检查一下 ctx，已经取消就不做了。
func (l *Local) ReadFile(ctx context.Context, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return os.ReadFile(l.Abs(path))
}

// Open 打开文件供流式读取（read 工具边读边选行用，对应 pi read.ts 里 selectLinesFromStream 读的那个流）。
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
	// 保留已有文件的权限位（例如可执行脚本），新文件用 0644。
	mode := fs.FileMode(0o644)
	// os.WriteFile 只在创建新文件时使用 mode；覆盖已有文件时权限不变。这里显式读一下，意图更清楚。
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
	// 命令的工作目录也按 Cwd 解析：req.Dir 为空时就是 Cwd 本身。
	req.Dir = l.Abs(req.Dir)
	if req.Shell == nil {
		req.Shell = l.Shell
	}
	return shell.Run(ctx, req)
}
