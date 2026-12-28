package app

import (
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
	"see/internal/workspace"
)

// navigatorPane is the primary sidebar, over the window's material where
// there is one: the navigator selector bar, then the navigator chosen.
func (a *App) navigatorPane(vibrant ui.Reader[bool]) {
	pane := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(func() style.Color { return sidebarColor(vibrant.Get()) }))
	pane.OnDragOver(func(_ *navigatorDrag, _ bool) {})
	pane.OnDrop(func(drag *navigatorDrag, _ ui.Point) { a.queueNavigatorLeftDrop(drag) })
	pane.Children(func() {
		ui.DynamicOn(func() int {
			a.rightNavigatorRevision().Get()
			return a.rightNavigator
		}, func(int) { a.navigatorBar() })
		ui.DynamicOn(a.navigator.Get, a.navigatorContent)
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
	switch navigator {
	case navGit:
		// Every navigator starts its content the same distance under the
		// selector bar, so switching views never jumps the content.
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Padding(navigatorContentTop, 0, 0, 0)).Children(func() {
			a.gitNavigator()
		})
	case navProblems:
		ui.DynamicOn(a.workspace.Get, func(string) { a.problemsNavigator() })
	case navOutline:
		a.outlineNavigator()
	case navBookmarks:
		ui.DynamicOn(a.workspace.Get, func(string) { a.bookmarksNavigator() })
	case navFind:
		a.findNavigator()
	default:
		ui.DynamicOn(a.workspace.Get, func(string) { a.projectNavigator() })
	}
}

func sidebarColor(vibrant bool) style.Color {
	return sidebarBackground(colors().Sidebar, vibrant)
}

func sidebarBackground(color style.Color, vibrant bool) style.Color {
	if vibrant {
		return color.Alpha(0.78)
	}
	return color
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

// navigatorDrag is a whole sidebar view being moved between the primary
// sidebar and the secondary one, rather than a row inside that view.
// fromRight marks a view dragged out of the right sidebar to move back.
type navigatorDrag struct {
	navigator int
	fromRight bool
}

func (a *App) rightNavigatorRevision() *ui.Signal[uint64] {
	if a.rightNavRev == nil {
		a.rightNavRev = ui.NewSignal(uint64(0))
	}
	return a.rightNavRev
}

func (a *App) setRightNavigator(navigator int) {
	if a.rightNavigator == navigator {
		return
	}
	a.rightNavigator = navigator
	bumpGitView(a.rightNavigatorRevision())
}

func (a *App) queueNavigatorDrop(drag *navigatorDrag) {
	if drag == nil || drag.fromRight {
		return
	}
	a.queueDropAction(func() { a.moveNavigatorRight(drag.navigator) })
}

func (a *App) queueNavigatorLeftDrop(drag *navigatorDrag) {
	if drag == nil || !drag.fromRight {
		return
	}
	a.queueDropAction(func() { a.moveNavigatorLeft(drag.navigator) })
}

func (a *App) moveNavigatorRight(navigator int) {
	if navigator < navFiles || navigator > navBookmarks || navigator == a.rightNavigator {
		return
	}
	a.setRightNavigator(navigator)
	bumpGitView(a.rightSidebarLayoutRev)
	a.setRightSidebarOpen(true)
	a.setRightSidebarTab(rightSidebarNavigatorTab)
	if a.navigator.Get() == navigator {
		for next := navFiles; next <= navBookmarks; next++ {
			if next != a.rightNavigator {
				a.navigator.Set(next)
				break
			}
		}
	}
}

// moveNavigatorLeft returns the view moved into the right sidebar to the
// primary sidebar and shows it there.
func (a *App) moveNavigatorLeft(navigator int) {
	if navigator != a.rightNavigator || navigator < navFiles || navigator > navBookmarks {
		return
	}
	a.setRightNavigator(navNone)
	if a.rightSidebar.layout.Tab == rightSidebarNavigatorTab {
		a.setRightSidebarTab("quickhelp")
	} else {
		a.saveRightSidebarSoon()
	}
	bumpGitView(a.rightSidebarLayoutRev)
	a.navigator.Set(navigator)
	a.sidebarOff.Set(false)
	switch navigator {
	case navGit:
		a.refreshGitForUser()
	case navProblems:
		a.startProjectDiagnostics()
	}
}

// navigatorBarIDs are the views the primary selector shows: every
// navigator but the one moved to the right sidebar.
func (a *App) navigatorBarIDs() []int {
	ids := make([]int, 0, navBookmarks+1)
	for navigator := navFiles; navigator <= navBookmarks; navigator++ {
		if navigator == navGit && a.cfg != nil && !a.cfg.Modules.GitEnabled() {
			continue
		}
		if navigator != a.rightNavigator {
			ids = append(ids, navigator)
		}
	}
	return ids
}

func navigatorBarIndex(ids []int, navigator int) int {
	for i, id := range ids {
		if id == navigator {
			return i
		}
	}
	return 0
}

// thumbSpring moves the navigator bar's thumb: quick, with a little
// bounce at the end.
var thumbSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.2}}

