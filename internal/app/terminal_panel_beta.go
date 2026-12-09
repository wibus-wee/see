package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"see/locales"
)

// terminalPanelBeta is the experimental bottom panel: its views across
// the top, terminal tabs under them, and terminals as split panes.
func (a *App) terminalPanelBeta() {
	tp := &a.term
	// TODO(mygo 1.0): .Background(colors().Editor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(colors().Hairline) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
	panel := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(colors().Editor), s.BorderColor(colors().Hairline), s.BorderWidth(1, 0, 0, 0)).Bind(&tp.panelOf)
	panel.Children(func() {
		a.termViewBar()
		if tp.view == panelTerminal {
			a.termTabsBar()
		}
		ui.Column().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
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
			default:
				a.termPanes()
			}
		})
	})
	tp.focused = tp.view == panelTerminal && panel.FocusWithin()
}
