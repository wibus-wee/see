//go:build unix

package config

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type stateFileLock struct {
	f *os.File
}

func (l *stateFileLock) Unlock() {
	if l == nil || l.f == nil {
		return
	}
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	_ = l.f.Close()
	l.f = nil
}

// acquireStateLock acquires an exclusive cross-process file lock on lockPath
// with a bounded wait controlled by ctx. Reuses the syscall.Flock pattern from
// internal/ipc/ipc_unix.go.
func acquireStateLock(ctx context.Context, lockPath string) (*stateFileLock, error) {
	dir := filepath.Dir(lockPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(lockPath, 0o600)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return &stateFileLock{f: f}, nil
		}
		if ctx != nil && ctx.Err() != nil {
			_ = f.Close()
			return nil, fmt.Errorf("acquire state lock %s: %w", lockPath, ctx.Err())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
