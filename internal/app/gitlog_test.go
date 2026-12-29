package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"see/internal/git"
	"see/locales"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// The Git log opens as a tab of its own, once: the commits in rows over
// the one chosen, the newest at first, whose files show as diffs one
// after another; the filter narrows the rows, and a click chooses another.
func TestGitLogShowsCommitsAndTheirDiffs(t *testing.T) {
	h := newHarness(t, historyRepo(t))
	h.readGit()
	h.a.openGitLog()
	h.a.openGitLog()
	if n := len(h.a.focus.order); n != 1 || h.a.focus.active != gitLogTab {
		t.Fatalf("tabs %q, active %q", h.a.focus.order, h.a.focus.active)
	}
	v := h.a.focus.diffs[gitLogTab].log
	h.settle(func() bool { return !h.a.git.history.loading }) // the next frame chooses the newest commit
	h.settle(func() bool { return v.detail != nil && !v.detail.loading })
	for _, s := range []string{"Git Log", "Merge side", "Add B on the side", "Add A", "first", "See"} {
		if !h.tt.HasText(s) {
			t.Fatalf("the log shows no %q: %q", s, h.tt.Texts())
		}
	}
	if v.selected != h.a.git.history.commits[0].Hash {
		t.Fatalf("chose %q, not the newest commit", v.selected)
	}

	v.query.Set("side")
	h.tt.Frame()
	if h.tt.HasText("first") || !h.tt.HasText("Add B on the side") {
		t.Fatalf("filtered on %q: %q", v.query.Peek(), h.tt.Texts())
	}

	if err := h.tt.Click("Add B on the side"); err != nil {
		t.Fatal(err)
	}
	h.settle(func() bool {
		return v.detail != nil && v.detail.commit.Hash != h.a.git.history.commits[0].Hash && !v.detail.loading
	})
	d := v.detail
	if len(d.files) != 1 || d.files[0].path != "b.go" || d.files[0].diff == nil {
		t.Fatalf("files %+v, err %q", d.files, d.err)
	}
	if !d.files[0].diff.FitContent {
		t.Fatal("small embedded diff no longer fits its content")
	}
	if !h.tt.HasText("b.go") || !h.tt.HasText("1 file changed") {
		t.Fatalf("the commit shows %q", h.tt.Texts())
	}

	// It is not a file to read again in the next session.
	if spec := diffTabSpec(h.a.focus.diffs[gitLogTab]); spec != nil {
		t.Fatalf("kept %+v", spec)
	}
}

func TestGitLogLargeCommitDiffUsesBoundedViewport(t *testing.T) {
	root := gitRepo(t, map[string]string{"big.txt": "small\n"})
	var text strings.Builder
	for i := 0; i < largeDiffMaxLines+1; i++ {
		text.WriteString("line\n")
	}
	writeFile(t, root, "big.txt", text.String())
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-qm", "large")

	h := newHarness(t, root)
	h.a.cfg.SoftWrap = true
	h.readGit()
	h.a.openGitLog()
	h.settle(func() bool { return !h.a.git.history.loading })
	v := h.a.focus.diffs[gitLogTab].log
	h.settle(func() bool { return v.detail != nil && !v.detail.loading })
	if len(v.detail.files) != 1 || v.detail.files[0].diff == nil {
		t.Fatalf("files %+v, err %q", v.detail.files, v.detail.err)
	}
	d := v.detail.files[0].diff
	if d.FitContent || d.Inline != editor.DiffInlineNone || d.Wrap {
		t.Fatalf("large embedded diff FitContent=%v Inline=%v Wrap=%v", d.FitContent, d.Inline, d.Wrap)
	}
}

func TestLogMatches(t *testing.T) {
	cm := git.Commit{Hash: "abcdef0123", Short: "abcdef0", Subject: "Fix the Tree", Author: "Ada Lovelace",
		Email: "ada@example.com", Refs: []string{"HEAD", "main", "v1.0"}, Date: time.Now(),
		CoAuthors: []git.Person{{Name: "Grace Hopper", Email: "grace@example.com"}}}
	for q, want := range map[string]bool{
		"":           true,
		"tree":       true,
		"ADA":        true,
		"abcdef":     true,
		"v1.0":       true,
		"grace":      true,
		"fix tree":   true, // every word, anywhere
		"fix branch": false,
		"0123":       false, // a hash from its start only
	} {
		if got := logMatches(cm, q); got != want {
			t.Errorf("logMatches(%q) = %v", q, got)
		}
	}
}

