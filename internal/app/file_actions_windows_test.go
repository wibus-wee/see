//go:build windows

package app

import "testing"

func createUnsupportedTestFile(t *testing.T, _ string) bool {
	t.Helper()
	return false
}
