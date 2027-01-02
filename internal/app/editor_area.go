package app

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
	"see/locales"
)

// tabDrag is a tab, or a file of the tree, being dragged: onto a tab bar
// it goes among the tabs, onto an editor's edge it splits the editor.
type tabDrag struct {
	from   *group // nil for a file of the tree
	path   string
	change *git.Change
	staged bool
	root   string
}

func (a *App) editorArea() {
	frameStart := a.beginFrameDiag()
	defer a.endFrameDiag(frameStart)
	if a.rightSidebarLayoutRev == nil {
		a.rightSidebarLayoutRev = ui.NewSignal(uint64(0))
	}
	if target := a.focusGroupTarget; target != nil && (a.layout.find(target) == nil || target.focusHandle.FocusWithin()) {
		a.focusGroupTarget = nil
	}
	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.Overflow(style.ClipX)).Children(func() {
			ui.DynamicOn(a.trustBannerSignal().Get, func(show bool) {
				if show && a.trustBannerShown() {
					a.trustBanner()
				}
			})
			ui.DynamicOn(a.confirm.Get, func(q *confirmation) {
				if q != nil && q.inWindow {
					a.banner(colors().WarnBg, q.message, q.actions)
				}
			})
			a.editorsAndPanel(func() {
				var workspace ui.Element
				ui.Column().Key("regex-tool-editor-workspace").Style(style.Width(style.Fill), style.Height(style.Fill)).Ref(&workspace).Children(func() {
					ui.Dynamic(func() {
						a.workspace.Get()
						a.layoutRevisionSignal().Get()
						if g := a.maximized; g != nil && a.layout.find(g) != nil && len(a.groups()) > 1 {
							a.groupView(g)
						} else {
							a.layoutView(a.layout)
						}
					})
					if a.regexToolRevision == nil {
						a.regexToolRevision = ui.NewSignal(uint64(0))
					}
					ui.DynamicOn(func() *regexPlayground {
						a.regexToolRevision.Get()
						p := a.regexPlayground
						if p != nil {
							a.layoutRevisionSignal().Get()
							p.group.revisionSignal().Get()
						}
						if a.regexToolSourceVisible(p) {
							return p
						}
						return nil
					}, func(p *regexPlayground) {
						if p != nil {
							a.regexToolWindowView(p, workspace)
						}
					})
				})
			})
		})
		ui.Show(func() bool {
			return a.reactiveRightSidebarShown()
		}, func() {
			ui.Column().Style(style.Width(a.reactiveRightSidebarW), style.Height(style.Fill), style.NoShrink(true)).Children(func() {
				a.rightSidebarDivider()
				a.rightSidebarView()
			})
		}, func() {
			ui.Show(func() bool {
				a.rightSidebarLayoutRev.Get()
				return a.navigatorDragging
			}, func() {
				ui.Column().Style(style.Width(120), style.Height(style.Fill), style.NoShrink(true), style.Padding(6)).Children(a.navigatorDropPane)
			})
		})
	})
}

// navigatorDropPane is the secondary-sidebar landing strip shown while the
// right sidebar is closed. Dropping there opens the moved view on the right
// instead of making the user open Quick Help first.
func (a *App) navigatorDropPane() {
	pane := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(colors().Sidebar), style.Radius(6))
	over := ui.NewSignal(false)
	pane.OnDragOver(func(_ *navigatorDrag, in bool) { over.Set(in) })
	pane.OnDrop(func(drag *navigatorDrag, _ ui.Point) { a.queueNavigatorDrop(drag) })
	pane.Children(func() {
		ui.Show(over, func() {
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(colors().DropZone), style.BorderWidth(2), style.BorderColor(style.Palette.Accent), style.Radius(6)).PassThrough(true)
		})
	})
}

func (a *App) layoutView(n *layout) {
	if n == nil {
		return
	}
	if n.g != nil {
		a.groupView(n.g)
		return
	}
	// A drop in the first child can collapse n before the second is built.
	left, right := n.a, n.b
	first, second := func() { a.layoutView(left) }, func() { a.layoutView(right) }
	if n.percent == nil {
		n.percent = ui.NewSignal(n.pct)
	}
	changed := func() {
		n.pct = n.percent.Peek()
		a.saveConfigSoon()
	}
	if n.vertical {
		ui.SplitVerticalPercent(n.percent, first, second).Key(n).Style(style.Grow(1), style.Width(style.Fill)).OnChange(changed)
	} else {
		ui.SplitPercent(n.percent, first, second).Key(n).Style(style.Grow(1), style.Height(style.Fill)).OnChange(changed)
	}
}

