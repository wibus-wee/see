//go:build !windows

package app

import (
	"syscall"
	"testing"
)

func createUnsupportedTestFile(t *testing.T, path string) bool {
	t.Helper()
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatalf("mkfifo %s: %v", path, err)
	}
	return true
}
