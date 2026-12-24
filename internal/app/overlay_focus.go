package app

import (
	"slices"

	"github.com/egoist/mygo/ui/editor"
)

type overlayFocusKind uint8

const (
	overlayFocusNone overlayFocusKind = iota
	overlayFocusEditor
	overlayFocusTerminal
	overlayFocusSidebarTree
	overlayFocusFindTree
	overlayFocusLargeDoc
)

// overlayFocusTarget records which surface held keyboard focus before an
// overlay or search bar opened so cancelling it can restore focus cleanly.
type overlayFocusTarget struct {
	kind     overlayFocusKind
	editor   *editor.State
	group    *group
	docPath  string
	termPane *termPane
}

// captureOverlayFocus snapshots the current keyboard focus target before an
// overlay or search bar takes focus.
func (a *App) captureOverlayFocus() overlayFocusTarget {
	if a.terminalFocused() {
		pane := a.term.focusedPane()
		if pane == nil {
			pane = a.term.activePane()
		}
		if pane != nil {
			return overlayFocusTarget{
				kind:     overlayFocusTerminal,
				termPane: pane,
			}
		}
	}
	if a.filter.list != nil && a.filter.list.FocusWithin() {
		return overlayFocusTarget{kind: overlayFocusSidebarTree}
	}
	if a.find.list != nil && a.find.list.FocusWithin() {
		return overlayFocusTarget{kind: overlayFocusFindTree}
	}
	if g := a.focus; g != nil {
		path := tabPath(g.active)
		if d := a.docs[path]; d != nil && d.largeDoc != nil {
			return overlayFocusTarget{
				kind:    overlayFocusLargeDoc,
				group:   g,
				docPath: path,
			}
		}
	}
	st := a.activeEditor()
	if st == nil {
		st = a.focusEditor
	}
	if st != nil {
		return overlayFocusTarget{
			kind:   overlayFocusEditor,
			editor: st,
			group:  a.focus,
		}
	}
	return overlayFocusTarget{}
}

// restoreOverlayFocus returns keyboard focus to target if it is still live,
// falling back to the active document when the recorded target is stale,
// exited, or closed.
func (a *App) restoreOverlayFocus(target overlayFocusTarget) {
	switch target.kind {
	case overlayFocusTerminal:
		if tab, ok := a.termPaneLive(target.termPane); ok {
			a.focusEditor = nil
			a.term.active = tab
			tab.active = target.termPane
			already := a.term.focusSignal().Peek() == target.termPane
			a.term.requestFocus(target.termPane)
			if already {
				bumpGitView(a.term.layoutRev)
			}
			return
		}
	case overlayFocusSidebarTree:
		if (a.sidebarOff == nil || !a.sidebarOff.Peek()) && a.navigator != nil && a.navigator.Peek() == navFiles {
			if a.filter.list != nil {
				a.filter.list.Focus()
				return
			}
			a.filter.focusTree = true
			a.filter.refreshView()
			return
		}
	case overlayFocusFindTree:
		if (a.sidebarOff == nil || !a.sidebarOff.Peek()) && a.navigator != nil && a.navigator.Peek() == navFind && a.find.list != nil {
			a.find.list.Focus()
			return
		}
	case overlayFocusLargeDoc:
		if a.focusLargeDoc(target.group, target.docPath) {
			return
		}
	case overlayFocusEditor:
		if g, ok := a.editorStateLive(target.editor); ok {
			a.focusEditor = target.editor
			if g != nil {
				g.touch()
			}
			return
		}
	}
	a.focusActiveDocument()
}

// focusActiveDocument restores keyboard focus to the active large-document
// viewport or the active live editor.
func (a *App) focusActiveDocument() {
	if g := a.focus; g != nil {
		if a.focusLargeDoc(g, tabPath(g.active)) {
			return
		}
	}
	if st := a.currentValidEditor(); st != nil {
		a.focusEditor = st
		if g, ok := a.editorStateLive(st); ok && g != nil {
			g.touch()
		}
	}
}

func (a *App) focusLargeDoc(g *group, path string) bool {
	if g == nil || path == "" || a.layout == nil || a.layout.find(g) == nil {
		return false
	}
	if tabPath(g.active) != path {
		return false
	}
	d := a.docs[path]
	if d == nil || d.largeDoc == nil {
		return false
	}
	ctrl := a.largeDocControlFor(g, d)
	ctrl.focusList = true
	if ctrl.list != nil {
		ctrl.list.Focus()
		return true
	}
	g.touch()
	return true
}

func (a *App) termPaneLive(p *termPane) (*termTab, bool) {
	if p == nil || p.exited || p.closed || !a.term.open || a.term.view != panelTerminal {
		return nil, false
	}
	for _, tab := range a.term.tabs {
		if tab == nil {
			continue
		}
		if slices.Contains(tab.panes(), p) {
			return tab, true
		}
	}
	return nil, false
}

func (a *App) editorStateLive(st *editor.State) (*group, bool) {
	if st == nil {
		return nil, false
	}
	for _, g := range a.groups() {
		if g == nil {
			continue
		}
		if g.eds[g.active] == st {
			return g, true
		}
	}
	return nil, false
}