// navigatorBar switches between sidebar navigators.
func (a *App) navigatorBar() {
	c := ui.Current()
	ids := a.navigatorBarIDs()
	ui.Row().Style(style.Width(style.Fill), style.Padding(0, 10, 10, 10)).Children(func() {
		const segW, segGap = 38, 2
		segments := make([]navigatorSegment, len(ids))
		for i, navigator := range ids {
			icon, label := navigatorViewSpec(navigator)
			segments[i] = navigatorSegment{icon: icon, label: label}
		}

		pill := ui.Row().Style(style.Width(style.Fill), style.Height(30), style.Radius(15), style.Overflow(style.Clip), style.Background(style.Palette.Text.Alpha(0.06)))
		pill.Style(style.Dynamic(func() style.Attr {
			if c.Preferences().HighContrast {
				return style.Of(style.BorderWidth(1), style.BorderColor(style.Palette.Border))
			}
			return style.Of()
		}))
		pill.Children(func() {
			scroll := ui.NewScrollState()
			view := ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.Height(style.Fill)).Key("navigator-scroll").Scrollbars(false).TrackScroll(scroll)
			size := view.Size()
			type selectionLayout struct {
				index int
				width float32
			}
			// selected is the index of chosen among the shown segments;
			// a moved view has none, so the bar's order shifts with it.
			selected := ui.NewSignal(navigatorBarIndex(ids, a.navigator.Peek()))
			ui.Watch(func() int {
				return navigatorBarIndex(ids, a.navigator.Get())
			}, func(index, _ int) { selected.Set(index) })
			ui.Watch(func() selectionLayout {
				return selectionLayout{selected.Get(), size.Get().Width}
			}, func(current, _ selectionLayout) {
				if current.width <= 0 {
					return
				}
				start := 3 + float32(current.index)*(segW+segGap)
				x := scroll.X()
				if start < x {
					scroll.ScrollTo(start, 0)
				} else if end := start + segW; end > x+current.width {
					scroll.ScrollTo(end-current.width, 0)
				}
			})
			view.Children(func() {
				parts := ui.SegmentedBase(selected)

				parts.Group.Key("navigator").Style(style.Height(30), style.Padding(3), style.Gap(segGap)).Label(locales.MsgNavigator())

				at := ui.AnimateTo(func() float32 { return float32(selected.Get()) }, thumbSpring)
				parts.Group.Children(func() {
					ui.Box().Key("navigator-thumb").Style(style.Position(style.Absolute), style.InsetStart(func() float32 { return 3 + at.Get()*(segW+segGap) }), style.Top(3), style.Width(segW), style.Height(24), style.Radius(12), style.ZIndex(-1)).Material(glass.Glass{Interactive: true}).PassThrough(true)
					counts := make([]int, len(ids))
					for i, navigator := range ids {
						if navigator == navGit {
							counts[i] = a.gitUncommittedCount()
						}
					}
					for i, s := range segments {
						i, s := i, s
						navigator := ids[i]

						seg := parts.Segment().Style(style.Width(segW), style.Height(24), style.Radius(12), style.Justify(style.Center)).Label(s.label).Tooltip(s.label)
						seg.Drag(&navigatorDrag{navigator: navigator}).OnDragging(func(dragging bool) {
							a.navigatorDragging = dragging
							bumpGitView(a.rightSidebarLayoutRev)
						})
						seg.Children(func() {
							ui.Dynamic(func() {
								color := colors().Muted
								if selected.Get() == i {
									color = colors().Text
								}
								symbolIcon(s.icon, 14, color)
								if navigator == navGit && counts[i] > 0 {
									navigatorCountBadge(counts[i])
								}
							})
						})
					}
				})

				parts.Group.OnChange(func() {
					i := selected.Peek()
					if i < 0 || i >= len(ids) {
						return
					}
					navigator := ids[i]
					a.navigator.Set(navigator)
					switch navigator {
					case navGit:
						a.refreshGitForUser()
					case navProblems:
						a.startProjectDiagnostics()
					}
				})
			})
		})
	})
}

