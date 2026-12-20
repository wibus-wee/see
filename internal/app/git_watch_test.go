package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

type controlledWatch struct {
	events chan []mygo.FileEvent
	errs   chan error
}

func (w *controlledWatch) Next(ctx context.Context) ([]mygo.FileEvent, error) {
	select {
	case evs := <-w.events:
		return evs, nil
	case err := <-w.errs:
		return nil, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (w *controlledWatch) Close() error { return nil }

type controlledWatches struct {
	mu      sync.Mutex
	byRoot  map[string]*controlledWatch
	starts  map[string]int
	started chan struct{}
}

func (c *controlledWatches) start(ctx context.Context, root string, opts mygo.FileWatchOptions) (fileWatcher, error) {
	w := &controlledWatch{
		events: make(chan []mygo.FileEvent, 8),
		errs:   make(chan error, 1),
	}
	key := canonicalDiskPath(root)
	c.mu.Lock()
	c.byRoot[key] = w
	if c.starts == nil {
		c.starts = map[string]int{}
	}
	c.starts[key]++
	started := c.started
	c.mu.Unlock()
	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
	}
	return w, nil
}

func (c *controlledWatches) at(root string) *controlledWatch {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.byRoot[canonicalDiskPath(root)]
}

func (c *controlledWatches) startCount(root string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.starts[canonicalDiskPath(root)]
}

func (c *controlledWatches) waitStarts(t *testing.T, root string, want int) *controlledWatch {
	t.Helper()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for {
		if c.startCount(root) >= want {
			return c.at(root)
		}
		select {
		case <-c.started:
		case <-deadline.C:
			t.Fatalf("timed out waiting for %d watcher starts on %s (got %d)", want, root, c.startCount(root))
		}
	}
}

func installControlledWatches(t *testing.T) *controlledWatches {
	t.Helper()
	watches := &controlledWatches{
		byRoot:  map[string]*controlledWatch{},
		started: make(chan struct{}, 16),
	}
	old := watchFiles
	watchFiles = watches.start
	t.Cleanup(func() { watchFiles = old })
	return watches
}

func TestGitMetadataEventRefreshesRepository(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "a\n"})
	watches := installControlledWatches(t)
	h := newHarness(t, root)
	t.Cleanup(h.a.wsCancel)
	h.settleFrames(func() bool {
		return h.a.git.root != "" && !h.a.git.loading && watches.at(filepath.Join(root, ".git")) != nil
	})
	watch := watches.at(filepath.Join(root, ".git"))
	if watch == nil {
		t.Fatal("no metadata watch")
	}

	writeFile(t, root, "a.txt", "changed\n")
	gitRun(t, root, "add", "a.txt")
	watch.events <- []mygo.FileEvent{{Op: mygo.FileWrite, Path: "index"}}
	h.settle(func() bool {
		return len(h.a.git.changes) == 1 && h.a.git.changes[0].Path == "a.txt" && h.a.git.changes[0].Index == 'M'
	})
}

func TestGitMetadataWorktreeEventReloadsWorktrees(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "a\n"})
	watches := installControlledWatches(t)
	h := newHarness(t, root)
	t.Cleanup(h.a.wsCancel)
	h.settleFrames(func() bool {
		return h.a.git.root != "" && !h.a.git.loading && watches.at(filepath.Join(root, ".git")) != nil
	})
	watch := watches.at(filepath.Join(root, ".git"))
	if watch == nil {
		t.Fatal("no metadata watch")
	}
	h.a.markGitWorktreesStale()
	h.a.syncGitWorktrees()
	h.settle(func() bool { return !h.a.git.worktrees.loading })
	before := len(h.a.git.worktrees.list)

	linked := filepath.Join(t.TempDir(), "linked")
	gitRun(t, root, "worktree", "add", "-q", linked, "-b", "linked")
	watch.events <- []mygo.FileEvent{{Op: mygo.FileCreate, Path: "worktrees/linked", IsDir: true}}
	h.settle(func() bool { return !h.a.git.worktrees.loading && len(h.a.git.worktrees.list) == before+1 })
}

