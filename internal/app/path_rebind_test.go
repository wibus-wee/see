package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/localhistory"
	"see/locales"
)

func TestRenamedMigratesAllGroupAppAndLocalHistoryState(t *testing.T) {
	t.Run("single file rename", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"notes.md": "# hello\n",
			"other.go": "package main\n",
		})
		h := newHarness(t, root)
		h.a.localHistoryStore = localhistory.New(t.TempDir())

		d := h.open("notes.md")
		oldPath := d.path
		newPath := filepath.Join(filepath.Dir(oldPath), "renamed.md")
		g := h.a.focus

		if _, _, err := h.a.localHistoryStore.Add(oldPath, "# prior snapshot\n", time.Now().UTC().Add(-time.Minute)); err != nil {
			t.Fatal(err)
		}

		// Populate all group and app maps/slices referencing oldPath.
		mdKey := markdownTab(oldPath)
		lhKey := localHistoryTab(oldPath)
		revKey := revisionPrefix + oldPath
		g.order = []string{oldPath, mdKey, lhKey, revKey, searchEditTab}
		g.mru = []string{oldPath, mdKey, lhKey, revKey}
		g.cycle = []string{oldPath, mdKey, lhKey, revKey}
		g.active = lhKey
		g.preview = oldPath
		g.tabRevealPath = oldPath

		mm := g.minimapOf(oldPath)
		g.pending[oldPath] = goTo{pos: &editor.Pos{Line: 0, Col: 1}}
		if g.markdownPreview == nil {
			g.markdownPreview = map[string]bool{}
		}
		g.markdownPreview[oldPath] = true
		if g.hexPreview == nil {
			g.hexPreview = map[string]bool{}
		}
		g.hexPreview[oldPath] = true
		hexCancelled := false
		if g.hexControls == nil {
			g.hexControls = map[string]*hexControl{}
		}
		g.hexControls[oldPath] = &hexControl{
			searching: true,
			seq:       3,
			cancel:    func() { hexCancelled = true },
		}
		if g.hexLists == nil {
			g.hexLists = map[string]*ui.ScrollState{}
		}
		hexList := &ui.ScrollState{}
		g.hexLists[oldPath] = hexList

		if g.diffs == nil {
			g.diffs = map[string]*gitDiffTab{}
		}
		lhTab := &gitDiffTab{
			name:         filepath.Base(oldPath),
			localHistory: &localHistoryView{path: oldPath, name: filepath.Base(oldPath), doc: d},
		}
		revTab := &gitDiffTab{
			name:     filepath.Base(oldPath),
			revision: &revisionView{path: oldPath, root: root},
		}
		searchRev := ui.NewSignal(0)
		searchTab := &gitDiffTab{
			name: "Search",
			search: &searchEditView{
				revision: searchRev,
				files:    []*searchEditFile{{path: oldPath}},
			},
		}
		g.diffs[lhKey] = lhTab
		g.diffs[revKey] = revTab
		g.diffs[searchEditTab] = searchTab

		h.a.closed = []closedTab{{path: oldPath, preview: true}, {path: filepath.Join(root, "other.go")}}
		h.a.recents = []string{oldPath, filepath.Join(root, "other.go")}

		if err := os.Rename(oldPath, newPath); err != nil {
			t.Fatal(err)
		}
		revBefore := g.revisionSignal().Peek()

		h.a.renamed(oldPath, newPath)

		if gotRev := g.revisionSignal().Peek(); gotRev <= revBefore {
			t.Fatalf("g.revision did not increment via g.touch(): before=%d after=%d", revBefore, gotRev)
		}

		newMD := markdownTab(newPath)
		newLH := localHistoryTab(newPath)
		newRev := revisionPrefix + newPath
		wantOrder := []string{newPath, newMD, newLH, newRev, searchEditTab}
		if !slices.Equal(g.order, wantOrder) {
			t.Fatalf("g.order = %v, want %v", g.order, wantOrder)
		}
		wantMRU := []string{newPath, newMD, newLH, newRev}
		if !slices.Equal(g.mru, wantMRU) {
			t.Fatalf("g.mru = %v, want %v", g.mru, wantMRU)
		}
		if !slices.Equal(g.cycle, wantMRU) {
			t.Fatalf("g.cycle = %v, want %v", g.cycle, wantMRU)
		}
		if g.active != newLH {
			t.Fatalf("g.active = %q, want %q", g.active, newLH)
		}
		if g.preview != newPath {
			t.Fatalf("g.preview = %q, want %q", g.preview, newPath)
		}
		if g.minimaps[oldPath] != nil || g.minimaps[newPath] != mm {
			t.Fatalf("g.minimaps not migrated: old=%v new=%v", g.minimaps[oldPath], g.minimaps[newPath])
		}
		if _, ok := g.pending[oldPath]; ok || g.pending[newPath].pos == nil {
			t.Fatalf("g.pending not migrated: %+v", g.pending)
		}
		if g.markdownPreview[oldPath] || !g.markdownPreview[newPath] {
			t.Fatalf("g.markdownPreview not migrated: %+v", g.markdownPreview)
		}
		if g.hexPreview[oldPath] || !g.hexPreview[newPath] {
			t.Fatalf("g.hexPreview not migrated: %+v", g.hexPreview)
		}
		hc := g.hexControls[newPath]
		if g.hexControls[oldPath] != nil || hc == nil || !hexCancelled || hc.searching || hc.seq != 4 {
			t.Fatalf("g.hexControls not migrated/cancelled: cancelled=%v hc=%+v", hexCancelled, hc)
		}
		if g.hexLists[oldPath] != nil || g.hexLists[newPath] != hexList {
			t.Fatalf("g.hexLists not migrated")
		}
		if g.diffs[lhKey] != nil || g.diffs[newLH] != lhTab || lhTab.localHistory.path != newPath || lhTab.localHistory.name != "renamed.md" || lhTab.name != "renamed.md" {
			t.Fatalf("localHistory diff tab not migrated: %+v", lhTab)
		}
		if g.diffs[revKey] != nil || g.diffs[newRev] != revTab || revTab.revision.path != newPath || revTab.name != "renamed.md" {
			t.Fatalf("revision diff tab not migrated: %+v", revTab)
		}
		if searchTab.search.files[0].path != newPath || searchRev.Peek() != 1 {
			t.Fatalf("search edit file path not migrated: path=%q rev=%d", searchTab.search.files[0].path, searchRev.Peek())
		}
		if h.a.closed[0].path != newPath || h.a.closed[1].path != filepath.Join(root, "other.go") {
			t.Fatalf("a.closed = %+v", h.a.closed)
		}
		if h.a.recents[0] != newPath || h.a.recents[1] != filepath.Join(root, "other.go") {
			t.Fatalf("a.recents = %+v", h.a.recents)
		}
		snaps, err := h.a.localHistoryStore.List(newPath)
		if err != nil || !slices.ContainsFunc(snaps, func(s localhistory.Snapshot) bool { return s.Text == "# prior snapshot\n" }) {
			t.Fatalf("localHistoryStore.List(newPath) = %+v, err=%v", snaps, err)
		}
	})

	t.Run("directory rename migrates nested closed and localHistory entries", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"dir/a.go": "package dir\n",
			"dir/b.go": "package dir\n",
		})
		h := newHarness(t, root)
		h.a.localHistoryStore = localhistory.New(t.TempDir())

		d := h.open("dir/a.go")
		oldDir := filepath.Join(h.a.root, "dir")
		newDir := filepath.Join(h.a.root, "pkg")
		closedOld := filepath.Join(oldDir, "b.go")
		closedNew := filepath.Join(newDir, "b.go")
		openNew := filepath.Join(newDir, "a.go")

		if _, _, err := h.a.localHistoryStore.Add(closedOld, "package dir // b\n", time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		h.a.closed = []closedTab{{path: closedOld}}
		h.a.recents = []string{d.path, closedOld}
		revBefore := h.a.focus.revisionSignal().Peek()

		if err := os.Rename(oldDir, newDir); err != nil {
			t.Fatal(err)
		}
		h.a.renamed(oldDir, newDir)

		if d.path != openNew {
			t.Fatalf("d.path = %q, want %q", d.path, openNew)
		}
		if h.a.closed[0].path != closedNew {
			t.Fatalf("a.closed[0].path = %q, want %q", h.a.closed[0].path, closedNew)
		}
		if !slices.Equal(h.a.recents, []string{openNew, closedNew}) {
			t.Fatalf("a.recents = %v", h.a.recents)
		}
		if h.a.focus.revisionSignal().Peek() <= revBefore {
			t.Fatal("expected g.revision to increment on directory rename")
		}
		snaps, err := h.a.localHistoryStore.List(closedNew)
		if err != nil || len(snaps) != 1 || snaps[0].Text != "package dir // b\n" {
			t.Fatalf("localHistoryStore.List(closedNew) = %+v, err=%v", snaps, err)
		}
	})
}

