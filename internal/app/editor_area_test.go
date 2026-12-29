package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/lsp"
	"see/locales"
)

func TestStatusBarUpdatesOnCaretMoveWithoutGroupTouch(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"notes.txt": "first line\ncafé world\nthird line\n",
	}))
	h.open("notes.txt")
	st := h.a.activeEditor()
	if st == nil {
		t.Fatal("active editor is nil")
	}
	revBefore := h.a.focus.revisionSignal().Peek()

	wantInitial := fmt.Sprintf(locales.MsgLineDColumnD(), 1, 1)
	if !h.tt.HasText(wantInitial) {
		t.Fatalf("initial status bar missing %q: %v", wantInitial, h.tt.Texts())
	}

	// Move caret onto line 2 after "café " (byte col 6, rune col 6) without touching group revision.
	st.GoTo(editor.Pos{Line: 1, Col: len("café ")})
	h.tt.Frame()

	if revAfter := h.a.focus.revisionSignal().Peek(); revAfter != revBefore {
		t.Fatalf("group revision changed unexpectedly: before=%d after=%d", revBefore, revAfter)
	}
	wantMoved := fmt.Sprintf(locales.MsgLineDColumnD(), 2, 6)
	if !h.tt.HasText(wantMoved) {
		t.Fatalf("status bar did not update after caret move to %q: %v", wantMoved, h.tt.Texts())
	}

	// Move caret to line 3, col 4 and verify another update without group revision bump.
	st.GoTo(editor.Pos{Line: 2, Col: 3})
	h.tt.Frame()

	wantThird := fmt.Sprintf(locales.MsgLineDColumnD(), 3, 4)
	if !h.tt.HasText(wantThird) {
		t.Fatalf("status bar did not update after second caret move to %q: %v", wantThird, h.tt.Texts())
	}
}

func multiCursorText(key string, count int) string {
	return locales.Catalog.Format(i18n.Locale(), key, map[string]any{"count": count})
}

func TestMultiCursorStatusShowsCursorsAndSelectionsAndEscapeExits(t *testing.T) {
	useEnglishEditorMenu(t)
	h := newHarness(t, writeTree(t, map[string]string{
		"notes.txt": "alpha beta\nalpha gamma\nalpha delta\n",
	}))
	h.open("notes.txt")
	st := h.a.activeEditor()
	if st == nil {
		t.Fatal("active editor is nil")
	}
	if h.tt.HasText(multiCursorText("msgMultiCursorCursors", 2)) {
		t.Fatalf("single cursor showed a multi-cursor status: %v", h.tt.Texts())
	}
	update := func(fn func()) { fn() }
	clickEditorMenuItem(t, h.a.selectionMenu(update), "Add Cursor Below")
	clickEditorMenuItem(t, h.a.selectionMenu(update), "Add Cursor Below")
	h.tt.Frame()
	if got := len(st.Selections()); got != 3 {
		t.Fatalf("selections = %d, want 3", got)
	}
	wantCursors := multiCursorText("msgMultiCursorCursors", 3)
	if !h.tt.HasText(wantCursors) {
		t.Fatalf("status bar missing %q: %v", wantCursors, h.tt.Texts())
	}
	if !strings.Contains(wantCursors, "Esc") {
		t.Fatalf("multi-cursor status %q does not name the Escape exit", wantCursors)
	}

	st.Select(0, len("alpha"))
	clickEditorMenuItem(t, h.a.selectionMenu(update), "Select All Occurrences in File")
	h.tt.Frame()
	if got := len(st.Selections()); got != 3 {
		t.Fatalf("selections = %d, want 3", got)
	}
	wantSelections := multiCursorText("msgMultiCursorSelections", 3)
	if !h.tt.HasText(wantSelections) {
		t.Fatalf("status bar missing %q: %v", wantSelections, h.tt.Texts())
	}
	if h.tt.HasText(wantCursors) {
		t.Fatal("cursor status remained after selections became non-empty")
	}

	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if got := len(st.Selections()); got != 1 {
		t.Fatalf("Escape left %d selections: %+v", got, st.Selections())
	}
	if h.tt.HasText(wantSelections) || h.tt.HasText(multiCursorText("msgMultiCursorSelections", 1)) {
		t.Fatalf("status bar kept a multi-cursor status after Escape: %v", h.tt.Texts())
	}
}

