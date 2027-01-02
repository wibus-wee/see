package app

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/git"
	"see/locales"
)

// gitNavigator shows the selected repository's source control views.
func (a *App) gitNavigator() {
	ui.DynamicOn(func() uint64 { return a.gitViewRevision().Get() }, func(uint64) {
		a.gitNavigatorContent()
	})
}

func (a *App) gitNavigatorContent() {
	if a.git.root == "" && !a.gitRepositorySelectionEnabled() {
		msg := locales.GitLookingForRepository()
		if a.git.err != "" {
			msg = locales.GitNoRepositoryFound()
		}
		a.gitNavigatorEmpty(msg)
		return
	}
	// The checkout list is read here too, off the UI thread, so the
	// Repositories section can name worktrees and choosing one can opt it
	// into Changes without that section being opened first.
	if a.git.root != "" {
		a.syncGitWorktrees()
	}
	if a.showsRepositoryChanges() {
		a.gitWorkingCopiesNavigator()
		return
	}
	history := func() {
		a.gitHistoryHeader()
		if !a.git.historyClosed {
			a.historyNavigator()
		}
	}
	repositories := func() { a.gitRepositoriesSection() }
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.git.root == "" {
		msg := locales.GitLookingForRepository()
		switch {
		case a.git.err != "":
			msg = locales.GitNoRepositoryFound()
		case a.gitRepositorySelectionEnabled() && a.git.repositoriesLoaded && len(a.git.repositories) == 0:
			msg = locales.GitNoRepositoriesFound()
		case a.gitRepositorySelectionEnabled() && len(a.git.repositories) > 0:
			msg = locales.GitSelectRepositoryToSeeChanges()
		}
		changes := func() {
			ui.Column().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
				a.gitChangesHeader()
				a.gitNavigatorEmpty(msg)
			})
		}
		a.layoutGitSections(&a.git.split, changes, history, repositories)
		return
	}
	staged, unstaged, conflicts := 0, 0, 0
	for _, ch := range a.git.changes {
		if ch.Conflicted() {
			conflicts++
		}
		if gitChangeInSection(ch, true) {
			staged++
		}
		if gitChangeInSection(ch, false) {
			unstaged++
		}
	}
	changes := func() {
		ui.Column().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
			a.gitChangesHeader()
			ui.ScrollView().Key("git-changes-tree").Style(style.Grow(1), style.Width(style.Fill)).TrackScroll(a.gitChangesScroll()).Children(func() {
				ui.Column().Style(style.Width(style.Fill)).Children(func() {
					if !a.git.changesClosed {
						if a.git.stashing {
							a.stashBar(0)
						}
						if a.git.branchDiffMode == compareBaseMode {
							if conflicts > 0 {
								label := fmt.Sprintf("%s (%d)", gitConflictText("gitConflictedFiles"), conflicts)
								ui.Row().Style(style.Width(style.Fill), style.Height(gitSidebarGroupHeaderHeight), style.Padding(0, sidebarInset+gitSidebarTreeIndent)).Children(func() {
									ui.Button(label).Style(style.FontSize(gitSidebarGroupLabelSize), style.MinWidth(0), style.Shrink(1)).
										OnClick(func() { a.git.branchDiffMode = uncommittedMode; bumpGitView(a.git.viewRevision) })
								})
							}
							a.branchDiffNavigator()
						} else {
							if len(a.git.changes) == 0 {
								ui.Text(locales.MsgNoChanges()).Style(style.FontSize(a.sidebarFontSize), style.TextColor(mutedColor), style.Padding(gitSidebarEmptyInset, gitSidebarTextInset), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
							}
							if conflicts > 0 {
								a.gitSection("git-section:conflicted", gitConflictText("gitConflictedFiles"), conflicts, &a.git.conflictedClosed, 1, nil)
								if !a.git.conflictedClosed {
									a.gitChangeRows(a.git.root, nil, true, a.git.changes, gitChangeTreeSection{conflicted: true}, gitChangesInset)
								}
							}
							if staged > 0 {
								a.gitSection("git-section:staged", locales.MsgStagedChanges(), staged, &a.git.stagedClosed, 1, func() {
									a.gitSectionActions(a.git.root, nil, a.git.changes, true, a.git.busy)
								})
							}
							if !a.git.stagedClosed {
								a.gitRows(true)
							}
							if unstaged > 0 {
								a.gitSection("git-section:unstaged", locales.MsgUnstagedChanges(), unstaged, &a.git.unstagedClosed, 1, func() {
									a.gitSectionActions(a.git.root, nil, a.git.changes, false, a.git.busy)
								})
							}
							if !a.git.unstagedClosed {
								a.gitRows(false)
							}
						}
					}
					a.stashRows(1)
				})
			})
			if !a.git.changesClosed && a.git.branchDiffMode == uncommittedMode {
				a.gitCommitBar(a.git.root, nil, staged, conflicts > 0, 0)
			}
		})
	}
	if conflicts == 0 {
		a.git.conflictSplit = 0
	}
	split := &a.git.split
	if conflicts > 0 {
		if a.git.conflictSplit <= 0 {
			a.git.conflictSplit = max(a.git.split, 62)
		}
		split = &a.git.conflictSplit
	}
	a.layoutGitSections(split, changes, history, repositories)
}

