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
	// TODO(mygo 1.0): .Background(colors().TabBar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	bar := ui.Row().Style(s.Width(s.Fill), s.Height(30), s.NoShrink(true), s.Background(colors().TabBar), s.Align(s.Center))
	if tp.view != panelTerminal {
		// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
		bar.BorderWidth(0, 0, 1, 0).BorderColor(colors().Hairline)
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
			icon := func(icon *ui.SVG, label string) bool {
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				return termIconButton(icon, label, 26, 14).Clicked()
			}
			maxIcon, maxLabel := icons.Maximize, locales.MsgMaximizeThePanel()
			if tp.maximized {
				maxIcon, maxLabel = icons.Restore, locales.MsgRestoreThePanel()
			}
			if icon(maxIcon, maxLabel) {
				tp.maximized = !tp.maximized
				if tp.view == panelTerminal && tp.active != nil {
					tp.focusReq = tp.active.active
					if tp.active.zoom != nil {
						tp.focusReq = tp.active.zoom
					}
				}
			}
			if icon(icons.Close, locales.MsgHideThePanel()) {
				tp.open, tp.maximized = false, false
			}
		})
	})
}

// termViewTab is one of the panel's views, selectable across its top.
func (a *App) termViewTab(view panelView, key, label string, icon *ui.SVG) {
	tp := &a.term
	active := tp.view == view
	tab := ui.Row().Key("panel-"+key).Style(s.Height(24), s.Padding(0, 9), s.Gap(6), s.Radius(5), s.NoShrink(true), s.Align(s.Center)).Label(label)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case active:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		tab.Background(colors().TabActive)
	case tab.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		tab.Background(colors().TabHover)
	}
	tab.OnClick(func() {
		tp.view = view
		if view == panelTerminal {
			a.selectTermTab(tp.active)
		} else {
			tp.focus = nil
		}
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
	if p.term == nil {
		return
	}
	tp := &a.term
	scroll := terminal.ScrollMultiplier{Discrete: float32(a.cfg.TermScrollDiscrete), Precision: float32(a.cfg.TermScrollPrecision)}
	if scroll != p.scrollMultiplier {
		p.term.SetScrollMultiplier(scroll)
		p.scrollMultiplier = scroll
	}
	v := terminal.View(p.term).Fill().Label(locales.MsgTerminal()+p.title).FocusBind(&tp.focus, p)
	if tp.focusReq == p && tp.view == panelTerminal && tp.active == tab {
		tp.focus, tp.focusReq = p, nil
		v.Focus()
	}
	if v.FocusWithin() {
		tab.active = p
		tp.active = tab
		p.attention = false
	} else if a.cfg.TermDimUnfocused {
		v.Style(ui.LiveOpacity(0.75))
	}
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
	var box ui.Element
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if n.vertical {
		box = ui.Column()
	} else {
		box = ui.Row()
	}
	// TODO(mygo 1.0): .AlignItems is an attribute now: put s.Align(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .FillHeight is an attribute now: put s.Height(s.Fill) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .FillWidth is an attribute now: put s.Width(s.Fill) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Grow is an attribute now: put s.Grow(…) in the element's Style, given a signal or a function of the state
	box.Grow(1).FillWidth().FillHeight().AlignItems(s.Stretch)
	bounds := box.Bounds()
	box.Children(func() {
		share := min(max(n.ratio, 10), 90) / 100
		// TODO(mygo 1.0): .Grow(share) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Grow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		first := ui.Box().Style(s.Grow(share), s.Basis(0), s.MinWidth(0), s.MinHeight(0))
		first.Children(func() { a.termNodeView(tab, n.first) })
		a.termDivider(n, bounds)
		// TODO(mygo 1.0): .Grow(1 - share) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Grow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		second := ui.Box().Style(s.Grow(1-share), s.Basis(0), s.MinWidth(0), s.MinHeight(0))
		second.Children(func() { a.termNodeView(tab, n.second) })
	})
}

// termDividerHit is the width of the room the pointer drags a divider in.
const termDividerHit = 8

// termDivider shares the room of a split: the pointer resizes it, and
// nothing is drawn, so the panes meet over the panel's own background.
func (a *App) termDivider(n *termNode, bounds ui.Rect) {
	d := ui.Box().Style(s.NoShrink(true)).Role(ui.RoleSplitter).Label(locales.MsgResizePanes())
	if n.vertical {
		// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .FillWidth is an attribute now: put s.Width(s.Fill) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
		d.Height(termDividerHit).FillWidth().Cursor(s.CursorResizeRow)
	} else {
		// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .FillHeight is an attribute now: put s.Height(s.Fill) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
		d.Width(termDividerHit).FillHeight().Cursor(s.CursorResizeColumn)
	}
	// TODO(mygo 1.0): Dragged is gone: .OnPointer gets the moves of a press on the element (Kind ui.PointerMove, X and Y in its box) wherever the pointer goes; .Draggable(offset, ui.DraggableOptions{…}) moves it with a *ui.Signal[ui.Point]
	if dx, dy, ok := d.Dragged(); ok {
		total, move := bounds.W-termDividerHit, dx
		if n.vertical {
			total, move = bounds.H-termDividerHit, dy
		}
		if total > 0 {
			n.ratio = min(max(n.ratio+move/total*100, 10), 90)
		}
	}
	// TODO(mygo 1.0): DoubleClicked() is gone: use .OnPointer and the event's click count
	if d.DoubleClicked() {
		n.ratio = 50
	}
}

// termPaneCard draws a pane: its header over its terminal, as a card
// over the panel's background.
func (a *App) termPaneCard(tab *termTab, p *termPane) {
	tp := &a.term
	pal := colors()
	focused := tab.active == p && p != nil
	// TODO(mygo 1.0): .Background(pal.Sidebar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(pal.Hairline) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	card := ui.Column().Key(p.id).Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0), s.Radius(9), s.Overflow(s.Clip), s.Background(pal.Sidebar), s.BorderWidth(1), s.BorderColor(pal.Hairline))
	if focused {
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		card.Border(1, s.Palette.Accent.Alpha(0.55))
	}
	card.Children(func() {
		h := ui.Row().Style(s.Width(s.Fill), s.Height(termHeaderH), s.NoShrink(true), s.Padding(0, 5, 0, 8), s.Gap(7), s.Align(s.Center))
		if focused {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			h.Background(s.Palette.Accent.Alpha(0.08))
		}
		h.OnClick(func() {
			tab.active = p
			tp.focus, tp.focusReq = p, p
		})
		// TODO(mygo 1.0): DoubleClicked() is gone: use .OnPointer and the event's click count
		if h.DoubleClicked() {
			a.toggleTermZoom()
		}
		h.Children(func() {
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			a.termPaneHeader(tab, p, focused, card.Hovered())
		})
		body := ui.Box().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
		body.Children(func() { a.termTerminalView(tab, p) })
	})
	p.bounds = card.Bounds()
}

// termPaneHeader draws a pane's program, title and directory, its
// activity, and its buttons.
func (a *App) termPaneHeader(tab *termTab, p *termPane, focused, hovered bool) {
	pal := colors()
	a.sampleTermPane(p)
	prog := termProgramFor(p.title, a.shellTitle())
	name, detail := a.termPaneLabel(p, prog)
	symbolIcon(prog.Glyph.icon(), 14, pal.Muted)
	ui.Text(name).Style(s.FontSize(12), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"), s.NoShrink(true), s.MaxWidth(s.Percent(70)))
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if detail != "" {
		// TODO(mygo 1.0): .TextColor(pal.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(detail).Style(s.FontSize(11), s.TextColor(pal.Muted), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
	}
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch a.termPaneStatus(p, prog) {
	case termBusy:
		// TODO(mygo 1.0): .Background(termBusyColor()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Width(7), s.Height(7), s.NoShrink(true), s.Radius(4), s.Background(termBusyColor()))
	case termAttention:
		// TODO(mygo 1.0): .Background(termAttentionColor()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Width(7), s.Height(7), s.NoShrink(true), s.Radius(4), s.Background(termAttentionColor()))
	}
	if tab.zoom == p {
		if hidden := len(tab.panes()) - 1; hidden > 0 {
			a.termHiddenPanesChip(tab, p, hidden)
		}
	}
	ui.Box().Style(s.Grow(1))
	if !focused && !hovered {
		return
	}
	ui.Row().Style(s.Gap(1), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		button := func(icon *ui.SVG, label string) bool {
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			return termIconButton(icon, label, 24, 15).Clicked()
		}
		if button(icons.SplitH, locales.MsgSplitTerminal()) {
			tab.active, a.term.focus = p, p
			a.splitTerminal(false)
		}
		if button(icons.SplitV, commandLabel("terminal.splitDown")) {
			tab.active, a.term.focus = p, p
			a.splitTerminal(true)
		}
		zoomIcon, zoomLabel := icons.Expand, commandLabel("terminal.zoom")
		zoomed := tab.zoom == p
		if zoomed {
			zoomIcon, zoomLabel = icons.Grid, commandLabel("terminal.unzoom")
		}
		zoomButton := termIconButton(zoomIcon, zoomLabel, 24, 15)
		if zoomed {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			zoomButton.Background(s.Palette.Accent.Alpha(0.16))
		}
		// TODO(mygo 1.0): this handler changes tab.active, a.term.focus, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		zoomButton.OnClick(func() {
			tab.active, a.term.focus = p, p
			a.toggleTermZoom()
		})
		if button(icons.Close, commandLabel("terminal.closePane")) {
			a.closePane(p)
		}
	})
}

