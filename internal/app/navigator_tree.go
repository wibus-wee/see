package app

import (
	"path/filepath"
	"runtime"
	"see/locales"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// projectTreeMenu fills the context menu of a project tree row, in the
// sections a file browser's menu keeps: the folder's own actions, then new
// file and folder, the openers, the copies, rename and delete, and the
// file's Git history. Items that have a key show it, the key the tree or
// the window runs for the same action.
func (a *App) projectTreeMenu(m *ui.Menu, p string, dir, isWorkspaceRoot bool) {
	t := &treeMenu{m: m}
	if isWorkspaceRoot && a.multiRootWorkspacesEnabled() {
		t.item(workspaceAddFolderLabel()).Disabled(a.find.replacing).OnClick(func() {
			a.addWorkspaceFolderDialog()
		})
		t.item(workspaceRemoveFolderLabel()).Disabled(len(a.workspaceFolders) <= 1 || a.find.replacing).OnClick(func() {
			a.removeWorkspaceFolder(p)
		})
		t.sep()
	}
	targetDir := p
	if !dir {
		targetDir = filepath.Dir(p)
	}

	t.item(locales.MsgNewFile()).OnClick(func() { a.beginEntry(targetDir, false) })
	t.item(locales.MsgNewFolderEllipsis()).OnClick(func() { a.beginEntry(targetDir, true) })
	t.sep()

	if !dir {
		t.item(locales.MsgOpen()).OnClick(func() { a.openFromTree(p, false) })
		t.item(locales.MsgOpenWithDefaultApp()).OnClick(func() { a.openInDefaultApp(p) })
		if runtime.GOOS == "darwin" {
			mods, key := quickLookShortcut()
			t.item(locales.QuickLook()).Shortcut(mods, key).OnClick(func() { a.quickLook(p) })
		}
	}
	revealMods, revealKey := revealShortcut()
	t.item(showInFolderLabel()).Shortcut(revealMods, revealKey).OnClick(func() {
		mygo.Shell.ShowItemInFolder(p)
	})
	termMods, termKey := externalTerminalShortcut()
	t.item(commandLabel("terminal.openExternal")).Shortcut(termMods, termKey).Disabled(!a.terminalDirOK(targetDir)).OnClick(func() {
		a.openExternalTerminalAt(targetDir)
	})
	if dir {
		t.item(locales.MsgNewTerminalHere()).OnClick(func() { a.newTerminalTabAt(p) })
	}
	t.sep()

	copyMods, copyKey := copyShortcut()
	t.item(locales.Copy()).Shortcut(copyMods, copyKey).OnClick(func() { a.copyFile(p) })
	pathMods, pathKey := copyPathShortcut()
	t.item(locales.MsgCopyPath()).Shortcut(pathMods, pathKey).OnClick(func() { a.copyText(p) })
	relMods, relKey := copyRelativePathShortcut()
	t.item(locales.MsgCopyRelativePath()).Shortcut(relMods, relKey).OnClick(func() {
		a.copyText(a.workspacePath(p))
	})
	t.item(locales.MsgCopyFileName()).OnClick(func() { a.copyText(filepath.Base(p)) })
	t.sep()

	if !isWorkspaceRoot {
		renameMods, renameKey := renameShortcut()
		t.item(locales.MsgRenameEllipsis()).Shortcut(renameMods, renameKey).OnClick(func() {
			a.beginRename(p)
		})
		trashMods, trashKey := trashShortcut()
		t.item(locales.MoveToTrash()).Shortcut(trashMods, trashKey).OnClick(func() {
			a.requestTrash(p)
		})
	}
	if !dir && a.git.root != "" {
		t.sep()
		t.submenu(locales.MsgGitNavigator(), func(m *ui.Menu) {
			m.Item(commandLabel("history.file")).OnClick(func() {
				a.showFileHistory(p)
			})
		})
	}
}

// treeMenu adds a row's menu items and its separators. A separator is
// added only when another item follows it, and never twice: an item a
// condition leaves out then never leaves a leading, doubled or trailing
// line in the menu.
type treeMenu struct {
	m      *ui.Menu
	rows   int
	broken bool
}

// sep asks for a separator before the next item.
func (t *treeMenu) sep() {
	if t.rows > 0 {
		t.broken = true
	}
}

func (t *treeMenu) begin() {
	if t.broken {
		t.m.Separator()
		t.broken = false
	}
	t.rows++
}

func (t *treeMenu) item(label string) *ui.MenuItem {
	t.begin()
	return t.m.Item(label)
}

func (t *treeMenu) submenu(label string, build func(*ui.Menu)) {
	t.begin()
	t.m.Submenu(label, build)
}

// handleProjectTreeKey runs the keys the project tree takes beyond what
// its list does: the modal navigator's while it is on, and the row's file
// actions, as the keys the row's context menu shows them. Escape leaves
// the tree for the document.
func (a *App) handleProjectTreeKey(ev ui.KeyEvent, tree *ui.TreeElement[string, string], items func() []string, children func(string) []string) bool {
	if a.handleFileTreeModalKey(ev, tree, items, children) {
		return true
	}
	f := &a.filter
	p := f.selected.Peek()
	if ev.Key == ui.KeyEscape && ev.Mods == 0 {
		f.modalNav.Reset()
		a.focusActiveDocument()
		return true
	}
	if p == "" || isPlaceholder(p) {
		return false
	}
	trashMods, trashKey := trashShortcut()
	termMods, termKey := externalTerminalShortcut()
	switch {
	case ev.Key == ui.KeySpace && ev.Mods == 0:
		if runtime.GOOS == "darwin" && !a.isTreeDir(p) {
			a.quickLook(p)
			return true
		}
	case ev.Key == ui.KeyF2 && ev.Mods == 0:
		a.beginRename(p)
		return true
	case ev.Key == ui.KeyEnter && ev.Mods == 0 && runtime.GOOS == "darwin" && !a.isWorkspaceFolder(p):
		a.beginRename(p)
		return true
	case ev.Mods == trashMods && ev.Key == trashKey:
		a.requestTrash(p)
		return true
	case ev.Mods == termMods && ev.Key == termKey:
		if a.cfg != nil && !a.cfg.Modules.TerminalEnabled() {
			return false
		}
		dir := p
		if !a.isTreeDir(p) {
			dir = filepath.Dir(p)
		}
		if !a.terminalDirOK(dir) {
			return false
		}
		a.openExternalTerminalAt(dir)
		return true
	}
	return false
}

// quickLook opens p in the system's preview, Quick Look on macOS.
func (a *App) quickLook(p string) {
	if err := a.host.PreviewItem(p); err != nil {
		a.fail(locales.MsgCouldNotPreviewFile() + err.Error())
	}
}

// openInDefaultApp opens p in whatever application handles it.
func (a *App) openInDefaultApp(p string) {
	if err := mygo.Shell.OpenPath(p); err != nil {
		a.fail(locales.MsgCouldNotOpen() + filepath.Base(p) + ": " + err.Error())
	}
}

// focusProjectNavigator shows the project tree and gives it the keyboard:
// the sidebar opens on it and the row chosen there takes the keys.
func (a *App) focusProjectNavigator() {
	if a.rightNavigator == navFiles {
		a.setRightSidebarOpen(true)
		a.setRightSidebarTab(rightSidebarNavigatorTab)
	} else {
		a.sidebarOff.Set(false)
		a.navigator.Set(navFiles)
	}
	a.filter.focus = false
	a.filter.focusTree = true
	a.filter.refreshView()
}

// projectTreeShown reports whether the project tree shows, in either
// sidebar: the tree's chosen row is what its commands act on only then.
func (a *App) projectTreeShown() bool {
	if a.rightNavigator == navFiles {
		return a.rightSidebarOpen()
	}
	return a.navigator != nil && a.navigator.Peek() == navFiles && (a.sidebarOff == nil || !a.sidebarOff.Peek())
}

// collapseProjectTree closes every folder of the project tree and drops
// the row chosen, as the heading's button does.
func (a *App) collapseProjectTree() {
	a.treeOpen.Clear()
	a.filter.selected.Set("")
	a.reveal = ""
	a.treeRow = -1
}

// fileCommandTarget is the path the project tree's commands act on: the
// row chosen in the tree while it shows, else the active file, else the
// folder.
func (a *App) fileCommandTarget() string {
	if a.projectTreeShown() && a.filter.selected != nil {
		if p := a.filter.selected.Peek(); p != "" && !isPlaceholder(p) {
			return p
		}
	}
	if p := a.activeProjectFile(); p != "" {
		return p
	}
	return a.root
}

// fileCommand runs fn with the path the project tree's commands act on,
// when the window has one.
func (a *App) fileCommand(fn func(p string)) {
	if p := a.fileCommandTarget(); p != "" {
		fn(p)
	}
}

// The project tree's commands, each on the path the tree acts on, as
// command id to this function.
func (a *App) copyTargetPath() { a.fileCommand(func(p string) { a.copyText(p) }) }
func (a *App) copyTargetRelativePath() {
	a.fileCommand(func(p string) { a.copyText(a.workspacePath(p)) })
}
func (a *App) copyTargetFileName()     { a.fileCommand(func(p string) { a.copyText(filepath.Base(p)) }) }
func (a *App) revealTarget()           { a.fileCommand(func(p string) { mygo.Shell.ShowItemInFolder(p) }) }
func (a *App) openTargetInDefaultApp() { a.fileCommand(a.openInDefaultApp) }
func (a *App) renameTarget()           { a.fileCommand(a.beginRename) }
func (a *App) trashTarget()            { a.fileCommand(a.requestTrash) }

// beginEntryInTree starts a new file or folder in the tree's chosen
// folder, or the folder itself, as the tree's New File and New Folder do.
func (a *App) beginEntryInTree(folder bool) {
	if a.root == "" {
		return
	}
	a.beginEntry(a.entryTarget(), folder)
}

// The keys the project tree's file actions take, and that its context menu
// shows. The commands in commands.go take the same chords, so the menu and
// the command palette name one shortcut; the rest belong to the tree
// alone, so they never take ⌘⌫ (delete to the line start) or F2 (rename
// the symbol) from the editor.
func quickLookShortcut() (ui.Modifiers, ui.Key) { return 0, ui.KeySpace }

func copyShortcut() (ui.Modifiers, ui.Key) { return ui.Cmd, ui.KeyC }

func externalTerminalShortcut() (ui.Modifiers, ui.Key) { return ui.Cmd | ui.Shift, ui.KeyC }

func revealShortcut() (ui.Modifiers, ui.Key) { return ui.Cmd | ui.Alt, ui.KeyR }

func copyPathShortcut() (ui.Modifiers, ui.Key) { return ui.Cmd | ui.Alt, ui.KeyC }

func copyRelativePathShortcut() (ui.Modifiers, ui.Key) { return ui.Cmd | ui.Alt | ui.Shift, ui.KeyC }

func renameShortcut() (ui.Modifiers, ui.Key) {
	if runtime.GOOS == "darwin" {
		return 0, ui.KeyEnter
	}
	return 0, ui.KeyF2
}

func trashShortcut() (ui.Modifiers, ui.Key) {
	if runtime.GOOS == "darwin" {
		return ui.Cmd, ui.KeyBackspace
	}
	return 0, ui.KeyDelete
}
