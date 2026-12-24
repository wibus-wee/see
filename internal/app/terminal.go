//go:build !ios

package app

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"see/internal/config"
	"see/internal/ipc"
	"see/locales"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// The bottom panel: the legacy right-strip terminal list by default, or
// the experimental terminal tabs and split-pane chrome when its beta is
// enabled. The terminals run with MyGo's terminal plugin, Ghostty's
// emulator; phones compile the shared panel state without that library.

// terminalHandle is the desktop's terminalEmulator, over Ghostty's.
type terminalHandle struct{ t *terminal.Terminal }

func (h *terminalHandle) Close() { h.t.Close() }
func (h *terminalHandle) Dir() string {
	if h == nil || h.t == nil {
		return ""
	}
	return h.t.Dir()
}
func (h *terminalHandle) ClearScreen() { h.t.ClearScreen() }
func (h *terminalHandle) SetScrollMultiplier(m termScrollMultiplier) {
	h.t.SetScrollMultiplier(terminal.ScrollMultiplier{Discrete: m.Discrete, Precision: m.Precision})
}
func (h *terminalHandle) SetFont(f termFont) { h.t.SetFont(f.native()) }

func (f termFont) native() terminal.Font {
	return terminal.Font{Family: f.Family, Size: f.Size, Weight: f.Weight, LineHeight: f.LineHeight, Features: f.Features, Thicken: f.Thicken}
}
func (h *terminalHandle) SetCopyOnSelect(c termCopyOnSelect) {
	if c == termCopyOnSelectClipboard {
		h.t.SetCopyOnSelect(terminal.CopyOnSelectClipboard)
		return
	}
	h.t.SetCopyOnSelect(terminal.CopyOnSelect(0))
}
func (h *terminalHandle) SetMinimumContrast(v float32) { h.t.SetMinimumContrast(v) }
func (h *terminalHandle) SetTheme(appearance string) {
	light, dark := terminalAppearanceThemes(appearance)
	h.t.SetTheme(light, dark)
}
func (h *terminalHandle) Send(b []byte)             { h.t.Send(b) }
func (h *terminalHandle) Paste(s string)            { h.t.Paste(s) }
func (h *terminalHandle) PasteData(d transfer.Data) { h.t.PasteData(d) }

// terminalInput is the desktop-only send/paste surface of a terminalEmulator,
// kept in terminal.go so terminal_state.go never imports transfer or terminal.
type terminalInput interface {
	Send([]byte)
	Paste(string)
	PasteData(transfer.Data)
}

func (a *App) termPlatform() string {
	if a.term.termOS != "" {
		return a.term.termOS
	}
	return runtime.GOOS
}

func (a *App) setTerminalHooks(load func() error, create func(terminal.Options) (terminalEmulator, error)) {
	a.term.loadTerminal = load
	if create == nil {
		a.term.newTerminal = nil
		return
	}
	a.term.newTerminal = func(opts any) (terminalEmulator, error) {
		return create(opts.(terminal.Options))
	}
}

func terminalAppearanceThemes(appearance string) (*terminal.Theme, *terminal.Theme) {
	switch appearance {
	case "light":
		t := terminal.LightTheme()
		return t, t
	case "dark":
		t := terminal.DarkTheme()
		return t, t
	default:
		return nil, nil
	}
}

func (a *App) effectiveTermEnv(dir string, extraEnv []string, consentPath, consentDigest string) []string {
	env := slices.Clone(a.cfg.TermEnv)
	if len(extraEnv) > 0 && consentPath != "" && consentDigest != "" && a.hasTermEnvConsent(consentPath, consentDigest) {
		env = append(env, extraEnv...)
	}
	if a.ipcEndpoint != "" {
		hasIPC := false
		prefix := ipc.EnvEndpoint + "="
		for _, kv := range env {
			if strings.HasPrefix(kv, prefix) {
				hasIPC = true
				break
			}
		}
		if !hasIPC {
			env = append(env, prefix+a.ipcEndpoint)
		}
	}
	return env
}

const termTitleRefreshDelay = 50 * time.Millisecond

func (a *App) terminalModuleEnabled() bool {
	return a.cfg == nil || a.cfg.Modules.TerminalEnabled()
}

// disposeTermPane marks p closed, clears pending image-paste state, detaches
// its emulator handle, and closes the handle if present.
func disposeTermPane(p *termPane) {
	if p == nil {
		return
	}
	p.closed = true
	p.pasteImage = false
	old := p.term
	p.term = nil
	if old != nil {
		old.Close()
	}
}

