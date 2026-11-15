//go:build unix

package session

import (
	"os"

	"golang.org/x/sys/unix"
)

// lockFile 拿 f 上的排他锁，被占用时立刻失败（Unix 上用 flock）。
// pi 没有对应的代码：跨进程锁是 goPi 新增的，用法见 manager.go 的 lockSession。
func lockFile(f *os.File) error {
	return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}
