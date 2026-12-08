package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/i18n"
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
	d := a.dirs[dir]
	switch {
	case d == nil || d.loading || (!d.loaded && d.err == nil):
		m.Item(locales.MsgLoading()).Disabled(true)
		return
	case d.err != nil:
		m.Item(jumpBarText("jumpFolderError")).Disabled(true).Tooltip(describeErr(d.err))
		if m.Item(locales.Retry()).Chosen() {
			a.loadDir(dir)
		}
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
			ui.Row(x.Context).Gap(6).AlignItems(ui.Center).Children(func() {
				if e.Dir {
					folderGlyph(x.Context, false, 13)
				} else {
					fileIcon(x.Context, e.Name, 13)
				}
				ui.Text(x.Context, e.Name).FontSize(13).TextColor(x.Text).SingleLine().Ellipsis("…")
				if e.Dir && onPath {
					symbolIcon(x.Context, icons.Check, 13, x.Text)
				}
			})
		}
		if e.Dir {
			it := m.Submenu(e.Name, func(m *ui.Menu) { a.jumpFilesMenu(m, g, p, current) }).ID(p).Content(content)
			if it.Highlighted() {
				a.requestJumpDir(p)
			}
		} else if m.Item(e.Name).ID(p).Checked(onPath).Content(content).Chosen() && p != current {
			g.jumpFilesDirect = false
			a.jumpToFile(g, p)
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
				it := m.Submenu(a.workspaceFolderLabel(root), func(m *ui.Menu) {
					a.jumpFilesMenu(m, g, root, current)
				}).ID(root).Content(func(x ui.MenuItemContent) {
					ui.Row(x.Context).Gap(6).AlignItems(ui.Center).Children(func() {
						folderGlyph(x.Context, false, 13)
						ui.Text(x.Context, a.workspaceFolderLabel(root)).FontSize(13).TextColor(x.Text).SingleLine().Ellipsis("…")
						if root == s.id.path {
							symbolIcon(x.Context, icons.Check, 13, x.Text)
						}
					})
				})
				if it.Highlighted() {
					a.requestJumpDir(root)
				}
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
		it := m.Item(s.Name).ID(fmt.Sprint(j, ":", s.Name)).Checked(j == current).Content(func(x ui.MenuItemContent) {
			ui.Row(x.Context).Gap(6).AlignItems(ui.Center).Children(func() {
				symbolCrumbIcon(x.Context, s, 14)
				ui.Text(x.Context, s.Name).FontSize(13).TextColor(x.Text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			})
		})
		if it.Chosen() {
			a.observeFocusedGroup(g)
			a.openOutlineSymbol(j)
			if st := a.activeEditor(); st != nil {
				a.focusEditor = st
			}
		}
	}
}

func symbolCrumbIcon(c *ui.Context, s lsp.DocumentSymbol, size float32) {
	kind, color := symbolKind(c, s.Kind)
	ui.Box(c).Size(size, size).Radius(3).Shrink(0).Background(color.Alpha(0.16)).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		// The kind letter's line box leaves room under it for a descent
		// that letters don't have; a small bottom margin puts the glyph
		// back in the square's middle.
		ui.Text(c, kind).FontSize(size-5).Bold().TextColor(color).SingleLine().Margin(0, 0, 2, 0)
	})
}

func jumpBarCrumb(c *ui.Context, s jumpSegment, width float32, open *bool, modified, preview bool, button bool) ui.Element {
	tip := s.name
	if s.id.kind == jumpRoot {
		tip = s.id.path
	}
	key := c.Key(s.id)
	var crumb ui.Element
	if button {
		crumb = ui.ButtonBase(key)
		if crumb.Hovered() || crumb.Pressed() || open != nil && *open {
			crumb.Background(colors(c).Pill)
		}
	} else {
		crumb = ui.Row(key)
	}
	crumb.Label(s.name).Tooltip(tip).Size(width, jumpBarHitSize).Padding(0, 3).Radius(4).Shrink(0).AlignItems(ui.Center).ClipX()
	crumb.Children(func() {
		ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).MinWidth(0).Children(func() {
			pal := colors(c)
			switch s.id.kind {
			case jumpRoot, jumpDir:
				folderGlyph(c, false, 13)
			case jumpFile:
				fileIcon(c, s.name, 13)
			case jumpAncestor, jumpCurrent:
				if s.hasIcon() {
					symbolCrumbIcon(c, s.symbol, 13)
				}
			}
			color := pal.Text
			if s.id.kind <= jumpDir || !s.hasIcon() {
				color = pal.Muted
			}
			t := ui.Text(c, s.name).FontSize(12).TextColor(color).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			if s.id.kind == jumpFile {
				t.TruncateMiddle()
				if preview {
					t.Italic()
				}
				if modified {
					ui.Text(c, "●").FontSize(9).TextColor(c.Theme().Accent).Shrink(0)
				}
			}
		})
	})
	return crumb
}

