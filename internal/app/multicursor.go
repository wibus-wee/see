package app

import (
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/locales"
)

// multiCursorStatus describes the editor's multiple cursors or selections
// for the status bar, or "" for a single cursor.
func multiCursorStatus(st *editor.State) string {
	if st == nil {
		return ""
	}
	sels := st.Selections()
	if len(sels) < 2 {
		return ""
	}
	key := "msgMultiCursorCursors"
	for _, s := range sels {
		if !s.Empty() {
			key = "msgMultiCursorSelections"
			break
		}
	}
	return locales.Catalog.Format(i18n.Locale(), key, map[string]any{"count": len(sels)})
}

// collapseMultiCursor keeps the newest selection of an editor with several,
// as Escape does, and reports whether it changed anything.
func collapseMultiCursor(st *editor.State) bool {
	if st == nil || len(st.Selections()) < 2 {
		return false
	}
	st.SetSelections(st.Selection())
	return true
}

func (a *App) editorStatusRevision() *ui.Signal[uint64] {
	if a.editorStatusRev == nil {
		a.editorStatusRev = ui.NewSignal(uint64(0))
	}
	return a.editorStatusRev
}

func (a *App) bumpEditorStatus() { bumpGitView(a.editorStatusRevision()) }

// scheduleEditorStatus bumps the status after an editor input has been
// handled: the editor's selection changes on dispatch, after OnInput.
func (a *App) scheduleEditorStatus(c *ui.Context) {
	if c == nil || a.editorStatusScheduled {
		return
	}
	a.editorStatusScheduled = true
	c.After(0, func() {
		a.editorStatusScheduled = false
		a.bumpEditorStatus()
	})
}

func (a *App) collapseMultiCursorSelection() {
	if collapseMultiCursor(a.activeEditor()) {
		a.bumpEditorStatus()
	}
}

// clearScopeEditState drops an Edit All in Scope session or pending
// request that belongs to st, as leaving or closing its document does.
func (a *App) clearScopeEditState(st *editor.State) bool {
	if st == nil {
		return false
	}
	changed := false
	if a.scopeEdit.modeState == st {
		a.scopeEdit.modeState, a.scopeEdit.modeGroup, a.scopeEdit.modePath = nil, nil, ""
		changed = true
	}
	if a.scopeEdit.pendingState == st {
		a.cancelScopeEditRequest()
		changed = true
	}
	if changed {
		bumpGitView(a.scopeEdit.revision)
		a.bumpEditorStatus()
	}
	return changed
}

// leaveEditorTab ends transient editing state in a document tab that is no
// longer the active one: multi-cursor selections collapse to the newest
// cursor, and an Edit All in Scope session or request for it is dropped.
func (a *App) leaveEditorTab(g *group, tab string) {
	if g == nil || tab == "" || isDiffTab(tab) || isMarkdownTab(tab) {
		return
	}
	st := g.eds[tabPath(tab)]
	if st == nil {
		return
	}
	if collapseMultiCursor(st) {
		a.bumpEditorStatus()
	}
	a.clearScopeEditState(st)
}