func (a *App) showsTabBar(g *group) bool {
	if len(a.groups()) > 1 || len(g.order) > 1 {
		return true
	}
	if len(g.order) == 1 {
		if v := g.diffs[g.active]; v != nil && v.review != nil {
			return true
		}
	}
	return false
}

func (a *App) groupView(g *group) {
	focused := g == a.focus && len(a.groups()) > 1
	// The root is transparent where the window material shows; the editor stays opaque.
	col := ui.Column().Key(g).Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill), style.Background(func() style.Color { return colors().Editor })).FocusRing(false).
		Ref(&g.focusHandle).
		Label(fmt.Sprintf("%s %d", locales.Catalog.Format(i18n.Locale(), "editorGroup", nil), g.id))
	paneSize := col.Size()
	a.followKeyboardFocus(g)

	if !a.groupHasFocusTarget(g) {
		col.Focusable()
		if a.focusGroupTarget == g {
			col.AutoFocus()
		}
	}
	if focused {
		accent := style.Palette.Accent
		col.DrawOver(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, accent, 0)
		})
	}
	col.Children(func() {
		ui.Watch(func() editor.DiffLayout {
			w := paneSize.Get().Width
			if g == a.focus && w > 0 {
				a.setActiveDiffPaneWidth(w)
			}
			return a.resolveDiffLayout(w)
		}, func(layout, _ editor.DiffLayout) {
			if a.cfg != nil && a.diffLayoutMode() == "auto" {
				a.syncGroupDiffLayout(g, layout)
			}
		})
		ui.Watch(func() string {
			g.revisionSignal().Get()
			return g.active
		}, func(_, prev string) {
			if prev == "" {
				return
			}
			g.jumpPathMenu, g.jumpSymbolPath = false, nil
			g.jumpFiles, g.jumpFilesDirect = false, false
			if g.jumpFilesMenu != nil {
				g.jumpFilesMenu.Set(false)
			}
			a.closeJumpSymbolPicker(g, false)
		})
		ui.DynamicOn(g.revisionSignal().Get, func(_ uint64) {
			if a.showsTabBar(g) {
				a.tabBar(g)
			}
			if len(g.order) > 0 {
				if isDiffTab(g.active) {
					a.diffJumpBar(g)
				} else {
					ui.Dynamic(func() {
						a.outline.viewRevision().Get()
						a.jumpBar(g, paneSize.Get().Width)
					})
				}
			}
			a.dropArea(g, func() { a.groupContent(g) })
			if v := g.diffs[g.active]; v != nil && v.branch != nil {
				a.branchDiffStatusBar(g, v.branch)
			} else if v != nil && v.search != nil {
				a.searchEditStatusBar(g, v.search)
			}
			if st := g.eds[g.active]; st != nil {
				d := a.docs[g.active]
				if d != nil {
					a.detectDocumentLanguage(d)
				}
				ui.Row().Style(style.Width(style.Fill), style.Height(24), style.Padding(0, 10), style.Gap(6), style.Align(style.Center), style.BorderColor(separatorColor), style.Background(func() style.Color { return colors().Editor }), style.BorderWidth(1, 0, 0, 0)).Children(func() {
					a.blameStatus(a.docs[g.active], st)
					if d := a.docs[g.active]; d != nil {
						ui.Show(func() bool {
							_, found := g.regexAtCaret(d, st)
							return found
						}, func() {
							button := ui.Button(locales.CommandTestRegex()).Key("regex-context-action").Style(style.FontSize(10), style.Height(20), style.Padding(1, 5), style.NoShrink(true)).Label(locales.CommandTestRegex())
							button.OnClick(func() { a.openRegexPlaygroundFor(g, d, st) })
						})
					}
					ui.Box().Style(style.Grow(1))
					if pending := g.pendingPreview; pending != nil && pending.doc.loadingVisible {
						loading := locales.MsgLoading2() + pending.doc.name + "…"
						ui.Row().Style(style.Gap(4), style.Align(style.Center), style.Shrink(1), style.MinWidth(0)).Children(func() {
							ui.Spinner().Style(style.FontSize(10))
							ui.Text(loading).Style(style.FontSize(11), style.TextColor(mutedColor), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(120), style.Shrink(1), style.MinWidth(0)).Tooltip(loading)
						})
					}
					ui.Dynamic(func() {
						a.editorStatusRevision().Get()
						a.scopeEdit.revision.Get()
						st.Version()
						status := multiCursorStatus(st)
						if status == "" || a.scopeEditStatus(st) != "" {
							return
						}
						ui.Text(status).Style(style.FontSize(11), style.TextColor(mutedColor), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
					})
					if d != nil && d.buf != nil {
						a.documentLanguageMenu(d)
						a.documentIndentMenu(d)
					}
					ui.Text(func() string {
						pos := st.CursorPos()
						st.Buffer.Version()
						line := st.Buffer.Line(pos.Line)
						column := utf8.RuneCountInString(line[:min(pos.Col, len(line))]) + 1
						return fmt.Sprintf(locales.MsgLineDColumnD(), pos.Line+1, column)
					}).Style(style.FontSize(11), style.TextColor(mutedColor), style.SingleLine(true))
				})
			}
		})
	})
}

