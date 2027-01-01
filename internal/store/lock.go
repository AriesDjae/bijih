package store

import (
	"bytes"
	crand "crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"os"
	"sync"
	"time"
)

const (
	lockFileName       = ".store.lock"
	defaultLockTimeout = 5 * time.Second
	staleLockAge       = 30 * time.Second
	tokenPrefix        = "token="
)

// renameLockFile and openLockFile allow deterministic cross-platform testing of
// unremovable stale locks and transient NTFS delete-pending permission errors.
var (
	renameLockFile = os.Rename
	openLockFile   = os.OpenFile
)

// acquireLock creates an exclusive lockfile atomically using O_CREATE|O_EXCL,
// writes a unique random owner token, retries with 5-15ms jittered backoff up
// to timeout, and safely reclaims stale locks older than 30 seconds without
// unbounded spinning or blind unlinking of another live owner's lock.
// Pure stdlib, identical on Windows and Linux (CGO_ENABLED=0).
func acquireLock(lockPath string, timeout time.Duration) (func(), error) {
	if timeout <= 0 {
		timeout = defaultLockTimeout
	}
	token, err := newLockToken()
	if err != nil {
		return nil, err
	}
	content := []byte(fmt.Sprintf("%s%s\npid=%d ts=%s\n", tokenPrefix, token, os.Getpid(), time.Now().UTC().Format(time.RFC3339Nano)))
	deadline := time.Now().Add(timeout)

	var lastErr error
	for {
		f, err := openLockFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, writeErr := f.Write(content)
			closeErr := f.Close()
			if writeErr != nil {
				_ = os.Remove(lockPath)
				return nil, fmt.Errorf("write store lock %s: %w", lockPath, writeErr)
			}
			if closeErr != nil {
				releaseIfOwned(lockPath, token)
				return nil, fmt.Errorf("close store lock %s: %w", lockPath, closeErr)
			}

			var once sync.Once
			return func() {
				once.Do(func() {
					releaseIfOwned(lockPath, token)
				})
			}, nil
		}
		isExist := errors.Is(err, os.ErrExist)
		// On Windows NTFS, opening a lockfile that another process just unlinked
		// can transiently return ERROR_ACCESS_DENIED (os.ErrPermission) while in
		// delete-pending state. Retry until the lock deadline before failing.
		isTransientPerm := errors.Is(err, os.ErrPermission)
		if !isExist && !isTransientPerm {
			return nil, fmt.Errorf("acquire store lock %s: %w", lockPath, err)
		}

		reclaimed := false
		if isExist {
			var reclaimErr error
			reclaimed, reclaimErr = reclaimStaleLock(lockPath, token)
			if reclaimErr != nil {
				lastErr = reclaimErr
			}
		} else {
			lastErr = err
		}
		if time.Now().After(deadline) {
			if lastErr != nil {
				return nil, fmt.Errorf("acquire store lock %s: timeout after %s (last error: %w)", lockPath, timeout, lastErr)
			}
			return nil, fmt.Errorf("acquire store lock %s: timeout after %s", lockPath, timeout)
		}
		if reclaimed {
			continue
		}
		time.Sleep(time.Duration(5+mrand.IntN(11)) * time.Millisecond)
	}
}

func newLockToken() (string, error) {
	var b [16]byte
	if _, err := crand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate store lock token: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

func releaseIfOwned(lockPath, token string) {
	data, err := os.ReadFile(lockPath)
	if err != nil {
		return
	}
	if !hasOwnerToken(data, token) {
		return
	}
	_ = os.Remove(lockPath)
}

func hasOwnerToken(data []byte, token string) bool {
	line, _, _ := bytes.Cut(data, []byte("\n"))
	return string(bytes.TrimSpace(line)) == tokenPrefix+token
}

// reclaimStaleLock re-stats and atomically renames a stale lockfile aside, then
// re-verifies its age and contents before deletion so a paused contender does
// not blindly unlink a freshly acquired live lock.
func reclaimStaleLock(lockPath, candidateToken string) (bool, error) {
	info1, err := os.Stat(lockPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if time.Since(info1.ModTime()) <= staleLockAge {
		return false, nil
	}
	if info1.IsDir() {
		return false, errors.New("stale lock path is a directory")
	}

	data1, err := os.ReadFile(lockPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}

	info2, err := os.Stat(lockPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if !os.SameFile(info1, info2) || time.Since(info2.ModTime()) <= staleLockAge {
		return false, nil
	}

	stalePath := fmt.Sprintf("%s.stale-%s", lockPath, candidateToken)
	if err := renameLockFile(lockPath, stalePath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}

	staleInfo, statErr := os.Stat(stalePath)
	staleData, readErr := os.ReadFile(stalePath)
	if statErr != nil || readErr != nil || time.Since(staleInfo.ModTime()) <= staleLockAge || !bytes.Equal(staleData, data1) {
		if _, existErr := os.Stat(lockPath); errors.Is(existErr, os.ErrNotExist) {
			_ = renameLockFile(stalePath, lockPath)
		}
		return false, nil
	}

	if err := os.Remove(stalePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	return true, nil
}
