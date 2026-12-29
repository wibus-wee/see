package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/prreview"
)

func TestReviewStepFileAndMarkViewedNext(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(k, home)
	}
	root := gitRepo(t, map[string]string{
		"a.txt": "a1\n",
		"b.txt": "b1\n",
	})
	gitRun(t, root, "checkout", "-b", "feature")
	writeFile(t, root, "a.txt", "a2\n")
	writeFile(t, root, "b.txt", "b2\n")

	h := newHarness(t, root)
	h.readGit()
	h.a.openBranchDiff(h.a.focus, "main", "main", "")
	h.settle(func() bool {
		v := h.a.focus.diffs[h.a.focus.active]
		return v != nil && v.branch != nil && !v.branch.loading && len(v.branch.files) == 2
	})
	b := h.a.focus.diffs[h.a.focus.active].branch

	if !h.a.reviewStepFile(1) || b.selectedPath != "b.txt" {
		t.Fatalf("reviewStepFile(1) selectedPath = %q, want b.txt", b.selectedPath)
	}
	if !h.a.reviewStepFile(-1) || b.selectedPath != "a.txt" {
		t.Fatalf("reviewStepFile(-1) selectedPath = %q, want a.txt", b.selectedPath)
	}
	if !h.a.reviewMarkViewedAndNext() {
		t.Fatal("reviewMarkViewedAndNext returned false")
	}
	h.settle(func() bool { return h.a.reviewStateSaves == 0 })
	if !b.viewed["a.txt"] || b.selectedPath != "b.txt" {
		t.Fatalf("after markViewedNext: viewed=%v selected=%q", b.viewed["a.txt"], b.selectedPath)
	}
}

func TestReadOnlyReviewSingleKeysGuardedAgainstEditing(t *testing.T) {
	h := newHarness(t, "")
	g := h.a.focus
	prKey := diffTabPrefix + "pr-keys"
	files, err := reviewFiles("full", "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-old\n+new\n")
	if err != nil {
		t.Fatal(err)
	}
	pr := &pullRequestReview{
		key:    prKey,
		review: &prreview.Review{Number: 1, State: "OPEN", HeadSHA: "h1"},
		scopes: [2][]reviewFile{files, nil},
	}
	prTab := &gitDiffTab{name: "PR #1", review: pr}
	g.diffs = map[string]*gitDiffTab{prKey: prTab}
	g.addTab(prKey, len(g.order))
	h.a.activateIn(g, prKey)

	if !h.a.reviewIsReadOnlyTab(prTab) {
		t.Fatal("PR review tab should allow read-only single-key review shortcuts")
	}
	// Pressing 'c' opens draft composer on line 1.
	if !h.a.handleReadOnlyReviewKey(g, prTab, 0, ui.KeyC) {
		t.Fatal("expected 'c' shortcut to trigger comment composer")
	}
	if pr.anchor.Line != 1 {
		t.Fatalf("anchor line = %d, want 1", pr.anchor.Line)
	}
	// While draft composer is open, single-key shortcuts MUST be blocked.
	if h.a.handleReadOnlyReviewKey(g, prTab, 0, ui.KeyJ) {
		t.Fatal("single-key shortcut fired while draft input is open")
	}

	// Editable working-tree diff tab must NOT allow single-key review shortcuts.
	editableTab := &gitDiffTab{state: &editor.DiffState{Editable: true}}
	if h.a.reviewIsReadOnlyTab(editableTab) {
		t.Fatal("editable diff tab must never enable single-key review shortcuts")
	}

	// Read-only history/revision tabs allow single-key shortcuts.
	for _, ro := range []*gitDiffTab{
		{selectionHistory: &selectionHistoryView{}},
		{revision: &revisionView{}},
		{localHistory: &localHistoryView{}},
	} {
		if !h.a.reviewIsReadOnlyTab(ro) {
			t.Fatalf("expected read-only diff tab %+v to allow review shortcuts", ro)
		}
	}

	// Modals & active reply drafts block single-key shortcuts.
	pr.anchor = prreview.Draft{}
	pr.replyDrafts = map[string]string{"t1": "typing"}
	if !h.a.reviewTextInputActive(prTab) {
		t.Fatal("active reply draft must block single-key shortcuts")
	}
	pr.replyDrafts = nil
	h.a.jumpDate.open = true
	if !h.a.reviewTextInputActive(prTab) {
		t.Fatal("open jump-to-date modal must block single-key shortcuts")
	}
	h.a.jumpDate.open = false

	// Multi-line selection preserves StartLine and LEFT side on 'c'.
	pr.scopes[0][0].diff = &editor.DiffState{
		Old:           editor.NewBuffer("old1\nold2\n"),
		New:           editor.NewBuffer("new1\nnew2\n"),
		LineSelection: true,
	}
	pr.scopes[0][0].FilePatch = editor.FilePatch{
		OldName: "a.go", NewName: "a.go",
		Hunks: []editor.PatchHunk{{OldStart: 1, OldLines: 2, NewStart: 1, NewLines: 2, Lines: []string{"-old1", "-old2", "+new1", "+new2"}}},
	}
	pr.scopes[0][0].diff.SetSelectedLines(editor.DiffLineRange{Side: editor.DiffOld, Start: 0, End: 1}, true)
	if !h.a.reviewAddCommentAtActive() {
		t.Fatal("reviewAddCommentAtActive returned false")
	}
	if pr.anchor.Side != "LEFT" || pr.anchor.StartLine != 1 || pr.anchor.Line != 2 {
		t.Fatalf("multiline PR anchor = %+v, want LEFT 1..2", pr.anchor)
	}
}

