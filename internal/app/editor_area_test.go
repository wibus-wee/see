package app

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui/editor"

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
