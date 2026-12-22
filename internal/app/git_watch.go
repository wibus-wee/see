package app

import (
	"context"
	"errors"
	"path"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"see/internal/git"
	"see/internal/workspace"
)

// gitMetadataDirs are the metadata directories a checkout's status can
// change through: its own index and HEAD, and the refs and worktree list
// it shares with the repository's other checkouts.
type gitMetadataDirs struct {
	gitDir, commonDir string
}

// gitMetadataWatch is one filesystem watch shared by every checkout whose
// metadata lives under the same directory. roots are checkouts whose own
// gitdir it is; commonRoots are checkouts whose shared gitdir it is.
type gitMetadataWatch struct {
	cancel      context.CancelFunc
	roots       map[string]bool
	commonRoots map[string]bool
}

// gitWorkingTreeWatch follows a checkout the workspace watches do not
// cover, normally a linked worktree outside every workspace folder.
type gitWorkingTreeWatch struct {
	cancel context.CancelFunc
}

const gitEventRefreshDelay = 150 * time.Millisecond

// noteGitDirs adopts the metadata locations a status read reported. The
// first read starts watching them; later reads only move the checkout's
// associations when git itself moves, as a worktree repair may.
func (a *App) noteGitDirs(root string, state git.State) {
	if root == "" || state.GitDir == "" || a.wsCtx == nil {
		return
	}
	root = canonicalDiskPath(root)
	dirs := gitMetadataDirs{gitDir: canonicalDiskPath(state.GitDir), commonDir: canonicalDiskPath(state.CommonDir)}
	if dirs.commonDir == "" {
		dirs.commonDir = dirs.gitDir
	}
	if a.git.metadataDirs == nil {
		a.git.metadataDirs = map[string]gitMetadataDirs{}
	}
	if old, ok := a.git.metadataDirs[root]; ok && old != dirs {
		a.dissociateGitMetadata(root, old.gitDir, false)
		a.dissociateGitMetadata(root, old.commonDir, true)
	}
	a.git.metadataDirs[root] = dirs
	a.associateGitMetadata(root, dirs.gitDir, false)
	a.associateGitMetadata(root, dirs.commonDir, true)
}

func (a *App) dissociateGitMetadata(root, dir string, common bool) {
	watch := a.git.metadataWatches[dir]
	if watch == nil {
		return
	}
	if common {
		delete(watch.commonRoots, root)
	} else {
		delete(watch.roots, root)
	}
	if len(watch.roots) == 0 && len(watch.commonRoots) == 0 {
		watch.cancel()
		delete(a.git.metadataWatches, dir)
		a.watchers.remove(watchKindGitMetadata, dir)
	}
}

func (a *App) associateGitMetadata(root, dir string, common bool) {
	if dir == "" {
		return
	}
	watch := a.git.metadataWatches[dir]
	if watch == nil {
		watch = a.startGitMetadataWatch(dir)
		if watch == nil {
			return
		}
		if a.git.metadataWatches == nil {
			a.git.metadataWatches = map[string]*gitMetadataWatch{}
		}
		a.git.metadataWatches[dir] = watch
	}
	if common {
		watch.commonRoots[root] = true
	} else {
		watch.roots[root] = true
	}
}

