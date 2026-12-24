package logs

import (
	"errors"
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

func TestSharedFileSinkMultiWindowLifecycle(t *testing.T) {
	reg := NewSharedFileSinkRegistry()
	dir := t.TempDir()

	h1, err := reg.Acquire(FileSinkOptions{Dir: dir, MaxBytes: 4096, MaxBackups: 2})
	if err != nil {
		t.Fatalf("Acquire 1: %v", err)
	}
	h2, err := reg.Acquire(FileSinkOptions{Dir: dir, MaxBytes: 4096, MaxBackups: 2})
	if err != nil {
		t.Fatalf("Acquire 2: %v", err)
	}
	if h1.Underlying() != h2.Underlying() {
		t.Fatal("expected identical underlying FileSink for same directory")
	}

	var s1, s2 Store
	s1.SetSink(h1)
	s2.SetSink(h2)
	s1.Add(slog.LevelInfo, "win1", "first-window")
	s2.Add(slog.LevelInfo, "win2", "second-window")

	// Closing child window handle must detach without closing the shared sink.
	if err := s1.Close(); err != nil {
		t.Fatalf("Close win1: %v", err)
	}
	// Closing handle twice must be idempotent and not drop remaining refs.
	if err := h1.Close(); err != nil {
		t.Fatalf("second Close win1: %v", err)
	}

	s2.Add(slog.LevelWarn, "win2", "after-win1-closed")
	if err := s2.Close(); err != nil {
		t.Fatalf("Close win2: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, defaultLogFilename))
	if err != nil {
		t.Fatalf("read see.log: %v", err)
	}
	text := string(data)
	for _, want := range []string{"win1  first-window", "win2  second-window", "win2  after-win1-closed"} {
		if !strings.Contains(text, want) {
			t.Fatalf("see.log missing %q:\n%s", want, text)
		}
	}

	// Re-acquiring after all handles closed creates a fresh FileSink.
	h3, err := reg.Acquire(FileSinkOptions{Dir: dir})
	if err != nil {
		t.Fatalf("Acquire 3: %v", err)
	}
	if h3.Underlying() == h1.Underlying() {
		t.Fatal("expected fresh FileSink after previous shared sink closed")
	}
	if err := h3.Close(); err != nil {
		t.Fatalf("Close win3: %v", err)
	}
}

func TestSharedFileSinkSymlinkedAncestorWithNestedMissingDirs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}
	root := t.TempDir()
	realBase := filepath.Join(root, "real")
	if err := os.Mkdir(realBase, 0o700); err != nil {
		t.Fatal(err)
	}
	linkBase := filepath.Join(root, "link")
	if err := os.Symlink(realBase, linkBase); err != nil {
		t.Fatal(err)
	}

	// Both "cache" and "logs" do not exist yet, mirroring macOS /var/folders -> /private/var/folders
	// when datadir.Root.LogsDir() points to <temp>/cache/logs on first acquisition.
	nestedViaLink := filepath.Join(linkBase, "cache", "logs")
	nestedViaReal := filepath.Join(realBase, "cache", "logs")

	reg := NewSharedFileSinkRegistry()
	h1, err := reg.Acquire(FileSinkOptions{Dir: nestedViaLink})
	if err != nil {
		t.Fatalf("Acquire 1 via symlink: %v", err)
	}
	defer h1.Close()

	h2, err := reg.Acquire(FileSinkOptions{Dir: nestedViaLink})
	if err != nil {
		t.Fatalf("Acquire 2 via symlink: %v", err)
	}
	defer h2.Close()

	h3, err := reg.Acquire(FileSinkOptions{Dir: nestedViaReal})
	if err != nil {
		t.Fatalf("Acquire 3 via real path: %v", err)
	}
	defer h3.Close()

	if h1.Underlying() != h2.Underlying() {
		t.Fatal("expected second acquire through symlink to share first FileSink")
	}
	if h1.Underlying() != h3.Underlying() {
		t.Fatal("expected acquire through real path to share FileSink opened via symlink")
	}
}

func TestSharedFileSinkConcurrentMultiWindowWritesAndRotation(t *testing.T) {
	reg := NewSharedFileSinkRegistry()
	dir := t.TempDir()

	const windows = 6
	const perWindow = 40
	handles := make([]*SharedFileSink, windows)
	for i := range windows {
		h, err := reg.Acquire(FileSinkOptions{
			Dir:        dir,
			MaxBytes:   512,
			MaxBackups: 3,
			QueueSize:  256,
		})
		if err != nil {
			t.Fatalf("Acquire %d: %v", i, err)
		}
		handles[i] = h
	}
	for i := 1; i < windows; i++ {
		if handles[i].Underlying() != handles[0].Underlying() {
			t.Fatalf("window %d did not share window 0 FileSink", i)
		}
	}

	var wg sync.WaitGroup
	for w := range windows {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			var st Store
			st.SetSink(handles[id])
			for i := range perWindow {
				st.Add(slog.LevelInfo, fmt.Sprintf("win%d", id), fmt.Sprintf("msg-%02d-%s", i, strings.Repeat("a", 32)))
			}
			// Half the windows close early while others keep writing.
			if id%2 == 0 {
				_ = st.Close()
			}
		}(w)
	}
	wg.Wait()
	for w := range windows {
		if err := handles[w].Close(); err != nil {
			t.Fatalf("Close handle %d: %v", w, err)
		}
	}

	activePath := filepath.Join(dir, defaultLogFilename)
	fi, err := os.Stat(activePath)
	if err != nil {
		t.Fatalf("stat active see.log: %v", err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("see.log perm = %o, want 0600", fi.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(dir, defaultLogFilename+".1")); err != nil {
		t.Fatalf("expected rotated backup .1: %v", err)
	}
}

func TestFileSinkDropAccountingAndWarningLine(t *testing.T) {
	dir := t.TempDir()
	inRotate := make(chan struct{})
	unblockRotate := make(chan struct{})
	var blockedOnce sync.Once

	// Keep enough backups that the rotations after unblocking cannot evict
	// the one warning line.
	const maxBackups = 8
	sink, err := NewFileSink(FileSinkOptions{
		Dir:          dir,
		MaxBytes:     60,
		MaxBackups:   maxBackups,
		QueueSize:    2,
		warnInterval: time.Nanosecond,
		renameFile: func(oldpath, newpath string) error {
			blockedOnce.Do(func() {
				close(inRotate)
				<-unblockRotate
			})
			return os.Rename(oldpath, newpath)
		},
	})
	if err != nil {
		t.Fatalf("NewFileSink: %v", err)
	}

	// First entry writes directly, second triggers rotation and blocks inside renameFile.
	sink.Write(Entry{At: time.Now(), Level: slog.LevelInfo, Source: "app", Message: strings.Repeat("a", 50)})
	sink.Write(Entry{At: time.Now(), Level: slog.LevelInfo, Source: "app", Message: strings.Repeat("b", 50)})
	<-inRotate

	// Overflow the 2-entry queue deterministically while the writer is paused.
	for i := range 20 {
		sink.Write(Entry{At: time.Now(), Level: slog.LevelInfo, Source: "app", Message: fmt.Sprintf("burst-%d", i)})
	}
	if sink.Dropped() == 0 {
		close(unblockRotate)
		_ = sink.Close()
		t.Fatal("expected non-zero Dropped() count under queue backpressure")
	}

	close(unblockRotate)
	sink.Write(Entry{At: time.Now(), Level: slog.LevelInfo, Source: "app", Message: "after-unblock"})
	if err := sink.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Search active log and backups for the drop warning line.
	var combined strings.Builder
	if raw, err := os.ReadFile(sink.Path()); err == nil {
		combined.Write(raw)
	}
	for i := 1; i <= maxBackups; i++ {
		if raw, err := os.ReadFile(sink.backupPath(i)); err == nil {
			combined.Write(raw)
		}
	}
	if !strings.Contains(combined.String(), "WARN  logs  dropped ") {
		t.Fatalf("expected periodic drop warning line in logs:\n%s", combined.String())
	}
}

func TestFileSinkRenameFailureAndReopenBackoffRecovery(t *testing.T) {
	t.Run("rename-failure-keeps-active-handle", func(t *testing.T) {
		dir := t.TempDir()
		sink, err := NewFileSink(FileSinkOptions{
			Dir:        dir,
			MaxBytes:   60,
			MaxBackups: 2,
			QueueSize:  32,
			renameFile: func(oldpath, newpath string) error {
				return errors.New("simulated rename failure")
			},
		})
		if err != nil {
			t.Fatalf("NewFileSink: %v", err)
		}
		sink.Write(Entry{At: time.Now(), Level: slog.LevelInfo, Source: "app", Message: strings.Repeat("x", 50)})
		sink.Write(Entry{At: time.Now(), Level: slog.LevelInfo, Source: "app", Message: "still-written-after-rename-failure"})
		if err := sink.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if sink.WriteErrors() == 0 {
			t.Fatal("expected WriteErrors() > 0 after rename failure")
		}
		data, err := os.ReadFile(sink.Path())
		if err != nil {
			t.Fatalf("read see.log: %v", err)
		}
		if !strings.Contains(string(data), "still-written-after-rename-failure") {
			t.Fatalf("expected active handle to keep writing after rename failure:\n%s", string(data))
		}
	})

	t.Run("reopen-failure-backoff-and-recovery", func(t *testing.T) {
		dir := t.TempDir()
		var (
			clockMu  sync.Mutex
			fakeNow  = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
			failOpen atomic.Bool
			openCnt  atomic.Int32
		)
		advanceClock := func(d time.Duration) {
			clockMu.Lock()
			fakeNow = fakeNow.Add(d)
			clockMu.Unlock()
		}
		nowFn := func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return fakeNow
		}

		// Block on a channel after each entry finishes so we can advance the fake clock deterministically.
		reopenFailed := make(chan struct{}, 4)
		reopenSucceeded := make(chan struct{}, 4)

		sink, err := NewFileSink(FileSinkOptions{
			Dir:             dir,
			MaxBytes:        60,
			MaxBackups:      2,
			QueueSize:       32,
			now:             nowFn,
			reopenBaseDelay: 100 * time.Millisecond,
			reopenMaxDelay:  1 * time.Second,
			warnInterval:    time.Nanosecond,
			openFile: func(name string, flag int, perm os.FileMode) (*os.File, error) {
				n := openCnt.Add(1)
				if n > 1 && failOpen.Load() {
					select {
					case reopenFailed <- struct{}{}:
					default:
					}
					return nil, errors.New("simulated open failure")
				}
				f, err := os.OpenFile(name, flag, perm)
				if err == nil && n > 1 {
					select {
					case reopenSucceeded <- struct{}{}:
					default:
					}
				}
				return f, err
			},
		})
		if err != nil {
			t.Fatalf("NewFileSink: %v", err)
		}

		// Write first entry so next write triggers rotation.
		sink.Write(Entry{At: nowFn(), Level: slog.LevelInfo, Source: "app", Message: strings.Repeat("a", 50)})
		failOpen.Store(true)
		sink.Write(Entry{At: nowFn(), Level: slog.LevelInfo, Source: "app", Message: strings.Repeat("b", 50)})
		<-reopenFailed

		// Wait until the failed rotation entry finishes recording its drop.
		for deadline := time.Now().Add(time.Second); sink.Dropped() < 1 && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
		}

		// Entry during backoff window must be dropped without calling openFile.
		beforeOpens := openCnt.Load()
		sink.Write(Entry{At: nowFn(), Level: slog.LevelInfo, Source: "app", Message: "dropped-during-backoff"})
		for deadline := time.Now().Add(time.Second); sink.Dropped() < 2 && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
		}
		if openCnt.Load() != beforeOpens {
			t.Fatalf("openFile called during backoff window: got %d, want %d", openCnt.Load(), beforeOpens)
		}

		// Advance past backoff and allow reopen to succeed.
		advanceClock(200 * time.Millisecond)
		failOpen.Store(false)
		sink.Write(Entry{At: nowFn(), Level: slog.LevelInfo, Source: "app", Message: "recovered-after-reopen"})
		<-reopenSucceeded

		if err := sink.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if openCnt.Load() <= beforeOpens {
			t.Fatalf("expected reopen attempt after backoff")
		}
		if sink.WriteErrors() == 0 || sink.Dropped() < 2 {
			t.Fatalf("expected non-zero WriteErrors (%d) and Dropped >= 2 (%d)", sink.WriteErrors(), sink.Dropped())
		}
		data, err := os.ReadFile(sink.Path())
		if err != nil {
			t.Fatalf("read recovered see.log: %v", err)
		}
		text := string(data)
		if !strings.Contains(text, "recovered-after-reopen") {
			t.Fatalf("expected recovered entry in see.log:\n%s", text)
		}
		var combined strings.Builder
		combined.WriteString(text)
		for i := 1; i <= 2; i++ {
			if backup, err := os.ReadFile(sink.backupPath(i)); err == nil {
				combined.Write(backup)
			}
		}
		if !strings.Contains(combined.String(), "WARN  logs  dropped ") {
			t.Fatalf("expected drop warning line after recovery:\n%s", combined.String())
		}
	})
}

