package app

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"see/internal/encoding"
	"see/internal/search"
)

func TestSearchExcerptRangesMergeNearbyMatches(t *testing.T) {
	got := searchExcerptRanges([]int{9, 0, 3, 20}, 22, 2)
	want := [][2]int{{0, 6}, {7, 12}, {18, 22}}
	if !slices.Equal(got, want) {
		t.Fatalf("ranges = %v, want %v", got, want)
	}
}

func TestSpliceLinesKeepsEndingsAndRejectsStaleLines(t *testing.T) {
	text := "a\r\nb\r\nc\r\nd\r\n"
	got, err := spliceLines(text, []lineEdit{
		{first: 0, old: []string{"a"}, new: []string{"A", "A2"}},
		{first: 2, old: []string{"c", "d"}, new: nil},
	})
	if err != nil || got != "A\r\nA2\r\nb\r\n" {
		t.Fatalf("splice = %q, %v", got, err)
	}
	if _, err := spliceLines(text, []lineEdit{{first: 1, old: []string{"x"}, new: []string{"y"}}}); !errors.Is(err, search.ErrStaleMatches) {
		t.Fatalf("stale lines: %v", err)
	}
}

func TestSearchResultsEditInPlaceAndSaveEachFile(t *testing.T) {
	if _, err := findRipgrep(""); err != nil {
		t.Skip(err)
	}
	root := writeTree(t, map[string]string{
		"a.txt": "one\nseed a\ntwo\n",
		"b.txt": "seed b\n",
		"c.txt": "seed c\n",
	})
	h := newHarness(t, root)
	open := h.open("a.txt")
	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	h.tt.Type("seed")
	h.tt.Key(0, ui.KeyEnter)
	h.settle(func() bool { return !h.a.find.running && h.a.find.stats.Matches == 3 })
	clickFindControl(t, h, "Edit Results")
	v := h.a.focus.diffs[searchEditTab]
	if v == nil || v.search == nil || h.a.focus.active != searchEditTab {
		t.Fatal("search results did not open as an editable tab")
	}
	h.settle(func() bool { return !v.search.loading })
	if got := len(v.search.files); got != 3 {
		t.Fatalf("files = %d", got)
	}
	excerpt := func(name string) *searchExcerpt {
		for _, f := range v.search.files {
			if filepath.Base(f.path) == name {
				return f.excerpts[0]
			}
		}
		t.Fatalf("no excerpt of %s", name)
		return nil
	}
	if got := excerpt("a.txt").st.Buffer.String(); got != "one\nseed a\ntwo" {
		t.Fatalf("excerpt shows %q", got)
	}
	excerpt("a.txt").st.Buffer.Set("one\nsprout a\nadded\ntwo")
	excerpt("b.txt").st.Buffer.Set("sprout b")
	writeFindTestFile(t, filepath.Join(root, "c.txt"), "seed changed\n")
	excerpt("c.txt").st.Buffer.Set("sprout c")
	h.tt.Frame()
	if !v.search.dirty() {
		t.Fatal("edits did not mark the results edited")
	}

	h.tt.Key(ui.Cmd, ui.KeyS)
	h.tt.Frame()
	if got := readFindTestFile(t, open.path); got != "one\nsprout a\nadded\ntwo\n" {
		t.Fatalf("open file = %q", got)
	}
	if got := open.buf.String(); got != "one\nsprout a\nadded\ntwo\n" || open.buf.Modified() {
		t.Fatalf("open document = %q, modified=%v", got, open.buf.Modified())
	}
	if got := readFindTestFile(t, filepath.Join(root, "b.txt")); got != "sprout b\n" {
		t.Fatalf("closed file = %q", got)
	}
	if got := readFindTestFile(t, filepath.Join(root, "c.txt")); got != "seed changed\n" {
		t.Fatalf("file changed on disk was overwritten: %q", got)
	}
	if !strings.Contains(v.search.note, "Saved 2 files.") || !v.search.noteErr {
		t.Fatalf("note = %q, err=%v", v.search.note, v.search.noteErr)
	}
	h.settle(func() bool { return !h.a.find.running && h.a.find.stats.Matches == 1 })
	if r := h.a.find.results; len(r) != 1 || filepath.Base(r[0].Path) != "c.txt" {
		t.Fatalf("navigator results were not refreshed from disk: %+v", r)
	}
	if got := v.search.summary(); got != "0 matches in 0 files" {
		t.Fatalf("summary counts the results as first read: %q", got)
	}
	if !excerpt("c.txt").st.Buffer.Modified() || excerpt("b.txt").st.Buffer.Modified() {
		t.Fatal("only the unsaved file should stay edited")
	}

	h.a.closeTab(h.a.focus, searchEditTab)
	if !h.a.focus.has(searchEditTab) {
		t.Fatal("closing discarded unsaved edits")
	}
	h.tt.Frame()
	clickFindControl(t, h, "Revert")
	h.a.closeTab(h.a.focus, searchEditTab)
	if h.a.focus.has(searchEditTab) {
		t.Fatal("reverted results did not close")
	}
}

func writeFindTestFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func openDirtySearchEditHarness(t *testing.T, files map[string]string, query, editFile, editedText string) (*harness, *searchEditView) {
	t.Helper()
	if _, err := findRipgrep(""); err != nil {
		t.Skip(err)
	}
	root := writeTree(t, files)
	h := newHarness(t, root)
	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	h.tt.Type(query)
	h.tt.Key(0, ui.KeyEnter)
	h.settle(func() bool { return !h.a.find.running && len(h.a.find.results) > 0 })
	clickFindControl(t, h, "Edit Results")
	tab := h.a.focus.diffs[searchEditTab]
	if tab == nil || tab.search == nil {
		t.Fatal("search edit tab did not open")
	}
	v := tab.search
	h.settle(func() bool { return !v.loading })
	for _, f := range v.files {
		if filepath.Base(f.path) == editFile {
			f.excerpts[0].st.Buffer.Set(editedText)
			h.tt.Frame()
			if !v.dirty() {
				t.Fatal("search edit did not become dirty")
			}
			return h, v
		}
	}
	t.Fatalf("no search edit file matching %s", editFile)
	return nil, nil
}

func TestSearchEditCloseWindowGuardsDirty(t *testing.T) {
	h, v := openDirtySearchEditHarness(t, map[string]string{
		"a.txt": "one\nseed a\ntwo\n",
	}, "seed", "a.txt", "one\nsprout a\ntwo")

	if len(h.a.dirtyDocs()) != 0 {
		t.Fatalf("expected no dirty docs, got %d", len(h.a.dirtyDocs()))
	}
	if !h.a.hasUnsaved() || len(h.a.dirtySearchEdits()) != 1 {
		t.Fatalf("hasUnsaved=%v dirtySearchEdits=%d", h.a.hasUnsaved(), len(h.a.dirtySearchEdits()))
	}

	// Cancel keeps workspace open and edits intact.
	h.host.confirm = func(string) (int, error) { return 2, nil }
	closed := false
	h.a.closeWindow(func() { closed = true })
	h.settle(func() bool { return h.a.confirm.Get() == nil })
	if closed || h.a.root == "" {
		t.Fatal("cancel should not close the window")
	}
	if !v.dirty() {
		t.Fatal("cancel should keep search edit dirty")
	}

	// Save failure keeps workspace open and edits intact.
	writeFindTestFile(t, filepath.Join(h.a.root, "a.txt"), "one\nchanged externally\ntwo\n")
	h.host.confirm = func(string) (int, error) { return 0, nil }
	h.a.closeWindow(func() { closed = true })
	h.settle(func() bool { return h.a.confirm.Get() == nil })
	if closed || h.a.root == "" {
		t.Fatal("failed save should not close the window")
	}
	if !v.dirty() || !v.noteErr {
		t.Fatalf("failed save should keep edits dirty and report error: dirty=%v noteErr=%v", v.dirty(), v.noteErr)
	}

	// Discard reverts excerpts and closes the workspace.
	h.host.confirm = func(string) (int, error) { return 1, nil }
	h.a.closeWindow(func() { closed = true })
	h.settle(func() bool { return closed })
	if v.dirty() {
		t.Fatal("discard should revert dirty search edit excerpts")
	}
	if h.a.root != "" {
		t.Fatalf("workspace did not close: root=%q", h.a.root)
	}
}

