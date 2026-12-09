package app

import (
	"fmt"
	"math"
	"see/locales"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
	"see/internal/workspace"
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
	if target := a.focusGroupTarget; target != nil && (a.layout.find(target) == nil || target.focusHandle.FocusWithin()) {
		a.focusGroupTarget = nil
	}
	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch)).Children(func() {
		ui.Column().Style(style.Grow(1), style.Height(style.Fill), style.Overflow(style.ClipX)).Children(func() {
			a.editorsAndPanel(func() {
				// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
				ui.Column().Key("regex-tool-editor-workspace").Style(style.Width(style.Fill), style.Height(style.Fill)).Bind(&a.regexToolWindow.workspaceHandle).Children(func() {
					if g := a.maximized; g != nil && a.layout.find(g) != nil && len(a.groups()) > 1 {
						a.groupView(g)
					} else {
						a.layoutView(a.layout)
					}
					if p := a.regexPlayground; a.regexToolSourceVisible(p) {
						a.regexToolWindowView(p, a.regexToolWindow.workspaceHandle.Bounds(), p.group.focusHandle.Bounds())
					}
				})
			})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.inspectorOpen() {
			// TODO(mygo 1.0): .Width(a.inspectorW()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(style.Width(a.inspectorW()), style.Height(style.Fill), style.NoShrink(true)).Children(func() {
				a.inspectorDivider()
				a.inspectorView()
			})
		} else if a.navigatorDragging {
			ui.Column().Style(style.Width(120), style.Height(style.Fill), style.NoShrink(true), style.Padding(6)).Children(func() {
				a.navigatorDropPane()
			})
		}
	})
}

// navigatorDropPane is the secondary-sidebar landing strip shown while the
// right sidebar is closed. Dropping there opens the moved view on the right
// instead of making the user open Quick Help first.
func (a *App) navigatorDropPane() {
	// TODO(mygo 1.0): .Background(colors().Sidebar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	pane := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(colors().Sidebar), style.Radius(6))
	// TODO(mygo 1.0): ui.DragOver is gone: use el.OnDragOver(func(v T, over bool) { … })
	_, over := ui.DragOver[*navigatorDrag](pane)
	// TODO(mygo 1.0): ui.Drop is gone: use el.OnDrop(func(v T, at ui.Point) { … })
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if drag, ok := ui.Drop[*navigatorDrag](pane); ok {
		a.queueNavigatorDrop(drag.navigator)
	}
	pane.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if over {
			// TODO(mygo 1.0): .Background(colors().DropZone) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(colors().DropZone), style.BorderWidth(2), style.BorderColor(style.Palette.Accent), style.Radius(6)).PassThrough(true)
		}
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
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if n.vertical {
		// TODO(mygo 1.0): ui.SplitVerticalPercent takes a signal in 1.0, not a pointer: keep n.pct in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		if ui.SplitVerticalPercent(&n.pct, first, second).Key(n).Style(style.Grow(1), style.Width(style.Fill)).Changed() {
			a.saveConfigSoon()
		}
	} else {
		// TODO(mygo 1.0): ui.SplitPercent takes a signal in 1.0, not a pointer: keep n.pct in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		if ui.SplitPercent(&n.pct, first, second).Key(n).Style(style.Grow(1), style.Height(style.Fill)).Changed() {
			a.saveConfigSoon()
		}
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
	// TODO(mygo 1.0): .Background(colors().Editor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
	col := ui.Column().Key(g).Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill), style.Background(colors().Editor)).FocusRing(false).
		Bind(&g.focusHandle).
		Label(fmt.Sprintf("%s %d", locales.Catalog.Format(i18n.Locale(), "editorGroup", nil), g.id))

	if !a.groupHasFocusTarget(g) {
		col.Focusable()
		if a.focusGroupTarget == g {
			// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
			col.Focus()
		}
	}
	if focused {
		accent := style.Palette.Accent
		col.DrawOver(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, accent, 0)
		})
	}
	col.Children(func() {
		if a.showsTabBar(g) {
			a.tabBar(g)
		}
		if len(g.order) > 0 {
			if isDiffTab(g.active) {
				a.diffJumpBar(g)
			} else {
				a.jumpBar(g)
			}
		}
		if len(g.order) == 0 || isDiffTab(g.active) {
			g.jumpBarTab = ""
			g.jumpPathMenu, g.jumpSymbolPath = false, nil
			g.jumpFiles, g.jumpFilesDirect = false, false
			if g.jumpSymbols {
				a.closeJumpSymbolPicker(g, false)
			}
		}
		if g == a.focus {
			if a.trustAsk && g.eds[g.active] != nil {
				a.trustBanner()
			}
		}
		a.dropArea(g, func() { a.groupContent(g) })
		if v := g.diffs[g.active]; v != nil && v.branch != nil {
			a.branchDiffStatusBar(g, v.branch)
		} else if v != nil && v.search != nil {
			a.searchEditStatusBar(g, v.search)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st := g.eds[g.active]; st != nil {
			d := a.docs[g.active]
			if d != nil {
				a.detectDocumentLanguage(d)
			}
			pos := st.CursorPos()
			line := st.Buffer.Line(pos.Line)
			column := utf8.RuneCountInString(line[:min(pos.Col, len(line))]) + 1
			// TODO(mygo 1.0): .BorderColor(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(colors().Editor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(style.Width(style.Fill), style.Height(24), style.Padding(0, 10), style.Gap(6), style.Align(style.Center), style.BorderColor(colors().Separator), style.Background(colors().Editor), style.BorderWidth(1, 0, 0, 0)).Children(func() {
				a.blameStatus(a.docs[g.active], st)
				if d := a.docs[g.active]; d != nil {
					if _, found := g.regexAtCaret(d, st); found {
						button := ui.Button(locales.CommandTestRegex()).Key("regex-context-action").Style(style.FontSize(10), style.Height(20), style.Padding(1, 5), style.NoShrink(true)).Label(locales.CommandTestRegex())
						button.OnClick(func() { a.openRegexPlaygroundFor(g, d, st) })
					}
				}
				ui.Box().Style(style.Grow(1))
				if pending := g.pendingPreview; pending != nil && pending.doc.loadingVisible {
					loading := locales.MsgLoading2() + pending.doc.name + "…"
					ui.Row().Style(style.Gap(4), style.Align(style.Center), style.Shrink(1), style.MinWidth(0)).Children(func() {
						ui.Spinner().Style(style.FontSize(10))
						// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(loading).Style(style.FontSize(11), style.TextColor(colors().Muted), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(120), style.Shrink(1), style.MinWidth(0)).Tooltip(loading)
					})
				}
				if d != nil && d.buf != nil {
					a.documentLanguageMenu(d)
				}
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf(locales.MsgLineDColumnD(), pos.Line+1, column).Style(style.FontSize(11), style.TextColor(colors().Muted), style.SingleLine(true))
			})
		}
	})
}

