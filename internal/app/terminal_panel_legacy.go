package app

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"see/locales"
)

// terminalPanelLegacy is the bottom panel as it was before the terminal
// tabs experiment: the content flush on the left, and the panel's views
// and terminals in a narrow strip on the right.
func (a *App) terminalPanelLegacy() {
	tp := &a.term
	// TODO(mygo 1.0): .Background(colors().Editor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(colors().Hairline) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
	panel := ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch), s.Background(colors().Editor), s.BorderColor(colors().Hairline), s.BorderWidth(1, 0, 0, 0)).Bind(&tp.panelOf)
	panel.Children(func() {
		ui.Column().Style(s.Grow(1), s.Height(s.Fill)).Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case tp.view == panelTasks:
				a.taskView()
			case tp.view == panelReferences:
				a.referencesView()
			case tp.view == panelOutput:
				a.logView()
			case tp.view == panelCalls:
				a.callsPanel()
			case tp.loadErr != nil:
				a.message(locales.TerminalUnavailable(), tp.loadErr.Error(), "", nil)
			case tp.loading:
				ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
					ui.Spinner()
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.MsgLoadingTheTerminal()).Style(s.TextColor(colors().Muted))
				})
			case tp.active != nil:
				if tp.active.zoom != nil {
					a.legacyTermPaneView(tp.active, tp.active.zoom)
				} else {
					a.legacyTermNodeView(tp.active, tp.active.root)
				}
			}
		})
		a.legacyTermList()
	})
	tp.focused = tp.view == panelTerminal && panel.FocusWithin()
}

// legacyTermNodeView lays out the current split tree without the
// experiment's pane cards and headers.
func (a *App) legacyTermNodeView(tab *termTab, n *termNode) {
	if n == nil {
		return
	}
	if n.pane != nil {
		a.legacyTermPaneView(tab, n.pane)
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
		first.Children(func() { a.legacyTermNodeView(tab, n.first) })
		a.termDivider(n, bounds)
		// TODO(mygo 1.0): .Grow(1 - share) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Grow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		second := ui.Box().Style(s.Grow(1-share), s.Basis(0), s.MinWidth(0), s.MinHeight(0))
		second.Children(func() { a.legacyTermNodeView(tab, n.second) })
	})
}

func (a *App) legacyTermPaneView(tab *termTab, p *termPane) {
	box := ui.Column().Key(p).Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill))
	if len(tab.panes()) > 1 && tab.active == p {
		box.DrawOver(func(pt *ui.Painter, r ui.Rect) {
			pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, s.Palette.Accent, 0)
		})
	}
	box.Children(func() { a.termTerminalView(tab, p) })
	p.bounds = box.Bounds()
}

// legacyTermList is the strip down the panel's right side: actions, the
// panel's other views, then each terminal pane.
func (a *App) legacyTermList() {
	tp := &a.term
	// TODO(mygo 1.0): .Background(colors().TabBar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(colors().Hairline) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(168), s.NoShrink(true), s.Height(s.Fill), s.Background(colors().TabBar), s.BorderColor(colors().Hairline), s.BorderWidth(0, 0, 0, 1)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(26), s.Padding(0, 4), s.Gap(0), s.Align(s.Center)).Children(func() {
			small := func(icon *ui.SVG, label, tip string) bool {
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				return iconButton(icon, label, tip, false).Style(s.Padding(3)).Clicked()
			}
			if small(icons.Plus, commandLabel("terminal.new"), commandLabel("terminal.new")+" ("+keyLabel("Ctrl+Shift+", "`")+")") {
				a.newTerminalTab()
			}
			if small(icons.SplitH, commandLabel("terminal.splitRight"), commandLabel("terminal.splitRight")+" ("+keyLabel("Cmd+", "D")+")") {
				a.splitTerminal(false)
			}
			if tab := tp.active; tab != nil && small(icons.Trash, locales.MsgKillTerminal(), locales.MsgKillTheTerminal()) {
				a.closePane(tab.active)
			}
			ui.Box().Style(s.Grow(1))
			maxIcon, maxTip := icons.Maximize, locales.MsgMaximizeThePanel()
			if tp.maximized {
				maxIcon, maxTip = icons.Restore, locales.MsgRestoreThePanel()
			}
			compact := func(icon *ui.SVG, label, tip string) bool {
				b := ui.ButtonBase().Label(label).Tooltip(tip).Style(s.Width(22), s.Height(22), s.Radius(6), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).KeepFocus()
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
				if b.Hovered() || b.Pressed() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					b.Background(colors().Pill)
				}
				b.Children(func() { symbolIcon(icon, 12, colors().Muted) })
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				return b.Clicked()
			}
			if compact(maxIcon, maxTip, maxTip) {
				tp.maximized = !tp.maximized
				if tp.view == panelTerminal && tp.active != nil {
					tp.focusReq = tp.active.active
					if tp.active.zoom != nil {
						tp.focusReq = tp.active.zoom
					}
				}
			}
			if compact(icons.Close, locales.MsgHideThePanel(), locales.MsgHideThePanel()+" ("+keyLabel("Cmd+Shift+", "Y")+")") {
				tp.open, tp.maximized = false, false
			}
		})
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(0, 4, 4, 4), s.Gap(1)).Children(func() {
				a.legacyPanelRow("output", panelOutput, locales.MsgOutput(), icons.Output)
				a.legacyPanelRow("tasks", panelTasks, taskMessage("tasksTitle"), icons.Tasks)
				a.legacyPanelRow("references", panelReferences, locales.MsgReferences(), icons.References)
				a.legacyPanelRow("calls", panelCalls, a.hierarchyText(""), icons.Hierarchy)
				for i, tab := range tp.tabs {
					a.legacyTermTabRows(i, tab)
				}
			})
		})
	})
}

