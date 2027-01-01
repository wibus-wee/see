package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"see/internal/lsp"
	"see/locales"
)

// symbolPath is the symbols around symbol i, outermost first and i last,
// as indexes of the flattened list.
func symbolPath(symbols []lsp.DocumentSymbol, i int) []int {
	if i < 0 || i >= len(symbols) {
		return nil
	}
	path := []int{i}
	for j := i - 1; j >= 0 && symbols[path[0]].Depth > 0; j-- {
		if symbols[j].Depth < symbols[path[0]].Depth {
			path = append([]int{j}, path...)
		}
	}
	return path
}

// symbolChildren is the symbols directly inside symbol parent, or the top
// level ones for -1.
func symbolChildren(symbols []lsp.DocumentSymbol, parent int) []int {
	var out []int
	depth := 0
	if parent >= 0 {
		depth = symbols[parent].Depth + 1
	}
	for j := parent + 1; j < len(symbols) && symbols[j].Depth >= depth; j++ {
		if symbols[j].Depth == depth {
			out = append(out, j)
		}
	}
	return out
}

// jumpSymbolsShown reports whether the outline holds the symbols of g's
// document, as the jump bar shows them only for the focused editor.
func (a *App) jumpSymbolsShown(g *group, p string) bool {
	o := &a.outline
	return g == a.focus && g.eds[g.active] != nil && !isMarkdownTab(g.active) && o.shown.path == p && o.shown.doc == a.docs[p] && len(o.symbols) > 0
}

type jumpSegmentKind uint8

const (
	jumpRoot jumpSegmentKind = iota
	jumpDir
	jumpFile
	jumpAncestor
	jumpCurrent
)

type jumpSegmentID struct {
	kind        jumpSegmentKind
	path        string
	doc         *doc
	declaration lsp.Range
	position    lsp.Position
	depth       int
	name        string
}

type jumpSegment struct {
	id           jumpSegmentID
	name         string
	optionalRoot bool
	symbol       lsp.DocumentSymbol
}

func (s jumpSegment) hasIcon() bool {
	return s.id.kind < jumpAncestor || s.symbol.Name != ""
}

func (a *App) jumpBarSegments(g *group, p string) []jumpSegment {
	if d := a.docs[p]; d != nil && d.untitled {
		return []jumpSegment{{id: jumpSegmentID{kind: jumpFile, path: p, doc: d}, name: d.name}}
	}
	p = filepath.Clean(p)
	root := a.workspaceRootForPath(p)
	var segments []jumpSegment
	switch {
	case root != "":
		root = filepath.Clean(root)
		segments = append(segments, jumpSegment{
			id:   jumpSegmentID{kind: jumpRoot, path: root},
			name: a.workspaceFolderLabel(root), optionalRoot: len(a.workspaceFolders) <= 1,
		})
		var dirs []string
		for dir := filepath.Dir(p); dir != root && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			dirs = append(dirs, dir)
		}
		for i := len(dirs) - 1; i >= 0; i-- {
			segments = append(segments, jumpSegment{id: jumpSegmentID{kind: jumpDir, path: dirs[i]}, name: filepath.Base(dirs[i])})
		}
	case a.root != "":
		dir := filepath.Dir(p)
		segments = append(segments, jumpSegment{id: jumpSegmentID{kind: jumpRoot, path: dir}, name: tildePath(dir)})
	}
	segments = append(segments, jumpSegment{id: jumpSegmentID{kind: jumpFile, path: p}, name: filepath.Base(p)})
	if !a.jumpSymbolsShown(g, p) {
		return segments
	}
	if (g.jumpPathMenu || g.jumpSymbols) && len(g.jumpSymbolPath) != 0 {
		return append(segments, g.jumpSymbolPath...)
	}
	path := symbolPath(a.outline.symbols, a.currentSymbol())
	if len(path) == 0 {
		return append(segments, jumpSegment{
			id: jumpSegmentID{kind: jumpCurrent, path: p, doc: a.docs[p]}, name: outlineText("jumpNoSelection"),
		})
	}
	for k, i := range path {
		s := a.outline.symbols[i]
		kind := jumpAncestor
		if k == len(path)-1 {
			kind = jumpCurrent
		}
		segments = append(segments, jumpSegment{id: jumpSymbolID(kind, p, a.docs[p], s), name: s.Name, symbol: s})
	}
	return segments
}