func (a *App) stopTermTitleRefresh() {
	tp := &a.term
	if tp.titleRefreshTimer != nil {
		tp.titleRefreshTimer.Stop()
		tp.titleRefreshTimer = nil
	}
	tp.titleRefreshSeq++
}

func (a *App) scheduleTermTitleRefresh() {
	tp := &a.term
	if tp.titleRefreshTimer != nil {
		return
	}
	gen := a.gen
	tp.titleRefreshSeq++
	seq := tp.titleRefreshSeq
	tp.titleRefreshTimer = time.AfterFunc(termTitleRefreshDelay, func() {
		a.post.Post(func() {
			if a.gen != gen || a.term.titleRefreshSeq != seq {
				return
			}
			a.term.titleRefreshTimer = nil
			if !a.terminalModuleEnabled() {
				return
			}
			a.term.refreshContent()
		})
	})
}

func (a *App) restartTermPane(p *termPane) {
	if p == nil || p.closed {
		return
	}
	dir := a.paneDir(p)
	old := p.term
	p.exited = false
	p.exitCode = 0
	p.attention = false
	p.pasteImage = false
	p.term = nil
	if old != nil {
		old.Close()
	}
	if err := a.newTerm(p, dir); err != nil {
		a.fail(locales.MsgCouldNotStartATerminal() + err.Error())
		return
	}
	a.term.requestFocus(p)
	a.term.refreshContent()
}

// terminal returns the Ghostty terminal a pane holds.
func (p *termPane) terminal() *terminal.Terminal {
	if h, ok := p.term.(*terminalHandle); ok {
		return h.t
	}
	return nil
}

