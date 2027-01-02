package app

import (
	"fmt"
	"path/filepath"
	"runtime"
	"see/locales"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// tabFileMenu adds to a file tab's context menu the items the
// navigator's rows offer for a file. Diff, log and other tabs without a
// file on disk get none of them.
func (a *App) tabFileMenu(m *ui.Menu, tab string, d *doc, diff *gitDiffTab) {
	if diff != nil || isDiffTab(tab) || d.untitled {
		return
	}
	path := tabPath(tab)
	m.Item(commandLabel("navigator.reveal")).Disabled(!a.canRevealInProjectNavigator(path)).OnClick(func() {
		a.revealInProjectNavigator(path)
	})
	m.Item(commandLabel("history.file")).Disabled(a.git.root == "").OnClick(func() {
		a.showFileHistory(path)
	})
	m.Item(locales.MsgCopyPath()).OnClick(func() {
		a.copyText(path)
	})
	if runtime.GOOS == "darwin" {
		m.Item(locales.QuickLook()).OnClick(func() {
			if err := a.host.PreviewItem(path); err != nil {
				a.fail(locales.MsgCouldNotPreviewFile() + err.Error())
			}
		})
	}
	m.Item(showInFolderLabel()).OnClick(func() {
		mygo.Shell.ShowItemInFolder(path)
	})
	m.Separator()
}

func (a *App) tabBar(g *group) {
	bar := ui.Row().Style(s.Background(func() s.Color { return colors().TabBar }), s.Width(s.Fill), s.Height(30), s.Align(s.Stretch), s.BorderWidth(0, 0, 1, 0), s.BorderColor(hairlineColor))
	bar.Children(func() {
		a.tabStrip(g)
		if a.maximized == g {
			label := locales.Catalog.Format(i18n.Locale(), "restoreEditorLayout", nil)
			button := ui.ButtonBase().Style(s.Width(28), s.Height(28), s.NoShrink(true), s.Radius(4), s.Align(s.Center), s.Justify(s.Center)).KeepFocus().Label(label).Tooltip(label)
			button.Style(hoverBackground(pillColor))
			button.Children(func() { symbolIcon(icons.SplitH, 14, colors().Muted) })
			button.OnClick(func() { a.maximized = nil; a.touchLayout() })
		}
	})
}

func (a *App) tabStrip(g *group) {
	// Names shown by more than one tab get their folder too.
	type tabNameParent struct {
		name   string
		parent string
	}
	count := map[string]int{}
	parentCount := map[tabNameParent]int{}
	seen := map[string]bool{}
	for _, p := range g.order {
		path := tabPath(p)
		if v := g.diffs[p]; v != nil && v.localHistory != nil {
			path = v.localHistory.path
		}
		if !seen[path] {
			name := filepath.Base(path)
			parent := filepath.Base(filepath.Dir(path))
			count[name]++
			parentCount[tabNameParent{name: name, parent: parent}]++
			seen[path] = true
		}
	}
	tabs := ui.TabsBase(g.tabSel)
	if g.tabScroll == nil {
		g.tabScroll = ui.NewScrollState()
	}
	tabs.List.Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Stretch), s.Overflow(s.ScrollX)).Scrollbars(false).TrackScroll(g.tabScroll).Label(locales.MsgOpenFiles())
	tabs.List.OnScroll(func(ev ui.ScrollEvent) bool {
		if ev.DX != 0 || ev.DY == 0 {
			return false
		}
		g.tabScroll.ScrollTo(g.tabScroll.X()+ev.DY, 0)
		return true
	})
	tabs.List.OnDrop(func(v *tabDrag, _ ui.Point) { a.queueTabDrop(v, g, sideNone, len(g.order)) })
	tabs.List.OnChange(func() {
		if i := g.tabSel.Peek(); i >= 0 && i < len(g.order) {
			a.userActivateIn(g, g.order[i])
		}
	})
	listSize := tabs.List.Size()
	activeIndex := -1
	activePath := ""
	var activeTab ui.Element
	tabs.List.Children(func() {
		for i, p := range g.order {
			path := tabPath(p)
			d := a.docs[path]
			diff := g.diffs[p]
			if diff != nil {
				if diff.revision != nil {
					path = diff.revision.path
					d = &doc{name: localHistoryText("revisionTitle") + " · " + filepath.Base(path)}
				} else if diff.localHistory != nil {
					path = diff.localHistory.path
					d = &doc{name: diff.localHistory.name}
				} else if diff.branch != nil || diff.search != nil || diff.prList {
					path = ""
					d = &doc{name: diff.name}
				} else {
					d = &doc{name: filepath.Base(diff.name)}
					if !diff.cli && a.git.root != "" {
						path = filepath.Join(a.git.root, diff.name)
					}
				}
			}
			if d == nil {
				continue
			}
			active := p == g.active
			tab := tabs.Tab().Style(s.MaxWidth(260), s.MinWidth(90), s.Padding(0, 8), s.Gap(6),
				s.Align(s.Center), s.Justify(s.Center), s.BorderWidth(0, 1, 0, 0), s.BorderColor(hairlineColor))
			if active {
				activeIndex, activePath, activeTab = i, p, tab
			}
			tab.OnPointer(func(ev ui.PointerEvent) {
				if ev.Kind == ui.PointerRelease && ev.Button == 0 {
					if g.active == p && g.pendingPreview != nil {
						a.userActivateIn(g, p)
					}
					if ev.Clicks > 1 && g.preview == p {
						a.pinPreview(g, p)
					}
				}
			})
			tab.ContextMenu(func(m *ui.Menu) {
				a.tabFileMenu(m, p, d, diff)
				m.Item(commandLabel("tab.close")).OnClick(func() {
					a.closeTab(g, p)
				})
				if g.preview == p {
					m.Item(commandLabel("tab.keepPreview")).OnClick(func() { a.pinPreview(g, p) })
				}
				m.Item(commandLabel("tab.closeOthers")).OnClick(func() {
					a.closeTabs(g, p, closeOtherTabs)
				})
				m.Item(commandLabel("tab.closeRight")).OnClick(func() {
					a.closeTabs(g, p, closeRightTabs)
				})
				m.Item(commandLabel("tab.closeSaved")).OnClick(func() {
					a.closeTabs(g, p, closeSavedTabs)
				})
			})
			tab.Drag(&tabDrag{from: g, path: p})
			dropBefore := ui.NewSignal(false)
			tab.OnDragOver(func(v *tabDrag, over bool) {
				dropBefore.Set(over && v.path != p)
				tab.Repaint()
			})
			tab.OnDrop(func(v *tabDrag, _ ui.Point) { a.queueTabDrop(v, g, sideNone, i) })
			tab.DrawOver(func(pt *ui.Painter, r ui.Rect) {
				if dropBefore.Peek() {
					pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: 2, H: r.H}, s.Palette.Accent, 0)
				}
			})
			hovered := ui.NewSignal(false)
			tab.OnHover(hovered.Set).Style(hoverBackground(func() s.Color { return colors().TabHover }),
				s.Dynamic(func() s.Attr { return s.Checked(s.Background(colors().TabActive)) }))
			if diff != nil && (diff.branch != nil || diff.search != nil || diff.prList) {
				tab.Tooltip(diff.name)
			} else if d.untitled {
				tab.Tooltip(d.name)
			} else {
				tab.Tooltip(a.workspacePath(path))
			}
			tab.Children(func() {
				// The close button reveals on hover, as Safari and Xcode do;
				// at rest, an unsaved tab shows its dirty indicator in the same slot.
				nameLabel := d.name
				if isMarkdownTab(p) {
					nameLabel += " Preview"
				}
				if diff != nil && !diff.page() && diff.revision == nil {
					nameLabel += " (" + diff.label() + ")"
				}
				tab.Label(nameLabel)
				isModified := d.buf != nil && d.buf.Modified() || diff != nil && (diff.search != nil && diff.search.dirty() || diff.hasDirtyEditableDiff())
				cl := ui.ButtonBase().Label(locales.MsgClose()+nameLabel).Tooltip(locales.MsgClose()+nameLabel).Style(s.Width(16), s.Height(16), s.Radius(4), s.Align(s.Center), s.Justify(s.Center)).KeepFocus()
				cl.Style(hoverBackground(pillColor)).Children(func() {
					ui.Show(hovered, func() { symbolIcon(icons.Close, 10, colors().Muted) }, func() {
						if isModified {
							ui.Text("●").Style(s.FontSize(9), s.TextColor(s.Palette.Accent))
						}
					})
				})
				cl.OnClick(func() { a.closeTab(g, p) })
				if diff != nil && diff.search != nil {
					symbolIcon(icons.Search, 13, colors().Muted)
				} else if diff != nil && (diff.prList || diff.review != nil) {
					symbolIcon(icons.ReviewPR, 13, colors().Muted)
				} else if diff != nil && diff.page() {
					symbolIcon(icons.Git, 13, colors().Muted)
				} else {
					fileIcon(d.name, 13)
				}
				name := ui.Text(nameLabel).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1)).TruncateMiddle()
				if g.preview == p {
					name.Style(s.Italic(true))
				}
				switch {
				case d.gone:
					name.Style(s.Strikethrough(true), s.TextColor(mutedColor))
				case !active:
					name.Style(s.TextColor(mutedColor))
				}
				if count[d.name] > 1 {
					parent := filepath.Base(filepath.Dir(path))
					if parentCount[tabNameParent{name: filepath.Base(path), parent: parent}] > 1 {
						parent = a.workspacePath(filepath.Dir(path))
					}
					ui.Text(parent).Style(s.FontSize(11), s.TextColor(colors().Dim), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(2)).TruncateMiddle()
				}
				if d.loadingVisible {
					ui.Spinner().Style(s.FontSize(10))
				}
				ui.Box().Style(s.Width(16), s.Height(16), s.NoShrink(true)) // balances the close button
			})
		}
	})
	if activeIndex >= 0 {
		type revealKey struct {
			index, width int
		}
		ui.Watch(func() revealKey {
			return revealKey{index: g.tabSel.Get(), width: int(listSize.Get().Width)}
		}, func(v, _ revealKey) {
			if v.index != activeIndex || v.width == 0 {
				return
			}
			if g.tabRevealValid && g.tabRevealIndex == v.index && g.tabRevealWidth == v.width && g.tabRevealPath == activePath {
				return
			}
			activeTab.ScrollIntoView(ui.ScrollIntoViewOptions{})
			g.tabRevealValid = true
			g.tabRevealIndex = v.index
			g.tabRevealWidth = v.width
			g.tabRevealPath = activePath
		})
	}
}