func jumpSymbolID(kind jumpSegmentKind, p string, d *doc, s lsp.DocumentSymbol) jumpSegmentID {
	return jumpSegmentID{kind: kind, path: p, doc: d, declaration: s.Range, position: s.Position, depth: s.Depth, name: s.Name}
}

func jumpBarText(key string) string {
	return locales.Catalog.Format(i18n.Locale(), key, nil)
}

func (a *App) requestJumpDir(dir string) {
	d := a.dirs[dir]
	if d == nil || (!d.loaded && !d.loading && d.err == nil) {
		a.loadDir(dir)
	}
}

func (a *App) jumpFilesMenu(m *ui.Menu, g *group, dir, current string) {
	m.MaxWidth(320)
	a.dirsRevision.Get()
	d := a.dirs[dir]
	switch {
	case d == nil || d.loading || (!d.loaded && d.err == nil):
		m.Item(locales.MsgLoading()).Disabled(true)
		return
	case d.err != nil:
		m.Item(jumpBarText("jumpFolderError")).Disabled(true).Tooltip(describeErr(d.err))
		m.Item(locales.Retry()).OnClick(func() {
			a.loadDir(dir)
		})
		return
	}
	hasEntries := false
	for _, e := range d.entries {
		p := e.Path
		onPath := p == current || e.Dir && strings.HasPrefix(current, p+string(filepath.Separator))
		if !onPath && (a.hiddenPath(p) || a.isWorkspaceFolder(p)) {
			continue
		}
		hasEntries = true
		content := func(x ui.MenuItemContent) {
			if e.Dir {
				ui.Watch(x.Highlighted.Get, func(highlighted, _ bool) {
					if highlighted {
						a.requestJumpDir(p)
					}
				})
			}
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				if e.Dir {
					folderGlyph(false, 13)
				} else {
					fileIcon(e.Name, 13)
				}
				ui.Text(e.Name).Style(style.FontSize(13), style.SingleLine(true), style.Ellipsis("…"))
				if e.Dir && onPath {
					symbolIcon(icons.Check, 13, textColor())
				}
			})
		}
		if e.Dir {
			m.Submenu(e.Name, func(m *ui.Menu) { a.jumpFilesMenu(m, g, p, current) }).ID(p).Content(content)
		} else {
			m.Item(e.Name).ID(p).Checked(onPath).Content(content).OnClick(func() {
				if p != current {
					g.jumpFilesDirect = false
					a.jumpToFile(g, p)
				}
			})
		}
	}
	if !hasEntries {
		m.Item(jumpBarText("jumpFolderEmpty")).Disabled(true)
	}
}

func (a *App) jumpSegmentMenu(m *ui.Menu, g *group, s jumpSegment, current string, direct bool) {
	switch s.id.kind {
	case jumpRoot:
		if len(a.workspaceFolders) > 1 && a.isWorkspaceFolder(s.id.path) {
			for _, folder := range a.workspaceFolders {
				root := folder.Path
				m.Submenu(a.workspaceFolderLabel(root), func(m *ui.Menu) {
					a.jumpFilesMenu(m, g, root, current)
				}).ID(root).Content(func(x ui.MenuItemContent) {
					ui.Watch(x.Highlighted.Get, func(highlighted, _ bool) {
						if highlighted {
							a.requestJumpDir(root)
						}
					})
					ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
						folderGlyph(false, 13)
						ui.Text(a.workspaceFolderLabel(root)).Style(style.FontSize(13), style.SingleLine(true), style.Ellipsis("…"))
						if root == s.id.path {
							symbolIcon(icons.Check, 13, textColor())
						}
					})
				})
			}
		} else {
			if direct {
				a.requestJumpDir(s.id.path)
			}
			a.jumpFilesMenu(m, g, s.id.path, current)
		}
	case jumpDir, jumpFile:
		dir := filepath.Dir(s.id.path)
		if direct {
			a.requestJumpDir(dir)
		}
		a.jumpFilesMenu(m, g, dir, current)
	case jumpAncestor:
		for i, symbol := range a.outline.symbols {
			if jumpSymbolID(jumpAncestor, current, a.docs[current], symbol) != s.id {
				continue
			}
			path := symbolPath(a.outline.symbols, i)
			parent := -1
			if len(path) > 1 {
				parent = path[len(path)-2]
			}
			a.jumpSymbolsMenu(m, g, parent, i)
			return
		}
		m.Item(outlineText("outlineEmpty")).Disabled(true)
	}
}