func (a *App) documentLanguageMenu(d *doc) {
	c := ui.Current()
	current := documentLanguage(d)
	name := locales.InspectorTypeText()
	if current != nil {
		name = current.Name
	}
	label := locales.Language() + ": " + name
	button := ui.ButtonBase().Key("document-language").Label(label).Tooltip(label).Style(style.Height(20), style.Padding(0, 5), style.Radius(4), style.NoShrink(true)).KeepFocus().Disabled(d.plain)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if button.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		button.Background(colors().Pill)
	}
	button.Children(func() {
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(name).Style(style.FontSize(11), style.TextColor(colors().Muted), style.SingleLine(true))
	})
	dark := c.Theme().Dark
	button.PopoverMenuButton(func(m *ui.Menu) {
		m.Item(locales.InspectorTypeText()).Icon(fileMenuIcon("file-text-duo", dark)).Radio(current == nil).OnClick(func() {
			a.selectDocumentLanguage(d, nil)
		})
		for _, lang := range documentLanguages() {
			m.Item(lang.Name).Icon(fileMenuIcon(languageIconName(lang), dark)).Radio(current == lang).OnClick(func() {
				a.selectDocumentLanguage(d, lang)
			})
		}
	}, ui.PopoverMenuButtonOptions{
		Panel: func(panel ui.Element) {
			popoverMenuPanel(panel)
			// TODO(mygo 1.0): .MaxHeightPercent is an attribute now: put s.MaxHeight(…) in the element's Style, given a signal or a function of the state
			panel.MaxHeightPercent(70)
		},
	})
}

