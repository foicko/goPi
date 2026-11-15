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

// Open 是 Local.Open 的内存版本：整个读出来再包成 Reader。
func (m *Memory) Open(ctx context.Context, path string) (io.ReadCloser, error) {
	data, err := m.ReadFile(ctx, path)
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

// Memory 是内存实现，给工具测试用。
//
// 路径一律是正斜杠的虚拟路径（"/work/a.go"），与宿主操作系统无关；反斜杠会被当成分隔符，
// 于是 "C:\x" 风格的路径在测试里也能用。目录是隐式的：只要有文件在下面，目录就存在。
// Exec 不会真的执行命令，而是交给 ExecFunc；ExecFunc 为 nil 时返回错误。
type Memory struct {
	mu    sync.Mutex
	cwd   string
	files map[string]memFile
	dirs  map[string]bool // 显式创建的空目录

	// ExecFunc 模拟命令执行。req.Dir 已解析成绝对的虚拟路径。
	ExecFunc func(ctx context.Context, req shell.Request) (shell.Result, error)
	// Execs 记录每次 Exec 收到的请求，方便断言。
	Execs []shell.Request
}

// memFile 是一个内存里的文件：内容和修改时间。
type memFile struct {
	data    []byte
	modTime time.Time
}

var _ Env = (*Memory)(nil)

// NewMemory 以 cwd（默认 "/work"）为工作目录，files 的键可以是相对或绝对路径。
func NewMemory(cwd string, files map[string]string) *Memory {
	if cwd == "" {
		cwd = "/work"
	}
	m := &Memory{files: map[string]memFile{}, dirs: map[string]bool{}}
	m.cwd = m.clean("/", cwd)
	for p, content := range files {
		// 预置文件的修改时间固定为 Unix 0，测试结果可重复。
		m.files[m.Abs(p)] = memFile{data: []byte(content), modTime: time.Unix(0, 0)}
	}
	return m
}

// clean 把路径规范成以 / 开头的绝对虚拟路径。用 path（正斜杠）而不是 path/filepath（随操作系统变化），
// 这样同一个测试在 Windows 和 Linux 上得到同样的路径。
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

// File 返回文件内容和是否存在，测试断言用。
func (m *Memory) File(p string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.files[m.Abs(p)]
	return string(f.data), ok
}

// MkdirAll 创建一个（可能为空的）目录。
func (m *Memory) MkdirAll(p string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dirs[m.Abs(p)] = true
}

// notExist 构造和 os 包一样的错误：*fs.PathError 包着 fs.ErrNotExist，
// 所以调用方可以用 errors.Is(err, fs.ErrNotExist) 判断，Memory 和 Local 的行为一致。
func notExist(op, p string) error { return &fs.PathError{Op: op, Path: p, Err: fs.ErrNotExist} }

// isDir 要求持有锁。
// 目录是隐式的：只要有文件或显式创建的目录以 "p/" 开头，p 就是目录。
// 文件很少（测试里通常几个），线性扫描就够了。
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
	// 返回副本：调用方修改返回的切片不会改到"磁盘"上的内容，和真实文件系统一样。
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
	// 父路径上不能有同名文件（真实文件系统里 mkdir -p 会失败）。
	// 从父目录一路往上检查到根。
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
	// 列目录：找出所有以 "abs/" 开头的路径，只取下一级的名字；更深的路径说明下一级是目录。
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
		// map 的遍历顺序是随机的，所以最后要排序，和 os.ReadDir 一样按名字返回。
		out = append(out, fs.FileInfoToDirEntry(info))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out, nil
}

func (m *Memory) Exec(ctx context.Context, req shell.Request) (shell.Result, error) {
	req.Dir = m.Abs(req.Dir)
	m.mu.Lock()
	m.Execs = append(m.Execs, req)
	// 在锁里取出 ExecFunc，解锁后再调用：ExecFunc 可能执行很久，也可能回调 Memory 的其他方法，
	// 持锁调用会阻塞别的操作甚至死锁。
	fn := m.ExecFunc
	m.mu.Unlock()
	if fn == nil {
		return shell.Result{}, fmt.Errorf("env.Memory: no ExecFunc set (command %q)", req.Command)
	}
	return fn(ctx, req)
}

// memInfo 实现 fs.FileInfo 接口，Stat 和 ReadDir 返回它。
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
