package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/config"
	"see/internal/search"
)

func TestSearchSpecUnifiedExcludesAcrossTreeQuickOpenAndFind(t *testing.T) {
	root := writeTree(t, map[string]string{
		".vscode/settings.json": `{
			"files.exclude": {
				"**/*.gen.go": true,
				"**/*.js": { "when": "$(basename).ts" }
			},
			"explorer.excludeGitIgnore": true
		}`,
		".gitignore":    "ignored_dir/\n",
		"main.go":       "package main // SPEC013_HIT\n",
		"gen.gen.go":    "package main // SPEC013_HIT\n",
		"widget.ts":     "export const v = 'SPEC013_HIT';\n",
		"widget.js":     "export const v = 'SPEC013_HIT';\n",
		"orphan.js":     "export const v = 'SPEC013_HIT';\n",
		"ignored_dir/x": "SPEC013_HIT\n",
	})
	h := newHarness(t, root)
	h.a.find.rg, h.a.find.rgErr = "", search.ErrNoRipgrep // test pure-Go unified walk too
	h.tt.Frame()

	// Explorer hiddenPath
	if h.a.hiddenPath(filepath.Join(root, "main.go")) {
		t.Fatal("main.go must be visible")
	}
	if !h.a.hiddenPath(filepath.Join(root, "gen.gen.go")) {
		t.Fatal("gen.gen.go must be hidden by files.exclude")
	}
	if !h.a.hiddenPath(filepath.Join(root, "widget.js")) {
		t.Fatal("widget.js must be hidden by sibling clause")
	}
	if h.a.hiddenPath(filepath.Join(root, "orphan.js")) {
		t.Fatal("orphan.js without orphan.ts must stay visible")
	}
	if !h.a.hiddenPath(filepath.Join(root, "ignored_dir/x")) {
		t.Fatal("ignored_dir/x must be hidden by explorer.excludeGitIgnore + .gitignore")
	}

	// Quick Open file listing
	h.a.openQuickPanel("")
	h.settle(func() bool { return !h.a.quick.listing && h.a.quick.files != nil })
	listed := strings.Join(h.a.quick.files, "|")
	for _, want := range []string{"main.go", "widget.ts", "orphan.js"} {
		if !strings.Contains(listed, want) {
			t.Fatalf("QuickOpen missing %s in %v", want, h.a.quick.files)
		}
	}
	for _, unwant := range []string{"gen.gen.go", "widget.js", "ignored_dir/x"} {
		if strings.Contains(listed, unwant) {
			t.Fatalf("QuickOpen unexpectedly included excluded %s in %v", unwant, h.a.quick.files)
		}
	}

	// Workspace Find
	h.a.find.opts = search.Options{Query: "SPEC013_HIT"}
	h.a.runFind()
	h.settle(func() bool { return !h.a.find.running && h.a.find.stats.Files == 3 })
	var gotPaths []string
	for _, f := range h.a.find.results {
		gotPaths = append(gotPaths, filepath.ToSlash(h.a.workspacePath(f.Path)))
	}
	got := strings.Join(gotPaths, "|")
	for _, want := range []string{"main.go", "widget.ts", "orphan.js"} {
		if !strings.Contains(got, want) {
			t.Fatalf("Find missing %s in %v", want, gotPaths)
		}
	}
	for _, unwant := range []string{"gen.gen.go", "widget.js", "ignored_dir/x"} {
		if strings.Contains(got, unwant) {
			t.Fatalf("Find unexpectedly included %s in %v", unwant, gotPaths)
		}
	}
}

