package app

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/git"
	"see/locales"
)

type repositoryNavigator struct {
	open                                                  bool
	historyWasOpen                                        bool
	rootClosed, branchesClosed, tagsClosed, remotesClosed bool
	worktreesClosed                                       bool
	closedRemotes                                         map[string]bool
	tag                                                   *gitTagDialog
}

type gitTagDialog struct {
	hash, target, name, message, err string
	saving                           bool
}

// gitRepositoriesHeader folds the repository tree, as Changes and
// History fold theirs.
func (a *App) gitRepositoriesHeader() {
	v := &a.git.repositoryView
	// TODO(mygo 1.0): gitFoldRow no longer takes a context: give the key to the element it makes with .Key
	a.gitFoldRow(gitFoldRowOptions{
		level: 0, title: locales.GitRepositories(), count: -1, closed: !v.open, main: true,
		toggle: func() {
			v.open = !v.open
			if v.open {
				v.historyWasOpen = !a.git.historyClosed
				a.git.historyClosed = true
				if a.git.root != "" {
					a.syncGitWorktrees()
				}
				return
			}
			if v.historyWasOpen {
				v.historyWasOpen = false
				a.git.historyClosed = false
				a.syncHistory()
			}
		},
	})
}

func (a *App) gitRepositoriesSection() {
	a.gitRepositoriesHeader()
	if !a.git.repositoryView.open {
		return
	}
	a.gitRepositories()
}

