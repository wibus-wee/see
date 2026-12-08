package app

import (
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func (a *App) visibleSidebarWidth() float32 {
	if a.navigator == navGit {
		return max(a.sidebarW, gitSidebarMinimumWidth)
	}
	return a.sidebarW
}

// editorBindings take from the editor the keys that are the app's.
func editorBindings() []editor.Binding {
	none := func(m ui.Modifiers, k ui.Key) editor.Binding {
		return editor.Binding{Mods: m, Key: k, Command: editor.NoCommand}
	}
	bs := []editor.Binding{
		none(ui.Cmd, ui.KeyEqual),
		none(ui.Cmd|ui.Shift, ui.KeyEqual),
		none(ui.Cmd, ui.KeyMinus),
		none(ui.Ctrl|ui.Alt, ui.KeyMinus),
		none(ui.Ctrl|ui.Alt|ui.Shift, ui.KeyMinus),
		none(ui.Cmd|ui.Shift, ui.KeyM),
		none(ui.Alt|ui.Cmd, ui.KeyO),
		none(ui.Cmd|ui.Shift, ui.KeyB),
		none(0, ui.KeyF6),
		none(ui.Shift, ui.KeyF6),
		none(0, ui.KeyF8),
		none(ui.Shift, ui.KeyF8),
		none(ui.Ctrl, ui.KeyG),
		none(ui.Cmd, ui.KeyW),
		none(ui.Cmd, ui.KeyS),
		none(ui.Cmd|ui.Shift, ui.KeyS),
		none(ui.Cmd, ui.KeyO),
		none(ui.Cmd, ui.KeyN),
		none(ui.Cmd|ui.Shift, ui.KeyN),
		none(ui.Cmd, ui.KeyP),
		none(ui.Alt|ui.Cmd, ui.KeyK),
		none(ui.Cmd, ui.KeyB),
		none(ui.Cmd|ui.Shift, ui.KeyP),
		none(ui.Cmd|ui.Shift, ui.KeyO),
		none(ui.Cmd|ui.Shift, ui.KeyF),
		none(ui.Cmd|ui.Shift, ui.KeyH),
		none(ui.Shift|ui.Alt, ui.KeyH),
		none(ui.Cmd|ui.Shift, ui.KeyV),
		none(ui.Cmd|ui.Shift, ui.KeyC),
		none(ui.Cmd|ui.Shift, ui.KeyT),
		none(ui.Cmd, ui.KeyBackslash),
		none(ui.Cmd, ui.KeyD), // split, as iTerm; the reader selects no next occurrence to edit
		none(ui.Cmd|ui.Shift, ui.KeyD),
		none(ui.Ctrl, ui.KeyTab),
		none(ui.Ctrl|ui.Shift, ui.KeyTab),
		none(ui.Ctrl, ui.KeyMinus),
		none(ui.Cmd, ui.KeyF12),
		none(ui.Alt, ui.KeyF12),
		none(ui.Shift|ui.Alt, ui.KeyF), // format document; the editor would force-indent
		none(ui.Ctrl|ui.Shift, ui.KeyMinus),
		// Expand and shrink selection take Shift+Alt+↑/↓ from the editor's
		// line duplication, which Ctrl+Shift+←/→ keeps as Select Larger
		// and Smaller.
		none(ui.Alt|ui.Shift, ui.KeyUp),
		none(ui.Alt|ui.Shift, ui.KeyDown),
	}
	for k := ui.Key1; k <= ui.Key9; k++ {
		bs = append(bs, none(ui.Cmd, k))
	}
	_, _, mods, key := fileReplaceShortcut()
	bs = append(bs, none(mods, key))
	_, _, scopeMods, scopeKey := editAllScopeShortcut(runtime.GOOS)
	bs = append(bs, none(scopeMods, scopeKey))
	// Next and Previous Method take Alt+↑/↓ from the editor's line moving
	// off macOS, as JetBrains does.
	_, methodMods := methodShortcut(runtime.GOOS)
	bs = append(bs, none(methodMods, ui.KeyUp), none(methodMods, ui.KeyDown))
	if runtime.GOOS != "darwin" {
		// Back and forward, as VS Code on Windows; the editor would move
		// by subwords.
		bs = append(bs, none(ui.Alt, ui.KeyLeft), none(ui.Alt, ui.KeyRight),
			none(ui.Ctrl, ui.KeyPageUp), none(ui.Ctrl, ui.KeyPageDown))
	}
	return bs
}

// startTime is when the process started, for the startup trace.
var startTime = time.Now()

var startTrace = os.Getenv("SEE_TRACE_STARTUP") != ""

func (a *App) view(c *ui.Context) {
	a.applyDropActions()
	a.updateDiffWhitespace()
	a.quickHelpRendered = false
	defer func() {
		if st := a.quickHelp; st != nil && !a.quickHelpRendered {
			a.dismissQuickHelp(st)
		}
	}()
	defer a.refreshNavigationMenu()
	if startTrace {
		startTrace = false
		a.logf("startup: first frame built %v after process start", time.Since(startTime).Round(time.Millisecond))
	}
	a.pauseHiddenVideos()
	a.applyAppearance(c)
	a.modifiers = c.Modifiers()
	a.navigatorDragging = false
	a.settleTabCycles()
	c.SetTheme(a.theme)
	a.services = c.Services()
	a.showCounterpartFeedback(c)
	a.feedbackView(c)
	vibrant := c.Vibrancy()
	if vibrant {
		c.Root().Background(ui.Transparent)
	}
	// Cmd held makes hovers links to definitions; letting it go ends one.
	a.hover.cmd = c.Modifiers()&ui.Cmd != 0
	if a.root == "" && a.hasWelcome && len(a.docs) == 0 && !a.hasTabs() {
		// The primary main window hides without a folder; its welcome
		// window and folderless project windows show these actions.
		if c.Shortcut(ui.Cmd|ui.Shift, ui.KeyN) {
			a.host.OpenProjectWindow("")
		} else if c.Shortcut(ui.Cmd, ui.KeyN) {
			a.newFile()
		} else if c.Shortcut(ui.Cmd, ui.KeyO) {
			a.openFolderDialog()
		} else if c.Shortcut(ui.Cmd, ui.KeyW) {
			a.host.CloseWindow()
		}
		a.welcomeWindow(c)
		return
	}
	a.shortcuts(c)
	a.syncSymbolHighlights()
	if a.inspectorOpen() {
		a.followInspector()
	}
	root := ui.Column(c).Fill().ObserveInput(a.observeQuickHelp)
	target := float32(1)
	if a.sidebarOff || a.root == "" {
		target = 0
	}
	progress := min(max(root.AnimateTo("sidebar", target, ui.Animation{Spring: ui.SpringOptions{Duration: 250 * time.Millisecond}}), 0), 1)
	windowWidth, _ := c.Size()
	sidebarLimit := max(0, windowWidth-c.TitleBar().Right-toolbarLeftPad-toolbarRightPad-toolbarMinRoom-1)
	if a.inspectorOpen() {
		sidebarLimit = min(sidebarLimit, max(0, windowWidth-a.inspectorW()-1))
	}
	shownWidth := min(a.visibleSidebarWidth(), sidebarLimit) * progress
	root.Children(func() {
		a.toolbar(c, shownWidth, vibrant)
		if a.confirm != nil && a.confirm.inWindow {
			q := a.confirm
			a.banner(c, colors(c).WarnBg, q.message, q.actions)
		}
		ui.Row(c).Grow(1).FillWidth().AlignItems(ui.Stretch).Children(func() {
			if progress == 0 {
				a.editorArea(c)
				return
			}
			resizedWidth := shownWidth
			if ui.Split(c, &resizedWidth, func() { a.navigatorPane(c, vibrant) }, func() { a.editorArea(c) }).Grow(1).MinWidth(0).FillHeight().Changed() && !a.sidebarOff && progress == 1 {
				resizedWidth = min(resizedWidth, sidebarLimit)
				if a.navigator == navGit {
					resizedWidth = max(resizedWidth, gitSidebarMinimumWidth)
				}
				// Changed holds for every frame of a drag: save once it stops.
				a.sidebarW = resizedWidth
				a.cfg.SidebarWidth = a.sidebarW
				a.saveConfigSoon()
			}
		})
	})
	if a.quick.open {
		a.quickOpenPanel(c)
	}
	if a.git.picker.open {
		a.branchPickerPanel(c)
	}
	if a.jumpDate.open {
		a.jumpToDatePanel(c)
	}
	a.codeActionMenu(c)
	if a.git.repositoryView.tag != nil {
		a.createTagDialog(c)
	}
	if a.deleteConfirm != nil {
		a.deleteConfirmDialog(c)
	}
}

// deleteConfirmDialog asks a destructive question as a modal alert, so
// Trash, discarding changes, and dropping a stash all ask the same way.
// Escape and a click outside it cancel, as the last action does.
func (a *App) deleteConfirmDialog(c *ui.Context) {
	q := a.deleteConfirm
	if q == nil || len(q.actions) == 0 {
		return
	}
	cancel := q.actions[len(q.actions)-1]
	pal := colors(c)
	near, far := ui.RGBA(0, 0, 0, 0.10), ui.RGBA(0, 0, 0, 0.24)
	if c.Theme().Dark {
		near, far = ui.RGBA(0, 0, 0, 0.30), ui.RGBA(0, 0, 0, 0.50)
	}
	ui.Overlay(c, func() {
		back := ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().Padding(16).
			Background(ui.RGBA(0, 0, 0, 0.08)).Modal()
		if back.OverlayShortcut(0, ui.KeyEscape) {
			cancel.fn()
			return
		}
		back.OnClick(cancel.fn)
		back.Children(func() {
			ui.Column(c).FillWidth().MaxWidth(320).Radius(14).Padding(18, 16, 14, 16).Gap(16).
				Material(popoverGlass()).Border(1, pal.PopoverEdge).
				Shadow(0, 1, 3, 0, near).Shadow(0, 16, 40, 0, far).OnClick(func() {}).Children(func() {
				ui.Text(c, q.message).FontSize(13).FontWeight(500).TextAlign(ui.Center).Wrap().FillWidth()
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					for i := len(q.actions) - 1; i >= 0; i-- {
						action := q.actions[i]
						b := ui.Button(c, action.label).Grow(1).Height(28).Radius(7)
						if i == len(q.actions)-1 {
							b.AutoFocus()
						} else if i == 0 {
							b.TextColor(pal.Err)
						}
						if b.Clicked() {
							action.fn()
						}
					}
				})
			})
		})
	})
}