func (a *App) documentLanguageMenu(d *doc) {
	c := ui.Current()
	sig := d.languageSignal()
	ui.Dynamic(func() {
		sig.Get()
		a.documentLanguageButton(c, d)
	})
}

func (a *App) documentLanguageButton(c *ui.Context, d *doc) {
	current := documentLanguage(d)
	name := locales.InspectorTypeText()
	if current != nil {
		name = current.Name
	}
	label := locales.Language() + ": " + name
	button := ui.ButtonBase().Key("document-language").Label(label).Tooltip(label).Style(style.Height(20), style.Padding(0, 5), style.Radius(4), style.NoShrink(true)).KeepFocus().Disabled(d.plain)
	button.Style(hoverBackground(pillColor))
	button.Children(func() {
		ui.Text(name).Style(style.FontSize(11), style.TextColor(mutedColor), style.SingleLine(true))
	})
	button.PopoverMenuButton(func(m *ui.Menu) {
		dark := c.Theme().Dark
		m.Item(locales.InspectorTypeText()).Icon(fileMenuIcon("file-text-duo", dark)).Radio(current == nil).OnClick(func() {
			a.selectDocumentLanguage(d, nil)
		})
		for _, lang := range documentLanguages() {
			m.Item(lang.Name).Icon(fileMenuIcon(languageIconName(lang), dark)).Radio(current == lang).OnClick(func() {
				a.selectDocumentLanguage(d, lang)
			})
		}
	}, ui.PopoverMenuButtonOptions{
		Placement: ui.Placement{EdgeMargin: 32},
		Panel:     popoverMenuPanel(),
	})
}

// dropArea takes tabs and files dropped onto an editor: on its edges they
// open in a new editor there, in its middle in this one.
func (a *App) dropArea(g *group, content func()) {
	area := ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0))
	zone := ui.NewSignal(sideNone)
	dragging := ui.NewSignal(false)
	atZone := func(at ui.Point) side {
		x, y, _ := area.WindowToLocal(at.X, at.Y)
		b := area.LayoutBounds()
		return zoneAt(x, y, b.W, b.H)
	}
	move := func(at ui.Point) { zone.Set(atZone(at)) }
	area.OnDragOver(func(_ *tabDrag, over bool) { dragging.Set(over) })
	area.OnDragMove(func(_ *tabDrag, at ui.Point) { move(at) })
	area.OnDrop(func(v *tabDrag, at ui.Point) { a.queueTabDrop(v, g, atZone(at), len(g.order)) })
	area.OnFileDragOver(dragging.Set).OnFileDragMove(move).OnFileDrop(func(paths []string) {
		target := zone.Peek()
		a.queueDropAction(func() {
			if a.layout.find(g) != nil {
				a.openDropped(g, target, paths)
			}
		})
	})
	area.Children(func() {
		content()
		ui.Show(dragging, func() {
			size := area.Size()
			ui.Box().Style(style.Position(style.Absolute), style.Background(func() style.Color { return colors().DropZone }), style.Radius(6), style.BorderWidth(2), style.BorderColor(style.Palette.Accent), style.Dynamic(func() style.Attr {
				b := size.Get()
				switch zone.Get() {
				case sideLeft:
					return style.Of(style.Left(4), style.Top(4), style.Bottom(4), style.Width(max(0, b.Width/2-8)))
				case sideRight:
					return style.Of(style.Right(4), style.Top(4), style.Bottom(4), style.Width(max(0, b.Width/2-8)))
				case sideTop:
					return style.Of(style.Left(4), style.Right(4), style.Top(4), style.Height(max(0, b.Height/2-8)))
				case sideBottom:
					return style.Of(style.Left(4), style.Right(4), style.Bottom(4), style.Height(max(0, b.Height/2-8)))
				default:
					return style.Of(style.Left(4), style.Right(4), style.Top(4), style.Bottom(4))
				}
			})).PassThrough(true)
		})
	})
}

