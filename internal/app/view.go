package app

import (
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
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

func (a *App) view() {
	c := ui.Current()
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
	a.applyAppearance()
	a.modifiers = c.Modifiers()
	a.navigatorDragging = false
	a.settleTabCycles()
	c.SetTheme(a.theme)
	// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
	a.services = c.Services()
	a.showCounterpartFeedback()
	a.feedbackView()
	// TODO(mygo 1.0): c.Vibrancy() returns a ui.Reader[bool] in 1.0: read it with Get in a binding to follow it
	vibrant := c.Vibrancy()
	if vibrant {
		c.Root().Style(s.Background(s.Transparent))
	}
	// Cmd held makes hovers links to definitions; letting it go ends one.
	a.hover.cmd = c.Modifiers()&ui.Cmd != 0
	if a.root == "" && a.hasWelcome && len(a.docs) == 0 && !a.hasTabs() {
		// The primary main window hides without a folder; its welcome
		// window and folderless project windows show these actions.
		// TODO(mygo 1.0):  (left as it is: the if has an init, an else, or leaves the function)
		// TODO(mygo 1.0): c.Shortcut(mods, key) is gone: use ui.Shortcut(mods, key, func() { … })
		// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
		if c.Shortcut(ui.Cmd|ui.Shift, ui.KeyN) {
			a.host.OpenProjectWindow("")
		} else if c.Shortcut(ui.Cmd, ui.KeyN) {
			a.newFile()
		} else if c.Shortcut(ui.Cmd, ui.KeyO) {
			a.openFolderDialog()
		} else if c.Shortcut(ui.Cmd, ui.KeyW) {
			a.host.CloseWindow()
		}
		a.welcomeWindow()
		return
	}
	a.shortcuts()
	a.syncSymbolHighlights()
	if a.inspectorOpen() {
		a.followInspector()
	}
	root := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).ObserveInput(a.observeQuickHelp)
	target := float32(1)
	if a.sidebarOff || a.root == "" {
		target = 0
	}
	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
	progress := min(max(root.AnimateTo("sidebar", target, ui.Animation{Spring: ui.SpringOptions{Duration: 250 * time.Millisecond}}), 0), 1)
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	windowWidth, _ := c.Size()
	sidebarLimit := max(0, windowWidth-c.TitleBar().Right-toolbarLeftPad-toolbarRightPad-toolbarMinRoom-1)
	if a.inspectorOpen() {
		sidebarLimit = min(sidebarLimit, max(0, windowWidth-a.inspectorW()-1))
	}
	shownWidth := min(a.visibleSidebarWidth(), sidebarLimit) * progress
	root.Children(func() {
		a.toolbar(shownWidth, vibrant)
		if a.confirm != nil && a.confirm.inWindow {
			q := a.confirm
			a.banner(colors().WarnBg, q.message, q.actions)
		}
		ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
			if progress == 0 {
				a.editorArea()
				return
			}
			resizedWidth := shownWidth
			// TODO(mygo 1.0): ui.Split takes a signal in 1.0, not a pointer: keep resizedWidth in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Split(&resizedWidth, func() { a.navigatorPane(vibrant) }, func() { a.editorArea() }).Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Changed() && !a.sidebarOff && progress == 1 {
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
		a.quickOpenPanel()
	}
	if a.git.picker.open {
		a.branchPickerPanel()
	}
	if a.jumpDate.open {
		a.jumpToDatePanel()
	}
	a.codeActionMenu()
	if a.git.repositoryView.tag != nil {
		a.createTagDialog()
	}
	if a.deleteConfirm != nil {
		a.deleteConfirmDialog()
	}
}

// deleteConfirmDialog asks a destructive question as a modal alert, so
// Trash, discarding changes, and dropping a stash all ask the same way.
// Escape and a click outside it cancel, as the last action does.
func (a *App) deleteConfirmDialog() {
	c := ui.Current()
	q := a.deleteConfirm
	if q == nil || len(q.actions) == 0 {
		return
	}
	cancel := q.actions[len(q.actions)-1]
	pal := colors()
	near, far := s.RGBA(0, 0, 0, 0.10), s.RGBA(0, 0, 0, 0.24)
	if c.Theme().Dark {
		near, far = s.RGBA(0, 0, 0, 0.30), s.RGBA(0, 0, 0, 0.50)
	}
	ui.Overlay(func() {
		back := ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Align(s.Center), s.Justify(s.Center), s.Padding(16), s.Background(s.RGBA(0, 0, 0, 0.08))).Modal()
		// TODO(mygo 1.0): OverlayShortcut(mods, key) is gone: use .OverlayShortcut(mods, key, func() { … }) (left as it is: the if has an init, an else, or leaves the function)
		if back.OverlayShortcut(0, ui.KeyEscape) {
			cancel.fn()
			return
		}
		back.OnClick(cancel.fn)
		back.Children(func() {
			// TODO(mygo 1.0): .Border(pal.PopoverEdge) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(320), s.Radius(14), s.Padding(18, 16, 14, 16), s.Gap(16), s.BorderWidth(1), s.BorderColor(pal.PopoverEdge), s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: near}, s.BoxShadow{X: 0, Y: 16, Blur: 40, Spread: 0, Color: far})).Material(popoverGlass()).
				OnClick(func() {}).Children(func() {
				ui.Text(q.message).Style(s.FontSize(13), s.FontWeight(500), s.TextAlign(s.Center), s.Width(s.Fill))
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					for i := len(q.actions) - 1; i >= 0; i-- {
						action := q.actions[i]
						b := ui.Button(action.label).Style(s.Grow(1), s.Height(28), s.Radius(7))
						if i == len(q.actions)-1 {
							b.AutoFocus()
						} else if i == 0 {
							// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
							b.TextColor(pal.Err)
						}
						b.OnClick(func() {
							action.fn()
						})
					}
				})
			})
		})
	})
}