func TestMultiCursorEscapeClosesOverlayBeforeCollapsingCursors(t *testing.T) {
	useEnglishEditorMenu(t)
	h := newHarness(t, writeTree(t, map[string]string{
		"notes.txt": "alpha\nbeta\ngamma\n",
	}))
	h.open("notes.txt")
	st := h.a.activeEditor()
	update := func(fn func()) { fn() }
	clickEditorMenuItem(t, h.a.selectionMenu(update), "Add Cursor Below")
	h.tt.Frame()
	if !h.tt.HasText(multiCursorText("msgMultiCursorCursors", 2)) {
		t.Fatalf("multi-cursor status missing before opening the palette: %v", h.tt.Texts())
	}
	h.a.openPalette()
	h.tt.Frame()
	if !h.a.quick.open.Peek() {
		t.Fatal("palette did not open")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.quick.open.Peek() {
		t.Fatal("Escape did not close the palette")
	}
	if got := len(st.Selections()); got != 2 {
		t.Fatalf("Escape closing the palette collapsed the cursors: %+v", st.Selections())
	}
	if !h.tt.HasText(multiCursorText("msgMultiCursorCursors", 2)) {
		t.Fatalf("multi-cursor status lost while the palette closed: %v", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if got := len(st.Selections()); got != 1 {
		t.Fatalf("Escape left %d selections: %+v", got, st.Selections())
	}
	if h.tt.HasText(multiCursorText("msgMultiCursorCursors", 2)) {
		t.Fatalf("multi-cursor status remained after Escape: %v", h.tt.Texts())
	}
}

func TestMultiCursorTypingPasteAndTransformUndoAsOneStep(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"notes.txt": "one\ntwo\nthree\n",
	}))
	d := h.open("notes.txt")
	st := h.a.activeEditor()
	original := d.buf.String()
	first, second := 3, 7
	reset := func() {
		st.SetSelections(
			editor.Selection{Anchor: first, Head: first},
			editor.Selection{Anchor: second, Head: second},
		)
		h.tt.Frame()
	}
	undo := func() {
		h.tt.Key(ui.Cmd, ui.KeyZ)
		h.tt.Frame()
	}
	reset()
	h.tt.Type("X")
	if got, want := d.buf.String(), "oneX\ntwoX\nthree\n"; got != want {
		t.Fatalf("multi-cursor typing produced %q, want %q", got, want)
	}
	undo()
	if got := d.buf.String(); got != original {
		t.Fatalf("one undo after typing produced %q, want %q", got, original)
	}

	reset()
	h.tt.SetClipboard("first\nsecond")
	h.tt.Key(ui.Cmd, ui.KeyV)
	h.tt.Frame()
	if got, want := d.buf.String(), "onefirst\ntwosecond\nthree\n"; got != want {
		t.Fatalf("line-distributed paste produced %q, want %q", got, want)
	}
	if got := len(st.Selections()); got != 2 {
		t.Fatalf("line-distributed paste left %d selections: %+v", got, st.Selections())
	}
	undo()
	if got := d.buf.String(); got != original {
		t.Fatalf("one undo after paste produced %q, want %q", got, original)
	}

	st.SetSelections(editor.Selection{Anchor: 0, Head: 3}, editor.Selection{Anchor: 4, Head: 7})
	h.tt.Frame()
	st.Run(editor.Uppercase)
	h.tt.Frame()
	if got, want := d.buf.String(), "ONE\nTWO\nthree\n"; got != want {
		t.Fatalf("multi-cursor transform produced %q, want %q", got, want)
	}
	undo()
	if got := d.buf.String(); got != original {
		t.Fatalf("one undo after transform produced %q, want %q", got, original)
	}
}