// layoutGitSections stacks Changes, History and Repositories as folds:
// the open one shares the navigator's height with Changes, and the
// closed ones keep their heads at the foot of the section above. The
// repository tree takes the place of History while it is open, so the
// two long lists never squeeze each other into a strip.
func (a *App) layoutGitSections(split *float32, changes, history, repositories func()) {
	v := &a.git.repositoryView
	if v.open {
		a.git.historyClosed = true
	}
	pane := func(draw func()) {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(draw)
	}
	// The lower pane breathes under the divider, as the panes breathe
	// under the selector bar: without it the History head's row starts on
	// the divider's line.
	lowerPane := func(draw func()) {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(gitSidebarSectionTop, 0, 0, 0)).Children(draw)
	}
	if !a.git.historyClosed && *split <= 0 {
		*split = 40
	}
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	size := ui.NewSignal(*split)
	ui.Watch(size.Get, func(value, _ float32) { *split = value })
	switch {
	case !a.git.historyClosed:
		ui.SplitVerticalPercent(size,
			func() { pane(changes) },
			func() {
				lowerPane(func() {
					history()
					a.gitRepositoriesHeader()
				})
			}).Style(style.Grow(1), style.Width(style.Fill))
	case v.open:
		ui.SplitVerticalPercent(size,
			func() { pane(changes) },
			func() {
				lowerPane(func() {
					history()
					repositories()
				})
			}).Style(style.Grow(1), style.Width(style.Fill))
	default:
		ui.Column().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
			changes()
			history()
			a.gitRepositoriesHeader()
		})
	}
}

// gitRows lists the staged or unstaged changes as a tree of files and
// folders, folders first and each level in name order.
func (a *App) gitRows(staged bool) {
	a.gitChangeRows(a.git.root, nil, true, a.git.changes, gitChangeTreeSection{staged: staged}, gitChangesInset)
}

// gitChangeTreeSection is the section of changes a tree shows: staged,
// unstaged, or the conflicted files.
type gitChangeTreeSection struct {
	staged, conflicted bool
}

func (s gitChangeTreeSection) name() string {
	switch {
	case s.conflicted:
		return "conflicted"
	case s.staged:
		return "staged"
	}
	return "unstaged"
}

func (s gitChangeTreeSection) includes(ch git.Change) bool {
	if s.conflicted {
		return ch.Conflicted()
	}
	return gitChangeInSection(ch, s.staged)
}

func (a *App) gitChangeRows(root string, workingCopy *gitWorkingCopy, selectedCheckout bool, changes []git.Change, section gitChangeTreeSection, rowInset float32) {
	if a.git.changesFlat {
		a.gitChangeListRows(root, workingCopy, selectedCheckout, changes, section, rowInset)
		return
	}
	a.gitChangeTreeRows(root, workingCopy, selectedCheckout, changes, section, rowInset)
}

func (a *App) gitChangeListRows(root string, workingCopy *gitWorkingCopy, selectedCheckout bool, changes []git.Change, section gitChangeTreeSection, rowInset float32) {
	for _, change := range changes {
		if !section.includes(change) {
			continue
		}
		name := filepath.Base(change.Path)
		if section.conflicted {
			a.gitConflictRowIn(root, workingCopy, selectedCheckout, change, rowInset, 0, name, true)
		} else {
			a.gitRowIn(root, workingCopy, selectedCheckout, change, section.staged, rowInset, 0, name, true)
		}
	}
}