func (a *App) gitRepositories() {
	v, repo := &a.git.repositoryView, a.git.repository
	ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(0, 0, 6, 0)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if a.gitRepositorySelectionEnabled() {
				if !a.git.repositoriesLoaded {
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.GitScanningRepositories()).Style(s.FontSize(11), s.TextColor(colors().Muted), s.Padding(4, sidebarInset+8, 0, sidebarInset))
				} else if len(a.git.repositories) == 0 {
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.GitNoRepositoriesFound()).Style(s.FontSize(11), s.TextColor(colors().Muted), s.Padding(4, sidebarInset+8, 0, sidebarInset))
				} else {
					for _, root := range a.git.repositories {
						a.gitRepositoryChoice(root)
					}
				}
				if a.git.root == "" {
					if len(a.git.repositories) > 0 {
						// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(locales.GitSelectRepositoryToSeeChanges()).Style(s.FontSize(11), s.TextColor(colors().Muted), s.Padding(4, sidebarInset+8, 0, sidebarInset))
					}
					return
				}
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if a.git.root == "" {
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.GitNoRepositoryFound()).Style(s.FontSize(11), s.TextColor(colors().Muted), s.Padding(4, sidebarInset+8, 0, sidebarInset))
				return
			}
			// TODO(mygo 1.0): repoDisclosure no longer takes a context: give the key to the element it makes with .Key
			a.repoDisclosure(0, a.gitRepositoryLabel(a.git.root), icons.Git, v.rootClosed,
				func() { v.rootClosed = !v.rootClosed }, nil)
			if v.rootClosed {
				return
			}
			// TODO(mygo 1.0): repoDisclosure no longer takes a context: give the key to the element it makes with .Key
			a.repoDisclosure(1, locales.GitRepositoryBranches(), icons.Branches, v.branchesClosed,
				func() { v.branchesClosed = !v.branchesClosed }, nil)
			if !v.branchesClosed {
				for _, ref := range repo.Branches {
					current := ref.Name == repo.Current
					a.repositoryRef(1, ref, icons.Branches, current, func(m *ui.Menu) {
						m.Item(locales.GitSwitchToBranch()).Disabled(current || a.git.busy).OnClick(func() {
							ctx, root := a.wsCtx, a.git.root
							a.runBranchJob(locales.GitSwitchedToBranch(ref.Name), func() error {
								return git.Switch(ctx, root, git.Branch{Name: ref.Name}, nil)
							})
						})
						m.Separator()
						m.Item(locales.GitDeleteBranchAction()).Disabled(current || a.git.busy).OnClick(func() {
							a.confirmDelete(locales.GitDeleteBranchAction(), locales.GitDeleteBranchQuestion(ref.Name), locales.GitDeletedBranch(ref.Name),
								func(ctx context.Context, root string) error { return git.DeleteBranch(ctx, root, ref.Name) })
						})
					})
				}
				if len(repo.Branches) == 0 {
					// TODO(mygo 1.0): repoEmpty no longer takes a context: give the key to the element it makes with .Key
					repoEmpty(1, locales.GitNoBranches())
				}
			}
			// TODO(mygo 1.0): repoDisclosure no longer takes a context: give the key to the element it makes with .Key
			a.repoDisclosure(1, locales.GitRepositoryTags(), icons.GitTag, v.tagsClosed,
				func() { v.tagsClosed = !v.tagsClosed }, func() {
					label := locales.GitCreateTagAction()
					glyphButton(icons.Add, label, label, false, a.git.busy || a.git.head == "").OnClick(func() {
						a.openCreateTag(a.git.head, a.git.branch)
					})
				})
			if !v.tagsClosed {
				for _, ref := range repo.Tags {
					a.repositoryRef(1, ref, icons.GitTag, false, func(m *ui.Menu) {
						m.Item(locales.GitDeleteTagAction()).Disabled(a.git.busy).OnClick(func() {
							a.confirmDelete(locales.GitDeleteTagAction(), locales.GitDeleteTagQuestion(ref.Name), locales.GitDeletedTag(ref.Name),
								func(ctx context.Context, root string) error { return git.DeleteTag(ctx, root, ref.Name) })
						})
					})
				}
				if len(repo.Tags) == 0 {
					// TODO(mygo 1.0): repoEmpty no longer takes a context: give the key to the element it makes with .Key
					repoEmpty(1, locales.GitNoTags())
				}
			}
			a.gitWorktreesNavigator()
			// TODO(mygo 1.0): repoDisclosure no longer takes a context: give the key to the element it makes with .Key
			a.repoDisclosure(1, locales.GitRepositoryRemotes(), icons.GitRemote, v.remotesClosed,
				func() { v.remotesClosed = !v.remotesClosed }, nil)
			if !v.remotesClosed {
				for _, remote := range repo.Remotes {
					closed := v.closedRemotes[remote.Name]
					// TODO(mygo 1.0): repoDisclosure no longer takes a context: give the key to the element it makes with .Key
					a.repoDisclosure(2, remote.Name, icons.GitRemote, closed, func() {
						if v.closedRemotes == nil {
							v.closedRemotes = make(map[string]bool)
						}
						v.closedRemotes[remote.Name] = !closed
					}, nil)
					if !closed {
						for _, ref := range remote.Branches {
							a.repositoryRef(2, ref, icons.Branches, false, func(m *ui.Menu) {
								m.Item(locales.GitDeleteRemoteBranchAction()).Disabled(a.git.busy).OnClick(func() {
									remoteName, branch := remote.Name, ref.Name
									a.confirmDelete(locales.GitDeleteRemoteBranchAction(), locales.GitDeleteRemoteBranchQuestion(branch, remoteName), locales.GitDeletedRemoteBranch(branch, remoteName),
										func(ctx context.Context, root string) error {
											return git.DeleteRemoteBranch(ctx, root, remoteName, branch)
										})
								})
							})
						}
						if len(remote.Branches) == 0 {
							// TODO(mygo 1.0): repoEmpty no longer takes a context: give the key to the element it makes with .Key
							repoEmpty(2, locales.GitNoRemoteBranches())
						}
					}
				}
				if len(repo.Remotes) == 0 {
					// TODO(mygo 1.0): repoEmpty no longer takes a context: give the key to the element it makes with .Key
					repoEmpty(1, locales.GitNoRemotes())
				}
			}
		})
	})
}

func (a *App) gitRepositoryChoice(root string) {
	label := a.gitRepositoryLabel(root)
	selected := root == a.git.root
	gitInsetRow(sidebarInset, func() {
		row := ui.ButtonBase().Key("repository:"+root).Style(s.Width(s.Fill), s.Height(gitSidebarRowHeight), s.NoShrink(true), s.Align(s.Center), s.Gap(5), s.Radius(5), s.Padding(0, 6)).Label(label).Tooltip(root).KeepFocus().OnClick(func() { a.selectGitRepository(root) })
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if selected {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			row.Background(s.Palette.Accent.Alpha(0.12))
		} else if row.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			row.Background(colors().Pill)
		}
		row.Children(func() {
			symbolIcon(icons.Git, 13, colors().Muted)
			ui.Text(label).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"))
			if selected {
				symbolIcon(icons.GitCurrent, 13, s.Palette.Accent)
			}
		})
	})
}

