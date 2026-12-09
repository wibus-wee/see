package app

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// terminalKeyTester builds the app's shortcut layer over a focused
// recorder, with a terminal panel in the state inTerm reports.
func terminalKeyTester(t *testing.T, focused bool) (*harness, *ui.Tester, *[]ui.Key) {
	t.Helper()
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text"}))
	h.a.term = termPanel{open: true, view: panelTerminal, focused: focused}
	var got []ui.Key
	tt := ui.NewTester(func() {
		h.a.shortcuts()
		// TODO(mygo 1.0): HandleInput is gone: use OnPointer, OnPointerMove, OnKey, OnScroll and OnTouch
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Focusable().AutoFocus().HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputKeyDown {
				got = append(got, ev.Key)
			}
			return true
		})
	}, 400, 200)
	tt.Frame()
	return h, tt, &got
}

// The keys a terminal program reads itself reach it while it has the
// keyboard: Escape leaves vim's insert mode, and Control+Left and
// Control+Right move by words in the shell. The app's window shortcuts
// must not ask for them, as asking takes them from the program.
func TestTerminalKeysReachTheProgram(t *testing.T) {
	_, tt, got := terminalKeyTester(t, true)
	for _, c := range []struct {
		mods ui.Modifiers
		key  ui.Key
	}{
		{0, ui.KeyEscape},
		{ui.Ctrl, ui.KeyLeft},
		{ui.Ctrl, ui.KeyRight},
		{0, ui.KeyLeft},
	} {
		*got = nil
		tt.Key(c.mods, c.key)
		if !slices.Contains(*got, c.key) {
			t.Errorf("%v+%v did not reach the terminal: got %v", c.mods, c.key, *got)
		}
	}
}

// Escape stays the app's while the keyboard is elsewhere: a window
// shortcut takes it before the focus sees it.
func TestEscapeIsTheAppsOutsideATerminal(t *testing.T) {
	_, tt, got := terminalKeyTester(t, false)
	tt.Key(0, ui.KeyEscape)
	if slices.Contains(*got, ui.KeyEscape) {
		t.Fatalf("Escape reached the focus with no terminal focused: %v", *got)
	}
}