func (a *App) startGitMetadataWatch(dir string) *gitMetadataWatch {
	watchFilesFn := watchFiles
	if watchFilesFn == nil || a.wsCtx == nil {
		return nil
	}
	a.watchers.stopRetry(watchKindGitMetadata, dir)
	wsCtx := a.wsCtx
	ctx, cancel := context.WithCancel(wsCtx)
	watch := &gitMetadataWatch{
		cancel:      cancel,
		roots:       map[string]bool{},
		commonRoots: map[string]bool{},
	}
	gen := a.gen
	reportFailure := func(err error) {
		a.post.Post(func() {
			if a.gen != gen || ctx.Err() != nil {
				return
			}
			if a.git.metadataWatches[dir] == watch {
				delete(a.git.metadataWatches, dir)
			}
			a.logWarnf("git metadata watch: %v", err)
			a.watchers.setStatus(watchKindGitMetadata, dir, watchFailed, err)
			a.watchers.scheduleRetry(wsCtx, a.post.Post, watchKindGitMetadata, dir, func() {
				if a.gen != gen || a.git.metadataWatches[dir] != nil {
					return
				}
				for checkoutRoot, dirs := range a.git.metadataDirs {
					if dirs.gitDir == dir {
						a.associateGitMetadata(checkoutRoot, dir, false)
					}
					if dirs.commonDir == dir {
						a.associateGitMetadata(checkoutRoot, dir, true)
					}
				}
			})
		})
	}
	a.safeGo("app/git_watch/startGitMetadataWatch", func() {
		hintsOnly := false
		w, err := watchFilesFn(ctx, dir, mygo.FileWatchOptions{
			Recursive: true,
			Ignore:    gitMetadataIgnore,
			Debounce:  100 * time.Millisecond,
			MaxDelay:  500 * time.Millisecond,
		})
		if errors.Is(err, mygo.ErrWatchLimit) {
			a.logf("git metadata watch: too many entries, falling back to hints")
			hintsOnly = true
			w, err = watchFilesFn(ctx, dir, mygo.FileWatchOptions{
				Recursive: true,
				Ignore:    gitMetadataIgnore,
				HintsOnly: true,
				Debounce:  100 * time.Millisecond,
				MaxDelay:  500 * time.Millisecond,
			})
		}
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, context.Canceled) {
				reportFailure(err)
			}
			return
		}
		status := watchActive
		if hintsOnly {
			status = watchHintsOnly
		}
		a.post.Post(func() {
			if a.gen == gen && a.git.metadataWatches[dir] == watch {
				a.watchers.setStatus(watchKindGitMetadata, dir, status, nil)
			}
		})
		defer w.Close()
		for {
			evs, err := w.Next(ctx)
			if err != nil {
				if ctx.Err() == nil && !errors.Is(err, context.Canceled) {
					reportFailure(err)
				}
				return
			}
			a.post.Post(func() {
				if a.gen == gen && a.git.metadataWatches[dir] == watch {
					a.applyGitMetadataEvents(dir, evs)
				}
			})
		}
	})
	return watch
}

// gitMetadataIgnore keeps the metadata watch to the files that can change
// repository state. objects and logs hold most of .git's entries but do
// not decide what status shows by themselves; refs and the small files at
// the metadata root do.
func gitMetadataIgnore(rel string, isDir bool) bool {
	rel = path.Clean(strings.ReplaceAll(rel, "\\", "/"))
	if rel == "." {
		return false
	}
	parts := strings.Split(rel, "/")
	switch parts[0] {
	case "objects", "logs", "hooks", "rr-cache":
		return true
	case "refs":
		return strings.HasSuffix(rel, ".lock")
	case "worktrees":
		return len(parts) > 2
	case "info":
		return len(parts) > 1 && (len(parts) != 2 || parts[1] != "exclude")
	}
	if isDir {
		return true
	}
	switch rel {
	case "HEAD", "index", "packed-refs", "config", "shallow", "commondir", "gitdir",
		"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "REBASE_HEAD", "ORIG_HEAD":
		return false
	}
	return true
}

func (a *App) applyGitMetadataEvents(dir string, evs []mygo.FileEvent) {
	watch := a.git.metadataWatches[dir]
	if watch == nil || len(evs) == 0 {
		return
	}
	roots := map[string]bool{}
	worktreeList, excludes := false, false
	for _, ev := range evs {
		shared := gitMetadataSharedEvent(ev.Path) || gitMetadataSharedEvent(ev.OldPath)
		if shared {
			for root := range watch.commonRoots {
				roots[root] = true
			}
			if gitMetadataRefsEvent(ev.Path) || gitMetadataRefsEvent(ev.OldPath) {
				for root := range watch.roots {
					roots[root] = true
				}
			}
		} else {
			for root := range watch.roots {
				roots[root] = true
			}
		}
		if gitMetadataWorktreeListEvent(ev.Path) || gitMetadataWorktreeListEvent(ev.OldPath) {
			worktreeList = true
		}
		if ev.Path == "info/exclude" || ev.OldPath == "info/exclude" {
			excludes = true
		}
	}
	for root := range roots {
		a.scheduleGitRefresh(root)
	}
	if worktreeList {
		a.markGitWorktreesStale()
		a.syncGitWorktrees()
	}
	if excludes {
		for root := range watch.commonRoots {
			if folder := a.workspaceFolderForDiskPath(root); folder != "" {
				a.rereadIgnoredAt(folder, a.gitCtx(), a.gen)
			}
		}
	}
}

// gitMetadataSharedEvent reports whether a metadata path can belong to
// the repository every checkout shares. refs can also be per-worktree in
// a checkout's own gitdir, which applyGitMetadataEvents adds to the local
// targets. Other metadata, HEAD and the index above all, belongs to the
// one checkout whose gitdir the event came from.
func gitMetadataSharedEvent(rel string) bool {
	rel = path.Clean(strings.ReplaceAll(rel, "\\", "/"))
	if rel == "refs" || strings.HasPrefix(rel, "refs/") || rel == "worktrees" || strings.HasPrefix(rel, "worktrees/") {
		return true
	}
	switch rel {
	case "packed-refs", "config", "shallow", "info/exclude":
		return true
	}
	return false
}