// gitRepositoryLabel is how a repository is named in the sidebar: the
// workspace's name for it, its path in the workspace, or its base name.
func (a *App) gitRepositoryLabel(root string) string {
	if label := a.git.repositoryLabels[root]; label != "" {
		return label
	}
	label := filepath.Base(root)
	if path := a.workspacePath(root); path != "" && path != root && path != "." {
		label = path
	}
	return label
}

// confirmDelete asks before deleting a Git ref, then deletes it in the
// repository the question was asked about.
func (a *App) confirmDelete(label, message, done string, remove func(context.Context, string) error) {
	if a.git.busy || a.git.root == "" || a.deleteConfirm.Get() != nil || a.wsCtx == nil {
		return
	}
	ctx, root := a.wsCtx, a.git.root
	q := &confirmation{message: message}
	q.actions = []action{
		{label, func() {
			if a.deleteConfirm.Get() != q || a.git.busy {
				return
			}
			a.deleteConfirm.Set(nil)
			a.runBranchJob(done, func() error { return remove(ctx, root) })
		}},
		{locales.Cancel(), func() {
			if a.deleteConfirm.Get() == q {
				a.deleteConfirm.Set(nil)
			}
		}},
	}
	a.deleteConfirm.Set(q)
}

func (a *App) selectGitRepository(root string) {
	if root == a.git.root {
		return
	}
	if root != "" && (!a.gitRepositorySelectionEnabled() || !slices.Contains(a.git.repositories, root)) {
		return
	}
	initialContaining := a.gitRepositorySelectionEnabled() && a.git.root == "" && root != "" && gitRepositoryContaining(a.realRoot, []string{root}) != ""
	if a.gitRepositorySelectionEnabled() && a.git.root == "" && !initialContaining {
		a.git.pendingTabs = nil
	}
	if !initialContaining {
		a.closeGitRepositoryTabs()
	}
	if a.git.picker.open {
		a.closeBranchPicker()
	}
	history := a.git.history
	a.git.repositoryScanSeq++
	a.git.repositoryScanLoading = false
	a.git.scopeSeq++
	a.git.refreshSeq++
	a.git.diffSeq++
	a.git.loading, a.git.pending, a.git.busy = false, false, false
	a.git.autoFetching, a.git.syncing, a.git.stashing = false, "", false
	a.git.resolvingPath, a.jumpDate = "", jumpToDate{}
	a.git.root = root
	a.resetGitWorktrees()
	for _, d := range a.docs {
		if d != nil {
			a.clearGitBase(d)
		}
	}
	a.git.branch, a.git.message, a.git.head, a.git.refs = "", "", "", ""
	a.git.repository = git.RepositoryRefs{}
	a.git.changes, a.git.stashes, a.git.remotes = nil, nil, nil
	a.git.selected, a.git.decor = nil, nil
	a.git.selectionAnchor = ""
	a.git.err, a.git.web, a.git.upstream = "", "", ""
	a.git.conflictedClosed, a.git.stagedClosed, a.git.unstagedClosed = false, false, false
	a.git.ahead, a.git.behind, a.git.notifiedBehind = 0, 0, 0
	a.git.merging, a.git.fetchNotified = false, false
	a.git.branchFingerprint = ""
	a.git.lastFetch = time.Time{}
	a.git.counts = [2]map[string]git.FileStat{}
	a.git.peek, a.git.branchPanel = nil, nil
	a.git.stashMessage = ""
	a.git.repositoryView.tag = nil
	a.deleteConfirm.Set(nil)
	a.git.history = gitHistory{all: history.all, seq: history.seq + 1, list: history.list, stale: true}
	a.reconcileGitWorkingCopies()
	if root != "" {
		a.refreshSelectedGit()
	}
}

func (a *App) closeGitRepositoryTabs() {
	for _, g := range a.groups() {
		var keys []string
		for key, tab := range g.diffs {
			if tab != nil && (tab.change || tab.rev != "" || tab.commit != nil || tab.log != nil || tab.branch != nil || tab.search != nil || tab.localHistory != nil || tab.conflict != nil || tab.revision != nil) {
				keys = append(keys, key)
			}
		}
		for _, key := range keys {
			a.closeTab(g, key)
		}
	}
}

