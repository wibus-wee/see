package app

import (
	"path/filepath"
	"testing"
)

func TestJumpToSourceFromDiffTab(t *testing.T) {
	root := gitRepo(t, map[string]string{
		"a.go": "package p\n\nfunc a() {\n\tprintln(1)\n}\n",
	})
	writeFile(t, root, "a.go", "package p\n\nfunc a() {\n\tprintln(2)\n}\n")

	h := newHarness(t, root)
	h.readGit()
	h.a.showGitDiff(h.a.git.changes[0], false)
	h.settle(func() bool {
		v := h.a.focus.diffs[h.a.focus.active]
		return v != nil && v.state != nil && !v.pending
	})

	if !h.a.jumpToDiffSource() {
		t.Fatal("jumpToDiffSource returned false for active working-copy diff")
	}
	wantPath := filepath.Join(root, "a.go")
	h.settle(func() bool {
		return h.a.focus.active == wantPath && h.a.focus.eds[wantPath] != nil
	})
	if h.a.focus.active != wantPath {
		t.Fatalf("active tab = %q, want %q", h.a.focus.active, wantPath)
	}
	st := h.a.focus.eds[wantPath]
	if st == nil {
		t.Fatal("expected editor state after jumpToDiffSource")
	}
	// Line 4 (1-based) = index 3 (0-based) is the changed println(2) line.
	if got := st.CursorPos().Line; got != 3 {
		t.Fatalf("cursor line = %d, want 3", got)
	}
}

func TestGoToChangeStepsAcrossMultiFileBranchDiff(t *testing.T) {
	root := gitRepo(t, map[string]string{
		"a.txt": "a1\na2\n",
		"b.txt": "b1\nb2\n",
	})
	gitRun(t, root, "checkout", "-b", "feature")
	writeFile(t, root, "a.txt", "a1-mod\na2\n")
	writeFile(t, root, "b.txt", "b1\nb2-mod\n")

	h := newHarness(t, root)
	h.readGit()
	h.a.openBranchDiff(h.a.focus, "main", "main", "")
	h.settle(func() bool {
		v := h.a.focus.diffs[h.a.focus.active]
		return v != nil && v.branch != nil && !v.branch.loading && len(v.branch.files) == 2
	})
	v := h.a.focus.diffs[h.a.focus.active].branch

	h.a.goToChange(1)
	if v.selectedPath != "a.txt" {
		t.Fatalf("first goToChange selectedPath = %q, want a.txt", v.selectedPath)
	}
	h.a.goToChange(1)
	if v.selectedPath != "b.txt" {
		t.Fatalf("second goToChange selectedPath = %q, want b.txt", v.selectedPath)
	}
	h.a.goToChange(-1)
	if v.selectedPath != "a.txt" {
		t.Fatalf("prev goToChange selectedPath = %q, want a.txt", v.selectedPath)
	}
}