// newTerm makes a terminal running the user's shell in dir, or in the
// workspace when dir is empty or gone. Its callbacks come from the
// terminal's goroutines: they go through post, and are dropped once the
// pane or the workspace is gone.
func (a *App) newTerm(p *termPane, dir string) error {
	gen := a.gen
	platform := a.termPlatform()
	var emu terminalEmulator
	live := func() bool { return a.gen == gen && !p.closed && p.term == emu }
	var keybinds []terminal.Keybind
	if platform == "windows" {
		// Agent TUIs read the clipboard themselves with Control+V, as for
		// pasting an image. Leave it to the program; the default keeps
		// Control+Shift+V and Shift+Insert as the paste keys.
		keybinds = append(keybinds, terminal.Keybind{Mods: ui.Ctrl, Key: ui.KeyV, Action: terminal.ActionNone})
	}
	opts := terminal.Options{
		Dir: a.termDir(dir),
		Command: func() []string {
			if a.cfg.TermShell == "" {
				return nil
			}
			return []string{a.cfg.TermShell}
		}(),
		Font: a.terminalFont().native(),
		Cursor: func() terminal.CursorStyle {
			switch a.cfg.TermCursor {
			case "bar":
				return terminal.CursorBar
			case "underline":
				return terminal.CursorUnderline
			}
			return terminal.CursorBlock
		}(),
		NoBlink:     a.cfg.TermCursorNoBlink,
		OptionAsAlt: a.cfg.TermOptionAsAlt,
		CopyOnSelect: map[bool]terminal.CopyOnSelect{
			true: terminal.CopyOnSelectClipboard,
		}[a.cfg.TermCopyOnSelect],
		RightClick: func() terminal.RightClickAction {
			switch a.cfg.TermRightClick {
			case "paste":
				return terminal.RightClickPaste
			case "copyOrPaste":
				return terminal.RightClickCopyOrPaste
			}
			return terminal.RightClickContextMenu
		}(),
		ClipboardRead: func() terminal.ClipboardAccess {
			switch a.cfg.TermClipboard {
			case "allow":
				return terminal.ClipboardAllow
			case "deny":
				return terminal.ClipboardDeny
			}
			return terminal.ClipboardAsk
		}(),
		Scrollback: func() int {
			v := a.cfg.TermScrollback
			if v == 0 {
				v = 4
			}
			if v < 0 {
				return -1
			}
			return v << 20
		}(),
		Env:             a.effectiveTermEnv(dir, nil, "", ""),
		Keybinds:        keybinds,
		MinimumContrast: float32(a.cfg.EffectiveTermMinContrast()),
		Theme: func() *terminal.Theme {
			l, _ := terminalAppearanceThemes(a.cfg.TermAppearance)
			return l
		}(),
		DarkTheme: func() *terminal.Theme {
			_, d := terminalAppearanceThemes(a.cfg.TermAppearance)
			return d
		}(),
		// The macOS editing chords reach the program as the keys it
		// knows: a terminal's line editor and full-screen programs all
		// move by Home and End, and no program expects a Command chord.
		OnKey: func(mods ui.Modifiers, key ui.Key) bool {
			seq, ok := terminalEditSequenceForOS(platform, mods, key)
			if ok {
				if in, ok := emu.(terminalInput); ok {
					in.Send([]byte(seq))
				}
			}
			return ok
		},
		OnTitle: func(title string) {
			a.post.Post(func() {
				if !live() || p.title == title {
					return
				}
				p.title = title
				a.scheduleTermTitleRefresh()
			})
		},
		OnExit: func(code int) {
			a.post.Post(func() {
				if !live() {
					return
				}
				if code == 0 {
					a.closePane(p) // close cleanly when shell exits normally
					return
				}
				p.exited = true
				p.exitCode = code
				p.attention = true
				a.term.refreshContent()
			})
		},
		OnBell: func() {
			a.post.Post(func() {
				if !live() {
					return
				}
				a.terminalEvent(p, p.title, "")
			})
		},
		OnNotify: func(title, body string) {
			a.post.Post(func() {
				if !live() {
					return
				}
				a.terminalEvent(p, title, body)
			})
		},
		OpenLink: func(link string) bool { return a.openTermLink(p, link) },
		OnPaste: func(d transfer.Data) bool {
			in, _ := emu.(terminalInput)
			// A clipboard that holds an image and the path of the file it
			// came from was copied as an image: paste the image, for the
			// programs that read it themselves, rather than its path.
			if img := pastedImage(d); len(img.Formats()) > 0 {
				p.pasteImage = true
				if in != nil {
					in.PasteData(img)
				}
				return true
			}
			if files := pastedFiles(d); files != "" {
				if in != nil {
					in.Paste(files)
				}
				return true
			}
			return false
		},
		OnPasteStatus: func(ps terminal.PasteProgress) {
			if ps.Status != terminal.PasteSent && ps.Status != terminal.PasteNotTaken {
				return
			}
			a.post.Post(func() {
				if !live() || !p.pasteImage {
					return
				}
				p.pasteImage = false
				if ps.Status == terminal.PasteSent {
					a.flash(locales.MsgImagePasted())
				} else {
					a.fail(locales.MsgImagePasteNotTaken())
				}
			})
		},
	}
	var err error
	if a.term.newTerminal != nil {
		emu, err = a.term.newTerminal(opts)
	} else {
		var t *terminal.Terminal
		t, err = terminal.New(opts)
		if err == nil {
			emu = &terminalHandle{t: t}
		}
	}
	if err != nil {
		return err
	}
	p.term = emu
	return nil
}

// terminalEditSequence returns the bytes a chord sends to the program
// instead of the chord itself: Command+Left and Command+Right are the
// line's start and end in the system's text fields, and Command+Delete and
// Command+Backspace delete to its ends, as other Mac terminals map them.
// Shift selects. Home and End go as themselves, in the form the terminfo
// of the terminal's TERM names (SS3 H, xterm-256color's khome), which a
// shell's line editor binds without turning on application cursor mode:
// the terminal encodes them in the mode it sees (CSI H in the normal one),
// which zsh's bindings, made from terminfo, do not know.
//
// Modifiers beyond Command and Shift make no editing chord: Command+Option
// and Command+Control are the app's own (pane focus, history).
func terminalEditSequence(mods ui.Modifiers, key ui.Key) (string, bool) {
	return terminalEditSequenceForOS(runtime.GOOS, mods, key)
}