// shortcuts handles the app's keys wherever the focus is.
func (a *App) shortcuts(c *ui.Context) {
	// While a terminal has the keyboard, the shell gets the keys with
	// Control and Alt: the app asks for none of them, as asking takes
	// the key (Alt+Left moves by words there, Control+- undoes). The
	// panel's focus is read live too: the frame that takes the click
	// that moves the keyboard into a terminal still saw the editor.
	inTerm := a.term.open && (a.term.focused || c.FocusWithin(a.term.panelOf))
	if g := a.focus; g != nil && g.jumpSymbols {
		switch {
		case c.Shortcut(0, ui.KeyEscape):
			a.closeJumpSymbolPicker(g, true)
			return
		case c.Shortcut(0, ui.KeyUp):
			a.moveJumpSymbolSelection(g, -1)
			return
		case c.Shortcut(0, ui.KeyDown):
			a.moveJumpSymbolSelection(g, 1)
			return
		}
	}
	switch {
	case c.Shortcut(ui.Cmd|ui.Shift, ui.KeyEqual):
		a.changeEditorFontSize(1)
	case c.Shortcut(ui.Cmd|ui.Shift, ui.Key1):
		a.showWelcome = true
	case c.Shortcut(ui.Cmd, ui.KeyP):
		a.openQuickly()
	case c.Shortcut(ui.Cmd, ui.Key0):
		a.sidebarOff = !a.sidebarOff
	case c.Shortcut(ui.Ctrl, ui.KeyBackquote):
		a.toggleTerminal()
	case c.Shortcut(ui.Cmd, ui.KeyBackslash):
		if inTerm {
			a.splitTerminal(false)
		} else {
			a.splitActive(sideRight)
		}
	case c.Shortcut(ui.Cmd|ui.Shift, ui.KeyBackslash):
		if inTerm {
			a.splitTerminal(true)
		} else {
			a.splitActive(sideBottom)
		}
	}
	if inTerm && a.terminalShortcuts(c) {
		return
	}
	for _, cmd := range commands() {
		if cmd.shortcutKey == 0 || (inTerm && ((cmd.shortcutMods&ui.Ctrl != 0 && cmd.shortcutKey != ui.KeyBackquote) || cmd.shortcutKey == ui.KeyW)) {
			continue
		}
		if c.Shortcut(cmd.shortcutMods, cmd.shortcutKey) {
			if inTerm && cmd.shortcutKey == ui.KeyD && cmd.shortcutMods == ui.Cmd {
				a.splitTerminal(false)
			} else {
				cmd.run(a)
			}
		}
	}
	if inTerm {
		return
	}
	back := c.Shortcut(ui.Ctrl|ui.Cmd, ui.KeyLeft)
	fwd := c.Shortcut(ui.Ctrl|ui.Cmd, ui.KeyRight)
	next := false
	prev := false
	if runtime.GOOS == "darwin" {
		next = c.Shortcut(ui.Cmd|ui.Shift, ui.KeyBracketRight) || next
		prev = c.Shortcut(ui.Cmd|ui.Shift, ui.KeyBracketLeft) || prev
	} else {
		back = c.Shortcut(ui.Alt, ui.KeyLeft) || back
		fwd = c.Shortcut(ui.Alt, ui.KeyRight) || fwd
		next = c.Shortcut(ui.Ctrl, ui.KeyPageDown) || next
		prev = c.Shortcut(ui.Ctrl, ui.KeyPageUp) || prev
	}
	switch {
	case back:
		a.goBack()
	case fwd:
		a.goForward()
	case next:
		if runtime.GOOS == "darwin" {
			a.cycleTab(1)
		} else {
			a.cycleTab(-1) // PageDown walks back, PageUp forward, as the browser's
		}
	case prev:
		if runtime.GOOS == "darwin" {
			a.cycleTab(-1)
		} else {
			a.cycleTab(1)
		}
	}
	if c.Shortcut(ui.Cmd, ui.KeyF) {
		if st := a.activeEditor(); st != nil {
			st.Run(editor.Find)
		}
	}
	if st := a.quickHelp; st != nil {
		c.OnShortcut(0, ui.KeyEscape, func() { a.dismissQuickHelp(st) })
	} else if c.Shortcut(0, ui.KeyEscape) {
		if g := a.focus; g != nil {
			cs := a.completionFor(g)
			if cs.visible || cs.cancel != nil {
				a.cancelCompletions(g, g.eds[g.active])
				return
			}
		}
		pendingScopeRequest := a.scopeCancel != nil
		hasChoices := a.choices != nil
		hasPeek := a.git.peek != nil
		a.codeActions = nil
		a.dismissSignature()
		if a.rename != nil {
			a.cancelRename()
		}
		a.cancelScopeEditRequest()
		a.choices = nil
		a.peek = nil
		if !a.quick.open {
			a.git.peek = nil
		}
		if !pendingScopeRequest && !a.quick.open && !hasChoices && !hasPeek {
			if st := a.activeEditor(); st != nil && st == a.scopeModeState {
				st.Run(editor.Cancel)
			}
		}
	}
}