// dropArea takes tabs and files dropped onto an editor: on its edges they
// open in a new editor there, in its middle in this one.
func (a *App) dropArea(g *group, content func()) {
	area := ui.Column().Style(style.Grow(1), style.Width(style.Fill))
	// TODO(mygo 1.0): ui.DragOver is gone: use el.OnDragOver(func(v T, over bool) { … })
	_, over := ui.DragOver[*tabDrag](area)
	// TODO(mygo 1.0): FileDragOver() is gone: use .OnFileDragOver(func(over bool) { … })
	fileOver := area.FileDragOver()
	zone := sideNone
	// TODO(mygo 1.0): PointerPosition is gone: .OnPointerMove(func(x, y float32) { … }), or X and Y of .OnPointer's ui.PointerEvent
	if x, y, in := area.PointerPosition(); in || over || fileOver {
		b := area.LayoutBounds()
		zone = zoneAt(x, y, b.W, b.H)
	}
	// TODO(mygo 1.0): ui.Drop is gone: use el.OnDrop(func(v T, at ui.Point) { … })
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if v, ok := ui.Drop[*tabDrag](area); ok {
		a.queueTabDrop(v, g, zone, len(g.order))
	}
	// TODO(mygo 1.0): DroppedFiles() is gone: use .OnFileDrop(func(files []string) { … })
	if paths := area.DroppedFiles(); paths != nil {
		a.queueDropAction(func() {
			if a.layout.find(g) != nil {
				a.openDropped(g, zone, paths)
			}
		})
	}
	area.Children(func() {
		content()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if over || fileOver {
			b := area.LayoutBounds()
			// TODO(mygo 1.0): .Background(colors().DropZone) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			hl := ui.Box().Style(style.Position(style.Absolute), style.Background(colors().DropZone), style.Radius(6), style.BorderWidth(2), style.BorderColor(style.Palette.Accent)).PassThrough(true)
			switch zone {
			case sideLeft:
				// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
				hl.Left(4).Top(4).Bottom(4).Width(b.W/2 - 8)
			case sideRight:
				// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
				hl.Right(4).Top(4).Bottom(4).Width(b.W/2 - 8)
			case sideTop:
				// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
				hl.Left(4).Right(4).Top(4).Height(b.H/2 - 8)
			case sideBottom:
				// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
				hl.Left(4).Right(4).Bottom(4).Height(b.H/2 - 8)
			default:
				// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
				hl.Left(4).Right(4).Top(4).Bottom(4)
			}
		}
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
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if v := g.diffs[g.active]; v != nil && v.commit != nil {
		a.commitContent(g, v.commit)
		return
	} else if v != nil && v.search != nil {
		a.searchEditContent(g, v.search)
		return
	} else if v != nil && v.branch != nil {
		a.branchDiffContent(g, v.branch)
		return
	} else if v != nil && v.review != nil {
		a.pullRequestReviewContent(g, v.review)
		return
	} else if v != nil && v.log != nil {
		a.gitLogContent(g, v.log)
		return
	} else if v != nil && v.revision != nil {
		a.revisionContent(g, v)
	} else if v != nil && v.localHistory != nil {
		a.localHistoryContent(g, v)
		return
	} else if v != nil && v.conflict != nil {
		a.gitConflictContent(g, v)
		return
	} else if v != nil && v.state == nil {
		ui.Row().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
			ui.Spinner()
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.MsgReading() + v.name + "…").Style(style.TextColor(colors().Muted))
		})
		return
	} else if v != nil && v.change && v.patch.OldName == "" && v.patch.NewName == "" {
		ui.Row().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.MsgNoChanges()).Style(style.TextColor(colors().Muted))
		})
		return
	} else if v != nil {
		if a.diffChangesHidden(v.state) {
			a.hiddenWhitespaceDiff()
			return
		}
		if v.rev != "" {
			// A commit's file: the diff over a bar with its permalink,
			// as the revision comparison's.
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				view := editor.DiffView(v.state).Grow(1).FillWidth()
				a.diffActivity(view, v.state, a.tabFile(g, g.active))
				if a.focusGroupTarget == g {
					view.Focus()
				}
				if a.focusGroupTarget == nil && view.FocusWithin() {
					a.observeFocusedGroup(g)
				}
				a.commitFileBar(v)
			})
			return
		}
		view := editor.DiffView(v.state).Grow(1).FillWidth()
		a.diffActivity(view, v.state, a.tabFile(g, g.active))
		if a.focusGroupTarget == g {
			view.Focus()
		}
		if a.focusGroupTarget == nil && view.FocusWithin() {
			a.observeFocusedGroup(g)
		}
		return
	}
	d := a.docs[tabPath(g.active)]
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if d == nil {
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(6)).Children(func() {
			// TODO(mygo 1.0): .TextColor(colors().Dim) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.MsgNoEditor()).Style(style.FontSize(20), style.TextColor(colors().Dim))
			// TODO(mygo 1.0): .TextColor(colors().Dim) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.MsgChooseAFileInTheNavigatorOrPress()+keyLabel("Cmd+Shift+", "O")+locales.MsgToOpenOneQuickly()).Style(style.FontSize(12), style.TextColor(colors().Dim))
		})
		return
	}
	a.document(g, d)
}

