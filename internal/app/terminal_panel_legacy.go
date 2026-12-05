package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"see/locales"
)

// terminalPanelLegacy is the bottom panel as it was before the terminal
// tabs experiment: the content flush on the left, and the panel's views
// and terminals in a narrow strip on the right.
func (a *App) terminalPanelLegacy(c *ui.Context) {
	tp := &a.term
	panel := ui.Row(c).Fill().AlignItems(ui.Stretch).Background(colors(c).Editor).BorderWidth(1, 0, 0, 0).BorderColor(colors(c).Hairline).Bind(&tp.panelOf)
	panel.Children(func() {
		ui.Column(c).Grow(1).FillHeight().Children(func() {
			switch {
			case tp.view == panelTasks:
				a.taskView(c)
			case tp.view == panelReferences:
				a.referencesView(c)
			case tp.view == panelOutput:
				a.logView(c)
			case tp.view == panelCalls:
				a.callsPanel(c)
			case tp.loadErr != nil:
				a.message(c, locales.TerminalUnavailable(), tp.loadErr.Error(), "", nil)
			case tp.loading:
				ui.Row(c).Grow(1).FillWidth().Center().Gap(8).Children(func() {
					ui.Spinner(c)
					ui.Text(c, locales.MsgLoadingTheTerminal()).TextColor(colors(c).Muted)
				})
			case tp.active != nil:
				if tp.active.zoom != nil {
					a.legacyTermPaneView(c, tp.active, tp.active.zoom)
				} else {
					a.legacyTermNodeView(c, tp.active, tp.active.root)
				}
			}
		})
		a.legacyTermList(c)
	})
	tp.focused = tp.view == panelTerminal && panel.FocusWithin()
}

// legacyTermNodeView lays out the current split tree without the
// experiment's pane cards and headers.
func (a *App) legacyTermNodeView(c *ui.Context, tab *termTab, n *termNode) {
	if n == nil {
		return
	}
	if n.pane != nil {
		a.legacyTermPaneView(c, tab, n.pane)
		return
	}
	var box ui.Element
	if n.vertical {
		box = ui.Column(c)
	} else {
		box = ui.Row(c)
	}
	box.Grow(1).FillWidth().FillHeight().AlignItems(ui.Stretch)
	bounds := box.Bounds()
	box.Children(func() {
		share := min(max(n.ratio, 10), 90) / 100
		first := ui.Box(c).Grow(share).Basis(0).MinWidth(0).MinHeight(0)
		first.Children(func() { a.legacyTermNodeView(c, tab, n.first) })
		a.termDivider(c, n, bounds)
		second := ui.Box(c).Grow(1 - share).Basis(0).MinWidth(0).MinHeight(0)
		second.Children(func() { a.legacyTermNodeView(c, tab, n.second) })
	})
}

func (a *App) legacyTermPaneView(c *ui.Context, tab *termTab, p *termPane) {
	box := ui.Column(c.Key(p)).Grow(1).Fill()
	if len(tab.panes()) > 1 && tab.active == p {
		box.DrawOver(func(pt *ui.Painter, r ui.Rect) {
			pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, c.Theme().Accent, 0)
		})
	}
	box.Children(func() { a.termTerminalView(c, tab, p) })
	p.bounds = box.Bounds()
}

