package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"see/internal/config"
	"see/internal/testutil"
	"see/internal/workspace"
	"see/locales"
)

func TestWatchManagerMultiRootDoesNotClobberAndShowsToolbarDegradedOrRetry(t *testing.T) {
	alpha := writeTree(t, map[string]string{"a.txt": "alpha\n"})
	beta := writeTree(t, map[string]string{"b.txt": "beta\n"})

	var mu sync.Mutex
	alphaMode := "limit" // "limit" -> HintsOnly fallback, "fail" -> always fail, "ok" -> full watch
	watches := map[string]*fakeWatcher{}
	starts := map[string]int{}
	started := make(chan struct{}, 32)

	oldWatch := watchFiles
	watchFiles = func(ctx context.Context, root string, opts mygo.FileWatchOptions) (fileWatcher, error) {
		key := canonicalDiskPath(root)
		mu.Lock()
		starts[key]++
		mode := alphaMode
		mu.Unlock()
		defer func() {
			select {
			case started <- struct{}{}:
			default:
			}
		}()
		if key == canonicalDiskPath(alpha) {
			switch mode {
			case "limit":
				if !opts.HintsOnly {
					return nil, mygo.ErrWatchLimit
				}
			case "fail":
				return nil, errors.New("watch limit exhausted")
			}
		}
		w := &fakeWatcher{
			events: make(chan []mygo.FileEvent, 8),
			errs:   make(chan error, 1),
		}
		mu.Lock()
		watches[key] = w
		mu.Unlock()
		return w, nil
	}
	t.Cleanup(func() { watchFiles = oldWatch })

	h := newMultiRootHarness(t, alpha)
	t.Cleanup(h.a.wsCancel)
	h.a.syncWorkspaceFolders([]workspace.Folder{
		{Path: alpha, Name: "alpha"},
		{Path: beta, Name: "beta"},
	})
	h.settleFrames(func() bool {
		stA, _, okA := h.a.watchers.statusOf(watchKindWorkspace, alpha)
		stB, _, okB := h.a.watchers.statusOf(watchKindWorkspace, beta)
		return okA && okB && stA == watchHintsOnly && stB == watchActive
	})

	// Healthy beta folder must not hide alpha's HintsOnly degraded status.
	summary := h.a.watchers.summary()
	if summary.status != watchHintsOnly {
		t.Fatalf("summary.status = %v, want watchHintsOnly", summary.status)
	}
	if !strings.Contains(summary.toolbarTooltip(), "files.watcherExclude") {
		t.Fatalf("hintsOnly tooltip = %q, want files.watcherExclude guidance", summary.toolbarTooltip())
	}
	h.tt.Frame()
	if !h.tt.HasText(locales.MsgWatchHintsOnly()) {
		t.Fatalf("toolbar missing HintsOnly degraded notice %q: %v", locales.MsgWatchHintsOnly(), h.tt.Texts())
	}

	// Now fail alpha while beta stays healthy; toolbar must show failure + Retry button.
	mu.Lock()
	alphaMode = "fail"
	alphaWatch := watches[canonicalDiskPath(alpha)]
	mu.Unlock()
	alphaWatch.errs <- errors.New("inotify stream died")
	h.settleFrames(func() bool {
		stA, _, okA := h.a.watchers.statusOf(watchKindWorkspace, alpha)
		return okA && stA == watchFailed
	})
	if stB, _, okB := h.a.watchers.statusOf(watchKindWorkspace, beta); !okB || stB != watchActive {
		t.Fatalf("beta status = (%v, %v), want active", stB, okB)
	}
	if h.a.watchers.isWorkspaceHealthy() {
		t.Fatal("isWorkspaceHealthy() = true while alpha is failed")
	}
	h.tt.Frame()
	if !h.tt.HasText(locales.Retry()) {
		t.Fatalf("toolbar missing Retry button for failed watcher: %v", h.tt.Texts())
	}

	// Allow alpha to recover and click the toolbar Retry button.
	mu.Lock()
	alphaMode = "ok"
	mu.Unlock()
	if err := h.tt.Click(locales.Retry()); err != nil {
		t.Fatalf("clicking toolbar Retry failed: %v", err)
	}
	h.settleFrames(func() bool {
		stA, _, okA := h.a.watchers.statusOf(watchKindWorkspace, alpha)
		return okA && stA == watchActive
	})
	if !h.a.watchers.isWorkspaceHealthy() {
		t.Fatal("expected workspace watchers to be healthy after Retry")
	}
}

