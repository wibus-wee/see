package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"see/locales"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/git"
	"see/internal/proc"
	"see/internal/search"
	"see/internal/workspace"
)

// navigatorPane is the primary sidebar, over the window's material where
// there is one: the navigator selector bar, then the navigator chosen.
func (a *App) navigatorPane(vibrant bool) {
	// TODO(mygo 1.0): .Background(sidebarColor(vibrant)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	pane := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(sidebarColor(vibrant)))
	pane.Children(func() {
		a.navigatorBar()
		a.navigatorContent(a.navigator)
	})
}

type navigatorSegment struct {
	icon  *ui.SVG
	label string
}

// navigatorViewSpec is a navigator's icon and localized name wherever its
// view appears: the primary selector, or the right sidebar after a move.
func navigatorViewSpec(navigator int) (*ui.SVG, string) {
	switch navigator {
	case navFind:
		return icons.SearchSolid, locales.MsgFindNavigator()
	case navGit:
		return icons.NavGit, locales.MsgGitNavigator()
	case navProblems:
		return icons.NavProblems, problemText("problemsList")
	case navOutline:
		return icons.NavOutline, outlineText("outlineTitle")
	case navBookmarks:
		return icons.NavBookmark, bookmarkText("bookmarksTitle")
	default:
		return icons.Folder, locales.MsgProjectNavigator()
	}
}

// navigatorContentTop is the space every navigator keeps under the
// selector bar, so switching views never jumps the content up or down.
const navigatorContentTop float32 = 8

// navigatorContent draws one navigator without its selector bar. The right
// sidebar uses the same views after a user moves one there.
func (a *App) navigatorContent(navigator int) {
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch navigator {
	case navGit:
		// Every navigator starts its content the same distance under the
		// selector bar, so switching views never jumps the content.
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Padding(navigatorContentTop, 0, 0, 0)).Children(func() {
			a.gitNavigator()
		})
	case navProblems:
		a.problemsNavigator()
	case navOutline:
		a.outlineNavigator()
	case navBookmarks:
		a.bookmarksNavigator()
	case navFind:
		a.findNavigator()
	default:
		a.projectNavigator()
	}
}

func sidebarColor(vibrant bool) style.Color {
	if vibrant {
		return colors().Sidebar.Alpha(0.78)
	}
	return colors().Sidebar
}

// navigatorCountBadge is the count at a segment's lower corner, as the
// source control count of VS Code's activity bar: what the Git
// navigator holds while it is out of sight.
func navigatorCountBadge(count int) {
	text := fmt.Sprint(count)
	if count > 99 {
		text = "99+"
	}
	ui.Box().Style(style.Height(11), style.MinWidth(11), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Padding(0, 3), style.Background(style.Palette.Accent), style.Position(style.Absolute), style.Right(3), style.Bottom(0)).PassThrough(true).Children(func() {
		ui.Text(text).Style(style.FontSize(8), style.FontWeight(style.Bold), style.TextColor(style.Palette.AccentText)).PassThrough(true)
	})
}

// navigatorDrag is a whole sidebar view being moved to the secondary
// sidebar, rather than a row inside that view.
type navigatorDrag struct {
	navigator int
}

func (a *App) queueNavigatorDrop(navigator int) {
	a.queueDropAction(func() { a.moveNavigatorRight(navigator) })
}

func (a *App) moveNavigatorRight(navigator int) {
	if navigator < navFiles || navigator > navBookmarks {
		return
	}
	a.rightNavigator = navigator
	a.setInspectorOpen(true)
	a.setInspectorTab(inspectorNavigatorTab)
	if a.navigator == navigator {
		for next := navFiles; next <= navBookmarks; next++ {
			if next != a.rightNavigator {
				a.navigator = next
				break
			}
		}
	}
}

// thumbSpring moves the navigator bar's thumb: quick, with a little
// bounce at the end.
var thumbSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.2}}

