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

	"see/locales"
)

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
		none(ui.Cmd|ui.Shift, ui.KeyW),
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

// view is a project window's content, built once when the window opens:
// the welcome actions while it has neither a folder nor documents, else the
// toolbar, the sidebar and the editors, with the panels over them.
func (a *App) view() {
	if mobileUI {
		a.mobileView()
		return
	}
	c := ui.Current()
	a.ctx = c
	if startTrace {
		startTrace = false
		a.logf("startup: first frame built %v after process start", time.Since(startTime).Round(time.Millisecond))
	}
	a.applyAppearance(c)
	a.watchWindowHiddenMemoryReclaim(c)
	a.feedbackView()
	vibrant := c.Vibrancy()
	c.Root().Style(s.Dynamic(func() s.Attr {
		if vibrant.Get() {
			return s.Background(s.Transparent)
		}
		return s.Of()
	}))
	// The primary main window hides without a folder; its welcome window
	// and folderless project windows show these actions.
	ui.Show(func() bool {
		if a.workspace.Get() != "" || !a.hasWelcome {
			return false
		}
		a.layout.revisionSignal().Get()
		for _, g := range a.groups() {
			g.revisionSignal().Get()
		}
		return !a.hasDocuments()
	}, func() {
		a.welcomeShortcuts(true)
		a.welcomeWindow()
	}, func() {
		a.workspaceView(vibrant)
	})
}

func (a *App) observeWorkspaceInput(ev ui.InputEvent) {
	a.observeQuickHelp(ev)
	switch ev.Kind {
	case ui.InputPointerDown, ui.InputKeyDown, ui.InputText, ui.InputCommand:
		if a.focus != nil && isDiffTab(a.focus.active) {
			a.post.Post(a.refreshOutline)
		}
	}
}

// workspaceView is the toolbar over the sidebar and the editors. A drag
// of the line after the sidebar sets its width, which the configuration keeps.
func (a *App) workspaceView(vibrant ui.Reader[bool]) {
	c := ui.Current()
	a.shortcuts()
	ui.Watch(c.Modifiers, func(mods, _ ui.Modifiers) {
		a.hover.cmd = mods&ui.Cmd != 0
		a.settleTabCycles()
	})
	ui.Effect(func() {
		a.workspace.Get()
		a.trustSignal().Get()
		a.trustGenSignal().Get()
		a.syncTrustBanner()
	})
	ui.Effect(func() {
		a.counterpartSignal().Get()
		a.focusSignal().Get()
		if a.layout != nil {
			a.layout.revisionSignal().Get()
		}
		if a.focus != nil {
			a.focus.revisionSignal().Get()
		}
		a.showCounterpartFeedback()
	})
	ui.Effect(func() {
		a.workspace.Get()
		a.trustSignal().Get()
		a.trustGenSignal().Get()
		a.focusSignal().Get()
		if a.layout != nil {
			a.layout.revisionSignal().Get()
		}
		if a.focus != nil {
			a.focus.revisionSignal().Get()
		}
		if a.editorSettingsRevision != nil {
			a.editorSettingsRevision.Get()
		}
		if a.scopeEdit.revision != nil {
			a.scopeEdit.revision.Get()
		}
		a.activitySignal().Get()
		if st := a.activeEditor(); st != nil {
			st.Version()
		}
		a.syncSymbolHighlights()
	})
	ui.Effect(func() {
		a.workspace.Get()
		a.trustSignal().Get()
		a.trustGenSignal().Get()
		a.focusSignal().Get()
		if a.layout != nil {
			a.layout.revisionSignal().Get()
		}
		if a.focus != nil {
			a.focus.revisionSignal().Get()
			if isDiffTab(a.focus.active) {
				if v := a.focus.diffs[a.focus.active]; v != nil && v.partRevision != nil {
					v.partRevision.Get()
				}
			}
		}
		a.activitySignal().Get()
		if a.editorSettingsRevision != nil {
			a.editorSettingsRevision.Get()
		}
		if st := a.activeEditor(); st != nil {
			st.Version()
		}
		a.refreshOutline()
	})
	size, bar := c.Size(), c.TitleBar()
	open := func() bool { return !a.sidebarOff.Get() && a.workspace.Get() != "" }
	limit := func() float32 {
		w := size.Get().Width
		l := max(0, w-bar.Get().Right-toolbarLeftPad-toolbarRightPad-toolbarMinRoom-1)
		if a.rightSidebarLayoutRev != nil {
			a.rightSidebarLayoutRev.Get()
		}
		if a.rightSidebarOpen() {
			l = min(l, max(0, w-a.rightSidebarW()-1))
		}
		return l
	}
	full := func() float32 { return min(a.sidebarW.Get(), limit()) }
	shown := func() float32 {
		if !open() {
			return 0
		}
		return full()
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).ObserveInput(a.observeWorkspaceInput).Children(func() {
		a.toolbar(shown, vibrant)
		ui.DynamicOn(a.trustBannerSignal().Get, func(show bool) {
			if show && a.trustBannerShown() {
				a.trustBanner()
			}
		})
		ui.DynamicOn(a.confirm.Get, func(q *confirmation) {
			if q != nil && q.inWindow {
				a.banner(colors().WarnBg, q.message, q.actions)
			}
		})
		ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
			hidden := func() bool { return shown() == 0 }
			ui.Box().Style(s.Width(shown), s.NoShrink(true), s.Height(s.Fill), s.Overflow(s.Clip)).Hidden(hidden).Children(func() {
				a.navigatorPane(vibrant)
			})
			a.sidebarDivider(limit, hidden)
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(s.Fill)).Children(a.editorArea)
		})
	})
	a.quickOpenPanel()
	a.branchPickerPanel()
	a.jumpToDatePanel()
	ui.DynamicOn(a.codeActionsSignal().Get, func(cs *codeActions) {
		if cs != nil {
			a.codeActionMenu(cs)
		}
	})
	a.createTagDialog()
	ui.DynamicOn(a.deleteConfirm.Get, func(q *confirmation) {
		if q != nil && len(q.actions) > 0 {
			a.deleteConfirmDialog(q)
		}
	})
}