func TestSearchSpecDesktopFallbackAndBacktrackCap(t *testing.T) {
	root := writeTree(t, map[string]string{
		"ok.txt":  "alpha foo_123 beta\n",
		"bad.txt": strings.Repeat("a", 28) + "!",
	})
	h := newHarness(t, root)
	h.a.find.rg, h.a.find.rgErr = "", search.ErrNoRipgrep
	h.tt.Frame()

	// Fallback works without ripgrep on desktop for normal queries
	h.a.find.opts = search.Options{Query: "foo_123"}
	h.a.runFind()
	h.settle(func() bool { return !h.a.find.running && h.a.find.stats.Matches == 1 })
	if h.a.find.err != nil {
		t.Fatalf("unexpected error on desktop RunWalk fallback: %v", h.a.find.err)
	}
	if h.a.find.walkFallbackNote == "" {
		t.Fatal("expected non-blocking fallback note when ripgrep is absent")
	}

	// ReDoS pattern using backtracking feature triggers explicit cap report without hanging
	h.a.find.opts = search.Options{Query: "(?=(a+)+b)\\1", Regexp: true}
	h.a.runFind()
	h.settle(func() bool { return !h.a.find.running })
	if h.a.find.stats.BacktrackCappedFiles == 0 {
		t.Fatalf("expected BacktrackCappedFiles > 0, got %+v", h.a.find.stats)
	}
	h.a.sidebarOff.Set(false)
	h.a.navigator.Set(navFind)
	h.tt.Frame()
	if !h.tt.HasText("backtrack limit") {
		t.Fatalf("summary did not surface backtrack cap warning: %v", h.tt.Texts())
	}
}