func (a *App) jumpToFile(g *group, p string) {
	a.observeFocusedGroup(g)
	if here, ok := a.here(); ok {
		a.hist.Push(here)
	}
	a.cancelNav()
	a.recordSourceOpen(a.openIn(g, p, goTo{}))
	if st := a.activeEditor(); st != nil {
		a.focusEditor = st
	}
}

// jumpSymbolsMenu lists the symbols inside parent, current checked.
func (a *App) jumpSymbolsMenu(m *ui.Menu, g *group, parent, current int) {
	o := &a.outline
	for _, j := range symbolChildren(o.symbols, parent) {
		s := o.symbols[j]
		it := m.Item(s.Name).ID(fmt.Sprint(j, ":", s.Name)).Checked(j == current).Content(func(ui.MenuItemContent) {
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				symbolCrumbIcon(s, 14)
				ui.Text(s.Name).Style(style.FontSize(13), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
			})
		})
		it.OnClick(func() {
			g.jumpPathMenu = false
			a.observeFocusedGroup(g)
			a.openOutlineSymbol(j)
			if st := a.activeEditor(); st != nil {
				a.focusEditor = st
			}
		})
	}
}

func symbolCrumbIcon(s lsp.DocumentSymbol, size float32) {
	kind, color := symbolKind(s.Kind)
	ui.Box().Style(style.Width(size), style.Height(size), style.Radius(3), style.NoShrink(true), style.Background(color.Alpha(0.16)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		// The kind letter's line box leaves room under it for a descent
		// that letters don't have; a small bottom margin puts the glyph
		// back in the square's middle.
		ui.Text(kind).Style(style.FontSize(size-5), style.FontWeight(style.Bold), style.TextColor(color), style.SingleLine(true), style.Margin(0, 0, 2, 0))
	})
}

func jumpBarCrumb(s jumpSegment, width float32, open *ui.Signal[bool], modified, preview bool, button bool) ui.Element {
	tip := s.name
	if s.id.kind == jumpRoot {
		tip = s.id.path
	}
	var crumb ui.Element
	if button {
		crumb = ui.ButtonBase().Style(pressBackground(pillColor), style.Dynamic(func() style.Attr {
			if open != nil && open.Get() {
				return style.Background(pillColor)
			}
			return style.Of()
		}))
	} else {
		crumb = ui.Row()
	}
	crumb.Key(s.id).Label(s.name).Tooltip(tip).Style(style.Width(width), style.Height(jumpBarHitSize), style.Padding(0, 3), style.Radius(4), style.Shrink(0), style.Align(style.Center), style.Overflow(style.ClipX))
	crumb.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(4), style.Align(style.Center), style.MinWidth(0)).Children(func() {
			pal := colors()
			switch s.id.kind {
			case jumpRoot, jumpDir:
				folderGlyph(false, 13)
			case jumpFile:
				fileIcon(s.name, 13)
			case jumpAncestor, jumpCurrent:
				if s.hasIcon() {
					symbolCrumbIcon(s.symbol, 13)
				}
			}
			color := pal.Text
			if s.id.kind <= jumpDir || !s.hasIcon() {
				color = pal.Muted
			}
			t := ui.Text(s.name).Style(style.FontSize(12), style.TextColor(color), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
			if s.id.kind == jumpFile {
				t.TruncateMiddle()
				if preview {
					t.Style(style.Italic(true))
				}
				if modified {
					ui.Text("●").Style(style.FontSize(9), style.TextColor(style.Palette.Accent), style.NoShrink(true))
				}
			}
		})
	})
	return crumb
}