func terminalEditSequenceForOS(goos string, mods ui.Modifiers, key ui.Key) (string, bool) {
	if goos != "darwin" {
		return "", false
	}
	if mods == 0 {
		switch key {
		case ui.KeyHome:
			return "\x1bOH", true // Home, as xterm-256color names it
		case ui.KeyEnd:
			return "\x1bOF", true // End
		}
	}
	if mods&^(ui.Cmd|ui.Shift) != 0 {
		return "", false
	}
	cmd := mods&ui.Cmd != 0
	shift := mods&ui.Shift != 0
	switch {
	case cmd && !shift && key == ui.KeyLeft:
		return "\x1bOH", true // Home
	case cmd && !shift && key == ui.KeyRight:
		return "\x1bOF", true // End
	case cmd && shift && key == ui.KeyLeft:
		return "\x1b[1;2H", true // Shift+Home
	case cmd && shift && key == ui.KeyRight:
		return "\x1b[1;2F", true // Shift+End
	case cmd && !shift && key == ui.KeyBackspace:
		return "\x15", true // Control+U: to the line's start
	case cmd && !shift && key == ui.KeyDelete:
		return "\x0b", true // Control+K: to the line's end
	}
	return "", false
}

// terminalEvent reports a bell or notification escape of p, unless the
// user already closed the pane: a callback queued before the close must
// not revive it, nor tell the user about a terminal that is gone.
func (a *App) terminalEvent(p *termPane, title, body string) {
	if p.closed {
		return
	}
	if !p.attention {
		p.attention = true
		a.term.refreshContent()
	}
	a.notifyPaneTerminal(p, title, body)
}

// withTerminal runs fn once the emulator's library is loaded, which may
// download it the first time under go run and go test, off the UI
// thread; packaged apps carry it.
func (a *App) withTerminal(fn func()) {
	if !a.terminalModuleEnabled() {
		return
	}
	tp := &a.term
	if tp.loadErr != nil {
		return
	}
	if tp.loaded {
		fn()
		return
	}
	tp.pending = append(tp.pending, pendingTermCallback{gen: a.gen, fn: fn})
	if tp.loading {
		return
	}
	tp.loading = true
	tp.refreshContent()
	loader := tp.loadTerminal
	if loader == nil {
		loader = terminal.Load
	}
	a.safeGo("app/terminal/withTerminal", func() {
		err := loader()
		a.post.Post(func() {
			tp.loading = false
			pending := tp.pending
			tp.pending = nil
			tp.refreshContent()
			if err != nil {
				tp.loadErr = err
				return
			}
			tp.loaded = true
			if !a.terminalModuleEnabled() {
				return
			}
			for _, cb := range pending {
				if cb.gen == a.gen {
					if !a.terminalModuleEnabled() {
						return
					}
					cb.fn()
				}
			}
		})
	})
}

// clearTerminal clears the screen of a pane's terminal.
func (a *App) clearTerminal(p *termPane) {
	if p != nil && p.term != nil {
		p.term.ClearScreen()
	}
}

// toggleTerminal shows or hides the panel, with a terminal in it.
func (a *App) toggleTerminal() {
	if a.cfg != nil && !a.cfg.Modules.TerminalEnabled() {
		return
	}
	tp := &a.term
	if tp.open {
		a.hidePanel()
		return
	}
	a.showPanelView(panelTerminal)
	if len(tp.tabs) == 0 {
		a.newTerminalTab()
	}
}

// newTerminalTab opens a tab with a new terminal at the workspace root.
func (a *App) newTerminalTab() { a.newTerminalTabAt(a.root) }

// newTerminalTabAt opens a tab with a new terminal in dir.
func (a *App) newTerminalTabAt(dir string) {
	if dir == "" || !a.terminalModuleEnabled() {
		return
	}
	a.term.setLayout(true, a.term.maximized, panelTerminal)
	a.focusEditor = nil
	a.withTerminal(func() {
		if !a.terminalModuleEnabled() {
			return
		}
		tp := &a.term
		p, ok := a.spawnTermPane(dir, a.shellTitle())
		if !ok {
			return
		}
		tp.nextID++
		tab := &termTab{id: tp.nextID, root: &termNode{id: p.id, pane: p}, active: p}
		tp.tabs = append(tp.tabs, tab)
		tp.active = tab
		tp.requestFocus(p)
		tp.refreshContent()
	})
}

// spawnTermPane starts a terminal in dir, with termPane's title until
// its shell names it, and reports whether it started.
func (a *App) spawnTermPane(dir, title string) (*termPane, bool) {
	tp := &a.term
	tp.nextID++
	p := &termPane{id: tp.nextID, title: title}
	if err := a.newTerm(p, dir); err != nil {
		a.fail(locales.MsgCouldNotStartATerminal() + err.Error())
		return nil, false
	}
	return p, true
}

