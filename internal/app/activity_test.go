package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"see/internal/github"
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
	v := &pullRequestReview{root: root, review: &github.Review{HeadSHA: "head"}}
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
	p.before(st, editor.InputEvent{Kind: editor.InputKeyDown})
	if p.changed(st) {
		t.Fatal("ignored key counted")
	}
	p.before(st, editor.InputEvent{Kind: editor.InputPointerDown})
	p.changed(st)
	p.before(st, editor.InputEvent{Kind: editor.InputPointerMove})
	st.Select(1, 4)
	if !p.changed(st) {
		t.Fatal("drag selection missed")
	}
	p.before(st, editor.InputEvent{Kind: editor.InputText})
	st.Buffer.Set("edited")
	if !p.changed(st) || p.changed(st) {
		t.Fatal("edit not consumed once")
	}
}

func TestWorkingTreeDiffScrollsWithAndWithoutWakaTime(t *testing.T) {
	var old, nw strings.Builder
	for i := 1; i <= 507; i++ {
		line := fmt.Sprintf("func before%d() {}\n", i)
		old.WriteString(line)
		nw.WriteString(line)
	}
	for i := 0; i < 90; i++ {
		old.WriteString(fmt.Sprintf("func oldLine%d() {}\n", i))
		nw.WriteString(fmt.Sprintf("func newLine%d() {}\n", i))
	}
	for i := 0; i < 80; i++ {
		line := fmt.Sprintf("func after%d() {}\n", i)
		old.WriteString(line)
		nw.WriteString(line)
	}
	root := gitRepo(t, map[string]string{"pr_stack_preview.go": old.String()})
	writeFile(t, root, "pr_stack_preview.go", nw.String())

	for _, withWaka := range []bool{false, true} {
		name := "no-wakatime"
		if withWaka {
			name = "with-wakatime"
		}
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, root)
			h.tt.Resize(1200, 760)
			if withWaka {
				h.a.wakaTime = &wakaTimeIntegration{tracker: new(wakaTimeSpy)}
			}
			h.readGit()
			if len(h.a.git.changes) == 0 {
				t.Fatal("expected unstaged change")
			}
			ch := h.a.git.changes[0]
			h.a.showGitDiff(ch, false)
			key := h.a.gitChangeTabKey(root, ch, false)
			h.settle(func() bool {
				v := h.a.focus.diffs[key]
				return v != nil && v.state != nil && h.a.focus.active == key
			})
			h.tt.Frame()
			h.tt.Frame()

			v := h.a.focus.diffs[key]
			bounds := h.a.focus.focusHandle.Bounds()
			// Scroll over the center divider/bridge AND over the right-side code.
			before := v.state.ScrollY()
			h.tt.Scroll(ui.Point{X: bounds.X + bounds.W/2, Y: bounds.Y + bounds.H/2}, 0, 240)
			h.tt.Frame()
			if v.state.ScrollY() <= before {
				t.Fatalf("working-tree diff did not scroll over center divider: before=%v after=%v bounds=%+v", before, v.state.ScrollY(), bounds)
			}

			mid := v.state.ScrollY()
			h.tt.Scroll(ui.Point{X: bounds.X + bounds.W*0.75, Y: bounds.Y + bounds.H/2}, 0, 240)
			h.tt.Frame()
			if v.state.ScrollY() <= mid {
				t.Fatalf("working-tree diff did not scroll over right pane: mid=%v after=%v", mid, v.state.ScrollY())
			}
		})
	}
}
