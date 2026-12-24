//go:build ios

package app

import (
	"see/internal/config"
)

// Phones have no shell to start: iOS gives an app no process to exec.
// The shared panel state stays, so output, tasks, references and calls
// still open where the desktop shows them, but no terminal is created.

func (a *App) toggleTerminal() {}

func (a *App) newTerminalTab()             { a.newTerminalTabAt(a.root) }
func (a *App) newTerminalTabAt(string)     {}
func (a *App) splitTerminal(bool)          {}
func (a *App) toggleTermZoom()             {}
func (a *App) closePane(*termPane)         {}
func (a *App) closeTermTab(*termTab)       {}
func (a *App) cycleTermTab(int)            {}
func (a *App) selectTermTab(*termTab)      {}
func (a *App) moveTermTab(*termTab, int)   {}
func (a *App) closeOtherTermTabs(*termTab) {}
func (a *App) activateTermTabNumber(int)   {}
func (a *App) startTermRename(*termTab)    {}
func (a *App) finishTermRename(bool)       {}
func (a *App) applyTerminalPrefs()         {}
func (a *App) restartTermPane(*termPane)   {}

func (a *App) closeTerminals() {
	for _, tab := range a.term.tabs {
		for _, p := range tab.panes() {
			if p.term != nil {
				p.term.Close()
			}
		}
	}
	a.term.tabs, a.term.active = nil, nil
	a.term.setLayout(false, false, a.term.view)
}

func (a *App) termSession() (tabs []config.TermTab, active int, open bool) {
	return nil, 0, false
}

func (a *App) openRestoredTerminals(config.Workspace) {}

func (a *App) termDir(dir string) string {
	if dir != "" {
		return dir
	}
	if a.root != "" {
		return a.root
	}
	return "."
}

func (a *App) paneDir(*termPane) string { return a.termDir("") }

func (a *App) shellTitle() string { return "Shell" }

func shellName() string { return "Shell" }

func (a *App) editorsAndPanel(editors func()) { editors() }

func (a *App) terminalPanel() {}

func (a *App) clearTerminal(p *termPane) {
	if p != nil && p.term != nil {
		p.term.ClearScreen()
	}
}