func TestGitWorkingTreeWatchRefreshesOutsideWorktree(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "a\n"})
	worktree := filepath.Join(t.TempDir(), "feature")
	gitRun(t, root, "worktree", "add", "-q", "-b", "feature", worktree)
	watches := installControlledWatches(t)
	h := newHarness(t, root)
	t.Cleanup(h.a.wsCancel)
	h.settle(func() bool { return h.a.git.root != "" && !h.a.git.loading })
	h.a.markGitWorktreesStale()
	h.a.syncGitWorktrees()
	h.settle(func() bool { return !h.a.git.worktrees.loading && len(h.a.git.worktrees.list) > 0 })
	if h.a.git.workingTreeWatches[canonicalDiskPath(worktree)] != nil {
		t.Fatal("an unchosen worktree was watched")
	}
	h.a.revealGitWorktreeChanges(worktree)
	h.settle(func() bool {
		return h.a.git.workingTreeWatches[canonicalDiskPath(worktree)] != nil
	})
	h.settle(func() bool { return watches.at(worktree) != nil })
	watch := watches.at(worktree)
	if watch == nil {
		t.Fatal("no outside worktree watch")
	}

	writeFile(t, worktree, "a.txt", "changed\n")
	watch.events <- []mygo.FileEvent{{Op: mygo.FileWrite, Path: "a.txt"}}
	h.settle(func() bool {
		workingCopy := h.a.workingCopyAt(worktree)
		return workingCopy != nil && len(workingCopy.changes) == 1 && workingCopy.changes[0].Path == "a.txt"
	})
}

func TestGitMetadataEventKinds(t *testing.T) {
	for _, test := range []struct {
		path                 string
		shared, worktreeList bool
	}{
		{"index", false, false},
		{"HEAD", false, false},
		{"refs/heads/main", true, false},
		{"packed-refs", true, false},
		{"info/exclude", true, false},
		{"worktrees", true, true},
		{"worktrees/feature", true, true},
	} {
		if got := gitMetadataSharedEvent(test.path); got != test.shared {
			t.Errorf("gitMetadataSharedEvent(%q) = %v, want %v", test.path, got, test.shared)
		}
		if got := gitMetadataWorktreeListEvent(test.path); got != test.worktreeList {
			t.Errorf("gitMetadataWorktreeListEvent(%q) = %v, want %v", test.path, got, test.worktreeList)
		}
	}
}

func TestGitMetadataIgnore(t *testing.T) {
	for _, test := range []struct {
		path   string
		dir    bool
		ignore bool
	}{
		{"objects", true, true},
		{"objects/ab", true, true},
		{"logs", true, true},
		{"hooks", true, true},
		{"refs", true, false},
		{"refs/heads/main", false, false},
		{"refs/remotes/origin/HEAD.lock", false, true},
		{"worktrees", true, false},
		{"worktrees/feature", true, false},
		{"worktrees/feature/index", false, true},
		{"info", true, false},
		{"info/exclude", false, false},
		{"info/refs", false, true},
		{"index", false, false},
		{"MERGE_HEAD", false, false},
		{"index.lock", false, true},
		{"modules", true, true},
	} {
		if got := gitMetadataIgnore(test.path, test.dir); got != test.ignore {
			t.Errorf("gitMetadataIgnore(%q, %v) = %v, want %v", test.path, test.dir, got, test.ignore)
		}
	}
}

