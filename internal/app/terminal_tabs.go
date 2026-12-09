package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"see/locales"
)

// termTabsBar is the row under the panel's views: a tab for every
// terminal, as Rex lists them, and the split and new-terminal actions.
func (a *App) termTabsBar() {
	tp := &a.term
	// TODO(mygo 1.0): .Background(colors().TabBar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	bar := ui.Row().Style(style.Width(style.Fill), style.Height(termBarH), style.NoShrink(true), style.Padding(0, 6), style.Gap(2), style.Align(style.Center), style.Background(colors().TabBar))
	bar.Children(func() {
		ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.MinWidth(0), style.Height(style.Fill)).Key("terminal-tabs").Scrollbars(false).Children(func() {
			ui.Row().Style(style.Height(style.Fill), style.Gap(3), style.Align(style.Center)).Children(func() {
				for _, tab := range tp.tabs {
					a.termTabItem(tab)
				}
			})
		})
		if tp.active != nil {
			termIconButton(icons.SplitH, commandLabel("terminal.splitRight"), 24, 14).OnClick(func() {
				a.splitTerminal(false)
			})
			termIconButton(icons.SplitV, commandLabel("terminal.splitDown"), 24, 14).OnClick(func() {
				a.splitTerminal(true)
			})
		}
		termIconButton(icons.Plus, commandLabel("terminal.new"), 24, 14).OnClick(func() {
			a.newTerminalTab()
		})
	})
}

// termTabDrag carries a tab the pointer drags across the strip.
type termTabDrag struct{ tab *termTab }

// termTabItem draws a terminal tab: the tiles of its panes' programs,
// its name and directory, and its close button or its dot.
func (a *App) termTabItem(tab *termTab) {
	tp := &a.term
	pal := colors()
	active := tp.active == tab
	name, detail := a.termTabLabel(tab)
	e := ui.Row().Key(tab).Style(style.Height(termTabH), style.Padding(0, 9, 0, 6), style.Gap(7), style.Radius(6), style.NoShrink(true), style.MinWidth(104), style.MaxWidth(250), style.Align(style.Center)).Label(name + " " + detail)
	if active {
		e.Style(style.Background(func() style.Color { return colors().TabActive }))
	} else {
		e.Style(hoverBackground(func() style.Color { return colors().TabHover }))
	}
	e.Drag(&termTabDrag{tab: tab})
	dragOver := ui.NewSignal(false)
	e.OnDragOver(func(v *termTabDrag, over bool) {
		dragOver.Set(over && v != nil && v.tab != tab)
		e.Repaint()
	})
	e.DrawOver(func(pt *ui.Painter, r ui.Rect) {
		if dragOver.Peek() {
			pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: 2, H: r.H}, style.Palette.Accent, 1)
		}
	})
	e.OnDrop(func(v *termTabDrag, _ ui.Point) {
		if v != nil && v.tab != tab {
			a.queueDropAction(func() {
				if a.termTabIndex(v.tab) >= 0 && a.termTabIndex(tab) >= 0 {
					a.moveTermTab(v.tab, a.termTabIndex(tab))
				}
			})
		}
	})
	e.OnClick(func() {
		if active {
			tp.focusReq = tab.active
			if tab.zoom != nil {
				tp.focusReq = tab.zoom
			}
		} else {
			a.selectTermTab(tab)
		}
	})
	e.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 && ev.Clicks >= 2 {
			a.selectTermTab(tab)
			a.startTermRename(tab)
		}
	})
	e.ContextMenu(func(m *ui.Menu) { a.termTabMenu(m, tab) })
	hovered := ui.NewSignal(false)
	e.OnHover(func(in bool) { hovered.Set(in) })
	e.Children(func() {
		a.termTabTiles(tab)
		if tp.renaming == tab {
			a.termRenameField(tab)
			return
		}
		color := pal.Text
		if !active {
			color = pal.Muted
		}
		label := ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(5), style.Align(style.Center))
		label.Children(func() {
			ui.Text(name).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(color), style.SingleLine(true), style.Ellipsis("…"), style.NoShrink(true))
			if detail != "" {
				ui.Text(detail).Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
			}
		})
		closeButton := func() {
			b := ui.ButtonBase().Label(locales.MsgCloseTab()).Style(style.Width(16), style.Height(16), style.Radius(3), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).KeepFocus()
			b.Children(func() { symbolIcon(icons.Close, 10, pal.Muted) })
			b.OnClick(func() { a.closeTermTab(tab) })
		}
		ui.Dynamic(func() {
			over := hovered.Get()
			switch {
			case termTabAttention(tab):
				// The dot survives the hover: a program waiting for the user
				// must not look quiet just because the pointer is over its tab.
				ui.Box().Style(style.Width(7), style.Height(7), style.NoShrink(true), style.Radius(4), style.Background(termAttentionColor()))
				if over {
					closeButton()
				}
			case over:
				closeButton()
			case a.termTabBusy(tab):
				ui.Box().Style(style.Width(6), style.Height(6), style.NoShrink(true), style.Radius(3), style.Background(termBusyColor()))
			}
		})
	})
}

// termTabLabel names a tab: the name the user gave it, or its focused
// pane's program and directory.
func (a *App) termTabLabel(tab *termTab) (name, detail string) {
	if tab.name != "" {
		return tab.name, ""
	}
	p := tab.active
	if tab.zoom != nil {
		p = tab.zoom
	}
	if p == nil {
		return a.shellTitle(), ""
	}
	return a.termPaneLabel(p, termProgramFor(p.title, a.shellTitle()))
}

