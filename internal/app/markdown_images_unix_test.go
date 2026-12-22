//go:build unix

package app

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
)

func TestMarkdownImageRejectsUnixFIFO(t *testing.T) {
	dir := t.TempDir()
	fifoPath := filepath.Join(dir, "hang.png")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	loader := newMarkdownImageLoader(dir)
	img, err := loader.Load("hang.png")
	if !errors.Is(err, errMarkdownImageNotRegular) || img != nil {
		t.Fatalf("expected errMarkdownImageNotRegular for FIFO, got img=%v err=%v", img, err)
	}
}
