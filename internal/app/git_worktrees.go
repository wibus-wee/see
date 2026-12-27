package app

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/git"
	"see/internal/workspace"
	"see/locales"
)

// gitWorktrees are the checkouts of the selected repository, as git
// worktree list names them: its own, then the ones added.
type gitWorktrees struct {
	list        []git.Worktree
	identities  []gitDirIdentity
	activeByKey map[string]git.Worktree
	root        string // the repository the list is of
	read        bool   // the list was read for root once
	// revealed names the checkouts the user chose to show in Changes,
	// keyed by clean and canonical path. Worktrees are not scanned
	// into Changes merely because git lists them.
	revealed           map[string]bool
	revealedIdentities []gitDirIdentity
	seq                uint64
	loading            bool
	stale              bool
	err                string
}

// resetGitWorktrees forgets the list and the checkouts chosen for
// Changes, for the next repository selected.
func (a *App) resetGitWorktrees() {
	a.git.worktrees = gitWorktrees{}
	a.invalidateWorkingCopyRoots()
}

func (w *gitWorktrees) reveal(path string) {
	if w.revealed == nil {
		w.revealed = map[string]bool{}
	}
	// Keep both spellings so choosing through a symlinked path still
	// matches the canonical path git worktree list reports, while later
	// lookups stay map lookups rather than repeated filesystem resolves.
	clean := filepath.Clean(path)
	w.revealed[clean] = true
	id := resolveGitDirIdentity(path)
	if id.key != "" {
		w.revealed[id.key] = true
	}
	w.addRevealedIdentity(id)
}

func (w *gitWorktrees) revealIdentity(path string, id gitDirIdentity) {
	if w.revealed == nil {
		w.revealed = map[string]bool{}
	}
	clean := filepath.Clean(path)
	w.revealed[clean] = true
	if id.key != "" {
		w.revealed[id.key] = true
	}
	w.addRevealedIdentity(id)
}

func (w *gitWorktrees) addRevealedIdentity(id gitDirIdentity) {
	if id.info == nil {
		return
	}
	for _, existing := range w.revealedIdentities {
		if sameGitDirIdentity(existing, id) {
			return
		}
	}
	w.revealedIdentities = append(w.revealedIdentities, id)
}

func (w *gitWorktrees) reveals(path string) bool {
	return w.revealed[filepath.Clean(path)]
}

func (w *gitWorktrees) revealsIdentity(path string, id gitDirIdentity) bool {
	if len(w.revealed) == 0 {
		return false
	}
	if w.revealed[path] || w.revealed[filepath.Clean(path)] {
		return true
	}
	if id.key != "" && w.revealed[id.key] {
		return true
	}
	if id.info != nil {
		for _, revealed := range w.revealedIdentities {
			if revealed.info != nil && os.SameFile(revealed.info, id.info) {
				return true
			}
		}
	}
	return false
}

func (w *gitWorktrees) rebuildActiveIndex(a *App) {
	if len(w.list) == 0 {
		w.activeByKey = nil
		return
	}
	active := make(map[string]git.Worktree, len(w.list))
	for i, worktree := range w.list {
		if worktree.Bare || worktree.Prunable {
			continue
		}
		if key := a.gitWorktreeIdentity(i, worktree.Path).key; key != "" {
			active[key] = worktree
		}
	}
	w.activeByKey = active
}

// pruneRevealed forgets checkouts whose row no longer can show changes,
// so removing one and later creating another at the same path does not
// scan the new checkout before it is chosen.
func (w *gitWorktrees) pruneRevealed(a *App) {
	valid := map[string]bool{}
	var validIDs []gitDirIdentity
	for i, worktree := range w.list {
		if !worktree.Bare && !worktree.Prunable {
			valid[filepath.Clean(worktree.Path)] = true
			id := a.gitWorktreeIdentity(i, worktree.Path)
			if id.key != "" {
				valid[id.key] = true
			}
			validIDs = append(validIDs, id)
		}
	}
	for path := range w.revealed {
		if !valid[path] {
			delete(w.revealed, path)
		}
	}
	if len(w.revealedIdentities) > 0 {
		kept := w.revealedIdentities[:0]
		for _, id := range w.revealedIdentities {
			if slices.ContainsFunc(validIDs, func(v gitDirIdentity) bool { return sameGitDirIdentity(v, id) }) {
				kept = append(kept, id)
			}
		}
		w.revealedIdentities = kept
	}
}