// termTabAttention tells whether any pane of the tab rang or asked out
// of sight.
func termTabAttention(tab *termTab) bool {
	for _, p := range tab.panes() {
		if p.attention {
			return true
		}
	}
	return false
}

// termTabBusy tells whether any program of the tab is printing.
func (a *App) termTabBusy(tab *termTab) bool {
	for _, p := range tab.panes() {
		a.sampleTermPane(p)
		if a.termPaneStatus(p, termProgramFor(p.title, a.shellTitle())) == termBusy {
			return true
		}
	}
	return false
}

// termTabTiles draws the tiles of a tab's programs: its focused pane's
// in front, the others peeking out behind it.
func (a *App) termTabTiles(tab *termTab) {
	panes := tab.panes()
	front := tab.active
	if tab.zoom != nil {
		front = tab.zoom
	}
	var back []*termPane
	for _, p := range panes {
		if p != front {
			back = append(back, p)
		}
	}
	if len(back) > 2 {
		back = back[:2]
	}
	const tileW, tileH, step = 18, 14, 4
	w := float32(tileW + step*len(back) + 2)
	// TODO(mygo 1.0): .Size(w) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Style(style.Width(w), style.Height(tileH+4), style.NoShrink(true)).Children(func() {
		// TODO(mygo 1.0): .Size(w) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Width(w), style.Height(tileH+4)).Draw(func(pt *ui.Painter, r ui.Rect) {
			y := r.Y + 2
			for i := len(back) - 1; i >= 0; i-- {
				x := r.X + 1 + float32(step*(i+1))
				inset := float32(i+1) * 0.7
				a.drawTermTile(pt, ui.Rect{X: x, Y: y + inset, W: tileW, H: tileH - 2*inset}, back[i], false)
			}
			if front != nil {
				a.drawTermTile(pt, ui.Rect{X: r.X + 1, Y: y, W: tileW, H: tileH}, front, true)
			}
		})
	})
}

// drawTermTile draws a program's tile: a rounded card of its color, and
// its glyph when it is in front.
func (a *App) drawTermTile(pt *ui.Painter, r ui.Rect, p *termPane, glyph bool) {
	prog := termProgramFor(p.title, a.shellTitle())
	pt.Fill(r, prog.TileBg, 3.5)
	if prog.TileBorder {
		pt.Border(r, style.RGBA(0, 0, 0, 0.12), 0.5, 3.5)
	}
	if !glyph || prog.Glyph == glyphNone {
		return
	}
	const s = 10
	box := ui.Rect{X: r.X + (r.W-s)/2, Y: r.Y + (r.H-s)/2, W: s, H: s}
	icon := prog.Glyph.icon()
	if img := productSymbol(icon, icons.SystemSymbols); img != nil {
		paintSymbolImage(pt, box, img, prog.TileFg)
	} else {
		pt.Icon(icon, box, prog.TileFg)
	}
}

// termRenameField edits a tab's name in place: Enter or moving the focus
// away keeps it, Escape goes back, and an empty name follows the panes
// again.
func (a *App) termRenameField(tab *termTab) {
	tp := &a.term
	if tp.renameSig == nil {
		tp.renameSig = ui.NewSignal(tp.rename)
	} else if tp.renameSig.Peek() != tp.rename {
		tp.renameSig.Set(tp.rename)
	}
	ui.Effect(func() {
		tp.rename = tp.renameSig.Get()
	})
	in := ui.TextInput(tp.renameSig).Placeholder(tab.name).OnSubmit(func() {
		a.finishTermRename(true)
	})
	el := in.Key("terminal-rename").Style(style.Grow(1), style.MinWidth(0), style.Height(20), style.FontSize(12)).AutoFocus()
	el.OnShortcut(0, ui.KeyEscape, func() {
		a.finishTermRename(false)
	})
	el.OnFocus(func(focused bool) {
		if focused {
			tp.renameOff = true
		} else if tp.renameOff {
			a.finishTermRename(true)
		}
	})
}

// termTabMenu is a tab's context menu.
func (a *App) termTabMenu(m *ui.Menu, tab *termTab) {
	m.Item(locales.MsgRenameEllipsis()).OnClick(func() {
		a.selectTermTab(tab)
		a.startTermRename(tab)
	})
	if tab.name != "" {
		m.Item(locales.MsgResetName()).OnClick(func() {
			tab.name = ""
			a.term.refreshContent()
			a.saveConfigSoon()
		})
	}
	m.Separator()
	i := a.termTabIndex(tab)
	m.Item(locales.MsgMoveLeft()).Disabled(i <= 0).OnClick(func() {
		a.moveTermTab(tab, i-1)
	})
	m.Item(locales.MsgMoveRight()).Disabled(i < 0 || i >= len(a.term.tabs)-1).OnClick(func() {
		a.moveTermTab(tab, i+1)
	})
	m.Separator()
	m.Item(commandLabel("terminal.new")).OnClick(func() {
		a.newTerminalTab()
	})
	m.Item(locales.MsgCloseTab()).OnClick(func() {
		a.closeTermTab(tab)
	})
	m.Item(locales.MsgCloseOtherTabs()).Disabled(len(a.term.tabs) < 2).OnClick(func() {
		a.closeOtherTermTabs(tab)
	})
}