func (a *App) diffJumpBar(g *group) {
	v := g.diffs[g.active]
	if v == nil || v.prList {
		return
	}
	ui.Dynamic(func() {
		switch {
		case v.uncommitted != nil:
			v.uncommitted.revisionSignal().Get()
		case v.branch != nil:
			v.branch.revisionSignal().Get()
		case v.review != nil:
			v.review.revisionSignal().Get()
		case v.commit != nil && v.commit.viewRevision != nil:
			v.commit.viewRevision.Get()
		case v.log != nil && v.log.viewRevision != nil:
			v.log.viewRevision.Get()
		case v.selectionHistory != nil:
			v.selectionHistory.revisionSignal().Get()
		}
		ui.Row().Style(s.Width(s.Fill), s.Height(26), s.Padding(0, 6), s.Gap(5), s.Align(s.Center), s.Background(colors().Editor), s.BorderColor(colors().Separator), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			if len(a.workspaceFolders) > 1 || len(a.git.repositories) > 1 {
				repositoryLabel := a.workspaceTitle()
				if a.git.root != "" {
					repositoryLabel = a.gitRepositoryLabel(a.git.root)
				}
				ui.Text(repositoryLabel).Style(s.FontSize(12), s.TextColor(colors().Muted), s.SingleLine(true))
				symbolIcon(icons.Chevron, 9, colors().Dim)
			}
			label := v.label()
			if v.search != nil {
				symbolIcon(icons.Search, 12, colors().Muted)
				ui.Text("“"+v.search.opts.Query+"”").Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
				ui.Text(v.search.summary()).Style(s.FontSize(12), s.TextColor(colors().Muted), s.SingleLine(true))
				label = ""
			} else if v.branch != nil {
				symbolIcon(icons.Git, 12, colors().Muted)
				ui.Text(branchDiffText("gitSince")+" "+v.branch.baseName).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
				label = ""
			} else if v.uncommitted != nil {
				symbolIcon(icons.Git, 12, colors().Muted)
				ui.Text(v.name).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
				label = ""
			} else if v.review != nil {
				rv := v.review
				symbolIcon(icons.ReviewPR, 12, colors().Muted)
				repoLabel := ""
				if rv.repo.Valid() {
					repoLabel = rv.repo.FullName()
				} else if rv.review != nil && rv.review.Repo.Valid() {
					repoLabel = rv.review.Repo.FullName()
				}
				if repoLabel != "" {
					ui.Text(repoLabel).Style(s.FontSize(12), s.TextColor(colors().Muted), s.SingleLine(true), s.NoShrink(true))
					symbolIcon(icons.Chevron, 8.5, colors().Dim)
				}
				prCrumb := v.name
				if rv.stack.overviewMode && rv.stack.hasStack() {
					prCrumb = fmt.Sprintf("Stack #%d (%d)", rv.stack.path[0].Number, len(rv.stack.path))
				} else if rv.review != nil {
					prCrumb = fmt.Sprintf("#%d", rv.review.Number)
				}
				ui.Text(prCrumb).Style(s.FontSize(12), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(colors().Text), s.SingleLine(true), s.NoShrink(true))

				files := rv.activeFiles()
				if idx := rv.activeFileIndex(); idx >= 0 && idx < len(files) {
					symbolIcon(icons.Chevron, 8.5, colors().Dim)
					activePath := filepath.ToSlash(files[idx].path)
					if rv.breadcrumbOpen == nil {
						rv.breadcrumbOpen = ui.NewSignal(false)
					}
					filePicker := ui.ButtonBase().Key("pr-breadcrumb-file").
						Label(activePath).Tooltip(activePath).
						Style(
							s.Direction(s.Horizontal), s.Height(20), s.Padding(0, 6), s.Radius(4),
							s.Gap(5), s.Align(s.Center), s.MinWidth(0), s.Shrink(1),
							s.Hover(s.Background(colors().Pill)),
						)
					filePicker.Children(func() {
						fileIcon(filepath.Base(activePath), 12)
						ui.Text(activePath).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1)).TruncateMiddle()
						symbolIcon(icons.Chevron, 8, colors().Muted).Style(s.Rotate(90))
					})
					filePicker.PopoverMenuButton(func(m *ui.Menu) {
						for _, f := range files {
							f := f
							itemPath := filepath.ToSlash(f.path)
							trail := fmt.Sprintf("+%d −%d", f.adds, f.dels)
							if rv.isFileViewed(f) {
								trail = "✓  " + trail
							}
							m.Item(itemPath).Trailing(trail).Checked(f.path == files[idx].path).OnClick(func() {
								a.jumpToPRFile(rv, f.path)
							})
						}
					}, ui.PopoverMenuButtonOptions{Open: rv.breadcrumbOpen, Panel: popoverMenuPanel()})
				}
				label = ""
			} else if v.log != nil {
				symbolIcon(icons.Git, 12, colors().Muted)
				ui.Text(v.name).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1)).TruncateMiddle()
				label = ""
			} else if v.commit != nil {
				symbolIcon(icons.Git, 12, colors().Muted)
				ui.Text(v.rev).Style(s.FontSize(12), s.SingleLine(true))
				ui.Text(v.name).Style(s.FontSize(12), s.TextColor(colors().Muted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1)).TruncateMiddle()
				label = ""
			} else {
				fileIcon(filepath.Base(v.name), 12)
				ui.Text(v.name).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1)).TruncateMiddle()
			}
			if label != "" {
				ui.Text(label).Style(s.FontSize(12), s.TextColor(colors().Muted), s.SingleLine(true))
			}
			ui.Box().Style(s.Grow(1))
			if v.commit == nil || len(v.commit.files) > 0 {
				label, tip := diffWhitespaceText("msgWhitespaceChanges"), diffWhitespaceText("msgHideWhitespaceChanges")
				if a.cfg.HideWhitespaceChanges {
					tip = diffWhitespaceText("msgShowWhitespaceChanges")
				}
				glyphToggle(icons.DiffWhitespace, label, tip, a.cfg.HideWhitespaceChanges, false).OnClick(func() {
					a.toggleDiffWhitespace()
				})
			}
			hasDiff := v.state != nil || v.branch != nil || v.uncommitted != nil || v.selectionHistory != nil || v.review != nil || v.commit != nil || (v.log != nil && v.log.detail != nil)
			a.diffViewedControls(v)
			if v.uncommitted != nil {
				single := v.uncommitted.singleFile
				modeIcon, modeTip := icons.Page, locales.MsgSingleFileMode()
				if single {
					modeIcon, modeTip = icons.List, locales.MsgAllFilesMode()
				}
				glyphToggle(modeIcon, modeTip, modeTip, single, false).OnClick(func() {
					v.uncommitted.setSingleFile(!single)
				})
				glyphButton(icons.Refresh, locales.MsgRefresh(), locales.MsgRefresh(), false, v.uncommitted.loading).OnClick(func() {
					a.loadUncommittedReview(v.uncommitted, true)
				})
			} else if v.branch != nil {
				single := v.branch.singleFile
				modeIcon, modeTip := icons.Page, locales.MsgSingleFileMode()
				if single {
					modeIcon, modeTip = icons.List, locales.MsgAllFilesMode()
				}
				glyphToggle(modeIcon, modeTip, modeTip, single, false).OnClick(func() {
					v.branch.setSingleFile(!single)
				})
			} else if v.review != nil {
				single := v.review.singleFile
				modeIcon, modeTip := icons.Page, locales.MsgSingleFileMode()
				if single {
					modeIcon, modeTip = icons.List, locales.MsgAllFilesMode()
				}
				glyphToggle(modeIcon, modeTip, modeTip, single, false).OnClick(func() {
					v.review.setSingleFile(!single)
				})
			}
			if hasDiff {
				unchangedTip := locales.MsgShowUnchangedDiffLines()
				if a.cfg.DiffShowUnchanged {
					unchangedTip = locales.MsgCollapseUnchangedDiffLines()
				}
				glyphToggle(icons.DiffUnchanged, locales.MsgShowUnchangedDiffLines(), unchangedTip, a.cfg.DiffShowUnchanged, false).OnClick(func() {
					a.toggleDiffUnchanged()
				})
				unified := a.effectiveDiffUnifiedFor(g)
				if !unified {
					glyphToggle(icons.Chain, locales.MsgDiffConnectors(), locales.MsgDiffConnectors(), !a.cfg.DiffNoConnectors, false).OnClick(func() {
						a.toggleDiffConnectors()
					})
				}
				if v.state != nil {
					if v.partRevision == nil {
						v.partRevision = ui.NewSignal(uint64(0))
					}
					ui.Dynamic(func() {
						v.partRevision.Get()
						if n := len(v.state.Hunks()); v.partial != nil && n > 0 {
							i, _ := v.state.CurrentHunk()
							ui.Textf("%d / %d", max(0, i)+1, n).Style(s.FontSize(11), s.TextColor(colors().Muted), s.SingleLine(true))
						}
					})
				}
				glyphButton(icons.ChangeUp, "Previous Change", "Previous Change", false, false).Disabled(func() bool { return !diffHasHunks(v) }).OnClick(func() {
					a.setFocusedGroup(g)
					a.goToChange(-1)
				})
				glyphButton(icons.ChangeDown, "Next Change", "Next Change", false, false).Disabled(func() bool { return !diffHasHunks(v) }).OnClick(func() {
					a.setFocusedGroup(g)
					a.goToChange(1)
				})
				if v.state != nil {
					ui.Dynamic(func() {
						v.partRevision.Get()
						a.gitViewRevision().Get()
						if hunks := v.state.Hunks(); v.partial != nil && len(hunks) > 0 {
							a.gitDiffPartButton(v)
						}
						if !v.staged && v.state.Editable && len(v.state.Hunks()) > 0 {
							a.gitDiffDiscardButton(v)
						}
					})
				}
				if _, _, _, canJump := a.diffSourceTarget(v); canJump {
					glyphButton(icons.GitOpen, locales.CommandJumpToSource(), locales.CommandJumpToSource(), false, false).OnClick(func() {
						a.jumpToDiffSourceIn(g)
					})
				}
				icon, label, tip := icons.DiffInline, locales.MsgInlineDiff(), locales.MsgShowChangesInline()
				if unified {
					icon, label, tip = icons.DiffSplit, locales.MsgSideBySide(), locales.MsgShowChangesSideBySide()
				}
				glyphButton(icon, label, tip, false, false).OnClick(func() {
					a.toggleDiffLayout()
				})
			}
			if !a.showsTabBar(g) {
				label := locales.MsgClose() + filepath.Base(v.name) + " (" + v.label() + ")"
				if v.branch != nil {
					label = locales.MsgClose() + v.name
				}
				glyphButton(icons.Close, label, locales.MsgCloseDiff(), false, false).OnClick(func() {
					a.closeTab(g, g.active)
				})
			}
		})
	})
}

