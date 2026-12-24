//go:build !ios

package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"see/locales"
)

// The panel's views, Terminal among them, are tabs in the bar above;
// the terminals are tabs below it. A tab's only terminal fills the panel
// flush, while a split gives every pane a compact header of its own
// program, title, directory and buttons. A pane's dot follows the
// screen's changes: the plugin keeps the foreground process to itself.

const (
	termBarH    = 32 // the terminal tabs' bar
	termTabH    = 26 // a terminal tab
	termHeaderH = 30 // a pane's header
	termGap     = 6  // around and between panes
)

// termViewBar is the panel's views, across its top, and its actions.
func (a *App) termViewBar() {
	tp := &a.term
	bar := ui.Row().Style(s.Width(s.Fill), s.Height(30), s.NoShrink(true), s.Background(func() s.Color { return colors().TabBar }), s.Align(s.Center))
	if tp.view != panelTerminal {
		bar.Style(s.BorderWidth(0, 0, 1, 0), s.BorderColor(hairlineColor))
	}
	bar.Children(func() {
		ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Key("panel-tabs").Scrollbars(false).Children(func() {
			ui.Row().Style(s.Height(s.Fill), s.Padding(0, 4), s.Gap(2), s.Align(s.Center)).Children(func() {
				a.termViewTab(panelTerminal, "terminal", locales.Terminal(), icons.Terminal)
				a.termViewTab(panelOutput, "output", locales.MsgOutput(), icons.Output)
				a.termViewTab(panelTasks, "tasks", taskMessage("tasksTitle"), icons.Tasks)
				a.termViewTab(panelReferences, "references", locales.MsgReferences(), icons.References)
				a.termViewTab(panelCalls, "calls", a.hierarchyText(""), icons.Hierarchy)
			})
		})
		ui.Row().Style(s.Height(s.Fill), s.NoShrink(true), s.Padding(0, 4), s.Gap(1), s.Align(s.Center)).Children(func() {
			icon := func(icon *ui.SVG, label string, fn func()) {
				termIconButton(icon, label, 26, 14).OnClick(fn)
			}
			maxIcon, maxLabel := icons.Maximize, locales.MsgMaximizeThePanel()
			if tp.maximized {
				maxIcon, maxLabel = icons.Restore, locales.MsgRestoreThePanel()
			}
			icon(maxIcon, maxLabel, a.togglePanelMaximize)
			icon(icons.Close, locales.MsgHideThePanel(), a.hidePanel)
		})
	})
}

// termViewTab is one of the panel's views, selectable across its top.
func (a *App) termViewTab(view panelView, key, label string, icon *ui.SVG) {
	tp := &a.term
	active := tp.view == view
	tab := ui.Row().Key("panel-"+key).Style(s.Height(24), s.Padding(0, 9), s.Gap(6), s.Radius(5), s.NoShrink(true), s.Align(s.Center)).Label(label)
	if active {
		tab.Style(s.Background(func() s.Color { return colors().TabActive }))
	} else {
		tab.Style(hoverBackground(func() s.Color { return colors().TabHover }))
	}
	tab.OnClick(func() {
		a.showPanelView(view)
	})
	tab.Children(func() {
		color := colors().Muted
		if active {
			color = colors().Text
		}
		if icon != nil {
			symbolIcon(icon, 14, color)
		}
		// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.TextColor(color))
	})
}

// termPanes draws the active tab's terminals: the zoomed one alone, or
// its tree of splits.
func (a *App) termPanes() {
	tp := &a.term
	tab := tp.active
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if tab == nil || tab.root == nil {
		ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Button(commandLabel("terminal.new")).OnClick(func() {
				a.newTerminalTab()
			})
		})
		return
	}
	if tab.root.pane != nil {
		a.termSinglePane(tab, tab.root.pane)
		return
	}
	// TODO(mygo 1.0): .Background(colors().Editor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.Padding(termGap), s.Background(colors().Editor)).Children(func() {
		if tab.zoom != nil {
			a.termPaneCard(tab, tab.zoom)
			return
		}
		a.termNodeView(tab, tab.root)
	})
}

// termSinglePane puts a tab's only terminal flush in the panel: with no
// split to choose among, another header and frame only repeat the tab.
func (a *App) termSinglePane(tab *termTab, p *termPane) {
	box := ui.Box().Key(p.id).Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0))
	box.Children(func() { a.termTerminalView(tab, p) })
	p.bounds = box.Bounds()
}

