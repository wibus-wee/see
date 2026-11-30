package app

import (
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The macOS editing chords a terminal sends to its program, as other Mac
// terminals map them: Command+Left and Right are the line's ends, the
// Deletes erase to them, and Shift selects. Home and End go as the TERM
// names them (SS3 H for xterm-256color), the form a shell's line editor
// binds without turning on application cursor mode.
func TestTerminalEditSequences(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the editing chords are macOS's")
	}
	for _, c := range []struct {
		mods ui.Modifiers
		key  ui.Key
		want string
	}{
		{ui.Cmd, ui.KeyLeft, "\x1bOH"},
		{ui.Cmd, ui.KeyRight, "\x1bOF"},
		{ui.Cmd | ui.Shift, ui.KeyLeft, "\x1b[1;2H"},
		{ui.Cmd | ui.Shift, ui.KeyRight, "\x1b[1;2F"},
		{ui.Cmd, ui.KeyBackspace, "\x15"},
		{ui.Cmd, ui.KeyDelete, "\x0b"},
		{0, ui.KeyHome, "\x1bOH"},
		{0, ui.KeyEnd, "\x1bOF"},
	} {
		got, ok := terminalEditSequence(c.mods, c.key)
		if !ok || got != c.want {
			t.Errorf("%v+%v = %q, %v; want %q", c.mods, c.key, got, ok, c.want)
		}
	}
	// The app's own chords are left alone: pane focus, history, a plain
	// arrow, and a key of the program's own with Shift or Control.
	for _, c := range []struct {
		mods ui.Modifiers
		key  ui.Key
	}{
		{ui.Cmd | ui.Alt, ui.KeyLeft},
		{ui.Cmd | ui.Alt, ui.KeyRight},
		{ui.Ctrl | ui.Cmd, ui.KeyLeft},
		{ui.Ctrl | ui.Cmd, ui.KeyRight},
		{ui.Alt, ui.KeyLeft},
		{0, ui.KeyLeft},
		{ui.Shift, ui.KeyLeft},
		{ui.Shift, ui.KeyHome},
		{ui.Ctrl, ui.KeyHome},
		{ui.Cmd | ui.Shift, ui.KeyBackspace},
		{ui.Cmd | ui.Alt, ui.KeyUp},
	} {
		if got, ok := terminalEditSequence(c.mods, c.key); ok {
			t.Errorf("%v+%v took the key as %q", c.mods, c.key, got)
		}
	}
}
