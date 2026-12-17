//go:build unix

package filelock

import (
	"os"

	"golang.org/x/sys/unix"
)

func Exclusive(f *os.File, wait bool) error {
	flags := unix.LOCK_EX
	if !wait {
		flags |= unix.LOCK_NB
	}
	return unix.Flock(int(f.Fd()), flags)
}