func (a *App) gitChangeTreeRows(root string, workingCopy *gitWorkingCopy, selectedCheckout bool, changes []git.Change, section gitChangeTreeSection, rowInset float32) {
	checkout := a.gitCheckout(workingCopy)
	folded := checkout.foldedChanges
	shown := make([]git.Change, 0, len(changes))
	for _, change := range changes {
		if section.includes(change) {
			shown = append(shown, change)
		}
	}
	key := func(path string) string {
		return section.name() + "\x00" + root + "\x00" + path
	}
	busy := checkout.busy || selectedCheckout && a.git.busy
	walkPathTree(buildPathTree(shown, func(ch git.Change) string { return ch.Path }), func(path string) bool {
		return folded[key(path)]
	}, func(node *pathTreeNode[git.Change], depth int) {
		if node.leaf {
			if section.conflicted {
				a.gitConflictRowIn(root, workingCopy, selectedCheckout, node.item, rowInset, depth, node.name, false)
			} else {
				a.gitRowIn(root, workingCopy, selectedCheckout, node.item, section.staged, rowInset, depth, node.name, false)
			}
			return
		}
		foldedKey := key(node.path)
		closed := folded[foldedKey]
		var discard func()
		if !section.staged && !section.conflicted {
			if targets := pathTreeItems(node); len(targets) > 0 {
				discard = func() {
					a.discardGitChanges(root, workingCopy, targets)
				}
			}
		}
		a.gitFolderRow("git-folder:"+foldedKey, node.name, node.path, rowInset, depth, closed, busy, discard, func() {
			a.toggleGitChangeFolder(checkout, foldedKey)
		})
	})
}

func (a *App) toggleGitChangeFolder(checkout *gitCheckoutState, key string) {
	defer bumpGitView(a.git.viewRevision)
	if checkout.foldedChanges == nil {
		checkout.foldedChanges = map[string]bool{}
	}
	if checkout.foldedChanges[key] {
		delete(checkout.foldedChanges, key)
	} else {
		checkout.foldedChanges[key] = true
	}
}

func (a *App) gitFolderRow(key, name, path string, rowInset float32, depth int, closed, busy bool, discard, toggle func()) {
	gitInsetRow(treeInset(rowInset, depth), func() {
		row := ui.Row().Key(key).Style(style.Width(style.Fill), style.Height(a.sidebarRowHeight), style.Gap(4), style.Radius(4), style.Align(style.Center))
		row.Style(hoverBackground(pillColor))
		hovered := ui.NewSignal(false)
		row.OnHover(hovered.Set)
		row.Children(func() {
			// The tree item is the button, so its actions are siblings and stay
			// in the accessibility tree; a tree item's children are tree rows.
			b := ui.ButtonBase().Label(name).Description(filepath.ToSlash(path)).
				Role(ui.RoleTreeItem).Level(depth+1).Expanded(!closed).
				Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Justify(style.Start), style.Gap(4), style.Padding(0)).KeepFocus().OnClick(toggle)
			b.Children(func() {
				treeChevron(!closed)
				ui.Dynamic(func() {
					treeLabel(treeLabelOptions{Name: name, Dir: true, Open: !closed, IconSize: a.sidebarIconSize(), FontSize: a.sidebarFontSize()})
				})
			})
			ui.Show(func() bool { return hovered.Get() && discard != nil }, func() {
				glyphButton(icons.GitDiscard, locales.Catalog.Format(i18n.Locale(), "msgDiscardChangesS", map[string]any{"path": path}), locales.DiscardChanges(), false, busy).OnClick(func() {
					discard()
				})
			})
		})
	})
}

