package app

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestJumpBarCompressesUnicodeBeforeFoldingSecondaryRoot(t *testing.T) {
	const first = "日本語のとても長いディレクトリ名"
	const second = "別のとても長いディレクトリの名前"
	const filename = "非常に長いドキュメントのファイル名.go"
	path := filepath.Join(first, second, "System", "Library", filename)
	primary := writeTree(t, map[string]string{"primary.go": "package main"})
	secondary := writeTree(t, map[string]string{
		path:           "package main",
		"secondary.go": "package main",
	})
	h := newMultiRootHarness(t, primary)
	h.a.addWorkspaceFolder(secondary)
	h.a.openIn(h.a.focus, filepath.Join(secondary, path), goTo{})
	h.settle(func() bool { return h.a.activeEditor() != nil })
	h.a.sidebarOff.Set(true)
	resize := func(width int) {
		h.tt.Resize(float32(width), harnessHeight)
		h.tt.Advance(300 * time.Millisecond)
		h.tt.Frame()
		h.tt.Frame()
	}
	resize(1400)
	var wide ui.AccessInfo
	h.settleFrames(func() bool {
		var ok bool
		wide, ok = h.tt.AccessByRole(ui.RoleMenuButton, first)
		return ok && wide.Bounds.W > 0
	})
	resize(600)
	if _, ok := h.tt.Find("Jump Bar overflow"); ok {
		t.Fatal("directories folded before reaching minimum width")
	}
	narrow, ok := h.tt.AccessByRole(ui.RoleMenuButton, first)
	if !ok || narrow.Bounds.W < 22 || narrow.Bounds.W >= wide.Bounds.W {
		t.Fatalf("Unicode directory did not compress: wide=%+v narrow=%+v", wide.Bounds, narrow.Bounds)
	}
	for _, name := range []string{"System", "Library", filename} {
		if _, ok := h.tt.AccessByRole(ui.RoleMenuButton, name); !ok {
			t.Fatalf("missing segment %q after compression", name)
		}
	}
	// Reload the folder so the menu opens while its entries are still in
	// flight; the menu must survive the redraw before the read lands and
	// then list the row once it does.
	h.a.refreshDir(secondary)
	h.tt.ClickAt(ui.Point{X: narrow.Bounds.X + narrow.Bounds.W/2, Y: narrow.Bounds.Y + narrow.Bounds.H/2})
	h.tt.Frame()
	h.settleFrames(func() bool { return slices.Contains(drawnMenuItems(h.tt), "secondary.go") })
	if got := drawnMenuItems(h.tt); !slices.Contains(got, "secondary.go") {
		t.Fatalf("compressed directory menu = %q, want secondary.go (roots: %q)", got, h.a.workspaceFolderPaths())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()

	resize(310)
	rootName := h.a.workspaceFolderLabel(secondary)
	root, rootOK := h.tt.AccessByRole(ui.RoleMenuButton, rootName)
	pill, pillOK := h.tt.AccessByRole(ui.RoleMenuButton, "Jump Bar overflow")
	file, fileOK := h.tt.AccessByRole(ui.RoleMenuButton, filename)
	if !rootOK || !pillOK || !fileOK || root.Bounds.X+root.Bounds.W >= pill.Bounds.X || pill.Bounds.X+pill.Bounds.W >= file.Bounds.X {
		t.Fatalf("root, overflow and file are out of order: root=%+v pill=%+v file=%+v", root.Bounds, pill.Bounds, file.Bounds)
	}
	if err := h.tt.Click("Jump Bar overflow"); err != nil {
		t.Fatal(err)
	}
	if got := drawnMenuItems(h.tt); !slices.Contains(got, first) || slices.Contains(got, filename) || slices.Contains(got, rootName) {
		t.Fatalf("overflow repeated a visible segment or omitted the hidden directory: %q", got)
	}
	if err := chooseJumpSubmenuItem(h.tt, first, "secondary.go"); err != nil {
		t.Fatal(err)
	}
	if got := h.a.activePath(); got != filepath.Join(secondary, "secondary.go") {
		t.Fatalf("opening a collapsed directory sibling used the wrong root: %q", got)
	}
}
