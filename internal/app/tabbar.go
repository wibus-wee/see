package app

import (
	"path/filepath"
	"runtime"
	"see/locales"
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// tabFileMenu adds to a file tab's context menu the items the
// navigator's rows offer for a file. Diff, log and other tabs without a
// file on disk get none of them.
func (a *App) tabFileMenu(m *ui.Menu, tab string, d *doc, diff *gitDiffTab) {
	c := ui.Current()
	if diff != nil || isDiffTab(tab) || d.untitled {
		return
	}
	path := tabPath(tab)
	// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
	services := c.Services()
	m.Item(commandLabel("navigator.reveal")).Disabled(!a.canRevealInProjectNavigator(path)).OnClick(func() {
		a.revealInProjectNavigator(path)
	})
	m.Item(commandLabel("history.file")).Disabled(a.git.root == "").OnClick(func() {
		a.showFileHistory(path)
	})
	m.Item(locales.MsgCopyPath()).OnClick(func() {
		services.WriteClipboard(path)
	})
	// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
	if runtime.GOOS == "darwin" && m.Item(locales.QuickLook()).Chosen() {
		if err := a.host.PreviewItem(path); err != nil {
			a.fail(locales.MsgCouldNotPreviewFile() + err.Error())
		}
	}
	m.Item(showInFolderLabel()).OnClick(func() {
		mygo.Shell.ShowItemInFolder(path)
	})
	m.Separator()
}

func (a *App) tabBar(g *group) {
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
	g.tabSel = slices.Index(g.order, g.active)
	// TODO(mygo 1.0): ui.TabsBase takes a signal in 1.0, not a pointer: keep g.tabSel in a *ui.Signal and pass it
	tabs := ui.TabsBase(&g.tabSel)
	// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .AlignItems is an attribute now: put s.Align(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .FillWidth is an attribute now: put s.Width(s.Fill) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	tabs.List.Background(colors().TabBar).FillWidth().Height(30).AlignItems(s.Stretch).BorderWidth(0, 0, 1, 0).BorderColor(colors().Hairline).Label(locales.MsgOpenFiles())
	// TODO(mygo 1.0): ui.Drop is gone: use el.OnDrop(func(v T, at ui.Point) { … })
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if v, ok := ui.Drop[*tabDrag](tabs.List); ok {
		a.queueTabDrop(v, g, sideNone, len(g.order))
	}
	tabs.List.Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
				} else if diff.branch != nil || diff.search != nil {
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
			// TODO(mygo 1.0): .Tab() takes no index in 1.0: the first call makes tab 0, the next tab 1, so call it in their order (it was i)
			// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Justify is an attribute now: put s.Justify(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .AlignItems is an attribute now: put s.Align(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .MinWidth is an attribute now: put s.MinWidth(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .MaxWidth is an attribute now: put s.MaxWidth(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Basis is an attribute now: put s.Basis(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Grow is an attribute now: put s.Grow(…) in the element's Style, given a signal or a function of the state
			tab := tabs.Tab().Grow(1).Basis(0).MaxWidth(260).MinWidth(90).Padding(0, 8).Gap(6).
				AlignItems(s.Center).Justify(s.Center).BorderWidth(0, 1, 0, 0).BorderColor(colors().Hairline)
			if tab.Clicked() && p == g.active {
				a.userActivateIn(g, p)
			}
			if tab.DoubleClicked() && g.preview == p {
				a.pinPreview(g, p)
			}
			tab.ContextMenu(func(m *ui.Menu) {
				a.tabFileMenu(m, p, d, diff)
				m.Item(commandLabel("tab.close")).OnClick(func() {
					a.closeTab(g, p)
				})
				// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
				if g.preview == p && m.Item(commandLabel("tab.keepPreview")).Chosen() {
					a.pinPreview(g, p)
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
			// TODO(mygo 1.0): ui.DragOver is gone: use el.OnDragOver(func(v T, over bool) { … })
			if v, over := ui.DragOver[*tabDrag](tab); over && v.path != p {
				tab.DrawOver(func(pt *ui.Painter, r ui.Rect) {
					pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: 2, H: r.H}, s.Palette.Accent, 0)
				})
			}
			if v, ok := ui.Drop[*tabDrag](tab); ok {
				a.queueTabDrop(v, g, sideNone, i)
			}
			hovered := tab.Hovered()
			switch {
			case active:
				tab.Background(colors().TabActive)
			case hovered:
				tab.Background(colors().TabHover)
			}
			if diff != nil && (diff.branch != nil || diff.search != nil) {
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
				isModified := d.buf != nil && d.buf.Modified() || diff != nil && diff.search != nil && diff.search.dirty()
				cl := ui.ButtonBase().Label(locales.MsgClose()+nameLabel).Tooltip(locales.MsgClose()+nameLabel).Style(s.Width(16), s.Height(16), s.Radius(4), s.Align(s.Center), s.Justify(s.Center)).KeepFocus()
				if hovered {
					cl.Children(func() { symbolIcon(icons.Close, 10, colors().Muted) })
					// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
					if cl.Hovered() {
						// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
						cl.Background(colors().Pill)
					}
				} else if isModified {
					cl.Children(func() { ui.Text("●").Style(s.FontSize(9), s.TextColor(s.Palette.Accent)) })
				}
				cl.OnClick(func() { a.closeTab(g, p) })
				if diff != nil && diff.search != nil {
					symbolIcon(icons.Search, 13, colors().Muted)
				} else if diff != nil && diff.page() {
					symbolIcon(icons.Git, 13, colors().Muted)
				} else {
					fileIcon(d.name, 13)
				}
				name := ui.Text(nameLabel).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1)).TruncateMiddle()
				if g.preview == p {
					// TODO(mygo 1.0): .Italic is an attribute now: put s.Italic(true) in the element's Style, given a signal or a function of the state
					name.Italic()
				}
				switch {
				case d.gone:
					// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Strikethrough is an attribute now: put s.Strikethrough(true) in the element's Style, given a signal or a function of the state
					name.Strikethrough().TextColor(colors().Muted)
				case !active:
					// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
					name.TextColor(colors().Muted)
				}
				if count[d.name] > 1 {
					parent := filepath.Base(filepath.Dir(path))
					if parentCount[tabNameParent{name: filepath.Base(path), parent: parent}] > 1 {
						parent = a.workspacePath(filepath.Dir(path))
					}
					// TODO(mygo 1.0): .TextColor(colors().Dim) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(parent).Style(s.FontSize(11), s.TextColor(colors().Dim), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(2)).TruncateMiddle()
				}
				if d.loadingVisible {
					ui.Spinner().Style(s.FontSize(10))
				}
				ui.Box().Style(s.Width(16), s.Height(16), s.NoShrink(true)) // balances the close button
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.maximized == g {
			ui.Box().Style(s.Grow(1))
			label := locales.Catalog.Format(i18n.Locale(), "restoreEditorLayout", nil)
			button := ui.ButtonBase().Style(s.Width(28), s.Height(28), s.NoShrink(true), s.Radius(4), s.Align(s.Center), s.Justify(s.Center)).KeepFocus().Label(label).Tooltip(label)
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if button.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				button.Background(colors().Pill)
			}
			button.Children(func() { symbolIcon(icons.SplitH, 14, colors().Muted) })
			button.OnClick(func() { a.maximized = nil })
		}
	})
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	if tabs.List.Changed() && g.tabSel >= 0 && g.tabSel < len(g.order) {
		a.userActivateIn(g, g.order[g.tabSel])
	}
}