func TestWatchManagerGitMetadataHintsOnlyAndRefreshAllRecovery(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "a\n"})
	gitDir := canonicalDiskPath(filepath.Join(root, ".git"))
	cfgPath := filepath.Join(t.TempDir(), "settings.json")
	cfg := config.Load(cfgPath)

	var mu sync.Mutex
	failGitMeta := false
	failConfig := true
	gitMetaLimitOnce := true
	watches := map[string]*fakeWatcher{}
	starts := map[string]int{}

	oldWatch := watchFiles
	watchFiles = func(ctx context.Context, dir string, opts mygo.FileWatchOptions) (fileWatcher, error) {
		key := canonicalDiskPath(dir)
		mu.Lock()
		starts[key]++
		isGitMeta := key == gitDir
		isCfgDir := key == canonicalDiskPath(filepath.Dir(cfgPath))
		limitOnce := gitMetaLimitOnce
		failMeta := failGitMeta
		failCfg := failConfig
		if isGitMeta && limitOnce && !opts.HintsOnly {
			gitMetaLimitOnce = false
			mu.Unlock()
			return nil, mygo.ErrWatchLimit
		}
		mu.Unlock()

		if isGitMeta && failMeta {
			return nil, errors.New("git metadata unavailable")
		}
		if isCfgDir && failCfg {
			return nil, errors.New("config dir unavailable")
		}
		w := &fakeWatcher{
			events: make(chan []mygo.FileEvent, 8),
			errs:   make(chan error, 1),
		}
		mu.Lock()
		watches[key] = w
		mu.Unlock()
		return w, nil
	}
	t.Cleanup(func() { watchFiles = oldWatch })

	h := newHarnessWithConfig(t, root, cfg)
	t.Cleanup(func() {
		if h.a.configWatchCancel != nil {
			h.a.configWatchCancel()
		}
		if h.a.wsCancel != nil {
			h.a.wsCancel()
		}
	})
	h.a.startConfigWatch()

	// Git metadata watcher should fall back to HintsOnly on ErrWatchLimit.
	h.settleFrames(func() bool {
		st, _, ok := h.a.watchers.statusOf(watchKindGitMetadata, gitDir)
		cfgSt, _, cfgOK := h.a.watchers.statusOf(watchKindConfig, cfgPath)
		return ok && st == watchHintsOnly && cfgOK && cfgSt == watchFailed
	})

	// Break Git metadata watcher stream and verify stale map entry cleanup.
	mu.Lock()
	metaW := watches[gitDir]
	failGitMeta = true
	mu.Unlock()
	metaW.errs <- errors.New("metadata stream lost")
	h.settleFrames(func() bool {
		st, _, ok := h.a.watchers.statusOf(watchKindGitMetadata, gitDir)
		return ok && st == watchFailed && h.a.git.metadataWatches[gitDir] == nil
	})

	// Allow both Git metadata and config watchers to succeed and invoke refreshAll().
	mu.Lock()
	failGitMeta = false
	failConfig = false
	mu.Unlock()
	h.a.refreshAll()
	h.settleFrames(func() bool {
		metaSt, _, metaOK := h.a.watchers.statusOf(watchKindGitMetadata, gitDir)
		cfgSt, _, cfgOK := h.a.watchers.statusOf(watchKindConfig, cfgPath)
		return metaOK && metaSt == watchActive && h.a.git.metadataWatches[gitDir] != nil &&
			cfgOK && cfgSt == watchActive
	})
}

