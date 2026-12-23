//go:build !unix && !windows

package config

import "context"

type stateFileLock struct{}

func (l *stateFileLock) Unlock() {}

func acquireStateLock(ctx context.Context, lockPath string) (*stateFileLock, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return &stateFileLock{}, nil
}