func (a *App) jumpBarPath(c *ui.Context, g *group, segments []jumpSegment, layout []jumpBarSlot, tab string, modified bool) {
	p := tabPath(tab)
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
	menuOpen := false
	if file < 0 || len(layout) == 0 {
		g.jumpFiles = false
	}
	if !g.jumpFiles {
		g.jumpFilesDirect = false
	}
	if current < 0 || len(layout) == 0 {
		if g.jumpSymbols {
			a.closeJumpSymbolPicker(g, false)
		}
	}
	ui.Row(c.Key(tab)).Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).ClipX().Children(func() {
		for i, slot := range layout {
			if i != 0 {
				symbolIcon(c, icons.Chevron, 9, colors(c).Dim)
			}
			hasFile := file >= slot.start && file < slot.end
			hasCurrent := current >= slot.start && current < slot.end
			s := segments[slot.start]
			var anchor ui.Element
			if slot.overflow {
				hidden := segments[slot.start:slot.end]
				anchor = ui.ButtonBase(c.Key(struct{ overflow jumpSegmentID }{s.id})).Label("Jump Bar overflow").Size(slot.width, jumpBarHitSize).
					Radius(jumpBarHitSize / 2).Center().Shrink(0).Background(colors(c).Pill)
				anchor.Children(func() { symbolIcon(c, icons.Ellipsis, 14, colors(c).Muted) })
				open := ui.Local(anchor, "open", func() bool { return false })
				if hasFile {
					open = &g.jumpFiles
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
							if m.Item(segment.name).ID(id).Chosen() {
								a.openJumpSymbolPicker(g)
							}
						case segment.id.kind == jumpFile && slot.start+j != file:
							m.Item(segment.name).ID(id).Disabled(true)
						default:
							item := m.Submenu(segment.name, func(m *ui.Menu) { a.jumpSegmentMenu(m, g, segment, p, false) }).ID(id)
							if item.Highlighted() {
								switch segment.id.kind {
								case jumpRoot:
									if len(a.workspaceFolders) <= 1 || !a.isWorkspaceFolder(segment.id.path) {
										a.requestJumpDir(segment.id.path)
									}
								case jumpDir, jumpFile:
									a.requestJumpDir(filepath.Dir(segment.id.path))
								}
							}
						}
					}
				}, ui.PopoverMenuButtonOptions{Open: open, Panel: jumpBarMenuPanel})
				menuOpen = menuOpen || *open
			} else {
				var open *bool
				if hasFile {
					open = &g.jumpFiles
				} else if hasCurrent {
					open = &g.jumpSymbols
				}
				anchor = jumpBarCrumb(c, s, slot.width, open, modified, g.preview == p, s.id.kind != jumpFile || hasFile)
				if hasCurrent {
					if anchor.Clicked() {
						if g.jumpSymbols {
							a.closeJumpSymbolPicker(g, false)
						} else {
							a.openJumpSymbolPicker(g)
						}
					}
				} else if s.id.kind != jumpFile || hasFile {
					if open == nil {
						open = ui.Local(anchor, "open", func() bool { return false })
						if *open {
							anchor.Background(colors(c).Pill)
						}
					}
					wasOpen := *open
					anchor.PopoverMenuButton(func(m *ui.Menu) {
						a.jumpSegmentMenu(m, g, s, p, true)
					}, ui.PopoverMenuButtonOptions{Open: open, Panel: jumpBarMenuPanel})
					menuOpen = menuOpen || *open
					if hasFile && (anchor.Clicked() || !wasOpen && *open) && g.pendingPreview != nil {
						a.userActivateIn(g, tab)
					}
				}
				if s.id.kind == jumpFile {
					if d := a.docs[p]; !a.showsTabBar(g) && d != nil {
						anchor.ContextMenu(func(m *ui.Menu) {
							a.tabFileMenu(c, m, tab, d, nil)
							if m.Item(commandLabel("tab.close")).Chosen() {
								a.closeTab(g, tab)
							}
							if hasFile && g.preview == tab && m.Item(commandLabel("tab.keepPreview")).Chosen() {
								a.pinPreview(g, tab)
							}
						})
					}
					if hasFile && anchor.DoubleClicked() && g.preview == p {
						a.pinPreview(g, p)
					}
				}
			}
			if hasCurrent && g.jumpSymbols {
				a.jumpSymbolPickerPopover(c, g, anchor)
			}
		}
	})
	g.jumpPathMenu = menuOpen
	g.jumpSymbolPath = symbolPath
}

func jumpBarMenuPanel(panel ui.Element) {
	popoverMenuPanel(panel)
	panel.MaxHeightPercent(70)
}

func (a *App) jumpSymbolPickerPopover(c *ui.Context, g *group, anchor ui.Element) {
	viewport := c.Root().Bounds()
	bounds := anchor.Bounds()
	popoverRoom := jumpSymbolPopoverRoom(viewport, bounds)
	width := min(460, max(240, viewport.W-20))
	popover := ui.Popover(c, anchor, &g.jumpSymbols, func() { a.jumpSymbolPicker(c, g, width, popoverRoom) })
	shift := min(0, viewport.X+viewport.W-bounds.X-width-12)
	popover.Margin(4, 0, 0, shift)
	if popover.Dismissed() {
		a.closeJumpSymbolPicker(g, false)
	}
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
	g.jumpSymbolList = ui.ListState{}
	g.jumpSymbolListQuery = ""
	g.jumpSymbolListSelection = -1
	g.jumpSymbols = true
}

