package app

import (
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/nav"
	"see/internal/theme"
	"see/locales"
)

// Focusing Tasks, Output, References, or Calls in either beta or legacy
// bottom panel must keep terminalFocused() false and route editor splits,
// find, close, navigation, tab cycling, and Escape to the editor.
func TestBottomPanelNonTerminalViewsRouteShortcutsToEditor(t *testing.T) {
	views := []struct {
		name string
		view panelView
	}{
		{"tasks", panelTasks},
		{"output", panelOutput},
		{"references", panelReferences},
		{"calls", panelCalls},
	}
	layouts := []struct {
		name string
		beta bool
	}{
		{"legacy", false},
		{"beta", true},
	}

	for _, layout := range layouts {
		for _, v := range views {
			t.Run(layout.name+"/"+v.name, func(t *testing.T) {
				h := newHarness(t, writeTree(t, map[string]string{
					"a.txt": "alpha line\n",
					"b.txt": "beta line\n",
				}))
				if layout.beta {
					enableTerminalPanelBeta(h)
				}
				b := h.open("b.txt")
				h.a.hist.Push(nav.Entry{Path: b.path, Line: 0, ByteColumn: 0})
				a := h.open("a.txt")
				h.a.activeEditor().GoTo(a.buf.Pos(4))

				p := &termPane{id: 1, title: "zsh"}
				tab := &termTab{id: 1, root: &termNode{id: 1, pane: p}, active: p}
				h.setTerminalPanel(termPanel{
					open:   true,
					view:   v.view,
					tabs:   []*termTab{tab},
					active: tab,
				})
				h.tt.Frame()

				focusPanel := func() {
					t.Helper()
					if err := h.tt.Focus(locales.MsgHideThePanel()); err != nil {
						t.Fatal(err)
					}
					if !h.a.term.panelOf.FocusWithin() {
						t.Fatal("panelOf did not have keyboard focus")
					}
					if h.a.terminalFocused() {
						t.Fatalf("terminalFocused() = true in non-terminal view %v", v.view)
					}
				}

				// Escape dismisses editor overlays instead of being swallowed.
				focusPanel()
				if !layout.beta {
					// Focusing the legacy hide button opens its tooltip; dismiss
					// the tooltip first while keeping focus inside panelOf.
					h.tt.Key(0, ui.KeyEscape)
					if !h.a.term.panelOf.FocusWithin() {
						t.Fatal("panelOf lost keyboard focus after dismissing tooltip")
					}
				}
				h.a.choices = &defChoices{}
				h.tt.Key(0, ui.KeyEscape)
				if h.a.choices != nil {
					t.Fatal("Escape did not dismiss choices overlay while non-terminal bottom view had focus")
				}

				// Navigation (Back / Forward) works on editor history.
				focusPanel()
				h.tt.Key(0, ui.KeyBack)
				h.tt.Frame()
				if h.a.activePath() != b.path {
					t.Fatalf("KeyBack moved to %q, want %q", h.a.activePath(), b.path)
				}
				focusPanel()
				h.tt.Key(0, ui.KeyForward)
				h.tt.Frame()
				if h.a.activePath() != a.path {
					t.Fatalf("KeyForward moved to %q, want %q", h.a.activePath(), a.path)
				}

				// Tab cycling switches editor tabs instead of being swallowed.
				focusPanel()
				if runtime.GOOS == "darwin" {
					h.tt.Key(ui.Cmd|ui.Shift, ui.KeyBracketRight)
				} else {
					h.tt.Key(ui.Ctrl, ui.KeyPageUp)
				}
				h.tt.Frame()
				if h.a.activePath() != b.path {
					t.Fatalf("tab cycle moved to %q, want %q", h.a.activePath(), b.path)
				}

				// Cmd+F opens editor find instead of being swallowed.
				findOpened := false
				st := h.a.activeEditor()
				origRenderFindBar := st.RenderFindBar
				st.RenderFindBar = func(bar ui.Element, f *editor.FindBar) {
					findOpened = true
					if origRenderFindBar != nil {
						origRenderFindBar(bar, f)
					}
				}
				focusPanel()
				h.tt.Key(ui.Cmd, ui.KeyF)
				h.tt.Frame()
				if !findOpened {
					t.Fatal("Cmd+F did not open editor find while non-terminal bottom view had focus")
				}

				// Cmd+\, Cmd+Shift+\, and Cmd+D split the editor, not the terminal.
				panesBefore := len(tab.panes())
				groupsBefore := len(h.a.groups())

				focusPanel()
				h.tt.Key(ui.Cmd, ui.KeyBackslash)
				h.tt.Frame()
				if len(h.a.groups()) != groupsBefore+1 {
					t.Fatalf("Cmd+\\ groups=%d, want %d", len(h.a.groups()), groupsBefore+1)
				}
				if len(tab.panes()) != panesBefore {
					t.Fatalf("Cmd+\\ split terminal panes=%d, want %d", len(tab.panes()), panesBefore)
				}

				focusPanel()
				h.tt.Key(ui.Cmd|ui.Shift, ui.KeyBackslash)
				h.tt.Frame()
				if len(h.a.groups()) != groupsBefore+2 {
					t.Fatalf("Cmd+Shift+\\ groups=%d, want %d", len(h.a.groups()), groupsBefore+2)
				}
				if len(tab.panes()) != panesBefore {
					t.Fatalf("Cmd+Shift+\\ split terminal panes=%d, want %d", len(tab.panes()), panesBefore)
				}

				focusPanel()
				h.tt.Key(ui.Cmd, ui.KeyD)
				h.tt.Frame()
				if len(h.a.groups()) != groupsBefore+3 {
					t.Fatalf("Cmd+D groups=%d, want %d", len(h.a.groups()), groupsBefore+3)
				}
				if len(tab.panes()) != panesBefore {
					t.Fatalf("Cmd+D split terminal panes=%d, want %d", len(tab.panes()), panesBefore)
				}

				// Cmd+W closes the active editor tab, not the terminal pane or panel.
				focusPanel()
				activeBefore := h.a.focus.active
				h.tt.Key(ui.Cmd, ui.KeyW)
				h.tt.Frame()
				if h.a.focus != nil && h.a.focus.active == activeBefore && len(h.a.groups()) == groupsBefore+3 {
					t.Fatal("Cmd+W did not close the active editor tab")
				}
				if !h.a.term.open || len(h.a.term.tabs) != 1 {
					t.Fatalf("Cmd+W closed terminal panel/tabs: open=%v tabs=%d", h.a.term.open, len(h.a.term.tabs))
				}
			})
		}
	}
}