func (a *App) document(g *group, d *doc) {
	c := ui.Current()
	if cs := a.completionFor(g); cs.path != "" && cs.path != d.path {
		a.cancelCompletions(g, g.eds[cs.path])
	}
	st := g.eds[d.path]
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case d.err != nil:
		a.message(locales.MsgCouldNotOpen()+d.name, describeErr(d.err), locales.Retry(), func() { a.reloadDoc(d) })
	case d.loadingVisible && st == nil:
		ui.Row().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
			ui.Spinner()
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.MsgLoading2() + d.name + "…").Style(style.TextColor(colors().Muted))
		})
	case !g.hexPreview[d.path] && d.video:
		a.videoPreview(g, d)
	case g.hexPreview[d.path] || d.kind == workspace.Binary && d.image == nil:
		a.hexView(g, d)
	case d.image != nil:
		a.imagePreview(g, d)
	case d.kind == workspace.TooLarge:
		a.message(locales.TooLargeTitle(d.name),
			locales.TooLargeDetail(size(d.size), size(workspace.MaxSize)), "", nil)
	case d.kind == workspace.BadEncoding:
		a.message(locales.BadEncodingTitle(d.name),
			locales.BadEncodingDetail(), locales.ShowReplacement(), func() {
				d.lossy = true
				a.reloadDoc(d)
			})
	case st != nil:
		if st.Theme == nil {
			st.Theme = a.edTheme
		}
		if v := d.buf.Version(); v != d.lspVersion {
			a.invalidateHover()
			d.lspVersion = v
			a.captureEditedLocalHistory(d)
			if a.root == "" {
				// Make a saved file's recovery record reachable from the shared
				// standalone session if the process crashes.
				a.saveConfigSoon()
			}
			if d.untitled {
				a.cacheDraft(d)
			} else if !d.lossy {
				a.cacheRecovery(d)
			}
			if m := a.serverFor(d.path); m != nil {
				m.Changed(d.uri, d.buf.Snapshot())
			}
			if d.buf.Modified() && g.preview == d.path {
				g.preview = ""
			}
		}
		if d.conflict {
			a.banner(colors().WarnBg, locales.FileChangedBanner(), []action{{locales.Overwrite(), func() { a.saveDoc(d, true) }}})
		}
		if d.gone {
			a.banner(colors().WarnBg, locales.FileDeletedBanner(), []action{
				{locales.Reload(), func() { a.reloadDoc(d) }},
				{locales.Close(), func() { a.closeTab(g, g.active) }},
			})
		}
		if status := a.scopeEditStatus(st); status != "" {
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(colors().TabBar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(status).Style(style.FontSize(11), style.TextColor(colors().Muted), style.Padding(6, 12), style.Width(style.Fill), style.Background(colors().TabBar))
		}
		if d.plain || d.lossy {
			msg := "Large file: syntax highlighting is off."
			if d.lossy {
				msg = "Bytes that are not UTF-8 show as �. This file is read-only to protect its encoding."
			}
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(colors().TabBar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(msg).Style(style.FontSize(11), style.TextColor(colors().Muted), style.Padding(3, 12), style.Width(style.Fill), style.Background(colors().TabBar))
		}
		previewing := isMarkdownTab(g.active) || g.markdownPreview[d.path]
		if previewing && isMarkdown(d.path) {
			a.markdownView(g, d)
			return
		}
		if p := g.colorPreview; p != nil && (g != a.focus || g.active != d.path || p.path != d.path || d.buf == nil || p.version != d.buf.Version()) {
			g.dismissColorPreview()
		}
		// Reserve the Git gutter even before a base is available. Comparing
		// the buffer with itself gives an empty diff without moving line numbers.
		base := st.DiffBase
		if base == nil {
			st.DiffBase = st.Buffer
		}
		a.syncBlame(d)
		a.syncInlayHints(d, st)
		a.syncDocumentLinks(d, st)
		a.syncFoldingRanges(d, st)
		textBackgrounds := st.TextBackgrounds
		if s := &a.symbolHighlights; s.target.editor == st && len(s.backgrounds) > 0 {
			st.TextBackgrounds = append(append([]editor.TextBackground(nil), s.backgrounds...), textBackgrounds...)
		}
		a.linkBackgrounds(st, d)
		st.SetInlays(a.editorInlays(d, st))
		if g.colorPreview != nil {
			g.colorPreview.seen = false
		}
		st.SetReplacements(mergeReaderReplacements(a.colorReplacements(g, d, st), a.readerReplacements(d, st)))
		backgrounds := st.LineBackgrounds
		st.LineBackgrounds = a.diagnosticLineBackgrounds(d, st)
		st.LineBackgrounds = append(st.LineBackgrounds, bookmarkLineBackgrounds(a.bookmarkedLines(d.path), st.Theme)...)
		gutterMarks := st.GutterMarks
		st.GutterMarks = a.bookmarkGutterMarks(d.path)
		st.OnGutterClick = func(line int) { a.bookmarks.Toggle(d.path, line); a.saveConfigSoon() }
		st.WrapGuides = st.WrapGuides[:0]
		if a.cfg.EditorShowPageGuide {
			st.WrapGuides = append(st.WrapGuides, a.cfg.PageGuideColumn())
		}
		var ed ui.Element
		minimap := a.showsMinimap(g, d)
		ui.Row().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
			cs := a.completionFor(g)
			if g != a.focus && (cs.visible || cs.cancel != nil || cs.resolvePending) {
				a.cancelCompletions(g, st)
			}
			wasVisible := cs.visible
			cs.visible = false
			st.RenderCompletions = func(panel ui.Element, menu *editor.CompletionMenu) {
				cs.visible = g == a.focus
				if cs.visible {
					cs.displayedSeq = cs.resultSeq
				}
				a.renderCompletions(panel, menu, g, st)
			}
			if !minimap {
				st.RenderFindBar = nil
			}
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			ed = editor.View(c.Key(d.path), st).Grow(1).FillHeight()
			refreshCompletionsAfterDeletion(st, cs)
			if wasVisible && !cs.visible && cs.seq == cs.displayedSeq {
				a.cancelCompletions(g, st)
			}
			ed.Children(func() { a.stickyScopeHeaders(g, d, st) })
			if minimap {
				a.minimap(g, d, st)
			}
		})
		if p := g.colorPreview; p != nil && p.path == d.path && p.open && !p.seen {
			g.dismissColorPreview()
		}
		st.LineBackgrounds = backgrounds
		st.TextBackgrounds = textBackgrounds
		st.GutterMarks = gutterMarks
		st.OnGutterClick = nil
		if row := ed.LayoutBounds().W; row > 0 {
			m := g.minimapOf(d.path)
			m.room = row
			if minimap {
				m.room += minimapWidth
			}
		}
		st.DiffBase = base
		// TODO(mygo 1.0): PointerPosition is gone: .OnPointerMove(func(x, y float32) { … }), or X and Y of .OnPointer's ui.PointerEvent
		x, y, over := ed.PointerPosition()
		if over {
			wx, wy := ed.LocalToWindow(x, y)
			g.pointerAnchor = ui.Point{X: wx, Y: wy}
			g.pointerInEditor = true
		}
		bounds := ed.LayoutBounds()
		pos := st.CursorPos()
		fontSize := st.Font.Size
		if fontSize <= 0 {
			fontSize = 13
		}
		lineHeight := st.LineHeight
		if lineHeight <= 0 {
			lineHeight = 1.5
		}
		// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
		charWidth, _ := c.MeasureText(0, ui.Span{Text: "0", Style: style.Of(style.Font(st.Font.Family), style.FontSize(fontSize))})
		gutter := float32(8)
		if st.LineNumbers != editor.LineNumbersOff {
			gutter += float32(max(3, len(fmt.Sprint(d.buf.LineCount())))+2) * charWidth
		}
		if !st.NoFolding {
			gutter += fontSize * lineHeight * 0.8
		}
		gutter += 6
		g.changeBars = g.changeBars[:0]
		if d.gitChanges != nil {
			// The editor paints its change bars immediately before the fold
			// gutter; a press on one opens its change.
			barGutter := float32(10) // 6 for the change bar and 4 for padding
			if st.LineNumbers != editor.LineNumbersOff {
				barGutter += (float32(max(3, len(fmt.Sprint(d.buf.LineCount())))) + 1.5) * charWidth
			}
			if !st.NoFolding {
				barGutter += fontSize * lineHeight * 0.8
			}
			barX := bounds.X + float32(math.Ceil(float64(barGutter))) - 7
			if !st.NoFolding {
				barX -= fontSize * lineHeight * 0.8
			}
			first, last := st.VisibleLines()
			for _, h := range d.gitChanges.Hunks() {
				line := min(h.NewStart, d.buf.LineCount()-1)
				end := max(h.NewEnd, line+1)
				if end <= first || line > last {
					continue
				}
				top := max(bounds.Y, bounds.Y+float32(st.LineTop(line)-st.ScrollY()))
				bottom := min(bounds.Y+bounds.H, bounds.Y+float32(st.LineTop(min(end, d.buf.LineCount()))-st.ScrollY()))
				if bottom <= top {
					continue
				}
				bar := changeBar{r: ui.Rect{X: barX - 3, Y: top, W: 9, H: bottom - top}, line: line}
				g.changeBars = append(g.changeBars, bar)
				hovered := over && bar.r.Contains(g.pointerAnchor.X, g.pointerAnchor.Y)
				if hovered {
					// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
					ed.Cursor(style.CursorPointer)
				}
				ui.Overlay(func() {
					key := struct {
						group *group
						line  int
					}{g, h.NewStart}
					// The bar's face, for the eye and assistive technology:
					// the pointer passes through to the editor, which keeps
					// the wheel and takes the press (changeBarInput).
					// TODO(mygo 1.0): .Left(bar.r.X) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Top(bar.r.Y) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Width(bar.r.W) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Height(bar.r.H) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					b := ui.ButtonBase().Key(key).Style(style.Position(style.Absolute), style.Left(bar.r.X), style.Top(bar.r.Y), style.Width(bar.r.W), style.Height(bar.r.H), style.Radius(3)).
						PassThrough(true).Label(fmt.Sprintf(locales.MsgShowGitChangeAtLineD(), line+1))
					if hovered {
						// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
						b.Background(style.RGBA(128, 128, 128, 0.25))
					}
					b.OnClick(func() { a.showGitPeek(g, d, st, line) })
				})
			}
		}
		origin := ui.Point{X: bounds.X, Y: bounds.Y}
		var activity *editorActivity
		if a.activityEnabled() && !d.untitled {
			// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
			activity = ui.Local(ed, "source-activity", func() editorActivity { return editorActivity{} })
			if activity.changed(st) {
				a.recordWakaTime(d.path, false, false)
			}
		}
		st.OnInput = func(ev ui.InputEvent) bool {
			if activity != nil {
				activity.before(st, ev)
				// TODO(mygo 1.0): this ui.InputKind is gone: use OnPointer (ui.PointerEvent), OnPointerMove, OnKey (ui.KeyEvent), OnScroll, OnPinch and OnTouch
				if ev.Kind == ui.InputScroll && ev.DX != 0 && !ev.Momentum {
					a.recordWakaTime(d.path, false, false)
				}
			}
			if g.colorPreview != nil && (ev.Kind == ui.InputScroll || ev.Kind == ui.InputZoom) {
				g.dismissColorPreview()
			}
			if a.changeBarInput(g, d, st, origin, ev) {
				return true
			}
			if cs := a.completionFor(g); completionInputEdits(ev) {
				hasSourceResults := cs.incomplete || (cs.visible && len(cs.originals) > 0)
				backspace := completionInputBackspace(ev)
				if hasSourceResults || (backspace && cs.cancel != nil) {
					var refresh *completionEditRefresh
					if backspace && cs.resultSeq != 0 && st.Buffer != nil {
						refresh = &completionEditRefresh{start: cs.resultStart, version: st.Buffer.Version()}
					}
					a.cancelCompletions(g, st)
					cs.refreshAfterEdit = refresh
				}
			}
			if cs := a.completionFor(g); cs.visible && completionNavigationInput(ev) {
				a.cancelCompletionResolve(cs)
				cs.hasResolveSelected = false
			}
			if cs := a.completionFor(g); cs.visible && completionAcceptInput(ev) {
				a.cancelCompletionResolve(cs)
				cs.hasResolveSelected = false
			}
			if ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyEscape {
				cs := a.completionFor(g)
				if cs.visible || cs.cancel != nil {
					a.cancelCompletions(g, st)
				}
			}
			if a.signatureInput(g, st, ev) {
				return true
			}
			return a.quickHelpEditorInput(g, d, st, ev)
		}
		if peek := a.git.peek; peek != nil && peek.doc == d && peek.group == g {
			diff, visible := a.gitPeekDiff(peek, st)
			height := float32(36)
			if visible {
				height = 264
			}
			act := &peekAction{label: commandLabel("change.discard"), destructive: true, do: func() { a.discardChangeAt(d, st, peek.line) }}
			a.editorPeekAction(bounds, st, peek.line, d.name+" — Git changes", "Close Change Preview", height, visible, act, func() { a.git.peek = nil }, func() {
				if !visible {
					a.hiddenWhitespaceDiff()
					return
				}
				ui.ScrollView().Style(style.MinHeight(0), style.Width(style.Fill)).TrackScroll(&peek.scroll).Label(locales.MsgGitChangePreview()).Children(func() {
					editor.DiffView(diff).FillWidth()
				})
			})
		}
		if p := a.peek; p != nil && p.group == g && p.doc == d {
			openDef := &peekAction{
				icon:  icons.OpenInTab,
				label: commandLabel("definition.goto"),
				tip:   commandLabel("definition.goto"),
				do: func() {
					a.jump(p.group, p.from, p.t, p.enc)
					a.peek = nil
				},
			}
			a.editorPeekAction(bounds, st, p.from.Line, a.peekTitle(p.t), locales.PeekDefinitionClose(), peekContentHeight(st, p), false, openDef, func() { a.peek = nil }, func() {
				a.peekView(p)
			})
		}
		if ch := a.choices; ch != nil && ch.g == g && ch.from.Path == d.path {
			closeLabel := locales.MsgCloseReferencesPreview()
			if ch.title == "definitions" {
				closeLabel = locales.MsgCloseDefinitionsPreview()
			}
			if ch.navigation != "" {
				closeLabel = navigationText(ch.navigation, "Close")
			}
			var pin *peekAction
			if ch.title == "references" {
				pin = &peekAction{icon: icons.Pin, label: commandLabel("references.pin"), tip: commandLabel("references.pin"), do: func() { a.pinReferences(ch) }}
			}
			a.editorPeekAction(bounds, st, ch.from.Line, fmt.Sprintf("%d %s", len(ch.locs), referenceTitle(ch.title)), closeLabel, 264, false,
				pin, func() { a.choices = nil }, func() { a.relatedView(ch) })
		}
		line := d.buf.Line(pos.Line)
		prefix := strings.ReplaceAll(line[:min(pos.Col, len(line))], "\t", "    ")
		width, _ := c.MeasureText(0, ui.Span{Text: prefix, Style: style.Of(style.Font(st.Font.Family), style.FontSize(fontSize))})
		caretX := min(bounds.X+bounds.W-4, max(bounds.X+gutter, bounds.X+gutter+width))
		g.caretAnchor = ui.Point{X: caretX, Y: min(bounds.Y+bounds.H-4, max(bounds.Y, bounds.Y+float32(st.LineTop(pos.Line)-st.ScrollY())+fontSize*lineHeight))}
		a.syncSignature(g, d, st)
		a.signatureStrip(bounds, st, g, d, gutter)
		a.renameStrip(bounds, st, d, gutter)
		a.codeActionLightbulb(g, d, st, bounds, gutter, fontSize, lineHeight)
		switch {
		case a.focusEditor == st || a.focusGroupTarget == g:
			// A navigation went here: the keys read on from it.
			// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
			ed.Focus()
			a.focusEditor = nil
		case g == a.focus && !a.term.open && !d.previewOpened:
			// An editor opened to be edited takes the keyboard as it
			// appears; a preview's does not, so that a click in the tree
			// keeps the keys walking its rows.
			ed.AutoFocus()
		}
		if a.focusGroupTarget == nil && ed.FocusWithin() && a.focus != g {
			a.observeFocusedGroup(g)
		}
	}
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
func (a *App) changeBarInput(g *group, d *doc, st *editor.State, origin ui.Point, ev ui.InputEvent) bool {
	// TODO(mygo 1.0): this ui.InputKind is gone: use OnPointer (ui.PointerEvent), OnPointerMove, OnKey (ui.KeyEvent), OnScroll, OnPinch and OnTouch
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button != 0 {
			return false
		}
		for _, bar := range g.changeBars {
			if bar.r.Contains(origin.X+ev.X, origin.Y+ev.Y) {
				g.changeBarPress = true
				a.showGitPeek(g, d, st, bar.line)
				return true
			}
		}
	case ui.InputPointerMove, ui.InputPointerUp:
		if g.changeBarPress {
			g.changeBarPress = ev.Kind == ui.InputPointerMove
			return true
		}
	}
	return false
}