// termTerminalView draws a pane's terminal and keeps the tab and focus
// model pointed at the pane the keyboard is in.
func (a *App) termTerminalView(tab *termTab, p *termPane) {
	tp := &a.term
	t := p.terminal()
	if t == nil && !p.exited {
		placeholder := ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0)).Focusable().FocusBind(tp.focusSignal(), p)
		if tp.takeFocusRequest(tab, p) {
			placeholder.Focus()
		}
		if placeholder.FocusWithin() {
			// Only an already-active pane may claim the tab: a pending focus
			// request during session restore targets the zoomed pane without
			// changing which pane the tab had active.
			if tab.active == p {
				tp.active = tab
			}
			p.attention = false
		}
		return
	}
	if p.term != nil {
		scroll := termScrollMultiplier{Discrete: float32(a.cfg.TermScrollDiscrete), Precision: float32(a.cfg.TermScrollPrecision)}
		if scroll != p.scrollMultiplier {
			p.term.SetScrollMultiplier(scroll)
			p.scrollMultiplier = scroll
		}
	}
	sig := tp.focusSignal()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0)).Children(func() {
		if p.exited && !p.closed {
			pal := colors()
			ui.Row().Style(
				s.Width(s.Fill), s.Padding(5, 10), s.Gap(8), s.Align(s.Center),
				s.Background(pal.WarnBg), s.BorderWidth(0, 0, 1, 0), s.BorderColor(hairlineColor),
			).Children(func() {
				ui.Text(locales.TerminalExitedBanner(fmt.Sprint(p.exitCode))).Style(s.FontSize(12), s.TextColor(textColor), s.Grow(1))
				ui.Button(locales.TerminalRestart()).OnClick(func() {
					a.restartTermPane(p)
				})
				ui.Button(commandLabel("terminal.close")).OnClick(func() {
					a.closePane(p)
				})
			})
		}
		if t == nil {
			return
		}
		v := terminal.View(t).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Label(locales.MsgTerminal()+p.title).FocusBind(sig, p)
		if tp.takeFocusRequest(tab, p) {
			v.Focus()
		}
		if v.FocusWithin() {
			tab.active = p
			tp.active = tab
			p.attention = false
		} else if a.cfg.TermDimUnfocused {
			v.Style(ui.LiveOpacity(0.75))
		}
	})
}

// termNodeView lays out a node of a tab's split tree. Its divider is a
// strip of the panel's background, with no line of its own: the pointer
// turns into a resize cursor over it, and a double click puts the split
// back at half.
func (a *App) termNodeView(tab *termTab, n *termNode) {
	if n == nil {
		return
	}
	if n.pane != nil {
		a.termPaneCard(tab, n.pane)
		return
	}
	a.termSplitView(n, func(child *termNode) { a.termNodeView(tab, child) })
}

// termSplitView lays out a branch of the terminal split tree with the
// live ratio, for both the card and legacy terminal panels.
func (a *App) termSplitView(n *termNode, pane func(*termNode)) {
	var box ui.Element
	if n.vertical {
		box = ui.Column()
	} else {
		box = ui.Row()
	}
	box.Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch))
	ratio := n.ratioSignal()
	share := func() float32 { return min(max(ratio.Get(), 10), 90) / 100 }
	box.Children(func() {
		first := ui.Box().Style(s.Grow(share), s.Basis(0), s.MinWidth(0), s.MinHeight(0))
		first.Children(func() { pane(n.first) })
		a.termDivider(n, func() ui.Rect { return box.Bounds() })
		second := ui.Box().Style(s.Grow(func() float32 { return 1 - share() }), s.Basis(0), s.MinWidth(0), s.MinHeight(0))
		second.Children(func() { pane(n.second) })
	})
}

// termDividerHit is the width of the room the pointer drags a divider in.
const termDividerHit = 8

// termDivider shares the room of a split: the pointer resizes it, and
// nothing is drawn, so the panes meet over the panel's own background.
func (a *App) termDivider(n *termNode, bounds func() ui.Rect) {
	d := ui.Box().Style(s.NoShrink(true)).Role(ui.RoleSplitter).Label(locales.MsgResizePanes())
	if n.vertical {
		d.Style(s.Height(termDividerHit), s.Width(s.Fill), s.Cursor(s.CursorResizeRow))
	} else {
		d.Style(s.Width(termDividerHit), s.Height(s.Fill), s.Cursor(s.CursorResizeColumn))
	}
	var dragging bool
	var last ui.Point
	d.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				if ev.Clicks >= 2 {
					n.setRatio(50)
					a.saveConfigSoon()
					dragging = false
					return
				}
				dragging = true
				last = ev.Window
			}
		case ui.PointerMove:
			if !dragging {
				return
			}
			dx := ev.Window.X - last.X
			dy := ev.Window.Y - last.Y
			last = ev.Window
			r := bounds()
			total, move := r.W-termDividerHit, dx
			if n.vertical {
				total, move = r.H-termDividerHit, dy
			}
			if total > 0 {
				n.setRatio(min(max(n.ratio+move/total*100, 10), 90))
			}
		case ui.PointerRelease, ui.PointerCancel:
			if dragging {
				dragging = false
				a.saveConfigSoon()
			}
		}
	})
}