// Switching away from Terminal, hiding the panel, closing tabs, or toggling
// maximize must keep tp.focus and tp.focusSig synchronized immediately,
// even after terminal panes unmount.
func TestBottomPanelFocusSignalSynchronizesAcrossTransitions(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text\n"}))
	enableTerminalPanelBeta(h)
	h.open("a.txt")

	p1 := &termPane{id: 1, title: "zsh"}
	p2 := &termPane{id: 2, title: "node"}
	t1 := &termTab{id: 1, name: "one", root: &termNode{id: 1, pane: p1}, active: p1}
	t2 := &termTab{id: 2, name: "two", root: &termNode{id: 2, pane: p2}, active: p2}
	focusSig := ui.NewSignal[*termPane](p1)
	h.setTerminalPanel(termPanel{
		open:     true,
		view:     panelTerminal,
		tabs:     []*termTab{t1, t2},
		active:   t1,
		focus:    p1,
		focusSig: focusSig,
	})
	h.tt.Frame()

	// Switching to Tasks clears focus and focusSig immediately, even after unmount.
	h.a.showTasks()
	if h.a.term.view != panelTasks || h.a.term.focus != nil || focusSig.Get() != nil {
		t.Fatalf("showTasks: view=%v focus=%p sig=%p, want nil", h.a.term.view, h.a.term.focus, focusSig.Get())
	}
	h.tt.Frame()
	if focusSig.Get() != nil {
		t.Fatalf("focusSig stale after unmount in Tasks: %p", focusSig.Get())
	}

	// Switching back to Terminal restores focus to active pane.
	h.a.showPanelView(panelTerminal)
	if h.a.term.view != panelTerminal || h.a.term.focus != p1 || focusSig.Get() != p1 {
		t.Fatalf("showPanelView(panelTerminal): view=%v focus=%p sig=%p, want %p", h.a.term.view, h.a.term.focus, focusSig.Get(), p1)
	}

	// Switching to Output via command clears focus and focusSig immediately.
	var showOutput command
	for _, cmd := range commands() {
		if cmd.id == "output.show" {
			showOutput = cmd
			break
		}
	}
	showOutput.run(h.a)
	if h.a.term.view != panelOutput || h.a.term.focus != nil || focusSig.Get() != nil {
		t.Fatalf("output.show: view=%v focus=%p sig=%p, want nil", h.a.term.view, h.a.term.focus, focusSig.Get())
	}

	// Switching to References and Calls clears focusSig immediately.
	h.a.showPanelView(panelTerminal)
	h.a.showPanelView(panelReferences)
	if h.a.term.focus != nil || focusSig.Get() != nil {
		t.Fatalf("panelReferences kept focus=%p sig=%p", h.a.term.focus, focusSig.Get())
	}
	h.a.showPanelView(panelTerminal)
	h.a.showPanelView(panelCalls)
	if h.a.term.focus != nil || focusSig.Get() != nil {
		t.Fatalf("panelCalls kept focus=%p sig=%p", h.a.term.focus, focusSig.Get())
	}

	// Toggle maximize in terminal view keeps focusSig pointed at active pane.
	h.a.showPanelView(panelTerminal)
	h.a.togglePanelMaximize()
	if !h.a.term.maximized || h.a.term.focus != p1 || focusSig.Get() != p1 {
		t.Fatalf("togglePanelMaximize: max=%v focus=%p sig=%p", h.a.term.maximized, h.a.term.focus, focusSig.Get())
	}

	// Closing active tab updates focusSig to the remaining tab's active pane.
	h.a.closeTermTab(t1)
	if h.a.term.active != t2 || h.a.term.focus != p2 || focusSig.Get() != p2 {
		t.Fatalf("closeTermTab(t1): active=%p focus=%p sig=%p, want %p", h.a.term.active, h.a.term.focus, focusSig.Get(), p2)
	}

	// Closing the last tab hides the panel, clears focusSig, and sets focusEditor.
	h.a.closeTermTab(t2)
	if h.a.term.open || h.a.term.focus != nil || focusSig.Get() != nil {
		t.Fatalf("closeTermTab(last): open=%v focus=%p sig=%p", h.a.term.open, h.a.term.focus, focusSig.Get())
	}
	if h.a.focusEditor != h.a.activeEditor() {
		t.Fatalf("closeTermTab(last) did not restore focusEditor: got %p want %p", h.a.focusEditor, h.a.activeEditor())
	}
}