// shortcuts handles the app's keys wherever the focus is.
func (a *App) shortcuts() {
	// While a terminal has the keyboard, the shell gets the keys with
	// Control and Alt: the app asks for none of them, as asking takes
	// the key (Alt+Left moves by words there, Control+- undoes). The
	// panel's focus is read live too: the frame that takes the click
	// that moves the keyboard into a terminal still saw the editor.
	c := ui.Current()
	// TODO(mygo 1.0): c.FocusWithin(h) is gone: el.FocusWithin() in a binding, on the ui.Element itself
	inTerm := a.term.open && (a.term.focused || c.FocusWithin(a.term.panelOf))
	if g := a.focus; g != nil && g.jumpSymbols {
		// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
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
	if inTerm && a.terminalShortcuts() {
		return
	}
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, cmd := range commands() {
		if cmd.shortcutKey == 0 || (inTerm && ((cmd.shortcutMods&ui.Ctrl != 0 && cmd.shortcutKey != ui.KeyBackquote) || cmd.shortcutKey == ui.KeyW)) {
			continue
		}
		ui.Shortcut(cmd.shortcutMods, cmd.shortcutKey, func() {
			if inTerm && cmd.shortcutKey == ui.KeyD && cmd.shortcutMods == ui.Cmd {
				a.splitTerminal(false)
			} else {
				cmd.run(a)
			}
		})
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
	ui.Shortcut(ui.Cmd, ui.KeyF, func() {
		if st := a.activeEditor(); st != nil {
			st.Run(editor.Find)
		}
	})
	if st := a.quickHelp; st != nil {
		// TODO(mygo 1.0): c.OnShortcut is gone: ui.Shortcut(mods, key, fn), for as long as the component is shown; for the keys while the focus is inside an element, el.OnShortcut(mods, key, fn)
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
func iconButton(icon *ui.SVG, label, tip string, on bool) ui.Element {
	return iconButtonWithState(icon, label, tip, on, false, 6)
}

// glassToolbarButton is a toolbar button on the window's glass that stays
// pressed while on, as the navigator's, the terminal's and the inspector's.
func glassToolbarButton(icon *ui.SVG, label, tip string, on bool) ui.Element {
	// TODO(mygo 1.0): ui.ToggleBase takes a signal in 1.0, not a pointer: keep on in a *ui.Signal and pass it
	b := ui.ToggleBase(&on).Label(label).Tooltip(tip).Style(s.Width(32), s.Height(32), s.Radius(16), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).KeepFocus().
		Material(glass.Glass{Interactive: true})
	b.Children(func() {
		face := ui.Box().Style(s.Width(24), s.Height(24), s.Radius(12), s.Align(s.Center), s.Justify(s.Center))
		if on {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			face.Background(colors().SelectedRow)
		}
		face.Children(func() { symbolIcon(icon, 16, colors().Text) })
	})
	return b
}

func iconButtonWithState(icon *ui.SVG, label, tip string, on, disabled bool, radius float32) ui.Element {
	b := ui.ButtonBase().Label(label).Tooltip(tip).Style(s.Padding(6), s.Radius(radius), s.NoShrink(true)).KeepFocus().Disabled(disabled)
	color := colors().Muted
	if on {
		color = s.Palette.Accent
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	if !disabled && (b.Hovered() || b.Pressed()) {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(colors().Pill)
	}
	b.Children(func() { symbolIcon(icon, 16, color) })
	return b
}