// zoneAt says where over an editor of w×h a drop at x, y goes: within a
// quarter of an edge, beside it; elsewhere into the editor.
func zoneAt(x, y, w, h float32) side {
	if w <= 0 || h <= 0 {
		return sideNone
	}
	fx, fy := x/w, y/h
	edge := min(fx, 1-fx, fy, 1-fy)
	if edge > 0.25 {
		return sideNone
	}
	switch edge {
	case fx:
		return sideLeft
	case 1 - fx:
		return sideRight
	case fy:
		return sideTop
	}
	return sideBottom
}

func (a *App) queueDropAction(fn func()) {
	a.dropActions = append(a.dropActions, fn)
	if a.ctx != nil {
		a.ctx.After(0, a.applyDropActions)
	}
}

// applyDropActions runs drops before the view builds. Applying one where
// Drop reports it can build the same persistent widget state twice in a pass.
func (a *App) applyDropActions() {
	if len(a.dropActions) == 0 {
		return
	}
	actions := a.dropActions
	a.dropActions = nil
	for _, action := range actions {
		action()
	}
}

func (a *App) queueTabDrop(v *tabDrag, g *group, s side, at int) {
	a.queueDropAction(func() {
		if a.layout.find(g) == nil || v.from != nil && a.layout.find(v.from) == nil {
			return
		}
		a.dropTab(v, g, s, at)
	})
}

func (a *App) dropTab(v *tabDrag, g *group, s side, at int) {
	a.cancelNav()
	if v.change != nil {
		root := v.root
		if root == "" {
			root = a.git.root
		}
		if workingCopy := a.workingCopyAt(root); workingCopy != nil {
			a.showGitWorkingCopyDiff(root, *v.change, v.staged, g, s, at, workingCopy)
		} else {
			a.showGitDiffInRepository(root, *v.change, v.staged, g, s, at, nil)
		}
		return
	}
	if v.from == nil || !v.from.has(v.path) {
		if a.isTreeDir(v.path) {
			return
		}
		// A file from the tree.
		target := g
		if s != sideNone {
			target = a.splitBeside(g, s)
		}
		a.recordSourceOpen(a.openIn(target, v.path, goTo{}))
		return
	}
	a.moveTab(v.from, v.path, g, s, at)
}

func (a *App) groupContent(g *group) {
	mode, v, d := a.resolveTabMode(g)
	wrapReadOnly := func(body func()) {
		if v != nil && a.reviewIsReadOnlyTab(v) {
			box := ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0))
			a.bindReadOnlyReviewShortcuts(box, g, v)
			box.Children(body)
			return
		}
		body()
	}
	switch mode {
	case tabModeCommit:
		wrapReadOnly(func() { a.commitContent(g, v.commit) })
	case tabModeSearchEdit:
		a.searchEditContent(g, v.search)
	case tabModeBranchDiff:
		a.branchDiffContent(g, v.branch)
	case tabModeUncommittedReview:
		a.uncommittedReviewContent(g, v.uncommitted)
	case tabModePRReview:
		a.pullRequestReviewContent(g, v.review)
	case tabModePRList:
		a.pullRequestListTabContent(g)
	case tabModeGitLog:
		wrapReadOnly(func() { a.gitLogContent(g, v.log) })
	case tabModeRevision:
		wrapReadOnly(func() { a.revisionContent(g, v) })
	case tabModeSelectionHistory:
		wrapReadOnly(func() { a.selectionHistoryContent(g, v.selectionHistory) })
	case tabModeLocalHistory:
		wrapReadOnly(func() { a.localHistoryContent(g, v) })
	case tabModeGitConflict:
		a.gitConflictContent(g, v)
	case tabModeDiffLoading:
		ui.Row().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
			ui.Spinner()
			ui.Text(locales.MsgReading() + v.name + "…").Style(style.TextColor(colors().Muted))
		})
	case tabModeDiffNoChanges:
		ui.Row().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Text(locales.MsgNoChanges()).Style(style.TextColor(colors().Muted))
		})
	case tabModeDiff:
		wrapReadOnly(func() {
			if a.diffChangesHidden(v.state) {
				a.hiddenWhitespaceDiff()
				return
			}
			if v.rev != "" {
				// A commit's file: the diff over a bar with its permalink,
				// as the revision comparison's.
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0)).Children(func() {
					a.activityRegion(ui.Column(), a.tabFile(g, g.active), true).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
						view := editor.DiffView(v.state).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0))
						if a.focusGroupTarget == g {
							view.Focus()
						}
						if a.focusGroupTarget == nil && view.FocusWithin() {
							a.observeFocusedGroup(g)
						}
					})
					a.commitFileBar(v)
				})
				return
			}
			a.activityRegion(ui.Column(), a.tabFile(g, g.active), true).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
				view := editor.DiffView(v.state).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0))
				if a.focusGroupTarget == g {
					view.Focus()
				}
				if a.focusGroupTarget == nil && view.FocusWithin() {
					a.observeFocusedGroup(g)
				}
			})
		})
	case tabModeDocument:
		if d.loading {
			visible := d.loadingVisible
			ui.OnFrame(func(ui.Frame) bool {
				if d.loading && d.loadingVisible == visible {
					return true
				}
				g.touch()
				return false
			})
		}
		a.document(g, d)
	case tabModeEmpty:
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(6)).Children(func() {
			ui.Text(locales.MsgNoEditor()).Style(style.FontSize(20), style.TextColor(colors().Dim))
			ui.Text(locales.MsgChooseAFileInTheNavigatorOrPress()+a.commandKeyLabel("file.openQuickly", keyLabel("Cmd+Shift+", "O"))+locales.MsgToOpenOneQuickly()).Style(style.FontSize(12), style.TextColor(colors().Dim))
		})
	}
}