func TestSearchEditCloseWindowSaveAndAutoDiscardPrefs(t *testing.T) {
	t.Run("save succeeds and closes", func(t *testing.T) {
		h, v := openDirtySearchEditHarness(t, map[string]string{
			"a.txt": "one\nseed a\ntwo\n",
		}, "seed", "a.txt", "one\nsprout a\ntwo")
		target := filepath.Join(h.a.root, "a.txt")
		h.host.confirm = func(string) (int, error) { return 0, nil }
		closed := false
		h.a.closeWindow(func() { closed = true })
		h.settle(func() bool { return closed })
		if v.dirty() {
			t.Fatal("saved search edit should not remain dirty")
		}
		if got := readFindTestFile(t, target); got != "one\nsprout a\ntwo\n" {
			t.Fatalf("file on disk = %q, want saved edit", got)
		}
	})

	t.Run("ConfirmClose false auto-discards", func(t *testing.T) {
		h, v := openDirtySearchEditHarness(t, map[string]string{
			"a.txt": "one\nseed a\ntwo\n",
		}, "seed", "a.txt", "one\nsprout a\ntwo")
		target := filepath.Join(h.a.root, "a.txt")
		h.a.cfg.ConfirmClose = false
		prompted := false
		h.host.confirm = func(string) (int, error) { prompted = true; return 2, nil }
		closed := false
		h.a.closeWindow(func() { closed = true })
		if prompted {
			t.Fatal("ConfirmClose=false should not prompt")
		}
		if !closed || v.dirty() {
			t.Fatalf("ConfirmClose=false should revert and close: closed=%v dirty=%v", closed, v.dirty())
		}
		if got := readFindTestFile(t, target); got != "one\nseed a\ntwo\n" {
			t.Fatalf("auto-discard should not write edits: %q", got)
		}
	})
}

func TestSearchEditOpenWorkspaceGuardsDirty(t *testing.T) {
	h, v := openDirtySearchEditHarness(t, map[string]string{
		"a.txt": "one\nseed a\ntwo\n",
	}, "seed", "a.txt", "one\nsprout a\ntwo")
	ws1 := h.a.root
	ws2 := writeTree(t, map[string]string{"b.txt": "second\n"})

	// Cancel keeps ws1 open.
	h.host.confirm = func(string) (int, error) { return 2, nil }
	h.a.openWorkspace(ws2)
	h.settle(func() bool { return h.a.confirm.Get() == nil })
	if h.a.root != ws1 || !v.dirty() {
		t.Fatalf("cancel switched workspace or dropped edits: root=%q dirty=%v", h.a.root, v.dirty())
	}

	// Save writes edits and switches to ws2.
	h.host.confirm = func(string) (int, error) { return 0, nil }
	h.a.openWorkspace(ws2)
	h.settle(func() bool { return h.a.root == ws2 })
	if got := readFindTestFile(t, filepath.Join(ws1, "a.txt")); got != "one\nsprout a\ntwo\n" {
		t.Fatalf("ws1 file = %q, want saved edit", got)
	}
}

func TestSearchEditApproveProjectQuitGuardsDirty(t *testing.T) {
	h, v := openDirtySearchEditHarness(t, map[string]string{
		"a.txt": "one\nseed a\ntwo\n",
	}, "seed", "a.txt", "one\nsprout a\ntwo")
	target := filepath.Join(h.a.root, "a.txt")
	win := &fakeProjectWindowHost{}
	projects := []*projectWindow{{app: h.a, win: win}}

	// Cancel holds quit.
	h.host.confirm = func(string) (int, error) { return 2, nil }
	quit := false
	approveProjectQuit(projects, func() { quit = true })
	h.settle(func() bool { return h.a.confirm.Get() == nil })
	if quit || !v.dirty() {
		t.Fatalf("cancel should hold quit: quit=%v dirty=%v", quit, v.dirty())
	}

	// Save failure holds quit.
	writeFindTestFile(t, target, "one\nexternal change\ntwo\n")
	h.host.confirm = func(string) (int, error) { return 0, nil }
	approveProjectQuit(projects, func() { quit = true })
	h.settle(func() bool { return h.a.confirm.Get() == nil })
	if quit || !v.dirty() {
		t.Fatalf("save failure should hold quit: quit=%v dirty=%v", quit, v.dirty())
	}

	// Discard reverts Search Edit and approves quit.
	h.host.confirm = func(string) (int, error) { return 1, nil }
	approveProjectQuit(projects, func() { quit = true })
	h.settle(func() bool { return quit })
	if v.dirty() {
		t.Fatal("discard during quit should revert search edit")
	}
}

