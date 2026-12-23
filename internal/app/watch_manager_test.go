package app

import (
	"context"
	"errors"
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