// markGitWorktreesStale reads the worktrees again the next time they
// show.
func (a *App) markGitWorktreesStale() {
	a.git.worktrees.stale = true
}

// syncGitWorktrees reads the worktrees when they show and the list is
// out of date, off the UI thread.
func (a *App) syncGitWorktrees() {
	w := &a.git.worktrees
	root := a.git.root
	if root == "" || a.wsCtx == nil || w.loading {
		return
	}
	if !w.stale && w.root == root && w.read {
		return
	}
	w.loading, w.stale, w.err, w.root = true, false, "", root
	w.seq++
	seq, gen, scopeSeq, ctx := w.seq, a.gen, a.git.scopeSeq, a.gitCtx()
	a.safeGo("app/git_worktrees/syncGitWorktrees", func() {
		list, err := git.Worktrees(ctx, root)
		var identities []gitDirIdentity
		if err == nil && len(list) > 0 {
			identities = make([]gitDirIdentity, len(list))
			for i, worktree := range list {
				identities[i] = resolveGitDirIdentity(worktree.Path)
			}
		}
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq || a.git.worktrees.seq != seq {
				return
			}
			before := a.workingCopyRoots()
			w.loading, w.read = false, true
			defer bumpGitView(a.git.viewRevision)
			if err != nil {
				w.list, w.identities, w.activeByKey, w.err = nil, nil, nil, err.Error()
			} else {
				for i, worktree := range list {
					a.noteGitDirIdentity(worktree.Path, identities[i])
				}
				w.list, w.identities, w.err = list, identities, ""
				w.rebuildActiveIndex(a)
				w.pruneRevealed(a)
			}
			a.invalidateWorkingCopyRoots()
			// The changes list groups each chosen checkout. Only a checkout
			// whose membership changed needs reconciling here; a newly listed
			// worktree alone is not scanned before the user chooses it.
			after := a.workingCopyRoots()
			if !slices.Equal(before, after) {
				a.reconcileGitWorkingCopies()
				for _, root := range after {
					if a.isSelectedGitRoot(root) || slices.ContainsFunc(before, func(old string) bool { return a.sameGitDir(old, root) }) {
						continue
					}
					a.refreshGitWorkingCopy(root)
				}
			}
		})
	})
}

// gitWorktreesNavigator is the Worktrees section of the Repositories
// page: the repository's own checkout and the ones git worktree add made.
func (a *App) gitWorktreesNavigator() {
	v := &a.git.repositoryView
	// TODO(mygo 1.0): repoDisclosure no longer takes a context: give the key to the element it makes with .Key
	a.repoDisclosure(1, locales.GitRepositoryWorktrees(), icons.Worktree, v.worktreesClosed,
		func() { v.worktreesClosed = !v.worktreesClosed }, func() {
			glyphButton(icons.Refresh, locales.MsgRefresh(), locales.MsgRefresh(), false, a.git.worktrees.loading).OnClick(func() {
				a.markGitWorktreesStale()
				a.syncGitWorktrees()
			})
		})
	if v.worktreesClosed {
		return
	}
	a.syncGitWorktrees()
	w := &a.git.worktrees
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case w.err != "":
		ui.Text(w.err).Style(s.FontSize(11), s.TextColor(errColor), s.Padding(2, gitLeafInset(1)), s.SingleLine(true), s.Ellipsis("…"))
	case w.loading && len(w.list) == 0:
		ui.Row().Style(s.Height(a.sidebarRowHeight), s.Padding(2, gitLeafInset(1)), s.Gap(5)).Children(func() {
			ui.Spinner().Style(s.FontSize(10))
			ui.Text(locales.GitScanningWorktrees()).Style(s.FontSize(11), s.TextColor(mutedColor))
		})
	case len(w.list) == 0:
		// TODO(mygo 1.0): repoEmpty no longer takes a context: give the key to the element it makes with .Key
		a.repoEmpty(1, locales.GitNoWorktrees())
	default:
		for _, worktree := range w.list {
			a.gitWorktreeRow(worktree)
		}
	}
}