// termPaneCard draws a pane: its header over its terminal, as a card
// over the panel's background.
func (a *App) termPaneCard(tab *termTab, p *termPane) {
	tp := &a.term
	pal := colors()
	sig := tp.focusSignal()
	focused := func() bool { return sig.Get() == p }
	card := ui.Column().Key(p.id).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0),
		s.Radius(9), s.Overflow(s.Clip), s.Background(pal.Sidebar),
		s.BorderWidth(1),
		s.Dynamic(func() s.Attr {
			if focused() {
				return s.BorderColor(s.Palette.Accent.Alpha(0.55))
			}
			return s.BorderColor(pal.Hairline)
		}),
	)
	hovered := ui.NewSignal(false)
	card.OnHover(func(in bool) { hovered.Set(in) })
	card.Children(func() {
		a.termPaneHeaderBar(tab, p, focused, hovered)
		body := ui.Box().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
		body.Children(func() { a.termTerminalView(tab, p) })
	})
	p.bounds = card.Bounds()
}

// termPaneHeaderBar draws the interactive header strip shared by beta
// pane cards and legacy split panes.
func (a *App) termPaneHeaderBar(tab *termTab, p *termPane, focused func() bool, hovered *ui.Signal[bool]) {
	tp := &a.term
	h := ui.Row().Style(
		s.Width(s.Fill), s.Height(termHeaderH), s.NoShrink(true),
		s.Padding(0, 5, 0, 8), s.Gap(7), s.Align(s.Center),
		s.Dynamic(func() s.Attr {
			if focused() {
				return s.Background(s.Palette.Accent.Alpha(0.08))
			}
			return s.Background(colors().Sidebar)
		}),
	)
	h.OnClick(func() {
		tab.active = p
		tp.requestFocus(p)
	})
	h.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 && ev.Clicks >= 2 {
			a.toggleTermZoom()
		}
	})
	h.Children(func() {
		a.termPaneHeader(tab, p, focused, hovered)
	})
}

