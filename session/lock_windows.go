//go:build windows

package session

import (
	"os"

	"golang.org/x/sys/windows"
)

// lockFile 拿 f 上的排他锁，被占用时立刻失败（Windows 上用 LockFileEx 锁住第一个字节）。
// pi 没有对应的代码：跨进程锁是 goPi 新增的，用法见 manager.go 的 lockSession。
func lockFile(f *os.File) error {
	var offset windows.Overlapped
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &offset)
}