// termHiddenPanesChip says how many panes the zoomed tab hides, and
// brings them back: the header's button alone is too easy to miss, and
// a hidden session is one the user forgets.
func (a *App) termHiddenPanesChip(tab *termTab, p *termPane, hidden int) {
	accent := s.Palette.Accent
	label := locales.CommandUnzoomTerminalPane() + " (" + locales.MsgTerminalPanesHidden(fmt.Sprint(hidden)) + ")"
	// TODO(mygo 1.0): .Background(accent.Alpha(0.14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	chip := ui.Row().Style(s.Height(18), s.Padding(0, 7), s.Gap(4), s.Radius(9), s.NoShrink(true), s.Align(s.Center), s.Background(accent.Alpha(0.14))).Label(label)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if chip.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		chip.Background(accent.Alpha(0.22))
	}
	chip.OnClick(func() {
		tab.zoom = nil
		tab.active, a.term.focus, a.term.focusReq = p, p, p
	})
	chip.Children(func() {
		symbolIcon(icons.Grid, 11, accent)
		ui.Text(locales.MsgTerminalPanesHidden(fmt.Sprint(hidden))).Style(s.FontSize(11), s.TextColor(accent))
	})
}

// termIconButton is a borderless button of an icon with a face on hover.
func termIconButton(icon *ui.SVG, label string, size, iconSize float32) ui.Element {
	b := ui.ButtonBase().Label(label).Style(s.Width(size), s.Height(size), s.Radius(5), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).KeepFocus()
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	if b.Hovered() || b.Pressed() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(colors().Pill)
	}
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
	if p.term == nil {
		return
	}
	now := c.Now()
	if now.Sub(p.polled) < 200*time.Millisecond {
		return
	}
	p.polled = now
	if txt := p.term.Text(); txt != p.lastText {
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
	if p.term == nil || prog.Shell {
		return termIdle
	}
	if since := c.Now().Sub(p.lastSeen); since < 1500*time.Millisecond {
		// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
		c.After(1500*time.Millisecond - since)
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
		a.term.focus, a.term.focusReq = best, best
	}
}