func (a *App) gitWorktreeRow(worktree git.Worktree) {
	current := a.isSelectedGitRoot(worktree.Path)
	name := filepath.Base(worktree.Path)
	if worktree.Main {
		name = a.gitRepositoryLabel(worktree.Path)
	}
	branch := worktree.Branch
	if worktree.Detached {
		branch = worktree.ShortHead()
	}
	label := name
	if branch != "" {
		label += " " + branch
	}
	gitInsetRow(gitFoldRowInset(1), func() {
		row := ui.ButtonBase().Key("worktree:"+worktree.Path).Style(s.Width(s.Fill), s.Height(a.sidebarRowHeight), s.NoShrink(true), s.Align(s.Center), s.Gap(5), s.Radius(5), s.Padding(0, 6, 0, 5)).Label(label).Tooltip(worktree.Path).
			KeepFocus()
		switch {
		case current:
			row.Description(locales.GitCurrentBranch(branch))
		case worktree.Prunable:
			row.Description(locales.GitWorktreePrunable())
		case worktree.Locked:
			row.Description(locales.GitWorktreeLocked())
		}
		accent := func() s.Color { return s.Palette.Accent.Alpha(0.12) }
		if current {
			row.Style(s.Background(accent))
		} else {
			row.Style(hoverBackground(accent))
		}
		// Choosing a checkout shows its changes in the Changes section
		// rather than opening it as another project: the window keeps its
		// list of projects, and the worktree's files stay where they are.
		row.OnClick(func() {
			if !worktree.Prunable {
				a.revealGitWorktreeChanges(worktree.Path)
			}
		})
		row.ContextMenu(func(m *ui.Menu) {
			m.Item(locales.GitWorktreeOpen()).Disabled(current || worktree.Prunable).OnClick(func() {
				a.openGitWorktree(worktree.Path)
			})
			m.Item(locales.MsgCopyPath()).OnClick(func() {
				a.copyText(worktree.Path)
			})
			if !worktree.Prunable {
				m.Item(showInFolderLabel()).OnClick(func() { mygo.Shell.ShowItemInFolder(worktree.Path) })
			}
			m.Separator()
			m.Item(locales.GitWorktreeRemove()).Disabled(worktree.Main || worktree.Bare || a.git.busy || !a.canRemoveGitWorktree(worktree.Path)).OnClick(func() {
				a.confirmRemoveGitWorktree(worktree)
			})
		})
		row.Children(func() {
			ui.Dynamic(func() { symbolIcon(icons.Worktree, a.sidebarIconSize(), colors().Muted) })
			ui.Text(name).Style(s.FontSize(a.sidebarFontSize), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1)).TruncateMiddle()
			if branch != "" {
				ui.Text(branch).Style(s.FontSize(a.sidebarFontSize), s.TextColor(mutedColor), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(2)).TruncateMiddle()
			}
			ui.Box().Style(s.Grow(1))
			switch {
			case worktree.Prunable:
				ui.Text(locales.GitWorktreePrunable()).Style(s.FontSize(10), s.TextColor(mutedColor), s.SingleLine(true), s.NoShrink(true))
			case worktree.Locked:
				symbolIcon(icons.Key, 12, colors().Muted).Tooltip(locales.GitWorktreeLocked())
			}
			if current {
				symbolIcon(icons.GitCurrent, 13, s.Palette.Accent)
			}
		})
	})
}

// revealGitWorktreeChanges opts another checkout into the Working Copy
// page and shows it unfolded, as choosing its row does. Other worktrees
// stay unread until their rows are chosen too.
func (a *App) revealGitWorktreeChanges(root string) {
	defer bumpGitView(a.git.viewRevision)
	if root != "" {
		if _, ok := a.lookupGitDirIdentity(root); !ok {
			a.noteGitDirIdentity(root, resolveGitDirIdentity(root))
		}
	}
	worktree, listed := a.gitCheckoutAt(root)
	if listed {
		id := a.gitDirIdentityFor(root)
		if id.info == nil {
			if wtID := a.gitDirIdentityFor(worktree.Path); wtID.key != "" {
				id = wtID
			}
		}
		a.git.worktrees.revealIdentity(root, id)
		a.git.worktrees.revealIdentity(worktree.Path, id)
		a.invalidateWorkingCopyRoots()
		a.reconcileGitWorkingCopies()
	}
	a.git.repositoryView.open = false
	a.git.changesClosed = false
	if workingCopy := a.workingCopyAt(root); workingCopy != nil {
		workingCopy.closed = false
	}
	if listed && !a.isSelectedGitRoot(root) {
		a.refreshGitWorkingCopy(root)
	}
}