// sidebarDivider is the one-point line after the sidebar. Dragging it
// resizes the sidebar within limit, and the width is saved when the drag
// ends.
func (a *App) sidebarDivider(limit func() float32, hidden func() bool) {
	var fromX, fromW float32
	dragging := false
	ui.Box().Style(s.Width(1), s.NoShrink(true), s.Height(s.Fill), s.Background(separatorColor)).Role(ui.RoleSplitter).Label(locales.MsgResizePanes()).Hidden(hidden).Children(func() {
		ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(-3), s.Width(7), s.Cursor(s.CursorResizeEW)).OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				dragging, fromX, fromW = true, ev.Window.X, a.sidebarW.Peek()
			case ui.PointerMove:
				if !dragging || a.sidebarOff.Peek() {
					return
				}
				w := max(min(fromW+ev.Window.X-fromX, limit()), sidebarMinimumWidth)
				a.sidebarW.Set(w)
			case ui.PointerRelease, ui.PointerCancel:
				if dragging {
					dragging = false
					a.cfg.SidebarWidth = a.sidebarW.Peek()
					a.saveConfigSoon()
				}
			}
		})
	})
}

// sidebarMinimumWidth is the narrowest a drag makes the sidebar.
const sidebarMinimumWidth = 160

// hasDocuments reports whether the window shows any document.
func (a *App) hasDocuments() bool { return len(a.docs) > 0 || a.hasTabs() }

// welcomeShortcuts are the keys of the welcome actions. In a project
// window without a folder, Cmd-W closes it; the welcome window has its own
// and opens the settings, and Escape goes back to the folder open behind it.
func (a *App) welcomeShortcuts(projectWindow bool) {
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyN, func() { a.host.OpenProjectWindow("") })
	ui.Shortcut(ui.Cmd, ui.KeyN, func() { a.newFile() })
	ui.Shortcut(ui.Cmd, ui.KeyO, func() { a.openFolderDialog() })
	if projectWindow {
		ui.Shortcut(ui.Cmd, ui.KeyW, func() { a.host.CloseWindow() })
		return
	}
	ui.Shortcut(ui.Cmd, ui.KeyComma, func() { a.host.OpenSettings() })
	ui.Shortcut(0, ui.KeyEscape, func() {
		if a.root != "" {
			a.showWelcome.Set(false)
		}
	})
}

