package store

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"sync"
	"time"
)

const (
	lockFileName       = ".store.lock"
	defaultLockTimeout = 5 * time.Second
	staleLockAge       = 30 * time.Second
)

// acquireLock creates an exclusive lockfile atomically using O_CREATE|O_EXCL,
// retrying with 5-15ms jittered backoff up to timeout and removing stale locks
// older than 30 seconds. Pure stdlib, identical on Windows and Linux (CGO_ENABLED=0).
func acquireLock(lockPath string, timeout time.Duration) (func(), error) {
	if timeout <= 0 {
		timeout = defaultLockTimeout
	}
	deadline := time.Now().Add(timeout)

	for {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = fmt.Fprintf(f, "pid=%d ts=%s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339Nano))
			_ = f.Close()

			var once sync.Once
			return func() {
				once.Do(func() {
					_ = os.Remove(lockPath)
				})
			}, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("acquire store lock %s: %w", lockPath, err)
		}

		// Reclaim abandoned locks left by a crashed process.
		if info, statErr := os.Stat(lockPath); statErr == nil && time.Since(info.ModTime()) > staleLockAge {
			_ = os.Remove(lockPath)
			continue
		}

		if time.Now().After(deadline) {
			return nil, fmt.Errorf("acquire store lock %s: timeout after %s", lockPath, timeout)
		}
		time.Sleep(time.Duration(5+rand.IntN(11)) * time.Millisecond)
	}
}
