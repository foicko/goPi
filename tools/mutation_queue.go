package tools

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"

	"gopi/tools/env"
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

// Successful writes are committed even if cancellation arrives as WriteFile returns.
func commitFile(ctx context.Context, e env.Env, path string, content []byte) error {
	if ctx.Err() != nil {
		return errAborted
	}
	err := e.WriteFile(ctx, path, content)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return errAborted
	}
	return err
}