func TestSearchSpecDirtyBufferOverlayRegexReplaceAndTOCTOU(t *testing.T) {
	root := writeTree(t, map[string]string{
		"dirty.txt":   "item: 10\n",
		"disk.txt":    "alpha: 22\n",
		"stale.txt":   "beta: 33\n",
		"literal.txt": "lit_token\n",
		"secret.txt":  "SECRET_KEEP\n",
		"sub/x.txt":   "delta: 55\n",
	})
	_ = os.Symlink(filepath.Join(root, "secret.txt"), filepath.Join(root, "link.txt"))
	h := newHarness(t, root)
	h.a.find.rg, h.a.find.rgErr = "", search.ErrNoRipgrep
	h.tt.Frame()

	// Modify dirty.txt in buffer without saving
	d := h.open("dirty.txt")
	if d == nil || d.buf == nil {
		t.Fatal("failed to open dirty.txt")
	}
	pos := d.buf.Len()
	d.buf.Edit(editor.Edit{Start: pos, End: pos, Text: "unsaved_row: 99\n"})
	if !d.buf.Modified() {
		t.Fatal("expected modified buffer")
	}

	// Global search overlays unsaved buffer changes
	h.a.find.opts = search.Options{Query: "([a-z_]+): (\\d+)", Regexp: true}
	h.a.runFind()
	h.settle(func() bool { return !h.a.find.running && h.a.find.stats.Matches >= 5 })
	df := h.a.findFile(filepath.Join(root, "dirty.txt"))
	if df == nil || !df.FromUnsaved || len(df.Matches) != 2 {
		t.Fatalf("expected dirty overlay matches with FromUnsaved=true, got %+v", df)
	}

	// Verify capture-group preview expansion ($2=$1)
	h.a.find.showReplace = true
	h.a.find.replacement = "$2=$1"
	h.a.find.replace.Set(true)
	h.a.find.replaceText.Set("$2=$1")
	h.a.sidebarOff.Set(false)
	h.a.navigator.Set(navFind)
	h.tt.Frame()
	if !h.tt.HasText("22=alpha") {
		t.Fatalf("expected expanded capture preview '22=alpha', texts=%v", h.tt.Texts())
	}

	// Mutate stale.txt externally before Replace All to test TOCTOU protection
	if err := os.WriteFile(filepath.Join(root, "stale.txt"), []byte("changed on disk\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.a.find.confirm = true
	h.a.replaceFind(nil)
	h.settle(func() bool { return !h.a.find.replacing && !h.a.find.running })

	gotDisk, _ := os.ReadFile(filepath.Join(root, "disk.txt"))
	if string(gotDisk) != "22=alpha\n" {
		t.Fatalf("expected regex capture replace '22=alpha\\n', got %q", gotDisk)
	}
	gotStale, _ := os.ReadFile(filepath.Join(root, "stale.txt"))
	if string(gotStale) != "changed on disk\n" {
		t.Fatalf("stale file was overwritten despite external modification: %q", gotStale)
	}

	// Literal mode keeps "$1" verbatim
	h.a.find.opts = search.Options{Query: "lit_token", Regexp: false}
	h.a.find.showReplace = true
	h.a.find.replacement = "$1"
	h.a.find.replaceText.Set("$1")
	h.a.runFind()
	h.settle(func() bool { return !h.a.find.running && h.a.find.stats.Matches == 1 })
	h.a.find.confirm = true
	h.a.replaceFind(nil)
	h.settle(func() bool { return !h.a.find.replacing && !h.a.find.running })
	gotLit, _ := os.ReadFile(filepath.Join(root, "literal.txt"))
	if string(gotLit) != "$1\n" {
		t.Fatalf("expected literal replacement '$1\\n', got %q", gotLit)
	}

	// Confined writeSearchEdits symlink rejection
	linkPath := filepath.Join(root, "link.txt")
	err := h.a.writeSearchEdits(linkPath, []lineEdit{{first: 0, old: []string{"SECRET_KEEP"}, new: []string{"pwned"}}})
	if err == nil {
		t.Fatal("expected symlink rejection from writeSearchEdits")
	}
	gotSecret, _ := os.ReadFile(filepath.Join(root, "secret.txt"))
	if string(gotSecret) != "SECRET_KEEP\n" {
		t.Fatalf("symlink target mutated: %q", gotSecret)
	}
}

func TestSearchSpecCompactTreeFoldPreservationAndSavedReplacement(t *testing.T) {
	root := writeTree(t, map[string]string{
		"pkg/alpha/deep/one.go": "hit one\n",
		"pkg/alpha/deep/two.go": "hit two\n",
		"pkg/beta/three.go":     "hit three\n",
	})
	h := newHarness(t, root)
	cfgPath := filepath.Join(t.TempDir(), "cfg.json")
	h.a.cfg.SetPath(cfgPath)
	h.a.sidebarOff.Set(false)
	h.a.navigator.Set(navFind)
	h.tt.Frame()

	// Switch to compact directory tree and manually collapse pkg/alpha/deep
	h.a.find.compactTree.Set(true)
	h.a.addFindResults([]search.File{{
		Path:    filepath.Join(root, "pkg/alpha/deep/one.go"),
		Matches: []search.Match{{Line: 0, Col: 0, End: 3, Preview: "hit one", PreStart: 0, PreEnd: 3}},
	}})
	h.a.find.ran = search.Options{Query: "hit"}
	h.tt.Frame()

	dirKey := findKey{path: "pkg", match: -2, dir: true}
	h.a.find.toggleFindKey(dirKey)
	if h.a.find.expanded.Has(dirKey) {
		t.Fatal("expected pkg dir to be collapsed after manual toggle")
	}

	// Stream another file under pkg/alpha/deep while folded — dir must STAY folded!
	h.a.addFindResults([]search.File{{
		Path:    filepath.Join(root, "pkg/alpha/deep/two.go"),
		Matches: []search.Match{{Line: 0, Col: 0, End: 3, Preview: "hit two", PreStart: 0, PreEnd: 3}},
	}})
	h.tt.Frame()
	if h.a.find.expanded.Has(dirKey) {
		t.Fatal("manual directory fold was lost when streaming matches arrived")
	}
	tree := h.a.ensureCompactFindTree()
	if n := tree.nodes[dirKey]; n == nil || n.totalMatches != 2 {
		t.Fatalf("expected compacted node match count 2, got %+v", n)
	}

	// Saved query with non-empty Replacement persists and activates Replace UI on replay
	h.a.find.opts = search.Options{Query: "hit", Regexp: false}
	h.a.find.showReplace = true
	h.a.find.replacement = "bar"
	wsID := h.a.workspaceID
	h.a.setSavedFindQuery(h.a.find.currentQuery(), true)
	h.a.closeWorkspace()
	reloaded := config.Load(cfgPath)
	saved := reloaded.SavedFindQueries[wsID]
	if len(saved) != 1 || saved[0].Replacement != "bar" {
		t.Fatalf("expected saved Replacement='bar', got %+v", saved)
	}
	h.a.find.showReplace = false
	h.a.find.replacement = ""
	h.a.rerunSavedFindQuery(saved[0])
	if !h.a.find.showReplace || h.a.find.replacement != "bar" {
		t.Fatalf("rerunSavedFindQuery did not restore replacement state: show=%v repl=%q", h.a.find.showReplace, h.a.find.replacement)
	}
}

type syntheticMillionsSource struct {
	lines int
}

func (s syntheticMillionsSource) LineCount() int  { return s.lines }
func (s syntheticMillionsSource) Version() uint64 { return 1 }
func (s syntheticMillionsSource) Line(i int) string {
	return fmt.Sprintf("line %d target x target", i)
}

func TestSearchSpecTimeSlicedBoundedWindowInFileFind(t *testing.T) {
	// 1,000,000 lines * 2 matches/line = 2,000,000 matches!
	src := syntheticMillionsSource{lines: 1_000_000}
	finder, err := NewInFileFinder(src, search.Options{Query: "target", CaseSensitive: true})
	if err != nil {
		t.Fatal(err)
	}

	// A fake clock charges 1ms per line, so the 4ms initial slice must stop
	// after a few lines instead of racing the wall clock on a loaded runner.
	var clock time.Time
	finder.now = func() time.Time {
		clock = clock.Add(time.Millisecond)
		return clock
	}
	added, done := finder.Step(InFileInitialBudget)
	if added == 0 {
		t.Fatal("expected initial slice to produce matches")
	}
	if done {
		t.Fatal("expected 1,000,000-line file not to finish in a 4ms initial slice")
	}
	if added > 100 {
		t.Fatalf("initial slice produced %d matches past its 4ms budget", added)
	}
	if len(finder.Window()) > InFileMaxWindowMatches {
		t.Fatalf("window exceeded hard cap %d: %d", InFileMaxWindowMatches, len(finder.Window()))
	}

	// Complete indexing under sparse checkpoints; resident window MUST stay bounded.
	// A frozen clock lets the scan run to completion without a wall-clock cutoff.
	frozen := clock
	finder.now = func() time.Time { return frozen }
	finder.ScanToCompletion(15 * time.Second)
	if !finder.Done() {
		t.Fatal("expected ScanToCompletion to finish")
	}
	if finder.TotalFound() != 2_000_000 {
		t.Fatalf("expected 2,000,000 matches, got %d", finder.TotalFound())
	}
	if len(finder.Window()) > InFileMaxWindowMatches {
		t.Fatalf("resident window grew past cap %d: %d", InFileMaxWindowMatches, len(finder.Window()))
	}
	if len(finder.Checkpoints()) == 0 {
		t.Fatal("expected sparse refill checkpoints to be recorded")
	}

	// Refill window by jumping deep into match #1,900,000 (on line 950,000) via checkpoint
	m, ok := finder.JumpTo(1_900_000)
	if !ok || m.GlobalIndex != 1_900_000 || m.Match.Line != 950_000 {
		t.Fatalf("JumpTo(1900000) failed: ok=%v m=%+v", ok, m)
	}
	if len(finder.Window()) > InFileMaxWindowMatches {
		t.Fatalf("refilled window exceeded hard cap %d: %d", InFileMaxWindowMatches, len(finder.Window()))
	}

	// SnapshotLineSource smoke check (no full snap.String())
	var b editor.Buffer
	b.Edit(editor.Edit{Start: 0, End: 0, Text: "one\ntwo\nthree\n"})
	snapFinder, err := NewInFileFinder(SnapshotLineSource{Snap: b.Snapshot()}, search.Options{Query: "two"})
	if err != nil {
		t.Fatal(err)
	}
	snapFinder.ScanToCompletion(time.Second)
	if snapFinder.TotalFound() != 1 || snapFinder.Window()[0].Match.Line != 1 {
		t.Fatalf("snapshot line source mismatch: total=%d win=%+v", snapFinder.TotalFound(), snapFinder.Window())
	}
}
