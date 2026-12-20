package app

import (
	"os"
	"path/filepath"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/git"
	"see/internal/workspace"
	"see/locales"
)

// gitDirIdentity holds a canonical directory key and an os.FileInfo
// snapshot resolved off the UI thread so render paths can compare
// directories in memory without issuing os.Stat syscalls.
type gitDirIdentity struct {
	key  string
	info os.FileInfo
}

type gitDirIndex struct {
	rootIdentity          gitDirIdentity
	rootIdentityRaw       string
	identities            map[string]gitDirIdentity
	workingCopiesByKey    map[string]*gitWorkingCopy
	workingCopyRootsCache []string
	workingCopyRootsValid bool
	workingCopyRootsKey   workingCopyRootsCacheKey
}

type workingCopyRootsCacheKey struct {
	selectionEnabled   bool
	repositoriesLoaded bool
	repositoriesLen    int
	repositoriesFirst  string
	repositoriesLast   string
	root               string
	worktreesLen       int
	worktreesFirst     string
	worktreesLast      string
	revealedLen        int
	worktreesSeq       uint64
}

func resolveGitDirIdentity(path string) gitDirIdentity {
	if path == "" {
		return gitDirIdentity{}
	}
	clean := filepath.Clean(path)
	key := clean
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		key = resolved
	}
	key = workspace.DiskSpelling(key)
	info, _ := gitStat(key)
	if info == nil && key != clean {
		info, _ = gitStat(clean)
	}
	return gitDirIdentity{key: key, info: info}
}

func resolveGitDirIdentities(paths []string) map[string]gitDirIdentity {
	ids := make(map[string]gitDirIdentity, len(paths))
	for _, p := range paths {
		ids[p] = resolveGitDirIdentity(p)
	}
	return ids
}

func sameGitDirIdentity(a, b gitDirIdentity) bool {
	if a.key == "" || b.key == "" {
		return false
	}
	if a.key == b.key {
		return true
	}
	return a.info != nil && b.info != nil && os.SameFile(a.info, b.info)
}

func (a *App) noteGitDirIdentities(ids map[string]gitDirIdentity) {
	for path, id := range ids {
		a.noteGitDirIdentity(path, id)
	}
}

func (a *App) noteGitDirIdentity(rawPath string, id gitDirIdentity) {
	if rawPath == "" {
		return
	}
	clean := filepath.Clean(rawPath)
	if id.key == "" {
		id.key = clean
	}
	if a.git.dirIndex.identities == nil {
		a.git.dirIndex.identities = map[string]gitDirIdentity{}
	}
	a.git.dirIndex.identities[rawPath] = id
	if clean != rawPath {
		a.git.dirIndex.identities[clean] = id
	}
	if id.key != "" {
		a.git.dirIndex.identities[id.key] = id
	}
}

func (a *App) setGitRoot(root string, id gitDirIdentity) {
	changed := a.git.root != root
	a.git.root = root
	a.git.dirIndex.rootIdentityRaw = root
	if root == "" {
		a.git.dirIndex.rootIdentity = gitDirIdentity{}
	} else {
		if id.key == "" {
			id = a.gitDirIdentityFor(root)
		} else {
			a.noteGitDirIdentity(root, id)
		}
		a.git.dirIndex.rootIdentity = id
	}
	if changed {
		a.invalidateWorkingCopyRoots()
	}
}

func (a *App) gitRootIdentity() gitDirIdentity {
	if a.git.root == "" {
		return gitDirIdentity{}
	}
	if a.git.dirIndex.rootIdentityRaw == a.git.root && a.git.dirIndex.rootIdentity.key != "" {
		return a.git.dirIndex.rootIdentity
	}
	return a.gitDirIdentityFor(a.git.root)
}

func (a *App) lookupGitDirIdentity(path string) (gitDirIdentity, bool) {
	if path == "" {
		return gitDirIdentity{}, false
	}
	if id, ok := a.git.dirIndex.identities[path]; ok && id.key != "" {
		return id, true
	}
	clean := filepath.Clean(path)
	if clean != path {
		if id, ok := a.git.dirIndex.identities[clean]; ok && id.key != "" {
			return id, true
		}
	}
	return gitDirIdentity{key: clean}, false
}

func (a *App) gitDirIdentityFor(path string) gitDirIdentity {
	id, _ := a.lookupGitDirIdentity(path)
	return id
}

