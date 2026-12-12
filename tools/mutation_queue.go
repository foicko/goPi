package tools

import (
	"runtime"
	"strings"
	"sync"
)

type fileLock struct {
	mu   sync.Mutex
	refs int
}

var (
	fileLocksMu sync.Mutex
	fileLocks   = map[string]*fileLock{}
)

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
