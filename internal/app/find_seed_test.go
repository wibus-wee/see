package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/locales"
)

// findSeedSetup selects sel in the document's editor, or puts the caret
// there when its ends meet, and opens the Find navigator as
// Cmd+Shift+F does.
func findSeedSetup(t *testing.T, text string, sel editor.Selection) *harness {
	t.Helper()
	root := writeTree(t, map[string]string{"a.txt": text})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	d := h.open("a.txt")
	st := h.a.focus.eds[d.path]
	if st == nil {
		t.Fatal("the document has no editor")
	}
	st.Select(sel.Anchor, sel.Head)
	h.tt.Frame()
	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	h.tt.Frame()
	return h
}

func TestFindInWorkspaceSeedsTheSelection(t *testing.T) {
	h := findSeedSetup(t, "alpha beta gamma\nbeta again\n", editor.Selection{Anchor: 6, Head: 10})
	if got := h.a.find.opts.Query; got != "beta" {
		t.Fatalf("query = %q, want the selection %q", got, "beta")
	}
	// Opening the panel selects the seeded query, so typing replaces it.
	h.tt.Type("gamma")
	h.tt.Frame()
	if got := h.a.find.opts.Query; got != "gamma" {
		t.Errorf("typing did not replace the seed: query = %q", got)
	}
}

func TestFindInWorkspaceSeedsTheFirstLineOfAMultilineSelection(t *testing.T) {
	h := findSeedSetup(t, "alpha beta\ngamma\n", editor.Selection{Anchor: 0, Head: 15})
	if got := h.a.find.opts.Query; got != "alpha beta" {
		t.Fatalf("query = %q, want the selection's first line", got)
	}
}

func TestFindInWorkspaceSeedsTheWordAtTheCaret(t *testing.T) {
	h := findSeedSetup(t, "alpha beta gamma\n", editor.Selection{Anchor: 8, Head: 8})
	if got := h.a.find.opts.Query; got != "beta" {
		t.Fatalf("query = %q, want the word at the caret %q", got, "beta")
	}
}

func TestFindInWorkspaceWhitespaceSelectionKeepsTheQuery(t *testing.T) {
	root := writeTree(t, map[string]string{"a.txt": "alpha   beta\n"})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	d := h.open("a.txt")
	h.a.find.opts.Query = "gamma"
	h.a.focus.eds[d.path].Select(5, 8) // spaces only
	h.tt.Frame()
	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	h.tt.Frame()
	if got := h.a.find.opts.Query; got != "gamma" {
		t.Errorf("query = %q, want %q untouched", got, "gamma")
	}
}

func TestFindInWorkspaceSeedRunsTheSearch(t *testing.T) {
	if _, err := findRipgrep(""); err != nil {
		t.Skip(err)
	}
	h := findSeedSetup(t, "seed here\nseed there\n", editor.Selection{Anchor: 0, Head: 4})
	h.settle(func() bool { return !h.a.find.running && h.a.find.stats.Matches >= 2 })
}

// A leading indent of the selection's first line is not part of the
// seed either: the query is the text, not its whitespace.
func TestFindInWorkspaceSeedTrimsTheIndent(t *testing.T) {
	h := findSeedSetup(t, "\t\tbeta and more\n", editor.Selection{Anchor: 0, Head: 10})
	if got := h.a.find.opts.Query; got != "beta and" {
		t.Fatalf("query = %q, want the selection trimmed, %q", got, "beta and")
	}
}

// With the panel already open and its query the user's, Cmd+Shift+F
// does not seed again: the word the caret moved to since must not
// retype what the user is searching for. A selection still seeds, as
// it does on reveal.
func TestFindInWorkspaceOpenKeepsTheUsersQuery(t *testing.T) {
	h := findSeedSetup(t, "alpha beta gamma\n", editor.Selection{Anchor: 6, Head: 10})
	if got := h.a.find.opts.Query; got != "beta" {
		t.Fatalf("seed = %q", got)
	}
	// The user types their own query, then moves the caret elsewhere.
	h.tt.Type("mine")
	h.tt.Frame()
	if got := h.a.find.opts.Query; got != "mine" {
		t.Fatalf("typed query = %q", got)
	}
	d := h.a.activeEditor()
	d.Select(0, 0) // caret on "alpha", nothing selected
	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	h.tt.Frame()
	if got := h.a.find.opts.Query; got != "mine" {
		t.Fatalf("reopening retyped the query: %q", got)
	}
	// A selection seeds even with the panel open.
	d.Select(11, 16) // "gamma"
	h.tt.Frame()
	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	h.tt.Frame()
	if got := h.a.find.opts.Query; got != "gamma" {
		t.Fatalf("a selection did not seed: query = %q", got)
	}
}

// Escape in the query field clears it, as a search field's does.
func TestFindQueryFieldEscapeClears(t *testing.T) {
	h := findSeedSetup(t, "alpha beta\n", editor.Selection{Anchor: 0, Head: 5})
	if got := h.a.find.opts.Query; got != "alpha" {
		t.Fatalf("query = %q", got)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if got := h.a.find.opts.Query; got != "" {
		t.Errorf("query after Escape = %q, want cleared", got)
	}
}

// A narrow sidebar shrinks the query field rather than clipping it or
// its controls: the field keeps room to type, and the options below it
// stay inside the sidebar's width.
func TestFindNavigatorFitsANarrowSidebar(t *testing.T) {
	for _, width := range []float32{160, 200, 260} {
		root := writeTree(t, map[string]string{"a.txt": "one\n"})
		h := newHarness(t, root)
		h.a.cfg.Trust(root)
		h.open("a.txt")
		h.a.navigator.Set(navFind)
		h.a.find.opts.Query = "Natural daylight outside."
		h.a.sidebarW.Set(width)
		h.tt.Frame()

		// The splitter is the sidebar's right edge.
		edge := float32(-1)
		for _, info := range h.tt.AccessAll() {
			if info.Role == ui.RoleSplitter {
				edge = info.Bounds.X
				break
			}
		}
		if edge < 0 {
			t.Fatalf("sidebar %v: no splitter", width)
		}

		input, ok := h.tt.AccessByRole(ui.RoleTextField, locales.MsgFindInWorkspace())
		if !ok {
			t.Fatalf("sidebar %v: no query field: %v", width, h.tt.AccessAll())
		}
		if input.Bounds.W < 16 {
			t.Errorf("sidebar %v: the query field is %v wide, no room to type", width, input.Bounds.W)
		}
		if right := input.Bounds.X + input.Bounds.W; right > edge {
			t.Errorf("sidebar %v: the query field ends at %v, past the sidebar's %v", width, right, edge)
		}
		visible := 0
		for _, info := range h.tt.AccessAll() {
			if info.Role != ui.RoleToggleButton || info.Bounds.W == 0 || info.Bounds.X > edge {
				continue
			}
			visible++
			if right := info.Bounds.X + info.Bounds.W; right > edge+1 {
				t.Errorf("sidebar %v: %q ends at %v, past the sidebar's %v", width, info.Name, right, edge)
			}
		}
		if visible < 5 {
			t.Errorf("sidebar %v: %d option toggles show, want all five", width, visible)
		}
	}
}