// legacyTermList is the strip down the panel's right side: actions, the
// panel's other views, then each terminal pane.
func (a *App) legacyTermList(c *ui.Context) {
	tp := &a.term
	ui.Column(c).Width(168).Shrink(0).FillHeight().Background(colors(c).TabBar).BorderWidth(0, 0, 0, 1).BorderColor(colors(c).Hairline).Children(func() {
		ui.Row(c).FillWidth().Height(26).Padding(0, 4).Gap(0).AlignItems(ui.Center).Children(func() {
			small := func(icon *ui.SVG, label, tip string) bool {
				return iconButton(c, icon, label, tip, false).Padding(3).Clicked()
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
			ui.Box(c).Grow(1)
			maxIcon, maxTip := icons.Maximize, locales.MsgMaximizeThePanel()
			if tp.maximized {
				maxIcon, maxTip = icons.Restore, locales.MsgRestoreThePanel()
			}
			compact := func(icon *ui.SVG, label, tip string) bool {
				b := ui.ButtonBase(c).Label(label).Tooltip(tip).Size(22, 22).Radius(6).Shrink(0).KeepFocus().Center()
				if b.Hovered() || b.Pressed() {
					b.Background(colors(c).Pill)
				}
				b.Children(func() { symbolIcon(c, icon, 12, colors(c).Muted) })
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
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(0, 4, 4, 4).Gap(1).Children(func() {
				a.legacyPanelRow(c, "output", panelOutput, locales.MsgOutput(), icons.Output)
				a.legacyPanelRow(c, "tasks", panelTasks, taskMessage("tasksTitle"), icons.Tasks)
				a.legacyPanelRow(c, "references", panelReferences, locales.MsgReferences(), icons.References)
				a.legacyPanelRow(c, "calls", panelCalls, a.hierarchyText(""), icons.Hierarchy)
				for i, tab := range tp.tabs {
					a.legacyTermTabRows(c, i, tab)
				}
			})
		})
	})
}

func (a *App) legacyPanelRow(c *ui.Context, key string, view panelView, label string, icon *ui.SVG) {
	tp := &a.term
	row := ui.Row(c.Key(key)).FillWidth().Height(24).Padding(0, 6).Gap(6).Radius(5).AlignItems(ui.Center).Label(label)
	if tp.view == view {
		row.Background(colors(c).SelectedRow)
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
			symbolIcon(c, icon, 16, colors(c).Muted)
		}
		ui.Text(c, label).FontSize(12)
	})
}

func (a *App) legacyTermTabRows(c *ui.Context, i int, tab *termTab) {
	panes := tab.panes()
	for j, p := range panes {
		a.legacyTermPaneRow(c, i, j, tab, p, len(panes) > 1)
	}
}

func (a *App) legacyTermPaneRow(c *ui.Context, i, j int, tab *termTab, p *termPane, nested bool) {
	tp := &a.term
	panes := tab.panes()
	active := tp.active == tab && tab.active == p && tp.view == panelTerminal
	row := ui.Row(c.Key(p)).Label(fmt.Sprintf(locales.MsgTerminalDD(), i+1, j+1)).FillWidth().Height(24).Padding(0, 4, 0, 6).Gap(6).Radius(5).AlignItems(ui.Center)
	hovered := row.Hovered()
	switch {
	case active:
		row.Background(colors(c).SelectedRow)
	case hovered:
		row.Background(colors(c).Pill)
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
			ui.Text(c, branch).FontSize(16).TextColor(colors(c).Muted)
		}
		symbolIcon(c, icons.Prompt, 16, colors(c).Muted)
		if p.attention {
			ui.Box(c).Size(7, 7).Shrink(0).Radius(4).Background(termAttentionColor(c))
		}
		title := p.title
		if title == "" {
			title = a.shellTitle()
		}
		t := ui.Text(c, title).FontSize(12).SingleLine().Ellipsis("…").MinWidth(0).Grow(1).Shrink(1)
		if !active {
			t.TextColor(colors(c).Muted)
		}
		if hovered {
			split := ui.ButtonBase(c).Label(fmt.Sprintf(locales.MsgSplitTerminalDD(), i+1, j+1)).Tooltip(fmt.Sprintf(locales.MsgSplitTerminalDD(), i+1, j+1)).Size(20, 20).Radius(3).Center().KeepFocus()
			split.Children(func() { symbolIcon(c, icons.SplitH, 16, colors(c).Muted) })
			split.OnClick(func() {
				tp.active, tab.active = tab, p
				tp.view = panelTerminal
				a.splitTerminal(false)
			})
			cl := ui.ButtonBase(c).Label(fmt.Sprintf(locales.MsgCloseTerminalDD(), i+1, j+1)).Tooltip(fmt.Sprintf(locales.MsgCloseTerminalDD(), i+1, j+1)).Size(20, 20).Radius(3).Center().KeepFocus()
			cl.Children(func() { symbolIcon(c, icons.Trash, 16, colors(c).Muted) })
			cl.OnClick(func() { a.closePane(p) })
		}
	})
}