func TestWatchManagerBoundedExponentialBackoffStopsOnCancel(t *testing.T) {
	oldBase, oldMax, oldAttempts := watchRetryBase, watchRetryMax, watchRetryMaxAttempts
	watchRetryBase = 10 * time.Millisecond
	watchRetryMax = 25 * time.Millisecond
	watchRetryMaxAttempts = 3
	t.Cleanup(func() {
		watchRetryBase = oldBase
		watchRetryMax = oldMax
		watchRetryMaxAttempts = oldAttempts
	})

	if d1, d2, d3 := watchBackoffDelay(1), watchBackoffDelay(2), watchBackoffDelay(3); d1 != 10*time.Millisecond || d2 != 20*time.Millisecond || d3 != 25*time.Millisecond {
		t.Fatalf("unexpected backoff progression: %v, %v, %v", d1, d2, d3)
	}

	root := writeTree(t, map[string]string{"a.txt": "hello\n"})
	var attempts atomic.Int32
	oldWatch := watchFiles
	watchFiles = func(ctx context.Context, dir string, opts mygo.FileWatchOptions) (fileWatcher, error) {
		if canonicalDiskPath(dir) == canonicalDiskPath(root) {
			attempts.Add(1)
			return nil, errors.New("transient watch failure")
		}
		return &fakeWatcher{events: make(chan []mygo.FileEvent, 1), errs: make(chan error, 1)}, nil
	}
	t.Cleanup(func() { watchFiles = oldWatch })

	h := newHarness(t, "")
	clock := testutil.NewFakeClock(time.Time{})
	h.a.watchers.afterFunc = func(d time.Duration, fn func()) stoppableTimer {
		return clock.AfterFunc(d, fn)
	}
	h.a.openWorkspace(root)
	h.settle(func() bool {
		return attempts.Load() == 1 && clock.Pending() == 1
	})
	for i, delay := range []time.Duration{10 * time.Millisecond, 20 * time.Millisecond} {
		want := int32(i + 2)
		clock.Advance(delay)
		h.settle(func() bool {
			return attempts.Load() == want && clock.Pending() == 1
		})
	}
	ranBeforeFinal := h.ran
	clock.Advance(25 * time.Millisecond)
	h.settle(func() bool {
		return attempts.Load() == 4 && h.ran >= ranBeforeFinal+2
	})
	if got := clock.Pending(); got != 0 {
		t.Fatalf("retries exceeded watchRetryMaxAttempts: pending=%d", got)
	}
	beforeCancel := attempts.Load()
	h.a.wsCancel()
	clock.Advance(time.Minute)
	h.drain()
	if afterCancel := attempts.Load(); afterCancel != beforeCancel {
		t.Fatalf("watcher retried after context cancel: before=%d after=%d", beforeCancel, afterCancel)
	}

	// Verify context cancellation also prevents a pending retry timer from retrying.
	h2 := newHarness(t, "")
	clock2 := testutil.NewFakeClock(time.Time{})
	h2.a.watchers.afterFunc = func(d time.Duration, fn func()) stoppableTimer {
		return clock2.AfterFunc(d, fn)
	}
	attempts.Store(0)
	h2.a.openWorkspace(root)
	h2.settle(func() bool {
		return attempts.Load() == 1 && clock2.Pending() == 1
	})
	h2.a.wsCancel()
	clock2.Advance(time.Minute)
	h2.drain()
	if got := attempts.Load(); got != 1 {
		t.Fatalf("pending retry fired after context cancel: attempts=%d, want 1", got)
	}
}