// splitTerminal splits the active pane across: vertical puts the new
// terminal below it, as Rex's split down; otherwise beside it.
func (a *App) splitTerminal(vertical bool) {
	if !a.terminalModuleEnabled() {
		return
	}
	tp := &a.term
	tab := tp.active
	if tab == nil {
		a.newTerminalTab()
		return
	}
	anchor := tab.active
	if tab.zoom != nil {
		anchor, tab.zoom = tab.zoom, nil
	}
	if anchor == nil {
		return
	}
	a.withTerminal(func() {
		if !a.terminalModuleEnabled() || anchor.closed {
			return
		}
		p, ok := a.spawnTermPane(a.paneDir(anchor), a.shellTitle())
		if !ok {
			return
		}
		if !a.addSplitPane(tab, anchor, p, vertical) {
			disposeTermPane(p)
		}
	})
}

// addSplitPane puts p beside anchor and gives it the keyboard, as Cmd+D
// does: its outline lights and keys typed next reach it.
func (a *App) addSplitPane(tab *termTab, anchor, p *termPane, vertical bool) bool {
	tp := &a.term
	tp.nextID++
	if !tab.root.split(anchor, p, vertical, tp.nextID) {
		return false
	}
	tab.active = p
	tp.requestFocus(p)
	tp.refreshContent()
	tp.setLayout(true, tp.maximized, panelTerminal)
	return true
}

// closePane closes a terminal: its split goes with it, its tab with its
// last terminal, and the panel with its last tab.
func (a *App) closePane(p *termPane) {
	tp := &a.term
	for ti, tab := range tp.tabs {
		order := tab.panes()
		i := slices.Index(order, p)
		if i < 0 {
			continue
		}
		disposeTermPane(p)
		if tab.zoom == p {
			tab.zoom = nil
		}
		if tab.root != nil {
			tab.root, _ = tab.root.remove(p)
		}
		left := tab.panes()
		switch {
		case len(left) == 0:
			tp.tabs = slices.Delete(tp.tabs, ti, ti+1)
			if tp.active == tab {
				tp.active = nil
				if n := len(tp.tabs); n > 0 {
					tp.active = tp.tabs[min(ti, n-1)]
				}
			}
		case tab.active == p:
			tab.active = left[min(i, len(left)-1)]
		}
		if tp.isFocused(p) {
			next := tp.activePane()
			if next == nil && a.focus != nil {
				a.focusEditor = a.focus.eds[a.focus.active]
			}
			tp.requestFocus(next)
		}
		if len(tp.tabs) == 0 {
			tp.renaming = nil
			a.stopTermTitleRefresh()
			a.hidePanel()
		}
		tp.refreshContent()
		return
	}
}

// termTabIndex is where tab sits in the panel, or -1.
func (a *App) termTabIndex(tab *termTab) int {
	return slices.Index(a.term.tabs, tab)
}

// selectTermTab shows tab, and its focused pane.
func (a *App) selectTermTab(tab *termTab) {
	if tab == nil {
		return
	}
	tp := &a.term
	tp.active = tab
	target := tab.active
	if tab.zoom != nil {
		target = tab.zoom
	}
	tp.requestFocus(target)
	tp.setLayout(tp.open, tp.maximized, panelTerminal)
	tp.refreshContent()
}

// cycleTermTab moves through the panel's tabs, dir steps around.
func (a *App) cycleTermTab(dir int) {
	tp := &a.term
	n := len(tp.tabs)
	if n < 2 {
		return
	}
	i := max(a.termTabIndex(tp.active), 0)
	a.selectTermTab(tp.tabs[(i+dir+n)%n])
}

// activateTermTabNumber shows the n-th terminal tab, counting from one.
func (a *App) activateTermTabNumber(n int) {
	tp := &a.term
	if n < 1 || n > len(tp.tabs) {
		return
	}
	a.selectTermTab(tp.tabs[n-1])
}

// moveTermTab moves tab to index to, as dragging it across the strip.
func (a *App) moveTermTab(tab *termTab, to int) {
	tp := &a.term
	from := a.termTabIndex(tab)
	if from < 0 {
		return
	}
	tp.tabs = slices.Delete(tp.tabs, from, from+1)
	tp.tabs = slices.Insert(tp.tabs, min(to, len(tp.tabs)), tab)
	tp.refreshContent()
}