func (a *App) document(g *group, d *doc) {
	c := ui.Current()
	if cs := a.completionFor(g); cs.path != "" && cs.path != d.path {
		a.cancelCompletions(g, g.eds[cs.path])
	}
	st := g.eds[d.path]
	if a.documentNonTextMode(g, d, st) || st == nil {
		return
	}
	if st.Theme == nil {
		st.Theme = a.edTheme
	}
	a.watchDocumentVersion(d, st)
	a.documentBanners(g, d, st)
	previewing := isMarkdownTab(g.active) || g.markdownPreview[d.path]
	if previewing && (isMarkdownTab(g.active) || markdownDocument(d)) {
		a.markdownView(g, d, st)
		return
	}
	if sp := g.splits[d.path]; sp != nil && splitPreviewDocument(d) {
		a.splitPreviewDocumentView(c, g, d, st, sp)
		return
	}
	a.documentEditorPanel(c, g, d, st)
}

// documentEditorPanel builds the editable source pane of a document, shared by
// a full-tab editor and the left half of a side-by-side preview.
func (a *App) documentEditorPanel(c *ui.Context, g *group, d *doc, st *editor.State) {
	a.setupDocumentDecorations(g, d, st)
	replacements := a.watchDocumentColorReplacements(g, d, st)
	ed, edViewRev, syncView := a.documentEditorRow(c, g, d, st)
	st.OnInput = a.documentInputHandler(c, g, d, st)
	a.documentPeekOverlays(g, d, st, ed)
	a.documentDrawOverAndFocus(c, g, d, st, ed, replacements, edViewRev, syncView)
}

func diffHunkOffset(st *editor.State, d *editor.DiffState, index int) float32 {
	if index <= 0 {
		return 0
	}
	fontSize, lineHeight := st.Font.Size, st.LineHeight
	if fontSize <= 0 {
		fontSize = 13
	}
	if lineHeight <= 0 {
		lineHeight = 1.5
	}
	context := d.ContextLines
	if context <= 0 {
		context = 3
	}
	var height float32
	shown := 0
	for i, h := range d.Hunks() {
		from := max(shown, h.NewStart-context)
		if from > shown {
			height += 32
		}
		if i == index {
			return max(0, height-float32(context)*fontSize*lineHeight)
		}
		after := min(d.New.LineCount(), h.NewEnd+context)
		height += float32(h.NewStart-from+h.OldEnd-h.OldStart+h.NewEnd-h.NewStart+after-h.NewEnd) * fontSize * lineHeight
		shown = after
	}
	return height
}

// changeBar is a Git change bar of an editor, in the window, and the line
// its change starts at.
type changeBar struct {
	r    ui.Rect
	line int
}

// changeBarInput opens the change of a bar pressed in the editor of d,
// whose top left is origin in the window, taking the press and its
// release from the editor. The bars take nothing else: the wheel over
// them scrolls the editor as anywhere in it.
func (a *App) changeBarInput(g *group, d *doc, st *editor.State, origin ui.Point, ev editor.InputEvent) bool {
	switch ev.Kind {
	case editor.InputPointerDown:
		if ev.Button != 0 {
			return false
		}
		for _, bar := range g.changeBars {
			if bar.r.Contains(ui.Point{X: origin.X + ev.X, Y: origin.Y + ev.Y}) {
				g.changeBarPress = true
				a.showGitPeek(g, d, st, bar.line)
				return true
			}
		}
	case editor.InputPointerMove, editor.InputPointerUp:
		if g.changeBarPress {
			g.changeBarPress = ev.Kind == editor.InputPointerMove
			return true
		}
	}
	return false
}