// deleteConfirmDialog asks a destructive question as a modal alert, so
// Trash, discarding changes, and dropping a stash all ask the same way.
// Escape and a click outside it cancel, as the last action does.
func (a *App) deleteConfirmDialog(q *confirmation) {
	c := ui.Current()
	cancel := q.actions[len(q.actions)-1]
	shadow := func() s.Attr {
		near, far := s.RGBA(0, 0, 0, 0.10), s.RGBA(0, 0, 0, 0.24)
		if c.Theme().Dark {
			near, far = s.RGBA(0, 0, 0, 0.30), s.RGBA(0, 0, 0, 0.50)
		}
		return s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: near}, s.BoxShadow{X: 0, Y: 16, Blur: 40, Color: far})
	}
	ui.Overlay(func() {
		back := ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Align(s.Center), s.Justify(s.Center), s.Padding(16), s.Background(s.RGBA(0, 0, 0, 0.08))).Modal()
		back.OverlayShortcut(0, ui.KeyEscape, cancel.fn)
		back.OnClick(cancel.fn)
		back.Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(320), s.Radius(14), s.Padding(18, 16, 14, 16), s.Gap(16), s.BorderWidth(1), s.BorderColor(func() s.Color { return colors().PopoverEdge }), s.Dynamic(shadow)).Material(popoverGlass()).
				OnClick(func() {}).Children(func() {
				ui.Text(q.message).Style(s.FontSize(13), s.FontWeight(500), s.TextAlign(s.Center), s.Width(s.Fill))
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					for i := len(q.actions) - 1; i >= 0; i-- {
						action := q.actions[i]
						b := ui.Button(action.label).Style(s.Grow(1), s.Height(28), s.Radius(7))
						if i == len(q.actions)-1 {
							b.AutoFocus()
						} else if i == 0 {
							b.Style(s.TextColor(errColor))
						}
						b.OnClick(action.fn)
					}
				})
			})
		})
	})
}

// terminalFocused reports whether a terminal has the keyboard. The panel's
// focus is read live, both ways: a snapshot taken when the panel was built
// goes stale when the keyboard leaves for the editor without a rebuild,
// and would keep blocking the editor's keys while the terminal is open.
// Non-terminal bottom views (Tasks, Output, References, Calls) share panelOf
// and must not route shortcuts or Escape to terminal actions.
func (a *App) terminalFocused() bool {
	return a.term.open && a.term.view == panelTerminal && a.term.panelOf.FocusWithin()
}

// shortcuts registers the app's keys wherever the focus is. While a
// terminal has the keyboard, the shell gets the keys with Control and Alt
// and the navigation keys: the app takes none of them (Alt+Left moves by
// words there, Control+- undoes). The terminal's own keys are the panel's.
func (a *App) shortcuts() {
	taken := map[[2]int]bool{}
	on := func(mods ui.Modifiers, key ui.Key, fn func()) {
		taken[[2]int{int(mods), int(key)}] = true
		ui.Shortcut(mods, key, fn)
	}
	notInTerminal := func(fn func()) func() {
		return func() {
			if !a.terminalFocused() {
				fn()
			}
		}
	}
	on(ui.Cmd|ui.Shift, ui.KeyEqual, func() { a.changeEditorFontSize(1) })
	on(ui.Cmd|ui.Shift, ui.Key1, func() { a.showWelcome.Set(true) })
	on(ui.Cmd, ui.KeyP, func() { a.openQuickly() })
	on(ui.Cmd, ui.Key0, func() { a.sidebarOff.Set(!a.sidebarOff.Peek()) })
	on(ui.Ctrl, ui.KeyBackquote, func() { a.toggleTerminal() })
	on(ui.Cmd, ui.KeyBackslash, func() {
		if a.terminalFocused() {
			a.splitTerminal(false)
		} else {
			a.splitActive(sideRight)
		}
	})
	on(ui.Cmd|ui.Shift, ui.KeyBackslash, func() {
		if a.terminalFocused() {
			a.splitTerminal(true)
		} else {
			a.splitActive(sideBottom)
		}
	})
	on(ui.Ctrl|ui.Cmd, ui.KeyLeft, notInTerminal(a.goBack))
	on(ui.Ctrl|ui.Cmd, ui.KeyRight, notInTerminal(a.goForward))
	on(0, ui.KeyBack, notInTerminal(a.goBack))
	on(0, ui.KeyForward, notInTerminal(a.goForward))
	if mods, key, ok := windowCloseShortcut(runtime.GOOS); ok {
		on(mods, key, notInTerminal(func() { a.host.CloseWindow() }))
	}
	if runtime.GOOS == "darwin" {
		on(ui.Cmd|ui.Shift, ui.KeyBracketRight, notInTerminal(func() { a.cycleTab(1) }))
		on(ui.Cmd|ui.Shift, ui.KeyBracketLeft, notInTerminal(func() { a.cycleTab(-1) }))
	} else {
		on(ui.Alt, ui.KeyLeft, notInTerminal(a.goBack))
		on(ui.Alt, ui.KeyRight, notInTerminal(a.goForward))
		// PageDown walks back, PageUp forward, as the browser's.
		on(ui.Ctrl, ui.KeyPageDown, notInTerminal(func() { a.cycleTab(-1) }))
		on(ui.Ctrl, ui.KeyPageUp, notInTerminal(func() { a.cycleTab(1) }))
	}
	on(ui.Cmd, ui.KeyF, notInTerminal(func() {
		if g := a.focus; g != nil {
			if d := a.docs[tabPath(g.active)]; d != nil && (d.largeDoc != nil || (d.buf != nil && d.plain)) {
				a.openInFileFind(g, d)
				return
			}
		}
		if st := a.activeEditor(); st != nil {
			st.Run(editor.Find)
		}
	}))
	on(0, ui.KeyEscape, a.escape)
	for _, cmd := range commands() {
		_, _, sMods, sKey := a.commandShortcut(cmd)
		key := [2]int{int(sMods), int(sKey)}
		if sKey == 0 || taken[key] {
			continue
		}
		taken[key] = true
		cmd := cmd
		shellKey := (sMods&ui.Ctrl != 0 && sKey != ui.KeyBackquote) || sKey == ui.KeyW
		ui.Shortcut(sMods, sKey, func() {
			if !a.commandModuleEnabled(cmd.id) {
				return
			}
			switch inTerm := a.terminalFocused(); {
			case inTerm && sKey == ui.KeyD && sMods == ui.Cmd:
				a.splitTerminal(false)
			case inTerm && shellKey:
			default:
				cmd.run(a)
			}
		})
	}
}