func TestWatchManagerCodeWorkspaceSupervisionBackoffAndRetry(t *testing.T) {
	oldBase, oldMax, oldAttempts, oldPoll := watchRetryBase, watchRetryMax, watchRetryMaxAttempts, watchPollInterval
	watchRetryBase = 10 * time.Millisecond
	watchRetryMax = 25 * time.Millisecond
	watchRetryMaxAttempts = 5
	watchPollInterval = 25 * time.Millisecond
	t.Cleanup(func() {
		watchRetryBase = oldBase
		watchRetryMax = oldMax
		watchRetryMaxAttempts = oldAttempts
		watchPollInterval = oldPoll
	})

	base := t.TempDir()
	alpha := writeTree(t, map[string]string{"a.txt": "alpha\n"})
	wsDir := filepath.Join(base, "ws")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wsPath := filepath.Join(wsDir, "demo.code-workspace")
	wsJSON := `{"folders":[{"path":"` + filepath.ToSlash(alpha) + `"}]}`
	if err := os.WriteFile(wsPath, []byte(wsJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	failWS := true
	wsStarts := 0
	var wsWatch *fakeWatcher

	oldWatch := watchFiles
	watchFiles = func(ctx context.Context, dir string, opts mygo.FileWatchOptions) (fileWatcher, error) {
		key := canonicalDiskPath(dir)
		if key == canonicalDiskPath(wsDir) {
			mu.Lock()
			wsStarts++
			fail := failWS
			mu.Unlock()
			if fail {
				return nil, errors.New("workspace file watch failed")
			}
			w := &fakeWatcher{
				events: make(chan []mygo.FileEvent, 8),
				errs:   make(chan error, 1),
			}
			mu.Lock()
			wsWatch = w
			mu.Unlock()
			return w, nil
		}
		return &fakeWatcher{events: make(chan []mygo.FileEvent, 8), errs: make(chan error, 1)}, nil
	}
	t.Cleanup(func() { watchFiles = oldWatch })

	h := newMultiRootHarness(t, "")
	t.Cleanup(func() {
		if h.a.wsCancel != nil {
			h.a.wsCancel()
		}
	})
	h.a.openProject(wsPath)

	// Startup error must be reported to watchManager, retry with backoff, and show Retry in toolbar.
	h.settleFrames(func() bool {
		st, _, ok := h.a.watchers.statusOf(watchKindWorkspaceFile, wsPath)
		mu.Lock()
		starts := wsStarts
		mu.Unlock()
		return ok && st == watchFailed && starts >= 2
	})
	h.tt.Frame()
	if !h.tt.HasText(locales.Retry()) {
		t.Fatalf("toolbar missing Retry button for failed .code-workspace watch: %v", h.tt.Texts())
	}

	// Recover via toolbar Retry.
	mu.Lock()
	failWS = false
	mu.Unlock()
	if err := h.tt.Click(locales.Retry()); err != nil {
		t.Fatalf("clicking toolbar Retry failed: %v", err)
	}
	h.settleFrames(func() bool {
		st, _, ok := h.a.watchers.statusOf(watchKindWorkspaceFile, wsPath)
		return ok && st == watchActive
	})

	// Mid-stream w.Next error must also report to watchManager and recover on Retry.
	mu.Lock()
	failWS = true
	w := wsWatch
	mu.Unlock()
	w.errs <- errors.New("workspace watch stream interrupted")
	h.settleFrames(func() bool {
		st, _, ok := h.a.watchers.statusOf(watchKindWorkspaceFile, wsPath)
		return ok && st == watchFailed
	})
	mu.Lock()
	failWS = false
	mu.Unlock()
	if err := h.tt.Click(locales.Retry()); err != nil {
		t.Fatalf("clicking toolbar Retry after stream error failed: %v", err)
	}
	h.settleFrames(func() bool {
		st, _, ok := h.a.watchers.statusOf(watchKindWorkspaceFile, wsPath)
		return ok && st == watchActive
	})
}

func TestWatchManagerPollingFallbackAfterFiveRetriesAndRecoveryOnRetry(t *testing.T) {
	oldBase, oldMax, oldAttempts, oldPoll := watchRetryBase, watchRetryMax, watchRetryMaxAttempts, watchPollInterval
	watchRetryBase = 5 * time.Millisecond
	watchRetryMax = 10 * time.Millisecond
	watchRetryMaxAttempts = 5
	watchPollInterval = 20 * time.Millisecond
	t.Cleanup(func() {
		watchRetryBase = oldBase
		watchRetryMax = oldMax
		watchRetryMaxAttempts = oldAttempts
		watchPollInterval = oldPoll
	})

	base := t.TempDir()
	alpha := writeTree(t, map[string]string{"a.txt": "initial\n"})
	beta := writeTree(t, map[string]string{"b.txt": "beta\n"})
	wsDir := filepath.Join(base, "ws")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wsPath := filepath.Join(wsDir, "poll.code-workspace")
	wsJSON1 := `{"folders":[{"path":"` + filepath.ToSlash(alpha) + `"}]}`
	if err := os.WriteFile(wsPath, []byte(wsJSON1), 0o600); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	failAll := true
	folderAttempts := 0
	wsAttempts := 0

	oldWatch := watchFiles
	watchFiles = func(ctx context.Context, dir string, opts mygo.FileWatchOptions) (fileWatcher, error) {
		key := canonicalDiskPath(dir)
		mu.Lock()
		fail := failAll
		if key == canonicalDiskPath(alpha) {
			folderAttempts++
		}
		if key == canonicalDiskPath(wsDir) {
			wsAttempts++
		}
		mu.Unlock()
		if fail && (key == canonicalDiskPath(alpha) || key == canonicalDiskPath(wsDir)) {
			return nil, errors.New("watch limit exhausted permanently")
		}
		return &fakeWatcher{events: make(chan []mygo.FileEvent, 8), errs: make(chan error, 1)}, nil
	}
	t.Cleanup(func() { watchFiles = oldWatch })

	h := newMultiRootHarness(t, "")
	t.Cleanup(func() {
		if h.a.wsCancel != nil {
			h.a.wsCancel()
		}
	})
	h.a.openProject(wsPath)

	// Open a.txt and wait for alpha dir to load.
	d := h.open("a.txt")
	h.settle(func() bool {
		ds := h.a.dirs[alpha]
		return ds != nil && ds.loaded
	})

	// Wait until both folder and .code-workspace watchers exhaust 5 retries and enter polling fallback.
	h.settleFrames(func() bool {
		return h.a.watchers.isPolling(watchKindWorkspace, alpha) &&
			h.a.watchers.isPolling(watchKindWorkspaceFile, wsPath)
	})
	mu.Lock()
	gotFolderAttempts := folderAttempts
	gotWSAttempts := wsAttempts
	mu.Unlock()
	if gotFolderAttempts != 6 {
		t.Fatalf("folder watch attempts = %d, want 6 (1 initial + 5 retries)", gotFolderAttempts)
	}
	if gotWSAttempts != 6 {
		t.Fatalf("workspace file watch attempts = %d, want 6 (1 initial + 5 retries)", gotWSAttempts)
	}
	h.tt.Frame()
	if !h.tt.HasText(locales.Retry()) {
		t.Fatalf("toolbar missing manual Retry button while in polling fallback: %v", h.tt.Texts())
	}

	// 1. External edit to open document a.txt must be detected by polling fallback.
	aPath := filepath.Join(alpha, "a.txt")
	if err := os.WriteFile(aPath, []byte("updated-via-poll\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(aPath, future, future)
	h.settle(func() bool {
		return d.buf != nil && d.buf.String() == "updated-via-poll\n"
	})

	// 2. External file creation in loaded directory alpha must refresh dir entries via polling.
	if err := os.WriteFile(filepath.Join(alpha, "added.txt"), []byte("new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(alpha, future, future)
	h.settle(func() bool {
		ds := h.a.dirs[alpha]
		if ds == nil {
			return false
		}
		for _, e := range ds.entries {
			if e.Name == "added.txt" {
				return true
			}
		}
		return false
	})

	// 3. External edit to .code-workspace file must reload workspace membership via polling.
	wsJSON2 := `{"folders":[{"path":"` + filepath.ToSlash(alpha) + `"},{"path":"` + filepath.ToSlash(beta) + `"}]}`
	if err := os.WriteFile(wsPath, []byte(wsJSON2), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(wsPath, future, future)
	h.settle(func() bool {
		return h.a.isWorkspaceFolder(beta)
	})

	// 4. Manual toolbar Retry must stop polling and return to native watching cleanly.
	mu.Lock()
	failAll = false
	mu.Unlock()
	if err := h.tt.Click(locales.Retry()); err != nil {
		t.Fatalf("clicking toolbar Retry failed: %v", err)
	}
	h.settleFrames(func() bool {
		stF, _, okF := h.a.watchers.statusOf(watchKindWorkspace, alpha)
		stW, _, okW := h.a.watchers.statusOf(watchKindWorkspaceFile, wsPath)
		return okF && stF == watchActive && !h.a.watchers.isPolling(watchKindWorkspace, alpha) &&
			okW && stW == watchActive && !h.a.watchers.isPolling(watchKindWorkspaceFile, wsPath)
	})
}