// resolveAndNoteGitDirIdentity resolves an unseen directory alias (e.g. macOS
// /var/folders/... when git reported /private/var/folders/...) once and caches
// it so subsequent lookups and UI rebuilds stay O(1) with zero stat calls.
// When the identity index is empty (e.g. direct state mutation in tests), it
// falls back to filepath.Clean with zero syscalls.
func (a *App) resolveAndNoteGitDirIdentity(path string) gitDirIdentity {
	id, ok := a.lookupGitDirIdentity(path)
	if ok || path == "" || len(a.git.dirIndex.identities) == 0 {
		return id
	}
	id = resolveGitDirIdentity(path)
	a.noteGitDirIdentity(path, id)
	return id
}

func (a *App) clearGitWorkingCopies() {
	a.git.workingCopies = nil
	a.git.dirIndex.workingCopiesByKey = nil
	a.git.dirIndex.workingCopyRootsCache = nil
	a.git.dirIndex.workingCopyRootsValid = false
}

func (a *App) gitWorktreeIdentity(index int, path string) gitDirIdentity {
	if index >= 0 && index < len(a.git.worktrees.identities) && a.git.worktrees.identities[index].key != "" {
		if index < len(a.git.worktrees.list) && a.git.worktrees.list[index].Path == path {
			return a.git.worktrees.identities[index]
		}
	}
	return a.gitDirIdentityFor(path)
}

func (a *App) sameGitDir(p, q string) bool {
	if p == "" || q == "" {
		return false
	}
	if p == q {
		return true
	}
	return sameGitDirIdentity(a.gitDirIdentityFor(p), a.gitDirIdentityFor(q))
}

func (a *App) isSelectedGitRoot(root string) bool {
	if root == "" || a.git.root == "" {
		return false
	}
	if root == a.git.root {
		return true
	}
	return sameGitDirIdentity(a.resolveAndNoteGitDirIdentity(root), a.gitRootIdentity())
}

func (a *App) invalidateWorkingCopyRoots() {
	a.git.dirIndex.workingCopyRootsValid = false
}

func (a *App) currentWorkingCopyRootsKey() workingCopyRootsCacheKey {
	key := workingCopyRootsCacheKey{
		selectionEnabled:   a.gitRepositorySelectionEnabled(),
		repositoriesLoaded: a.git.repositoriesLoaded,
		repositoriesLen:    len(a.git.repositories),
		root:               a.git.root,
		worktreesLen:       len(a.git.worktrees.list),
		revealedLen:        len(a.git.worktrees.revealed),
		worktreesSeq:       a.git.worktrees.seq,
	}
	if n := len(a.git.repositories); n > 0 {
		key.repositoriesFirst = a.git.repositories[0]
		key.repositoriesLast = a.git.repositories[n-1]
	}
	if n := len(a.git.worktrees.list); n > 0 {
		key.worktreesFirst = a.git.worktrees.list[0].Path
		key.worktreesLast = a.git.worktrees.list[n-1].Path
	}
	return key
}

type gitWorkingCopy struct {
	changes       []git.Change
	foldedChanges map[string]bool // folders folded in the changes tree, keyed by section:root:path
	counts        [2]map[string]git.FileStat
	selected      map[string]bool
	// conflictedClosed, stagedClosed, and unstagedClosed fold this
	// repository's changes groups, as its header folds them all.
	conflictedClosed, stagedClosed, unstagedClosed bool
	selectionAnchor                                string
	message                                        string
	err                                            string
	loading                                        bool
	pending                                        bool
	read                                           bool
	busy                                           bool
	merging                                        bool
	closed                                         bool
	refreshSeq                                     uint64
	diffSeq                                        uint64
}

func (a *App) showsRepositoryChanges() bool {
	if a.git.branchDiffMode != uncommittedMode {
		return false
	}
	if a.gitRepositorySelectionEnabled() && a.git.repositoriesLoaded && len(a.git.repositories) > 0 {
		return true
	}
	return a.selectedRepositoryHasRevealedWorktrees()
}

// selectedRepositoryHasRevealedWorktrees reports whether the user chose
// another checkout to show beside the one the window opened.
func (a *App) selectedRepositoryHasRevealedWorktrees() bool {
	if len(a.git.worktrees.list) == 0 || len(a.git.worktrees.revealed) == 0 {
		return false
	}
	rootID := a.gitRootIdentity()
	for i, worktree := range a.git.worktrees.list {
		if worktree.Bare || worktree.Prunable {
			continue
		}
		wtID := a.gitWorktreeIdentity(i, worktree.Path)
		if !sameGitDirIdentity(wtID, rootID) && a.git.worktrees.revealsIdentity(worktree.Path, wtID) {
			return true
		}
	}
	return false
}