// jumpMenuKey names one jump bar menu button: a crumb, or the overflow pill.
type jumpMenuKey struct {
	overflow bool
	id       jumpSegmentID
}

// jumpMenuSignal returns the menu-open signal for key, kept for the group so
// a redraw while the menu is open does not close it or forget its contents.
func (g *group) jumpMenuSignal(key jumpMenuKey) *ui.Signal[bool] {
	if g.jumpMenuSignals == nil {
		g.jumpMenuSignals = map[jumpMenuKey]*ui.Signal[bool]{}
	}
	if s := g.jumpMenuSignals[key]; s != nil {
		return s
	}
	s := ui.NewSignal(false)
	g.jumpMenuSignals[key] = s
	return s
}

func (a *App) jumpBarPath(g *group, segments []jumpSegment, layout []jumpBarSlot, tab string, modified bool) {
	p := tabPath(tab)
	if g.jumpFilesMenu == nil {
		g.jumpFilesMenu = ui.NewSignal(g.jumpFiles)
	}
	if g.jumpSymbolsMenu == nil {
		g.jumpSymbolsMenu = ui.NewSignal(g.jumpSymbols)
	}
	ui.Watch(g.jumpFilesMenu.Get, func(open, _ bool) {
		g.jumpFiles = open
		if !open {
			g.jumpFilesDirect = false
		}
	})
	file, current := -1, -1
	var symbolPath []jumpSegment
	for i, s := range segments {
		switch s.id.kind {
		case jumpFile:
			if d := a.docs[p]; d == nil || !d.untitled {
				file = i
			}
		case jumpAncestor, jumpCurrent:
			symbolPath = append(symbolPath, s)
			if s.id.kind == jumpCurrent {
				current = i
			}
		}
	}
	pathMenus := make([]*ui.Signal[bool], 0, len(layout))
	usedMenus := map[jumpMenuKey]bool{}
	if file < 0 || len(layout) == 0 {
		g.jumpFiles = false
	}
	if !g.jumpFiles {
		g.jumpFilesDirect = false
	}
	if current < 0 || len(layout) == 0 {
		ui.Watch(g.jumpSymbolsMenu.Get, func(open, _ bool) {
			if open {
				a.closeJumpSymbolPicker(g, false)
			}
		})
	}
	ui.Row().Key(tab).Style(style.Gap(2), style.Align(style.Center), style.Shrink(1), style.MinWidth(0), style.Overflow(style.ClipX)).Children(func() {
		for i, slot := range layout {
			if i != 0 {
				symbolIcon(icons.Chevron, 9, colors().Dim)
			}
			hasFile := file >= slot.start && file < slot.end
			hasCurrent := current >= slot.start && current < slot.end
			s := segments[slot.start]
			var anchor ui.Element
			if slot.overflow {
				hidden := segments[slot.start:slot.end]
				anchor = ui.ButtonBase().Key(struct{ overflow jumpSegmentID }{s.id}).Label("Jump Bar overflow").Style(style.Width(slot.width), style.Height(jumpBarHitSize), style.Radius(jumpBarHitSize/2), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(colors().Pill))
				anchor.Children(func() { symbolIcon(icons.Ellipsis, 14, colors().Muted) })
				var open *ui.Signal[bool]
				if hasFile {
					open = g.jumpFilesMenu
				} else {
					key := jumpMenuKey{overflow: true, id: s.id}
					open = g.jumpMenuSignal(key)
					usedMenus[key] = true
				}
				anchor.PopoverMenuButton(func(m *ui.Menu) {
					if hasFile && g.jumpFilesDirect {
						a.jumpSegmentMenu(m, g, segments[file], p, true)
						return
					}
					for j, segment := range hidden {
						id := fmt.Sprint(segment.id.kind, ":", segment.id.path, ":", segment.id.declaration, ":", segment.id.position, ":", segment.id.depth, ":", segment.id.name)
						switch {
						case segment.id.kind == jumpCurrent:
							m.Item(segment.name).ID(id).OnClick(func() {
								a.openJumpSymbolPicker(g)
							})
						case segment.id.kind == jumpFile && slot.start+j != file:
							m.Item(segment.name).ID(id).Disabled(true)
						default:
							m.Submenu(segment.name, func(m *ui.Menu) { a.jumpSegmentMenu(m, g, segment, p, false) }).ID(id)
							a.requestJumpSegment(segment)
						}
					}
				}, ui.PopoverMenuButtonOptions{Open: open, Panel: jumpBarMenuPanel()})
				pathMenus = append(pathMenus, open)
			} else {
				var open *ui.Signal[bool]
				if hasFile {
					open = g.jumpFilesMenu
				} else if hasCurrent {
					open = g.jumpSymbolsMenu
				}
				anchor = jumpBarCrumb(s, slot.width, open, modified, g.preview == p, s.id.kind != jumpFile || hasFile)
				if hasCurrent {
					anchor.OnClick(func() {
						if g.jumpSymbols {
							a.closeJumpSymbolPicker(g, false)
						} else {
							a.openJumpSymbolPicker(g)
						}
					})
				} else if s.id.kind != jumpFile || hasFile {
					if open == nil {
						key := jumpMenuKey{id: s.id}
						open = g.jumpMenuSignal(key)
						usedMenus[key] = true
					}
					anchor.PopoverMenuButton(func(m *ui.Menu) {
						a.jumpSegmentMenu(m, g, s, p, true)
					}, ui.PopoverMenuButtonOptions{Open: open, Panel: jumpBarMenuPanel()})
					pathMenus = append(pathMenus, open)
				}
				if s.id.kind == jumpFile {
					if d := a.docs[p]; !a.showsTabBar(g) && d != nil {
						anchor.ContextMenu(func(m *ui.Menu) {
							a.tabFileMenu(m, tab, d, nil)
							m.Item(commandLabel("tab.close")).OnClick(func() {
								a.closeTab(g, tab)
							})
							if hasFile && g.preview == tab {
								m.Item(commandLabel("tab.keepPreview")).OnClick(func() { a.pinPreview(g, tab) })
							}
						})
					}
					if hasFile {
						anchor.OnPointer(func(ev ui.PointerEvent) {
							if ev.Kind == ui.PointerRelease && ev.Button == 0 {
								if g.pendingPreview != nil {
									a.userActivateIn(g, tab)
								}
								if ev.Clicks > 1 && g.preview == p {
									a.pinPreview(g, p)
								}
							}
						})
					}
				}
			}
			if hasCurrent {
				a.jumpSymbolPickerPopover(g, anchor)
			}
		}
	})
	for key := range g.jumpMenuSignals {
		if !usedMenus[key] {
			delete(g.jumpMenuSignals, key)
		}
	}
	ui.Effect(func() {
		open := false
		for _, signal := range pathMenus {
			shown := signal.Get()
			open = open || shown
		}
		g.jumpPathMenu = open
	})
	g.jumpSymbolPath = symbolPath
}