func TestGitCheckoutRootForPathChoosesTheContainingCheckout(t *testing.T) {
	workspaceRoot := t.TempDir()
	first := filepath.Join(workspaceRoot, "first")
	second := filepath.Join(workspaceRoot, "second")
	for _, root := range []string{first, second} {
		if err := os.Mkdir(root, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	h := newHarness(t, workspaceRoot)
	h.a.cfg.GitAutoDiscover = true
	h.a.git.repositories = []string{first, second}
	h.a.git.repositoriesLoaded = true
	h.a.git.root = first

	if got := h.a.gitCheckoutRootForPath(filepath.Join(canonicalDiskPath(second), "a.txt")); !sameDirectory(got, second) {
		t.Fatalf("checkout for second file = %q, want %q", got, second)
	}
	if got := h.a.gitCheckoutRootForPath(filepath.Join(workspaceRoot, "outside.txt")); got != "" {
		t.Fatalf("checkout outside every repository = %q", got)
	}
}

func TestGitFetchReliesOnMetadataEventsForStatusRefresh(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "a\n"})
	bare := t.TempDir()
	gitRun(t, bare, "init", "-q", "--bare")
	gitRun(t, root, "remote", "add", "origin", bare)
	gitRun(t, root, "push", "-qu", "origin", "main")
	other := t.TempDir()
	gitRun(t, other, "clone", "-q", "-b", "main", bare, ".")
	writeFile(t, other, "incoming.txt", "incoming\n")
	gitRun(t, other, "add", ".")
	gitRun(t, other, "commit", "-qm", "incoming")
	gitRun(t, other, "push", "-q", "origin", "main")

	watches := installControlledWatches(t)
	h := newHarness(t, root)
	t.Cleanup(h.a.wsCancel)
	h.a.trust()
	h.settleFrames(func() bool {
		return h.a.git.root != "" && !h.a.git.loading && watches.at(filepath.Join(root, ".git")) != nil
	})
	watch := watches.at(filepath.Join(root, ".git"))
	if watch == nil {
		t.Fatal("no metadata watch")
	}
	refreshes := h.a.git.refreshSeq

	h.a.gitFetch()
	h.settle(func() bool { return !h.a.git.busy })
	if h.a.git.refreshSeq != refreshes {
		t.Fatalf("fetch completion started its own status refresh: before=%d after=%d", refreshes, h.a.git.refreshSeq)
	}
	watch.events <- []mygo.FileEvent{{Op: mygo.FileWrite, Path: "refs/remotes/origin/main"}}
	h.settle(func() bool { return h.a.git.refreshSeq == refreshes+1 && !h.a.git.loading })
	if h.a.git.behind != 1 {
		t.Fatalf("metadata refresh after fetch behind=%d, want 1", h.a.git.behind)
	}
}

func TestFetchAndRefreshScansAfterAQuietFetch(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "a\n"})
	bare := t.TempDir()
	gitRun(t, bare, "init", "-q", "--bare")
	gitRun(t, root, "remote", "add", "origin", bare)
	gitRun(t, root, "push", "-qu", "origin", "main")

	installControlledWatches(t)
	h := newHarness(t, root)
	t.Cleanup(h.a.wsCancel)
	h.a.trust()
	h.settle(func() bool { return h.a.git.root != "" && !h.a.git.loading })
	refreshes := h.a.git.refreshSeq

	h.a.fetchAndRefresh()
	h.settle(func() bool { return h.a.git.refreshSeq == refreshes+1 && !h.a.git.busy && !h.a.git.loading })
}

