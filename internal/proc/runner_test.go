package proc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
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

func TestRunBoundedKillsGrandchildOnPostReapOutputOverflow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell grandchild test")
	}
	shPath, err := execLookPath("sh")
	if err != nil {
		t.Skip(err)
	}

	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	grandchildScript := `
trap '' PIPE
printf '%d\n' "$$" > "$1.tmp" && mv "$1.tmp" "$1"
while kill -0 "$2" 2>/dev/null; do
	:
done
sleep 0.05
chunk="0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
chunk="$chunk$chunk$chunk$chunk$chunk$chunk$chunk$chunk$chunk$chunk$chunk$chunk$chunk$chunk$chunk$chunk"
i=0
while [ "$i" -lt 128 ]; do
	printf '%s' "$chunk" 2>/dev/null || break
	i=$((i + 1))
done
exec sleep 30
`
	parentScript := `parent=$$; "$1" -c "$2" _ "$3" "$parent" & exit 0`

	start := time.Now()
	res, runErr := RunBounded(context.Background(), RunSpec{
		Executable: shPath,
		Args:       []string{"-c", parentScript, "_", shPath, grandchildScript, pidFile},
		PipeGrace:  5 * time.Second,
		MaxOutput:  1024,
		Timeout:    10 * time.Second,
	})
	elapsed := time.Since(start)

	rawPID, readErr := os.ReadFile(pidFile)
	if readErr != nil {
		t.Fatalf("expected grandchild pid file %s: %v (runErr=%v elapsed=%v)", pidFile, readErr, runErr, elapsed)
	}
	pid, convErr := strconv.Atoi(strings.TrimSpace(string(rawPID)))
	if convErr != nil || pid <= 0 {
		t.Fatalf("invalid grandchild pid %q: %v", string(rawPID), convErr)
	}
	t.Cleanup(func() {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
		}
	})

	if !errors.Is(runErr, ErrOutputLimitExceeded) || !res.OutputTruncated {
		t.Fatalf("expected ErrOutputLimitExceeded with OutputTruncated=true, got err=%v res=%+v", runErr, res)
	}
	if elapsed >= 2*time.Second {
		t.Fatalf("expected prompt return well under PipeGrace, took %v", elapsed)
	}

	if processAlive(pid, 500*time.Millisecond) {
		t.Fatalf("grandchild pid %d survived post-reap output overflow", pid)
	}
}

func processAlive(pid int, waitForExit time.Duration) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	if err := p.Signal(syscall.Signal(0)); err != nil {
		return false
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(waitForExit)
	defer timer.Stop()
	for {
		select {
		case <-ticker.C:
			if err := p.Signal(syscall.Signal(0)); err != nil {
				return false
			}
		case <-timer.C:
			return true
		}
	}
}

func TestRunBoundedClosesPipesOnNormalExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix /dev/fd descriptor check")
	}
	fdDir := "/dev/fd"
	if _, err := os.ReadDir(fdDir); err != nil {
		t.Skipf("%s unavailable: %v", fdDir, err)
	}
	shPath, err := execLookPath("sh")
	if err != nil {
		t.Skip(err)
	}

	// Warm up one call and run GC before disabling GC so leaked *os.File values cannot be finalized.
	if _, err := RunBounded(context.Background(), RunSpec{
		Executable: shPath,
		Args:       []string{"-c", "printf ok"},
		Timeout:    5 * time.Second,
	}); err != nil {
		t.Fatalf("warm-up RunBounded failed: %v", err)
	}
	runtime.GC()
	prevGC := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(prevGC)

	beforeEntries, err := os.ReadDir(fdDir)
	if err != nil {
		t.Fatalf("read %s before: %v", fdDir, err)
	}

	const runs = 32
	for i := 0; i < runs; i++ {
		res, runErr := RunBounded(context.Background(), RunSpec{
			Executable: shPath,
			Args:       []string{"-c", "printf ok"},
			Timeout:    5 * time.Second,
		})
		if runErr != nil {
			t.Fatalf("run %d failed: %v", i, runErr)
		}
		if string(res.Stdout) != "ok" {
			t.Fatalf("run %d stdout=%q, want %q", i, string(res.Stdout), "ok")
		}
	}

	afterEntries, err := os.ReadDir(fdDir)
	if err != nil {
		t.Fatalf("read %s after: %v", fdDir, err)
	}
	delta := len(afterEntries) - len(beforeEntries)
	if delta >= 16 {
		t.Fatalf("open FD count grew by %d across %d normal RunBounded calls (before=%d after=%d); leaked read pipes",
			delta, runs, len(beforeEntries), len(afterEntries))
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
