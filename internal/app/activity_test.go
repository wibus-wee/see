package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"see/internal/prreview"
)

func TestActivityRecordsOnlyDisplayedSourceAndSuccessfulWrites(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "source.txt")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	spy := new(wakaTimeSpy)
	h.a.wakaTime = &wakaTimeIntegration{tracker: spy}
	d := h.open("source.txt")
	if !slices.Equal(spy.events, []capturedActivity{{path, false, false}}) {
		t.Fatalf("source open: %v", spy.events)
	}
	spy.events = nil
	h.a.reloadDoc(d)
	h.settle(func() bool { return !d.loading })
	h.a.saveActive()
	if len(spy.events) != 0 {
		t.Fatalf("reload or clean save: %v", spy.events)
	}
	d.buf.Set("edited")
	h.a.newFile()
	draft := h.a.docs[h.a.focus.active]
	draft.buf.Set("new")
	saved := filepath.Join(root, "new.txt")
	h.host.newFile = func(string, string) (string, error) { return saved, nil }
	h.a.saveAll()
	h.settle(func() bool { return !draft.untitled && !d.buf.Modified() })
	if len(spy.events) != 2 || !slices.Contains(spy.events, capturedActivity{saved, false, true}) || !slices.Contains(spy.events, capturedActivity{path, false, true}) {
		t.Fatalf("save all: %v", spy.events)
	}
	spy.events = nil
	draft.buf.Set("more")
	if err := os.WriteFile(saved, []byte("conflict"), 0600); err != nil {
		t.Fatal(err)
	}
	h.a.saveActive()
	if len(spy.events) != 0 {
		t.Fatalf("conflicting save: %v", spy.events)
	}
	if err := os.WriteFile(filepath.Join(root, "binary.bin"), []byte{1, 0, 2}, 0600); err != nil {
		t.Fatal(err)
	}
	h.open("binary.bin")
	h.open("missing.txt")
	if len(spy.events) != 0 {
		t.Fatalf("binary or failed open: %v", spy.events)
	}

}

func TestReviewActivityRequiresMatchingCheckout(t *testing.T) {
	root := t.TempDir()
	a := &App{wakaTime: &wakaTimeIntegration{tracker: new(wakaTimeSpy)}}
	a.git.root = root
	a.git.head = "other"
	v := &pullRequestReview{root: root, review: &prreview.Review{HeadSHA: "head"}}
	if p := a.reviewActivityPath(v, "file.go"); p != "" {
		t.Fatal(p)
	}
	a.git.head = "head"
	if p := a.reviewActivityPath(v, "../escape"); p != "" {
		t.Fatal(p)
	}
	if p := a.reviewActivityPath(v, "src/file.go"); p != filepath.Join(root, "src/file.go") {
		t.Fatal(p)
	}
}

func TestEditorActivityRequiresUserChange(t *testing.T) {
	st := &editor.State{Buffer: editor.NewBuffer("before")}
	var p editorActivity
	st.Buffer.Reset("reload")
	if p.changed(st) {
		t.Fatal("reload counted")
	}
	p.before(st, ui.InputEvent{Kind: ui.InputKeyDown})
	if p.changed(st) {
		t.Fatal("ignored key counted")
	}
	p.before(st, ui.InputEvent{Kind: ui.InputPointerDown})
	p.changed(st)
	// TODO(mygo 1.0): this ui.InputKind is gone: use OnPointer (ui.PointerEvent), OnPointerMove, OnKey (ui.KeyEvent), OnScroll, OnPinch and OnTouch
	p.before(st, ui.InputEvent{Kind: ui.InputPointerMove})
	st.Select(1, 4)
	if !p.changed(st) {
		t.Fatal("drag selection missed")
	}
	p.before(st, ui.InputEvent{Kind: ui.InputText})
	st.Buffer.Set("edited")
	if !p.changed(st) || p.changed(st) {
		t.Fatal("edit not consumed once")
	}
}