func TestMultiCursorStatusClearedWhenSwitchingAndClosingTabs(t *testing.T) {
	useEnglishEditorMenu(t)
	root := writeTree(t, map[string]string{
		"a.txt": "alpha\nbeta\ngamma\n",
		"b.txt": "one\ntwo\nthree\n",
	})
	h := newHarness(t, root)
	aDoc := h.open("a.txt")
	st := h.a.activeEditor()
	update := func(fn func()) { fn() }
	clickEditorMenuItem(t, h.a.selectionMenu(update), "Add Cursor Below")
	h.tt.Frame()
	want := multiCursorText("msgMultiCursorCursors", 2)
	if !h.tt.HasText(want) {
		t.Fatalf("multi-cursor status missing before switch: %v", h.tt.Texts())
	}

	h.open("b.txt")
	h.tt.Frame()
	if h.tt.HasText(want) {
		t.Fatalf("previous file's multi-cursor status followed the switch: %v", h.tt.Texts())
	}
	g := h.a.focus
	if old := g.eds[aDoc.path]; old == nil || len(old.Selections()) != 1 {
		t.Fatalf("leaving the tab kept multi-cursor state: %+v", old)
	}
	h.a.activate(aDoc.path)
	h.tt.Frame()
	if got := len(st.Selections()); got != 1 {
		t.Fatalf("reopened tab kept %d selections: %+v", got, st.Selections())
	}
	if h.tt.HasText(want) {
		t.Fatalf("multi-cursor status returned after switching away: %v", h.tt.Texts())
	}

	clickEditorMenuItem(t, h.a.selectionMenu(update), "Add Cursor Below")
	h.tt.Frame()
	if !h.tt.HasText(want) {
		t.Fatalf("multi-cursor status missing before close: %v", h.tt.Texts())
	}
	h.a.closeDoc(aDoc.path)
	h.tt.Frame()
	if _, ok := g.eds[aDoc.path]; ok {
		t.Fatal("closed document kept an editor state")
	}
	if h.tt.HasText(want) {
		t.Fatalf("closed document's multi-cursor status remained: %v", h.tt.Texts())
	}
}

func TestMultiCursorStateStaysConsistentAfterSaveAndFormat(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"notes.txt": "one\ntwo\nthree\n",
	}))
	d := h.open("notes.txt")
	st := h.a.activeEditor()
	st.SetSelections(editor.Selection{Anchor: 3, Head: 3}, editor.Selection{Anchor: 7, Head: 7})
	h.tt.Frame()
	h.tt.Type("!")
	if !h.tt.HasText(multiCursorText("msgMultiCursorCursors", 2)) {
		t.Fatalf("multi-cursor status missing before save: %v", h.tt.Texts())
	}
	if !h.a.saveDoc(d, false) {
		t.Fatal("save failed")
	}
	h.tt.Frame()
	if got := len(st.Selections()); got != 2 {
		t.Fatalf("save changed selections: %+v", st.Selections())
	}
	if !h.tt.HasText(multiCursorText("msgMultiCursorCursors", 2)) {
		t.Fatalf("multi-cursor status missing after save: %v", h.tt.Texts())
	}

	fh, fd, fst := formattingHarness(t)
	ln3 := fd.buf.Snapshot().LineStart(3)
	ln4 := fd.buf.Snapshot().LineStart(4)
	fst.SetSelections(editor.Selection{Anchor: ln3 + 4, Head: ln3 + 4}, editor.Selection{Anchor: ln4 + 4, Head: ln4 + 4})
	fh.tt.Frame()
	armDocumentFormat(fh, []lsp.TextEdit{
		{Range: lsp.Range{Start: lsp.Position{Line: 3, Character: 0}, End: lsp.Position{Line: 3, Character: 4}}, NewText: "\t"},
		{Range: lsp.Range{Start: lsp.Position{Line: 4, Character: 0}, End: lsp.Position{Line: 4, Character: 4}}, NewText: "\t"},
	})
	fh.tt.Frame()
	fh.a.formatDocument()
	fh.settle(func() bool {
		snap := fd.buf.Snapshot()
		return snap.Line(3) == "\tx := 1" && snap.Line(4) == "\t_ = x"
	})
	fh.tt.Frame()
	if got := len(fst.Selections()); got != 2 {
		t.Fatalf("format left %d selections: %+v", got, fst.Selections())
	}
	status := multiCursorStatus(fst)
	if status == "" || !fh.tt.HasText(status) {
		t.Fatalf("formatted document status = %q, texts = %v", status, fh.tt.Texts())
	}
}
