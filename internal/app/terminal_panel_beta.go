package app

import (
	"github.com/egoist/mygo/ui"
	"see/locales"
)

// terminalPanelBeta is the experimental bottom panel: its views across
// the top, terminal tabs under them, and terminals as split panes.
func (a *App) terminalPanelBeta(c *ui.Context) {
	tp := &a.term
	panel := ui.Column(c).Fill().Background(colors(c).Editor).BorderWidth(1, 0, 0, 0).BorderColor(colors(c).Hairline).Bind(&tp.panelOf)
	panel.Children(func() {
		a.termViewBar(c)
		if tp.view == panelTerminal {
			a.termTabsBar(c)
		}
		ui.Column(c).Grow(1).FillWidth().Children(func() {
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
			default:
				a.termPanes(c)
			}
		})
	})
	tp.focused = tp.view == panelTerminal && panel.FocusWithin()
}
