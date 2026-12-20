package logs

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAddKeepsTheLatestEntries(t *testing.T) {
	var s Store
	for i := 0; i < maxEntries+5; i++ {
		s.Add(slog.LevelInfo, "gopls", "line")
	}
	entries := s.Snapshot()
	if len(entries) != maxEntries {
		t.Fatalf("len = %d, want %d", len(entries), maxEntries)
	}
}

func TestAddShortensALongLine(t *testing.T) {
	var s Store
	s.Add(slog.LevelError, "tsrs", strings.Repeat("x", maxMessage+10))
	entries := s.Snapshot()
	if len(entries) != 1 {
		t.Fatalf("len = %d", len(entries))
	}
	if got := len([]rune(entries[0].Message)); got != maxMessage+1 {
		t.Fatalf("message runes = %d, want %d and an ellipsis", got, maxMessage+1)
	}
	if entries[0].Level != slog.LevelError || entries[0].Source != "tsrs" {
		t.Fatalf("entry = %+v", entries[0])
	}
}

func TestSnapshotIsACopy(t *testing.T) {
	var s Store
	s.Add(slog.LevelInfo, "app", "one")
	entries := s.Snapshot()
	entries[0].Message = "changed"
	if got := s.Snapshot()[0].Message; got != "one" {
		t.Fatalf("the store changed under the frame: %q", got)
	}
}

func TestClear(t *testing.T) {
	var s Store
	s.Add(slog.LevelInfo, "app", "one")
	s.Clear()
	if len(s.Snapshot()) != 0 {
		t.Fatal("clear kept entries")
	}
}

func TestStoreRevisionAndOnChange(t *testing.T) {
	var s Store
	if got := s.Revision(); got != 0 {
		t.Fatalf("initial revision = %d, want 0", got)
	}

	var revs []uint64
	var mu sync.Mutex
	s.SetOnChange(func(rev uint64) {
		// Verify callback runs outside the mutex by reading Snapshot and Revision.
		_ = s.Snapshot()
		if got := s.Revision(); got != rev {
			t.Errorf("callback revision mismatch: Revision()=%d, arg=%d", got, rev)
		}
		mu.Lock()
		revs = append(revs, rev)
		mu.Unlock()
	})

	s.Add(slog.LevelInfo, "app", "first")
	s.Add(slog.LevelWarn, "lsp", "second")
	s.Clear()
	s.Add(slog.LevelError, "ui", "third")

	if got := s.Revision(); got != 4 {
		t.Fatalf("final revision = %d, want 4", got)
	}
	want := []uint64{1, 2, 3, 4}
	mu.Lock()
	defer mu.Unlock()
	if len(revs) != len(want) {
		t.Fatalf("callback count = %d (%v), want %d", len(revs), revs, len(want))
	}
	for i := range want {
		if revs[i] != want[i] {
			t.Fatalf("revs[%d] = %d, want %d", i, revs[i], want[i])
		}
	}
}

func TestFileSinkWritesAndRotatesWithRetention(t *testing.T) {
	dir := t.TempDir()
	// Pre-create a stale backup beyond MaxBackups to verify retention pruning.
	stale := filepath.Join(dir, "see.log.5")
	if err := os.WriteFile(stale, []byte("stale\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	sink, err := NewFileSink(FileSinkOptions{
		Dir:        dir,
		Filename:   "see.log",
		MaxBytes:   180,
		MaxBackups: 2,
		QueueSize:  64,
	})
	if err != nil {
		t.Fatalf("NewFileSink: %v", err)
	}

	var s Store
	s.SetSink(sink)
	for i := range 20 {
		s.Add(slog.LevelError, "app", fmt.Sprintf("entry-%02d-%s", i, strings.Repeat("x", 40)))
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Store.Close: %v", err)
	}
	// Closing again must be safe and idempotent.
	if err := sink.Close(); err != nil {
		t.Fatalf("second FileSink.Close: %v", err)
	}

	// Verify active log and backups .1, .2 exist, while .3 and stale .5 do not.
	for _, name := range []string{"see.log", "see.log.1", "see.log.2"} {
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("expected rotated log %s: %v", name, err)
		}
		if len(data) == 0 {
			t.Fatalf("expected non-empty log file %s", name)
		}
		if !strings.Contains(string(data), "ERROR  app  entry-") {
			t.Fatalf("unexpected log line format in %s: %q", name, string(data))
		}
	}
	for _, forbidden := range []string{"see.log.3", "see.log.4", "see.log.5"} {
		if _, err := os.Stat(filepath.Join(dir, forbidden)); !os.IsNotExist(err) {
			t.Fatalf("backup %s should not exist past retention cap", forbidden)
		}
	}
}

func TestFileSinkFallbackOnUnwritablePaths(t *testing.T) {
	if _, err := NewFileSink(FileSinkOptions{Dir: ""}); err == nil {
		t.Fatal("expected error for empty Dir")
	}

	// File used where a directory is expected must fail cleanly.
	filePath := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewFileSink(FileSinkOptions{Dir: filePath}); err == nil {
		t.Fatal("expected error when Dir points to a regular file")
	}

	// Read-only directory (skip when running as root or on Windows where chmod differs).
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		roDir := filepath.Join(t.TempDir(), "readonly")
		if err := os.Mkdir(roDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(roDir, 0o700) })
		if _, err := NewFileSink(FileSinkOptions{Dir: roDir}); err == nil {
			t.Fatal("expected error for read-only Dir")
		}
	}

	// Store still operates normally in memory-only mode when no sink is attached.
	var s Store
	s.Add(slog.LevelWarn, "app", "memory-only")
	got := s.Snapshot()
	if len(got) != 1 || got[0].Message != "memory-only" {
		t.Fatalf("memory-only snapshot = %+v, want 1 entry", got)
	}
}

func TestFileSinkSanitizesFilenameInsideDir(t *testing.T) {
	dir := t.TempDir()
	sink, err := NewFileSink(FileSinkOptions{
		Dir:      dir,
		Filename: "../../escape.log",
	})
	if err != nil {
		t.Fatalf("NewFileSink: %v", err)
	}
	defer sink.Close()
	if filepath.Dir(sink.Path()) != dir {
		t.Fatalf("sink path %q escaped directory %q", sink.Path(), dir)
	}
}

func TestStoreConcurrentAddClearAndClose(t *testing.T) {
	dir := t.TempDir()
	sink, err := NewFileSink(FileSinkOptions{
		Dir:        dir,
		MaxBytes:   512,
		MaxBackups: 2,
		QueueSize:  16,
	})
	if err != nil {
		t.Fatalf("NewFileSink: %v", err)
	}
	var s Store
	s.SetSink(sink)
	var callbacks atomic.Int64
	s.SetOnChange(func(uint64) { callbacks.Add(1) })

	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 50 {
				s.Add(slog.LevelInfo, "worker", fmt.Sprintf("g%d-%d", id, i))
				if i%20 == 0 {
					s.Clear()
				}
			}
		}(g)
	}
	wg.Wait()
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Writes after close must not panic or block.
	done := make(chan struct{})
	go func() {
		sink.Write(Entry{At: time.Now(), Level: slog.LevelInfo, Source: "after", Message: "ignored"})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Write after Close blocked")
	}
	if callbacks.Load() == 0 {
		t.Fatal("expected change callbacks to fire")
	}
}