func TestDiscardHunkAndSelectedLinesInEditableDiffIsUndoable(t *testing.T) {
	gap := strings.Repeat("ctx\n", 8)
	oldText := "first\n" + gap + "last\n"
	newText := "FIRST\n" + gap + "LAST\n"
	d := &editor.DiffState{
		Old:      editor.NewBuffer(oldText),
		New:      editor.NewBuffer(newText),
		Editable: true,
	}
	if len(d.Hunks()) != 2 {
		t.Fatalf("expected 2 hunks, got %d", len(d.Hunks()))
	}
	if !discardDiffHunk(d, 1) {
		t.Fatal("discardDiffHunk returned false")
	}
	if got := d.New.String(); !strings.Contains(got, "FIRST") || !strings.Contains(got, "last") || strings.Contains(got, "LAST") {
		t.Fatalf("unexpected text after hunk discard: %q", got)
	}
	if !d.New.Undo() {
		t.Fatal("discardDiffHunk must be undoable via Buffer.Undo")
	}
	if got := d.New.String(); !strings.Contains(got, "LAST") {
		t.Fatalf("Undo did not restore discarded hunk: %q", got)
	}

	// Discard only 1 selected added line.
	d2 := &editor.DiffState{
		Old:      editor.NewBuffer("keep\n"),
		New:      editor.NewBuffer("keep\nadd1\nadd2\n"),
		Editable: true,
	}
	part := gitDiffPart{selection: true, lines: editor.DiffLineRange{Side: editor.DiffNew, Start: 1, End: 1}}
	if !discardDiffPart(d2, part) {
		t.Fatal("discardDiffPart returned false for selected line")
	}
	if got := d2.New.String(); got != "keep\nadd2\n" {
		t.Fatalf("after discarding 1 selected line got %q, want %q", got, "keep\nadd2\n")
	}

	// Selecting a replacement line must restore the old line instead of leaving a hole.
	d3 := &editor.DiffState{
		Old:      editor.NewBuffer("keep\noldVal\n"),
		New:      editor.NewBuffer("keep\nnewVal\n"),
		Editable: true,
	}
	repPart := gitDiffPart{selection: true, lines: editor.DiffLineRange{Side: editor.DiffNew, Start: 1, End: 1}}
	if !discardDiffPart(d3, repPart) {
		t.Fatal("discardDiffPart returned false for replacement hunk")
	}
	if got := d3.New.String(); got != "keep\noldVal\n" {
		t.Fatalf("after discarding replacement line got %q, want %q", got, "keep\noldVal\n")
	}
}