func (a *App) projectNavigator() {
	// The tree's folder rows take drops before this root target.
	container := ui.Column().Style(style.Grow(1), style.Width(style.Fill))

	container.OnFileDrop(func(paths []string) { a.copyInto(a.root, paths) })
	container.OnDrop(func(v *tabDrag, _ ui.Point) {
		if v.from == nil && v.change == nil {
			a.copyInto(a.root, []string{v.path})
		}
	})
	container.Children(func() {
		a.filter.initView()
		ui.Dynamic(func() {
			a.filter.input.Get()
			a.filter.revision.Get()
			a.projectNavigatorContent()
		})
		a.filterBar()
	})
}

func (a *App) projectNavigatorContent() {
	a.syncFilter()
	a.treeHeading()
	switch {
	case a.filtering():
		switch {
		case a.quick.err != nil:
			ui.Column().Style(style.Grow(1), style.Padding(8, 12), style.Gap(6)).Children(func() {
				ui.Text(locales.MsgCouldNotListTheFiles()+describeErr(a.quick.err)).Style(style.TextColor(errColor), style.FontSize(12))
				ui.Button(locales.Retry()).OnClick(func() {
					a.retryFiles()
				})
			})
		case a.quick.files == nil:
			ui.Row().Style(style.Padding(8, 12), style.Gap(8)).Children(func() {
				ui.Spinner()
				ui.Text(locales.MsgListingFiles()).Style(style.TextColor(mutedColor))
			})
		case a.filter.matches == 0:
			ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Text(locales.MsgNoResults()).Style(style.TextColor(mutedColor))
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
				ui.Text(locales.MsgLoading()).Style(style.TextColor(mutedColor))
			})
		case !rootDir.loaded:
			a.dirError(a.root, rootDir.err)
		case len(a.entryPaths(rootDir)) == 0 && a.createEntry == nil:
			ui.Text(locales.MsgThisFolderIsEmpty()).Style(style.TextColor(mutedColor), style.Padding(8, 12))
		default:
			a.fileTree(a.withEntryPrompt(a.root, a.entryPaths(rootDir)))
		}
	}
}