// The bar between the commits and the one chosen drags to share the
// height, and the session keeps where it was left.
func TestGitLogSplitDrags(t *testing.T) {
	h := newHarness(t, historyRepo(t))
	h.readGit()
	h.a.openGitLog()
	h.settle(func() bool { return !h.a.git.history.loading })
	if h.a.git.logSplit != 40 {
		t.Fatalf("split %v at first", h.a.git.logSplit)
	}
	list, ok := h.tt.Find("Commits")
	if !ok {
		t.Fatalf("no list of commits: %q", h.tt.Texts())
	}
	x, y := list.X+list.W/2, list.Y+list.H+1
	h.tt.Press(ui.Point{X: x, Y: y}, 0)
	h.tt.MoveTo(ui.Point{X: x, Y: y + 120})
	h.tt.Release(ui.Point{X: x, Y: y + 120})
	h.tt.Frame()
	if h.a.git.logSplit <= 45 {
		t.Fatalf("split %v after dragging the bar down", h.a.git.logSplit)
	}
	h.a.captureSession()
	if got := h.a.cfg.Workspaces[h.a.root].GitLogSplit; got != h.a.git.logSplit {
		t.Fatalf("session keeps %v, not %v", got, h.a.git.logSplit)
	}
}

// Choosing a commit in a scrolled log keeps the rows where they are: the
// row chosen and the chosen commit's detail follow without jumping to the
// top of the history.
func TestGitLogClickKeepsScrollPosition(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.go": "package a\n"})
	for i := 0; i < 30; i++ {
		gitRun(t, root, "commit", "--allow-empty", "-qm", fmt.Sprintf("Commit %02d", i))
	}
	h := newHarness(t, root)
	h.a.sidebarOff.Set(true)
	h.readGit()
	h.a.openGitLog()
	h.settle(func() bool { return !h.a.git.history.loading })
	v := h.a.focus.diffs[gitLogTab].log
	h.settle(func() bool { return v.detail != nil && !v.detail.loading })
	h.tt.Frame()
	h.tt.Frame()
	table, ok := h.tt.Find("Commit table")
	if !ok {
		t.Fatalf("missing commit table: %q", h.tt.Texts())
	}
	h.tt.Scroll(ui.Point{X: table.X + 200, Y: table.Y + 100}, 0, 300)
	h.tt.Frame()
	before := v.scroll.Y()
	if before <= 0 {
		t.Fatalf("commit table did not scroll: %v", before)
	}
	if err := h.tt.Click("Commit 15"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.tt.Frame()
	if v.scroll.Y() != before {
		t.Fatalf("choosing a commit moved the table from %v to %v", before, v.scroll.Y())
	}
	if v.detail == nil || v.detail.commit.Subject != "Commit 15" {
		t.Fatalf("chosen commit detail = %+v", v.detail)
	}
}

// The log's all-branches toggle redraws its own header and toolbar at
// once, rather than when the walk it starts answers.
func TestGitLogAllBranchesToggleRefreshesImmediately(t *testing.T) {
	h := newHarness(t, historyRepo(t))
	h.a.sidebarOff.Set(true)
	h.readGit()
	h.a.openGitLog()
	h.settle(func() bool { return !h.a.git.history.loading })
	v := h.a.focus.diffs[gitLogTab].log
	h.settle(func() bool { return v.detail != nil && !v.detail.loading })
	h.tt.Frame()

	b, ok := h.tt.AccessByRole(ui.RoleToggleButton, locales.MsgAllBranches())
	if !ok {
		t.Fatalf("log has no all-branches toggle: %v", h.tt.AccessAll())
	}
	if b.Checked || b.Description != locales.MsgShowEveryBranch() {
		t.Fatalf("initial toggle checked=%v tooltip=%q", b.Checked, b.Description)
	}
	progress := loadingProgressCount(h.tt)

	if err := h.tt.Click(locales.MsgAllBranches()); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	b, ok = h.tt.AccessByRole(ui.RoleToggleButton, locales.MsgAllBranches())
	if !ok || !b.Checked {
		t.Fatalf("toggle did not turn on at once: ok=%v checked=%v", ok, b.Checked)
	}
	wantTip := fmt.Sprintf(locales.MsgShowOnlySAndUpstream(), h.a.git.branch)
	if b.Description != wantTip {
		t.Fatalf("tooltip = %q, want %q", b.Description, wantTip)
	}
	if got := loadingProgressCount(h.tt); got <= progress {
		t.Fatalf("the walk raised no spinner: progress %d, want more than %d", got, progress)
	}

	h.settle(func() bool { return !h.a.git.history.loading })
	if !h.tt.HasText("Add B on the side") {
		t.Fatalf("every branch's log lacks the side commit: %q", h.tt.Texts())
	}
}

func TestGitLogMultiCommitSelectionAndBranchSwapCommitStep(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "base\n"})
	gitRun(t, root, "checkout", "-b", "feature")
	writeFile(t, root, "f1.txt", "one\n")
	gitRun(t, root, "add", "f1.txt")
	gitRun(t, root, "commit", "-qm", "commit one")
	writeFile(t, root, "f2.txt", "two\n")
	gitRun(t, root, "add", "f2.txt")
	gitRun(t, root, "commit", "-qm", "commit two")

	h := newHarness(t, root)
	h.readGit()
	h.a.openGitLog()
	h.settle(func() bool { return !h.a.git.history.loading && len(h.a.git.history.commits) >= 3 })
	lv := h.a.focus.diffs[gitLogTab].log
	cNewest, cOlder := h.a.git.history.commits[0], h.a.git.history.commits[1]

	h.a.chooseLogCommitWithMods(lv, cNewest, 0)
	h.a.chooseLogCommitWithMods(lv, cOlder, ui.Cmd)
	h.settle(func() bool { return lv.detail != nil && !lv.detail.loading && lv.detail.filesLoaded })
	if len(lv.selectedHashes) != 2 || len(lv.detail.files) != 1 || lv.detail.files[0].path != "f2.txt" {
		t.Fatalf("multi-commit detail = hashes:%v files:%+v", lv.selectedHashes, lv.detail.files)
	}

	// Branch Diff Commit-by-Commit stepping + Swap Sides.
	h.a.openBranchDiff(h.a.focus, "main", "main", "")
	h.settle(func() bool {
		v := h.a.focus.diffs[h.a.focus.active]
		return v != nil && v.branch != nil && !v.branch.loading && len(v.branch.commits) == 2
	})
	bv := h.a.focus.diffs[h.a.focus.active].branch
	h.a.selectBranchCommit(bv, 1)
	h.settle(func() bool { return !bv.loading && len(bv.files) == 1 })
	if bv.files[0].Path != "f2.txt" {
		t.Fatalf("commit 1 file = %q, want f2.txt", bv.files[0].Path)
	}
	h.a.toggleBranchDiffSwap(bv)
	h.settle(func() bool { return !bv.loading })
	if !bv.swapped {
		t.Fatal("expected swapped branch diff")
	}

	// Shift+Click respects active log filter.
	lv.query.Set("commit")
	h.a.chooseLogCommitWithMods(lv, cNewest, 0)
	h.a.chooseLogCommitWithMods(lv, cOlder, ui.Shift)
	if len(lv.selectedHashes) != 2 {
		t.Fatalf("filtered Shift+Click selectedHashes = %v, want 2 filtered commits", lv.selectedHashes)
	}

	// commitFilesFromPatches merges hunks when multiple patches touch the same file.
	merged := h.a.commitFilesFromPatches(
		[]git.FileStat{{Path: "x.go", Added: 2, Deleted: 0}},
		[]editor.FilePatch{
			{NewName: "x.go", Hunks: []editor.PatchHunk{{OldStart: 1, NewStart: 1, Lines: []string{"+a"}}}},
			{NewName: "x.go", Hunks: []editor.PatchHunk{{OldStart: 10, NewStart: 11, Lines: []string{"+b"}}}},
		},
	)
	if len(merged) != 1 || len(merged[0].patch.Hunks) != 2 {
		t.Fatalf("merged commitFile hunks = %+v, want 2", merged)
	}

	// commitSourceTarget respects selectedPath.
	cv := &commitView{
		selectedPath: "b.go",
		files:        []commitFile{{path: "a.go"}, {path: "b.go"}},
	}
	if _, rel, _, ok := h.a.commitSourceTarget(root, cv); !ok || rel != "b.go" {
		t.Fatalf("commitSourceTarget = (%q, %v), want b.go", rel, ok)
	}
}
