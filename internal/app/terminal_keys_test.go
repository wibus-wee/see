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
	h.a.choices = &defChoices{}
	var got []ui.Key
	tt := ui.NewTester(func() {
		h.a.shortcuts()
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Focusable().AutoFocus().OnKey(func(ev ui.KeyEvent) bool {
			got = append(got, ev.Key)
			return focused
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

// Escape closes the app's choices when the focused control leaves it
// to MyGo's window shortcut.
func TestEscapeIsTheAppsOutsideATerminal(t *testing.T) {
	h, tt, _ := terminalKeyTester(t, false)
	tt.Key(0, ui.KeyEscape)
	if h.a.choices != nil {
		t.Fatal("Escape did not dismiss the app's choices")
	}
}