func gitFileNameAndPath(path, oldPath string, fontSize func() float32) {
	ui.Row().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0)).Children(func() {
		if oldPath != "" {
			ui.Text(filepath.Base(oldPath)).Style(style.FontSize(fontSize), style.TextColor(mutedColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).TruncateMiddle()
			ui.Text(" → ").Style(style.FontSize(fontSize), style.TextColor(mutedColor), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
		}
		ui.Text(filepath.Base(path)).Style(style.FontSize(fontSize), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.MaxWidth(style.Percent(
			100)), style.NoShrink(true)).TruncateMiddle()

		if dir := filepath.Dir(path); dir != "." {
			ui.Text("\u00a0"+filepath.ToSlash(dir)).Style(style.FontSize(fontSize), style.TextColor(dimColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).TruncateMiddle()
		}
	})
}

func (a *App) gitSection(key, name string, count int, closed *bool, level int, actions func()) {
	a.gitFoldRow(gitFoldRowOptions{key: key, level: level, title: name, count: count, closed: *closed, actions: actions, toggle: func() { *closed = !*closed }})
}

// gitChangesViewButton switches the changes between a tree of folders
// and a flat list.
func (a *App) gitChangesViewButton() {
	icon, label := icons.List, locales.MsgListView()
	if a.git.changesFlat {
		icon, label = icons.Outline, locales.MsgTreeView()
	}
	// TODO(mygo 1.0): this handler changes a.git.changesFlat, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	glyphButton(icon, label, label, false, false).OnClick(func() {
		a.git.changesFlat = !a.git.changesFlat
		bumpGitView(a.git.viewRevision)
	})
}

// gitSectionActions holds a changes section's bulk actions: stage or
// unstage all of its changes, and discard all the unstaged ones.
func (a *App) gitSectionActions(root string, workingCopy *gitWorkingCopy, changes []git.Change, staged, busy bool) {
	checkout := a.gitCheckout(workingCopy)
	stage := func(staged bool) {
		a.stageGitChanges(root, workingCopy, staged, gitChangesInSection(checkout.changes, staged))
	}
	if staged {
		glyphButton(icons.Minus, locales.MsgUnstageAllChanges(), locales.MsgUnstageAllChanges(), false, busy).OnClick(func() {
			stage(true)
		})
		return
	}
	glyphButton(icons.Plus, locales.MsgStageAllChanges(), locales.MsgStageAllChanges(), false, busy).OnClick(func() {
		stage(false)
	})
	glyphButton(icons.GitDiscard, locales.MsgDiscardAllChanges(), locales.MsgDiscardAllChanges(), false, busy).OnClick(func() {
		a.discardGitChanges(root, workingCopy, gitChangesInSection(changes, false))
	})
}