func TestFileSinkRedactsSecretsParityWithCrashLogs(t *testing.T) {
	t.Setenv("SEE_TEST_SECRET_TOKEN", "env_secret_value_123456")

	dir := t.TempDir()
	sink, err := NewFileSink(FileSinkOptions{Dir: dir})
	if err != nil {
		t.Fatalf("NewFileSink: %v", err)
	}

	var s Store
	s.SetSink(sink)
	rawMsg := "env=env_secret_value_123456 API_KEY=inline_secret_987654 Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.payload Authorization: Basic dXNlcjpwYXNz tok=ghp_1234567890abcdef1234567890abcdef pat=github_pat_abcdef1234567890"
	s.Add(slog.LevelWarn, "lsp", rawMsg)

	// In-memory structured entry must remain untouched for UI filtering.
	snap := s.Snapshot()
	if len(snap) != 1 || snap[0].Message != rawMsg {
		t.Fatalf("in-memory Store entry was mutated: %+v", snap)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	data, err := os.ReadFile(sink.Path())
	if err != nil {
		t.Fatalf("read see.log: %v", err)
	}
	text := string(data)
	for _, leaked := range []string{
		"env_secret_value_123456",
		"inline_secret_987654",
		"eyJhbGciOiJIUzI1NiJ9.payload",
		"dXNlcjpwYXNz",
		"ghp_1234567890abcdef1234567890abcdef",
		"github_pat_abcdef1234567890",
	} {
		if strings.Contains(text, leaked) {
			t.Fatalf("see.log leaked secret %q:\n%s", leaked, text)
		}
	}
	for _, want := range []string{"API_KEY=<redacted>", "Bearer <redacted>", "Basic <redacted>"} {
		if !strings.Contains(text, want) {
			t.Fatalf("see.log missing redaction marker %q:\n%s", want, text)
		}
	}
}
