package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestProblemsNavigatorKeyboardSelectionNavigates(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"a.txt": "first\nsecond\nthird",
		"b.txt": "one\ntwo\nthree",
	}))
	b := h.open("b.txt")
	a := h.open("a.txt")
	a.diagnosticVersion = a.buf.Version()
	a.diagnostics = []editor.Diagnostic{{Start: 0, End: 2, Message: "First error", Source: "checker"}}
	b.diagnosticVersion = b.buf.Version()
	b.diagnostics = []editor.Diagnostic{
		{Start: 0, End: 2, Message: "Alpha error", Source: "checker"},
		{Start: 8, End: 10, Message: "Beta error", Source: "checker"},
	}
	h.tt.Frame()
	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyM)
	h.tt.Frame()
	if h.a.navigator.Get() != navProblems {
		t.Fatal("shortcut did not show Problems")
	}
	// Click the first diagnostic of the second file group, then move the
	// selection with the keyboard and activate it: the editor must jump
	// to the second diagnostic, not stay where the click had gone.
	if err := h.tt.Click("Error: Alpha error — b.txt:1:1"); err != nil {
		t.Fatalf("diagnostic click: %v in %q", err, h.tt.Texts())
	}
	h.tt.Frame()
	if h.a.activePath() != b.path || h.a.activeEditor().Cursor() != 0 {
		t.Fatalf("clicked diagnostic did not navigate: %s at %d", h.a.activePath(), h.a.activeEditor().Cursor())
	}
	h.tt.Key(0, ui.KeyDown)
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if h.a.activePath() != b.path || h.a.activeEditor().Cursor() != 8 {
		t.Fatalf("Down then Enter reached %s at %d, want b.txt at 8 (Beta error)", h.a.activePath(), h.a.activeEditor().Cursor())
	}
}

func TestProblemsNavigatorSelectionFollowsTheDiagnostic(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "one\ntwo\nthree"}))
	a := h.open("a.txt")
	a.diagnosticVersion = a.buf.Version()
	first := editor.Diagnostic{Start: 0, End: 2, Message: "Original first", Source: "checker"}
	second := editor.Diagnostic{Start: 8, End: 10, Message: "Original second", Source: "checker"}
	a.diagnostics = []editor.Diagnostic{first, second}
	h.tt.Frame()
	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyM)
	h.tt.Frame()
	// Select the second diagnostic. A refresh inserting a diagnostic
	// before it must not retarget the activation to its neighbor: Enter
	// still goes to the originally selected diagnostic.
	if err := h.tt.Click("Error: Original second — a.txt:3:1"); err != nil {
		t.Fatalf("diagnostic click: %v in %q", err, h.tt.Texts())
	}
	h.tt.Frame()
	inserted := editor.Diagnostic{Start: 4, End: 6, Message: "Inserted middle", Source: "checker"}
	a.diagnostics = []editor.Diagnostic{first, inserted, second}
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if h.a.activeEditor().Cursor() != 8 {
		t.Fatalf("Enter after a refresh reached %d, want 8 (Original second)", h.a.activeEditor().Cursor())
	}
}
