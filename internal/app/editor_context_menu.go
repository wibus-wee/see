package app

import (
	"runtime"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"see/locales"
)

func editorContextMenuText(key string, args map[string]any) string {
	return locales.Catalog.Format(i18n.Locale(), key, args)
}

func (a *App) editorContextMenu(menu *ui.Menu, g *group, d *doc, st *editor.State) {
	menu.Item(commandLabel("references.find")).Shortcut(ui.Shift, ui.KeyF12).OnClick(func() {
		a.observeFocusedGroup(g)
		a.findUsagesAt(false, g.pointerAnchor, g.pointerInEditor)
	})
	for _, kind := range []string{"implementation", "typeDefinition"} {
		item := menu.Item(commandLabel(navigationCommand(kind))).Disabled(!a.navigationEnabled(d.path, kind))
		if kind == "implementation" {
			item.Shortcut(ui.Cmd, ui.KeyF12)
		}
		item.OnClick(func() {
			a.goToLocation(g, d, st.Buffer.Offset(st.CursorPos()), kind)
		})
	}
	menu.Item(commandLabel("hierarchy.calls")).OnClick(func() {
		a.observeFocusedGroup(g)
		a.showCallHierarchyAt(g)
	})
	menu.Item(commandLabel("definition.peek")).Shortcut(ui.Alt, ui.KeyF12).Disabled(!a.navigationEnabled(d.path, "peek")).OnClick(func() {
		a.peekDefinition(g, d, st.Buffer.Offset(st.CursorPos()))
	})
	if _, ok := g.regexAtCaret(d, st); ok {
		menu.Item(commandLabel("regex.playground")).OnClick(func() {
			a.openRegexPlaygroundFor(g, d, st)
		})
	}

	menu.Separator()
	menu.Item(commandLabel("symbol.rename")).Disabled(st.ReadOnly || !a.renameEnabled(d.path)).Shortcut(0, ui.KeyF2).OnClick(func() {
		a.renameSymbolAt(g, d, st)
	})
	menu.Item(commandLabel("codeAction.show")).Disabled(st.ReadOnly || !a.codeActionsEnabled(d.path)).OnClick(func() {
		a.codeActionAtPoint(g, d, st, false)
	})
	_, _, mods, key := editAllScopeShortcut(runtime.GOOS)
	scopeItem := menu.Item(commandLabel("edit.allInScope")).Disabled(!a.scopeEditCommandEnabled(g, d, st)).Shortcut(mods, key)
	if !a.scopeEditCommandEnabled(g, d, st) && a.serverFor(d.path) == nil {
		scopeItem.Tooltip(scopeEditText("scopeEditNoLanguageServer", nil))
	}
	scopeItem.OnClick(func() {
		a.editAllInScopeFor(g, d, st)
	})
	formatDoc, formatRange := a.formatEnabled(d.path)
	menu.Item(commandLabel("format.document")).Disabled(st.ReadOnly || !formatDoc).Shortcut(ui.Shift|ui.Alt, ui.KeyF).OnClick(func() {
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
