package app

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestRevealInProjectNavigatorShortcut(t *testing.T) {
	files := map[string]string{
		"src/components/Widget.tsx":     "export const Widget = 1\n",
		"src/components/Widget.test.ts": "export const test = 1\n",
	}
	for i := range 80 {
		files[fmt.Sprintf("src/components/A%02d.txt", i)] = "filler\n"
	}
	h := newHarness(t, writeTree(t, files))
	a := h.a
	a.trustDismissed = true
	a.sidebarOff.Set(true)
	a.navigator.Set(navProblems)
	d := h.open("src/components/Widget.test.ts")
	a.treeOpen.Clear()
	a.reveal = ""
	st := a.activeEditor()
	a.focusEditor = st
	h.tt.Frame()

	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyJ)
	if a.sidebarOff.Get() || a.navigator.Get() != navFiles {
		t.Fatal("shortcut did not show the project navigator")
	}
	h.settleFrames(func() bool { return h.treeHas(d.path) })
	assertNavigatorSelection(t, h, d.path)
	if !a.treeOpen.Has(filepath.Join(a.root, "src", "components", "Widget.tsx")) {
		t.Fatal("the parent of the nested file stayed closed")
	}
	if a.activeEditor() != st {
		t.Fatal("reveal changed the active editor")
	}
	before := st.CursorPos()
	h.tt.Key(0, ui.KeyRight)
	if st.CursorPos() == before {
		t.Fatal("reveal took keyboard focus from the editor")
	}
}

func TestRevealInProjectNavigatorFromPaletteClearsFilter(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"src/current.txt": "current file\n",
		"docs/other.txt":  "other file\n",
	}))
	a := h.a
	d := h.open("src/current.txt")
	h.settleFrames(func() bool { return h.treeHas(d.path) })
	src := filepath.Join(a.root, "src")
	a.quick.files = []string{"src/current.txt", "docs/other.txt"}
	if err := h.tt.Click(commandLabel("files.filter")); err != nil {
		t.Fatal(err)
	}
	h.tt.Type("other")
	if h.treeHas(d.path) || a.treeOpen.Has(src) {
		t.Fatal("test filter did not hide the active file")
	}

	palette := jumpShortcut(t, "Command Palette")
	h.tt.Key(palette.shortcutMods, palette.shortcutKey)
	h.tt.Type("reveal in project")
	if !h.tt.HasText("Reveal in Project") {
		t.Fatal("reveal command is missing from the palette")
	}
	h.tt.Key(0, ui.KeyEnter)
	if a.filter.query != "" || !a.treeOpen.Has(src) {
		t.Fatal("reveal did not clear the filter and reopen the file's folder")
	}
	assertNavigatorSelection(t, h, d.path)
}

func TestRevealInProjectNavigatorWithNoProjectFile(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"existing.txt": "existing\n"}))
	h.a.newFile()
	h.a.navigator.Set(navProblems)
	h.tt.Frame()
	if h.a.commandEnabled("navigator.reveal") {
		t.Fatal("reveal is enabled for an untitled tab")
	}
	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyJ)
	if h.a.navigator.Get() != navProblems {
		t.Fatal("reveal changed the navigator with no project file to select")
	}
}

// Clicking a file in the tree must not move the tree: the row is
// already in view, so opening it needs no reveal. (Regression: the
// open activated the tab, which revealed the file, and the reveal
// scrolled the tree to centre the row or, as the tree rebuilt under
// it, back to its top.)
func TestTreeClickKeepsScrollPosition(t *testing.T) {
	files := map[string]string{}
	for i := range 100 {
		files[fmt.Sprintf("F%02d.txt", i)] = "x\n"
	}
	h := newHarness(t, writeTree(t, files))
	a := h.a
	p50 := filepath.Join(a.root, "F50.txt")
	h.settleFrames(func() bool { return h.treeHas(p50) })
	a.filter.list.ScrollTo(30, style.Start)
	h.tt.Frame()
	before, _ := a.filter.list.Visible()
	if before != 30 {
		t.Fatalf("test did not scroll the tree to row 30: first visible %d", before)
	}
	if err := h.tt.Click("F50.txt"); err != nil {
		t.Fatal(err)
	}
	h.settleFrames(func() bool { d := a.docs[p50]; return d != nil && !d.loading })
	h.tt.Frame()
	after, _ := a.filter.list.Visible()
	if after != before {
		t.Fatalf("clicking a visible tree row scrolled the tree from row %d to %d", before, after)
	}
	if a.treeRow < 0 || a.treeRow >= len(a.filter.rows) || a.filter.rows[a.treeRow] != p50 {
		t.Fatalf("click did not select F50.txt: row %d of %q", a.treeRow, a.filter.rows)
	}
}