// workingCopyRoots are the checkouts whose changes the Changes list
// shows: the workspace's repositories, or the selected one, and linked
// worktrees the user chose. Each is read with git status of its own, and
// staged, committed and discarded there.
func (a *App) workingCopyRoots() []string {
	key := a.currentWorkingCopyRootsKey()
	if a.git.dirIndex.workingCopyRootsValid && a.git.dirIndex.workingCopyRootsKey == key {
		return a.git.dirIndex.workingCopyRootsCache
	}
	roots := a.computeWorkingCopyRoots()
	a.git.dirIndex.workingCopyRootsCache = roots
	a.git.dirIndex.workingCopyRootsKey = key
	a.git.dirIndex.workingCopyRootsValid = true
	return roots
}

func (a *App) computeWorkingCopyRoots() []string {
	var roots []string
	if a.gitRepositorySelectionEnabled() && a.git.repositoriesLoaded && len(a.git.repositories) > 0 {
		roots = slices.Clone(a.git.repositories)
	} else if a.git.root != "" {
		roots = []string{a.git.root}
	}
	if len(a.git.worktrees.list) == 0 || len(a.git.worktrees.revealed) == 0 {
		return roots
	}
	rootID := a.gitRootIdentity()
	seenKeys := make(map[string]struct{}, len(roots))
	var seenInfos []os.FileInfo
	for _, root := range roots {
		id := a.gitDirIdentityFor(root)
		if id.key != "" {
			seenKeys[id.key] = struct{}{}
		}
		if id.info != nil {
			seenInfos = append(seenInfos, id.info)
		}
	}
	for i, worktree := range a.git.worktrees.list {
		if worktree.Bare || worktree.Prunable {
			continue
		}
		wtID := a.gitWorktreeIdentity(i, worktree.Path)
		if sameGitDirIdentity(wtID, rootID) || !a.git.worktrees.revealsIdentity(worktree.Path, wtID) {
			continue
		}
		if _, dup := seenKeys[wtID.key]; dup {
			continue
		}
		if wtID.info != nil && slices.ContainsFunc(seenInfos, func(info os.FileInfo) bool { return os.SameFile(info, wtID.info) }) {
			continue
		}
		roots = append(roots, worktree.Path)
		if wtID.key != "" {
			seenKeys[wtID.key] = struct{}{}
		}
		if wtID.info != nil {
			seenInfos = append(seenInfos, wtID.info)
		}
	}
	return roots
}

func gitChangeTabKeyFor(root string, change git.Change, staged, scoped bool) string {
	if change.Conflicted() {
		return gitConflictTabKeyFor(root, change.Path, scoped)
	}
	if scoped {
		return diffTab(root+"\x00"+change.Path, staged)
	}
	return diffTab(change.Path, staged)
}

func (a *App) gitChangeTabKey(root string, change git.Change, staged bool) string {
	if change.Conflicted() {
		return a.gitConflictTabKey(root, change.Path)
	}
	return gitChangeTabKeyFor(root, change, staged, a.workingCopyAt(root) != nil && !a.isSelectedGitRoot(root))
}

// workingCopyAt is the changes group read for the checkout at root, or
// nil when the checkout is read as the repository's own.
func (a *App) workingCopyAt(root string) *gitWorkingCopy {
	if root == "" || len(a.git.workingCopies) == 0 {
		return nil
	}
	if workingCopy, ok := a.git.workingCopies[root]; ok {
		return workingCopy
	}
	id := a.resolveAndNoteGitDirIdentity(root)
	if id.key != "" {
		if workingCopy, ok := a.git.dirIndex.workingCopiesByKey[id.key]; ok {
			return workingCopy
		}
	}
	if id.info != nil || len(a.git.workingCopies) != len(a.git.dirIndex.workingCopiesByKey) {
		for candidate, workingCopy := range a.git.workingCopies {
			if sameGitDirIdentity(a.gitDirIdentityFor(candidate), id) {
				return workingCopy
			}
		}
	}
	return nil
}