// closeTermTab closes a tab and every terminal in it.
func (a *App) closeTermTab(tab *termTab) {
	for _, p := range tab.panes() {
		disposeTermPane(p)
	}
	tp := &a.term
	i := a.termTabIndex(tab)
	if i < 0 {
		return
	}
	tp.tabs = slices.Delete(tp.tabs, i, i+1)
	tp.refreshContent()
	if tp.renaming == tab {
		tp.renaming = nil
	}
	if tp.active == tab {
		tp.active = nil
		if n := len(tp.tabs); n > 0 {
			tp.active = tp.tabs[min(i, n-1)]
			tp.requestFocus(tp.activePane())
		}
	}
	if len(tp.tabs) == 0 {
		a.stopTermTitleRefresh()
		a.hidePanel()
	}
}

// closeOtherTermTabs closes every tab but tab.
func (a *App) closeOtherTermTabs(tab *termTab) {
	for _, other := range slices.Clone(a.term.tabs) {
		if other != tab {
			a.closeTermTab(other)
		}
	}
}

// toggleTermZoom shows the focused pane alone, or the tab again.
func (a *App) toggleTermZoom() {
	tab := a.term.active
	if tab == nil {
		return
	}
	if tab.zoom != nil {
		tab.zoom = nil
	} else {
		tab.zoom = tab.active
	}
	target := tab.active
	if tab.zoom != nil {
		target = tab.zoom
	}
	a.term.requestFocus(target)
	a.term.refreshContent()
}

// startTermRename edits a tab's name in place.
func (a *App) startTermRename(tab *termTab) {
	tp := &a.term
	tp.renaming, tp.rename = tab, tab.name
	tp.renameSig = ui.NewSignal(tp.rename)
	tp.renameOff = false
	tp.refreshContent()
}

// finishTermRename keeps or drops the name being edited.
func (a *App) finishTermRename(keep bool) {
	tp := &a.term
	if keep && tp.renaming != nil {
		name := strings.TrimSpace(tp.rename)
		if tp.renaming.name != name {
			tp.renaming.name = name
			a.saveConfigSoon()
		}
	}
	tp.renaming = nil
	tp.refreshContent()
}

// termSession is what of the panel a session keeps: each tab's shells,
// their directories, titles and splits, which tab was active, and
// whether the panel showed terminals at all.
func (a *App) termSession() (tabs []config.TermTab, active int, open bool) {
	tp := &a.term
	if tp.view != panelTerminal {
		return nil, 0, false
	}
	for _, tab := range tp.tabs {
		panes := tab.panes()
		if len(panes) == 0 {
			continue
		}
		index := make(map[*termPane]int, len(panes))
		saved := config.TermTab{Name: tab.name}
		for i, p := range panes {
			index[p] = i
			sp := config.TermPane{Title: p.title}
			if p.term != nil {
				sp.Dir = p.term.Dir()
			}
			saved.Panes = append(saved.Panes, sp)
		}
		saved.Root = saveTermLayout(tab.root, index)
		if i, ok := index[tab.active]; ok {
			saved.Active = i
		}
		if i, ok := index[tab.zoom]; ok {
			saved.Zoom = i + 1
		}
		if tp.active == tab {
			active = len(tabs)
		}
		tabs = append(tabs, saved)
	}
	if len(tabs) == 0 {
		return nil, 0, false
	}
	return tabs, active, tp.open
}

