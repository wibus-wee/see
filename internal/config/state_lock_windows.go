//go:build windows

package config

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
)

type stateFileLock struct {
	f *os.File
}

func (l *stateFileLock) Unlock() {
	if l == nil || l.f == nil {
		return
	}
	var ol windows.Overlapped
	_ = windows.UnlockFileEx(windows.Handle(l.f.Fd()), 0, 1, 0, &ol)
	_ = l.f.Close()
	l.f = nil
}

// acquireStateLock acquires an exclusive cross-process Windows file lock on
// lockPath with a bounded wait controlled by ctx. Reuses the windows.LockFileEx
// pattern from internal/ipc/ipc_windows.go.
func acquireStateLock(ctx context.Context, lockPath string) (*stateFileLock, error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		var ol windows.Overlapped
		err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ol)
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
