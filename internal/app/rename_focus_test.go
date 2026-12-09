package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Committing a rename returns the keyboard to the tree row that showed the
// input: the input owns Enter while it exists, then the user keeps walking
// neighboring files with the arrows instead of the key falling nowhere.
func TestRenameCommitKeepsKeyboardInTree(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"}))
	a := h.a
	pa, pb := filepath.Join(a.root, "a.txt"), filepath.Join(a.root, "b.txt")
	h.settleFrames(func() bool { return h.treeHas(pa) && h.treeHas(pb) })
	if err := h.tt.Click("a.txt"); err != nil {
		t.Fatalf("clicking the file: %v", err)
	}
	a.beginRename(pa)
	h.tt.Frame()
	h.tt.Type("aa")
	h.tt.Key(0, ui.KeyEnter)
	renamed := filepath.Join(a.root, "aa.txt")
	h.settleFrames(func() bool { return h.treeHas(renamed) })

	h.tt.Key(0, ui.KeyDown)
	h.tt.Frame()
	if a.treeRow < 0 || a.treeRow >= len(a.filter.rows) || a.filter.rows[a.treeRow] != pb {
		got := -1
		if a.treeRow >= 0 && a.treeRow < len(a.filter.rows) {
			got = a.treeRow
		}
		t.Fatalf("Down after rename chose row %d, want %q", got, pb)
	}
}

// The rename input of a row chosen in the tree reads in the theme's text
// color: the row's selection paints its text white on the accent, which
// must not reach the input's own face, or the name being edited is white
// on white.
func TestRenameInputKeepsReadableText(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"rename-me.txt": "x\n"}))
	a := h.a
	a.sidebarW.Set(260)
	p := filepath.Join(a.root, "rename-me.txt")
	h.settleFrames(func() bool { return h.treeHas(p) })
	a.filter.selected.Set(p)
	a.beginRename(p)
	h.tt.Frame()
	h.tt.Frame()
	if a.renameEntry == nil {
		t.Fatal("rename did not begin")
	}
	img := h.tt.Image()
	input := h.tt.TextInputState()
	if input.Text != filepath.Base(p) || input.Caret.H == 0 {
		t.Fatalf("rename input isn't focused: %+v", input)
	}
	caret := input.Caret
	// The suffix is not selected, so its ink must read on the input face.
	dark := 0
	for y := int(caret.Y); y < int(caret.Y+caret.H); y++ {
		for x := int(caret.X) + 3; x < int(caret.X)+18; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			rs, gs, bs := int(r>>8), int(g>>8), int(bl>>8)
			// Dark text on white: low sum without the blue selection cast.
			if rs+gs+bs < 300 {
				dark++
			}
		}
	}
	if dark < 10 {
		t.Fatalf("the rename input shows %d dark glyph pixels inside its face: white text on white", dark)
	}
}
