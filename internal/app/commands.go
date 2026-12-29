package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"see/internal/tasks"
	"see/locales"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

type command struct {
	id              string
	name, mods, key string
	shortcutMods    ui.Modifiers
	shortcutKey     ui.Key
	run             func(*App)
}

var (
	platformCommands     []command
	platformCommandsOnce sync.Once
)

// commands builds the command table on first use. It must not be a
// package-level value: the labels go through i18n, which asks the app
// for its locale, and on a phone that reaches the running host — a host
// that does not exist during package initialization.
func commands() []command {
	platformCommandsOnce.Do(func() { platformCommands = commandsFor(runtime.GOOS) })
	return platformCommands
}

func commandsFor(goos string) []command {
	backMods, forwardMods := "Ctrl+", "Ctrl+Shift+"
	if goos != "darwin" {
		backMods, forwardMods = "Ctrl+Alt+", "Ctrl+Alt+Shift+"
	}
	replaceLabel, replaceKeyName, replaceMods, replaceKey := fileReplaceShortcutFor(goos)
	docItemsLabel, docItemsKeyName, docItemsMods, docItemsKey, groupFilesLabel, groupFilesKeyName, groupFilesMods, groupFilesKey := jumpBarShortcutsFor(goos)
	scopeLabel, scopeKeyName, scopeMods, scopeKey := editAllScopeShortcut(goos)
	counterpartLabel, counterpartMods := counterpartShortcut(goos)
	methodLabel, methodMods := methodShortcut(goos)
	maximizeLabel, maximizeMods := maximizeEditorShortcut(goos)
	cmds := []command{
		{"font.bigger", "Bigger", "Cmd+", "=", ui.Cmd, ui.KeyEqual, func(a *App) { a.changeEditorFontSize(1) }},
		{"font.smaller", "Smaller", "Cmd+", "-", ui.Cmd, ui.KeyMinus, func(a *App) { a.changeEditorFontSize(-1) }},
		{"font.reset", "Reset Editor Font Size", "", "", 0, 0, func(a *App) { a.setEditorFontSize(13) }},
		{"file.new", "New File", "Cmd+", "N", ui.Cmd, ui.KeyN, func(a *App) { a.newFile() }},
		{"workbench.commandPalette", "Command Palette", "Cmd+Shift+", "P", ui.Cmd | ui.Shift, ui.KeyP, func(a *App) { a.openPalette() }},
		{"window.new", "New Window", "Cmd+Shift+", "N", ui.Cmd | ui.Shift, ui.KeyN, func(a *App) {
			a.host.OpenProjectWindow("")
		}},
		{"folder.open", "Open Folder", "Cmd+", "O", ui.Cmd, ui.KeyO, func(a *App) { a.openFolderDialog() }},
		{"file.openQuickly", "Open Quickly", "Cmd+Shift+", "O", ui.Cmd | ui.Shift, ui.KeyO, func(a *App) { a.openQuickly() }},
		{"problems.show", "Show Problems", "Cmd+Shift+", "M", ui.Cmd | ui.Shift, ui.KeyM, (*App).showProblems},
		{"help.quick", "Show Quick Help", "Alt+Cmd+", "K", ui.Alt | ui.Cmd, ui.KeyK, func(a *App) { a.showQuickHelpAtCaret() }},
		{"regex.playground", "Test Regex", "", "", 0, 0, func(a *App) { a.openRegexPlayground() }},
		{"view.toggleRightSidebar", "Right Sidebar", "Alt+Cmd+", "B", ui.Cmd | ui.Alt, ui.KeyB, func(a *App) { a.toggleRightSidebar() }},
		{"problem.next", "Next Problem", "", "F8", 0, ui.KeyF8, func(a *App) { a.goToProblem(1) }},
		{"problem.previous", "Previous Problem", "Shift+", "F8", ui.Shift, ui.KeyF8, func(a *App) { a.goToProblem(-1) }},
		{"line.goto", "Go to Line", "Ctrl+", "G", ui.Ctrl, ui.KeyG, func(a *App) {
			if a.canGoToLine() {
				a.openQuickPanel(":")
			}
		}},
		{"navigator.reveal", "Reveal in Project", "Cmd+Shift+", "J", ui.Cmd | ui.Shift, ui.KeyJ, func(a *App) {
			a.revealInProjectNavigator(a.activeProjectFile())
		}},
		{"symbols.file", "Search File Symbols", "Alt+Cmd+", "O", ui.Alt | ui.Cmd, ui.KeyO, func(a *App) { a.openQuickPanel("@") }},
		{"symbols.workspace", "Search Workspace Symbols", "Cmd+", "T", ui.Cmd, ui.KeyT, func(a *App) { a.openQuickPanel("#") }},
		{"markdown.preview", "Open Preview", "Cmd+Shift+", "V", ui.Cmd | ui.Shift, ui.KeyV, func(a *App) { a.openMarkdownTab(a.focus) }},
		{"search.workspace", "Find in Workspace", "Cmd+Shift+", "F", ui.Cmd | ui.Shift, ui.KeyF, func(a *App) {
			a.openFindNavigator()
		}},
		{"search.replaceWorkspace", "Replace in Workspace", "Cmd+Shift+", "H", ui.Cmd | ui.Shift, ui.KeyH, func(a *App) {
			a.openFindNavigator()
			a.find.showReplace = true
			a.find.replace.Set(true)
		}},
		{"outline.show", "Show Outline", "Alt+Cmd+", "3", ui.Cmd | ui.Alt, ui.Key3, func(a *App) { a.sidebarOff.Set(false); a.navigator.Set(navOutline) }},
		{"bookmarks.show", "Show Bookmarks", "Alt+Cmd+", "4", ui.Cmd | ui.Alt, ui.Key4, func(a *App) { a.sidebarOff.Set(false); a.navigator.Set(navBookmarks) }},
		{"bookmark.toggle", "Toggle Bookmark", "Shift+Alt+Cmd+", "B", ui.Shift | ui.Alt | ui.Cmd, ui.KeyB, func(a *App) { a.toggleBookmark() }},
		{"jumpbar.documentItems", "Show Document Items", docItemsLabel, docItemsKeyName, docItemsMods, docItemsKey, func(a *App) { a.openJumpSymbolPicker(a.focus) }},
		{"jumpbar.groupFiles", "Show Group Files", groupFilesLabel, groupFilesKeyName, groupFilesMods, groupFilesKey, func(a *App) {
			if g := a.focus; g != nil && g.jumpFilesMenu != nil {
				g.jumpFilesDirect = true
				g.jumpFilesMenu.Set(true)
			}
		}},
		{"counterpart.next", "Next Counterpart", counterpartLabel, "↓", counterpartMods, ui.KeyDown, func(a *App) { a.switchCounterpart(1) }},
		{"counterpart.previous", "Previous Counterpart", counterpartLabel, "↑", counterpartMods, ui.KeyUp, func(a *App) { a.switchCounterpart(-1) }},
		{"git.show", "Show Git", "Ctrl+Shift+", "G", ui.Ctrl | ui.Shift, ui.KeyG, func(a *App) { a.sidebarOff.Set(false); a.navigator.Set(navGit); a.refreshGitForUser() }},
		{"git.showHistory", "Git: Show History", "", "", 0, 0, func(a *App) {
			a.sidebarOff.Set(false)
			a.navigator.Set(navGit)
			a.git.historyClosed = false
			a.refreshGitForUser()
		}},
		{"search.editResults", "Edit Search Results", "", "", 0, 0, func(a *App) { a.openSearchEdit() }},
		{"git.reviewPullRequest", "Git: Review Pull Request", "", "", 0, 0, (*App).openPullRequestReview},
		{"git.reviewUncommitted", "Git: Review Uncommitted Changes", "", "", 0, 0, func(a *App) { a.openUncommittedReview(a.focus, "") }},
		{"git.showLog", "Git: Show Log", "Cmd+Shift+", "L", ui.Cmd | ui.Shift, ui.KeyL, func(a *App) { a.openGitLog() }},
		{"git.stash", "Git: Stash Changes…", "", "", 0, 0, func(a *App) { a.beginStash() }},
		{"history.file", "Show File History", "", "", 0, 0, func(a *App) { a.showActiveFileHistory() }},
		{"history.compare", "Compare with Revision…", "", "", 0, 0, func(a *App) { a.showActiveRevision() }},
		{"history.comparePrevious", "Compare with Previous Version", "", "", 0, 0, func(a *App) { a.compareWithPreviousVersion() }},
		{"history.selection", "Show Selection History", "", "", 0, 0, func(a *App) { a.showSelectionHistory() }},
		{"history.local", "Show Local History", "", "", 0, 0, func(a *App) { a.showActiveLocalHistory() }},
		{"git.revealHead", "Git: Reveal HEAD in Log", "", "", 0, 0, func(a *App) { a.revealLogRef("HEAD") }},
		{"git.jumpToDate", "Git: Jump to Date…", "", "", 0, 0, func(a *App) { a.openJumpToDate() }},
		{"git.revealLineCommit", "Show Line's Commit in Git Log", "", "", 0, 0, func(a *App) { a.revealLineCommit() }},
		{"editor.toggleMinimap", "Toggle Minimap", "", "", 0, 0, func(a *App) { a.cfg.HideMinimap = !a.cfg.HideMinimap; a.settingsChanged() }},
		{"editor.toggleReaderMode", "Toggle Reader Mode", "", "", 0, 0, func(a *App) { a.cfg.HideDocComments = !a.cfg.HideDocComments; a.settingsChanged() }},
		{"git.toggleBlame", "Toggle Inline Git Blame", "", "", 0, 0, func(a *App) { a.cfg.HideInlineBlame = !a.cfg.HideInlineBlame; a.settingsChanged() }},
		{"editor.showInvisibles", "Show Invisibles", "", "", 0, 0, func(a *App) { a.toggleInvisibles() }},
		{"editor.indentSpaces", "Indent Using Spaces", "", "", 0, 0, func(a *App) { a.setActiveIndent(editor.IndentSpaces, 0) }},
		{"editor.indentTabs", "Indent Using Tabs", "", "", 0, 0, func(a *App) { a.setActiveIndent(editor.IndentTabs, 0) }},
		{"editor.indentSize2", "Indent Size: 2", "", "", 0, 0, func(a *App) { a.setActiveIndent(editor.IndentAuto, 2) }},
		{"editor.indentSize4", "Indent Size: 4", "", "", 0, 0, func(a *App) { a.setActiveIndent(editor.IndentAuto, 4) }},
		{"editor.indentSize8", "Indent Size: 8", "", "", 0, 0, func(a *App) { a.setActiveIndent(editor.IndentAuto, 8) }},
		{"editor.toggleTypeHints", "Toggle Type Hints", "", "", 0, 0, func(a *App) { a.toggleTypeHints() }},
		{"diff.toggleInline", "Toggle Inline Diff", "Alt+Cmd+", "D", ui.Alt | ui.Cmd, ui.KeyD, func(a *App) { a.toggleDiffLayout() }},
		{"diff.toggleConnectors", "Toggle Diff Connectors", "", "", 0, 0, func(a *App) { a.toggleDiffConnectors() }},
		{"diff.toggleWhitespace", "Toggle Whitespace Changes", "Alt+Cmd+", "W", ui.Alt | ui.Cmd, ui.KeyW, func(a *App) { a.toggleDiffWhitespace() }},
		{"diff.jumpToSource", "Jump to Source", "", "F4", 0, ui.KeyF4, func(a *App) { a.jumpToDiffSource() }},
		{"change.next", "Next Change", "", "F7", 0, ui.KeyF7, func(a *App) { a.goToChange(1) }},
		{"change.previous", "Previous Change", "Shift+", "F7", ui.Shift, ui.KeyF7, func(a *App) { a.goToChange(-1) }},
		{"change.discard", "Discard Change", "", "", 0, 0, func(a *App) { a.discardChange() }},
		{"review.nextFile", "Next Review File", "Alt+Cmd+", "↓", ui.Alt | ui.Cmd, ui.KeyDown, func(a *App) { a.reviewStepFile(1) }},
		{"review.previousFile", "Previous Review File", "Alt+Cmd+", "↑", ui.Alt | ui.Cmd, ui.KeyUp, func(a *App) { a.reviewStepFile(-1) }},
		{"review.markViewedNext", "Mark Viewed and Next", "Alt+Cmd+", "V", ui.Alt | ui.Cmd, ui.KeyV, func(a *App) { a.reviewMarkViewedAndNext() }},
		{"review.addComment", "Add Review Comment", "Shift+Alt+", "C", ui.Shift | ui.Alt, ui.KeyC, func(a *App) { a.reviewAddCommentAtActive() }},
		{"git.fetch", "Git: Fetch", "", "", 0, 0, func(a *App) { a.gitFetch() }},
		{"git.pull", "Git: Pull", "", "", 0, 0, func(a *App) { a.gitPull() }},
		{"git.push", "Git: Push", "", "", 0, 0, func(a *App) { a.gitPush() }},
		{"git.switchBranch", "Git: Switch Branch…", "", "", 0, 0, func(a *App) { a.openBranchPicker(a.git.picker.anchor) }},
		{"files.filter", "Filter Files", "Alt+Cmd+", "J", ui.Alt | ui.Cmd, ui.KeyJ, func(a *App) {
			a.sidebarOff.Set(false)
			a.navigator.Set(navFiles)
			a.filter.focus = true
		}},
		{"files.focus", "Focus Project Navigator", "Alt+Cmd+", "E", ui.Cmd | ui.Alt, ui.KeyE, func(a *App) { a.focusProjectNavigator() }},
		{"files.newFile", "New File in Project", "", "", 0, 0, func(a *App) { a.beginEntryInTree(false) }},
		{"files.newFolder", "New Folder in Project", "", "", 0, 0, func(a *App) { a.beginEntryInTree(true) }},
		{"files.rename", "Rename…", "", "", 0, 0, func(a *App) { a.renameTarget() }},
		{"files.trash", "Move to Trash", "", "", 0, 0, func(a *App) { a.trashTarget() }},
		{"files.copyPath", "Copy Path", "Alt+Cmd+", "C", ui.Cmd | ui.Alt, ui.KeyC, func(a *App) { a.copyTargetPath() }},
		{"files.copyRelativePath", "Copy Relative Path", "Alt+Shift+Cmd+", "C", ui.Cmd | ui.Alt | ui.Shift, ui.KeyC, func(a *App) { a.copyTargetRelativePath() }},
		{"files.copyFileName", "Copy File Name", "", "", 0, 0, func(a *App) { a.copyTargetFileName() }},
		{"files.revealInFinder", "Reveal in Finder", "Alt+Cmd+", "R", ui.Cmd | ui.Alt, ui.KeyR, func(a *App) { a.revealTarget() }},
		{"files.openInDefaultApp", "Open with Default App", "", "", 0, 0, func(a *App) { a.openTargetInDefaultApp() }},
		{"files.collapseAll", "Collapse All Folders", "", "", 0, 0, func(a *App) { a.collapseProjectTree() }},
		{"files.refresh", "Refresh", "", "", 0, 0, func(a *App) { a.refreshAll() }},
		{"navigator.toggle", "Sidebar", "Cmd+", "B", ui.Cmd, ui.KeyB, func(a *App) { a.sidebarOff.Set(!a.sidebarOff.Get()) }},
		{"nav.back", "Go Back", backMods, "-", 0, ui.KeyMinus, func(a *App) { a.goBack() }},
		{"nav.forward", "Go Forward", forwardMods, "-", 0, ui.KeyMinus, func(a *App) { a.goForward() }},
		{"editorGroup.focusNext", "Focus Next Editor", "", "F6", 0, ui.KeyF6, func(a *App) { a.cycleEditorGroup(1) }},
		{"editorGroup.splitRight", "Split Editor Right", "", "", 0, 0, func(a *App) { a.splitActive(sideRight) }},
		{"editorGroup.splitDown", "Split Editor Down", "", "", 0, 0, func(a *App) { a.splitActive(sideBottom) }},
		{"editorGroup.focusPrevious", "Focus Previous Editor", "Shift+", "F6", ui.Shift, ui.KeyF6, func(a *App) { a.cycleEditorGroup(-1) }},
		{"tab.moveToNextEditor", "Move Tab to Next Editor", "", "", 0, 0, func(a *App) { a.moveTabToNextEditor() }},
		{"tab.next", "Next Tab", "Ctrl+", "Tab", ui.Ctrl, ui.KeyTab, func(a *App) { a.cycleTab(1) }},
		{"tab.previous", "Previous Tab", "Ctrl+Shift+", "Tab", ui.Ctrl | ui.Shift, ui.KeyTab, func(a *App) { a.cycleTab(-1) }},
		{"file.save", "Save", "Cmd+", "S", ui.Cmd, ui.KeyS, func(a *App) { a.saveActive() }},
		{"file.saveAll", "Save All", "Cmd+Shift+", "S", ui.Cmd | ui.Shift, ui.KeyS, func(a *App) { a.saveAll() }},
		{"tab.reopen", "Reopen Closed Tab", "Cmd+Shift+", "T", ui.Cmd | ui.Shift, ui.KeyT, func(a *App) { a.reopenClosedTab() }},
		{"tab.close", "Close Tab", "Cmd+", "W", ui.Cmd, ui.KeyW, func(a *App) {
			// As Xcode: the tab, and the window once no tab is left.
			if p := a.focus.active; p != "" {
				a.closeDoc(p)
			} else {
				a.host.CloseWindow()
			}
		}},
		{"tab.closeOthers", "Close Other Tabs", "", "", 0, 0, func(a *App) { a.closeTabs(a.focus, a.focus.active, closeOtherTabs) }},
		{"tab.closeRight", "Close Tabs to the Right", "", "", 0, 0, func(a *App) { a.closeTabs(a.focus, a.focus.active, closeRightTabs) }},
		{"tab.closeSaved", "Close Saved Tabs", "", "", 0, 0, func(a *App) { a.closeTabs(a.focus, a.focus.active, closeSavedTabs) }},
		{"editorGroup.addRight", "Add Editor on Right", "Cmd+", "D", ui.Cmd, ui.KeyD, func(a *App) { a.splitActive(sideRight) }},
		{"editorGroup.addBelow", "Add Editor Below", "Cmd+Shift+", "D", ui.Cmd | ui.Shift, ui.KeyD, func(a *App) { a.splitActive(sideBottom) }},
		{"editorGroup.maximize", "Maximize Editor", maximizeLabel, "Return", maximizeMods, ui.KeyEnter, func(a *App) { a.toggleMaximizeEditor() }},
		{"terminal.toggle", "Terminal", "Cmd+Shift+", "Y", ui.Cmd | ui.Shift, ui.KeyY, func(a *App) { a.toggleTerminal() }},
		{"go.build", "Go: Build Workspace", "Cmd+Shift+", "B", ui.Cmd | ui.Shift, ui.KeyB, func(a *App) { a.runGoTask(tasks.Build) }},
		{"go.test", "Go: Test Workspace", "", "", 0, 0, func(a *App) { a.runGoTask(tasks.Test) }},
		{"tasks.show", "Tasks: Show", "", "", 0, 0, func(a *App) { a.showTasks() }},
		{"tasks.stop", "Tasks: Stop", "", "", 0, 0, func(a *App) { a.stopGoTask() }},
		{"output.show", "Show Output", "", "", 0, 0, func(a *App) { a.showPanelView(panelOutput) }},
		{"terminal.new", "New Terminal", "Ctrl+Shift+", "`", ui.Ctrl | ui.Shift, ui.KeyBackquote, func(a *App) { a.newTerminalTab() }},
		{"terminal.splitRight", "Split Terminal Right", "Cmd+", "D", 0, 0, func(a *App) { a.splitTerminal(false) }},
		{"terminal.splitDown", "Split Terminal Down", "Cmd+Shift+", "D", 0, 0, func(a *App) { a.splitTerminal(true) }},
		{"terminal.zoom", "Zoom Terminal Pane", "", "", 0, 0, func(a *App) { a.toggleTermZoom() }},
		{"terminal.unzoom", "Show All Panes", "", "", 0, 0, func(a *App) { a.toggleTermZoom() }},
		{"terminal.closePane", "Close Terminal Pane", "Cmd+", "W", 0, 0, func(a *App) {
			if tab := a.term.active; tab != nil && tab.active != nil {
				a.closePane(tab.active)
			}
		}},
		{"terminal.closeTab", "Close Terminal Tab", "", "", 0, 0, func(a *App) {
			if tab := a.term.active; tab != nil {
				a.closeTermTab(tab)
			}
		}},
		{"terminal.nextTab", "Next Terminal Tab", "Cmd+Shift+", "]", 0, 0, func(a *App) { a.cycleTermTab(1) }},
		{"terminal.previousTab", "Previous Terminal Tab", "Cmd+Shift+", "[", 0, 0, func(a *App) { a.cycleTermTab(-1) }},
		{"terminal.renameTab", "Rename Terminal Tab", "", "", 0, 0, func(a *App) {
			if tab := a.term.active; tab != nil {
				a.selectTermTab(tab)
				a.startTermRename(tab)
			}
		}},
		{"terminal.clear", "Clear Terminal", "Cmd+", "K", 0, 0, func(a *App) {
			if tab := a.term.active; tab != nil {
				a.clearTerminal(tab.active)
			}
		}},
		{"terminal.openExternal", "Open in External Terminal", "Cmd+Shift+", "C", ui.Cmd | ui.Shift, ui.KeyC, func(a *App) { a.openExternalTerminal() }},
		{"app.settings", "Settings", "Cmd+", ",", ui.Cmd, ui.KeyComma, func(a *App) {
			a.host.OpenSettings()
		}},
		{"tab.keepPreview", "Keep Preview Tab", "", "", 0, 0, func(a *App) {
			if a.focus != nil {
				a.focus.preview = ""
			}
		}},
		{"shell.installSee", "Shell Command: Install 'see' Command in PATH", "", "", 0, 0, func(a *App) { a.installSee() }},
		{"shell.uninstallSee", "Shell Command: Uninstall 'see' Command from PATH", "", "", 0, 0, func(a *App) { a.uninstallSee() }},
	}
	addEditorCommand := func(id, name string, editorCmd editor.Command) command {
		return command{id: id, name: name, run: func(a *App) {
			if st := a.activeEditor(); st != nil {
				st.Run(editorCmd)
			}
		}}
	}
	cmds = append(cmds,
		command{"editor.signatureHelp", "Show Signature Help", "Ctrl+Shift+", "Space", ui.Ctrl | ui.Shift, ui.KeySpace, func(a *App) { a.showSignatureAtCaret() }},
		command{"find.file", "Find in File", "Cmd+", "F", 0, 0, func(a *App) {
			if st := a.activeEditor(); st != nil {
				st.Run(editor.Find)
			}
		}},
		command{"find.replaceFile", "Replace in File", replaceLabel, replaceKeyName, replaceMods, replaceKey, func(a *App) {
			if st := a.activeEditor(); st != nil {
				st.Run(editor.FindReplace)
			}
		}},
		command{"references.find", "Find References", "Shift+", "F12", ui.Shift, ui.KeyF12, func(a *App) { a.findUsages(false) }},
		command{"references.pin", "Pin References", "", "", 0, 0, func(a *App) { a.pinReferencesCommand() }},
		command{"references.callers", "Find Callers", "", "", 0, 0, func(a *App) { a.findUsages(true) }},
		command{"hierarchy.calls", "Show Call Hierarchy", "Shift+Alt+", "H", ui.Shift | ui.Alt, ui.KeyH, func(a *App) { a.showCallHierarchy() }},
		command{"hierarchy.types", "Show Type Hierarchy", "", "", 0, 0, func(a *App) { a.showTypeHierarchyAt(a.focus) }},
		command{"method.next", "Next Method", methodLabel, "↓", methodMods, ui.KeyDown, func(a *App) { a.goToMethod(1) }},
		command{"method.previous", "Previous Method", methodLabel, "↑", methodMods, ui.KeyUp, func(a *App) { a.goToMethod(-1) }},
		command{"definition.goto", "Go to Definition", "", "F12", 0, 0, func(a *App) {
			if st := a.activeEditor(); st != nil && st.OnDefinition != nil {
				st.OnDefinition(st.Buffer.Offset(st.CursorPos()))
			} else {
				a.goToDiffLocation("definition")
			}
		}},
		command{"definition.peek", "Peek Definition", "Alt+", "F12", ui.Alt, ui.KeyF12, func(a *App) { a.navigateActive("peek") }},
		command{"implementation.goto", "Go to Implementation", "Cmd+", "F12", ui.Cmd, ui.KeyF12, func(a *App) { a.navigateActive("implementation") }},
		command{"typeDefinition.goto", "Go to Type Definition", "", "", 0, 0, func(a *App) { a.navigateActive("typeDefinition") }},
		command{"codeAction.show", "Show Code Actions", "Cmd+", ".", ui.Cmd, ui.KeyPeriod, func(a *App) { a.showCodeActions() }},
		command{"symbol.rename", "Rename Symbol", "", "F2", 0, ui.KeyF2, func(a *App) { a.renameSymbol() }},
		command{"format.document", "Format Document", "Shift+Alt+", "F", ui.Shift | ui.Alt, ui.KeyF, func(a *App) { a.formatDocument() }},
		command{"format.selection", "Format Selection", "", "", 0, 0, func(a *App) { a.formatSelection() }},
		command{"edit.allInScope", "Edit All in Scope", scopeLabel, scopeKeyName, scopeMods, scopeKey, func(a *App) { a.editAllInScope() }},
		addEditorCommand("selection.all", "Select All", editor.SelectAll),
		command{"selection.collapse", "Collapse to Single Cursor", "", "", 0, 0, func(a *App) { a.collapseMultiCursorSelection() }},
		addEditorCommand("selection.nextOccurrence", "Select Next Occurrence", editor.SelectNext),
		addEditorCommand("selection.previousOccurrence", "Select Previous Occurrence", editor.SelectPrevious),
		addEditorCommand("selection.allOccurrences", "Select All Occurrences in File", editor.SelectAllMatches),
		addEditorCommand("selection.addCursorAbove", "Add Cursor Above", editor.AddCursorAbove),
		addEditorCommand("selection.addCursorBelow", "Add Cursor Below", editor.AddCursorBelow),
		command{"selection.expand", "Expand Selection", "Shift+Alt+", "↑", ui.Shift | ui.Alt, ui.KeyUp, func(a *App) { a.expandSelection() }},
		command{"selection.shrink", "Shrink Selection", "Shift+Alt+", "↓", ui.Shift | ui.Alt, ui.KeyDown, func(a *App) { a.shrinkSelection() }},
		addEditorCommand("selection.splitLines", "Split Selection into Lines", editor.SplitSelectionIntoLines),
		addEditorCommand("selection.undoChange", "Undo Selection Change", editor.UndoSelection),
		addEditorCommand("selection.redoChange", "Redo Selection Change", editor.RedoSelection),
		addEditorCommand("transform.upperCase", "Upper Case", editor.Uppercase),
		addEditorCommand("transform.lowerCase", "Lower Case", editor.Lowercase),
		addEditorCommand("transform.titleCase", "Title Case", editor.TitleCase),
		addEditorCommand("transform.snakeCase", "Snake Case", editor.SnakeCase),
		addEditorCommand("transform.kebabCase", "Kebab Case", editor.KebabCase),
		addEditorCommand("transform.camelCase", "Camel Case", editor.CamelCase),
		addEditorCommand("transform.pascalCase", "Pascal Case", editor.PascalCase),
		addEditorCommand("transform.sortLines", "Sort Lines", editor.SortLines),
		addEditorCommand("transform.reverseLines", "Reverse Lines", editor.ReverseLines),
		addEditorCommand("transform.uniqueLines", "Unique Lines", editor.UniqueLines),
		addEditorCommand("transform.joinLines", "Join Lines", editor.JoinLines),
		addEditorCommand("transform.trimTrailingWhitespace", "Trim Trailing Whitespace", editor.TrimTrailingWhitespace),
	)
	for n := 1; n <= 9; n++ {
		label := locales.CommandSelectTab(n)
		id := fmt.Sprintf("tab.select%d", n)
		if n == 9 {
			label = locales.CommandSelectLastTab()
			id = "tab.selectLast"
		}
		tabMods := "Cmd+"
		if goos != "darwin" && n == 6 {
			tabMods = "Ctrl+Alt+"
		}
		cmds = append(cmds, command{id, label, tabMods, fmt.Sprint(n), ui.Cmd, ui.Key1 + ui.Key(n-1), func(a *App) { a.activateTabNumber(n) }})
	}
	cmds = append(cmds, foldingCommands()...)
	for i := range cmds {
		cmds[i].shortcutMods = effectiveShortcutModifiers(goos, cmds[i].mods)
	}
	return cmds
}