func (a *App) legacyPanelRow(key string, view panelView, label string, icon *ui.SVG) {
	tp := &a.term
	row := ui.Row().Key(key).Style(s.Width(s.Fill), s.Height(24), s.Padding(0, 6), s.Gap(6), s.Radius(5), s.Align(s.Center)).Label(label)
	if tp.view == view {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(colors().SelectedRow)
	}
	row.OnClick(func() {
		if view == panelTasks {
			a.showTasks()
			return
		}
		tp.view, tp.focus = view, nil
	})
	row.Children(func() {
		if icon != nil {
			symbolIcon(icon, 16, colors().Muted)
		}
		ui.Text(label).Style(s.FontSize(12))
	})
}

func (a *App) legacyTermTabRows(i int, tab *termTab) {
	panes := tab.panes()
	for j, p := range panes {
		a.legacyTermPaneRow(i, j, tab, p, len(panes) > 1)
	}
}

func (a *App) legacyTermPaneRow(i, j int, tab *termTab, p *termPane, nested bool) {
	tp := &a.term
	panes := tab.panes()
	active := tp.active == tab && tab.active == p && tp.view == panelTerminal
	row := ui.Row().Key(p).Label(fmt.Sprintf(locales.MsgTerminalDD(), i+1, j+1)).Style(s.Width(s.Fill), s.Height(24), s.Padding(0, 4, 0, 6), s.Gap(6), s.Radius(5), s.Align(s.Center))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	hovered := row.Hovered()
	switch {
	case active:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(colors().SelectedRow)
	case hovered:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(colors().Pill)
	}
	row.OnClick(func() {
		tp.active = tab
		tab.active = p
		tab.zoom = nil
		tp.view = panelTerminal
		tp.focus, tp.focusReq = p, p
	})
	row.Children(func() {
		if nested {
			branch := "├"
			if j == 0 {
				branch = "┌"
			} else if j == len(panes)-1 {
				branch = "└"
			}
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(branch).Style(s.FontSize(16), s.TextColor(colors().Muted))
		}
		symbolIcon(icons.Prompt, 16, colors().Muted)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if p.attention {
			ui.Box().Style(s.Width(7), s.Height(7), s.NoShrink(true), s.Radius(4), s.Background(termAttentionColor()))
		}
		title := p.title
		if title == "" {
			title = a.shellTitle()
		}
		t := ui.Text(title).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Grow(1), s.Shrink(1))
		if !active {
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			t.TextColor(colors().Muted)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if hovered {
			split := ui.ButtonBase().Label(fmt.Sprintf(locales.MsgSplitTerminalDD(), i+1, j+1)).Tooltip(fmt.Sprintf(locales.MsgSplitTerminalDD(), i+1, j+1)).Style(s.Width(20), s.Height(20), s.Radius(3), s.Align(s.Center), s.Justify(s.Center)).KeepFocus()
			split.Children(func() { symbolIcon(icons.SplitH, 16, colors().Muted) })
			split.OnClick(func() {
				tp.active, tab.active = tab, p
				tp.view = panelTerminal
				a.splitTerminal(false)
			})
			cl := ui.ButtonBase().Label(fmt.Sprintf(locales.MsgCloseTerminalDD(), i+1, j+1)).Tooltip(fmt.Sprintf(locales.MsgCloseTerminalDD(), i+1, j+1)).Style(s.Width(20), s.Height(20), s.Radius(3), s.Align(s.Center), s.Justify(s.Center)).KeepFocus()
			cl.Children(func() { symbolIcon(icons.Trash, 16, colors().Muted) })
			cl.OnClick(func() { a.closePane(p) })
		}
	})
}
