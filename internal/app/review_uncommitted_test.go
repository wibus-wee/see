package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
	"see/internal/reviewstate"
)

func TestUncommittedReviewOpensCombinedAndSwitchesSingleFile(t *testing.T) {
	root := gitRepo(t, map[string]string{
		"a.txt": "a1\n",
		"b.txt": "b1\n",
	})
	writeFile(t, root, "a.txt", "a2\n")
	gitRun(t, root, "add", "a.txt")
	writeFile(t, root, "b.txt", "b2\n")
	writeFile(t, root, "c.txt", "c1\n")

	h := newHarness(t, root)
	h.readGit()
	h.a.openUncommittedReview(h.a.focus, "")
	h.settle(func() bool {
		v := h.a.focus.diffs[h.a.focus.active]
		return v != nil && v.uncommitted != nil && !v.uncommitted.loading && len(v.uncommitted.files) == 3
	})

	v := h.a.focus.diffs[h.a.focus.active].uncommitted
	if v.singleFile {
		t.Fatal("uncommitted review should default to All-in-One mode")
	}
	if len(v.files) != 3 {
		t.Fatalf("got %d files, want 3", len(v.files))
	}

	v.setSingleFile(true)
	if !v.singleFile {
		t.Fatal("expected singleFile mode to be active")
	}
	if v.selectedKey == "" {
		t.Fatal("expected singleFile mode to pick an initial file")
	}

	h.a.openUncommittedReview(h.a.focus, "b.txt")
	if v.selectedPath != "b.txt" {
		t.Fatalf("selectedPath = %q, want b.txt", v.selectedPath)
	}
	if len(h.a.focus.order) != 1 {
		t.Fatalf("expected single workbench tab, got %d tabs", len(h.a.focus.order))
	}
}

func TestUncommittedReviewSidebarClickTargetsWorkbench(t *testing.T) {
	root := gitRepo(t, map[string]string{
		"a.txt": "a1\n",
		"b.txt": "b1\n",
	})
	writeFile(t, root, "a.txt", "a2\n")
	writeFile(t, root, "b.txt", "b2\n")

	h := newHarness(t, root)
	h.readGit()
	h.a.openUncommittedReview(h.a.focus, "")
	h.settle(func() bool {
		v := h.a.focus.diffs[h.a.focus.active]
		return v != nil && v.uncommitted != nil && !v.uncommitted.loading && len(v.uncommitted.files) == 2
	})

	tabsBefore := len(h.a.focus.order)
	var bChange = h.a.git.changes[0]
	for _, ch := range h.a.git.changes {
		if ch.Path == "b.txt" {
			bChange = ch
			break
		}
	}
	h.a.selectGitChangeFromSidebar(root, bChange, false, nil)
	if len(h.a.focus.order) != tabsBefore {
		t.Fatalf("sidebar click opened extra tab: got %d, want %d", len(h.a.focus.order), tabsBefore)
	}
	v := h.a.focus.diffs[h.a.focus.active].uncommitted
	if v.selectedPath != "b.txt" {
		t.Fatalf("selectedPath = %q, want b.txt", v.selectedPath)
	}
}

func TestBranchDiffSwitchesAllInOneAndSingleFile(t *testing.T) {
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
		return v != nil && v.branch != nil && !v.branch.loading && len(v.branch.files) == 2 &&
			(h.a.git.branchPanel == nil || !h.a.git.branchPanel.loading)
	})
	v := h.a.focus.diffs[h.a.focus.active].branch
	if v.singleFile {
		t.Fatal("branch diff should default to All-in-One mode")
	}
	v.setSingleFile(true)
	if !v.singleFile || v.selectedPath == "" {
		t.Fatalf("singleFile=%v selectedPath=%q", v.singleFile, v.selectedPath)
	}
}

