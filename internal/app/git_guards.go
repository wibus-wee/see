package app

import (
	"see/internal/git"
	"see/internal/workspace"
)

// gitCheckoutLock tracks busy ownership and generation tokens for a single Git
// checkout mutation across both single-repo and multi-worktree code paths.
type gitCheckoutLock struct {
	root        string
	workingCopy *gitWorkingCopy
	selected    bool
	gen         int
	scopeSeq    uint64
}

type validatedGitChange struct {
	change  git.Change
	docPath string
}

// gitRootMatchesSelected reports whether root names the active repository
// checkout, matching across symlinks via canonical directory identity.
func (a *App) gitRootMatchesSelected(root string) bool {
	if root == "" || a.git.root == "" {
		return false
	}
	return a.isSelectedGitRoot(root) || sameDirectory(root, a.git.root)
}

// isGitCheckoutBusy reports whether root (or the selected repository when root
// resolves to it) already has an in-flight Git mutation.
func (a *App) isGitCheckoutBusy(root string) bool {
	if root == "" {
		return false
	}
	if workingCopy := a.workingCopyAt(root); workingCopy != nil && workingCopy.busy {
		return true
	}
	return a.gitRootMatchesSelected(root) && a.git.busy
}

// beginGitCheckoutOp acquires busy flags for root using canonical directory
// matching and captures generation guards for async completion.
func (a *App) beginGitCheckoutOp(root string) (gitCheckoutLock, bool) {
	if root == "" || a.wsCtx == nil || a.isGitCheckoutBusy(root) {
		return gitCheckoutLock{}, false
	}
	lock := gitCheckoutLock{
		root:        root,
		workingCopy: a.workingCopyAt(root),
		selected:    a.gitRootMatchesSelected(root),
		gen:         a.gen,
		scopeSeq:    a.git.scopeSeq,
	}
	if lock.workingCopy != nil {
		a.setGitWorkingCopyBusy(lock.workingCopy, true)
		lock.workingCopy.refreshSeq++
		lock.workingCopy.loading = false
		lock.workingCopy.diffSeq++
	}
	if lock.selected {
		a.setGitBusy(true)
	}
	return lock, true
}

// gitCheckoutOpCurrent reports whether the workspace and checkout scope are
// still the same as when lock was acquired.
func (a *App) gitCheckoutOpCurrent(lock gitCheckoutLock) bool {
	if a.gen != lock.gen {
		return false
	}
	if lock.selected && a.git.scopeSeq != lock.scopeSeq {
		return false
	}
	if lock.workingCopy != nil {
		return a.workingCopyAt(lock.root) == lock.workingCopy
	}
	return a.gitRootMatchesSelected(lock.root)
}

// endGitCheckoutOp releases the exact busy flags acquired by beginGitCheckoutOp
// without relying on raw string equality against a.git.root.
func (a *App) endGitCheckoutOp(lock gitCheckoutLock, bumpDiff bool) {
	if lock.workingCopy != nil {
		a.setGitWorkingCopyBusy(lock.workingCopy, false)
		lock.workingCopy.refreshSeq++
		lock.workingCopy.loading = false
		if bumpDiff {
			lock.workingCopy.diffSeq++
		}
	}
	if lock.selected {
		a.setGitBusy(false)
		if bumpDiff {
			a.git.diffSeq++
		}
	}
}

// refreshGitCheckout refreshes whichever status view owns lock.root.
func (a *App) refreshGitCheckout(lock gitCheckoutLock) {
	if lock.selected || a.gitRootMatchesSelected(lock.root) {
		a.refreshGit()
		return
	}
	if lock.workingCopy != nil {
		lock.workingCopy.refreshSeq++
		lock.workingCopy.loading = false
		a.refreshGitWorkingCopy(lock.root)
	}
}

// gitCheckoutDocPath validates a repository-relative path with gitFilePath and
// maps it into the app's document path space.
func (a *App) gitCheckoutDocPath(root, rel string) (string, bool) {
	joined, ok := gitFilePath(root, rel)
	if !ok {
		return "", false
	}
	return workspace.DocPath(a.root, a.realRoot, joined), true
}

// dirtyDocsInCheckout returns open modified (or actively saving) documents that
// live inside checkoutRoot, matching across symlinks.
func (a *App) dirtyDocsInCheckout(checkoutRoot string) []*doc {
	if checkoutRoot == "" {
		return nil
	}
	var dirty []*doc
	for _, d := range a.docs {
		if d == nil || d.untitled || d.buf == nil {
			continue
		}
		if !d.buf.Modified() && !d.saving {
			continue
		}
		if withinDiskPath(checkoutRoot, d.path) {
			dirty = append(dirty, d)
		}
	}
	return dirty
}

// hasDirtyDocAtPath reports whether any open document matching path (including
// through symlinks) has unsaved edits or an active save.
func (a *App) hasDirtyDocAtPath(path string) bool {
	for _, d := range a.matchingOpenDocs(path) {
		if d != nil && (d.saving || d.buf != nil && d.buf.Modified()) {
			return true
		}
	}
	return false
}

// validateDiscardChanges validates every change path with gitFilePath and
// checks whether any matching open document is dirty. Returns (nil, false, dirty)
// when validation fails or a target document is dirty.
func (a *App) validateDiscardChanges(root string, changes []git.Change) (validated []validatedGitChange, ok bool, dirty bool) {
	if root == "" || len(changes) == 0 {
		return nil, false, false
	}
	validated = make([]validatedGitChange, 0, len(changes))
	for _, ch := range changes {
		docPath, valid := a.gitCheckoutDocPath(root, ch.Path)
		if !valid {
			return nil, false, false
		}
		if a.hasDirtyDocAtPath(docPath) {
			return nil, false, true
		}
		validated = append(validated, validatedGitChange{change: ch, docPath: docPath})
	}
	return validated, true, false
}

// lockConflictSavePath registers a canonical path lock so concurrent editor
// saves cannot race with an in-flight merge conflict resolution in any
// worktree.
func (a *App) lockConflictSavePath(path string) string {
	key := canonicalPathForMatch(path)
	if key == "" {
		return ""
	}
	if a.git.resolvingPaths == nil {
		a.git.resolvingPaths = map[string]int{}
	}
	a.git.resolvingPaths[key]++
	return key
}

func (a *App) unlockConflictSavePath(key string) {
	if key == "" || a.git.resolvingPaths == nil {
		return
	}
	if a.git.resolvingPaths[key] <= 1 {
		delete(a.git.resolvingPaths, key)
	} else {
		a.git.resolvingPaths[key]--
	}
}

func (a *App) isConflictSaveLocked(path string) bool {
	if path == "" {
		return false
	}
	canon := canonicalPathForMatch(path)
	if a.git.resolvingPath != "" && (a.git.resolvingPath == path || canonicalPathForMatch(a.git.resolvingPath) == canon) {
		return true
	}
	return len(a.git.resolvingPaths) > 0 && a.git.resolvingPaths[canon] > 0
}

func (a *App) clearConflictSaveLocks() {
	a.git.resolvingPath = ""
	a.git.resolvingPaths = nil
}
