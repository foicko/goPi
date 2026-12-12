package env

import (
	"context"
	"io"
	"io/fs"

	"gopi/tools/shell"
)

type Env interface {
	Cwd() string
	Abs(path string) string

	ReadFile(ctx context.Context, path string) ([]byte, error)
	Open(ctx context.Context, path string) (io.ReadCloser, error)
	WriteFile(ctx context.Context, path string, data []byte) error
	Stat(ctx context.Context, path string) (fs.FileInfo, error)
	ReadDir(ctx context.Context, path string) ([]fs.DirEntry, error)

	Exec(ctx context.Context, req shell.Request) (shell.Result, error)
}
