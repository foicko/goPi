package tools

// 对应 pi 的 packages/coding-agent/src/core/tools/file-mutation-queue.ts：withFileMutationQueue。
//
// 问题：同一条 assistant 消息里的工具调用是并行执行的。如果模型对同一个文件发了两个 edit，
// 两个都"读文件 → 改 → 写回"，后写的会覆盖先写的改动。所以对同一个文件的修改必须排队；
// 不同文件之间仍然并行。
//
// pi 用 Promise 链实现排队（每个文件一个链，新操作接在链尾）。Go 里直接给每个文件一把锁：
// 按路径找到（或创建）它的 *sync.Mutex，加锁执行，结束后解锁。没人在用的锁从 map 里删掉，免得越积越多。
//
// 键是绝对路径（pi 用 realpath，能识别符号链接；env.Env 没有 realpath，goPi 用 Abs）。
// Windows 的文件名不区分大小写，所以在 Windows 上键统一成小写。

import (
	"runtime"
	"strings"
	"sync"
)

type fileLock struct {
	mu   sync.Mutex
	refs int // 正在等或正在用这把锁的操作数，为 0 时可以删掉
}

var (
	fileLocksMu sync.Mutex
	fileLocks   = map[string]*fileLock{}
)

// withFileMutationQueue 在 absPath 的锁里执行 fn。同一个文件的操作按到达顺序依次执行。
func withFileMutationQueue[T any](absPath string, fn func() (T, error)) (T, error) {
	key := absPath
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}

	fileLocksMu.Lock()
	l := fileLocks[key]
	if l == nil {
		l = &fileLock{}
		fileLocks[key] = l
	}
	l.refs++
	fileLocksMu.Unlock()

	l.mu.Lock()
	defer func() {
		l.mu.Unlock()
		fileLocksMu.Lock()
		l.refs--
		if l.refs == 0 {
			delete(fileLocks, key)
		}
		fileLocksMu.Unlock()
	}()
	return fn()
}