// Clicking a second file while one is already open defers activation
// until the preview has loaded. That completion must still know the open
// came from the visible tree row; otherwise the delayed activate reveals
// the file again and recentres the tree.
func TestTreeClickKeepsScrollPositionWhenPreviewCompletes(t *testing.T) {
	files := map[string]string{}
	for i := range 100 {
		files[fmt.Sprintf("F%02d.txt", i)] = "x\n"
	}
	h := newHarness(t, writeTree(t, files))
	a := h.a
	h.open("F00.txt")
	p50 := filepath.Join(a.root, "F50.txt")
	h.settleFrames(func() bool { return h.treeHas(p50) })
	a.filter.list.ScrollTo(30, style.Start)
	h.tt.Frame()
	before, _ := a.filter.list.Visible()
	if before != 30 {
		t.Fatalf("test did not scroll the tree to row 30: first visible %d", before)
	}
	if err := h.tt.Click("F50.txt"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if a.focus.pendingPreview == nil {
		t.Fatal("test did not exercise the deferred preview completion path")
	}
	h.settleFrames(func() bool { d := a.docs[p50]; return d != nil && !d.loading })
	h.tt.Frame()
	after, _ := a.filter.list.Visible()
	if after != before {
		t.Fatalf("deferred preview activation scrolled the tree from row %d to %d", before, after)
	}
	if a.treeRow < 0 || a.treeRow >= len(a.filter.rows) || a.filter.rows[a.treeRow] != p50 {
		t.Fatalf("click did not select F50.txt: row %d of %q", a.treeRow, a.filter.rows)
	}
}

// When the outgoing preview replaces its tab beside a pinned tab, the
// close can briefly make the pinned tab active before the new preview is
// activated. The whole completion is still one tree click: neither that
// intermediate activation nor the final one may move the tree.
func TestTreeClickKeepsScrollPositionWhenReplacingPreviewBesidePinnedTab(t *testing.T) {
	files := map[string]string{}
	for i := range 100 {
		files[fmt.Sprintf("F%02d.txt", i)] = "x\n"
	}
	h := newHarness(t, writeTree(t, files))
	a := h.a
	h.open("F00.txt")
	a.previewOpen(filepath.Join(a.root, "F01.txt"))
	p01 := filepath.Join(a.root, "F01.txt")
	h.settleFrames(func() bool { d := a.docs[p01]; return d != nil && !d.loading })
	if a.focus.active != p01 || a.focus.preview != p01 || len(a.focus.order) != 2 {
		t.Fatalf("test did not set up a preview beside a pinned tab: active=%q preview=%q tabs=%v", a.focus.active, a.focus.preview, a.focus.order)
	}
	p50 := filepath.Join(a.root, "F50.txt")
	h.settleFrames(func() bool { return h.treeHas(p50) })
	a.filter.list.ScrollTo(30, style.Start)
	h.tt.Frame()
	before, _ := a.filter.list.Visible()
	if before != 30 {
		t.Fatalf("test did not scroll the tree to row 30: first visible %d", before)
	}
	if err := h.tt.Click("F50.txt"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if a.focus.pendingPreview == nil {
		t.Fatal("test did not exercise the deferred preview completion path")
	}
	h.settleFrames(func() bool { d := a.docs[p50]; return d != nil && !d.loading })
	h.tt.Frame()
	after, _ := a.filter.list.Visible()
	if after != before {
		t.Fatalf("replacing the preview scrolled the tree from row %d to %d", before, after)
	}
	if a.treeRow < 0 || a.treeRow >= len(a.filter.rows) || a.filter.rows[a.treeRow] != p50 {
		t.Fatalf("click did not select F50.txt: row %d of %q", a.treeRow, a.filter.rows)
	}
}

// A deferred preview that did not come from the tree still reveals its
// file when it activates; only the tree-click transaction is suppressed.
func TestDeferredPreviewOutsideTreeStillReveals(t *testing.T) {
	files := map[string]string{}
	for i := range 100 {
		files[fmt.Sprintf("F%02d.txt", i)] = "x\n"
	}
	h := newHarness(t, writeTree(t, files))
	a := h.a
	h.open("F00.txt")
	p50 := filepath.Join(a.root, "F50.txt")
	h.settleFrames(func() bool { return h.treeHas(p50) })
	a.filter.list.ScrollTo(30, style.Start)
	h.tt.Frame()
	before, _ := a.filter.list.Visible()
	a.previewOpen(p50, true)
	h.tt.Frame()
	if a.focus.pendingPreview == nil {
		t.Fatal("test did not exercise the deferred preview completion path")
	}
	h.settleFrames(func() bool { d := a.docs[p50]; return d != nil && !d.loading })
	h.tt.Frame()
	after, _ := a.filter.list.Visible()
	if after == before {
		t.Fatalf("deferred preview outside the tree did not reveal its row: first visible %d", after)
	}
	assertNavigatorSelection(t, h, p50)
}

func assertNavigatorSelection(t *testing.T, h *harness, path string) {
	t.Helper()
	a := h.a
	if a.treeRow < 0 || a.treeRow >= len(a.filter.rows) || a.filter.rows[a.treeRow] != path {
		t.Fatalf("row %d does not select %q", a.treeRow, path)
	}
	first, last := a.filter.list.Visible()
	if a.treeRow < first || a.treeRow > last {
		t.Fatalf("selected row %d is outside the visible range %d–%d", a.treeRow, first, last)
	}
}

func TestTreeDirectoryExpandKeepsVisibleTopStill(t *testing.T) {
	files := map[string]string{}
	for i := range 60 {
		files[filepath.Join(fmt.Sprintf("d%02d", i), "file.txt")] = "x\n"
	}
	h := newHarness(t, writeTree(t, files))
	a := h.a
	h.settleFrames(func() bool { return len(a.filter.rows) >= 60 })
	a.filter.list.ScrollTo(10, style.Start)
	h.tt.Frame()
	h.tt.Frame()
	beforeFirst, beforeLast := a.filter.list.Visible()
	if beforeFirst != 10 {
		t.Fatalf("test did not scroll the tree to row 10: visible %d–%d", beforeFirst, beforeLast)
	}
	targetRow := beforeFirst + 5
	target := a.filter.rows[targetRow]
	if err := h.tt.Click(filepath.Base(target)); err != nil {
		t.Fatalf("clicking visible directory row %q: %v", target, err)
	}
	h.settleFrames(func() bool { d := a.dirs[target]; return d != nil && d.loaded })
	h.tt.Frame()
	afterFirst, afterLast := a.filter.list.Visible()
	if afterFirst != beforeFirst {
		t.Fatalf("expanding a visible directory moved the tree top: before=%d–%d after=%d–%d targetRow=%d rows=%d", beforeFirst, beforeLast, afterFirst, afterLast, targetRow, len(a.filter.rows))
	}
}

func TestTreeFilterRefreshKeepsVisibleTopStill(t *testing.T) {
	files := map[string]string{}
	for i := range 60 {
		files[filepath.Join(fmt.Sprintf("d%02d", i), "file.txt")] = "x\n"
	}
	h := newHarness(t, writeTree(t, files))
	a := h.a
	h.settleFrames(func() bool { return len(a.filter.rows) >= 60 })
	a.filter.list.ScrollTo(10, style.Start)
	h.tt.Frame()
	h.tt.Frame()
	beforeFirst, beforeLast := a.filter.list.Visible()
	a.filter.refreshView()
	h.tt.Frame()
	afterFirst, afterLast := a.filter.list.Visible()
	if afterFirst != beforeFirst {
		t.Fatalf("refreshing the file tree moved the tree top: before=%d–%d after=%d–%d", beforeFirst, beforeLast, afterFirst, afterLast)
	}
}

func TestTreeFilterQueryChangeStartsAtTop(t *testing.T) {
	files := map[string]string{}
	quickFiles := make([]string, 0, 60)
	for i := range 60 {
		name := fmt.Sprintf("f%02d.txt", i)
		files[name] = "x\n"
		quickFiles = append(quickFiles, name)
	}
	h := newHarness(t, writeTree(t, files))
	a := h.a
	a.quick.files = quickFiles
	h.settleFrames(func() bool { return len(a.filter.rows) >= 60 })
	a.filter.list.ScrollTo(10, style.Start)
	h.tt.Frame()
	h.tt.Frame()
	beforeFirst, _ := a.filter.list.Visible()
	if beforeFirst != 10 {
		t.Fatalf("test did not scroll the tree to row 10: first=%d", beforeFirst)
	}
	if err := h.tt.Click(commandLabel("files.filter")); err != nil {
		t.Fatal(err)
	}
	h.tt.Type("f")
	h.settleFrames(func() bool { return a.filter.query == "f" && len(a.filter.rows) >= 60 })
	afterFirst, afterLast := a.filter.list.Visible()
	if afterFirst != 0 {
		t.Fatalf("changing the filter query restored the old unfiltered scroll position: visible=%d–%d", afterFirst, afterLast)
	}
}
