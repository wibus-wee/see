package proc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestValidateExecutableRootsMultiRootAndSymlinks(t *testing.T) {
	wsA := t.TempDir()
	wsB := t.TempDir()
	outDir := t.TempDir()

	inB := filepath.Join(wsB, "tool.sh")
	_ = os.WriteFile(inB, []byte("#!/bin/sh\necho hi\n"), 0o755)
	outBin := filepath.Join(outDir, "safe.sh")
	_ = os.WriteFile(outBin, []byte("#!/bin/sh\necho ok\n"), 0o755)
	linkIntoB := filepath.Join(outDir, "link.sh")
	_ = os.Symlink(inB, linkIntoB)

	if err := ValidateExecutableRoots([]string{wsA, wsB}, inB); !errors.Is(err, ErrUntrustedExecutable) {
		t.Fatalf("expected denial for binary inside second workspace root, got %v", err)
	}
	if err := ValidateExecutableRoots([]string{wsA, wsB}, linkIntoB); !errors.Is(err, ErrUntrustedExecutable) {
		t.Fatalf("expected denial for symlink pointing into second workspace root, got %v", err)
	}
	if err := ValidateExecutableRoots([]string{wsA, wsB}, outBin); err != nil {
		t.Fatalf("expected external binary to be permitted, got %v", err)
	}
}

func TestRunBoundedOutputCapAndGrandchildPipeGrace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell grandchild test")
	}
	// Output limit bomb: kills process group promptly once MaxOutput exceeded
	shPath, err := execLookPath("sh")
	if err != nil {
		t.Skip(err)
	}
	bombRes, bombErr := RunBounded(context.Background(), RunSpec{
		Executable: shPath,
		Args:       []string{"-c", "while true; do printf '12345678901234567890123456789012'; done"},
		Timeout:    5 * time.Second,
		MaxOutput:  4096,
	})
	if !errors.Is(bombErr, ErrOutputLimitExceeded) || !bombRes.OutputTruncated || int64(len(bombRes.Stdout)) > 4096 {
		t.Fatalf("expected ErrOutputLimitExceeded with bounded buffer, got err=%v len=%d truncated=%v", bombErr, len(bombRes.Stdout), bombRes.OutputTruncated)
	}

	// Grandchild `sleep 30` inheriting stdout after main exits: MUST finish near 200ms PipeGrace
	start := time.Now()
	graceRes, graceErr := RunBounded(context.Background(), RunSpec{
		Executable: shPath,
		Args:       []string{"-c", "sleep 30 & echo DONE_MAIN"},
		PipeGrace:  150 * time.Millisecond,
		Timeout:    10 * time.Second,
	})
	elapsed := time.Since(start)
	if !errors.Is(graceErr, ErrPipeGraceExpired) || !graceRes.PipeGraceExpired {
		t.Fatalf("expected ErrPipeGraceExpired, got err=%v res=%+v", graceErr, graceRes)
	}
	if !strings.Contains(string(graceRes.Stdout), "DONE_MAIN") {
		t.Fatalf("expected stdout from main process, got %q", graceRes.Stdout)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("grandchild pipe grace hung instead of returning in ~150ms: %v", elapsed)
	}
}

func execLookPath(name string) (string, error) {
	for _, dir := range strings.Split(os.Getenv("PATH"), string(os.PathListSeparator)) {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p, nil
		}
	}
	return "", os.ErrNotExist
}
