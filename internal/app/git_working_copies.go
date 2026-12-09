package app

import (
	"path/filepath"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/git"
	"see/internal/workspace"
	"see/locales"
)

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
	// closedSet records that closed was decided, so a checkout that is
	// not the one showing starts folded while its own is decided too.
	closedSet  bool
	refreshSeq uint64
	diffSeq    uint64
}

// closedByDefault reports whether the checkout at root starts folded in
// the Changes list: other checkouts of the selected repository do, so
// that the changes the window shows, and those of repositories it
// discovered, stay the ones in the way.
func (a *App) workingCopyClosedByDefault(root string) bool {
	if sameDirectory(root, a.git.root) || len(a.git.worktrees.list) < 2 {
		return false
	}
	for _, repository := range a.git.repositories {
		if sameDirectory(repository, root) {
			return false
		}
	}
	return true
}

func (a *App) showsRepositoryChanges() bool {
	if a.git.branchDiffMode != uncommittedMode {
		return false
	}
	if a.gitRepositorySelectionEnabled() && a.git.repositoriesLoaded && len(a.git.repositories) > 0 {
		return true
	}
	return a.selectedRepositoryHasWorktrees()
}

// selectedRepositoryHasWorktrees reports whether the changes list has
// more than the repository's own checkout to show.
func (a *App) selectedRepositoryHasWorktrees() bool {
	for _, worktree := range a.git.worktrees.list {
		if !worktree.Main && !worktree.Bare && !worktree.Prunable {
			return true
		}
	}
	return false
}

// workingCopyRoots are the checkouts whose changes the Changes list
// shows: the workspace's repositories, or the selected one, and the
// worktrees added to it. Each is read with git status of its own, and
// staged, committed and discarded there.
func (a *App) workingCopyRoots() []string {
	var roots []string
	if a.gitRepositorySelectionEnabled() && a.git.repositoriesLoaded && len(a.git.repositories) > 0 {
		roots = slices.Clone(a.git.repositories)
	} else if a.git.root != "" {
		roots = []string{a.git.root}
	}
	for _, worktree := range a.git.worktrees.list {
		if worktree.Bare || worktree.Prunable || sameDirectory(worktree.Path, a.git.root) {
			continue
		}
		if !slices.ContainsFunc(roots, func(root string) bool { return sameDirectory(root, worktree.Path) }) {
			roots = append(roots, worktree.Path)
		}
	}
	return roots
}

func (a *App) gitChangeTabKey(root string, change git.Change, staged bool) string {
	if change.Conflicted() {
		return a.gitConflictTabKey(root, change.Path)
	}
	if a.workingCopyAt(root) != nil && !sameDirectory(root, a.git.root) {
		return diffTab(root+"\x00"+change.Path, staged)
	}
	return diffTab(change.Path, staged)
}

