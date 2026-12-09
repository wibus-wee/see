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
	list    []git.Worktree
	root    string // the repository the list is of
	read    bool   // the list was read for root once
	seq     uint64
	loading bool
	stale   bool
	err     string
}

// resetGitWorktrees forgets the list, for the next repository selected.
func (a *App) resetGitWorktrees() {
	a.git.worktrees = gitWorktrees{}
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
	seq, gen, scopeSeq, ctx := w.seq, a.gen, a.git.scopeSeq, a.wsCtx
	go func() {
		list, err := git.Worktrees(ctx, root)
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq || a.git.worktrees.seq != seq {
				return
			}
			before := a.workingCopyRoots()
			w.loading, w.read = false, true
			if err != nil {
				w.list, w.err = nil, err.Error()
			} else {
				w.list, w.err = list, ""
			}
			// The changes list groups each checkout. Only a checkout the
			// list adds needs a status read; the repositories discovery
			// shows beside this one already have events of their own.
			after := a.workingCopyRoots()
			if !slices.Equal(before, after) {
				a.reconcileGitWorkingCopies()
				for _, root := range after {
					if sameDirectory(root, a.git.root) || slices.ContainsFunc(before, func(old string) bool { return sameDirectory(old, root) }) {
						continue
					}
					a.refreshGitWorkingCopy(root)
				}
			}
		})
	}()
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
		// TODO(mygo 1.0): .TextColor(colors().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(w.err).Style(s.FontSize(11), s.TextColor(colors().Err), s.Padding(2, gitLeafInset(1)), s.SingleLine(true), s.Ellipsis("…"))
	case w.loading && len(w.list) == 0:
		ui.Row().Style(s.Height(gitSidebarRowHeight), s.Padding(2, gitLeafInset(1)), s.Gap(5)).Children(func() {
			ui.Spinner().Style(s.FontSize(10))
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.GitScanningWorktrees()).Style(s.FontSize(11), s.TextColor(colors().Muted))
		})
	case len(w.list) == 0:
		// TODO(mygo 1.0): repoEmpty no longer takes a context: give the key to the element it makes with .Key
		repoEmpty(1, locales.GitNoWorktrees())
	default:
		for _, worktree := range w.list {
			a.gitWorktreeRow(worktree)
		}
	}
}

func (a *App) gitWorktreeRow(worktree git.Worktree) {
	c := ui.Current()
	current := sameDirectory(worktree.Path, a.git.root)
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
		row := ui.ButtonBase().Key("worktree:"+worktree.Path).Style(s.Width(s.Fill), s.Height(gitSidebarRowHeight), s.NoShrink(true), s.Align(s.Center), s.Gap(5), s.Radius(5), s.Padding(0, 6, 0, 5)).Label(label).Tooltip(worktree.Path).
			KeepFocus()
		switch {
		case current:
			row.Description(locales.GitCurrentBranch(branch))
		case worktree.Prunable:
			row.Description(locales.GitWorktreePrunable())
		case worktree.Locked:
			row.Description(locales.GitWorktreeLocked())
		}
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if current || row.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			row.Background(s.Palette.Accent.Alpha(0.12))
		}
		// Choosing a checkout shows its changes in the Changes section
		// rather than opening it as another project: the window keeps its
		// list of projects, and the worktree's files stay where they are.
		row.OnClick(func() {
			if !worktree.Prunable {
				a.revealGitWorktreeChanges(worktree.Path)
			}
		})
		// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
		services := c.Services()
		row.ContextMenu(func(m *ui.Menu) {
			m.Item(locales.GitWorktreeOpen()).Disabled(current || worktree.Prunable).OnClick(func() {
				a.openGitWorktree(worktree.Path)
			})
			m.Item(locales.MsgCopyPath()).OnClick(func() {
				services.WriteClipboard(worktree.Path)
			})
			// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
			if !worktree.Prunable && m.Item(showInFolderLabel()).Chosen() {
				mygo.Shell.ShowItemInFolder(worktree.Path)
			}
			m.Separator()
			m.Item(locales.GitWorktreeRemove()).Disabled(worktree.Main || worktree.Bare || a.git.busy || !a.canRemoveGitWorktree(worktree.Path)).OnClick(func() {
				a.confirmRemoveGitWorktree(worktree)
			})
		})
		row.Children(func() {
			symbolIcon(icons.Worktree, 13, colors().Muted)
			ui.Text(name).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1)).TruncateMiddle()
			if branch != "" {
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(branch).Style(s.FontSize(11), s.TextColor(colors().Muted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(2)).TruncateMiddle()
			}
			ui.Box().Style(s.Grow(1))
			switch {
			case worktree.Prunable:
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.GitWorktreePrunable()).Style(s.FontSize(10), s.TextColor(colors().Muted), s.SingleLine(true), s.NoShrink(true))
			case worktree.Locked:
				symbolIcon(icons.Key, 12, colors().Muted).Tooltip(locales.GitWorktreeLocked())
			}
			if current {
				symbolIcon(icons.GitCurrent, 13, s.Palette.Accent)
			}
		})
	})
}

// revealGitWorktreeChanges shows the checkout's changes in the Working
// Copy page, unfolded, as choosing its row does.
func (a *App) revealGitWorktreeChanges(root string) {
	a.git.repositoryView.open = false
	a.git.changesClosed = false
	if workingCopy := a.workingCopyAt(root); workingCopy != nil {
		workingCopy.closed, workingCopy.closedSet = false, true
	}
	a.refreshGitWorkingCopies()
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
	for _, d := range a.docs {
		if d.buf == nil || !d.buf.Modified() || !workspace.Within(worktree.Path, d.path) {
			continue
		}
		a.fail(locales.MsgSaveOrCloseTheFileSUnsavedEdits())
		return
	}
	q.actions = []action{
		{locales.GitWorktreeRemove(), func() {
			if a.deleteConfirm.Get() != q || a.git.busy {
				return
			}
			a.deleteConfirm.Set(nil)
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
	ctx, root, gen, scopeSeq := a.wsCtx, a.git.root, a.gen, a.git.scopeSeq
	a.git.busy = true
	go func() {
		err := git.RemoveWorktree(ctx, root, worktree.Path, force)
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq {
				return
			}
			a.git.busy = false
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
	}()
}

// confirmForceRemoveGitWorktree asks again where git refused to remove a
// checkout, saying what the force takes with it: a lock first, then the
// changes left in it.
func (a *App) confirmForceRemoveGitWorktree(worktree git.Worktree, cause error, asked int) {
	if a.deleteConfirm.Get() != nil {
		a.fail(locales.MsgGit() + gitErrLine(cause))
		return
	}
	label := filepath.Base(worktree.Path)
	if worktree.Branch != "" {
		label += " " + worktree.Branch
	}
	message := locales.GitWorktreeRemoveDirtyQuestion(label)
	if worktree.Locked || git.WorktreeRemoveLocked(cause) {
		message = locales.GitWorktreeRemoveLockedQuestion(label)
	}
	q := &confirmation{message: message}
	q.actions = []action{
		{locales.GitWorktreeRemoveAnyway(), func() {
			if a.deleteConfirm.Get() != q || a.git.busy {
				return
			}
			a.deleteConfirm.Set(nil)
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
	for root := range a.git.workingCopies {
		if sameDirectory(root, path) {
			delete(a.git.workingCopies, root)
		}
	}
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

// sameDirectory reports whether a and b name the same folder, through
// the file system where both exist.
func sameDirectory(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ai, aerr := os.Stat(a)
	bi, berr := os.Stat(b)
	return aerr == nil && berr == nil && os.SameFile(ai, bi)
}