// shortcutLabel shows Cmd+key as the platform writes it.
func shortcutLabel(key string) string { return keyLabel("Cmd+", key) }

// keyLabel shows a shortcut as the platform writes it: ⇧⌘O on macOS,
// Ctrl+Shift+O elsewhere.
func keyLabel(mods, key string) string {
	if runtime.GOOS == "darwin" {
		return strings.NewReplacer("Shift+", "⇧", "Ctrl+", "⌃", "Alt+", "⌥", "Cmd+", "⌘").Replace(mods) + key
	}
	return strings.ReplaceAll(mods, "Cmd+", "Ctrl+") + key
}

// iconButton is a borderless toolbar button showing an icon, as AppKit's.
func iconButton(c *ui.Context, icon *ui.SVG, label, tip string, on bool) ui.Element {
	return iconButtonWithState(c, icon, label, tip, on, false, 6)
}

// glassToolbarButton is a toolbar button on the window's glass that stays
// pressed while on, as the navigator's, the terminal's and the inspector's.
func glassToolbarButton(c *ui.Context, icon *ui.SVG, label, tip string, on bool) ui.Element {
	b := ui.ToggleBase(c, &on).Label(label).Tooltip(tip).Size(32, 32).Radius(16).Shrink(0).KeepFocus().
		Center().Material(glass.Glass{Interactive: true})
	b.Children(func() {
		face := ui.Box(c).Size(24, 24).Radius(12).Center()
		if on {
			face.Background(colors(c).SelectedRow)
		}
		face.Children(func() { symbolIcon(c, icon, 16, colors(c).Text) })
	})
	return b
}

func iconButtonWithState(c *ui.Context, icon *ui.SVG, label, tip string, on, disabled bool, radius float32) ui.Element {
	b := ui.ButtonBase(c).Label(label).Tooltip(tip).Padding(6).Radius(radius).Shrink(0).KeepFocus().Disabled(disabled)
	color := colors(c).Muted
	if on {
		color = c.Theme().Accent
	}
	if !disabled && (b.Hovered() || b.Pressed()) {
		b.Background(colors(c).Pill)
	}
	b.Children(func() { symbolIcon(c, icon, 16, color) })
	return b
}
