package app

import (
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Cmd+Shift+W closes the workspace window, as Visual Studio Code's, and
// leaves the open tabs to the window. Elsewhere Ctrl+Shift+W belongs to
// the File menu's Close Folder accelerator.
func TestWindowCloseShortcutPlatforms(t *testing.T) {
	for _, tc := range []struct {
		goos    string
		mods    ui.Modifiers
		key     ui.Key
		present bool
	}{
		{"darwin", ui.Super | ui.Shift, ui.KeyW, true},
		{"linux", 0, 0, false},
		{"windows", 0, 0, false},
	} {
		mods, key, ok := windowCloseShortcut(tc.goos)
		if ok != tc.present || (ok && (mods != tc.mods || key != tc.key)) {
			t.Errorf("%s: window close shortcut = (%v, %v, %v), want (%v, %v, %v)",
				tc.goos, mods, key, ok, tc.mods, tc.key, tc.present)
		}
		if !ok {
			continue
		}
		for _, cmd := range commandsFor(tc.goos) {
			if cmd.shortcutKey == key && cmd.shortcutMods == mods {
				t.Errorf("%s: window close conflicts with command %q", tc.goos, cmd.name)
			}
		}
	}
}

func TestWindowCloseShortcutClosesTheWorkspaceWindow(t *testing.T) {
	mods, key, ok := windowCloseShortcut(runtime.GOOS)
	if !ok {
		t.Skip("Cmd+Shift+W closes the window on macOS only")
	}
	h := newHarness(t, writeTree(t, map[string]string{"a.go": "package a\n"}))
	d := h.open("a.go")
	h.tt.Frame()
	h.tt.Key(mods, key)
	h.tt.Frame()
	if h.host.closed != 1 {
		t.Fatalf("Cmd+Shift+W closed the window %d times, want 1", h.host.closed)
	}
	if h.a.focus.active != d.path {
		t.Fatalf("Cmd+Shift+W also closed the tab: active %q", h.a.focus.active)
	}
}