func (a *App) editorGitChangeBars(g *group, d *doc, st *editor.State, bounds ui.Rect, scroll float64, charWidth, lineDIP float32) {
	g.changeBars = g.changeBars[:0]
	if d.gitChanges != nil {
		// The editor paints its change bars immediately before the fold
		// gutter; a press on one opens its change.
		barGutter := float32(10) // 6 for the change bar and 4 for padding
		if st.LineNumbers != editor.LineNumbersOff {
			barGutter += (float32(max(3, len(fmt.Sprint(d.buf.LineCount())))) + 1.5) * charWidth
		}
		if !st.NoFolding {
			barGutter += lineDIP * 0.8
		}
		barX := bounds.X + float32(math.Ceil(float64(barGutter))) - 7
		if !st.NoFolding {
			barX -= lineDIP * 0.8
		}
		first, last := st.VisibleLines()
		for _, h := range d.gitChanges.Hunks() {
			line := min(h.NewStart, d.buf.LineCount()-1)
			end := max(h.NewEnd, line+1)
			if end <= first || line > last {
				continue
			}
			top := max(bounds.Y, bounds.Y+float32(st.LineTop(line)-scroll))
			bottom := min(bounds.Y+bounds.H, bounds.Y+float32(st.LineTop(min(end, d.buf.LineCount()))-scroll))
			if bottom <= top {
				continue
			}
			bar := changeBar{r: ui.Rect{X: barX - 3, Y: top, W: 9, H: bottom - top}, line: line}
			g.changeBars = append(g.changeBars, bar)
			ui.Overlay(func() {
				key := struct {
					group *group
					line  int
				}{g, h.NewStart}
				// The bar's face, for the eye and assistive technology:
				// the pointer passes through to the editor, which keeps
				// the wheel and takes the press (changeBarInput).
				b := ui.ButtonBase().Key(key).Style(style.Position(style.Absolute), style.Left(bar.r.X), style.Top(bar.r.Y), style.Width(bar.r.W), style.Height(bar.r.H), style.Radius(3)).
					PassThrough(true).Label(fmt.Sprintf(locales.MsgShowGitChangeAtLineD(), line+1))
				b.OnClick(func() { a.showGitPeek(g, d, st, line) })
			})
		}
	}
}

func editorObservedInput(ev editor.InputEvent) (ui.InputEvent, bool) {
	var kind ui.InputKind
	switch ev.Kind {
	case editor.InputKeyDown:
		kind = ui.InputKeyDown
	case editor.InputText:
		kind = ui.InputText
	case editor.InputCommand:
		kind = ui.InputCommand
	case editor.InputPointerDown:
		kind = ui.InputPointerDown
	case editor.InputPointerUp:
		kind = ui.InputPointerUp
	default:
		return ui.InputEvent{}, false
	}
	return ui.InputEvent{Kind: kind, Key: ev.Key, Code: ev.Code, Mods: ev.Mods, Repeat: ev.Repeat,
		Text: ev.Text, X: ev.X, Y: ev.Y, Button: ev.Button, Clicks: ev.Clicks, Canceled: ev.Canceled}, true
}

func (a *App) relatedView(ch *defChoices) {
	if ch.collapsed == nil {
		ch.collapsed = make(map[string]bool)
	}
	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch)).Children(func() {
		ui.Column().Style(style.Grow(2), style.Height(style.Fill), style.Overflow(style.Clip)).Children(func() {
			if ch.previewEditor == nil {
				message := "Loading code preview…"
				if ch.buffers != nil {
					message = "Code preview unavailable"
				}
				ui.Text(message).Style(style.FontSize(12), style.TextColor(colors().Muted), style.Padding(12))
			} else {
				editor.View(ch.previewEditor).Key("reference-code").Style(style.Grow(1), style.Width(style.Fill))
			}
		})
		ui.Column().Style(style.Grow(1), style.Height(style.Fill), style.BorderColor(colors().Separator), style.BorderWidth(0, 0, 0, 1)).Children(func() {
			ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill)).Label(locales.MsgNavigationResults()).Children(func() {
				ui.Column().Style(style.Width(style.Fill)).Children(func() {
					a.relatedList(ch, ch.collapsed, "", nil,
						func(i int) { a.selectRelated(ch, i) },
						func(i int) { a.jump(ch.g, ch.from, ch.locs[i], ch.enc) })
				})
			})
		})
	})
}

// peekAction is a second button of a peek's header, beside its close
// button, as the references peek's pin.
type peekAction struct {
	destructive bool
	icon        *ui.SVG
	label       string
	tip         string
	do          func()
}