func (a *App) gitRowIn(root string, workingCopy *gitWorkingCopy, selectedCheckout bool, ch git.Change, staged bool, rowInset float32, depth int, name string, showPath bool) {
	label, action := locales.MsgUnstaged(), locales.MsgStage()
	if staged {
		label, action = locales.MsgStaged(), locales.MsgUnstage()
	}
	checkout := a.gitCheckout(workingCopy)
	selected, changes := checkout.selected, checkout.changes
	busy := checkout.busy || selectedCheckout && a.git.busy
	changeKey := gitChangeKey(staged, ch.Path)
	tabKey := gitChangeTabKeyFor(root, ch, staged, workingCopy != nil && !selectedCheckout)
	gitInsetRow(treeInset(rowInset, depth), func() {
		container := ui.Row().Key(fmt.Sprintf("%t:%s", staged, ch.Path)).Style(style.Width(style.Fill), style.Height(a.sidebarRowHeight), style.Gap(2), style.Radius(4), style.Align(style.Center))
		hovered := ui.NewSignal(false)
		container.OnHover(hovered.Set)
		if selected[changeKey] {
			container.Style(style.Background(func() style.Color { return colors().SelectedRow }))
		} else if len(selected) == 0 && a.focus.active == tabKey {
			container.Style(style.Background(func() style.Color { return colors().SelectedRow }))
		} else {
			container.Style(hoverBackground(pillColor))
		}
		container.Children(func() {
			row := ui.ButtonBase().Label(label+locales.MsgDiff()+ch.Path).Tooltip(ch.Path).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Padding(2, 0), style.Radius(4))
			row.Drag(&tabDrag{change: &ch, staged: staged, root: root})
			row.Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(4), style.Align(style.Center)).Children(func() {
					if showPath {
						fileIcon(name, 15)
						gitFileNameAndPath(ch.Path, "", a.sidebarFontSize)
					} else {
						treeArrowSpace()
						ui.Dynamic(func() {
							treeLabel(treeLabelOptions{Name: name, IconSize: a.sidebarIconSize(), FontSize: a.sidebarFontSize()})
						})
					}
				})
			})
			row.OnClick(func() {
				defer bumpGitView(a.git.viewRevision)
				mods := ui.Current().Modifiers()
				if ch.Conflicted() {
					checkout.selected = nil
					checkout.selectionAnchor = ""
					a.showGitDiffInRepository(root, ch, false, a.focus, sideNone, len(a.focus.order), workingCopy)
					return
				}
				checkout.selectChange(changeKey, mods)
				if mods&(ui.Cmd|ui.Ctrl|ui.Shift) == 0 {
					a.selectGitChangeFromSidebar(root, ch, staged, workingCopy)
				}
			})
			ui.Show(hovered, func() {
				if ch.Work != 'D' && !(ch.Index == 'D' && ch.Work == ' ') {
					glyphButton(icons.GitOpen, locales.Catalog.Format(i18n.Locale(), "msgOpenFileS", map[string]any{"path": ch.Path}), locales.MsgOpenFileAction(), false, false).OnClick(func() {
						a.openGitFileIn(root, ch)
					})
				}
				if !staged && !ch.Conflicted() {
					glyphButton(icons.GitDiscard, locales.Catalog.Format(i18n.Locale(), "msgDiscardChangesS", map[string]any{"path": ch.Path}), locales.DiscardChanges(), false, busy).OnClick(func() {
						targets := []git.Change{ch}
						if selected[gitChangeKey(false, ch.Path)] {
							var selectedTargets []git.Change
							for _, c2 := range changes {
								if selected[gitChangeKey(false, c2.Path)] {
									selectedTargets = append(selectedTargets, c2)
								}
							}
							seen := map[string]bool{}
							var uniq []git.Change
							for _, t := range selectedTargets {
								if seen[t.Path] {
									continue
								}
								seen[t.Path] = true
								uniq = append(uniq, t)
							}
							if len(uniq) > 1 {
								targets = uniq
							}
						}
						a.discardGitChanges(root, workingCopy, targets)
					})
				}
				if !ch.Conflicted() {
					icon := icons.Plus
					if staged {
						icon = icons.Minus
					}
					glyphButton(icon, action+" "+ch.Path, action, false, busy).OnClick(func() {
						targets := []git.Change{ch}
						if selected[changeKey] {
							for _, c2 := range changes {
								if selected[gitChangeKey(staged, c2.Path)] {
									targets = append(targets, c2)
								}
							}
							// de-duplicate
							seen := map[string]bool{}
							var uniq []git.Change
							for _, t := range targets {
								if seen[t.Path] {
									continue
								}
								seen[t.Path] = true
								uniq = append(uniq, t)
							}
							targets = uniq
						}
						a.stageGitChanges(root, workingCopy, staged, targets)
					})
				}
			})
			status := ch.Work
			if staged {
				status = ch.Index
			}
			if status == '?' {
				status = 'U'
			}
			ui.Show(func() bool { return !hovered.Get() }, func() {
				a.lineCountsIn(ch.Path, staged, checkout.counts)
			})
			ui.Text(string(status)).Style(style.FontSize(11), style.TextColor(a.gitStatusColor(status)), style.Padding(0, 4), style.SingleLine(true), style.NoShrink(true))
		})
	})
}

// lineCountsIn shows the lines a change adds and deletes, as Peek's list.

func (a *App) lineCountsIn(path string, staged bool, counts [2]map[string]git.FileStat) {
	m := counts[1]
	if staged {
		m = counts[0]
	}
	f, ok := m[path]
	if !ok || f.Added < 0 {
		return
	}
	ui.Row().Style(style.Gap(4), style.NoShrink(true)).Children(func() {
		if f.Added > 0 {
			ui.Textf("+%d", f.Added).Style(style.FontSize(11), style.TextColor(a.gitStatusColor('A')), style.SingleLine(true))
		}
		if f.Deleted > 0 {
			ui.Textf("−%d", f.Deleted).Style(style.FontSize(11), style.TextColor(a.gitStatusColor('D')), style.SingleLine(true))
		}
	})
}