// termPaneHeader draws a pane's program, title and directory, its
// activity, and its buttons.
func (a *App) termPaneHeader(tab *termTab, p *termPane, focused func() bool, hovered *ui.Signal[bool]) {
	pal := colors()
	a.sampleTermPane(p)
	prog := termProgramFor(p.title, a.shellTitle())
	name, detail := a.termPaneLabel(p, prog)
	symbolIcon(prog.Glyph.icon(), 14, pal.Muted)
	ui.Text(name).Style(s.FontSize(12), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"), s.NoShrink(true), s.MaxWidth(s.Percent(70)))
	if detail != "" {
		ui.Text(detail).Style(s.FontSize(11), s.TextColor(pal.Muted), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
	}
	switch a.termPaneStatus(p, prog) {
	case termBusy:
		ui.Box().Style(s.Width(7), s.Height(7), s.NoShrink(true), s.Radius(4), s.Background(termBusyColor()))
	case termAttention:
		ui.Box().Style(s.Width(7), s.Height(7), s.NoShrink(true), s.Radius(4), s.Background(termAttentionColor()))
	}
	if tab.zoom == p {
		if hidden := len(tab.panes()) - 1; hidden > 0 {
			a.termHiddenPanesChip(tab, p, hidden)
		}
	}
	ui.Box().Style(s.Grow(1))
	showButtons := func() bool { return focused() || hovered.Get() }
	ui.Show(showButtons, func() {
		ui.Row().Style(s.Gap(1), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			button := func(icon *ui.SVG, label string, fn func()) {
				termIconButton(icon, label, 24, 15).OnClick(fn)
			}
			button(icons.SplitH, locales.MsgSplitTerminal(), func() {
				tab.active = p
				a.term.requestFocus(p)
				a.splitTerminal(false)
			})
			button(icons.SplitV, commandLabel("terminal.splitDown"), func() {
				tab.active = p
				a.term.requestFocus(p)
				a.splitTerminal(true)
			})
			zoomIcon, zoomLabel := icons.Expand, commandLabel("terminal.zoom")
			zoomed := tab.zoom == p
			if zoomed {
				zoomIcon, zoomLabel = icons.Grid, commandLabel("terminal.unzoom")
			}
			zoomButton := termIconButton(zoomIcon, zoomLabel, 24, 15)
			if zoomed {
				zoomButton.Style(s.Background(s.Palette.Accent.Alpha(0.16)))
			}
			zoomButton.OnClick(func() {
				tab.active = p
				a.term.requestFocus(p)
				a.toggleTermZoom()
			})
			button(icons.Close, commandLabel("terminal.closePane"), func() {
				a.closePane(p)
			})
		})
	})
}

// termHiddenPanesChip says how many panes the zoomed tab hides, and
// brings them back: the header's button alone is too easy to miss, and
// a hidden session is one the user forgets.
func (a *App) termHiddenPanesChip(tab *termTab, p *termPane, hidden int) {
	accent := s.Palette.Accent
	label := locales.CommandUnzoomTerminalPane() + " (" + locales.MsgTerminalPanesHidden(fmt.Sprint(hidden)) + ")"
	chip := ui.Row().Style(s.Height(18), s.Padding(0, 7), s.Gap(4), s.Radius(9), s.NoShrink(true), s.Align(s.Center), s.Background(accent.Alpha(0.14)), s.Hover(s.Background(accent.Alpha(0.22)))).Label(label)
	chip.OnClick(func() {
		tab.zoom = nil
		tab.active = p
		a.term.requestFocus(p)
		a.term.refreshContent()
	})
	chip.Children(func() {
		symbolIcon(icons.Grid, 11, accent)
		ui.Text(locales.MsgTerminalPanesHidden(fmt.Sprint(hidden))).Style(s.FontSize(11), s.TextColor(accent))
	})
}

// termIconButton is a borderless button of an icon with a face on hover.
func termIconButton(icon *ui.SVG, label string, size, iconSize float32) ui.Element {
	b := ui.ButtonBase().Label(label).Style(s.Width(size), s.Height(size), s.Radius(5), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), pressBackground(pillColor)).KeepFocus()
	b.Children(func() { symbolIcon(icon, iconSize, colors().Muted) })
	return b
}

// termPaneStatus is what a pane's program is doing.
type termPaneStatus uint8

const (
	termIdle termPaneStatus = iota
	termBusy
	termAttention
)

// sampleTermPane notices a program printing: the screen changed since
// the last look. It reads the screen a few times a second, not every
// frame, as the text is a copy of all of it.
func (a *App) sampleTermPane(p *termPane) {
	c := ui.Current()
	t := p.terminal()
	if t == nil || p.exited || !a.term.open || a.term.view != panelTerminal {
		return
	}
	interval := 2 * time.Second
	if a.term.active != nil && a.term.active.active == p {
		interval = 200 * time.Millisecond
	}
	now := c.Now()
	if now.Sub(p.polled) < interval {
		return
	}
	p.polled = now
	if txt := t.Text(); txt != p.lastText {
		p.lastText, p.lastSeen = txt, now
	}
}

// termPaneStatus tells the dot a pane shows: its program printing, or
// done while the user looked elsewhere.
func (a *App) termPaneStatus(p *termPane, prog termProgram) termPaneStatus {
	c := ui.Current()
	if p.attention {
		return termAttention
	}
	if p.terminal() == nil || prog.Shell {
		return termIdle
	}
	if since := c.Now().Sub(p.lastSeen); since < 1500*time.Millisecond {
		c.After(1500*time.Millisecond-since, func() {})
		return termBusy
	}
	return termIdle
}

func termBusyColor() s.Color { c := ui.Current(); return termBusyColorFor(c.Theme().Dark) }

func termBusyColorFor(dark bool) s.Color {
	if dark {
		return s.Hex("#4ade80")
	}
	return s.Hex("#34a853")
}

func termAttentionColor() s.Color { c := ui.Current(); return termAttentionColorFor(c.Theme().Dark) }

func termAttentionColorFor(dark bool) s.Color {
	if dark {
		return s.Hex("#fbbf24")
	}
	return s.Hex("#f59e0b")
}

// termPaneLabel names a pane: the program, and where it runs. A program
// that set a title of its own is named by it.
func (a *App) termPaneLabel(p *termPane, prog termProgram) (name, detail string) {
	dir := a.termShortDir(a.paneDir(p))
	title := strings.TrimSpace(p.title)
	if prog.Shell || title == "" || titleLooksLikeShell(title, a.shellTitle()) {
		return prog.Name, dir
	}
	return title, dir
}