// openRestoredTerminals recreates the panel's tabs of the last session:
// a fresh shell at each one's directory, with its title, and its splits.
// The first failure ends the restore; terminals opened before it stay.
func (a *App) openRestoredTerminals(s config.Workspace) {
	if len(s.Terminals) == 0 || a.root == "" || !a.terminalModuleEnabled() {
		return
	}
	tp := &a.term
	tp.setLayout(s.PanelOpen, tp.maximized, panelTerminal)
	tp.requestFocus(nil)
	a.withTerminal(func() {
		if a.root == "" || len(tp.tabs) > 0 || !a.terminalModuleEnabled() {
			return
		}
		for i, saved := range s.Terminals {
			if len(saved.Panes) == 0 {
				continue
			}
			placeholders := make([]*termPane, len(saved.Panes))
			dirs := make(map[*termPane]string, len(saved.Panes))
			for j, sp := range saved.Panes {
				tp.nextID++
				p := &termPane{id: tp.nextID, title: sp.Title}
				placeholders[j] = p
				dirs[p] = sp.Dir
			}
			var root *termNode
			if saved.Root != nil {
				root = restoreTermLayout(saved.Root, placeholders)
				if root == nil {
					continue
				}
			} else {
				root = legacyTermTree(placeholders)
			}
			tp.nextID++
			tab := &termTab{id: tp.nextID, name: saved.Name, root: root}
			order := tab.panes()
			failed := false
			for _, p := range order {
				if err := a.newTerm(p, dirs[p]); err != nil {
					a.logErrorf("session: restoring terminal: %v", err)
					failed = true
					break
				}
			}
			if failed {
				for _, p := range order {
					disposeTermPane(p)
				}
				tp.setLayout(s.PanelOpen && len(tp.tabs) > 0, tp.maximized, tp.view)
				return
			}
			tab.active = order[min(max(saved.Active, 0), len(order)-1)]
			if saved.Zoom > 0 && saved.Zoom <= len(order) {
				tab.zoom = order[saved.Zoom-1]
			}
			tp.tabs = append(tp.tabs, tab)
			if i == s.ActiveTerminal {
				tp.active = tab
			}
		}
		if tp.active == nil && len(tp.tabs) > 0 {
			tp.active = tp.tabs[0]
		}
		if tp.open && tp.view == panelTerminal && tp.active != nil {
			tp.requestFocus(tp.activePane())
		}
		if len(tp.tabs) == 0 {
			tp.setLayout(false, tp.maximized, tp.view)
		}
		tp.refreshContent()
	})
}

// closeTerminals ends every terminal, as the workspace closes.
func (a *App) closeTerminals() {
	a.stopTermTitleRefresh()
	for _, tab := range a.term.tabs {
		for _, p := range tab.panes() {
			disposeTermPane(p)
		}
	}
	pct := a.term.pct
	sig := a.term.focusSig
	titleSeq := a.term.titleRefreshSeq
	a.term = termPanel{
		pct:                 pct,
		loading:             a.term.loading,
		loaded:              a.term.loaded,
		loadErr:             a.term.loadErr,
		loadTerminal:        a.term.loadTerminal,
		newTerminal:         a.term.newTerminal,
		runExternalTerminal: a.term.runExternalTerminal,
		termOS:              a.term.termOS,
		layoutRev:           a.term.layoutRev,
		focusSig:            sig,
		titleRefreshSeq:     titleSeq,
	}
	a.term.requestFocus(nil)
	bumpGitView(a.term.layoutRev)
}

// termDir is where a restored or new terminal starts: dir while it
// still is a directory of the workspace, the workspace's root else.
func (a *App) termDir(dir string) string {
	if dir == "" || a.root == "" || !a.withinWorkspace(dir) {
		return a.root
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return a.root
	}
	return dir
}

// paneDir is the working directory the pane's shell reported (OSC 7),
// or the workspace's root when the shell reported none, as one not
// running yet. A split starts where the split pane runs.
func (a *App) paneDir(p *termPane) string {
	if p != nil && p.term != nil && p.term.Dir() != "" {
		return p.term.Dir()
	}
	return a.root
}

// shellTitle is a new pane's title before its shell's first OSC title:
// the name of the shell that will run.
func (a *App) shellTitle() string {
	if a.cfg.TermShell != "" {
		return filepath.Base(a.cfg.TermShell)
	}
	return shellName()
}

func shellName() string {
	if sh := os.Getenv("SHELL"); sh != "" {
		return filepath.Base(sh)
	}
	return "shell"
}

// openTermLink opens a file path or local file:// URI a terminal printed
// (or linked via OSC 8), which Cmd+click opens, in the editor, at its
// location; other links open with the system. It runs on the UI thread.
func (a *App) openTermLink(p *termPane, link string) bool {
	var path, fragment string
	if strings.Contains(link, "://") {
		u, err := url.Parse(link)
		if err != nil {
			return false
		}
		var ok bool
		path, ok = localFileURIPath(link, u)
		if !ok {
			return false
		}
		fragment = u.Fragment
	} else {
		if link == "" {
			return false
		}
		path = link
		if strings.HasPrefix(path, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				path = filepath.Join(home, path[2:])
			}
		}
		if !filepath.IsAbs(path) {
			dir := a.root
			if p != nil && p.term != nil && p.term.Dir() != "" {
				dir = p.term.Dir()
			}
			path = filepath.Join(dir, path)
		}
		if base, anchor, ok := strings.Cut(path, "#"); ok && fileLinkAnchor(anchor).pos != nil {
			if _, err := os.Stat(path); err != nil {
				path, fragment = base, anchor
			}
		}
	}
	path, to := a.resolveFileLink(path, fragment)
	if fi, err := os.Stat(path); err != nil || fi.IsDir() {
		return false
	}
	a.cancelNav()
	d := a.openFileAt(path, to)
	if st := a.activeEditor(); st != nil {
		a.focusEditor = st
	} else if d != nil && d.loading {
		d.focusOnLoad = true
	}
	return true
}