// navigatorBar switches between sidebar navigators.
func (a *App) navigatorBar() {
	c := ui.Current()
	ui.Row().Style(style.Width(style.Fill), style.Padding(0, 10, 10, 10)).Children(func() {
		const segW, segGap = 38, 2
		segments := make([]navigatorSegment, 0, navBookmarks+1)
		for navigator := navFiles; navigator <= navBookmarks; navigator++ {
			icon, label := navigatorViewSpec(navigator)
			segments = append(segments, navigatorSegment{icon: icon, label: label})
		}
		// TODO(mygo 1.0): .Background(style.Palette.Text.Alpha(0.06)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		pill := ui.Row().Style(style.Width(style.Fill), style.Height(30), style.Radius(15), style.Overflow(style.Clip), style.Background(style.Palette.Text.Alpha(0.06)))
		if c.Preferences().HighContrast {
			// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
			pill.Border(1, style.Palette.Border)
		}
		pill.Children(func() {
			ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.Height(style.Fill)).Key("navigator-scroll").Scrollbars(false).Children(func() {
				// TODO(mygo 1.0): ui.SegmentedBase takes a signal in 1.0, not a pointer: keep a.navigator in a *ui.Signal and pass it
				parts := ui.SegmentedBase(&a.navigator).Key("navigator")
				// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
				parts.Group.Height(30).Padding(3).Gap(segGap).Label(locales.MsgNavigator())
				// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
				at := parts.Group.AnimateTo("thumb", float32(a.navigator), thumbSpring)
				parts.Group.Children(func() {
					// TODO(mygo 1.0): .Start(3 + at*(segW+segGap)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.InsetStart(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Key("navigator-thumb").Style(style.Position(style.Absolute), style.InsetStart(3+at*(segW+segGap)), style.Top(3), style.Width(segW), style.Height(24), style.Radius(12), style.ZIndex(-1)).Material(glass.Glass{Interactive: true}).PassThrough(true)
					counts := make([]int, len(segments))
					counts[navGit] = a.gitUncommittedCount()
					for i, s := range segments {
						i, s := i, s
						// TODO(mygo 1.0): .Segment() takes no index in 1.0: the first call makes segment 0, the next segment 1, so call it in their order (it was i)
						// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
						// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
						// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
						seg := parts.Segment().Width(segW).Height(24).Radius(12).Label(s.label).Tooltip(s.label)
						seg.Drag(&navigatorDrag{navigator: i})
						if seg.Dragging() {
							a.navigatorDragging = true
						}
						seg.Children(func() {
							color := colors().Muted
							if i == a.navigator {
								color = colors().Text
							}
							symbolIcon(s.icon, 14, color)
							if i == navGit && counts[i] > 0 {
								navigatorCountBadge(counts[i])
							}
						})
					}
				})
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if parts.Group.Changed() {
					if a.navigator == a.rightNavigator {
						a.rightNavigator = navNone
						if a.inspector.layout.Tab == inspectorNavigatorTab {
							a.setInspectorTab("quickhelp")
						}
					}
					switch a.navigator {
					case navGit:
						a.refreshGitForUser()
					case navProblems:
						a.startProjectDiagnostics()
					}
				}
			})
		})
	})
}

func (a *App) projectNavigator() {
	// The tree's folder rows take drops before this root target.
	container := ui.Column().Style(style.Grow(1), style.Width(style.Fill))
	// TODO(mygo 1.0): DroppedFiles() is gone: use .OnFileDrop(func(files []string) { … })
	if paths := container.DroppedFiles(); paths != nil {
		a.copyInto(a.root, paths)
	}
	// TODO(mygo 1.0): ui.Drop is gone: use el.OnDrop(func(v T, at ui.Point) { … })
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if v, ok := ui.Drop[*tabDrag](container); ok && v.from == nil && v.change == nil {
		a.copyInto(a.root, []string{v.path})
	}
	container.Children(func() { a.projectNavigatorContent() })
}

func (a *App) projectNavigatorContent() {
	a.syncFilter()
	a.treeHeading()
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case a.filtering():
		switch {
		case a.quick.err != nil:
			ui.Column().Style(style.Grow(1), style.Padding(8, 12), style.Gap(6)).Children(func() {
				// TODO(mygo 1.0): .TextColor(colors().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.MsgCouldNotListTheFiles()+describeErr(a.quick.err)).Style(style.TextColor(colors().Err), style.FontSize(12))
				ui.Button(locales.Retry()).OnClick(func() {
					a.retryFiles()
				})
			})
		case a.quick.files == nil:
			ui.Row().Style(style.Padding(8, 12), style.Gap(8)).Children(func() {
				ui.Spinner()
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.MsgListingFiles()).Style(style.TextColor(colors().Muted))
			})
		case a.filter.matches == 0:
			ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.MsgNoResults()).Style(style.TextColor(colors().Muted))
			})
		default:
			a.fileTree(a.filter.roots)
		}
	case len(a.workspaceFolders) > 1 || a.isCodeWorkspace():
		a.fileTree(a.workspaceFolderPaths())
	default:
		rootDir := a.dirs[a.root]
		switch {
		case rootDir == nil || (!rootDir.loaded && rootDir.loading):
			ui.Row().Style(style.Padding(8, 12), style.Gap(8)).Children(func() {
				ui.Spinner()
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.MsgLoading()).Style(style.TextColor(colors().Muted))
			})
		case !rootDir.loaded:
			a.dirError(a.root, rootDir.err)
		case len(a.entryPaths(rootDir)) == 0 && a.createEntry == nil:
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.MsgThisFolderIsEmpty()).Style(style.TextColor(colors().Muted), style.Padding(8, 12))
		default:
			a.fileTree(a.withEntryPrompt(a.root, a.entryPaths(rootDir)))
		}
	}
	if a.filter.toList {
		a.filter.toList = false
		if a.tree.Rows() > 0 {
			a.tree.List.Handle.Focus()
		}
	}
	a.filterBar()
}

// treeHeading is the navigator's title, as a source list's section: small
// and muted, with what the filter matches at its side, and the actions on
// the tree at its end.
const (
	workspaceTreeFontSize  float32 = 12
	workspaceTreeRowHeight float32 = 26
)