// repoDisclosure is a repository, or a group of its refs, as a head of
// the Repositories section: one level deeper than its container, so it
// folds inside it.
func (a *App) repoDisclosure(level int, title string, icon *ui.SVG, closed bool, toggle func(), actions func()) {
	a.gitFoldRow(gitFoldRowOptions{
		level: level, title: title, count: -1, icon: icon, closed: closed, actions: actions, toggle: toggle,
	})
}

func repoEmpty(level int, label string) {
	// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(label).Style(s.Height(gitSidebarRowHeight), s.FontSize(12), s.TextColor(colors().Muted), s.Padding(2, sidebarInset+8, 0, gitLeafInset(level)), s.SingleLine(true))
}

func (a *App) repositoryRef(level int, ref git.Ref, icon *ui.SVG, current bool, menu func(*ui.Menu)) {
	color := s.Palette.Accent
	label := ref.Name
	if current {
		label = locales.GitCurrentBranch(ref.Name)
	}
	gitInsetRow(gitFoldRowInset(level), func() {
		row := ui.ButtonBase().Key(ref.FullName).Style(s.Width(s.Fill), s.Height(gitSidebarRowHeight), s.NoShrink(true), s.Align(s.Center), s.Gap(5), s.Radius(5), s.Padding(0, 6, 0, 5)).Label(label).Tooltip(label).KeepFocus().
			OnClick(func() {
				if h := &a.git.history; !current && !h.all {
					h.all, h.stale = true, true
				}
				a.revealLogRef(ref.FullName + "^{commit}")
			})
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if current || row.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			row.Background(color.Alpha(0.12))
		}
		if menu != nil {
			row.ContextMenu(menu)
		}
		row.Children(func() {
			symbolIcon(icon, 13, color)
			ui.Text(ref.Name).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"))
			if current {
				symbolIcon(icons.GitCurrent, 13, color)
			}
		})
	})
}

func (a *App) openCreateTag(hash, target string) {
	if !a.git.busy && hash != "" {
		a.git.repositoryView.tag = &gitTagDialog{hash: hash, target: target}
	}
}

func (a *App) createTagDialog() {
	c := ui.Current()
	q := a.git.repositoryView.tag
	closeDialog := func() {
		if !q.saving {
			a.git.repositoryView.tag = nil
		}
	}
	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
	if c.Shortcut(0, ui.KeyEscape) && !q.saving {
		closeDialog()
		return
	}
	ui.Overlay(func() {
		ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Align(s.Center), s.Justify(s.Center), s.Padding(12), s.Background(s.RGBA(0, 0, 0, 0.18))).OnClick(closeDialog).Children(func() {
			// TODO(mygo 1.0): .Background(colors().Popover) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(colors().PopoverEdge) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(380), s.Radius(12), s.Padding(14), s.Gap(6), s.Background(colors().Popover), s.BorderWidth(1), s.BorderColor(colors().PopoverEdge), s.Shadow(s.BoxShadow{X: 0, Y: 18, Blur: 48, Spread: 0, Color: s.RGBA(0, 0, 0, 0.5)})).OnClick(func() {}).Children(func() {
				ui.Text(locales.GitCreateTag()).Style(s.FontSize(15), s.FontWeight(s.Bold))
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(q.target).Style(s.FontSize(12), s.TextColor(colors().Muted), s.SingleLine(true))
				name := locales.GitTagName()
				ui.Text(name).Style(s.FontSize(12), s.Padding(4, 0, 0, 0))
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep q.name in a *ui.Signal and pass it
				in := ui.TextInput(&q.name).Placeholder("v1.0.0").Label(name).Style(s.Width(s.Fill), s.Height(28), s.FontSize(13), s.Padding(0, 8)).ReadOnly(q.saving).AutoFocus()
				in.OnSubmit(func() {
					a.submitTag(q)
				})
				message := locales.GitTagMessage()
				ui.Text(message).Style(s.FontSize(12), s.Padding(4, 0, 0, 0))
				// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep q.message in a *ui.Signal and pass it
				ui.TextArea(&q.message).Label(message).Style(s.Width(s.Fill), s.Height(68), s.FontSize(13), s.Padding(5, 8)).ReadOnly(q.saving)
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if q.err != "" {
					// TODO(mygo 1.0): .TextColor(colors().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(q.err).Style(s.FontSize(12), s.TextColor(colors().Err))
				}
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Padding(4, 0, 0, 0), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if q.saving {
						ui.Spinner().Style(s.FontSize(12))
					}
					ui.Box().Style(s.Grow(1))
					ui.Button(locales.Cancel()).Style(s.Height(26)).Disabled(q.saving).OnClick(func() {
						closeDialog()
					})
					ui.Button(locales.GitCreateTag()).Style(s.Height(26)).Disabled(a.git.busy || strings.TrimSpace(q.name) == "").OnClick(func() {
						a.submitTag(q)
					})
				})
			})
		})
	})
}