// confirmRemoveGitWorktree asks before removing a worktree, then removes
// it from the repository the question was asked about. A checkout with
// changes, or a locked one, is git's to refuse: the question says what
// removal leaves behind and asks again with force where git refused.
func (a *App) confirmRemoveGitWorktree(worktree git.Worktree) {
	if a.git.busy || a.git.root == "" || a.deleteConfirm.Get() != nil || a.wsCtx == nil {
		return
	}
	if worktree.Main || worktree.Bare || !a.canRemoveGitWorktree(worktree.Path) {
		return
	}
	label := filepath.Base(worktree.Path)
	if worktree.Branch != "" {
		label += " " + worktree.Branch
	}
	message := locales.GitWorktreeRemoveQuestion(label)
	if worktree.Prunable {
		message = locales.GitWorktreeRemoveMissingQuestion(label)
	}
	q := &confirmation{message: message}
	// A checkout with unsaved edits in this window is never removed from
	// under the user: the question offers the file's own save first.
	if len(a.dirtyDocsInCheckout(worktree.Path)) > 0 {
		a.fail(locales.MsgSaveOrCloseTheFileSUnsavedEdits())
		return
	}
	q.actions = []action{
		{locales.GitWorktreeRemove(), func() {
			if a.deleteConfirm.Get() != q || a.git.busy {
				return
			}
			a.deleteConfirm.Set(nil)
			if len(a.dirtyDocsInCheckout(worktree.Path)) > 0 {
				a.fail(locales.MsgSaveOrCloseTheFileSUnsavedEdits())
				return
			}
			a.removeGitWorktree(worktree, false, 0)
		}},
		{locales.Cancel(), func() {
			if a.deleteConfirm.Get() == q {
				a.deleteConfirm.Set(nil)
			}
		}},
	}
	a.deleteConfirm.Set(q)
}

// canRemoveGitWorktree reports whether git may remove the checkout at
// path: not the one this window shows, nor one holding the workspace.
func (a *App) canRemoveGitWorktree(path string) bool {
	if path == "" {
		return false
	}
	if sameDirectory(path, a.git.root) || sameDirectory(path, a.root) {
		return false
	}
	// The workspace itself is never deleted from under the window, even
	// when the checkout holding it is one of its parents.
	if a.root != "" && workspace.Within(path, a.root) {
		return false
	}
	for _, folder := range a.workspaceFolders {
		if sameDirectory(path, folder.Path) || workspace.Within(path, folder.Path) {
			return false
		}
	}
	return true
}

// removeGitWorktree removes the checkout off the UI thread, then reads
// the repository and the checkouts again so its row and changes go. A
// checkout with changes, then a locked one, is git's to refuse: each
// refusal asks again, and the third attempt gives up rather than asking
// forever.
func (a *App) removeGitWorktree(worktree git.Worktree, force bool, asked int) {
	ctx, root, gen, scopeSeq := a.gitCtx(), a.git.root, a.gen, a.git.scopeSeq
	a.setGitBusy(true)
	a.safeGo("app/git_worktrees/removeGitWorktree", func() {
		err := git.RemoveWorktree(ctx, root, worktree.Path, force)
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq {
				return
			}
			a.setGitBusy(false)
			if err != nil {
				// A checkout with changes or a lock is git's to refuse,
				// which force overrides; the state read with the list says
				// so even when git's message is in another language.
				forceable := git.WorktreeRemoveNeedsForce(err)
				if workingCopy := a.workingCopyAt(worktree.Path); workingCopy != nil && len(workingCopy.changes) > 0 {
					forceable = true
				}
				if (forceable || worktree.Locked) && asked < 2 {
					a.confirmForceRemoveGitWorktree(worktree, err, asked+1)
					return
				}
				a.fail(locales.MsgGit() + gitErrLine(err))
				return
			}
			a.forgetGitWorktree(worktree.Path)
			a.flash(locales.GitWorktreeRemoved(filepath.Base(worktree.Path)))
			a.markGitWorktreesStale()
			a.refreshGit()
		})
	})
}