// windowCloseShortcut is the workspace window's close chord, as Visual
// Studio Code's: Cmd+Shift+W on macOS. Elsewhere Ctrl+Shift+W is already
// the File menu's Close Folder accelerator.
func windowCloseShortcut(goos string) (ui.Modifiers, ui.Key, bool) {
	if goos == "darwin" {
		return ui.Super | ui.Shift, ui.KeyW, true
	}
	return 0, 0, false
}

// escape closes what is over the editor, the innermost first: the symbol
// picker, the quick help, completions, then the popovers and the scope
// edit.
func (a *App) escape() {
	if g := a.focus; g != nil && g.jumpSymbols {
		a.closeJumpSymbolPicker(g, true)
		return
	}
	if st := a.quickHelp.editor; st != nil {
		a.dismissQuickHelp(st)
		return
	}
	if a.terminalFocused() {
		return
	}
	if g := a.focus; g != nil {
		cs := a.completionFor(g)
		if cs.visible || cs.cancel != nil {
			a.cancelCompletions(g, g.eds[g.active])
			return
		}
		if d := a.docs[tabPath(g.active)]; d != nil && (d.largeDoc != nil || (d.buf != nil && d.plain)) {
			if ctrl := g.inFileFinds[d.path]; ctrl != nil && (ctrl.open || ctrl.running || ctrl.finder != nil || (ctrl.input != nil && ctrl.input.FocusWithin())) {
				a.closeInFileFind(g, d)
				return
			}
		}
	}
	pendingScopeRequest := a.scopeEdit.cancel != nil
	hasChoices := a.choices != nil
	hasPeek := a.git.peek != nil
	a.setCodeActions(nil)
	a.dismissSignature()
	if a.rename != nil {
		a.cancelRename()
	}
	a.cancelScopeEditRequest()
	if a.navCancel != nil || a.navTimer != nil {
		a.cancelNav()
	}
	a.setChoices(nil)
	a.setPeek(nil)
	if !a.quick.open.Peek() {
		a.setGitPeek(nil)
	}
	if !pendingScopeRequest && !a.quick.open.Peek() && !hasChoices && !hasPeek {
		if st := a.activeEditor(); st != nil && st == a.scopeEdit.modeState {
			st.Run(editor.Cancel)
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
func glassToolbarButton[V ui.BoolValue](icon *ui.SVG, label, tip string, on V) ui.Element {
	isOn := boolOf(on)
	palette := colors()
	b := ui.ButtonBase().Role(ui.RoleToggleButton).Label(label).Tooltip(tip).Checked(on).Style(s.Width(32), s.Height(32), s.Radius(16), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).KeepFocus().
		Material(glass.Glass{Interactive: true})
	b.Children(func() {
		ui.Box().Style(s.Width(24), s.Height(24), s.Radius(12), s.Align(s.Center), s.Justify(s.Center), s.Background(func() s.Color {
			if isOn() {
				return palette.SelectedRow
			}
			return s.Transparent
		})).Children(func() { symbolIcon(icon, 16, colors().Text) })
	})
	return b
}

// iconButtonWithState is a borderless icon button, filled while the
// pointer is over or presses it unless it is disabled.
func iconButtonWithState[D ui.BoolValue](icon *ui.SVG, label, tip string, on bool, disabled D, radius float32) ui.Element {
	color := colors().Muted
	if on {
		color = s.Palette.Accent
	}
	b := ui.ButtonBase().Label(label).Tooltip(tip).Disabled(disabled).
		Style(s.Padding(6), s.Radius(radius), s.NoShrink(true), pressBackground(pillColor), s.Disabled(s.Background(s.Transparent))).KeepFocus()
	b.Children(func() { symbolIcon(icon, 16, color) })
	return b
}