func (a *App) treeHeading() {
	ui.Row().Style(style.Width(style.Fill), style.Padding(navigatorContentTop, 12, 4, sidebarInset+6), style.Gap(6), style.Align(style.Center)).Children(func() {
		if a.isCodeWorkspace() || len(a.workspaceFolders) > 1 {
			symbolIcon(icons.Layers, 15, colors().Muted)
		} else {
			folderGlyph(true, 15)
		}
		ui.Text(a.workspaceTitle()).Style(style.FontSize(workspaceTreeFontSize), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.filtering() {
			detail := fmt.Sprintf("%d of %d", a.filter.matches, len(a.quick.files))
			if a.quick.files == nil {
				detail = locales.MsgFiltering()
			}
			// TODO(mygo 1.0): .TextColor(colors().Dim) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(detail).Style(style.FontSize(11), style.TextColor(colors().Dim), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
		}
		ui.Box().Style(style.Grow(1))
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		if len(a.workspaceFolders) > 0 && a.multiRootWorkspacesEnabled() && glyphButton(icons.Folder, workspaceAddFolderLabel(), workspaceAddFolderLabel(), false, a.find.replacing).Clicked() {
			a.addWorkspaceFolderDialog()
		}
		glyphButton(icons.Add, commandLabel("file.new"), locales.MsgNewFileInProject(), false, false).OnClick(func() {
			a.beginEntry(a.entryTarget(), false)
		})
		glyphButton(icons.NewFolder, locales.MsgNewFolder(), locales.MsgNewFolderInProject(), false, false).OnClick(func() {
			a.beginEntry(a.entryTarget(), true)
		})
		// TODO(mygo 1.0): this handler changes a.reveal, a.treeRow, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		glyphButton(icons.Collapse, locales.MsgCollapseAllFolders(), locales.MsgCollapseAllFolders(), false, a.filtering()).OnClick(func() {
			a.tree.Open.Clear()
			a.reveal = ""
			a.treeRow = -1
		})
		glyphButton(icons.Refresh, locales.MsgRefresh(), locales.MsgReadTheFoldersAgain(), false, false).OnClick(func() {
			a.refreshAll()
		})
	})
}