// confirmForceRemoveGitWorktree asks again where git refused to remove a
// checkout, saying what the force takes with it: a lock first, then the
// changes left in it.
func (a *App) confirmForceRemoveGitWorktree(worktree git.Worktree, cause error, asked int) {
	if a.deleteConfirm.Get() != nil {
		a.fail(locales.MsgGit() + gitErrLine(cause))
		return
	}
	if len(a.dirtyDocsInCheckout(worktree.Path)) > 0 {
		a.fail(locales.MsgSaveOrCloseTheFileSUnsavedEdits())
		return
	}
	label := filepath.Base(worktree.Path)
	if worktree.Branch != "" {
		label += " " + worktree.Branch
	}
	message := locales.GitWorktreeRemoveDirtyQuestion(label)
	if worktree.Locked || git.WorktreeRemoveLocked(cause) {
		// Git can report the lock before checking for changes. Double-force
		// removal deletes those files too, regardless of cached status.
		message = locales.GitWorktreeRemoveLockedQuestion(label)
	}
	q := &confirmation{message: message}
	q.actions = []action{
		{locales.GitWorktreeRemoveAnyway(), func() {
			if a.deleteConfirm.Get() != q || a.git.busy {
				return
			}
			a.deleteConfirm.Set(nil)
			if len(a.dirtyDocsInCheckout(worktree.Path)) > 0 {
				a.fail(locales.MsgSaveOrCloseTheFileSUnsavedEdits())
				return
			}
			a.removeGitWorktree(worktree, true, asked)
		}},
		{locales.Cancel(), func() {
			if a.deleteConfirm.Get() == q {
				a.deleteConfirm.Set(nil)
			}
		}},
	}
	a.deleteConfirm.Set(q)
}

// forgetGitWorktree lets go of what the window showed of a checkout that
// git removed: its changes group, its diff and conflict tabs, and the
// documents read from it.
func (a *App) forgetGitWorktree(path string) {
	id := a.gitDirIdentityFor(path)
	delete(a.git.worktrees.revealed, filepath.Clean(path))
	delete(a.git.worktrees.revealed, canonicalDiskPath(path))
	if id.key != "" {
		delete(a.git.worktrees.revealed, id.key)
		delete(a.git.dirIndex.workingCopiesByKey, id.key)
	}
	if len(a.git.worktrees.revealedIdentities) > 0 {
		kept := a.git.worktrees.revealedIdentities[:0]
		for _, revealed := range a.git.worktrees.revealedIdentities {
			if !sameGitDirIdentity(revealed, id) {
				kept = append(kept, revealed)
			}
		}
		a.git.worktrees.revealedIdentities = kept
	}
	for root := range a.git.workingCopies {
		if a.sameGitDir(root, path) || sameDirectory(root, path) {
			delete(a.git.workingCopies, root)
			if key := a.gitDirIdentityFor(root).key; key != "" {
				delete(a.git.dirIndex.workingCopiesByKey, key)
			}
		}
	}
	a.invalidateWorkingCopyRoots()
	for _, g := range a.groups() {
		var tabs []string
		for key, view := range g.diffs {
			if view == nil {
				continue
			}
			if workspace.Within(path, filepath.Join(a.gitDiffRoot(view), filepath.FromSlash(view.name))) {
				tabs = append(tabs, key)
			}
		}
		for _, tab := range g.order {
			if !isDiffTab(tab) && workspace.Within(path, tabPath(tab)) {
				tabs = append(tabs, tab)
			}
		}
		for _, tab := range tabs {
			a.closeTab(g, tab)
		}
	}
	a.removed(path)
}

// openGitWorktree opens a worktree in a window of its own, as a folder
// dropped on the app does. The checkout this window already shows opens
// nothing.
func (a *App) openGitWorktree(path string) {
	if path == "" || sameDirectory(path, a.git.root) {
		return
	}
	a.openProject(path)
}

// gitStat is os.Stat by default and may be wrapped in tests to verify
// that UI-thread Git sidebar rebuilds issue zero stat syscalls.
var gitStat = os.Stat

// sameDirectory reports whether a and b name the same folder, through
// the file system where both exist.
func sameDirectory(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ai, aerr := gitStat(a)
	bi, berr := gitStat(b)
	return aerr == nil && berr == nil && os.SameFile(ai, bi)
}