func TestEditableWorkingTreeDiffSharesLiveBufferAndSaves(t *testing.T) {
	root := gitRepo(t, map[string]string{
		"a.go": "package p\n\nfunc a() int { return 1 }\n",
	})
	writeFile(t, root, "a.go", "package p\n\nfunc a() int { return 2 }\n")

	h := newHarness(t, root)
	abs := filepath.Join(root, "a.go")
	h.a.openFile(abs, nil)
	h.settle(func() bool { return h.a.docs[abs] != nil && h.a.docs[abs].buf != nil })
	d := h.a.docs[abs]

	h.readGit()
	h.a.showGitDiff(h.a.git.changes[0], false)
	h.settle(func() bool {
		v := h.a.focus.diffs[h.a.focus.active]
		return v != nil && v.state != nil && !v.pending
	})
	v := h.a.focus.diffs[h.a.focus.active]
	if !v.state.Editable {
		t.Fatal("working-tree unstaged diff should be Editable")
	}
	if v.state.New != d.buf {
		t.Fatal("working-tree diff New buffer should be shared with live open doc buffer")
	}

	// Edit via the diff's New buffer and save via saveActive from the diff tab.
	v.state.New.Set("package p\n\nfunc a() int { return 42 }\n")
	if !strings.Contains(d.buf.String(), "return 42") {
		t.Fatal("live open doc buffer did not reflect diff edit")
	}
	h.a.saveActive()
	raw, err := os.ReadFile(abs)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "return 42") {
		t.Fatalf("disk content after saveActive = %q, want return 42", string(raw))
	}

	// Stage the file and verify staged diff stays strictly read-only.
	gitRun(t, root, "add", "a.go")
	h.readGit()
	h.a.showGitDiff(h.a.git.changes[0], true)
	h.settle(func() bool {
		st := h.a.focus.diffs[h.a.focus.active]
		return st != nil && st.staged && st.state != nil && !st.pending
	})
	stagedTab := h.a.focus.diffs[h.a.focus.active]
	if stagedTab.state.Editable {
		t.Fatal("staged diff must remain read-only")
	}
}

func TestBranchDiffViewedPersistsSyncsSidebarAndInvalidatesOnChange(t *testing.T) {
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
		return v != nil && v.branch != nil && !v.branch.loading && len(v.branch.files) == 2 &&
			(h.a.git.branchPanel == nil || !h.a.git.branchPanel.loading)
	})
	v := h.a.focus.diffs[h.a.focus.active].branch

	h.a.setBranchFileViewed(v, "a.txt", true, true)
	h.settle(func() bool { return h.a.reviewStateSaves == 0 })
	viewed, total := v.viewedCount()
	if viewed != 1 || total != 2 {
		t.Fatalf("viewedCount = %d/%d, want 1/2", viewed, total)
	}
	if v.selectedPath != "b.txt" {
		t.Fatalf("advance after viewed selectedPath = %q, want b.txt", v.selectedPath)
	}
	if h.a.git.branchPanel == nil || !h.a.git.branchPanel.viewed["a.txt"] {
		t.Fatal("branchPanel sidebar did not sync viewed state for a.txt")
	}

	// Reload in a fresh branchDiffView: a.txt should remain viewed via persisted fingerprint.
	v2 := &branchDiffView{baseRef: "main", baseName: "main", shown: branchDiffFilesAtOnce, collapsed: map[string]bool{}, viewed: map[string]bool{}}
	h.a.loadBranchDiff(v2, true)
	h.settle(func() bool { return !v2.loading && v2.result != nil })
	if !v2.viewed["a.txt"] {
		t.Fatal("persisted viewed state for a.txt was not restored")
	}

	// Modify a.txt again: fingerprint changes so viewed state must invalidate.
	writeFile(t, root, "a.txt", "a3-modified\n")
	h.a.loadBranchDiff(v2, true)
	h.settle(func() bool { return !v2.loading && len(v2.files) == 2 })
	if v2.viewed["a.txt"] {
		t.Fatal("viewed state for a.txt should invalidate after patch changed")
	}
}

func TestEditableDiffPreservesCRLFGuardsDirtyAndRejectsUnsafePatches(t *testing.T) {
	root := gitRepo(t, map[string]string{
		"crlf.txt": "line1\r\nline2\r\n",
		"gone.txt": "will delete\n",
	})
	writeFile(t, root, "crlf.txt", "line1\r\nline2-edited\r\n")
	if err := os.Remove(filepath.Join(root, "gone.txt")); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, root)
	h.readGit()

	var crlfCh, goneCh git.Change
	for _, ch := range h.a.git.changes {
		switch ch.Path {
		case "crlf.txt":
			crlfCh = ch
		case "gone.txt":
			goneCh = ch
		}
	}

	// Unopened CRLF file auto-loads its real backing *doc and preserves CRLF on save.
	h.a.showGitDiff(crlfCh, false)
	h.settle(func() bool {
		v := h.a.focus.diffs[h.a.focus.active]
		return v != nil && v.state != nil && v.state.Editable
	})
	v := h.a.focus.diffs[h.a.focus.active]
	v.state.New.Set("line1\r\nline2-saved\r\n")
	if len(h.a.dirtyDocs()) == 0 {
		t.Fatal("dirty editable diff must be reported by dirtyDocs()")
	}
	// Background git refresh must NOT clobber unsaved edits in an editable diff.
	h.a.refreshGitWorkingDiffs(root, h.a.git.changes)
	h.tt.Frame()
	if !strings.Contains(v.state.New.String(), "line2-saved") {
		t.Fatalf("refreshGitWorkingDiffs clobbered unsaved diff edits: %q", v.state.New.String())
	}
	h.a.saveActive()
	raw, err := os.ReadFile(filepath.Join(root, "crlf.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "line1\r\nline2-saved\r\n" {
		t.Fatalf("CRLF was not preserved on save: %q", string(raw))
	}

	// Deleted file diff must stay strictly read-only.
	h.a.showGitDiff(goneCh, false)
	h.settle(func() bool {
		dv := h.a.focus.diffs[h.a.focus.active]
		return dv != nil && dv.name == "gone.txt" && dv.state != nil && !dv.pending
	})
	if h.a.focus.diffs[h.a.focus.active].state.Editable {
		t.Fatal("deleted file diff must not be Editable")
	}

	// Symlink mode 120000 and partial patch must fail patchEditable.
	if patchEditable(editor.FilePatch{NewName: "link", NewMode: "120000", Hunks: []editor.PatchHunk{{OldStart: 1, NewStart: 1, Lines: []string{"+target"}}}}) {
		t.Fatal("symlink patch must not be editable")
	}
	if patchEditable(editor.FilePatch{NewName: "partial.go", NewMode: "100644", Hunks: []editor.PatchHunk{{OldStart: 10, NewStart: 10, Lines: []string{"+x"}}}}) {
		t.Fatal("partial hunk patch must not be editable")
	}
}