func gitMetadataRefsEvent(rel string) bool {
	rel = path.Clean(strings.ReplaceAll(rel, "\\", "/"))
	return rel == "refs" || strings.HasPrefix(rel, "refs/")
}

func gitMetadataWorktreeListEvent(rel string) bool {
	rel = path.Clean(strings.ReplaceAll(rel, "\\", "/"))
	if rel == "worktrees" {
		return true
	}
	parts := strings.Split(rel, "/")
	return len(parts) == 2 && parts[0] == "worktrees"
}

// reconcileGitMetadataWatches drops metadata associations of checkouts the
// repository list no longer shows, and stops a watch once no checkout uses
// it. The watches themselves belong to the workspace context, so closing
// the workspace stops even one whose checkout never disappears cleanly.
func (a *App) reconcileGitMetadataWatches() {
	valid := map[string]bool{}
	for _, root := range a.workingCopyRoots() {
		valid[canonicalDiskPath(root)] = true
	}
	if a.git.root != "" {
		valid[canonicalDiskPath(a.git.root)] = true
	}
	for root := range a.git.metadataDirs {
		if !valid[root] {
			delete(a.git.metadataDirs, root)
		}
	}
	for dir, watch := range a.git.metadataWatches {
		for root := range watch.roots {
			if !valid[root] {
				delete(watch.roots, root)
			}
		}
		for root := range watch.commonRoots {
			if !valid[root] {
				delete(watch.commonRoots, root)
			}
		}
		if len(watch.roots) == 0 && len(watch.commonRoots) == 0 {
			watch.cancel()
			delete(a.git.metadataWatches, dir)
			a.watchers.remove(watchKindGitMetadata, dir)
		}
	}
}

// reconcileGitWorkingTreeWatches keeps a working-tree watch on each
// checkout the workspace does not contain. Without one, writing a file in
// an outside worktree would produce neither a workspace event nor a Git
// metadata event.
func (a *App) reconcileGitWorkingTreeWatches() {
	valid := map[string]bool{}
	for _, root := range a.workingCopyRoots() {
		root = canonicalDiskPath(root)
		covered := false
		for _, folder := range a.workspaceFolderPaths() {
			if workspace.Within(canonicalDiskPath(folder), root) {
				covered = true
				break
			}
		}
		if !covered {
			valid[root] = true
			if a.git.workingTreeWatches == nil {
				a.git.workingTreeWatches = map[string]*gitWorkingTreeWatch{}
			}
			if a.git.workingTreeWatches[root] == nil {
				a.git.workingTreeWatches[root] = a.startGitWorkingTreeWatch(root)
			}
		}
	}
	for root, watch := range a.git.workingTreeWatches {
		if !valid[root] {
			if watch != nil {
				watch.cancel()
			}
			delete(a.git.workingTreeWatches, root)
			a.watchers.remove(watchKindGitWorkingTree, root)
		}
	}
}

func (a *App) startGitWorkingTreeWatch(root string) *gitWorkingTreeWatch {
	watchFilesFn := watchFiles
	if watchFilesFn == nil || a.wsCtx == nil {
		return nil
	}
	a.watchers.stopRetry(watchKindGitWorkingTree, root)
	wsCtx := a.wsCtx
	ctx, cancel := context.WithCancel(wsCtx)
	watch := &gitWorkingTreeWatch{cancel: cancel}
	gen := a.gen
	reportFailure := func(err error) {
		a.post.Post(func() {
			if a.gen != gen || ctx.Err() != nil {
				return
			}
			if a.git.workingTreeWatches[root] == watch {
				delete(a.git.workingTreeWatches, root)
			}
			a.logWarnf("git working tree watch: %v", err)
			a.watchers.setStatus(watchKindGitWorkingTree, root, watchFailed, err)
			a.watchers.scheduleRetry(wsCtx, a.post.Post, watchKindGitWorkingTree, root, func() {
				if a.gen == gen && a.git.workingTreeWatches[root] == nil {
					a.reconcileGitWorkingTreeWatches()
				}
			})
		})
	}
	a.safeGo("app/git_watch/startGitWorkingTreeWatch", func() {
		ignored := readIgnored(ctx, root)
		ignore := func(rel string, isDir bool) bool {
			return workspace.IgnoredRel(rel) || isDir && ignored.Dir(rel)
		}
		hintsOnly := false
		w, err := watchFilesFn(ctx, root, mygo.FileWatchOptions{
			Recursive: true,
			Ignore:    ignore,
			Debounce:  100 * time.Millisecond,
			MaxDelay:  500 * time.Millisecond,
		})
		if errors.Is(err, mygo.ErrWatchLimit) {
			a.logf("git working tree watch: too many entries, falling back to hints")
			hintsOnly = true
			w, err = watchFilesFn(ctx, root, mygo.FileWatchOptions{
				Recursive: true,
				Ignore:    ignore,
				HintsOnly: true,
				Debounce:  100 * time.Millisecond,
				MaxDelay:  500 * time.Millisecond,
			})
		}
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, context.Canceled) {
				reportFailure(err)
			}
			return
		}
		status := watchActive
		if hintsOnly {
			status = watchHintsOnly
		}
		a.post.Post(func() {
			if a.gen == gen && a.git.workingTreeWatches[root] == watch {
				a.watchers.setStatus(watchKindGitWorkingTree, root, status, nil)
			}
		})
		defer w.Close()
		for {
			evs, err := w.Next(ctx)
			if err != nil {
				if ctx.Err() == nil && !errors.Is(err, context.Canceled) {
					reportFailure(err)
				}
				return
			}
			a.post.Post(func() {
				if a.gen == gen && a.git.workingTreeWatches[root] == watch && len(evs) != 0 {
					a.applyGitWorkingTreeEvents(root, evs)
				}
			})
		}
	})
	return watch
}