func (a *App) submitTag(q *gitTagDialog) {
	name := strings.TrimSpace(q.name)
	if name == "" || q.saving || a.git.busy {
		return
	}
	q.saving, q.err, a.git.busy = true, "", true
	ctx, root, gen, scopeSeq, hash, message := a.wsCtx, a.git.root, a.gen, a.git.scopeSeq, q.hash, q.message
	go func() {
		err := git.CreateTag(ctx, root, name, message, hash)
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq {
				return
			}
			q.saving, a.git.busy = false, false
			if err != nil {
				q.err = gitErrLine(err)
			} else {
				a.git.repositoryView.tag = nil
				a.flash(locales.GitTagCreated(name))
			}
			a.refreshGit()
		})
	}()
}

// gitNavigatorEmpty is the Git navigator before a repository is known:
// what it is doing, and, once looking found none, the offer to make the
// workspace's folder one.
func (a *App) gitNavigatorEmpty(msg string) {
	ui.Column().Style(s.Padding(12, 10), s.Gap(8)).Children(func() {
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(msg).Style(s.TextColor(colors().Muted), s.FontSize(12)).Tooltip(a.git.err)
		if !a.gitRepositoryMissing() {
			return
		}
		ui.Button(locales.GitInitializeRepository()).Style(s.FontSize(12), s.Height(26), s.Padding(2, 10)).
			Tooltip(a.root).Disabled(a.git.initializing).OnClick(a.initGitRepository)
	})
}

// gitRepositoryMissing reports whether looking for the workspace's
// repository finished without finding one. A workspace of several folders
// offers each folder in the Repositories section instead, so only a
// single-folder workspace gets the initializing button.
func (a *App) gitRepositoryMissing() bool {
	if a.git.root != "" || a.root == "" || a.wsCtx == nil || len(a.workspaceFolders) > 1 {
		return false
	}
	if a.gitRepositorySelectionEnabled() {
		return a.git.repositoriesLoaded && len(a.git.repositories) == 0
	}
	return !a.git.loading && a.git.err != ""
}

// initGitRepository makes the workspace's folder a repository, so a
// project opened without version control gets it from the Git navigator
// and its changes show there once discovery reads it.
func (a *App) initGitRepository() {
	if a.git.initializing || !a.gitRepositoryMissing() || a.wsCtx == nil {
		return
	}
	a.git.initializing = true
	ctx, root, gen := a.wsCtx, a.root, a.gen
	go func() {
		err := git.Init(ctx, root)
		a.post.Post(func() {
			if a.gen != gen {
				return
			}
			a.git.initializing = false
			if err != nil {
				a.fail(locales.MsgGit() + err.Error())
				return
			}
			a.flash(locales.GitInitializedRepository())
			a.refreshGitDiscovery()
		})
	}()
}

func (a *App) cherryPick(cm git.Commit) {
	if a.git.busy || a.git.root == "" {
		return
	}
	a.git.busy = true
	ctx, root, gen, scopeSeq := a.wsCtx, a.git.root, a.gen, a.git.scopeSeq
	go func() {
		err := git.CherryPick(ctx, root, cm.Hash)
		head, paused := "", false
		if err == nil {
			head = git.Resolve(ctx, root, "HEAD")
		} else {
			paused = git.Resolve(ctx, root, "CHERRY_PICK_HEAD") != ""
		}
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq {
				return
			}
			a.git.busy = false
			if err != nil {
				msg := gitErrLine(err)
				if paused {
					msg += " " + locales.GitCherryPickPaused()
				}
				a.fail(locales.MsgGit() + msg)
			} else {
				a.git.diffSeq++
				a.flash(locales.GitCherryPicked(cm.Short))
				a.revealLogCommit(head)
			}
			if !a.watching {
				a.refreshAll()
			} else {
				a.refreshGit()
			}
		})
	}()
}