// Clicking the Hide Panel button in both beta and legacy layouts must close
// the panel, clear tp.focus and tp.focusSig, and restore focus to the editor.
func TestBottomPanelHideButtonClearsFocusAndRestoresEditor(t *testing.T) {
	for _, tc := range []struct {
		name string
		beta bool
	}{
		{"legacy", false},
		{"beta", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, writeTree(t, map[string]string{"a.txt": "hello\n"}))
			h.open("a.txt")
			if tc.beta {
				enableTerminalPanelBeta(h)
			}
			p := &termPane{id: 1, title: "zsh"}
			tab := &termTab{id: 1, root: &termNode{id: 1, pane: p}, active: p}
			focusSig := ui.NewSignal[*termPane](p)
			h.setTerminalPanel(termPanel{
				open:     true,
				view:     panelTerminal,
				tabs:     []*termTab{tab},
				active:   tab,
				focus:    p,
				focusSig: focusSig,
			})
			h.tt.Frame()

			if err := h.tt.Focus(locales.MsgHideThePanel()); err != nil {
				t.Fatal(err)
			}
			if !h.a.terminalFocused() {
				t.Fatal("terminal panel did not have keyboard focus before hide")
			}

			if err := h.tt.Click(locales.MsgHideThePanel()); err != nil {
				t.Fatal(err)
			}
			h.tt.Frame()

			if h.a.term.open || h.a.term.maximized {
				t.Fatalf("hide button left panel open=%v maximized=%v", h.a.term.open, h.a.term.maximized)
			}
			if h.a.term.focus != nil || focusSig.Get() != nil {
				t.Fatalf("hide button left focus=%p focusSig=%p, want nil", h.a.term.focus, focusSig.Get())
			}
			if st := h.a.activeEditor(); st == nil || !st.Focused() {
				t.Fatalf("hide button did not restore focus to active editor: st=%v focused=%v", st, st != nil && st.Focused())
			}
		})
	}
}

