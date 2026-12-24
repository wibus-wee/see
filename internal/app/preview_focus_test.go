package app

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
)

// A single-click preview in the project navigator leaves the keyboard in
// the tree, as the row says it does: the user keeps walking files with
// the arrows, and on macOS Enter renames. The editor the preview shows
// must not take the focus as it appears, however long its file takes to
// load.
func TestPreviewClickKeepsKeyboardInTree(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"}))
	a := h.a
	pa := filepath.Join(a.root, "a.txt")
	h.settleFrames(func() bool { return h.treeHas(pa) })
	if err := h.tt.Click("a.txt"); err != nil {
		t.Fatalf("clicking the file: %v", err)
	}
	h.settleFrames(func() bool { d := a.docs[pa]; return d != nil && !d.loading })
	h.tt.Frame()
	d := a.docs[pa]
	lenBefore := d.buf.Len()
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if d.buf.Len() != lenBefore {
		d.buf.Undo()
		t.Fatal("Enter typed a newline into the previewed file: the editor stole the keyboard from the tree")
	}
	if runtime.GOOS == "darwin" && a.renameEntry == nil {
		t.Fatal("Enter did not begin a rename while the tree had the keyboard")
	}
}

// The focus is the tree's again as the preview replaces itself: clicking
// back into the tree and previewing another file keeps it there.
func TestSecondPreviewClickKeepsKeyboardInTree(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"}))
	a := h.a
	pa, pb := filepath.Join(a.root, "a.txt"), filepath.Join(a.root, "b.txt")
	h.settleFrames(func() bool { return h.treeHas(pa) && h.treeHas(pb) })
	if err := h.tt.Click("a.txt"); err != nil {
		t.Fatal(err)
	}
	h.settleFrames(func() bool { d := a.docs[pa]; return d != nil && !d.loading })
	// Back into the tree, as the user walks on.
	if err := h.tt.Click("a.txt"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if err := h.tt.Click("b.txt"); err != nil {
		t.Fatal(err)
	}
	h.settleFrames(func() bool { d := a.docs[pb]; return d != nil && !d.loading })
	h.tt.Frame()
	d := a.docs[pb]
	lenBefore := d.buf.Len()
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if d.buf.Len() != lenBefore {
		d.buf.Undo()
		t.Fatal("Enter typed a newline into the second preview: the editor took the keyboard from the tree")
	}
}

// A focused preview open asks for the keyboard once the document shows,
// unlike the tree preview that leaves it where it is.
func TestFocusedPreviewOpenFocusesTheEditor(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"}))
	a := h.a
	pb := filepath.Join(a.root, "b.txt")
	h.settleFrames(func() bool { return h.treeHas(pb) })
	a.previewOpen(pb, true)
	h.settleFrames(func() bool { d := a.docs[pb]; return d != nil && !d.loading })
	h.tt.Frame()
	h.tt.Frame()
	d := a.docs[pb]
	lenBefore := d.buf.Len()
	h.tt.Type("bb")
	h.tt.Frame()
	if d.buf.Len() != lenBefore+2 {
		t.Fatal("a focused preview open did not give the editor the keyboard")
	}
	d.buf.Undo()
	d.buf.Undo()
}

// Open Quickly is an explicit open: the chosen file gets a tab of its own
// beside the preview it was opened from, rather than replacing that preview.
func TestOpenQuicklyOpensNewTabInsteadOfReplacingPreview(t *testing.T) {
	h, a := newPreviewHarness(t)
	g := h.a.focus
	b := filepath.Join(h.a.root, "b.txt")
	chooseQuickFile(h, "b.txt")
	h.settle(func() bool { d := h.a.docs[b]; return d != nil && !d.loading })
	if !g.has(a.path) || !g.has(b) || g.active != b || g.preview != a.path {
		t.Fatalf("Open Quickly replaced the preview tab: active=%q preview=%q tabs=%v", g.active, g.preview, g.order)
	}
	if h.a.activeEditor() != g.eds[b] {
		t.Fatal("Open Quickly did not hand the keyboard to the new tab's editor")
	}
}

// A file already shown in another pane is still opened as a new tab in the
// focused pane; Open Quickly never pulls focus to the other pane.
func TestOpenQuicklyOpensInFocusedPane(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a", "c.txt": "c"}))
	a := h.open("a.txt")
	left := h.a.focus
	right := h.a.splitBeside(left, sideRight)
	h.a.requestGroupFocus(right)
	h.open("c.txt")
	h.tt.Frame()
	for h.a.focus != right {
		h.tt.Key(0, ui.KeyF6)
		h.tt.Frame()
	}
	if h.a.focus != right || right.has(a.path) {
		t.Fatalf("setup: focusRight=%v rightTabs=%v leftTabs=%v", h.a.focus == right, right.order, left.order)
	}
	chooseQuickFile(h, "a.txt")
	h.tt.Frame()
	if h.a.focus != right || !right.has(a.path) || right.active != a.path {
		t.Fatalf("Open Quickly opened outside the focused pane: focus=%v active=%q tabs=%v", h.a.focus == right, right.active, right.order)
	}
	if !left.has(a.path) || h.a.docs[a.path] != a || h.a.activeEditor() != right.eds[a.path] {
		t.Fatalf("Open Quickly lost the shared document or editor focus: left=%v doc=%v editor=%p", left.order, h.a.docs[a.path] == a, h.a.activeEditor())
	}
}

func chooseQuickFile(h *harness, rel string) {
	h.t.Helper()
	h.a.quick.files = []string{rel}
	h.a.openQuickPanel(rel)
	h.a.chooseQuick(0)
}