func TestSearchEditLoadsDirtyAndUntitledBuffers(t *testing.T) {
	if _, err := findRipgrep(""); err != nil {
		t.Skip(err)
	}
	root := writeTree(t, map[string]string{
		"a.txt": "disk line 0\ndisk line 1\n",
	})
	h := newHarness(t, root)
	open := h.open("a.txt")
	// Shift match line far beyond on-disk line count so disk read would produce empty/wrong excerpt.
	open.buf.Set("mem0\nmem1\nmem2\nmem3\nseed dirty\nmem5\n")

	// Create an untitled buffer with a match; remove its draft file so any disk read would fail.
	h.a.newFile()
	untitledPath := h.a.focus.active
	untitled := h.a.docs[untitledPath]
	if untitled == nil || !untitled.untitled {
		t.Fatal("expected untitled document")
	}
	_ = os.Remove(untitled.path)
	untitled.buf.Set("intro\nseed untitled\noutro\n")
	h.tt.Frame()

	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	h.tt.Type("seed")
	h.tt.Key(0, ui.KeyEnter)
	h.settle(func() bool { return !h.a.find.running && h.a.find.stats.Matches == 2 })

	clickFindControl(t, h, "Edit Results")
	tab := h.a.focus.diffs[searchEditTab]
	if tab == nil || tab.search == nil {
		t.Fatal("search edit tab did not open")
	}
	v := tab.search
	h.settle(func() bool { return !v.loading })

	var dirtyFile, untitledFile *searchEditFile
	for _, f := range v.files {
		switch f.path {
		case open.path:
			dirtyFile = f
		case untitled.path:
			untitledFile = f
		}
	}
	if dirtyFile == nil || dirtyFile.err != nil || len(dirtyFile.excerpts) != 1 {
		t.Fatalf("dirty open file not loaded from memory: %+v", dirtyFile)
	}
	if got, wantFirst := dirtyFile.excerpts[0].st.Buffer.String(), 2; got != "mem2\nmem3\nseed dirty\nmem5" || dirtyFile.excerpts[0].first != wantFirst {
		t.Fatalf("dirty excerpt = (%d, %q), want (%d, %q)", dirtyFile.excerpts[0].first, got, wantFirst, "mem2\nmem3\nseed dirty\nmem5")
	}
	if untitledFile == nil || untitledFile.err != nil || len(untitledFile.excerpts) != 1 {
		t.Fatalf("untitled file failed to load from memory: %+v", untitledFile)
	}
	if got := untitledFile.excerpts[0].st.Buffer.String(); got != "intro\nseed untitled\noutro" || untitledFile.excerpts[0].first != 0 {
		t.Fatalf("untitled excerpt = (%d, %q), want (0, %q)", untitledFile.excerpts[0].first, got, "intro\nseed untitled\noutro")
	}
}

func TestSearchEditSymlinkProtectionAndCanonicalLookup(t *testing.T) {
	root := writeTree(t, map[string]string{
		"real.txt": "one\nseed real\ntwo\n",
	})
	realPath := filepath.Join(root, "real.txt")
	linkPath := filepath.Join(root, "link.txt")
	if err := os.Symlink(realPath, linkPath); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	h := newHarness(t, root)
	linkDoc := h.open("link.txt")
	linkDoc.buf.Set("dirty symlink content\n")

	ex := h.a.newSearchExcerpt(&searchEditFile{path: realPath}, 0, []string{"one", "seed real", "two"})
	ex.st.Buffer.Set("one\nsprout real\ntwo")
	v := &searchEditView{
		files:    []*searchEditFile{{path: realPath, excerpts: []*searchExcerpt{ex}, matches: 1}},
		revision: ui.NewSignal(0),
	}

	// Dirty symlink-aliased open document must block save via replaceProtected.
	if h.a.saveSearchEdit(v) {
		t.Fatal("saveSearchEdit should refuse to overwrite a dirty symlink-aliased open document")
	}
	if !v.noteErr || !v.dirty() {
		t.Fatalf("expected protection error and dirty state: note=%q noteErr=%v dirty=%v", v.note, v.noteErr, v.dirty())
	}
	if got := readFindTestFile(t, realPath); got != "one\nseed real\ntwo\n" {
		t.Fatalf("real.txt was overwritten despite dirty symlink doc: %q", got)
	}

	// Clean symlink-aliased open document should resolve via docsForDiskPath and save cleanly.
	linkDoc.buf.Reset("one\nseed real\ntwo\n")
	if !h.a.saveSearchEdit(v) {
		t.Fatalf("saveSearchEdit should save through clean symlink-aliased doc: note=%q", v.note)
	}
	if got := linkDoc.buf.String(); got != "one\nsprout real\ntwo\n" || linkDoc.buf.Modified() {
		t.Fatalf("symlink open doc = %q, modified=%v", got, linkDoc.buf.Modified())
	}
	if got := readFindTestFile(t, realPath); got != "one\nsprout real\ntwo\n" {
		t.Fatalf("real.txt = %q, want saved edit", got)
	}
}

