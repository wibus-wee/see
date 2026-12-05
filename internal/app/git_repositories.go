package app

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"see/internal/git"
	"see/locales"
)

var (
	icGitTag     = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round"><path d="M3 4h8l10 10-7 7L3 10z"/><circle cx="7.5" cy="8" r="0.8"/></svg>`))
	icGitRemote  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7"><circle cx="12" cy="12" r="9"/><ellipse cx="12" cy="12" rx="4" ry="9"/><path d="M3 12h18"/></svg>`))
	icGitCurrent = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="m5 12 4 4 10-10"/></svg>`))
	// icWorktree is stacked checkouts, as git worktree add makes them.
	icWorktree = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="3.5" width="18" height="7" rx="2"/><path d="M6 14h12M6 17.5h9"/><path d="M10.5 21h3"/></svg>`))
)

type repositoryNavigator struct {
	page                                                  int
	rootClosed, branchesClosed, tagsClosed, remotesClosed bool
	worktreesClosed                                       bool
	closedRemotes                                         map[string]bool
	tag                                                   *gitTagDialog
}

type gitTagDialog struct {
	hash, target, name, message, err string
	saving                           bool
}

func (a *App) gitNavigatorTabs(c *ui.Context) {
	page := &a.git.repositoryView.page
	ui.Row(c).FillWidth().Shrink(0).Padding(0, sidebarInset, 4, sidebarInset).Children(func() {
		tabs := ui.TabsBase(c, page, 2)
		tabs.List.FillWidth().Height(gitSidebarTabsHeight).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			for i, label := range []string{locales.GitRepositoryChanges(), locales.GitRepositories()} {
				tab := tabs.Tab(i).Height(18).Padding(0, 5).Radius(3).Label(label)
				active := i == *page
				textColor := c.Theme().Text
				if active {
					textColor = ui.RGB(255, 255, 255)
					tab.Background(c.Theme().Accent)
				}
				tab.TextColor(textColor)
				tab.Children(func() {
					ui.Text(c, label).FontSize(gitSidebarGroupLabelSize).FontWeight(400).TextColor(textColor).
						SingleLine().Ellipsis("…").MinWidth(0)
				})
			}
		})
	})
}

func (a *App) gitRepositories(c *ui.Context) {
	v, repo := &a.git.repositoryView, a.git.repository
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(0, sidebarInset, 6, sidebarInset).Children(func() {
			if a.gitRepositorySelectionEnabled() {
				if !a.git.repositoriesLoaded {
					ui.Text(c, locales.GitScanningRepositories()).FontSize(11).TextColor(colors(c).Muted).Padding(4, 8)
				} else if len(a.git.repositories) == 0 {
					ui.Text(c, locales.GitNoRepositoriesFound()).FontSize(11).TextColor(colors(c).Muted).Padding(4, 8)
				} else {
					for _, root := range a.git.repositories {
						a.gitRepositoryChoice(c, root)
					}
				}
				if a.git.root == "" {
					if len(a.git.repositories) > 0 {
						ui.Text(c, locales.GitSelectRepositoryToSeeChanges()).FontSize(11).TextColor(colors(c).Muted).Padding(4, 8)
					}
					return
				}
			}
			if a.git.root == "" {
				ui.Text(c, locales.GitNoRepositoryFound()).FontSize(11).TextColor(colors(c).Muted).Padding(4, 8)
				return
			}
			repoDisclosure(c.Key("root"), 0, a.gitRepositoryLabel(a.git.root), icGit, v.rootClosed,
				func() { v.rootClosed = !v.rootClosed }, nil)
			if v.rootClosed {
				return
			}
			repoDisclosure(c.Key("branches"), 1, locales.GitRepositoryBranches(), icBranches, v.branchesClosed,
				func() { v.branchesClosed = !v.branchesClosed }, nil)
			if !v.branchesClosed {
				for _, ref := range repo.Branches {
					current := ref.Name == repo.Current
					a.repositoryRef(c, 2, ref, icBranches, current, func(m *ui.Menu) {
						if m.Item(locales.GitSwitchToBranch()).Disabled(current || a.git.busy).Chosen() {
							ctx, root := a.wsCtx, a.git.root
							a.runBranchJob(locales.GitSwitchedToBranch(ref.Name), func() error {
								return git.Switch(ctx, root, git.Branch{Name: ref.Name}, nil)
							})
						}
						m.Separator()
						if m.Item(locales.GitDeleteBranchAction()).Disabled(current || a.git.busy).Chosen() {
							a.confirmDelete(locales.GitDeleteBranchAction(), locales.GitDeleteBranchQuestion(ref.Name), locales.GitDeletedBranch(ref.Name),
								func(ctx context.Context, root string) error { return git.DeleteBranch(ctx, root, ref.Name) })
						}
					})
				}
				if len(repo.Branches) == 0 {
					repoEmpty(c.Key("no-branches"), 2, locales.GitNoBranches())
				}
			}
			repoDisclosure(c.Key("tags"), 1, locales.GitRepositoryTags(), icGitTag, v.tagsClosed,
				func() { v.tagsClosed = !v.tagsClosed }, func() {
					label := locales.GitCreateTagAction()
					if glyphButton(c, icAdd, label, label, false, a.git.busy || a.git.head == "").Clicked() {
						a.openCreateTag(a.git.head, a.git.branch)
					}
				})
			if !v.tagsClosed {
				for _, ref := range repo.Tags {
					a.repositoryRef(c, 2, ref, icGitTag, false, func(m *ui.Menu) {
						if m.Item(locales.GitDeleteTagAction()).Disabled(a.git.busy).Chosen() {
							a.confirmDelete(locales.GitDeleteTagAction(), locales.GitDeleteTagQuestion(ref.Name), locales.GitDeletedTag(ref.Name),
								func(ctx context.Context, root string) error { return git.DeleteTag(ctx, root, ref.Name) })
						}
					})
				}
				if len(repo.Tags) == 0 {
					repoEmpty(c.Key("no-tags"), 2, locales.GitNoTags())
				}
			}
			a.gitWorktreesNavigator(c)
			repoDisclosure(c.Key("remotes"), 1, locales.GitRepositoryRemotes(), icGitRemote, v.remotesClosed,
				func() { v.remotesClosed = !v.remotesClosed }, nil)
			if !v.remotesClosed {
				for _, remote := range repo.Remotes {
					closed := v.closedRemotes[remote.Name]
					repoDisclosure(c.Key("remote:"+remote.Name), 2, remote.Name, icGitRemote, closed, func() {
						if v.closedRemotes == nil {
							v.closedRemotes = make(map[string]bool)
						}
						v.closedRemotes[remote.Name] = !closed
					}, nil)
					if !closed {
						for _, ref := range remote.Branches {
							a.repositoryRef(c, 3, ref, icBranches, false, func(m *ui.Menu) {
								if m.Item(locales.GitDeleteRemoteBranchAction()).Disabled(a.git.busy).Chosen() {
									remoteName, branch := remote.Name, ref.Name
									a.confirmDelete(locales.GitDeleteRemoteBranchAction(), locales.GitDeleteRemoteBranchQuestion(branch, remoteName), locales.GitDeletedRemoteBranch(branch, remoteName),
										func(ctx context.Context, root string) error {
											return git.DeleteRemoteBranch(ctx, root, remoteName, branch)
										})
								}
							})
						}
						if len(remote.Branches) == 0 {
							repoEmpty(c.Key("empty:"+remote.Name), 3, locales.GitNoRemoteBranches())
						}
					}
				}
				if len(repo.Remotes) == 0 {
					repoEmpty(c.Key("no-remotes"), 2, locales.GitNoRemotes())
				}
			}
		})
	})
}