func (a *App) applyGitWorkingTreeEvents(root string, evs []mygo.FileEvent) {
	if root == "" || len(evs) == 0 {
		return
	}
	a.scheduleGitRefresh(root)
	a.syncDocumentEvents(root, evs, docSyncOptions{skipWorkspaceCovered: true})
}

// scheduleGitRefresh coalesces filesystem events into one trailing status
// read for the checkout they belong to. User actions still refresh at once;
// this delay exists only for event streams that often arrive in bursts.
func (a *App) scheduleGitRefresh(root string) {
	if root == "" || a.wsCtx == nil {
		return
	}
	key := canonicalDiskPath(root)
	if a.git.refreshTimers == nil {
		a.git.refreshTimers = map[string]*time.Timer{}
	}
	if timer := a.git.refreshTimers[key]; timer != nil {
		timer.Stop()
	}
	gen, scopeSeq := a.gen, a.git.scopeSeq
	var timer *time.Timer
	timer = time.AfterFunc(gitEventRefreshDelay, func() {
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq || a.git.refreshTimers[key] != timer {
				return
			}
			delete(a.git.refreshTimers, key)
			a.refreshGitRootNow(key)
		})
	})
	a.git.refreshTimers[key] = timer
}

func (a *App) cancelScheduledGitRefresh(root string) {
	key := canonicalDiskPath(root)
	if timer := a.git.refreshTimers[key]; timer != nil {
		timer.Stop()
		delete(a.git.refreshTimers, key)
	}
}

func (a *App) refreshGitRootNow(root string) {
	if sameDirectory(root, a.git.root) {
		a.refreshSelectedGit()
		return
	}
	a.refreshGitWorkingCopy(root)
}

// scheduleGitRefreshForWorkspaceEvents sends a workspace change to the
// checkout containing it rather than fanning one file event out to every
// repository and worktree. A change outside every known checkout is not a
// Git status change until discovery itself runs again.
func (a *App) scheduleGitRefreshForWorkspaceEvents(workspaceRoot string, evs []mygo.FileEvent) {
	workspaceRoot = canonicalDiskPath(workspaceRoot)
	roots := map[string]bool{}
	for _, ev := range evs {
		for _, rel := range []string{ev.Path, ev.OldPath} {
			if rel == "" {
				continue
			}
			p, err := workspace.JoinRel(workspaceRoot, rel)
			if err != nil {
				continue
			}
			if root := a.gitCheckoutRootForPath(p); root != "" {
				roots[canonicalDiskPath(root)] = true
				continue
			}
			if ev.IsDir || ev.Op == mygo.FileHint {
				for _, root := range a.workingCopyRoots() {
					if workspace.Within(p, canonicalDiskPath(root)) {
						roots[canonicalDiskPath(root)] = true
					}
				}
			}
		}
	}
	for root := range roots {
		a.scheduleGitRefresh(root)
	}
}

func (a *App) gitCheckoutRootForPath(p string) string {
	best := ""
	for _, root := range a.workingCopyRoots() {
		root = canonicalDiskPath(root)
		if workspace.Within(root, p) && len(root) > len(best) {
			best = root
		}
	}
	return best
}