func (a *App) requestJumpSegment(segment jumpSegment) {
	switch segment.id.kind {
	case jumpRoot:
		if len(a.workspaceFolders) <= 1 || !a.isWorkspaceFolder(segment.id.path) {
			a.requestJumpDir(segment.id.path)
		}
	case jumpDir, jumpFile:
		a.requestJumpDir(filepath.Dir(segment.id.path))
	}
}

func jumpBarMenuPanel() style.Attr {
	return style.Of(popoverMenuPanel(), style.MaxHeight(style.Percent(70)))
}

func (a *App) jumpSymbolPickerPopover(g *group, anchor ui.Element) {
	c := ui.Current()
	ui.Popover(anchor, g.jumpSymbolsMenu, func(panel ui.Element) {
		viewport := c.Root().Bounds()
		width := min(460, max(240, viewport.W-20))
		a.jumpSymbolPicker(g, width, jumpSymbolPopoverRoom(viewport, anchor.Bounds()))
	})
	ui.Watch(g.jumpSymbolsMenu.Get, func(open, _ bool) {
		if !open && g.jumpSymbols {
			a.closeJumpSymbolPicker(g, true)
		}
	})
}

func jumpSymbolPopoverRoom(viewport, anchor ui.Rect) float32 {
	if viewport.H <= 0 {
		return 0
	}
	if anchor.H <= 0 {
		return max(0, viewport.H/2-4)
	}
	above := max(0, anchor.Y-viewport.Y)
	below := max(0, viewport.Y+viewport.H-anchor.Y-anchor.H)
	return max(0, max(above, below)-4)
}