// workingCopyAt is the changes group read for the checkout at root, or
// nil when the checkout is read as the repository's own.
func (a *App) workingCopyAt(root string) *gitWorkingCopy {
	if workingCopy, ok := a.git.workingCopies[root]; ok {
		return workingCopy
	}
	for candidate, workingCopy := range a.git.workingCopies {
		if sameDirectory(candidate, root) {
			return workingCopy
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
			ui.ScrollView().Key("git-changes-tree").Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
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
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.GitSelectRepositoryToSeeChanges()).Style(s.FontSize(gitSidebarRowLabelSize), s.TextColor(colors().Muted), s.Padding(8, sidebarInset))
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
	if !workingCopy.closedSet {
		workingCopy.closed, workingCopy.closedSet = a.workingCopyClosedByDefault(root), true
	}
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
			busy := workingCopy.busy || root == a.git.root && a.git.busy
			if isWorktree {
				// A worktree's own actions stay reachable while its
				// changes are folded.
				current := sameDirectory(worktree.Path, a.git.root)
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
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			if root == a.git.root && len(workingCopy.changes) > 0 && glyphButton(icons.Stash, locales.MsgStash(), locales.MsgStash(), false, busy || a.git.stashing).Clicked() {
				a.beginStash()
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
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(workingCopy.err).Style(s.FontSize(11), s.TextColor(colors().Muted), s.Padding(4, sidebarInset, 0, gitFoldInset(level)))
		}
		if root == a.git.root && a.git.stashing {
			a.stashBar(level)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if workingCopy.loading && len(workingCopy.changes) == 0 {
			ui.Row().Style(s.Height(gitSidebarRowHeight), s.Padding(0, sidebarInset, 0, gitFoldInset(level)+gitSidebarTreeIndent), s.Gap(5)).Children(func() {
				ui.Spinner().Style(s.FontSize(10))
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.GitRefreshingChanges()).Style(s.FontSize(gitSidebarRowLabelSize), s.TextColor(colors().Muted))
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(workingCopy.changes) == 0 && !workingCopy.loading && workingCopy.err == "" {
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.MsgNoChanges()).Style(s.FontSize(gitSidebarRowLabelSize), s.TextColor(colors().Muted), s.Padding(gitSidebarEmptyInset, sidebarInset, 0, gitFoldInset(level)+gitSidebarTreeIndent), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
		}
		busy := workingCopy.busy || root == a.git.root && a.git.busy
		rowInset := gitFoldRowInset(level + 1)
		if conflicts > 0 {
			a.gitSection("git-section:"+root+":conflicted", gitConflictText("gitConflictedFiles"), conflicts, &workingCopy.conflictedClosed, level+1, nil)
			if !workingCopy.conflictedClosed {
				a.gitChangeRows(root, workingCopy, workingCopy.changes, gitChangeTreeSection{conflicted: true}, rowInset)
			}
		}
		if staged > 0 {
			a.gitSection("git-section:"+root+":staged", locales.MsgStagedChanges(), staged, &workingCopy.stagedClosed, level+1, func() {
				a.gitSectionActions(root, workingCopy, workingCopy.changes, true, busy)
			})
			if !workingCopy.stagedClosed {
				a.gitWorkingCopyRows(root, workingCopy, true, rowInset)
			}
		}
		if unstaged > 0 {
			a.gitSection("git-section:"+root+":unstaged", locales.MsgUnstagedChanges(), unstaged, &workingCopy.unstagedClosed, level+1, func() {
				a.gitSectionActions(root, workingCopy, workingCopy.changes, false, busy)
			})
			if !workingCopy.unstagedClosed {
				a.gitWorkingCopyRows(root, workingCopy, false, rowInset)
			}
		}
		if root == a.git.root {
			a.stashRows(level + 1)
		}
	})
}

// gitWorktreeAt names the worktree of the selected repository at root,
// and whether a worktree is there rather than the repository itself.
func (a *App) gitWorktreeAt(root string) (git.Worktree, bool) {
	for _, worktree := range a.git.worktrees.list {
		if worktree.Main || worktree.Bare || worktree.Prunable {
			continue
		}
		if sameDirectory(worktree.Path, root) {
			return worktree, true
		}
	}
	return git.Worktree{}, false
}

func (a *App) gitWorkingCopyRows(root string, workingCopy *gitWorkingCopy, staged bool, rowInset float32) {
	a.gitChangeRows(root, workingCopy, workingCopy.changes, gitChangeTreeSection{staged: staged}, rowInset)
}

func (a *App) reconcileGitWorkingCopies() {
	if !a.gitRepositorySelectionEnabled() && !a.selectedRepositoryHasWorktrees() {
		a.git.workingCopies = nil
		a.reconcileGitMetadataWatches()
		a.reconcileGitWorkingTreeWatches()
		return
	}
	roots := a.workingCopyRoots()
	workingCopies := make(map[string]*gitWorkingCopy, len(roots))
	for _, root := range roots {
		workingCopy := a.workingCopyAt(root)
		if workingCopy == nil {
			workingCopy = &gitWorkingCopy{}
		}
		workingCopies[root] = workingCopy
	}
	a.git.workingCopies = workingCopies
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
		if sameDirectory(root, a.git.root) {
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
		if !sameDirectory(root, a.git.root) {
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
	seq, gen, ctx := workingCopy.refreshSeq, a.gen, a.wsCtx
	counting := a.navigator.Get() == navGit && !a.sidebarOff.Get()
	go func() {
		state, err := git.Sync(ctx, root, counting)
		a.post.Post(func() {
			if a.gen != gen || a.workingCopyAt(root) != workingCopy || workingCopy.refreshSeq != seq {
				return
			}
			workingCopy.loading = false
			workingCopy.read = true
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
	}()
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
	active := sameDirectory(root, a.git.root)
	if active && a.git.busy {
		return
	}
	workingCopy.busy = true
	workingCopy.refreshSeq++
	workingCopy.loading = false
	workingCopy.diffSeq++
	if active {
		a.git.busy = true
	}
	ctx, gen := a.wsCtx, a.gen
	go func() {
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
			workingCopy.busy = false
			workingCopy.refreshSeq++
			workingCopy.loading = false
			workingCopy.diffSeq++
			if root == a.git.root {
				a.git.busy = false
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
	}()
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
			workingCopy.busy = true
			workingCopy.refreshSeq++
			workingCopy.loading = false
			workingCopy.diffSeq++
			if active {
				a.git.busy = true
			}
			ctx, gen, trash := a.wsCtx, a.gen, a.host.TrashItem
			go func() {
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
					workingCopy.busy = false
					workingCopy.refreshSeq++
					workingCopy.loading = false
					workingCopy.diffSeq++
					if root == a.git.root {
						a.git.busy = false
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
			}()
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