func (a *App) gitDiffPartButton(v *gitDiffTab) {
	_, canStageLines := gitSelectedPart(v.state, v.state.Hunks())
	_, selected := v.state.SelectedLines()
	label := gitPartialText("gitStageSelectedLines")
	if v.staged {
		label = gitPartialText("gitUnstageSelectedLines")
	}
	if !selected {
		label = gitPartialText("gitStageHunk")
		if v.staged {
			label = gitPartialText("gitUnstageHunk")
		}
	}
	button := ui.Button(label).Key("git-diff-part").Style(s.FontSize(11), s.Height(20), s.Padding(0, 7), s.NoShrink(true)).KeepFocus().
		Disabled(a.git.busy || selected && !canStageLines).Tooltip(gitPartialText("gitPartialSelectionHint"))
	if selected {
		button.Style(s.TextColor(s.Palette.Accent))
	}
	button.OnClick(func() {
		hunks := v.state.Hunks()
		if len(hunks) == 0 {
			return
		}
		part, ok := gitSelectedPart(v.state, hunks)
		if _, selected := v.state.SelectedLines(); selected {
			if !ok {
				return
			}
		} else {
			i, _ := v.state.CurrentHunk()
			part.hunk = hunks[max(0, i)]
		}
		a.applyGitDiffPart(v, part)
	})
}

