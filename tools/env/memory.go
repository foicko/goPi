package env

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"gopi/tools/shell"
)

func (m *Memory) Open(ctx context.Context, path string) (io.ReadCloser, error) {
	data, err := m.ReadFile(ctx, path)
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

type Memory struct {
	mu    sync.Mutex
	cwd   string
	files map[string]memFile
	dirs  map[string]bool

	ExecFunc func(ctx context.Context, req shell.Request) (shell.Result, error)
	Execs    []shell.Request
}

type memFile struct {
	data    []byte
	modTime time.Time
}

var _ Env = (*Memory)(nil)

func NewMemory(cwd string, files map[string]string) *Memory {
	if cwd == "" {
		cwd = "/work"
	}
	m := &Memory{files: map[string]memFile{}, dirs: map[string]bool{}}
	m.cwd = m.clean("/", cwd)
	for p, content := range files {
		m.files[m.Abs(p)] = memFile{data: []byte(content), modTime: time.Unix(0, 0)}
	}
	return m
}

func (m *Memory) clean(base, p string) string {
	p = strings.ReplaceAll(p, `\`, "/")
	if !strings.HasPrefix(p, "/") {
		p = base + "/" + p
	}
	return path.Clean(p)
}

func (m *Memory) Cwd() string { return m.cwd }

func (m *Memory) Abs(p string) string {
	if p == "" {
		return m.cwd
	}
	return m.clean(m.cwd, p)
}

func (m *Memory) File(p string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.files[m.Abs(p)]
	return string(f.data), ok
}

func (m *Memory) MkdirAll(p string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dirs[m.Abs(p)] = true
}

func notExist(op, p string) error { return &fs.PathError{Op: op, Path: p, Err: fs.ErrNotExist} }

func (m *Memory) isDir(p string) bool {
	if p == "/" || m.dirs[p] {
		return true
	}
	prefix := p + "/"
	for f := range m.files {
		if strings.HasPrefix(f, prefix) {
			return true
		}
	}
	for d := range m.dirs {
		if strings.HasPrefix(d, prefix) {
			return true
		}
	}
	return false
}

func (m *Memory) ReadFile(ctx context.Context, p string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	abs := m.Abs(p)
	f, ok := m.files[abs]
	if !ok {
		if m.isDir(abs) {
			return nil, &fs.PathError{Op: "read", Path: abs, Err: fmt.Errorf("is a directory")}
		}
		return nil, notExist("open", abs)
	}
	return append([]byte(nil), f.data...), nil
}

func (m *Memory) WriteFile(ctx context.Context, p string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	abs := m.Abs(p)
	if m.isDir(abs) {
		return &fs.PathError{Op: "open", Path: abs, Err: fmt.Errorf("is a directory")}
	}
	for dir := path.Dir(abs); dir != "/"; dir = path.Dir(dir) {
		if _, ok := m.files[dir]; ok {
			return &fs.PathError{Op: "mkdir", Path: dir, Err: fmt.Errorf("not a directory")}
		}
	}
	m.files[abs] = memFile{data: append([]byte(nil), data...), modTime: time.Now()}
	return nil
}

func (m *Memory) Stat(ctx context.Context, p string) (fs.FileInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	abs := m.Abs(p)
	if f, ok := m.files[abs]; ok {
		return memInfo{name: path.Base(abs), size: int64(len(f.data)), modTime: f.modTime}, nil
	}
	if m.isDir(abs) {
		return memInfo{name: path.Base(abs), dir: true}, nil
	}
	return nil, notExist("stat", abs)
}

func (m *Memory) ReadDir(ctx context.Context, p string) ([]fs.DirEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	abs := m.Abs(p)
	if _, ok := m.files[abs]; ok {
		return nil, &fs.PathError{Op: "readdir", Path: abs, Err: fmt.Errorf("not a directory")}
	}
	if !m.isDir(abs) {
		return nil, notExist("open", abs)
	}
	prefix := strings.TrimSuffix(abs, "/") + "/"
	children := map[string]memInfo{}
	add := func(full string, f *memFile) {
		rest, ok := strings.CutPrefix(full, prefix)
		if !ok || rest == "" {
			return
		}
		name, deeper, _ := strings.Cut(rest, "/")
		if deeper != "" || f == nil {
			children[name] = memInfo{name: name, dir: true}
		} else {
			children[name] = memInfo{name: name, size: int64(len(f.data)), modTime: f.modTime}
		}
	}
	for full, f := range m.files {
		add(full, &f)
	}
	for d := range m.dirs {
		add(d, nil)
	}
	out := make([]fs.DirEntry, 0, len(children))
	for _, info := range children {
		out = append(out, fs.FileInfoToDirEntry(info))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out, nil
}

func (m *Memory) Exec(ctx context.Context, req shell.Request) (shell.Result, error) {
	req.Dir = m.Abs(req.Dir)
	m.mu.Lock()
	m.Execs = append(m.Execs, req)
	fn := m.ExecFunc
	m.mu.Unlock()
	if fn == nil {
		return shell.Result{}, fmt.Errorf("env.Memory: no ExecFunc set (command %q)", req.Command)
	}
	return fn(ctx, req)
}

type memInfo struct {
	name    string
	size    int64
	modTime time.Time
	dir     bool
}

func (i memInfo) Name() string       { return i.name }
func (i memInfo) Size() int64        { return i.size }
func (i memInfo) ModTime() time.Time { return i.modTime }
func (i memInfo) IsDir() bool        { return i.dir }
func (i memInfo) Sys() any           { return nil }
func (i memInfo) Mode() fs.FileMode {
	if i.dir {
		return fs.ModeDir | 0o755
	}
	return 0o644
}
