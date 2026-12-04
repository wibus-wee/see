package app

// settingsNavigationDirection is the horizontal direction the content of
// the settings window enters from: 1 forward, -1 back, 0 no move. The
// pane's key restarts its scroll, so the direction must live in the
// window's state rather than in an element that disappears with the page.
type settingsNavigationDirection int

const (
	settingsEnterStill    settingsNavigationDirection = 0
	settingsEnterForward  settingsNavigationDirection = 1
	settingsEnterBackward settingsNavigationDirection = -1
)

// settingsPaneOrder numbers the panes in their sidebar order. Unknown
// panes sort after the ones listed, so a detail page keeps going forward.
func (a *App) settingsPaneOrder(pane string) int {
	pane = (&settingsState{pane: pane}).sectionPane()
	order := 0
	for _, p := range a.visibleSettings("") {
		if p.id == pane {
			return order
		}
		order++
	}
	return order
}

// settingsDirectionFor reports the direction a move from one pane to
// another reads as: down the sidebar enters from the right, up from the
// left; a history move takes the opposite direction, as a detail page does.
func (a *App) settingsDirectionFor(from, to string, history bool) settingsNavigationDirection {
	if from == to || from == "" {
		return settingsEnterStill
	}
	dir := settingsEnterForward
	if a.settingsPaneOrder(to) < a.settingsPaneOrder(from) {
		dir = settingsEnterBackward
	}
	if history {
		dir = -dir
	}
	return dir
}
