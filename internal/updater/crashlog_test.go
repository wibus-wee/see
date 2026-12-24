package updater

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCrashLogWriterConcurrentWritesUnderRace(t *testing.T) {
	cacheDir := t.TempDir()
	cw := NewCrashLogWriter(cacheDir, 0, 0) // defaults: 5 files, 64 KiB
	if cw.maxFiles != DefaultMaxCrashFiles {
		t.Fatalf("maxFiles = %d, want %d", cw.maxFiles, DefaultMaxCrashFiles)
	}
	if cw.maxBytes != DefaultMaxCrashBytes {
		t.Fatalf("maxBytes = %d, want %d", cw.maxBytes, DefaultMaxCrashBytes)
	}

	const writers = 24
	base := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	wg.Add(writers)
	for i := range writers {
		go func(idx int) {
			defer wg.Done()
			ts := base.Add(time.Duration(idx%6) * time.Millisecond)
			report := fmt.Sprintf(
				"panic: worker-%d\nAPI_KEY=super_secret_value_%d\nAuthorization: Bearer eyJhbGciOiJIUzI1NiJ9.secret\nSOURCE_SNIPPET: func secret() {}\n```\nleakedCode()\n```\n",
				idx, idx,
			)
			if _, err := cw.Write(ts, report); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()

	if len(errs) != 0 {
		t.Fatalf("concurrent CrashLogWriter.Write errors: %v", errs)
	}

	crashDir := filepath.Join(cacheDir, "crashes")
	entries, err := os.ReadDir(crashDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != DefaultMaxCrashFiles {
		t.Fatalf("expected %d rotated crash logs, got %d", DefaultMaxCrashFiles, len(entries))
	}
	for _, e := range entries {
		full := filepath.Join(crashDir, e.Name())
		fi, err := os.Stat(full)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s perm = %o, want 0600", e.Name(), fi.Mode().Perm())
		}
		raw, err := os.ReadFile(full)
		if err != nil {
			t.Fatal(err)
		}
		content := string(raw)
		for _, leaked := range []string{"super_secret_value_", "eyJhbGciOiJIUzI1NiJ9", "func secret()", "leakedCode()"} {
			if strings.Contains(content, leaked) {
				t.Fatalf("%s leaked %q:\n%s", e.Name(), leaked, content)
			}
		}
		if !strings.Contains(content, "<redacted>") {
			t.Fatalf("%s missing <redacted> marker:\n%s", e.Name(), content)
		}
	}
}

func TestCrashLogWriterBoundsSize(t *testing.T) {
	cw := NewCrashLogWriter(t.TempDir(), 0, 0)
	oversized := strings.Repeat("A", DefaultMaxCrashBytes+4096)
	p, err := cw.Write(time.Now().UTC(), oversized)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != DefaultMaxCrashBytes {
		t.Fatalf("crash log length = %d, want %d", len(raw), DefaultMaxCrashBytes)
	}
}
