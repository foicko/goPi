package env

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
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
	return l.replace(ctx, path, data, nil, false)
}

func (l *Local) ReplaceIfUnchanged(ctx context.Context, path string, data, original []byte) error {
	return l.replace(ctx, path, data, original, true)
}

func (l *Local) replace(ctx context.Context, path string, data, original []byte, check bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p := l.Abs(path)
	info, err := os.Lstat(p)
	if err == nil && info.Mode()&fs.ModeSymlink != 0 {
		p, err = filepath.EvalSymlinks(p)
		if err != nil {
			return err
		}
		info, err = os.Stat(p)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if info != nil && (!info.Mode().IsRegular() || info.Mode().Perm()&0222 == 0) {
		return errors.New("cannot replace a read-only or non-regular file")
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	// Use the normal creation mode for new files so the process umask applies.
	mode := fs.FileMode(0644)
	if info != nil {
		mode = 0600
	}
	f, err := os.OpenFile(filepath.Join(dir, ".gopi-write-"+rand.Text()), os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil && info != nil {
		err = f.Chmod(info.Mode().Perm())
	}
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if check {
		current, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if !bytes.Equal(current, original) {
			return errors.New("file changed during edit; read it again before retrying")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(f.Name(), p)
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