func (a *App) gitRepositoryChoice(c *ui.Context, root string) {
	label := a.gitRepositoryLabel(root)
	selected := root == a.git.root
	row := ui.ButtonBase(c.Key("repository:"+root)).FillWidth().Height(gitSidebarRowHeight).Shrink(0).AlignItems(ui.Center).
		Label(label).Tooltip(root).Gap(5).Radius(5).Padding(0, 6).KeepFocus().OnClick(func() { a.selectGitRepository(root) })
	if selected {
		row.Background(c.Theme().Accent.Alpha(0.12))
	} else if row.Hovered() {
		row.Background(colors(c).Pill)
	}
	row.Children(func() {
		symbolIcon(c, icGit, 13, colors(c).Muted)
		ui.Text(c, label).Grow(1).MinWidth(0).FontSize(12).SingleLine().Ellipsis("…")
		if selected {
			symbolIcon(c, icGitCurrent, 13, c.Theme().Accent)
		}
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
	if a.git.busy || a.git.root == "" || a.deleteConfirm != nil || a.wsCtx == nil {
		return
	}
	ctx, root := a.wsCtx, a.git.root
	q := &confirmation{message: message}
	q.actions = []action{
		{label, func() {
			if a.deleteConfirm != q || a.git.busy {
				return
			}
			a.deleteConfirm = nil
			a.runBranchJob(done, func() error { return remove(ctx, root) })
		}},
		{locales.Cancel(), func() {
			if a.deleteConfirm == q {
				a.deleteConfirm = nil
			}
		}},
	}
	a.deleteConfirm = q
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
	a.deleteConfirm = nil
	a.git.history = gitHistory{all: history.all, seq: history.seq + 1, list: history.list, stale: true}
	a.reconcileGitWorkingCopies()
	if root != "" {
		a.refreshGit()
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

func repoDisclosure(c *ui.Context, depth float32, title string, icon *ui.SVG, closed bool, toggle func(), actions func()) {
	ui.Row(c).FillWidth().Height(gitSidebarRowHeight).Shrink(0).AlignItems(ui.Center).Children(func() {
		b := ui.ButtonBase(c).Grow(1).MinWidth(0).Height(gitSidebarRowHeight).Label(title).Expanded(!closed).AlignItems(ui.Center).Justify(ui.Start).
			Padding(0, 4, 0, 4+depth*treeRowStep).Gap(5).Radius(5).KeepFocus().OnClick(toggle)
		if b.Hovered() {
			b.Background(colors(c).Pill)
		}
		b.Children(func() {
			treeChevron(c, !closed)
			symbolIcon(c, icon, 13, colors(c).Muted)
			ui.Text(c, title).FontSize(12).Bold().SingleLine().Ellipsis("…").MinWidth(0)
		})
		if actions != nil {
			actions()
		}
	})
}

func repoEmpty(c *ui.Context, depth float32, label string) {
	ui.Text(c, label).Height(gitSidebarRowHeight).FontSize(12).TextColor(colors(c).Muted).Padding(2, 4, 0, 17+depth*12).SingleLine()
}

func (a *App) repositoryRef(c *ui.Context, depth float32, ref git.Ref, icon *ui.SVG, current bool, menu func(*ui.Menu)) {
	color := c.Theme().Accent
	label := ref.Name
	if current {
		label = locales.GitCurrentBranch(ref.Name)
	}
	row := ui.ButtonBase(c.Key(ref.FullName)).FillWidth().Height(gitSidebarRowHeight).Shrink(0).AlignItems(ui.Center).
		Label(label).Tooltip(label).Gap(5).Radius(5).Padding(0, 6, 0, 17+depth*12).KeepFocus().
		OnClick(func() {
			if h := &a.git.history; !current && !h.all {
				h.all, h.stale = true, true
			}
			a.revealLogRef(ref.FullName + "^{commit}")
		})
	if current || row.Hovered() {
		row.Background(color.Alpha(0.12))
	}
	if menu != nil {
		row.ContextMenu(menu)
	}
	row.Children(func() {
		symbolIcon(c, icon, 13, color)
		ui.Text(c, ref.Name).Grow(1).MinWidth(0).FontSize(12).SingleLine().Ellipsis("…")
		if current {
			symbolIcon(c, icGitCurrent, 13, color)
		}
	})
}

func (a *App) openCreateTag(hash, target string) {
	if !a.git.busy && hash != "" {
		a.git.repositoryView.tag = &gitTagDialog{hash: hash, target: target}
	}
}

func (a *App) createTagDialog(c *ui.Context) {
	q := a.git.repositoryView.tag
	closeDialog := func() {
		if !q.saving {
			a.git.repositoryView.tag = nil
		}
	}
	if c.Shortcut(0, ui.KeyEscape) && !q.saving {
		closeDialog()
		return
	}
	ui.Overlay(c, func() {
		ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().Padding(12).
			Background(ui.RGBA(0, 0, 0, 0.18)).OnClick(closeDialog).Children(func() {
			ui.Column(c).FillWidth().MaxWidth(380).Radius(12).Padding(14).Gap(6).
				Background(colors(c).Popover).Border(1, colors(c).PopoverEdge).
				Shadow(0, 18, 48, 0, ui.RGBA(0, 0, 0, 0.5)).OnClick(func() {}).Children(func() {
				ui.Text(c, locales.GitCreateTag()).FontSize(15).Bold()
				ui.Text(c, q.target).FontSize(12).TextColor(colors(c).Muted).SingleLine()
				name := locales.GitTagName()
				ui.Text(c, name).FontSize(12).Padding(4, 0, 0, 0)
				in := ui.TextInput(c, &q.name).Label(name).Placeholder("v1.0.0").FillWidth().
					Height(28).FontSize(13).Padding(0, 8).ReadOnly(q.saving).AutoFocus()
				if in.Submitted() {
					a.submitTag(q)
				}
				message := locales.GitTagMessage()
				ui.Text(c, message).FontSize(12).Padding(4, 0, 0, 0)
				ui.TextArea(c, &q.message).Label(message).FillWidth().Height(68).
					FontSize(13).Padding(5, 8).ReadOnly(q.saving)
				if q.err != "" {
					ui.Text(c, q.err).FontSize(12).TextColor(colors(c).Err).Wrap()
				}
				ui.Row(c).FillWidth().Gap(6).Padding(4, 0, 0, 0).AlignItems(ui.Center).Children(func() {
					if q.saving {
						ui.Spinner(c).FontSize(12)
					}
					ui.Box(c).Grow(1)
					if ui.Button(c, locales.Cancel()).Height(26).Disabled(q.saving).Clicked() {
						closeDialog()
					}
					if ui.Button(c, locales.GitCreateTag()).Height(26).Disabled(a.git.busy || strings.TrimSpace(q.name) == "").Clicked() {
						a.submitTag(q)
					}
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
func (a *App) gitNavigatorEmpty(c *ui.Context, msg string) {
	ui.Column(c).Padding(12, 10).Gap(8).Children(func() {
		ui.Text(c, msg).TextColor(colors(c).Muted).FontSize(12).Tooltip(a.git.err)
		if !a.gitRepositoryMissing() {
			return
		}
		ui.Button(c, locales.GitInitializeRepository()).FontSize(12).Height(26).Padding(2, 10).
			Tooltip(a.root).Disabled(a.git.initializing).OnClick(a.initGitRepository)
	})
}

// gitRepositoryMissing reports whether looking for the workspace's
// repository finished without finding one. A workspace of several folders
// offers each folder on the Repositories page instead, so only a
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
