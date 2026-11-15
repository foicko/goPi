// Package env 是工具访问"外部世界"的唯一入口：文件系统和 shell。
//
// 工具（read/write/edit/bash）只依赖 Env 接口，不直接调用 os 包，于是：
//   - 测试可以用 Memory，在内存里放好文件、给 Exec 写好脚本，不碰真实磁盘；
//   - 以后要换成容器或远程机器，只换实现，工具代码不变。
//
// 这是 pi 的 ExecutionEnv（reference/pi-mono/packages/durable/src/env/index.ts 里的
// FileSystem + Shell）的极简版：pi 有 30 多个方法（流式读、watch、临时文件……），
// goPi 只保留四个工具真正用到的。所有方法都收 ctx，远程实现需要它来取消。
//
// 由 Claude 提供（基础设施 A4），不属于学习部分。
package env

import (
	"context"
	"io"
	"io/fs"

	"gopi/tools/shell"
)

// Env 是工具运行的执行环境。路径参数可以是相对路径（相对 Cwd）或绝对路径。
// 找不到文件时返回的错误满足 errors.Is(err, fs.ErrNotExist)。
type Env interface {
	// Cwd 是工作目录，相对路径以它为基准。
	Cwd() string
	// Abs 把路径解析成绝对路径（不检查是否存在），并清理 . 和 ..。
	Abs(path string) string

	ReadFile(ctx context.Context, path string) ([]byte, error)
	// Open 打开文件流式读取，调用方负责 Close。
	Open(ctx context.Context, path string) (io.ReadCloser, error)
	// WriteFile 覆盖写入，父目录不存在时自动创建（mkdir -p）。
	WriteFile(ctx context.Context, path string, data []byte) error
	Stat(ctx context.Context, path string) (fs.FileInfo, error)
	// ReadDir 按名字排序返回目录项。
	ReadDir(ctx context.Context, path string) ([]fs.DirEntry, error)

	// Exec 运行一条 shell 命令。req.Dir 为空时用 Cwd；相对路径同样以 Cwd 为基准。
	Exec(ctx context.Context, req shell.Request) (shell.Result, error)
}