func (a *App) closeJumpSymbolPicker(g *group, restoreEditor bool) {
	if g == nil {
		return
	}
	g.jumpSymbols = false
	g.jumpSymbolFilter = ""
	g.jumpSymbolSelection = -1
	g.jumpSymbolList = ui.ListState{}
	g.jumpSymbolListQuery = ""
	g.jumpSymbolListSelection = -1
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

func (a *App) jumpSymbolPicker(c *ui.Context, g *group, width, maxHeight float32) {
	matches := a.jumpSymbolMatches(g.jumpSymbolFilter)
	if g.jumpSymbolListQuery != g.jumpSymbolFilter {
		g.jumpSymbolList = ui.ListState{}
		g.jumpSymbolListQuery = g.jumpSymbolFilter
		g.jumpSymbolListSelection = -1
	}
	selected := -1
	for row, index := range matches {
		if index == g.jumpSymbolSelection {
			selected = row
			break
		}
	}
	if selected < 0 && len(matches) > 0 {
		g.jumpSymbolSelection = matches[0]
		selected = 0
	}
	if len(matches) == 0 {
		g.jumpSymbolSelection = -1
	} else if g.jumpSymbolListSelection != g.jumpSymbolSelection {
		g.jumpSymbolList.ScrollIntoView(selected)
		g.jumpSymbolListSelection = g.jumpSymbolSelection
	}
	picker := ui.Column(c).Width(width).MaxHeight(maxHeight).Padding(8).Gap(6)
	picker.Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, outlineText("outlineTitle")).Bold().SingleLine().Shrink(0)
			ui.Text(c, filepath.Base(a.outline.shown.path)).FontSize(11).TextColor(colors(c).Muted).SingleLine().Shrink(1)
			ui.Box(c).Grow(1)
			ui.Text(c, fmt.Sprint(len(a.outline.symbols))).FontSize(11).TextColor(colors(c).Dim).SingleLine().Shrink(0)
		})
		ui.TextInput(c, &g.jumpSymbolFilter).Label(outlineText("filterSymbols")).Placeholder(outlineText("filterSymbols")).FillWidth().Shrink(0).AutoFocus().
			OnSubmit(func() { a.chooseJumpSymbol(g, g.jumpSymbolSelection) })
		if len(matches) == 0 {
			ui.Text(c, outlineText("noMatchingSymbols")).TextColor(colors(c).Muted).FontSize(12).Padding(6, 10).FillWidth()
			return
		}
		listHeight := min(float32(len(matches))*36, 440)
		ui.List(c, &g.jumpSymbolList, len(matches)).ItemKey(func(i int) any { return matches[i] }).FillWidth().Height(listHeight).MaxHeight(440).Shrink(1).Label(outlineText("outlineTitle")).Rows(func(item ui.ListRow) {
			c := item.Context
			i := matches[item.Index]
			s := a.outline.symbols[i]
			kind, color := symbolKind(c, s.Kind)
			row := ui.ButtonBase(c.Key(fmt.Sprint("jump-symbol-", i))).FillWidth().Padding(4, 6, 4, 6+float32(min(s.Depth, 8))*14).Radius(5).
				Label(fmt.Sprintf("%s, line %d", s.Name, s.Position.Line+1))
			if i == g.jumpSymbolSelection {
				row.Background(colors(c).SelectedRow)
			} else if row.Hovered() {
				row.Background(colors(c).Pill)
			}
			row.OnClick(func() { a.chooseJumpSymbol(g, i) })
			row.OnShortcut(0, ui.KeyEnter, func() { a.chooseJumpSymbol(g, g.jumpSymbolSelection) })
			row.Children(func() {
				ui.Row(c).FillWidth().Gap(7).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Size(16, 16).Radius(4).Shrink(0).Background(color.Alpha(0.16)).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						ui.Text(c, kind).FontSize(10).Bold().TextColor(color).SingleLine()
					})
					ui.Text(c, s.Name).FontSize(12).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
					if s.Detail != "" && !strings.Contains(s.Detail, "\n") && !callableKind(s.Kind) {
						ui.Text(c, s.Detail).FontSize(11).TextColor(colors(c).Dim).SingleLine().Ellipsis("…").MinWidth(0).Shrink(100)
					}
					ui.Box(c).Grow(1)
					ui.Text(c, fmt.Sprint(s.Position.Line+1)).FontSize(10).TextColor(colors(c).Dim).SingleLine().Shrink(0)
				})
			})
		})
	})
	if picker.Shortcut(0, ui.KeyEscape) {
		a.closeJumpSymbolPicker(g, true)
	}
}