func TestUncommittedReviewUnviewedPaginationNoteIsolationAndCorruptStateGuard(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(k, home)
	}
	root := gitRepo(t, map[string]string{
		"a.txt": "a1\n",
		"b.txt": "b1\n",
		"c.txt": "c1\n",
	})
	writeFile(t, root, "a.txt", "a2\n")
	gitRun(t, root, "add", "a.txt")
	writeFile(t, root, "a.txt", "a3\n") // both staged and unstaged
	writeFile(t, root, "b.txt", "b2\n")
	writeFile(t, root, "c.txt", "c2\n")

	h := newHarness(t, root)
	h.readGit()
	h.a.openUncommittedReview(h.a.focus, "")
	h.settle(func() bool {
		v := h.a.focus.diffs[h.a.focus.active]
		return v != nil && v.uncommitted != nil && !v.uncommitted.loading && len(v.uncommitted.files) == 4
	})
	u := h.a.focus.diffs[h.a.focus.active].uncommitted
	u.shown = 1
	u.unviewedOnly = true
	h.a.setUncommittedFileViewed(u, u.files[0].key, true, false)
	h.settle(func() bool { return h.a.reviewStateSaves == 0 })
	if vis := u.visibleIndices(); len(vis) != 3 {
		t.Fatalf("visibleIndices = %v, want 3 unviewed", vis)
	}

	// Notes on staged vs unstaged sections of a.txt must not duplicate across sections.
	u.state.Notes = []reviewstate.LocalNote{
		{ID: "n1", Path: "a.txt", Section: "staged", Side: "RIGHT", StartLine: 1, EndLine: 1, Body: "staged note"},
		{ID: "n2", Path: "a.txt", Section: "unstaged", Side: "RIGHT", StartLine: 1, EndLine: 1, Body: "unstaged note"},
	}
	var stagedFile, unstagedFile uncommittedReviewFile
	for _, f := range u.files {
		if f.change.Path == "a.txt" && f.staged {
			stagedFile = f
		}
		if f.change.Path == "a.txt" && !f.staged {
			unstagedFile = f
		}
	}
	h.a.attachLocalNotesToDiff(root, "uncommitted", &u.state, false, &u.notesUI, "a.txt", "staged", stagedFile.diff, func() {})
	h.a.attachLocalNotesToDiff(root, "uncommitted", &u.state, false, &u.notesUI, "a.txt", "unstaged", unstagedFile.diff, func() {})
	if len(stagedFile.diff.Annotations) != 1 || stagedFile.diff.Annotations[0].Key != "local-note:n1" {
		t.Fatalf("staged annotations = %+v, want only n1", stagedFile.diff.Annotations)
	}
	if len(unstagedFile.diff.Annotations) != 1 || unstagedFile.diff.Annotations[0].Key != "local-note:n2" {
		t.Fatalf("unstaged annotations = %+v, want only n2", unstagedFile.diff.Annotations)
	}

	// Corrupt state file must NOT be overwritten on subsequent save attempts.
	u.stateCorrupt = true
	beforeState, err := reviewstate.Load(root, "uncommitted")
	if err != nil {
		t.Fatal(err)
	}
	h.a.setUncommittedFileViewed(u, u.files[1].key, true, false)
	h.settle(func() bool { return h.a.reviewStateSaves == 0 })
	afterState, err := reviewstate.Load(root, "uncommitted")
	if err != nil {
		t.Fatal(err)
	}
	if len(afterState.Viewed) != len(beforeState.Viewed) {
		t.Fatalf("corrupt state guard failed: viewed changed from %v to %v", beforeState.Viewed, afterState.Viewed)
	}
}