// editorPeekAction is editorPeek with a second header action before the
// close button, or none for a nil action.
func (a *App) gitPeekView(g *group, d *doc, st *editor.State, bounds ui.Rect) {
	if peek := a.git.peek; peek != nil && peek.doc == d && peek.group == g {
		diff, visible := a.gitPeekDiff(peek, st)
		height := float32(36)
		if visible {
			height = 264
		}
		act := &peekAction{label: commandLabel("change.discard"), destructive: true, do: func() { a.discardChangeAt(d, st, peek.line) }}
		a.editorPeekAction(bounds, st, peek.line, d.name+" — Git changes", "Close Change Preview", height, visible, act, func() { a.setGitPeek(nil) }, func() {
			if !visible {
				a.hiddenWhitespaceDiff()
				return
			}
			ui.ScrollView().Style(style.MinHeight(0), style.Width(style.Fill)).TrackScroll(&peek.scroll).Label(locales.MsgGitChangePreview()).Children(func() {
				editor.DiffView(diff).Style(style.Width(style.Fill))
			})
		})
	}
}

func (a *App) editorPeekAction(bounds ui.Rect, st *editor.State, line int, title, closeLabel string, contentHeight float32, fitContent bool, act *peekAction, close, content func()) {
	a.editorPeekSizedContent(bounds, st, line, title, closeLabel, contentHeight, 300, fitContent, act, close, content)
}

func (a *App) editorPeekSizedContent(bounds ui.Rect, st *editor.State, line int, title, closeLabel string, contentHeight, maxHeight float32, fitContent bool, act *peekAction, close, content func()) {
	c := ui.Current()
	const inset, gap = 12, 4
	fontSize := st.Font.Size
	if fontSize <= 0 {
		fontSize = 13
	}
	lineHeight := st.LineHeight
	if lineHeight <= 0 {
		lineHeight = 1.5
	}
	const header = 36
	height := min(header+contentHeight, maxHeight, max(120, bounds.H-2*inset))
	top := bounds.Y + float32(st.LineTop(line)-st.ScrollY())
	y := top + fontSize*lineHeight + gap
	if y+height > bounds.Y+bounds.H-inset && top-gap-height >= bounds.Y+inset {
		y = top - gap - height
	}
	y = min(max(y, bounds.Y+inset), max(bounds.Y+inset, bounds.Y+bounds.H-inset-height))
	pal := colors()
	near, far := style.RGBA(0, 0, 0, 0.08), style.RGBA(0, 0, 0, 0.16)
	if c.Theme().Dark {
		near, far = style.RGBA(0, 0, 0, 0.30), style.RGBA(0, 0, 0, 0.45)
	}
	name, detail, _ := strings.Cut(title, " — ")
	ui.Overlay(func() {
		panel := ui.Column().Style(style.Position(style.Absolute), style.Left(bounds.X+inset), style.Width(max(200, bounds.W-2*inset)))
		if fitContent {
			panel.Style(style.MaxHeight(height)).Role(ui.RoleGroup).Label(title)
			if y < top {
				panel.Style(style.Bottom(func() float32 { return c.Size().Get().Height - (top - gap) }))
			} else {
				panel.Style(style.Top(y))
			}
		} else {
			panel.Style(style.Top(y), style.Height(height))
		}
		panel.Style(style.Radius(10), style.Overflow(style.Clip), style.BorderWidth(1), style.BorderColor(pal.PopoverEdge),
			style.Shadow(style.BoxShadow{Y: 1, Blur: 3, Color: near}, style.BoxShadow{Y: 10, Blur: 28, Color: far})).Material(popoverGlass()).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Height(header), style.NoShrink(true), style.Padding(0, 8, 0, 14), style.Gap(6), style.Align(style.Center), style.BorderColor(pal.Separator), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Text(name).Style(style.FontSize(12), style.FontWeight(600), style.SingleLine(true), style.Shrink(1))
				if detail != "" {
					ui.Text(detail).Style(style.FontSize(12), style.TextColor(pal.Muted), style.SingleLine(true), style.Shrink(2))
				}
				ui.Box().Style(style.Grow(1))
				if act != nil {
					if act.destructive {
						button := ui.ButtonBase().Label(act.label).Style(style.Padding(3, 6), style.Radius(4), style.Cursor(style.CursorPointer))
						button.Style(hoverBackground(pillColor))
						button.OnClick(act.do).Children(func() {
							ui.Text(act.label).Style(style.FontSize(11), style.TextColor(pal.Err.Alpha(0.75)))
						})
					} else {
						glyphButton(act.icon, act.label, act.tip, false, false).OnClick(act.do)
					}
				}
				glyphButton(icons.Close, closeLabel, locales.MsgClose(), false, false).OnClick(func() {
					close()
				})
			})
			body := ui.Column().Style(style.MinHeight(0), style.Width(style.Fill), style.Overflow(style.Clip))
			if fitContent {
				body.Style(style.Padding(0, 0, 6, 0))
			} else {
				body.Style(style.Grow(1))
			}
			body.Children(content)
		})
	})
}