// Legacy panel updates legacyTermList() colors dynamically on theme changes
// and renders shared split-pane headers, controls, and focus indicators.
func TestLegacyPanelDynamicThemeAndSplitPaneHeader(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text\n"}))
	h.tt.SetDark(false)
	h.open("a.txt")

	left := &termPane{id: 1, title: "vim"}
	right := &termPane{id: 2, title: "node"}
	root := &termNode{
		id:     1,
		first:  &termNode{id: 1, pane: left},
		second: &termNode{id: 2, pane: right},
		ratio:  50,
	}
	tab := &termTab{id: 1, name: "main", root: root, active: right}
	focusSig := ui.NewSignal[*termPane](right)
	h.setTerminalPanel(termPanel{
		open:     true,
		view:     panelTerminal,
		tabs:     []*termTab{tab},
		active:   tab,
		focus:    right,
		focusSig: focusSig,
	})
	h.tt.Frame()

	// Verify shared split-pane headers and active focus switching in legacy mode.
	vimRect, ok := h.tt.Find("vim")
	if !ok {
		t.Fatalf("legacy split pane header missing for vim: %v", h.tt.Texts())
	}
	if _, ok := h.tt.Find("node"); !ok {
		t.Fatalf("legacy split pane header missing for node: %v", h.tt.Texts())
	}
	if err := h.tt.Click("vim"); err != nil {
		t.Fatal(err)
	}
	if focusSig.Get() != left || tab.active != left {
		t.Fatalf("clicking legacy pane header left focus=%p active=%p, want %p", focusSig.Get(), tab.active, left)
	}

	// Verify legacyTermList() background/border updates dynamically on theme change.
	hideRect, ok := h.tt.Find(locales.MsgHideThePanel())
	if !ok {
		t.Fatalf("legacy hide button missing: %v", h.tt.Texts())
	}
	lightImg := h.tt.Image()
	darkTheme, _ := theme.New(ui.DarkTheme(), 1)
	h.a.ctx.SetTheme(darkTheme)
	h.tt.Frame()
	darkImg := h.tt.Image()

	// Sample the right-strip area around the hide button.
	x0 := max(int(hideRect.X)-100, 0)
	y0 := int(hideRect.Y)
	x1 := min(int(hideRect.X+hideRect.W)+10, darkImg.Bounds().Dx())
	y1 := min(int(hideRect.Y+hideRect.H)+80, darkImg.Bounds().Dy())
	if n := changedPixels(lightImg, darkImg, x0, y0, x1, y1); n == 0 {
		t.Fatalf("legacyTermList did not repaint on theme switch (region %d,%d..%d,%d, vim=%v)", x0, y0, x1, y1, vimRect)
	}
}