// treeHeading is the navigator's title, with the filter count and tree actions.
func (a *App) treeHeading() {
	ui.Row().Style(style.Width(style.Fill), style.Padding(navigatorContentTop, 12, 4, sidebarInset+6), style.Gap(6), style.Align(style.Center)).Children(func() {
		if a.isCodeWorkspace() || len(a.workspaceFolders) > 1 {
			symbolIcon(icons.Layers, 15, colors().Muted)
		} else {
			folderGlyph(true, 15)
		}
		ui.Text(a.workspaceTitle()).Style(style.FontSize(a.sidebarFontSize), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
		if a.filtering() {
			detail := fmt.Sprintf("%d of %d", a.filter.matches, len(a.quick.files))
			if a.quick.files == nil {
				detail = locales.MsgFiltering()
			}
			ui.Text(detail).Style(style.FontSize(11), style.TextColor(dimColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
		}
		ui.Box().Style(style.Grow(1))
		if len(a.workspaceFolders) > 0 && a.multiRootWorkspacesEnabled() {
			glyphButton(icons.Folder, workspaceAddFolderLabel(), workspaceAddFolderLabel(), false, a.find.replacing).OnClick(a.addWorkspaceFolderDialog)
		}
		glyphButton(icons.Add, commandLabel("file.new"), locales.MsgNewFileInProject(), false, false).OnClick(func() {
			a.beginEntry(a.entryTarget(), false)
		})
		glyphButton(icons.NewFolder, locales.MsgNewFolder(), locales.MsgNewFolderInProject(), false, false).OnClick(func() {
			a.beginEntry(a.entryTarget(), true)
		})

		glyphButton(icons.Collapse, locales.MsgCollapseAllFolders(), locales.MsgCollapseAllFolders(), false, a.filtering()).OnClick(func() {
			a.treeOpen.Clear()
			a.filter.selected.Set("")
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
	if !disabled {
		b.Style(pressBackground(pillColor))
	}
	b.Children(func() { symbolIcon(icon, 13, color) })
	return b
}

// glyphToggle is glyphButton for a control that stays on or off, which
// assistive technology sees as a toggle button pressed while on.
func glyphToggle(icon *ui.SVG, label, tip string, on, disabled bool) ui.Element {
	b := ui.ToggleBase(ui.NewSignal(on)).Label(label).Tooltip(tip).Style(style.Padding(3), style.Radius(4), style.NoShrink(true)).KeepFocus().Disabled(disabled)
	color := colors().Muted
	if on {
		color = style.Palette.Accent
	}
	if !disabled {
		b.Style(pressBackground(pillColor))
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

		f := &a.filter
		ui.SearchField(f.input).OnChange(func() {
			f.query = f.input.Peek()
			f.forQuery, f.tree, f.roots = "", nil, nil
		}).Style(style.Width(style.Fill), style.Height(28), style.Radius(14), style.Background(pillColor), style.BorderWidth(0)).
			Label(commandLabel("files.filter")).Ref(&f.field).OnShortcut(0, ui.KeyDown, func() {
			if len(f.rows) > 0 {
				f.list.Focus()
			}
		})
		if f.focus {
			f.focus = false
			f.field.Focus()
		}
	})
}

// retryFiles lists the workspace's files again after listing failed.
func (a *App) retryFiles() {
	a.quick.files, a.quick.err, a.quick.listing = nil, nil, false
	a.filter.forQuery = ""
	a.ensureFiles()
	a.filter.refreshView()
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
	a.sidebarOff.Set(false)
	a.navigator.Set(navFiles)
	a.filter.clearQuery()
	a.filter.focus = false
	a.syncFilter()
	a.revealInTree(path)
	a.filter.refreshView()
}

func (a *App) fileTree(roots []string) {
	f := &a.filter
	anchor := ""
	sameQuery := f.list != nil && f.listQuery == f.query
	f.listQuery = f.query
	if sameQuery && len(f.rows) > 0 {
		if first, _ := f.list.Visible(); first >= 0 && first < len(f.rows) {
			anchor = f.rows[first]
		}
	}
	items := func() []string {
		f.revision.Get()
		return roots
	}
	children := func(p string) []string {
		f.revision.Get()
		return a.children(p)
	}
	tree := ui.Tree(items, treeKey[string], children, func(p string, _ ui.TreeRow) { a.treeItem(p) }).
		Expanded(a.treeOpen).Prefix(outlinePrefix(treeRowStep)).Select(f.selected).
		Style(style.Grow(1), style.Width(style.Fill), style.Padding(0, sidebarInset)).Label(locales.Files())
	f.list = tree
	if f.focusTree {
		f.focusTree = false
		tree.Focus()
	}
	tree.Element.OnShortcut(ui.Cmd, ui.KeyC, func() {
		if p := f.selected.Peek(); p != "" && !isPlaceholder(p) {
			a.copyFile(p)
		}
	}).OnKey(func(ev ui.KeyEvent) bool {
		if a.handleFileTreeModalKey(ev, tree, items, children) {
			return true
		}
		p := f.selected.Peek()
		if ev.Key == ui.KeyEnter && ev.Mods == 0 && runtime.GOOS == "darwin" && p != "" && !isPlaceholder(p) && !a.isWorkspaceFolder(p) {
			a.beginRename(p)
			return true
		}
		return false
	})
	tree.OnActivate(func(p string) {
		if isPlaceholder(p) {
			return
		}
		if a.isTreeDir(p) {
			a.toggleDir(p)
		} else {
			a.openFromTree(p, false)
		}
	})
	ui.WatchFunc(func() []string {
		return selectedTreeRows(items(), children, a.treeOpen)
	}, func(rows, _ []string) {
		f.rows = rows
		if anchor != "" {
			if a.reveal == "" {
				if i := slices.Index(f.rows, anchor); i >= 0 {
					tree.ScrollTo(i, style.Start)
				}
			}
			anchor = ""
		}
		if i := slices.Index(f.rows, a.reveal); i >= 0 && a.reveal != "" {
			f.selected.Set(a.reveal)
			tree.ScrollTo(i, style.Center)
			a.reveal = ""
		}
		a.treeRow = slices.Index(f.rows, f.selected.Peek())
	}, nil)
	ui.Effect(func() { a.treeRow = slices.Index(f.rows, f.selected.Get()) })
}

// The chosen row is already visible, so opening it need not reposition the tree.
// Opening activates the tab, which would otherwise reveal the file in
// the tree (expand, rebuild, and scroll it to the centre) from inside
// the open; suppress that reveal for the duration, because clearing
// a.reveal afterwards is too late: the rebuild it triggers has
// already run by then.
func (a *App) openFromTree(path string, preview bool) {
	a.git.diffSeq++
	a.suppressReveal++
	if preview {
		a.previewOpen(path)
	} else {
		a.userOpen(path)
	}
	a.suppressReveal--
	if a.filter.selected != nil {
		a.filter.selected.Set(path)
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
	if a.treeOpen.Has(p) {
		a.treeOpen.Delete(p)
	} else {
		a.treeOpen.Add(p)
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
	switch {
	case strings.HasSuffix(p, entrySuffix):
		if a.createEntry != nil && p == a.createEntry.dir+entrySuffix {
			a.entryPanel()
		}
		return
	case strings.HasSuffix(p, loadingSuffix):
		ui.Row().Style(style.Height(a.sidebarRowHeight), style.Align(style.Center)).Children(func() {
			ui.Text(locales.MsgLoading()).Style(style.TextColor(mutedColor), style.FontSize(a.sidebarFontSize))
		})
		return
	case strings.HasSuffix(p, errorSuffix):
		dir := strings.TrimSuffix(p, errorSuffix)
		msg := "Could not read this folder"
		if d := a.dirs[dir]; d != nil && d.err != nil {
			msg += ": " + describeErr(d.err)
		}
		ui.Row().Style(style.Height(a.sidebarRowHeight), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(msg).Style(style.TextColor(errColor), style.FontSize(a.sidebarFontSize), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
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
	row := ui.Row().Style(style.Grow(1), style.Height(a.sidebarRowHeight), style.Align(style.Center), style.Gap(6))
	row.Children(func() {
		if a.renameEntry != nil && a.renameEntry.path == p {
			ui.Dynamic(func() { treeIcon(name, e.Dir, a.treeOpen.Has(p), a.sidebarIconSize()) })
			a.renameField(a.renameEntry)
			return
		}
		if isWorkspaceRoot {
			ui.Dynamic(func() { symbolIcon(icons.Related, a.sidebarIconSize(), colors().Muted) })
		} else {
			ui.Dynamic(func() { treeIcon(name, e.Dir, a.treeOpen.Has(p), a.sidebarIconSize()) })
		}
		t := ui.Text(name).Style(style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1), style.FontSize(a.sidebarFontSize)).TruncateMiddle()
		if dim {
			t.Style(style.TextColor(dimColor))
		}
		if isWorkspaceRoot {
			t.Style(style.FontWeight(500))
		}
		if e.Link {
			t.Style(style.Italic(true))
			symbolIcon(icons.Link, 11, colors().Dim)
		}
		if d := a.docs[p]; d != nil && d.gone {
			t.Style(style.Strikethrough(true))
		}
		if rel, err := filepath.Rel(a.git.root, p); err == nil && a.git.root != "" && !isWorkspaceRoot && (a.cfg == nil || a.cfg.Modules.GitEnabled()) {
			status := a.git.decor[filepath.Join(a.git.root, rel)]
			// A row hiding nested files marks their changes as a folder marks
			// those inside it: with a dot, since the row is not what changed.
			hidden := byte(0)
			if status == 0 && !e.Dir {
				hidden = a.nestedStatus(p)
			}
			if status != 0 || hidden != 0 {
				ui.Box().Style(style.Grow(1))
				ui.Row().Style(style.NoShrink(true)).Children(func() {
					switch {
					case e.Dir:
						ui.Box().Style(style.Width(5), style.Height(5), style.Radius(3), style.Background(a.gitStatusColor(status)))
					case status != 0:
						ui.Text(string(status)).Style(style.FontSize(11), style.TextColor(a.gitStatusColor(status)))
					default:
						ui.Box().Style(style.Width(5), style.Height(5), style.Radius(3), style.Background(a.gitStatusColor(hidden)))
					}
				})
			}
		}
	})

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
		if !isWorkspaceRoot {
			m.Item(locales.MsgRenameEllipsis()).OnClick(func() {
				a.beginRename(p)
			})
		}
		m.Item(locales.Copy()).OnClick(func() {
			a.copyFile(p)
		})
		m.Item(locales.MsgCopyPath()).OnClick(func() {
			a.copyText(p)
		})
		if runtime.GOOS == "darwin" && !isWorkspaceRoot && !e.Dir {
			m.Item(locales.QuickLook()).OnClick(func() {
				if err := a.host.PreviewItem(p); err != nil {
					a.fail(locales.MsgCouldNotPreviewFile() + err.Error())
				}
			})
		}
		m.Item(showInFolderLabel()).OnClick(func() {
			mygo.Shell.ShowItemInFolder(p)
		})
		if !e.Dir {
			m.Item(locales.MsgOpenWithExternalEditor()).OnClick(func() {
				if err := mygo.Shell.OpenPath(p); err != nil {
					a.fail(locales.MsgCouldNotOpen() + filepath.Base(p) + ": " + err.Error())
				}
			})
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
		if !isWorkspaceRoot {
			m.Item(locales.MoveToTrash()).OnClick(func() {
				a.requestTrash(p)
			})
		}
	})
	if e.Dir {
		nativeOver, localOver := ui.NewSignal(false), ui.NewSignal(false)
		row.OnFileDrop(func(paths []string) { a.copyInto(p, paths) })
		row.OnDrop(func(v *tabDrag, _ ui.Point) {
			if v.from == nil && v.change == nil {
				a.copyInto(p, []string{v.path})
			}
		})
		row.OnDragOver(func(v *tabDrag, over bool) { localOver.Set(over && v.from == nil && v.change == nil) })
		row.OnFileDragOver(nativeOver.Set)
		row.Style(style.Dynamic(func() style.Attr {
			if nativeOver.Get() || localOver.Get() {
				return style.Background(colors().DropZone)
			}
			return style.Of()
		}))
		row.OnClick(func() {
			a.filter.selected.Set(p)
			a.toggleDir(p)
		})
	} else {
		row.OnClick(func() { a.openFromTree(p, true) })
		row.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerRelease && ev.Button == 0 && ev.Clicks == 2 {
				a.openFromTree(p, true)
				a.focus.preview = ""
			}
		})
	}
	row.Drag(&tabDrag{path: p})
}

func (a *App) dirError(dir string, err error) {
	ui.Column().Style(style.Padding(8, 12), style.Gap(6)).Children(func() {
		ui.Text(locales.MsgCouldNotReadThisFolder() + describeErr(err)).Style(style.TextColor(errColor))
		ui.Button(locales.Retry()).OnClick(func() {
			a.retryDir(dir)
		})
	})
}