func (a *App) relatedView(ch *defChoices) {
	c := ui.Current()
	if ch.collapsed == nil {
		ch.collapsed = make(map[string]bool)
	}
	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch)).Children(func() {
		ui.Column().Style(style.Grow(2), style.Height(style.Fill), style.Overflow(style.Clip)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ch.previewEditor == nil {
				message := "Loading code preview…"
				if ch.buffers != nil {
					message = "Code preview unavailable"
				}
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(message).Style(style.FontSize(12), style.TextColor(colors().Muted), style.Padding(12))
			} else {
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				editor.View(c.Key("reference-code"), ch.previewEditor).Grow(1).FillWidth()
			}
		})
		// TODO(mygo 1.0): .BorderColor(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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

// editorPeek shows content in a popover at a line of the editor, as
// Xcode's change and reference previews: rounded, lifted off the code by a
// soft shadow, below the line, or above it where there is no room below.
// A title "name — detail" shows the detail muted. It is as tall as
// contentHeight, the height content would take, up to a third of a
// screenful; content scrolls past that.
func (a *App) editorPeek(bounds ui.Rect, st *editor.State, line int, title, closeLabel string, contentHeight float32, close, content func()) {
	a.editorPeekAction(bounds, st, line, title, closeLabel, contentHeight, false, nil, close, content)
}

// editorPeekAction is editorPeek with a second header action before the
// close button, or none for a nil action.
func (a *App) editorPeekAction(bounds ui.Rect, st *editor.State, line int, title, closeLabel string, contentHeight float32, fitContent bool, act *peekAction, close, content func()) {
	a.editorPeekSizedContent(bounds, st, line, title, closeLabel, contentHeight, 300, fitContent, act, close, content)
}

func (a *App) editorPeekSized(bounds ui.Rect, st *editor.State, line int, title, closeLabel string, contentHeight, maxHeight float32, act *peekAction, close, content func()) {
	a.editorPeekSizedContent(bounds, st, line, title, closeLabel, contentHeight, maxHeight, false, act, close, content)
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
		// TODO(mygo 1.0): .Left(bounds.X + inset) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Width(max(200, bounds.W-2*inset)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		panel := ui.Column().Style(style.Position(style.Absolute), style.Left(bounds.X+inset), style.Width(max(200, bounds.W-2*inset)))
		if fitContent {
			// TODO(mygo 1.0): .MaxHeight is an attribute now: put s.MaxHeight(…) in the element's Style, given a signal or a function of the state
			panel.MaxHeight(height).Role(ui.RoleGroup).Label(title)
			if y < top {
				// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
				_, viewHeight := c.Size()
				// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
				panel.Bottom(viewHeight - (top - gap))
			} else {
				// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
				panel.Top(y)
			}
		} else {
			// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
			panel.Top(y).Height(height)
		}
		// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(s.BoxShadow{X, Y, Blur, Spread, Color}) in the element's Style, given a signal or a function of the state; an element's shadows, outer and inset, are one s.Shadow(first, more…), in their order
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Clip is an attribute now: put s.Overflow(s.Clip) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		panel.
			Radius(10).Clip().Material(popoverGlass()).Border(1, pal.PopoverEdge).
			Shadow(0, 1, 3, 0, near).Shadow(0, 10, 28, 0, far).Children(func() {
			// TODO(mygo 1.0): .BorderColor(pal.Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(style.Width(style.Fill), style.Height(header), style.NoShrink(true), style.Padding(0, 8, 0, 14), style.Gap(6), style.Align(style.Center), style.BorderColor(pal.Separator), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Text(name).Style(style.FontSize(12), style.FontWeight(600), style.SingleLine(true), style.Shrink(1))
				if detail != "" {
					// TODO(mygo 1.0): .TextColor(pal.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(detail).Style(style.FontSize(12), style.TextColor(pal.Muted), style.SingleLine(true), style.Shrink(2))
				}
				ui.Box().Style(style.Grow(1))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if act != nil {
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
					if act.destructive {
						button := ui.ButtonBase().Label(act.label).Style(style.Padding(3, 6), style.Radius(4), style.Cursor(style.CursorPointer))
						// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
						if button.Hovered() {
							// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
							button.Background(pal.Pill)
						}
						button.OnClick(act.do).Children(func() {
							// TODO(mygo 1.0): .TextColor(pal.Err.Alpha(0.75)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(act.label).Style(style.FontSize(11), style.TextColor(pal.Err.Alpha(0.75)))
						})
					} else if glyphButton(act.icon, act.label, act.tip, false, false).Clicked() {
						act.do()
					}
				}
				glyphButton(icons.Close, closeLabel, locales.MsgClose(), false, false).OnClick(func() {
					close()
				})
			})
			body := ui.Column().Style(style.MinHeight(0), style.Width(style.Fill), style.Overflow(style.Clip))
			if fitContent {
				// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
				body.Padding(0, 0, 6, 0)
			} else {
				// TODO(mygo 1.0): .Grow is an attribute now: put s.Grow(…) in the element's Style, given a signal or a function of the state
				body.Grow(1)
			}
			body.Children(content)
		})
	})
}