func TestSaveUntitledRetryAndCompletion(t *testing.T) {
	h := newHarness(t, "")
	h.a.newFile()
	d := h.a.docs[h.a.activePath()]
	d.buf.Set("# Draft\n")
	oldPath := d.path
	g := h.a.focus

	// Set up preview, cycle, markdownTab, minimap, and hex maps on the untitled doc.
	mdOld := markdownTab(oldPath)
	g.order = []string{oldPath, mdOld}
	g.mru = []string{oldPath, mdOld}
	g.cycle = []string{oldPath, mdOld}
	g.active = oldPath
	g.preview = oldPath
	mm := g.minimapOf(oldPath)
	if g.markdownPreview == nil {
		g.markdownPreview = map[string]bool{}
	}
	g.markdownPreview[oldPath] = true
	if g.hexPreview == nil {
		g.hexPreview = map[string]bool{}
	}
	g.hexPreview[oldPath] = false
	if g.hexControls == nil {
		g.hexControls = map[string]*hexControl{}
	}
	g.hexControls[oldPath] = &hexControl{seq: 1, revision: ui.NewSignal(uint64(0))}
	if g.hexLists == nil {
		g.hexLists = map[string]*ui.ScrollState{}
	}
	hexList := &ui.ScrollState{}
	g.hexLists[oldPath] = hexList

	// Point PickNewFile at a non-existent parent directory so the first write fails.
	missingDir := filepath.Join(t.TempDir(), "missing-subdir")
	target := filepath.Join(missingDir, "saved.md")
	h.host.newFile = func(root, name string) (string, error) {
		return target, nil
	}

	var retryFn func()
	doneCh := make(chan bool, 1)
	h.a.saveUntitled(d, func(ok bool) {
		for i := len(h.a.feedback.events) - 1; i >= 0; i-- {
			ev := h.a.feedback.events[i]
			if ev.action != nil && ev.action.label == locales.Retry() {
				retryFn = ev.action.fn
				break
			}
		}
		doneCh <- ok
	})
	var initialOK bool
	h.settle(func() bool {
		select {
		case initialOK = <-doneCh:
			return true
		default:
			return false
		}
	})
	if initialOK {
		t.Fatal("initial save to missing directory unexpectedly succeeded")
	}
	if retryFn == nil {
		t.Fatalf("expected Retry action in feedback events")
	}

	// Create the parent directory so writes can now succeed.
	if err := os.MkdirAll(missingDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Retry must reject concurrent saves while d.saving is already true.
	d.saving = true
	retryFn()
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("retry wrote file while d.saving was true: err=%v", err)
	}
	d.saving = false

	// 2. Retry must re-acquire reserveStandalonePath and reject if another window owns target.
	other := newHarness(t, "")
	other.a.newFile()
	otherDoc := other.a.docs[other.a.activePath()]
	if !reserveStandalonePath(other.a, otherDoc, target) {
		t.Fatal("failed to reserve standalone path on other window")
	}
	revealed := ""
	h.host.revealFile = func(p string) bool { revealed = p; return true }
	retryFn()
	if d.saving {
		t.Fatal("d.saving should remain false when standalone reservation is rejected")
	}
	if revealed != h.a.docPath(target) {
		t.Fatalf("RevealOpenFile = %q, want %q", revealed, h.a.docPath(target))
	}
	if len(h.a.feedback.events) == 0 || h.a.feedback.events[len(h.a.feedback.events)-1].msg != locales.MsgThatFileIsAlreadyOpen() {
		t.Fatalf("expected already-open failure on duplicate reservation, got %+v", h.a.feedback.events)
	}
	releaseStandalonePath(other.a, otherDoc, target)

	// 3. Retry succeeds once reservation is available, migrates all state, and calls g.touch().
	g.preview = oldPath
	revBefore := g.revisionSignal().Peek()
	retryFn()
	if !d.saving {
		t.Fatal("expected retry to set d.saving = true before write goroutine completes")
	}
	h.settle(func() bool { return !d.saving && !d.untitled })

	gotTarget := h.a.docPath(target)
	if d.path != gotTarget {
		t.Fatalf("d.path = %q, want %q", d.path, gotTarget)
	}
	if gotRev := g.revisionSignal().Peek(); gotRev <= revBefore {
		t.Fatalf("g.revision did not increment via g.touch(): before=%d after=%d", revBefore, gotRev)
	}
	mdNew := markdownTab(gotTarget)
	if !slices.Equal(g.order, []string{gotTarget, mdNew}) {
		t.Fatalf("g.order = %v, want [%q %q]", g.order, gotTarget, mdNew)
	}
	if !slices.Equal(g.cycle, []string{gotTarget, mdNew}) {
		t.Fatalf("g.cycle = %v, want [%q %q]", g.cycle, gotTarget, mdNew)
	}
	if g.preview != gotTarget {
		t.Fatalf("g.preview = %q, want %q", g.preview, gotTarget)
	}
	if g.minimaps[oldPath] != nil || g.minimaps[gotTarget] != mm {
		t.Fatalf("g.minimaps not migrated")
	}
	if g.markdownPreview[oldPath] || !g.markdownPreview[gotTarget] {
		t.Fatalf("g.markdownPreview not migrated")
	}
	if _, hadOld := g.hexPreview[oldPath]; hadOld {
		t.Fatalf("g.hexPreview retained old key")
	}
	if _, hasNew := g.hexPreview[gotTarget]; !hasNew {
		t.Fatalf("g.hexPreview not migrated")
	}
	if g.hexControls[oldPath] != nil || g.hexControls[gotTarget] == nil {
		t.Fatalf("g.hexControls not migrated")
	}
	if g.hexLists[oldPath] != nil || g.hexLists[gotTarget] != hexList {
		t.Fatalf("g.hexLists not migrated")
	}
	if data, err := os.ReadFile(gotTarget); err != nil || string(data) != "# Draft\n" {
		t.Fatalf("saved file content = %q, err=%v", string(data), err)
	}
}