func (a *App) gitDiffDiscardButton(v *gitDiffTab) {
	_, canDiscardLines := gitSelectedPart(v.state, v.state.Hunks())
	_, selected := v.state.SelectedLines()
	label := locales.MsgDiscardHunk()
	if selected {
		label = locales.MsgDiscardSelectedLines()
	}
	button := ui.Button(label).Key("git-diff-discard").Style(s.FontSize(11), s.Height(20), s.Padding(0, 7), s.NoShrink(true)).KeepFocus().
		Disabled(a.git.busy || selected && !canDiscardLines)
	button.OnClick(func() {
		hunks := v.state.Hunks()
		if len(hunks) == 0 {
			return
		}
		part, ok := gitSelectedPart(v.state, hunks)
		if _, selected := v.state.SelectedLines(); selected {
			if !ok {
				return
			}
		} else {
			i, _ := v.state.CurrentHunk()
			part.hunk = hunks[max(0, i)]
		}
		if discardDiffPart(v.state, part) {
			bumpGitView(v.partRevision)
		}
	})
}

func (a *App) jumpBar(g *group, paneWidth float32) {
	c := ui.Current()
	tab := g.active
	p := tabPath(tab)
	if p == "" {
		return
	}
	d := a.docs[p]
	if d != nil {
		// The preview toggle follows the language the status bar shows;
		// re-run this bar when the document's language changes.
		d.languageSignal().Get()
	}
	modified := d != nil && d.buf != nil && d.buf.Modified()
	showClose := !a.showsTabBar(g)
	showBytes := !isMarkdownTab(tab) && a.canViewBytes(p)
	showPreview := markdownDocument(d) || isMarkdownTab(tab)
	showSplit := !isMarkdownTab(tab) && splitPreviewDocument(d)
	segments := a.jumpBarSegments(g, p)
	windowWidth := c.Size().Get().Width
	if pane := g.focusHandle.Bounds(); pane.W > 0 {
		paneWidth = min(paneWidth, windowWidth-pane.X)
	}
	if paneWidth <= 0 {
		paneWidth = min(windowWidth, 640)
	}
	bodyWidth := paneWidth - 12 - 22 - 4
	for _, shown := range []bool{showClose, showBytes, showPreview, showSplit} {
		if shown {
			bodyWidth -= 19 + 2
		}
	}
	layout := jumpBarInlineLayout(bodyWidth, segments, modified, g.preview == p)
	ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Height(26), s.Padding(0, 6), s.Gap(2), s.Align(s.Center), s.Background(colors().Editor), s.BorderColor(colors().Separator), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		related := ui.ButtonBase().Key("related-items").Label(locales.MsgRelatedItems()).Tooltip(locales.MsgRelatedItems()).Style(s.Width(22), s.Height(22), s.Radius(4), s.Align(s.Center), s.Justify(s.Center)).Ref(&g.relatedHandle)
		if g.relatedOpen == nil {
			g.relatedOpen = ui.NewSignal(false)
		}
		related.Style(pressBackground(pillColor), s.Dynamic(func() s.Attr {
			if g.relatedOpen.Get() {
				return s.Background(pillColor)
			}
			return s.Of()
		}))
		related.Children(func() { symbolIcon(icons.Related, 14, colors().Muted) })
		related.PopoverMenuButton(func(menu *ui.Menu) {
			g.relatedBounds = related.Bounds()
			a.addCounterpartsMenu(menu, g)
			menu.Separator()
			menu.Item(locales.InspectorCallers()).OnClick(func() {
				a.setFocusedGroup(g)
				a.findUsagesAt(true, ui.Point{X: g.relatedBounds.X, Y: g.relatedBounds.Y + g.relatedBounds.H}, true)
			})
			menu.Item(locales.MsgReferences()).OnClick(func() {
				a.setFocusedGroup(g)
				a.findUsagesAt(false, ui.Point{X: g.relatedBounds.X, Y: g.relatedBounds.Y + g.relatedBounds.H}, true)
			})
			menu.Item(locales.CallHierarchy()).OnClick(func() {
				a.setFocusedGroup(g)
				a.showCallHierarchyAt(g)
			})
			if a.navigationEnabled(g.active, "typeHierarchy") {
				menu.Item(navigationText("typeHierarchy", "")).OnClick(func() {
					a.setFocusedGroup(g)
					a.showTypeHierarchyAt(g)
				})
			}
		}, ui.PopoverMenuButtonOptions{Open: g.relatedOpen, Panel: popoverMenuPanel()})
		ui.Watch(g.relatedOpen.Get, func(open, _ bool) {
			if !open {
				g.counterpartMenu = nil
			}
		})
		a.jumpBarPath(g, segments, layout, tab, modified)
		ui.Box().Key("jumpbar-spacer").Style(s.Grow(1), s.MinWidth(0))
		if showClose {
			name := filepath.Base(p)
			if d := a.docs[p]; d != nil {
				name = d.name
			}
			if isMarkdownTab(tab) {
				name += " " + locales.MsgPreview()
			}
			glyphButton(icons.Close, locales.MsgClose()+name, locales.MsgCloseFile(), false, false).OnClick(func() {
				a.closeTab(g, tab)
			})
		}
		if showBytes {
			label, tip := locales.MsgFileBytes(), locales.MsgShowFileBytes()
			if g.hexPreview[tab] {
				label, tip = locales.MsgFileText(), locales.MsgShowFile()
			}
			glyphToggle(icons.Hex, label, tip, g.hexPreview[tab], false).OnClick(func() {
				if g.hexPreview == nil {
					g.hexPreview = map[string]bool{}
				}
				if g.hexPreview[tab] {
					delete(g.hexPreview, tab)
				} else {
					g.hexPreview[tab] = true
					delete(g.markdownPreview, p)
				}
				a.onTabVisibilityChanged()
				g.touch()
			})
		}
		if showPreview {
			label, tip := locales.MsgMarkdownPreview(), commandLabel("markdown.preview")
			if g.markdownPreview[p] || isMarkdownTab(tab) {
				label, tip = locales.MsgMarkdownSource(), locales.MsgShowMarkdownSource()
			}
			glyphToggle(icons.Markdown, label, a.commandTooltip("markdown.preview", tip), g.markdownPreview[p] || isMarkdownTab(tab), false).OnClick(func() {
				a.setFocusedGroup(g)
				if isMarkdownTab(tab) || g.markdownPreview[p] {
					delete(g.markdownPreview, p)
					delete(g.hexPreview, p)
					a.openIn(g, p, goTo{})
					a.onTabVisibilityChanged()
					g.touch()
				} else {
					a.openMarkdownTab(g)
				}
			})
		}
		if showSplit {
			label, tip := locales.MsgSideBySidePreview(), locales.MsgToggleSideBySidePreview()
			glyphToggle(icons.DiffSplit, label, tip, a.splitPreviewEnabled(g, p), false).OnClick(func() {
				a.setFocusedGroup(g)
				a.toggleSplitPreview(g, p)
			})
		}
	})
}