type action struct {
	label string
	fn    func()
}

func smallPushButtonStyle() style.Attr {
	btnShadow := style.LightDark(style.RGBA(0, 0, 0, 0.08), style.RGBA(0, 0, 0, 0.28))
	return style.Of(
		style.Height(22), style.Padding(0, 10), style.Radius(5),
		style.FontSize(11.5), style.FontWeight(500), style.NoShrink(true),
		style.Shadow(style.BoxShadow{Y: 0.5, Blur: 1, Color: btnShadow}),
	)
}

func (a *App) banner(bg style.Color, msg string, actions []action) {
	pal := colors()
	btnStyle := smallPushButtonStyle()
	ui.Row().Style(
		style.Width(style.Fill), style.Padding(6, 12), style.Gap(8), style.Align(style.Center),
		style.Background(bg), style.BorderWidth(0, 0, 1, 0), style.BorderColor(pal.Hairline),
	).Children(func() {
		symbolIcon(icons.Warning, 14, style.LightDark(style.RGB(0xb8, 0x74, 0x00), style.RGB(0xf0, 0xb4, 0x29)))
		ui.Text(msg).Style(style.FontSize(12), style.TextColor(pal.Text), style.Grow(1), style.Shrink(1), style.MinWidth(0))
		for _, ac := range actions {
			ui.Button(ac.label).Style(btnStyle).OnClick(ac.fn)
		}
	})
}

func (a *App) message(title, detail, button string, fn func()) {
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8), style.Padding(24)).Children(func() {
		ui.Text(title).Style(style.FontSize(16), style.FontWeight(style.Bold))
		ui.Text(detail).Style(style.TextColor(colors().Muted), style.MaxWidth(520), style.TextAlign(style.Center))
		if button != "" {
			ui.Button(button).OnClick(fn)
		}
	})
}

func (a *App) trustBanner() {
	c := ui.Current()
	winSize := c.Size()
	pal := colors()
	// Native macOS inline bar (Finder / Mail / Xcode pattern): flush
	// edge-to-edge inside the editor column, hairline-bounded at the bottom,
	// with standard macOS small push buttons (secondary left, primary right).
	barBg := style.LightDark(style.RGB(0xf5, 0xf5, 0xf7), style.RGB(0x26, 0x26, 0x2a))
	btnStyle := smallPushButtonStyle()
	copyBlock := func() {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(1)).Children(func() {
			ui.Text(a.trustBannerLead()).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.Text), style.Width(style.Fill))
			ui.Text(locales.TrustBannerDetail()).Style(style.FontSize(11), style.TextColor(pal.Muted), style.Width(style.Fill))
		})
	}
	actions := func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			ui.Button(locales.NotNow()).Style(btnStyle).OnClick(a.dismissTrust)
			ui.PrimaryButton(a.trustButtonLabel()).Style(btnStyle).OnClick(a.trust)
		})
	}
	isCompact := func() bool {
		w := winSize.Get().Width
		if w <= 0 {
			return false
		}
		if !a.sidebarOff.Get() && a.workspace.Get() != "" {
			w -= a.sidebarW.Get() + 1
		}
		if a.reactiveRightSidebarShown() {
			w -= a.rightSidebarW()
		}
		return w < 640
	}
	barStyle := style.Of(
		style.Width(style.Fill),
		style.Padding(8, 12),
		style.Background(barBg),
		style.BorderWidth(0, 0, 1, 0),
		style.BorderColor(pal.Hairline),
	)
	ui.DynamicOn(isCompact, func(compact bool) {
		if compact {
			ui.Column().Style(barStyle, style.Gap(8)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Start)).Children(func() {
					ui.Box().Style(style.Padding(1, 0, 0, 0), style.NoShrink(true)).Children(func() {
						symbolIcon(icons.Shield, 15, pal.Muted)
					})
					copyBlock()
				})
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.End)).Children(actions)
			})
			return
		}
		ui.Row().Style(barStyle, style.Gap(10), style.Align(style.Center)).Children(func() {
			symbolIcon(icons.Shield, 15, pal.Muted)
			copyBlock()
			actions()
		})
	})
}