// terminalShortcuts runs the keys a focused terminal takes, as Rex's
// window does, and reports whether one matched. The app's own keys with
// them are held back in shortcuts.
func (a *App) terminalShortcuts() bool {
	c := ui.Current()
	tp := &a.term
	if !tp.open || tp.view != panelTerminal {
		return false
	}
	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case c.Shortcut(ui.Cmd, ui.KeyT):
		a.newTerminalTab()
	case c.Shortcut(ui.Cmd, ui.KeyD):
		a.splitTerminal(false)
	case c.Shortcut(ui.Cmd|ui.Shift, ui.KeyD):
		a.splitTerminal(true)
	case c.Shortcut(ui.Cmd, ui.KeyW):
		if tab := tp.active; tab != nil {
			a.closePane(tab.active)
		}
	case c.Shortcut(ui.Cmd|ui.Shift, ui.KeyEnter):
		a.toggleTermZoom()
	case c.Shortcut(ui.Cmd|ui.Shift, ui.KeyW):
		if tab := tp.active; tab != nil {
			a.closeTermTab(tab)
		}
	case c.Shortcut(ui.Cmd|ui.Shift, ui.KeyR):
		if tab := tp.active; tab != nil {
			a.startTermRename(tab)
		}
	case c.Shortcut(ui.Cmd|ui.Ctrl, ui.KeyEqual):
		a.equalizeTermPanes()
	case c.Shortcut(ui.Cmd|ui.Alt, ui.KeyLeft):
		a.focusTermPane(termFocusLeft)
	case c.Shortcut(ui.Cmd|ui.Alt, ui.KeyRight):
		a.focusTermPane(termFocusRight)
	case c.Shortcut(ui.Cmd|ui.Alt, ui.KeyUp):
		a.focusTermPane(termFocusUp)
	case c.Shortcut(ui.Cmd|ui.Alt, ui.KeyDown):
		a.focusTermPane(termFocusDown)
	case c.Shortcut(ui.Cmd|ui.Shift, ui.KeyBracketLeft):
		a.cycleTermTab(-1)
	case c.Shortcut(ui.Cmd|ui.Shift, ui.KeyBracketRight):
		a.cycleTermTab(1)
	case c.Shortcut(ui.Cmd, ui.KeyK):
		if tab := tp.active; tab != nil && tab.active != nil && tab.active.term != nil {
			tab.active.term.ClearScreen()
		}
	// Escape is never the app's while a terminal has the keyboard: it is a
	// key of the program's own (vim's mode, a pager's quit), and asking for
	// it here takes it from the program even when this does nothing.
	default:
		for i := 0; i < 9; i++ {
			// TODO(mygo 1.0):  (left as it is: the if has an init, an else, or leaves the function)
			// TODO(mygo 1.0): c.Shortcut(mods, key) is gone: use ui.Shortcut(mods, key, func() { … })
			if c.Shortcut(ui.Cmd, ui.Key1+ui.Key(i)) {
				a.activateTermTabNumber(i + 1)
				return true
			}
		}
		return false
	}
	return true
}

func rectCenter(r ui.Rect) (float32, float32) { return r.X + r.W/2, r.Y + r.H/2 }

func abs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