// glyphButton is an icon button of a heading: smaller than the toolbar's,
// as the actions beside a source list's title.
func glyphButton(icon *ui.SVG, label, tip string, on, disabled bool) ui.Element {
	b := ui.ButtonBase().Label(label).Tooltip(tip).Style(style.Padding(3), style.Radius(4), style.NoShrink(true)).KeepFocus().Disabled(disabled)
	color := colors().Muted
	if on {
		color = style.Palette.Accent
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	if !disabled && (b.Hovered() || b.Pressed()) {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(colors().Pill)
	}
	b.Children(func() { symbolIcon(icon, 13, color) })
	return b
}

// glyphToggle is glyphButton for a control that stays on or off, which
// assistive technology sees as a toggle button pressed while on.
func glyphToggle(icon *ui.SVG, label, tip string, on, disabled bool) ui.Element {
	// TODO(mygo 1.0): ui.ToggleBase takes a signal in 1.0, not a pointer: keep on in a *ui.Signal and pass it
	b := ui.ToggleBase(&on).Label(label).Tooltip(tip).Style(style.Padding(3), style.Radius(4), style.NoShrink(true)).KeepFocus().Disabled(disabled)
	color := colors().Muted
	if on {
		color = style.Palette.Accent
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	if !disabled && (b.Hovered() || b.Pressed()) {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(colors().Pill)
	}
	b.Children(func() { symbolIcon(icon, 13, color) })
	return b
}

// filterBar is the field at the bottom of the navigator, as Xcode's and
// Peek's: it filters the tree, Down moves into it, and Escape clears it.
func (a *App) filterBar() {
	ui.Row().Style(style.NoShrink(true), style.Width(style.Fill), style.Padding(6, sidebarInset, 10, sidebarInset)).Children(func() {
		// A capsule filled with the label color, borderless, as macOS
		// 27's search fields in a sidebar.
		// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep a.filter.query in a *ui.Signal and pass it
		// TODO(mygo 1.0): .Background(colors().Pill) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
		field := ui.SearchField(&a.filter.query).Style(style.Width(style.Fill), style.Height(28), style.Radius(14), style.Background(colors().Pill), style.BorderWidth(0)).
			Label(commandLabel("files.filter")).Bind(&a.filter.field)
		if a.filter.focus {
			a.filter.focus = false
			a.filter.field.Focus()
		}
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		if field.Changed() {
			a.filter.forQuery, a.filter.tree, a.filter.roots = "", nil, nil
		}
		// TODO(mygo 1.0): an element's shortcuts are .OnShortcut(mods, key, fn) in 1.0, or .OnKey(func(ev ui.KeyEvent) bool { … }) returning whether it took the key; window-wide, ui.Shortcut(mods, key, fn)
		if field.Shortcut(0, ui.KeyDown) {
			a.filter.toList = true
		}
	})
}

// retryFiles lists the workspace's files again after listing failed.
func (a *App) retryFiles() {
	a.quick.files, a.quick.err, a.quick.listing = nil, nil, false
	a.filter.forQuery = ""
	a.ensureFiles()
}

// sidebarInset is how far a source list's rows, and their selection,
// stand in from the sidebar's edges, as AppKit's on macOS 26 and later.
const sidebarInset = 10

func (a *App) activeProjectFile() string {
	if a.focus == nil {
		return ""
	}
	return a.tabFile(a.focus, a.focus.active)
}

func (a *App) canRevealInProjectNavigator(path string) bool {
	if a.root == "" || path == "" || a.isWorkspaceFolder(path) || !a.withinWorkspace(path) || a.hiddenPath(path) {
		return false
	}
	d := a.docs[path]
	return d == nil || (!d.untitled && !d.gone)
}

func (a *App) revealInProjectNavigator(path string) {
	if !a.canRevealInProjectNavigator(path) {
		return
	}
	a.sidebarOff, a.navigator = false, navFiles
	a.filter.query, a.filter.focus, a.filter.toList = "", false, false
	a.syncFilter()
	a.revealInTree(path)
}

func (a *App) fileTree(roots []string) {
	if a.reveal != "" && !a.filtering() {
		if d := a.dirs[filepath.Dir(a.reveal)]; d != nil {
			for parent, children := range d.nested {
				if slices.Contains(children, a.reveal) {
					a.tree.Open.Add(parent)
					break
				}
			}
		}
	}
	a.tree.Indent = treeRowStep
	a.tree.Prefix = outlinePrefix(treeRowStep)
	// TODO(mygo 1.0): ui.Outline is ui.Tree in 1.0: ui.Tree(roots, key, children, func(it T, r ui.TreeRow) { … }); what is open is .Expanded(set), a *ui.Set of keys
	tree := ui.Outline(&a.tree, roots, a.children, func(p string) { a.treeItem(p) }).Style(style.Grow(1), style.Width(style.Fill), style.Padding(0, sidebarInset)).Label(locales.Files())
	a.tree.List.Handle.OnShortcut(ui.Cmd, ui.KeyC, func() {
		if a.treeRow >= 0 && a.treeRow < a.tree.Rows() {
			p := a.tree.Item(a.treeRow)
			if !strings.HasSuffix(p, entrySuffix) && !strings.HasSuffix(p, loadingSuffix) && !strings.HasSuffix(p, errorSuffix) {
				a.copyFile(p)
			}
		}
	})
	// Choose the row of the active document once it shows.
	if a.reveal != "" {
		for i := range a.tree.Rows() {
			if a.tree.Item(i) == a.reveal {
				a.tree.List.Choose(i)
				a.tree.List.ScrollIntoView(i)
				a.reveal = ""
				break
			}
		}
	}
	// Enter renames the selected item on macOS; elsewhere it opens it.
	// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
	if tree.Submitted() && a.treeRow >= 0 && a.treeRow < a.tree.Rows() {
		p := a.tree.Item(a.treeRow)
		if runtime.GOOS == "darwin" && !a.isWorkspaceFolder(p) {
			a.beginRename(p)
		} else if a.isTreeDir(p) {
			a.toggleDir(p)
		} else {
			a.openFromTree(p, false)
		}
	}
}

// The chosen row is already visible, so opening it need not reposition the tree.
func (a *App) openFromTree(path string, preview bool) {
	a.git.diffSeq++
	if preview {
		a.previewOpen(path)
	} else {
		a.userOpen(path)
	}
	for i := range a.tree.Rows() {
		if a.tree.Item(i) == path {
			a.treeRow = i
			break
		}
	}
	a.reveal = ""
}

// isTreeDir reports whether a row is a folder, in the tree or in a
// filter's tree.
func (a *App) isTreeDir(p string) bool {
	if a.isWorkspaceFolder(p) {
		return true
	}
	if a.filtering() {
		return a.filter.tree[p] != nil
	}
	e, ok := a.entry(p)
	return ok && e.Dir
}

func (a *App) toggleDir(p string) {
	if a.tree.Open.Has(p) {
		a.tree.Open.Remove(p)
	} else {
		a.tree.Open.Add(p)
	}
}

// nestedStatus is the status of the files a row hides under it, the gravest
// of them so the dot keeps one color as they change.
func (a *App) nestedStatus(p string) byte {
	d := a.dirs[filepath.Dir(p)]
	if d == nil {
		return 0
	}
	worst := byte(0)
	for _, child := range d.nested[p] {
		worst = git.Worse(worst, a.git.decor[child])
	}
	return worst
}

func (a *App) treeItem(p string) {
	c := ui.Current()
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case strings.HasSuffix(p, entrySuffix):
		if a.createEntry != nil && p == a.createEntry.dir+entrySuffix {
			a.entryPanel()
		}
		return
	case strings.HasSuffix(p, loadingSuffix):
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(locales.MsgLoading()).Style(style.TextColor(colors().Muted), style.FontSize(12))
		return
	case strings.HasSuffix(p, errorSuffix):
		dir := strings.TrimSuffix(p, errorSuffix)
		msg := "Could not read this folder"
		if d := a.dirs[dir]; d != nil && d.err != nil {
			msg += ": " + describeErr(d.err)
		}
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(colors().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(msg).Style(style.TextColor(colors().Err), style.FontSize(12), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
			ui.Button(locales.Retry()).Style(style.Padding(0, 6)).OnClick(func() {
				a.retryDir(dir)
			})
		})
		return
	}
	e, _ := a.entry(p)
	isWorkspaceRoot := (len(a.workspaceFolders) > 1 || a.isCodeWorkspace()) && a.isWorkspaceFolder(p)
	if isWorkspaceRoot {
		e = workspace.Entry{Name: a.workspaceFolderLabel(p), Path: p, Dir: true}
	}
	if a.filtering() {
		name := filepath.Base(p)
		if isWorkspaceRoot {
			name = a.workspaceFolderLabel(p)
		}
		e = workspace.Entry{Name: name, Path: p, Dir: a.filter.tree[p] != nil}
	}
	name := e.Name
	if name == "" {
		name = filepath.Base(p)
	}
	dim := a.gitIgnores(p)
	row := ui.Row().Style(style.Grow(1), style.Height(workspaceTreeRowHeight), style.Align(style.Center), style.Gap(6), style.Padding(3, 0))
	row.Children(func() {
		if a.renameEntry != nil && a.renameEntry.path == p {
			treeIcon(name, e.Dir, a.tree.Open.Has(p), 16)
			a.renameField(a.renameEntry)
			return
		}
		t := treeLabel(treeLabelOptions{
			Name: name, Dir: e.Dir, Open: a.tree.Open.Has(p), IconSize: 16, FontSize: workspaceTreeFontSize, Dim: dim, Project: isWorkspaceRoot,
		})
		if isWorkspaceRoot {
			// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
			t.FontWeight(500)
		}
		if e.Link {
			// TODO(mygo 1.0): .Italic is an attribute now: put s.Italic(true) in the element's Style, given a signal or a function of the state
			t.Italic()
			symbolIcon(icons.Link, 11, colors().Dim)
		}
		if d := a.docs[p]; d != nil && d.gone {
			// TODO(mygo 1.0): .Strikethrough is an attribute now: put s.Strikethrough(true) in the element's Style, given a signal or a function of the state
			t.Strikethrough()
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if rel, err := filepath.Rel(a.git.root, p); err == nil && a.git.root != "" && !isWorkspaceRoot {
			status := a.git.decor[filepath.Join(a.git.root, rel)]
			// A row hiding nested files marks their changes as a folder marks
			// those inside it: with a dot, since the row is not what changed.
			hidden := byte(0)
			if status == 0 && !e.Dir {
				hidden = a.nestedStatus(p)
			}
			if status != 0 || hidden != 0 {
				ui.Box().Style(style.Grow(1))
				ui.Row().Style(style.PaddingEnd(6), style.NoShrink(true)).Children(func() {
					switch {
					case e.Dir:
						// TODO(mygo 1.0): .Background(a.gitStatusColor(status)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(style.Width(5), style.Height(5), style.Radius(3), style.Background(a.gitStatusColor(status)))
					case status != 0:
						// TODO(mygo 1.0): .TextColor(a.gitStatusColor(status)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(string(status)).Style(style.FontSize(11), style.TextColor(a.gitStatusColor(status)))
					default:
						// TODO(mygo 1.0): .Background(a.gitStatusColor(hidden)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(style.Width(5), style.Height(5), style.Radius(3), style.Background(a.gitStatusColor(hidden)))
					}
				})
			}
		}
	})
	// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
	services := c.Services()
	row.ContextMenu(func(m *ui.Menu) {
		if isWorkspaceRoot && a.multiRootWorkspacesEnabled() {
			m.Item(workspaceAddFolderLabel()).Disabled(a.find.replacing).OnClick(func() {
				a.addWorkspaceFolderDialog()
			})
			m.Item(workspaceRemoveFolderLabel()).Disabled(len(a.workspaceFolders) <= 1 || a.find.replacing).OnClick(func() {
				a.removeWorkspaceFolder(p)
			})
			m.Separator()
		}
		dir := p
		if !e.Dir {
			dir = filepath.Dir(p)
		}
		m.Item(locales.MsgNewFile()).OnClick(func() {
			a.beginEntry(dir, false)
		})
		m.Item(locales.MsgNewFolderEllipsis()).OnClick(func() {
			a.beginEntry(dir, true)
		})
		m.Separator()
		// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
		if !isWorkspaceRoot && m.Item(locales.MsgRenameEllipsis()).Chosen() {
			a.beginRename(p)
		}
		m.Item(locales.Copy()).OnClick(func() {
			a.copyFile(p)
		})
		m.Item(locales.MsgCopyPath()).OnClick(func() {
			services.WriteClipboard(p)
		})
		// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
		if runtime.GOOS == "darwin" && !isWorkspaceRoot && !e.Dir && m.Item(locales.QuickLook()).Chosen() {
			if err := a.host.PreviewItem(p); err != nil {
				a.fail(locales.MsgCouldNotPreviewFile() + err.Error())
			}
		}
		m.Item(showInFolderLabel()).OnClick(func() {
			mygo.Shell.ShowItemInFolder(p)
		})
		// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
		if !e.Dir && m.Item(locales.MsgOpenWithExternalEditor()).Chosen() {
			if err := mygo.Shell.OpenPath(p); err != nil {
				a.fail(locales.MsgCouldNotOpen() + filepath.Base(p) + ": " + err.Error())
			}
		}
		if !e.Dir {
			m.Item(commandLabel("history.file")).OnClick(func() {
				a.showFileHistory(p)
			})
			m.Separator()
			m.Item(locales.MsgOpen()).OnClick(func() {
				a.openFromTree(p, false)
			})
		}
		if e.Dir {
			m.Separator()
			m.Item(locales.MsgNewTerminalHere()).OnClick(func() {
				a.newTerminalTabAt(p)
			})
			m.Item(locales.MsgOpenInExternalTerminalHere()).Disabled(!a.terminalDirOK(p)).OnClick(func() {
				a.openExternalTerminalAt(p)
			})
		}
		m.Separator()
		// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
		if !isWorkspaceRoot && m.Item(locales.MoveToTrash()).Chosen() {
			a.requestTrash(p)
		}
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if e.Dir {
		// TODO(mygo 1.0): DroppedFiles() is gone: use .OnFileDrop(func(files []string) { … })
		if paths := row.DroppedFiles(); paths != nil {
			a.copyInto(p, paths)
		}
		// TODO(mygo 1.0): ui.Drop is gone: use el.OnDrop(func(v T, at ui.Point) { … })
		if v, ok := ui.Drop[*tabDrag](row); ok && v.from == nil && v.change == nil {
			a.copyInto(p, []string{v.path})
		}
		// TODO(mygo 1.0): ui.DragOver is gone: use el.OnDragOver(func(v T, over bool) { … })
		_, treeOver := ui.DragOver[*tabDrag](row)
		// TODO(mygo 1.0): FileDragOver() is gone: use .OnFileDragOver(func(over bool) { … })
		if row.FileDragOver() || treeOver {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			row.Background(colors().DropZone)
		}
		row.OnClick(func() {
			for i := range a.tree.Rows() {
				if a.tree.Item(i) == p {
					a.treeRow = i
					break
				}
			}
			a.toggleDir(p)
		})
	} else {
		row.OnClick(func() { a.openFromTree(p, true) })
		// TODO(mygo 1.0): DoubleClicked() is gone: use .OnPointer and the event's click count
		if row.DoubleClicked() {
			a.openFromTree(p, true)
			a.focus.preview = ""
		}
	}
	row.Drag(&tabDrag{path: p})
}

func (a *App) dirError(dir string, err error) {
	ui.Column().Style(style.Padding(8, 12), style.Gap(6)).Children(func() {
		// TODO(mygo 1.0): .TextColor(colors().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(locales.MsgCouldNotReadThisFolder() + describeErr(err)).Style(style.TextColor(colors().Err))
		ui.Button(locales.Retry()).OnClick(func() {
			a.retryDir(dir)
		})
	})
}

// findNavigator is Xcode's Find navigator: the query, its options, and
// the matches by file, found with ripgrep.
func (a *App) findNavigator() {
	f := &a.find
	ui.Column().Style(style.Width(style.Fill), style.Padding(navigatorContentTop, 10), style.Gap(6)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(4), style.Align(style.Center)).Children(func() {
			a.findQueryField()
			a.savedFindMenu()
		})
		ui.Row().Style(style.Gap(4), style.Align(style.Center), style.Wrap(true)).Children(func() {
			changed := false
			// TODO(mygo 1.0): ui.Toggle takes a signal in 1.0, not a pointer: keep f.opts.CaseSensitive in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			changed = ui.Toggle(&f.opts.CaseSensitive, "Aa").Label(locales.MsgMatchCase()).Tooltip(locales.MsgMatchCase()).KeepFocus().Changed() || changed
			// TODO(mygo 1.0): ui.Toggle takes a signal in 1.0, not a pointer: keep f.opts.WholeWord in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			changed = ui.Toggle(&f.opts.WholeWord, "W").Label(locales.MsgWholeWords()).Tooltip(locales.MsgMatchWholeWords()).KeepFocus().Changed() || changed
			// TODO(mygo 1.0): ui.Toggle takes a signal in 1.0, not a pointer: keep f.opts.Regexp in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			changed = ui.Toggle(&f.opts.Regexp, ".*").Label(locales.MsgRegularExpression()).Tooltip(locales.MsgRegularExpression()).KeepFocus().Changed() || changed
			ui.Box().Style(style.Grow(1))
			// TODO(mygo 1.0): ui.Toggle takes a signal in 1.0, not a pointer: keep f.showReplace in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Toggle(&f.showReplace, locales.WorkspaceReplace()).KeepFocus().Changed() {
				f.confirm = false
			}
			// TODO(mygo 1.0): ui.Toggle takes a signal in 1.0, not a pointer: keep f.showFilters in a *ui.Signal and pass it
			ui.Toggle(&f.showFilters, locales.MsgFilters()).Tooltip(locales.MsgFilesToIncludeAndExclude()).KeepFocus()
			if changed {
				a.runFind()
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if f.showFilters {
			include, exclude := locales.MsgIncludeGoCmd(), locales.MsgExcludeTestGo()
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep f.opts.Include in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if ui.TextInput(&f.opts.Include).Placeholder(include).Label(include).Style(style.Width(style.Fill)).Changed() {
				a.findSoon()
			}
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep f.opts.Exclude in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if ui.TextInput(&f.opts.Exclude).Placeholder(exclude).Label(exclude).Style(style.Width(style.Fill)).Changed() {
				a.findSoon()
			}
		}
		if f.showReplace {
			a.findReplaceControls()
		}
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			a.findSummary()
			ui.Box().Style(style.Grow(1))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(f.results) > 0 {
				open := 0
				for _, r := range f.results {
					if f.tree.Open.Has(findKey{path: r.Path, match: -1}) {
						open++
					}
				}
				// One control in one place: it folds everything while any file
				// is open, and opens everything once all are folded.
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if open > 0 {
					glyphButton(icons.Collapse, locales.MsgCollapseAllResults(), locales.MsgCollapseAllResults(), false, false).OnClick(func() {
						f.collapseAll()
					})
				} else if glyphButton(icons.Expand, locales.MsgExpandAllResults(), locales.MsgExpandAllResults(), false, false).Clicked() {
					f.expandAll()
				}
				b := ui.Button(searchEditText("searchEditOpen")).Style(style.FontSize(11), style.Height(20), style.Padding(1, 7), style.NoShrink(true)).KeepFocus().
					Disabled(f.running).Tooltip(searchEditText("searchEditOpenHint"))
				b.OnClick(func() { a.openSearchEdit() })
			}
		})
	})
	if len(f.results) == 0 {
		return
	}
	roots := make([]findKey, len(f.results))
	for i, r := range f.results {
		roots[i] = findKey{path: r.Path, match: -1}
	}
	f.tree.Indent = 6
	f.tree.Prefix = outlinePrefix(6)
	// TODO(mygo 1.0): ui.Outline is ui.Tree in 1.0: ui.Tree(roots, key, children, func(it T, r ui.TreeRow) { … }); what is open is .Expanded(set), a *ui.Set of keys
	list := ui.Outline(&f.tree, roots, a.findChildren, func(k findKey) { a.findRow(k) }).Style(style.Grow(1), style.Width(style.Fill), style.Padding(0, sidebarInset)).Label(locales.MsgFindResults())
	// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
	if list.Submitted() && f.row >= 0 && f.row < f.tree.Rows() {
		a.activateFindRow(f.tree.Item(f.row))
	}
}

// findQueryField is the query input of the Find navigator: a magnifying
// glass, the text, and a button clearing it while it holds any, as
// Escape does then. It builds on TextInputBase rather than SearchField,
// whose input keeps a minimum width of its own that leaves a narrow
// sidebar no room to shrink into: this one's input gives up all of its
// width, and the row wraps nothing out of view.
func (a *App) findQueryField() {
	c := ui.Current()
	f := &a.find
	t := c.Theme()
	row := ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(6), style.Padding(4.5, 10), style.Radius(t.Radius), style.Background(style.Palette.
		Surface), style.BorderWidth(1), style.BorderColor(style.Palette.
		Border), style.Cursor(style.CursorText)).Label(locales.MsgFindInWorkspace())
	row.Children(func() {
		symbolIcon(icons.Search, 15, colors().Muted)
		// TODO(mygo 1.0): ui.TextInputBase takes a signal in 1.0, not a pointer: keep f.opts.Query in a *ui.Signal and pass it
		// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
		input := ui.TextInputBase(&f.opts.Query).
			Placeholder(locales.MsgFindInWorkspace()).Style(style.Grow(1), style.MinWidth(0)).Label(locales.MsgFindInWorkspace()).
			Bind(&f.field)
		if f.focus {
			f.focus = false
			// Selecting the query as a find box opened again does, typing
			// replaces it — the seeded selection most of all.
			f.field.SelectAll()
		}
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		if input.Changed() {
			a.findSoon()
		}
		input.OnSubmit(func() {
			a.runFind()
		})
		// TODO(mygo 1.0): an element's shortcuts are .OnShortcut(mods, key, fn) in 1.0, or .OnKey(func(ev ui.KeyEvent) bool { … }) returning whether it took the key; window-wide, ui.Shortcut(mods, key, fn)
		if input.Shortcut(0, ui.KeyEscape) && f.opts.Query != "" {
			f.opts.Query = ""
			input.SetTextSelection(0, 0)
			a.findSoon()
		}
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if input.Focused() {
			// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
			row.BorderColor(style.Palette.Accent)
		} else if row.Hovered() {
			// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
			row.BorderColor(t.Border.Mix(t.Text, 0.25))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if f.opts.Query != "" {
			clear := ui.ButtonBase().Label(locales.MsgClear()).Tooltip(locales.MsgClear()).Style(style.Padding(2), style.Radius(3), style.NoShrink(true)).KeepFocus()
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
			if clear.Hovered() || clear.Pressed() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				clear.Background(colors().Pill)
			}
			clear.Children(func() { symbolIcon(icons.Close, 11, colors().Muted) })
			clear.OnClick(func() {
				f.opts.Query = ""
				a.findSoon()
				f.field.Focus()
			})
		}
	})
	row.OnClick(func() { f.field.Focus() })
}

func (a *App) savedFindMenu() {
	f := &a.find
	current := f.currentQuery()
	queries := a.cfg.SavedFindQueries[a.workspaceID]
	saved := slices.Contains(queries, current)
	label := locales.MsgSavedFindQueries()
	// TODO(mygo 1.0): glyphButton no longer takes a context: give the key to the element it makes with .Key
	glyphButton(icons.Bookmark, label, label, saved, a.workspaceID == "" || f.replacing).
		Style(style.Width(24), style.Height(24), style.Align(style.Center), style.Justify(style.Center)).PopoverMenuButton(func(m *ui.Menu) {
		m.MaxWidth(320)
		action := locales.MsgSaveFindQuery()
		if saved {
			action = locales.MsgRemoveSavedFindQuery()
		}
		// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
		if m.Item(action).Disabled(strings.TrimSpace(current.Query) == "").Chosen() {
			a.setSavedFindQuery(current, !saved)
			return
		}
		m.Separator()
		if len(queries) == 0 {
			m.Item(locales.MsgNoSavedFindQueries()).Disabled(true)
		}
		for _, query := range queries {
			var details []string
			if query.CaseSensitive {
				details = append(details, locales.MsgMatchCase())
			}
			if query.WholeWord {
				details = append(details, locales.MsgWholeWords())
			}
			if query.Regexp {
				details = append(details, locales.MsgRegularExpression())
			}
			if query.Include != "" {
				details = append(details, locales.MsgSavedFindInclude(query.Include))
			}
			if query.Exclude != "" {
				details = append(details, locales.MsgSavedFindExclude(query.Exclude))
			}
			item := m.Item(query.Query).Checked(query == current)
			if len(details) > 0 {
				item.Subtitle(strings.Join(details, " · "))
			}
			if item.Chosen() {
				a.rerunSavedFindQuery(query)
			}
		}
	}, ui.PopoverMenuButtonOptions{At: style.AnchorBottomEnd, Self: style.AnchorTopEnd, Panel: popoverMenuPanel})
}

func (a *App) findSummary() {
	f := &a.find
	var msg string
	color := colors().Muted
	switch {
	case f.err != nil && f.err == search.ErrNoRipgrep:
		msg, color = "Finding needs ripgrep: install it in Settings, or "+search.InstallHint()+".", colors().Err
	case f.err != nil && errors.Is(f.err, proc.ErrUntrustedExecutable):
		msg, color = "Finding is off: executables inside this workspace are never run. Install ripgrep in Settings, or "+search.InstallHint()+".", colors().Err
	case f.err != nil:
		msg, color = f.err.Error(), colors().Err
	case f.running && f.stats.Matches == 0:
		msg = "Searching…"
	case strings.TrimSpace(f.ran.Query) == "":
		return
	case f.stats.Matches == 0 && !f.running:
		msg = "No results"
	default:
		msg = fmt.Sprintf("%d results in %d files", f.stats.Matches, f.stats.Files)
		if f.stats.Truncated {
			msg += " (stopped at the limit)"
		}
	}
	// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(msg).Style(style.FontSize(11), style.TextColor(color))
}

func (a *App) findRow(k findKey) {
	file := a.findFile(k.path)
	if file == nil {
		return
	}
	if k.match < 0 {
		row := ui.Row().Style(style.Grow(1), style.Height(workspaceTreeRowHeight), style.Gap(6), style.Align(style.Center))
		row.Children(func() {
			fileIcon(filepath.Base(k.path), 14)
			ui.Text(filepath.Base(k.path)).Style(style.FontSize(workspaceTreeFontSize), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.NoShrink(true)).TruncateMiddle()
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if dir := filepath.Dir(a.workspacePath(k.path)); dir != "." {
				// TODO(mygo 1.0): .TextColor(colors().Dim) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(dir).Style(style.FontSize(11), style.TextColor(colors().Dim), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).TruncateMiddle()
			}
			ui.Box().Style(style.Grow(1))
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(colors().Pill) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(fmt.Sprint(len(file.Matches))).Style(style.FontSize(11), style.TextColor(colors().Muted), style.Padding(0, 6), style.Radius(8), style.Background(colors().Pill))
		})
		// TODO(mygo 1.0): RowClicked() is gone: use the collection's OnActivate or a row's OnClick
		if row.RowClicked() {
			a.find.toggleFile(k.path)
		}
		return
	}
	m := file.Matches[k.match]
	ui.Row().Style(style.Grow(1), style.Height(workspaceTreeRowHeight), style.Gap(3), style.Align(style.Center)).Children(func() {
		a.findMatchText(k, m)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.find.showReplace {
			label := locales.MsgReplaceThisMatch()
			tip := label
			protected := a.replaceProtected(k.path)
			if protected {
				tip = locales.MsgReplaceProtected(filepath.Base(k.path))
			}
			b := ui.ButtonBase().Label(label).Tooltip(tip).Style(style.Width(23), style.Height(22), style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
				Disabled(!a.find.canReplace() || a.find.confirm || protected).OnClick(func() { a.replaceFind(&k) })
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if b.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				b.Background(colors().Pill)
			}
			b.Children(func() { symbolIcon(icons.ReplaceMatch, 14, colors().Muted) })
		}
	})
}

func (a *App) findMatchText(k findKey, m search.Match) {
	row := ui.Row().Style(style.Grow(1), style.Shrink(1), style.Gap(0), style.Align(style.Center))
	before := m.Preview[m.PreStart:m.PreEnd]
	replacing := a.find.showReplace && a.find.ran == a.find.opts
	replacement := a.find.replacement
	row.Children(func() {
		// A text drops the spaces at its ends: the joins get them as room.
		gap := func(n int) {
			if n > 0 {
				ui.Box().Style(style.Width(float32(n)*3.5), style.NoShrink(true))
			}
		}
		pre, post := m.Preview[:m.PreStart], m.Preview[m.PreEnd:]
		trimmed := strings.TrimRight(pre, " \t")
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(trimmed).Style(style.FontSize(workspaceTreeFontSize), style.TextColor(colors().Muted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
		gap(len(pre) - len(trimmed))
		// TODO(mygo 1.0): .Background(colors().Match) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		match := ui.Text(before).Style(style.FontSize(workspaceTreeFontSize), style.FontWeight(style.Bold), style.Background(colors().Match), style.Radius(3), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if replacing && before != replacement {
			// TODO(mygo 1.0): .Strikethrough is an attribute now: put s.Strikethrough(true) in the element's Style, given a signal or a function of the state
			match.Strikethrough()
			ui.Text(" → ").Style(style.FontSize(11), style.Padding(0, 3), style.NoShrink(true))
			label := replacement
			if label == "" {
				label = locales.MsgReplaceDeleteMatch()
			}
			ui.Text(label).Style(style.FontSize(workspaceTreeFontSize), style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
		}
		trimmed = strings.TrimLeft(post, " \t")
		gap(len(post) - len(trimmed))
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(trimmed).Style(style.FontSize(workspaceTreeFontSize), style.TextColor(colors().Muted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
	})
	tip := fmt.Sprintf(locales.MsgLineD(), m.Line+1)
	if replacing {
		tip += "\n" + m.Preview + "\n→ " + m.Preview[:m.PreStart] + replacement + m.Preview[m.PreEnd:]
	}
	row.Tooltip(tip)
	row.OnClick(func() {
		for i := 0; i < a.find.tree.Rows(); i++ {
			if a.find.tree.Item(i) == k {
				a.find.row = i
				break
			}
		}
		a.openMatch(k)
	})
}
