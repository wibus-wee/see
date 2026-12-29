package app

import (
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"see/locales"
)

func editorContextMenuText(key string, args map[string]any) string {
	return locales.Catalog.Format(i18n.Locale(), key, args)
}

func (a *App) editorContextMenu(menu *ui.Menu, g *group, d *doc, st *editor.State) {
	a.applyCommandShortcut(menu.Item(commandLabel("references.find")), "references.find").OnClick(func() {
		a.observeFocusedGroup(g)
		a.findUsagesAt(false, g.pointerAnchor, g.pointerInEditor)
	})
	for _, kind := range []string{"implementation", "typeDefinition"} {
		item := menu.Item(commandLabel(navigationCommand(kind))).Disabled(!a.navigationEnabled(d.path, kind))
		if kind == "implementation" {
			a.applyCommandShortcut(item, "implementation.goto")
		}
		item.OnClick(func() {
			a.goToLocation(g, d, st.Buffer.Offset(st.CursorPos()), kind)
		})
	}
	menu.Item(commandLabel("hierarchy.calls")).OnClick(func() {
		a.observeFocusedGroup(g)
		a.showCallHierarchyAt(g)
	})
	a.applyCommandShortcut(menu.Item(commandLabel("definition.peek")), "definition.peek").Disabled(!a.navigationEnabled(d.path, "peek")).OnClick(func() {
		a.peekDefinition(g, d, st.Buffer.Offset(st.CursorPos()))
	})
	if _, ok := g.regexAtCaret(d, st); ok {
		menu.Item(commandLabel("regex.playground")).OnClick(func() {
			a.openRegexPlaygroundFor(g, d, st)
		})
	}

	menu.Separator()
	a.applyCommandShortcut(menu.Item(commandLabel("symbol.rename")), "symbol.rename").Disabled(st.ReadOnly || !a.renameEnabled(d.path)).OnClick(func() {
		a.renameSymbolAt(g, d, st)
	})
	menu.Item(commandLabel("codeAction.show")).Disabled(st.ReadOnly || !a.codeActionsEnabled(d.path)).OnClick(func() {
		a.codeActionAtPoint(g, d, st, false)
	})
	scopeItem := a.applyCommandShortcut(menu.Item(commandLabel("edit.allInScope")), "edit.allInScope").Disabled(!a.scopeEditCommandEnabled(g, d, st))
	if !a.scopeEditCommandEnabled(g, d, st) && a.serverFor(d.path) == nil {
		scopeItem.Tooltip(scopeEditText("scopeEditNoLanguageServer", nil))
	}
	scopeItem.OnClick(func() {
		a.editAllInScopeFor(g, d, st)
	})
	formatDoc, formatRange := a.formatEnabled(d.path)
	a.applyCommandShortcut(menu.Item(commandLabel("format.document")), "format.document").Disabled(st.ReadOnly || !formatDoc).OnClick(func() {
		a.formatAt(g, d, st, false)
	})
	if !st.ReadOnly && formatRange && hasSelection(st) {
		menu.Item(commandLabel("format.selection")).OnClick(func() {
			a.formatAt(g, d, st, true)
		})
	}

	menu.Separator()
	menu.Submenu(editorContextMenuText("editorContextHistoryCompare", nil), func(m *ui.Menu) {
		if b, ok := a.lineBlame(d, st); ok && !b.Uncommitted {
			m.Item(commandLabel("git.revealLineCommit")).OnClick(func() {
				a.revealLogCommit(b.Hash)
			})
			m.Separator()
		}
		if !d.untitled {
			m.Item(commandLabel("history.file")).OnClick(func() { a.showFileHistory(d.path) })
			m.Item(commandLabel("history.selection")).OnClick(func() { a.showSelectionHistory() })
		}
		localHistoryItem := m.Item(commandLabel("history.local")).Disabled(!a.localHistorySupported(d))
		if !a.localHistorySupported(d) {
			localHistoryItem.Tooltip(localHistoryText("localHistoryUnsupported"))
		}
		localHistoryItem.OnClick(func() { a.showLocalHistory(g, d) })
		m.Item(commandLabel("history.comparePrevious")).OnClick(func() {
			a.compareWithPreviousVersion()
		})
		m.Item(commandLabel("history.compare")).OnClick(func() {
			a.showRevision(g, d, "")
		})
	})
	if !d.untitled {
		menu.Submenu(editorContextMenuText("editorContextCopyShare", nil), func(m *ui.Menu) {
			a.linkItems(m, d, st)
		})
	}
}