func (a *App) openJumpSymbolPicker(g *group) {
	if g == nil || !a.jumpSymbolsShown(g, g.active) {
		return
	}
	g.jumpSymbolFilter = ""
	g.jumpSymbolSelection = a.currentSymbol()
	if g.jumpSymbolSelection < 0 {
		g.jumpSymbolSelection = 0
	}
	g.jumpSymbols = true
	if g.jumpSymbolsMenu != nil {
		g.jumpSymbolsMenu.Set(true)
	}
}

func (a *App) closeJumpSymbolPicker(g *group, restoreEditor bool) {
	if g == nil {
		return
	}
	g.jumpSymbols = false
	if g.jumpSymbolsMenu != nil {
		g.jumpSymbolsMenu.Set(false)
	}
	g.jumpSymbolFilter = ""
	g.jumpSymbolSelection = -1
	if restoreEditor && g == a.focus {
		a.focusEditor = g.eds[g.active]
	}
}

func (a *App) jumpSymbolMatches(query string) []int {
	query = strings.ToLower(strings.TrimSpace(query))
	var matches []int
	for i, s := range a.outline.symbols {
		if query == "" || strings.Contains(strings.ToLower(s.Name+" "+s.Detail), query) {
			matches = append(matches, i)
		}
	}
	return matches
}

func (a *App) moveJumpSymbolSelection(g *group, delta int) {
	matches := a.jumpSymbolMatches(g.jumpSymbolFilter)
	if len(matches) == 0 {
		g.jumpSymbolSelection = -1
		return
	}
	position := -1
	for i, index := range matches {
		if index == g.jumpSymbolSelection {
			position = i
			break
		}
	}
	if position < 0 {
		if delta < 0 {
			position = len(matches)
		} else {
			position = -1
		}
	}
	position = min(max(position+delta, 0), len(matches)-1)
	g.jumpSymbolSelection = matches[position]
}

func (a *App) chooseJumpSymbol(g *group, index int) {
	if g == nil || !slices.Contains(a.jumpSymbolMatches(g.jumpSymbolFilter), index) {
		return
	}
	a.observeFocusedGroup(g)
	a.closeJumpSymbolPicker(g, false)
	a.openOutlineSymbol(index)
	if st := a.activeEditor(); st != nil {
		a.focusEditor = st
	}
}