func effectiveShortcutModifiers(goos, label string) ui.Modifiers {
	var mods ui.Modifiers
	for _, part := range strings.Split(strings.TrimSuffix(label, "+"), "+") {
		switch part {
		case "":
		case "Cmd":
			if goos == "darwin" {
				mods |= ui.Super
			} else {
				mods |= ui.Ctrl
			}
		case "Ctrl":
			mods |= ui.Ctrl
		case "Shift":
			mods |= ui.Shift
		case "Alt":
			mods |= ui.Alt
		default:
			panic(fmt.Sprintf("unknown command modifier %q", part))
		}
	}
	return mods
}

func editAllScopeShortcut(goos string) (string, string, ui.Modifiers, ui.Key) {
	if goos == "darwin" {
		return "Ctrl+Cmd+", "E", ui.Ctrl | ui.Super, ui.KeyE
	}
	return "Ctrl+Shift+", "E", ui.Ctrl | ui.Shift, ui.KeyE
}

func jumpBarShortcutsFor(goos string) (string, string, ui.Modifiers, ui.Key, string, string, ui.Modifiers, ui.Key) {
	if goos == "darwin" {
		return "Ctrl+", "6", ui.Ctrl, ui.Key6, "Ctrl+", "5", ui.Ctrl, ui.Key5
	}
	return "Ctrl+", "6", ui.Ctrl, ui.Key6, "Ctrl+Shift+", ";", ui.Ctrl | ui.Shift, ui.KeySemicolon
}