func TestSearchEditSavingLockBlocksConcurrentSaveAndReload(t *testing.T) {
	root := writeTree(t, map[string]string{"a.txt": "one\nseed a\ntwo\n"})
	h := newHarness(t, root)
	target := filepath.Join(root, "a.txt")
	ex := h.a.newSearchExcerpt(&searchEditFile{path: target}, 0, []string{"one", "seed a", "two"})
	ex.st.Buffer.Set("one\nsprout a\ntwo")
	v := &searchEditView{
		files:    []*searchEditFile{{path: target, excerpts: []*searchExcerpt{ex}, matches: 1}},
		revision: ui.NewSignal(0),
		saving:   true,
	}

	if h.a.saveSearchEdit(v) {
		t.Fatal("saveSearchEdit should not run while v.saving is true")
	}
	h.a.loadSearchEdit(v)
	if v.loading || len(v.files) != 1 {
		t.Fatalf("loadSearchEdit should not reload while v.saving is true: loading=%v files=%d", v.loading, len(v.files))
	}

	v.saving = false
	if !h.a.saveSearchEdit(v) {
		t.Fatalf("saveSearchEdit failed once unlocked: %q", v.note)
	}
	if v.saving {
		t.Fatal("saveSearchEdit did not reset v.saving after completion")
	}
}

func TestSearchEditRollbackAfterFormatOnSaveFailure(t *testing.T) {
	if _, err := exec.LookPath("gofmt"); err != nil {
		t.Skip("gofmt not available")
	}
	const initial = "package main\n\nfunc main() {\n    _ = \"seed\"\n}\n"
	root := writeTree(t, map[string]string{
		"main.go": initial,
	})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	h.a.cfg.FormatOnSave = true
	d := h.open("main.go")
	if d.buf.Modified() {
		t.Fatal("freshly opened file should not be modified")
	}
	// Force writeBufferEncoded to fail after checkDiskPrecondition and formatOnSave both run.
	d.charset = encoding.CharsetWin1252

	ex := h.a.newSearchExcerpt(&searchEditFile{path: d.path}, 0, strings.Split(strings.TrimSuffix(initial, "\n"), "\n"))
	// Replace with an unrepresentable rune in Windows-1252 while keeping spaces so gofmt also edits the buffer.
	ex.st.Buffer.Set("package main\n\nfunc main() {\n    _ = \"sprout 🚀\"\n}")
	v := &searchEditView{
		files:    []*searchEditFile{{path: d.path, excerpts: []*searchExcerpt{ex}, matches: 1}},
		revision: ui.NewSignal(0),
	}

	beforeVer := d.buf.Version()
	if h.a.saveSearchEdit(v) {
		t.Fatal("expected saveSearchEdit to fail when encoding fails")
	}
	// Verify formatOnSave actually applied a second edit step and both steps were undone (2 edits + 2 undos = +4 versions).
	if gotDelta := d.buf.Version() - beforeVer; gotDelta < 4 {
		t.Fatalf("expected multi-step edit + rollback (version delta >= 4), got delta=%d", gotDelta)
	}
	if got := d.buf.String(); got != initial {
		t.Fatalf("buffer was not rolled back to exact pre-save text:\ngot:  %q\nwant: %q", got, initial)
	}
	if d.buf.Modified() {
		t.Fatal("buffer should remain unmodified after rollback")
	}
	if !v.dirty() || !v.noteErr {
		t.Fatalf("search edit should stay dirty with error note: dirty=%v noteErr=%v", v.dirty(), v.noteErr)
	}
}

