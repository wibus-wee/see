package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
		return v != nil && v.branch != nil && !v.branch.loading && len(v.branch.files) == 2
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
		return v != nil && v.branch != nil && !v.branch.loading && len(v.branch.files) == 2
	})
	v := h.a.focus.diffs[h.a.focus.active].branch

	h.a.setBranchFileViewed(v, "a.txt", true, true)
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