func (a *App) jumpSymbolPicker(g *group, width, maxHeight float32) {
	query := ui.NewSignal(g.jumpSymbolFilter)
	selected := ui.NewSignal(g.jumpSymbolSelection)
	matches := func() []int { return a.jumpSymbolMatches(query.Get()) }
	move := func(delta int) {
		a.moveJumpSymbolSelection(g, delta)
		selected.Set(g.jumpSymbolSelection)
	}
	picker := ui.Column().Style(style.Width(width), style.MaxHeight(maxHeight), style.Padding(8), style.Gap(6))
	picker.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(outlineText("outlineTitle")).Style(style.FontWeight(style.Bold), style.SingleLine(true), style.NoShrink(true))
			ui.Text(filepath.Base(a.outline.shown.path)).Style(style.FontSize(11), style.TextColor(mutedColor), style.SingleLine(true), style.Shrink(1))
			ui.Box().Style(style.Grow(1))
			ui.Text(fmt.Sprint(len(a.outline.symbols))).Style(style.FontSize(11), style.TextColor(dimColor), style.SingleLine(true), style.NoShrink(true))
		})
		ui.TextInput(query).OnChange(func() {
			g.jumpSymbolFilter = query.Peek()
			indices := matches()
			if len(indices) == 0 {
				g.jumpSymbolSelection = -1
			} else if !slices.Contains(indices, g.jumpSymbolSelection) {
				g.jumpSymbolSelection = indices[0]
			}
			selected.Set(g.jumpSymbolSelection)
		}).Placeholder(outlineText("filterSymbols")).OnSubmit(func() { a.chooseJumpSymbol(g, g.jumpSymbolSelection) }).
			Label(outlineText("filterSymbols")).Style(style.Width(style.Fill), style.NoShrink(true)).AutoFocus()
		ui.Show(func() bool { return len(matches()) == 0 }, func() {
			ui.Text(outlineText("noMatchingSymbols")).Style(style.TextColor(mutedColor), style.FontSize(12), style.Padding(6, 10), style.Width(style.Fill))
		})
		list := ui.List(matches, func(i int) int { return i }, func(i int, _ ui.ListRow) {
			s := a.outline.symbols[i]
			kind, color := symbolKind(s.Kind)
			row := ui.ButtonBase().Key(fmt.Sprint("jump-symbol-", i)).Style(style.Width(style.Fill), style.Padding(4, 6, 4, 6+float32(min(s.Depth, 8))*14), style.Radius(5)).
				Label(fmt.Sprintf("%s, line %d", s.Name, s.Position.Line+1))
			row.Style(hoverBackground(pillColor), style.Dynamic(func() style.Attr {
				if i == selected.Get() {
					return style.Background(func() style.Color { return colors().SelectedRow })
				}
				return style.Of()
			}))
			row.OnClick(func() { a.chooseJumpSymbol(g, i) })
			row.OnShortcut(0, ui.KeyEnter, func() { a.chooseJumpSymbol(g, g.jumpSymbolSelection) })
			row.Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(7), style.Align(style.Center)).Children(func() {
					ui.Box().Style(style.Width(16), style.Height(16), style.Radius(4), style.NoShrink(true), style.Background(color.Alpha(0.16)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						ui.Text(kind).Style(style.FontSize(10), style.FontWeight(style.Bold), style.TextColor(color), style.SingleLine(true))
					})
					ui.Text(s.Name).Style(style.FontSize(12), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
					if s.Detail != "" && !strings.Contains(s.Detail, "\n") && !callableKind(s.Kind) {
						ui.Text(s.Detail).Style(style.FontSize(11), style.TextColor(colors().Dim), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(100))
					}
					ui.Box().Style(style.Grow(1))
					ui.Text(fmt.Sprint(s.Position.Line+1)).Style(style.FontSize(10), style.TextColor(colors().Dim), style.SingleLine(true), style.NoShrink(true))
				})
			})
		}).RowHeight(36).Style(style.Width(style.Fill), style.Height(func() float32 { return min(float32(len(matches()))*36, 440) }), style.MaxHeight(440), style.Shrink(1)).Label(outlineText("outlineTitle"))
		g.jumpSymbolList = list
		ui.Watch(selected.Get, func(curr, _ int) {
			if row := slices.Index(matches(), curr); row >= 0 {
				list.ScrollTo(row, style.Center)
			}
		})
	})
	picker.OnShortcut(0, ui.KeyUp, func() { move(-1) })
	picker.OnShortcut(0, ui.KeyDown, func() { move(1) })
	picker.OnShortcut(0, ui.KeyEscape, func() { a.closeJumpSymbolPicker(g, true) })
}