func TestSearchEditClosedUTF8BOMRoundTrip(t *testing.T) {
	root := writeTree(t, map[string]string{
		"bom.txt": "\ufeffseed line 0\nline 1\nline 2\n",
	})
	bomPath := filepath.Join(root, "bom.txt")
	h := newHarness(t, root)
	h.a.find.ran = search.Options{Query: "seed"}
	h.a.find.results = []search.File{
		{Path: bomPath, Matches: []search.Match{{Line: 0}}},
	}
	v := &searchEditView{scroll: ui.NewScrollState(), revision: ui.NewSignal(0)}
	h.a.loadSearchEdit(v)
	h.settle(func() bool { return !v.loading })

	if len(v.files) != 1 || v.files[0].err != nil || len(v.files[0].excerpts) != 1 {
		t.Fatalf("unexpected BOM load result: %+v", v.files)
	}
	ex := v.files[0].excerpts[0]
	if ex.first != 0 || len(ex.orig) == 0 || ex.orig[0] != "seed line 0" {
		t.Fatalf("orig[0] = %q (first=%d), want %q without BOM", ex.orig[0], ex.first, "seed line 0")
	}
	if strings.HasPrefix(ex.st.Buffer.String(), "\ufeff") {
		t.Fatalf("excerpt buffer retained BOM: %q", ex.st.Buffer.String())
	}

	ex.st.Buffer.Set("sprout line 0\nline 1\nline 2")
	if !h.a.saveSearchEdit(v) {
		t.Fatalf("saveSearchEdit failed on closed UTF-8 BOM file: note=%q noteErr=%v", v.note, v.noteErr)
	}
	if v.noteErr || v.dirty() {
		t.Fatalf("expected clean save on BOM file: note=%q noteErr=%v dirty=%v", v.note, v.noteErr, v.dirty())
	}
	if got := readFindTestFile(t, bomPath); got != "\ufeffsprout line 0\nline 1\nline 2\n" {
		t.Fatalf("BOM file on disk = %q, want BOM preserved with saved edit", got)
	}
}

func TestSearchEditLoadSequenceGuardDiscardsStaleCallback(t *testing.T) {
	root := writeTree(t, map[string]string{
		"first.txt":  "alpha match\n",
		"second.txt": "beta match\n",
	})
	firstPath := filepath.Join(root, "first.txt")
	secondPath := filepath.Join(root, "second.txt")
	h := newHarness(t, root)
	v := &searchEditView{scroll: ui.NewScrollState(), revision: ui.NewSignal(0)}

	nextPosted := func() func() {
		t.Helper()
		select {
		case fn := <-h.q:
			return fn
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for loadSearchEdit callback")
			return nil
		}
	}

	// Case 1: Newer callback runs first, then stale callback arrives late.
	h.a.find.ran = search.Options{Query: "alpha"}
	h.a.find.results = []search.File{{Path: firstPath, Matches: []search.Match{{Line: 0}}}}
	h.a.loadSearchEdit(v)
	staleCB := nextPosted()

	h.a.find.ran = search.Options{Query: "beta"}
	h.a.find.results = []search.File{{Path: secondPath, Matches: []search.Match{{Line: 0}}}}
	h.a.loadSearchEdit(v)
	freshCB := nextPosted()

	freshCB()
	staleCB()
	if v.loading || len(v.files) != 1 || v.files[0].path != secondPath {
		t.Fatalf("late stale callback corrupted view: loading=%v files=%+v", v.loading, v.files)
	}

	// Case 2: Stale callback runs before newer callback arrives.
	h.a.find.ran = search.Options{Query: "alpha"}
	h.a.find.results = []search.File{{Path: firstPath, Matches: []search.Match{{Line: 0}}}}
	h.a.loadSearchEdit(v)
	staleCB2 := nextPosted()

	h.a.find.ran = search.Options{Query: "beta"}
	h.a.find.results = []search.File{{Path: secondPath, Matches: []search.Match{{Line: 0}}}}
	h.a.loadSearchEdit(v)
	freshCB2 := nextPosted()

	staleCB2()
	if !v.loading || len(v.files) != 0 {
		t.Fatalf("stale callback should be ignored while newer load is pending: loading=%v files=%+v", v.loading, v.files)
	}
	freshCB2()
	if v.loading || len(v.files) != 1 || v.files[0].path != secondPath {
		t.Fatalf("newer callback did not populate view cleanly: loading=%v files=%+v", v.loading, v.files)
	}
}

func TestReadBoundedSearchEditFileRejectsOversized(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sample.txt")
	if err := os.WriteFile(p, []byte("0123456789abcdef"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := readBoundedSearchEditFile(p, 16)
	if err != nil || string(b) != "0123456789abcdef" {
		t.Fatalf("readBoundedSearchEditFile(16) = (%q, %v)", string(b), err)
	}
	if _, err := readBoundedSearchEditFile(p, 15); !errors.Is(err, search.ErrNotText) {
		t.Fatalf("readBoundedSearchEditFile(15) err = %v, want search.ErrNotText", err)
	}
}