func (a *App) gitWorkingCopiesNavigator() {
	// The changes list groups the repository's checkouts, so the list is
	// read here as in the Repositories section.
	a.syncGitWorktrees()
	changes := func() {
		count := 0
		for _, workingCopy := range a.git.workingCopies {
			count += len(workingCopy.changes)
		}
		ui.Column().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			a.gitSectionHeader(locales.MsgChanges(), count, &a.git.changesClosed, func() {
				if a.git.root != "" {
					a.branchDiffModePicker()
					if a.git.syncing != "" {
						ui.Spinner().Style(s.FontSize(10)).Tooltip(a.git.syncing)
					}
					workingCopy := a.workingCopyAt(a.git.root)
					if workingCopy == nil || !workingCopy.busy {
						a.syncButtons()
					}
				}
				a.gitChangesViewButton()
				tip := locales.MsgRefreshStatus()
				if a.hasRemote() {
					tip = locales.MsgFetchAndRefreshStatus()
				}
				busy := a.git.busy
				if workingCopy := a.workingCopyAt(a.git.root); workingCopy != nil {
					busy = busy || workingCopy.busy
				}
				glyphButton(icons.Refresh, locales.MsgRefresh(), tip, false, busy).OnClick(func() {
					if a.git.root != "" && a.hasRemote() {
						a.fetchAndRefresh()
					} else if a.git.root != "" {
						a.refreshGit()
					}
					a.refreshGitWorkingCopies()
				})
			})
			if a.git.changesClosed {
				return
			}
			ui.ScrollView().Key("git-changes-tree").Style(s.Grow(1), s.Width(s.Fill)).TrackScroll(a.gitChangesScroll()).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(gitSidebarRepositoryGap)).Children(func() {
					for _, root := range a.workingCopyRoots() {
						workingCopy := a.workingCopyAt(root)
						if workingCopy != nil {
							a.gitWorkingCopyGroup(root, workingCopy, 1)
						}
					}
				})
			})
		})
	}
	history := func() {
		a.gitHistoryHeader()
		if !a.git.historyClosed {
			if a.git.root == "" {
				ui.Text(locales.GitSelectRepositoryToSeeChanges()).Style(s.FontSize(a.sidebarFontSize), s.TextColor(mutedColor), s.Padding(8, sidebarInset))
			} else {
				a.historyNavigator()
			}
		}
	}
	a.layoutGitSections(&a.git.split, changes, history, func() { a.gitRepositoriesSection() })
}

