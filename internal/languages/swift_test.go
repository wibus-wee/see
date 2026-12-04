package languages

import (
	"errors"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSwiftLanguage(t *testing.T) {
	for name, want := range map[string]string{"Package.swift": "swift", "Sources/Main.SWIFT": "swift", "main.swiftinterface": ""} {
		if got := SwiftLanguage(name); got != want {
			t.Errorf("SwiftLanguage(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestFindSourceKitLSPOnPath(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "sourcekit-lsp")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	writeExecutable(t, exe)
	t.Setenv("SEE_SOURCEKIT_LSP", "")
	t.Setenv("PATH", dir)
	if got, err := FindSourceKitLSP(t.TempDir()); err != nil || got != exe {
		t.Fatalf("PATH discovery = %q, %v", got, err)
	}
	if _, err := FindSourceKitLSP(dir); !errors.Is(err, ErrNoSourceKitLSP) {
		t.Fatalf("workspace PATH candidate: %v", err)
	}
}