func fileReplaceShortcut() (string, string, ui.Modifiers, ui.Key) {
	return fileReplaceShortcutFor(runtime.GOOS)
}

func fileReplaceShortcutFor(goos string) (string, string, ui.Modifiers, ui.Key) {
	if goos == "darwin" {
		return "Alt+Cmd+", "F", ui.Alt | ui.Cmd, ui.KeyF
	}
	return "Ctrl+", "H", ui.Ctrl, ui.KeyH
}

func counterpartShortcut(goos string) (string, ui.Modifiers) {
	if goos == "darwin" {
		return "Ctrl+Cmd+", ui.Ctrl | ui.Cmd
	}
	return "Ctrl+Shift+", ui.Ctrl | ui.Shift
}

func maximizeEditorShortcut(goos string) (string, ui.Modifiers) {
	if goos == "darwin" {
		return "Ctrl+Cmd+Shift+", ui.Ctrl | ui.Cmd | ui.Shift
	}
	return "Ctrl+Alt+Shift+", ui.Ctrl | ui.Alt | ui.Shift
}

func (a *App) openPalette() {
	a.openQuickPanel(">")
}

// installSee reports what it did, for the settings card to mirror
// inline besides the feedback the toast or the banner carries.
func (a *App) installSee() string {
	fail := func(msg string) string { a.fail(msg); return msg }
	exe, err := os.Executable()
	if err != nil {
		return fail(locales.MsgCouldNotLocateTheApplication() + err.Error())
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return fail(locales.MsgCouldNotLocateTheApplication() + err.Error())
	}
	if strings.Contains(filepath.ToSlash(exe), "/go-build") || strings.Contains(filepath.ToSlash(exe), "/.mygo/dev/") {
		return fail(locales.MsgBuildAPermanentExecutableBeforeInstallingTheSee())
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fail(locales.MsgCouldNotLocateYourHomeDirectory() + err.Error())
	}
	dir := filepath.Join(home, ".local", "bin")
	path, already, err := installSeeCommand(exe, dir)
	if err != nil {
		return fail(fmt.Sprintf(locales.MsgCouldNotInstallSV(), path, err))
	}
	msg := "Installed see at " + path
	if already {
		msg = "The see command is already installed at " + path
	}
	found := false
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.Clean(p) == dir {
			found = true
		}
	}
	if !found {
		msg += ". Add " + dir + " to your PATH."
	}
	a.flash(msg)
	return msg
}