func (a *App) gitWorkingCopyGroup(root string, workingCopy *gitWorkingCopy, level int) {
	staged, unstaged := 0, 0
	for _, change := range workingCopy.changes {
		if gitChangeInSection(change, true) {
			staged++
		}
		if gitChangeInSection(change, false) {
			unstaged++
		}
	}
	selectedCheckout := a.isSelectedGitRoot(root)
	worktree, isWorktree := a.gitWorktreeAt(root)
	label := a.gitRepositoryLabel(root)
	icon := icons.Git
	if isWorktree {
		label = filepath.Base(worktree.Path)
		if worktree.Branch != "" {
			label += " " + worktree.Branch
		} else if short := worktree.ShortHead(); short != "" {
			label += " " + short
		}
		icon = icons.Worktree
	}
	ui.Column().Key("changes-repository:" + root).Style(s.Width(s.Fill)).Children(func() {
		// TODO(mygo 1.0): repoDisclosure no longer takes a context: give the key to the element it makes with .Key
		a.repoDisclosure(level, label, icon, workingCopy.closed, func() {
			workingCopy.closed = !workingCopy.closed
		}, func() {
			busy := workingCopy.busy || selectedCheckout && a.git.busy
			if isWorktree {
				// A worktree's own actions stay reachable while its
				// changes are folded.
				current := selectedCheckout
				glyphButton(icons.GitOpen, locales.GitWorktreeOpen(), locales.GitWorktreeOpen(), false, current).OnClick(func() {
					a.openGitWorktree(worktree.Path)
				})
				glyphButton(icons.Trash, locales.GitWorktreeRemove(), locales.GitWorktreeRemove(), false, busy || current).OnClick(func() {
					a.confirmRemoveGitWorktree(worktree)
				})
				return
			}
			if workingCopy.closed {
				return
			}
			if selectedCheckout && len(workingCopy.changes) > 0 {
				glyphButton(icons.Stash, locales.MsgStash(), locales.MsgStash(), false, busy || a.git.stashing).OnClick(a.beginStash)
			}
		})
		if workingCopy.closed {
			return
		}
		conflicts := 0
		for _, change := range workingCopy.changes {
			if change.Conflicted() {
				conflicts++
			}
		}
		a.gitWorkingCopyCommitBar(root, workingCopy, staged, conflicts > 0, level)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if workingCopy.err != "" {
			ui.Text(workingCopy.err).Style(s.FontSize(11), s.TextColor(mutedColor), s.Padding(4, sidebarInset, 0, gitFoldInset(level)))
		}
		if selectedCheckout && a.git.stashing {
			a.stashBar(level)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if workingCopy.loading && len(workingCopy.changes) == 0 {
			ui.Row().Style(s.Height(a.sidebarRowHeight), s.Padding(0, sidebarInset, 0, gitFoldInset(level)+gitSidebarTreeIndent), s.Gap(5)).Children(func() {
				ui.Spinner().Style(s.FontSize(10))
				ui.Text(locales.GitRefreshingChanges()).Style(s.FontSize(a.sidebarFontSize), s.TextColor(mutedColor))
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(workingCopy.changes) == 0 && !workingCopy.loading && workingCopy.err == "" {
			ui.Text(locales.MsgNoChanges()).Style(s.FontSize(a.sidebarFontSize), s.TextColor(mutedColor), s.Padding(gitSidebarEmptyInset, sidebarInset, 0, gitFoldInset(level)+gitSidebarTreeIndent), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
		}
		busy := workingCopy.busy || selectedCheckout && a.git.busy
		rowInset := gitFoldRowInset(level + 1)
		if conflicts > 0 {
			a.gitSection("git-section:"+root+":conflicted", gitConflictText("gitConflictedFiles"), conflicts, &workingCopy.conflictedClosed, level+1, nil)
			if !workingCopy.conflictedClosed {
				a.gitChangeRows(root, workingCopy, selectedCheckout, workingCopy.changes, gitChangeTreeSection{conflicted: true}, rowInset)
			}
		}
		if staged > 0 {
			a.gitSection("git-section:"+root+":staged", locales.MsgStagedChanges(), staged, &workingCopy.stagedClosed, level+1, func() {
				a.gitSectionActions(root, workingCopy, workingCopy.changes, true, busy)
			})
			if !workingCopy.stagedClosed {
				a.gitWorkingCopyRows(root, workingCopy, selectedCheckout, true, rowInset)
			}
		}
		if unstaged > 0 {
			a.gitSection("git-section:"+root+":unstaged", locales.MsgUnstagedChanges(), unstaged, &workingCopy.unstagedClosed, level+1, func() {
				a.gitSectionActions(root, workingCopy, workingCopy.changes, false, busy)
			})
			if !workingCopy.unstagedClosed {
				a.gitWorkingCopyRows(root, workingCopy, selectedCheckout, false, rowInset)
			}
		}
		if selectedCheckout {
			a.stashRows(level + 1)
		}
	})
}

// gitCheckoutAt names any usable checkout of the selected repository at
// root, including its main checkout when the window opened a linked one.
func (a *App) gitCheckoutAt(root string) (git.Worktree, bool) {
	if root == "" || len(a.git.worktrees.list) == 0 {
		return git.Worktree{}, false
	}
	id := a.resolveAndNoteGitDirIdentity(root)
	if len(a.git.worktrees.activeByKey) > 0 {
		if worktree, ok := a.git.worktrees.activeByKey[id.key]; ok {
			return worktree, true
		}
		if id.info == nil {
			return git.Worktree{}, false
		}
	}
	for i, worktree := range a.git.worktrees.list {
		if worktree.Bare || worktree.Prunable {
			continue
		}
		if sameGitDirIdentity(a.gitWorktreeIdentity(i, worktree.Path), id) {
			return worktree, true
		}
	}
	return git.Worktree{}, false
}

// gitWorktreeAt names the linked worktree of the selected repository at
// root, and whether a worktree is there rather than the repository itself.
func (a *App) gitWorktreeAt(root string) (git.Worktree, bool) {
	worktree, ok := a.gitCheckoutAt(root)
	if !ok || worktree.Main {
		return git.Worktree{}, false
	}
	return worktree, true
}

func (a *App) gitWorkingCopyRows(root string, workingCopy *gitWorkingCopy, selectedCheckout, staged bool, rowInset float32) {
	a.gitChangeRows(root, workingCopy, selectedCheckout, workingCopy.changes, gitChangeTreeSection{staged: staged}, rowInset)
}

func (a *App) reconcileGitWorkingCopies() {
	a.git.worktrees.rebuildActiveIndex(a)
	a.invalidateWorkingCopyRoots()
	if !a.gitRepositorySelectionEnabled() && !a.selectedRepositoryHasRevealedWorktrees() {
		a.clearGitWorkingCopies()
		a.reconcileGitMetadataWatches()
		a.reconcileGitWorkingTreeWatches()
		return
	}
	roots := a.workingCopyRoots()
	workingCopies := make(map[string]*gitWorkingCopy, len(roots))
	workingCopiesByKey := make(map[string]*gitWorkingCopy, len(roots))
	for _, root := range roots {
		workingCopy := a.workingCopyAt(root)
		if workingCopy == nil {
			workingCopy = &gitWorkingCopy{}
		}
		workingCopies[root] = workingCopy
		if key := a.gitDirIdentityFor(root).key; key != "" {
			workingCopiesByKey[key] = workingCopy
		}
	}
	a.git.workingCopies = workingCopies
	a.git.dirIndex.workingCopiesByKey = workingCopiesByKey
	// The selected repository's own changes are already read with its
	// status; a group created for it shows them at once rather than after
	// the next refresh.
	if workingCopy := a.workingCopyAt(a.git.root); workingCopy != nil && !workingCopy.loading {
		workingCopy.changes, workingCopy.counts, workingCopy.merging = a.git.changes, a.git.counts, a.git.merging
	}
	a.reconcileGitMetadataWatches()
	a.reconcileGitWorkingTreeWatches()
}

func (a *App) updateGitWorkingCopy(root string, state git.State, err error, counting bool) {
	workingCopy := a.workingCopyAt(root)
	if workingCopy == nil {
		return
	}
	workingCopy.refreshSeq++
	workingCopy.loading = false
	workingCopy.read = true
	workingCopy.changes, workingCopy.merging = state.Changes, state.Merging
	workingCopy.err = ""
	if err != nil {
		workingCopy.err = err.Error()
	} else {
		a.refreshGitWorkingDiffs(root, state.Changes)
	}
	if counting || len(state.Changes) == 0 {
		workingCopy.counts = [2]map[string]git.FileStat{state.Staged, state.Unstaged}
	}
	workingCopy.pruneSelection()
}

// refreshUnreadGitWorkingCopies reads the groups discovery has not read
// yet. Selection refreshes only its own repository; this is how the first
// scan still populates the repositories beside it without rereading them
// on every later selection.
func (a *App) refreshUnreadGitWorkingCopies() {
	if !a.showsRepositoryChanges() {
		return
	}
	for _, root := range a.workingCopyRoots() {
		if a.isSelectedGitRoot(root) {
			continue
		}
		if workingCopy := a.workingCopyAt(root); workingCopy != nil && !workingCopy.read {
			a.refreshGitWorkingCopy(root)
		}
	}
}

func (a *App) refreshGitWorkingCopies() {
	if !a.showsRepositoryChanges() {
		return
	}
	for _, root := range a.workingCopyRoots() {
		if !a.isSelectedGitRoot(root) {
			a.refreshGitWorkingCopy(root)
		}
	}
}

func (a *App) refreshGitWorkingCopy(root string) {
	a.cancelScheduledGitRefresh(root)
	workingCopy := a.workingCopyAt(root)
	if workingCopy == nil || a.wsCtx == nil {
		return
	}
	if workingCopy.loading {
		workingCopy.pending = true
		return
	}
	workingCopy.loading = true
	workingCopy.refreshSeq++
	seq, gen, ctx := workingCopy.refreshSeq, a.gen, a.gitCtx()
	counting := a.navigator.Get() == navGit && !a.sidebarOff.Get()
	a.safeGo("app/git_working_copies/refreshGitWorkingCopy", func() {
		state, err := git.Sync(ctx, root, counting)
		rootID := resolveGitDirIdentity(root)
		var stateRootID gitDirIdentity
		if state.Root != "" && state.Root != root {
			stateRootID = resolveGitDirIdentity(state.Root)
		}
		a.post.Post(func() {
			if a.gen != gen || a.workingCopyAt(root) != workingCopy || workingCopy.refreshSeq != seq {
				return
			}
			a.noteGitDirIdentity(root, rootID)
			if stateRootID.key != "" {
				a.noteGitDirIdentity(state.Root, stateRootID)
			}
			workingCopy.loading = false
			workingCopy.read = true
			defer bumpGitView(a.git.viewRevision)
			a.noteGitDirs(state.Root, state)
			workingCopy.changes, workingCopy.merging = state.Changes, state.Merging
			workingCopy.err = ""
			if err != nil {
				workingCopy.err = err.Error()
				a.markGitWorktreesStale()
				a.syncGitWorktrees()
			} else {
				a.refreshGitWorkingDiffs(root, state.Changes)
			}
			if counting || len(state.Changes) == 0 {
				workingCopy.counts = [2]map[string]git.FileStat{state.Staged, state.Unstaged}
			}
			workingCopy.pruneSelection()
			if workingCopy.pending {
				workingCopy.pending = false
				a.refreshGitWorkingCopy(root)
			}
		})
	})
}

func (a *App) runGitWorkingCopyAction(root string, args ...string) {
	a.runGitWorkingCopyActions(root, [][]string{args})
}

// runGitWorkingCopyActions is gitActions for one of the listed
// checkouts: the commands run there in order, stopping at the first
// failure.
func (a *App) runGitWorkingCopyActions(root string, steps [][]string) {
	workingCopy := a.workingCopyAt(root)
	if root == "" || workingCopy == nil || workingCopy.busy || len(steps) == 0 || a.wsCtx == nil {
		return
	}
	active := a.isSelectedGitRoot(root)
	if active && a.git.busy {
		return
	}
	a.setGitWorkingCopyBusy(workingCopy, true)
	workingCopy.refreshSeq++
	workingCopy.loading = false
	workingCopy.diffSeq++
	if active {
		a.setGitBusy(true)
	}
	ctx, gen := a.gitCtx(), a.gen
	a.safeGo("app/git_working_copies/runGitWorkingCopyActions", func() {
		var err error
		for _, args := range steps {
			if _, err = git.Command(ctx, root, args...); err != nil {
				break
			}
		}
		a.post.Post(func() {
			if a.gen != gen || a.workingCopyAt(root) != workingCopy {
				return
			}
			a.setGitWorkingCopyBusy(workingCopy, false)
			workingCopy.refreshSeq++
			workingCopy.loading = false
			workingCopy.diffSeq++
			if root == a.git.root {
				a.setGitBusy(false)
				a.git.diffSeq++
			}
			if err != nil {
				a.fail(locales.MsgGit() + err.Error())
			} else if steps[len(steps)-1][0] == "commit" {
				workingCopy.message = ""
				a.flash(locales.MsgCommitted(committedSubject(steps)))
			}
			if root == a.git.root {
				a.refreshGit()
			} else {
				a.refreshGitWorkingCopy(root)
			}
		})
	})
}

func (a *App) stageGitWorkingCopyChanges(root string, staged bool, changes []git.Change) {
	var paths []string
	for _, change := range changes {
		if change.Conflicted() {
			continue
		}
		paths = append(paths, change.Path)
		if change.OldPath != "" {
			paths = append(paths, change.OldPath)
		}
	}
	if len(paths) == 0 {
		return
	}
	if staged {
		a.runGitWorkingCopyAction(root, append([]string{"reset", "-q", "--"}, paths...)...)
	} else {
		a.runGitWorkingCopyAction(root, append([]string{"add", "--"}, paths...)...)
	}
}

func (a *App) stageAllGitWorkingCopyChanges(root string, staged bool) {
	workingCopy := a.workingCopyAt(root)
	if workingCopy == nil {
		return
	}
	a.stageGitWorkingCopyChanges(root, staged, gitChangesInSection(workingCopy.changes, staged))
}

func (a *App) discardGitWorkingCopyChange(root string, change git.Change) {
	a.discardGitWorkingCopyChanges(root, []git.Change{change})
}

func (a *App) discardGitWorkingCopyChanges(root string, changes []git.Change) {
	workingCopy := a.workingCopyAt(root)
	if root == "" || workingCopy == nil || workingCopy.busy || a.deleteConfirm.Get() != nil {
		return
	}
	paths := make([]string, len(changes))
	for i, change := range changes {
		path := workspace.DocPath(a.root, a.realRoot, filepath.Join(root, filepath.FromSlash(change.Path)))
		paths[i] = path
		if doc := a.docs[path]; doc != nil && doc.buf != nil && doc.buf.Modified() {
			a.fail(locales.MsgSaveOrCloseTheFileSUnsavedEdits())
			return
		}
	}
	message := locales.DiscardFilesQuestion(len(changes))
	if len(changes) == 1 {
		message = locales.DiscardFileQuestion(changes[0].Path)
		if changes[0].Index == '?' {
			message = locales.TrashUntrackedQuestion(changes[0].Path)
		}
	}
	q := &confirmation{message: message}
	q.actions = []action{
		{locales.DiscardChanges(), func() {
			if a.deleteConfirm.Get() != q || workingCopy.busy || a.workingCopyAt(root) != workingCopy {
				return
			}
			a.deleteConfirm.Set(nil)
			for i := range changes {
				if doc := a.docs[paths[i]]; doc != nil && doc.buf != nil && doc.buf.Modified() {
					a.fail(locales.MsgSaveOrCloseTheFileSUnsavedEdits())
					return
				}
			}
			active := root == a.git.root
			if active && a.git.busy {
				return
			}
			a.setGitWorkingCopyBusy(workingCopy, true)
			workingCopy.refreshSeq++
			workingCopy.loading = false
			workingCopy.diffSeq++
			if active {
				a.setGitBusy(true)
			}
			ctx, gen, trash := a.gitCtx(), a.gen, a.host.TrashItem
			a.safeGo("app/git_working_copies/discardGitWorkingCopyChanges", func() {
				var firstErr error
				for i, change := range changes {
					var err error
					if change.Index == '?' {
						err = trash(paths[i])
					} else {
						_, err = git.Command(ctx, root, "restore", "--worktree", "--", change.Path)
					}
					if err != nil && firstErr == nil {
						firstErr = err
					}
					path := paths[i]
					a.post.Post(func() {
						if a.gen != gen || a.workingCopyAt(root) != workingCopy || err != nil {
							return
						}
						if change.Index == '?' {
							a.removed(path)
						} else if doc := a.docs[path]; doc != nil {
							a.reloadDoc(doc)
						}
						a.refreshDir(filepath.Dir(path))
					})
				}
				a.post.Post(func() {
					if a.gen != gen || a.workingCopyAt(root) != workingCopy {
						return
					}
					a.setGitWorkingCopyBusy(workingCopy, false)
					workingCopy.refreshSeq++
					workingCopy.loading = false
					workingCopy.diffSeq++
					if root == a.git.root {
						a.setGitBusy(false)
						a.git.diffSeq++
					}
					if firstErr != nil {
						a.fail(locales.MsgCouldNotDiscardGitChanges() + firstErr.Error())
					} else {
						a.quick.files, a.quick.err = nil, nil
						a.filter.forQuery = ""
					}
					if root == a.git.root {
						a.refreshGit()
					} else {
						a.refreshGitWorkingCopy(root)
					}
				})
			})
		}},
		{locales.Cancel(), func() {
			if a.deleteConfirm.Get() == q {
				a.deleteConfirm.Set(nil)
			}
		}},
	}
	a.deleteConfirm.Set(q)
}

func (g *gitWorkingCopy) changeKeys() []string {
	var keys []string
	for _, staged := range []bool{true, false} {
		for _, change := range g.changes {
			if gitChangeInSection(change, staged) {
				keys = append(keys, gitChangeKey(staged, change.Path))
			}
		}
	}
	return keys
}

func (g *gitWorkingCopy) pruneSelection() {
	valid := make(map[string]bool)
	for _, key := range g.changeKeys() {
		valid[key] = true
	}
	for key := range g.selected {
		if !valid[key] {
			delete(g.selected, key)
		}
	}
	if !valid[g.selectionAnchor] {
		g.selectionAnchor = ""
	}
}

func (g *gitWorkingCopy) selectChange(key string, mods ui.Modifiers) {
	if mods&ui.Shift != 0 && g.selectionAnchor != "" {
		keys := g.changeKeys()
		start, end := -1, -1
		for i, item := range keys {
			if item == g.selectionAnchor {
				start = i
			}
			if item == key {
				end = i
			}
		}
		if start >= 0 && end >= 0 {
			if mods&(ui.Cmd|ui.Ctrl) == 0 {
				g.selected = make(map[string]bool)
			}
			if g.selected == nil {
				g.selected = make(map[string]bool)
			}
			if start > end {
				start, end = end, start
			}
			for _, item := range keys[start : end+1] {
				g.selected[item] = true
			}
			return
		}
	}
	if mods&(ui.Cmd|ui.Ctrl) == 0 {
		g.selected = make(map[string]bool)
	}
	if g.selected == nil {
		g.selected = make(map[string]bool)
	}
	if mods&(ui.Cmd|ui.Ctrl) != 0 && g.selected[key] {
		delete(g.selected, key)
	} else {
		g.selected[key] = true
	}
	g.selectionAnchor = key
}