// ----- View -----

// editorsAndPanel lays out the editors over the bottom panel, which the
// divider between them resizes, as Xcode's debug area.
func (a *App) editorsAndPanel(editors func()) {
	tp := &a.term
	if a.editorSettingsRevision == nil {
		a.editorSettingsRevision = ui.NewSignal(uint64(0))
	}
	if tp.layoutRev == nil {
		tp.layoutRev = ui.NewSignal(uint64(0))
	}
	ui.DynamicOn(func() [2]bool {
		tp.layoutRev.Get()
		return [2]bool{tp.open, tp.maximized}
	}, func(_ [2]bool) {
		a.editorPanelLayout(editors)
	})
}

func (a *App) editorPanelLayout(editors func()) {
	tp := &a.term
	if tp.pct <= 0 {
		tp.pct = float32(a.cfg.EditorPanelPct())
	}
	// A layout change, as maximizing the panel, rebuilds the panes and
	// takes the keyboard from the terminal: ask for it back.
	if tp.wasMax != tp.maximized {
		tp.wasMax = tp.maximized
		if tp.open && tp.view == panelTerminal {
			if target := tp.activePane(); target != nil {
				tp.requestFocus(target)
			}
		}
	}
	switch {
	case !tp.open:
		editors()
	case tp.maximized:
		a.terminalPanel()
	default:
		if tp.pctSig == nil {
			tp.pctSig = ui.NewSignal(tp.pct)
		}
		ui.SplitVerticalPercent(tp.pctSig, editors, func() { a.terminalPanel() }).Style(style.Grow(1), style.Width(style.Fill))
		ui.Effect(func() {
			pct := tp.pctSig.Get()
			if pct != tp.pct {
				tp.pct = pct
				a.cfg.PanelPct = float64(pct)
				a.saveConfigSoon()
			}
		})
	}
}

func (a *App) terminalPanel() {
	type panelState struct {
		view    panelView
		beta    bool
		content uint64
	}
	ui.DynamicOn(func() panelState {
		a.term.layoutRev.Get()
		a.editorSettingsRevision.Get()
		state := panelState{view: a.term.view, beta: a.cfg.BetaEnabled(config.BetaTerminalPanel)}
		if state.view == panelTerminal {
			state.content = a.term.contentRev
		}
		return state
	}, func(state panelState) {
		if state.beta {
			a.terminalPanelBeta()
			return
		}
		a.terminalPanelLegacy()
	})
}

func (a *App) terminalFont() termFont {
	f := termFont{Family: a.cfg.TermFontFamily, Size: float32(a.cfg.TerminalFontSize()), Weight: a.cfg.TermFontWeight, Thicken: a.cfg.TermThicken}
	if a.cfg.TermFontFallback != "" {
		if f.Family == "" {
			f.Family = "monospace"
		}
		f.Family += ", " + a.cfg.TermFontFallback
	}
	if a.cfg.TermLineHeight >= -20 && a.cfg.TermLineHeight <= 100 {
		f.LineHeight = float32(1 + a.cfg.TermLineHeight/100)
	}
	if a.cfg.TermNoLigatures {
		f.Features = append([]string{"-liga", "-calt"}, f.Features...)
	}
	if len(a.cfg.TermFontFeatures) > 0 {
		f.Features = append(slices.Clone(a.cfg.TermFontFeatures), f.Features...)
	}
	return f
}

// applyTerminalPrefs gives running terminals the Terminal pane's settings.
func (a *App) applyTerminalPrefs() {
	cos := termCopyOnSelectOff
	if a.cfg.TermCopyOnSelect {
		cos = termCopyOnSelectClipboard
	}
	for _, tab := range a.term.tabs {
		for _, p := range tab.panes() {
			if p.term != nil {
				p.term.SetFont(a.terminalFont())
				p.term.SetCopyOnSelect(cos)
				p.term.SetMinimumContrast(float32(a.cfg.EffectiveTermMinContrast()))
				p.term.SetTheme(a.cfg.TermAppearance)
			}
		}
	}
}