func TestGitMetadataWatchRuntimeErrorLogsCleansUpAndAllowsRestart(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "a\n"})
	gitDir := canonicalDiskPath(filepath.Join(root, ".git"))
	watches := installControlledWatches(t)
	h := newHarness(t, root)
	t.Cleanup(h.a.wsCancel)
	h.settleFrames(func() bool {
		return h.a.git.root != "" && !h.a.git.loading && watches.at(gitDir) != nil
	})

	var mu sync.Mutex
	var logs []string
	h.a.logf = func(format string, args ...any) {
		mu.Lock()
		logs = append(logs, fmt.Sprintf(format, args...))
		mu.Unlock()
	}

	firstWatch := watches.at(gitDir)
	if firstWatch == nil {
		t.Fatal("no metadata watch")
	}
	if h.a.git.metadataWatches[gitDir] == nil {
		t.Fatal("metadataWatches entry missing before runtime error")
	}
	beforeStarts := watches.startCount(gitDir)

	wantErr := errors.New("metadata watch stream failed")
	firstWatch.errs <- wantErr
	h.settle(func() bool {
		mu.Lock()
		logged := len(logs) > 0
		mu.Unlock()
		return logged && h.a.git.metadataWatches[gitDir] == nil
	})

	mu.Lock()
	gotLogs := append([]string(nil), logs...)
	mu.Unlock()
	if len(gotLogs) != 1 || !strings.Contains(gotLogs[0], wantErr.Error()) {
		t.Fatalf("logs = %v, want 1 log containing %q", gotLogs, wantErr.Error())
	}
	if h.a.git.metadataWatches[gitDir] != nil {
		t.Fatal("stale metadata watch entry was not removed after runtime error")
	}

	h.a.associateGitMetadata(canonicalDiskPath(root), gitDir, false)
	restarted := watches.waitStarts(t, gitDir, beforeStarts+1)
	if h.a.git.metadataWatches[gitDir] == nil {
		t.Fatal("metadataWatches entry was not recreated after associateGitMetadata")
	}
	if restarted == firstWatch {
		t.Fatal("associateGitMetadata did not start a fresh watcher")
	}
}

func TestGitWorkingTreeWatchRuntimeErrorLogsCleansUpAndAllowsRestart(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "a\n"})
	worktree := filepath.Join(t.TempDir(), "feature")
	gitRun(t, root, "worktree", "add", "-q", "-b", "feature", worktree)
	worktreeKey := canonicalDiskPath(worktree)
	watches := installControlledWatches(t)
	h := newHarness(t, root)
	t.Cleanup(h.a.wsCancel)
	h.settle(func() bool { return h.a.git.root != "" && !h.a.git.loading })
	h.a.markGitWorktreesStale()
	h.a.syncGitWorktrees()
	h.settle(func() bool { return !h.a.git.worktrees.loading && len(h.a.git.worktrees.list) > 0 })
	h.a.revealGitWorktreeChanges(worktree)
	h.settle(func() bool {
		return h.a.git.workingTreeWatches[worktreeKey] != nil && watches.at(worktree) != nil
	})

	var mu sync.Mutex
	var logs []string
	h.a.logf = func(format string, args ...any) {
		mu.Lock()
		logs = append(logs, fmt.Sprintf(format, args...))
		mu.Unlock()
	}

	firstWatch := watches.at(worktree)
	if firstWatch == nil {
		t.Fatal("no working-tree watch")
	}
	beforeStarts := watches.startCount(worktree)

	wantErr := errors.New("working tree watch stream failed")
	firstWatch.errs <- wantErr
	h.settle(func() bool {
		mu.Lock()
		logged := len(logs) > 0
		mu.Unlock()
		return logged && h.a.git.workingTreeWatches[worktreeKey] == nil
	})

	mu.Lock()
	gotLogs := append([]string(nil), logs...)
	mu.Unlock()
	if len(gotLogs) != 1 || !strings.Contains(gotLogs[0], wantErr.Error()) {
		t.Fatalf("logs = %v, want 1 log containing %q", gotLogs, wantErr.Error())
	}
	if h.a.git.workingTreeWatches[worktreeKey] != nil {
		t.Fatal("stale working-tree watch entry was not removed after runtime error")
	}

	h.a.reconcileGitWorkingTreeWatches()
	restarted := watches.waitStarts(t, worktree, beforeStarts+1)
	if h.a.git.workingTreeWatches[worktreeKey] == nil {
		t.Fatal("workingTreeWatches entry was not recreated after reconcileGitWorkingTreeWatches")
	}
	if restarted == firstWatch {
		t.Fatal("reconcileGitWorkingTreeWatches did not start a fresh watcher")
	}
}