func (a *App) diffJumpBar(g *group) {
	v := g.diffs[g.active]
	if v == nil || v.review != nil {
		return
	}
	// TODO(mygo 1.0): .Background(colors().Editor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(s.Width(s.Fill), s.Height(26), s.Padding(0, 6), s.Gap(5), s.Align(s.Center), s.Background(colors().Editor), s.BorderColor(colors().Separator), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(a.workspaceFolders) > 1 || len(a.git.repositories) > 1 {
			repositoryLabel := a.workspaceTitle()
			if a.git.root != "" {
				repositoryLabel = a.gitRepositoryLabel(a.git.root)
			}
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(repositoryLabel).Style(s.FontSize(12), s.TextColor(colors().Muted), s.SingleLine(true))
			symbolIcon(icons.Chevron, 9, colors().Dim)
		}
		label := v.label()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if v.search != nil {
			symbolIcon(icons.Search, 12, colors().Muted)
			ui.Text("“"+v.search.opts.Query+"”").Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(v.search.summary()).Style(s.FontSize(12), s.TextColor(colors().Muted), s.SingleLine(true))
			label = ""
		} else if v.branch != nil {
			symbolIcon(icons.Git, 12, colors().Muted)
			ui.Text(branchDiffText("gitSince")+" "+v.branch.baseName).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
			label = ""
		} else if v.log != nil {
			symbolIcon(icons.Git, 12, colors().Muted)
			ui.Text(v.name).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1)).TruncateMiddle()
			label = ""
		} else if v.commit != nil {
			symbolIcon(icons.Git, 12, colors().Muted)
			ui.Text(v.rev).Style(s.FontSize(12), s.SingleLine(true))
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(v.name).Style(s.FontSize(12), s.TextColor(colors().Muted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1)).TruncateMiddle()
			label = ""
		} else {
			fileIcon(filepath.Base(v.name), 12)
			ui.Text(v.name).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1)).TruncateMiddle()
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if label != "" {
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(label).Style(s.FontSize(12), s.TextColor(colors().Muted), s.SingleLine(true))
		}
		ui.Box().Style(s.Grow(1))
		if v.commit == nil || len(v.commit.files) > 0 {
			label, tip := diffWhitespaceText("msgWhitespaceChanges"), diffWhitespaceText("msgHideWhitespaceChanges")
			if a.cfg.HideWhitespaceChanges {
				tip = diffWhitespaceText("msgShowWhitespaceChanges")
			}
			// TODO(mygo 1.0): glyphToggle no longer takes a context: give the key to the element it makes with .Key
			glyphToggle(icons.DiffWhitespace, label, tip, a.cfg.HideWhitespaceChanges, false).OnClick(func() {
				a.toggleDiffWhitespace()
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if v.state != nil {
			unchangedTip := locales.MsgShowUnchangedDiffLines()
			if a.cfg.DiffShowUnchanged {
				unchangedTip = locales.MsgCollapseUnchangedDiffLines()
			}
			// TODO(mygo 1.0): glyphToggle no longer takes a context: give the key to the element it makes with .Key
			glyphToggle(icons.DiffUnchanged, locales.MsgShowUnchangedDiffLines(), unchangedTip, a.cfg.DiffShowUnchanged, false).OnClick(func() {
				a.toggleDiffUnchanged()
			})
			hunks := v.state.Hunks()
			if v.partial != nil && len(hunks) > 0 {
				i, _ := v.state.CurrentHunk()
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("%d / %d", max(0, i)+1, len(hunks)).Style(s.FontSize(11), s.TextColor(colors().Muted), s.SingleLine(true))
			}
			glyphButton(icons.ChangeUp, "Previous Change", "Previous Change", false, len(hunks) == 0).OnClick(func() {
				a.setFocusedGroup(g)
				a.goToChange(-1)
			})
			glyphButton(icons.ChangeDown, "Next Change", "Next Change", false, len(hunks) == 0).OnClick(func() {
				a.setFocusedGroup(g)
				a.goToChange(1)
			})
			if v.partial != nil && len(hunks) > 0 {
				a.gitDiffPartButton(v, hunks)
			}
			icon, label, tip := icons.DiffInline, locales.MsgInlineDiff(), locales.MsgShowChangesInline()
			if a.cfg.DiffUnified {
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
}

func (a *App) gitDiffPartButton(v *gitDiffTab, hunks []editor.DiffHunk) {
	part, canStageLines := gitSelectedPart(v.state, hunks)
	_, selected := v.state.SelectedLines()
	label := gitPartialText("gitStageSelectedLines")
	if v.staged {
		label = gitPartialText("gitUnstageSelectedLines")
	}
	if !selected {
		i, _ := v.state.CurrentHunk()
		part.hunk = hunks[max(0, i)]
		label = gitPartialText("gitStageHunk")
		if v.staged {
			label = gitPartialText("gitUnstageHunk")
		}
	}
	button := ui.Button(label).Key("git-diff-part").Style(s.FontSize(11), s.Height(20), s.Padding(0, 7), s.NoShrink(true)).KeepFocus().
		Disabled(a.git.busy || selected && !canStageLines).Tooltip(gitPartialText("gitPartialSelectionHint"))
	if selected {
		// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
		button.TextColor(s.Palette.Accent)
	}
	button.OnClick(func() { a.applyGitDiffPart(v, part) })
}

func (a *App) jumpBar(g *group) {
	c := ui.Current()
	tab := g.active
	p := tabPath(tab)
	if p == "" {
		return
	}
	if g == a.focus {
		a.refreshOutline()
	}
	d := a.docs[p]
	modified := d != nil && d.buf != nil && d.buf.Modified()
	showClose := !a.showsTabBar(g)
	showBytes := !isMarkdownTab(tab) && a.canViewBytes(p)
	showPreview := isMarkdown(p)
	if g.jumpBarTab != tab {
		if g.jumpBarTab != "" {
			g.jumpFiles, g.jumpFilesDirect = false, false
			g.jumpPathMenu, g.jumpSymbolPath = false, nil
			a.closeJumpSymbolPicker(g, false)
		}
		g.jumpBarTab = tab
	}
	segments := a.jumpBarSegments(g, p)
	pane := g.focusHandle.Bounds()
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	windowWidth, _ := c.Size()
	paneWidth := min(pane.W, windowWidth-pane.X)
	if paneWidth <= 0 {
		paneWidth = min(windowWidth, 640)
	}
	bodyWidth := paneWidth - 12 - 22 - 4
	for _, shown := range []bool{showClose, showBytes, showPreview} {
		if shown {
			bodyWidth -= 19 + 2
		}
	}
	layout := jumpBarInlineLayout(bodyWidth, segments, modified, g.preview == p)
	// TODO(mygo 1.0): .Background(colors().Editor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Height(26), s.Padding(0, 6), s.Gap(2), s.Align(s.Center), s.Background(colors().Editor), s.BorderColor(colors().Separator), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		g.relatedBounds = g.relatedHandle.Bounds()
		// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
		related := ui.ButtonBase().Key("related-items").Label(locales.MsgRelatedItems()).Tooltip(locales.MsgRelatedItems()).Style(s.Width(22), s.Height(22), s.Radius(4), s.Align(s.Center), s.Justify(s.Center)).Bind(&g.relatedHandle)
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
		if related.Hovered() || related.Pressed() || g.relatedOpen {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			related.Background(colors().Pill)
		}
		related.Children(func() { symbolIcon(icons.Related, 14, colors().Muted) })
		related.PopoverMenuButton(func(menu *ui.Menu) {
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
			// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
			if a.navigationEnabled(g.active, "typeHierarchy") && menu.Item(navigationText("typeHierarchy", "")).Chosen() {
				a.setFocusedGroup(g)
				a.showTypeHierarchyAt(g)
			}
		}, ui.PopoverMenuButtonOptions{Open: &g.relatedOpen, Panel: popoverMenuPanel})
		if !g.relatedOpen {
			g.counterpartMenu = nil
		}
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
			if g.hexPreview[p] {
				label, tip = locales.MsgFileText(), locales.MsgShowFile()
			}
			// TODO(mygo 1.0): this handler changes g.hexPreview, g.hexPreview[p], which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			glyphToggle(icons.Hex, label, tip, g.hexPreview[p], false).OnClick(func() {
				if g.hexPreview == nil {
					g.hexPreview = map[string]bool{}
				}
				g.hexPreview[p] = !g.hexPreview[p]
			})
		}
		if showPreview {
			label, tip := locales.MsgMarkdownPreview(), commandLabel("markdown.preview")
			if g.markdownPreview[p] || isMarkdownTab(tab) {
				label, tip = locales.MsgMarkdownSource(), locales.MsgShowMarkdownSource()
			}
			glyphToggle(icons.Markdown, label, tip+" ("+keyLabel("Cmd+Shift+", "V")+")", g.markdownPreview[p] || isMarkdownTab(tab), false).OnClick(func() {
				a.setFocusedGroup(g)
				if isMarkdownTab(tab) || g.markdownPreview[p] {
					delete(g.markdownPreview, p)
					a.openIn(g, p, goTo{})
				} else {
					a.openMarkdownTab(g)
				}
			})
		}
	})
}