// termFocusDir is a direction to move the focus of the panel's panes.
type termFocusDir uint8

const (
	termFocusLeft termFocusDir = iota
	termFocusRight
	termFocusUp
	termFocusDown
)

// equalize makes every split of the tab share its room in half, as
// Rex's Control-Command-=.
func (a *App) equalizeTermPanes() {
	if tab := a.term.active; tab != nil {
		tab.root.equalize()
	}
}

// focusTermPane moves the keyboard to the nearest pane in dir, as Rex
// does with the arrows.
func (a *App) focusTermPane(dir termFocusDir) {
	tab := a.term.active
	if tab == nil || tab.zoom != nil || tab.active == nil {
		return
	}
	cur := tab.active
	cx, cy := rectCenter(cur.bounds)
	var best *termPane
	bestScore := float32(1e9)
	tab.root.each(func(p *termPane) {
		if p == cur {
			return
		}
		x, y := rectCenter(p.bounds)
		dx, dy := x-cx, y-cy
		var along, across float32
		switch dir {
		case termFocusLeft:
			if dx >= 0 {
				return
			}
			along, across = -dx, abs(dy)
		case termFocusRight:
			if dx <= 0 {
				return
			}
			along, across = dx, abs(dy)
		case termFocusUp:
			if dy >= 0 {
				return
			}
			along, across = -dy, abs(dx)
		case termFocusDown:
			if dy <= 0 {
				return
			}
			along, across = dy, abs(dx)
		}
		if score := along + 2*across; score < bestScore {
			best, bestScore = p, score
		}
	})
	if best != nil {
		tab.active = best
		a.term.requestFocus(best)
	}
}

// terminalShortcuts gives the panel the keys a focused terminal takes,
// as Rex's window does. They are keys of the panel rather than window
// shortcuts, so focus outside the terminal leaves the editor's keys alone.
func (a *App) terminalShortcuts(panel ui.Element) {
	tp := &a.term
	panel.OnKey(func(ev ui.KeyEvent) bool {
		if !tp.open || tp.view != panelTerminal {
			return false
		}
		mods, key := ev.Mods, ev.Key
		switch {
		case mods == ui.Cmd && key == ui.KeyT:
			a.newTerminalTab()
		case mods == ui.Cmd && key == ui.KeyD:
			a.splitTerminal(false)
		case mods == ui.Cmd|ui.Shift && key == ui.KeyD:
			a.splitTerminal(true)
		case mods == ui.Cmd && key == ui.KeyW:
			if tab := tp.active; tab != nil {
				a.closePane(tab.active)
			}
		case mods == ui.Cmd|ui.Shift && key == ui.KeyEnter:
			a.toggleTermZoom()
		case mods == ui.Cmd|ui.Shift && key == ui.KeyW:
			if tab := tp.active; tab != nil {
				a.closeTermTab(tab)
			}
		case mods == ui.Cmd|ui.Shift && key == ui.KeyR:
			if tab := tp.active; tab != nil {
				a.startTermRename(tab)
			}
		case mods == ui.Cmd|ui.Ctrl && key == ui.KeyEqual:
			a.equalizeTermPanes()
		case mods == ui.Cmd|ui.Alt && key == ui.KeyLeft:
			a.focusTermPane(termFocusLeft)
		case mods == ui.Cmd|ui.Alt && key == ui.KeyRight:
			a.focusTermPane(termFocusRight)
		case mods == ui.Cmd|ui.Alt && key == ui.KeyUp:
			a.focusTermPane(termFocusUp)
		case mods == ui.Cmd|ui.Alt && key == ui.KeyDown:
			a.focusTermPane(termFocusDown)
		case mods == ui.Cmd|ui.Shift && key == ui.KeyBracketLeft:
			a.cycleTermTab(-1)
		case mods == ui.Cmd|ui.Shift && key == ui.KeyBracketRight:
			a.cycleTermTab(1)
		case mods == ui.Cmd && key == ui.KeyK:
			if tab := tp.active; tab != nil && tab.active != nil && tab.active.term != nil {
				tab.active.term.ClearScreen()
			}
		case mods == ui.Cmd && key >= ui.Key1 && key <= ui.Key9:
			a.activateTermTabNumber(int(key-ui.Key1) + 1)
		default:
			return false
		}
		return true
	})
}

func rectCenter(r ui.Rect) (float32, float32) { return r.X + r.W/2, r.Y + r.H/2 }

func abs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