type action struct {
	label string
	fn    func()
}

func (a *App) banner(bg style.Color, msg string, actions []action) {
	ui.Row().Style(style.Width(style.Fill), style.Padding(6, 12), style.Gap(8), style.Align(style.Center), style.Background(bg)).Children(func() {
		ui.Text(msg).Style(style.FontSize(12), style.Grow(1), style.Shrink(1))
		for _, ac := range actions {
			ui.Button(ac.label).OnClick(ac.fn)
		}
	})
}

func (a *App) message(title, detail, button string, fn func()) {
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8), style.Padding(24)).Children(func() {
		ui.Text(title).Style(style.FontSize(16), style.FontWeight(style.Bold))
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(detail).Style(style.TextColor(colors().Muted), style.MaxWidth(520), style.TextAlign(style.Center))
		if button != "" {
			ui.Button(button).OnClick(fn)
		}
	})
}

func (a *App) trustBanner() {
	// The decision is the lead; what servers may do reads as the detail
	// under it, or the wall of text buried the buttons the banner exists
	// for.
	// TODO(mygo 1.0): .Background(colors().InfoBg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(12), style.Align(style.Center), style.Background(colors().InfoBg)).Children(func() {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(2)).Children(func() {
			ui.Text(a.trustBannerLead()).Style(style.FontSize(12), style.FontWeight(600), style.Width(style.Fill))
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.TrustBannerDetail()).Style(style.FontSize(11), style.TextColor(colors().Muted), style.Width(style.Fill))
		})
		ui.Button(a.trustButtonLabel()).OnClick(a.trust)
		ui.Button(locales.NotNow()).OnClick(func() { a.trustAsk, a.afterTrust = false, nil; a.trustDismissed = true })
	})
}