// uninstallSee reports what it did, as installSee does.
func (a *App) uninstallSee() string {
	fail := func(msg string) string { a.fail(msg); return msg }
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return fail(locales.MsgCouldNotLocateTheApplication() + err.Error())
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fail(locales.MsgCouldNotLocateYourHomeDirectory() + err.Error())
	}
	path, removed, err := uninstallSeeCommand(exe, filepath.Join(home, ".local", "bin"))
	if err != nil {
		return fail(fmt.Sprintf(locales.MsgCouldNotUninstallSV(), path, err))
	}
	msg := locales.MsgUninstalledSeeFrom() + path
	if !removed {
		msg = locales.MsgTheSeeCommandIsNotInstalledAt() + path
	}
	a.flash(msg)
	return msg
}

func uninstallSeeLink(exe, dir string) (path string, removed bool, err error) {
	path = filepath.Join(dir, "see")
	target, err := os.Readlink(path)
	if os.IsNotExist(err) {
		return path, false, nil
	}
	if err != nil {
		return path, false, err
	}
	if target != exe {
		return path, false, fmt.Errorf("link points to %s, not the running application", target)
	}
	if err := os.Remove(path); err != nil {
		return path, false, err
	}
	return path, true, nil
}

func installSeeLink(exe, dir string) (path string, already bool, err error) {
	path = filepath.Join(dir, "see")
	if err = os.MkdirAll(dir, 0755); err == nil {
		err = os.Symlink(exe, path)
	}
	if err != nil {
		if target, e := os.Readlink(path); e == nil && target == exe {
			return path, true, nil
		}
		return path, false, err
	}
	return path, false, nil
}

// toggleInvisibles shows spaces and tabs as dots and arrows everywhere,
// as Xcode's Editor > Invisibles; off, they show only in the selection.
func (a *App) toggleInvisibles() {
	a.cfg.ShowInvisibles = !a.cfg.ShowInvisibles
	a.applyEditorPrefsAll()
	a.settingsChanged()
	a.host.RefreshMenu()
}
