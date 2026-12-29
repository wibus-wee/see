package git

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestCompareBranchUsesMergeBaseAndWorkingTree(t *testing.T) {
	root, run := newRepo(t)
	write(t, root, ".gitignore", "ignored-*\n")
	write(t, root, "working.txt", "base\n")
	write(t, root, "renamed.txt", strings.Repeat("rename me\n", 8))
	write(t, root, "deleted.txt", "gone\n")
	write(t, root, "binary.dat", "old\x00binary")
	run("add", ".")
	run("commit", "-qm", "shared")
	run("switch", "-qc", "feature")
	write(t, root, "committed.txt", "committed change\n")
	run("add", "committed.txt")
	run("commit", "-qm", "feature work")
	run("switch", "-qc", "base-only", "main")
	write(t, root, "base-only.txt", "only on the base branch\n")
	run("add", "base-only.txt")
	run("commit", "-qm", "base-only work")
	run("switch", "-q", "feature")
	write(t, root, "staged.txt", "staged change\n")
	run("add", "staged.txt")
	write(t, root, "working.txt", "base\nworking change\n")
	run("mv", "renamed.txt", "moved.txt")
	run("rm", "deleted.txt")
	write(t, root, "binary.dat", "new\x00binary")
	write(t, root, "untracked.txt", "untracked change\n")
	write(t, root, "untracked-binary.dat", "new\x00untracked binary")
	write(t, root, "ignored-file", "ignored\n")
	strange := "odd\tname\n.txt"
	if runtime.GOOS == "windows" {
		strange = "odd name.txt"
	}
	write(t, root, strange, "odd path\n")

	comparison, err := CompareBranch(context.Background(), root, "refs/heads/base-only")
	if err != nil {
		t.Fatal(err)
	}
	paths := make([]string, len(comparison.Files))
	for i, f := range comparison.Files {
		paths[i] = f.Path
	}
	for _, path := range []string{"committed.txt", "staged.txt", "working.txt", "moved.txt", "deleted.txt", "binary.dat", "untracked.txt", "untracked-binary.dat", strange} {
		if !slices.Contains(paths, path) {
			t.Errorf("missing %q from %q", path, paths)
		}
	}
	for _, path := range []string{"base-only.txt", "ignored-file"} {
		if slices.Contains(paths, path) {
			t.Errorf("unexpected %q in %q", path, paths)
		}
	}
	find := func(path string) (BranchDiffFile, bool) {
		for _, f := range comparison.Files {
			if f.Path == path {
				return f, true
			}
		}
		return BranchDiffFile{}, false
	}
	if f, ok := find("moved.txt"); !ok || f.OldPath != "renamed.txt" || f.Untracked {
		t.Errorf("rename = %+v, %v", f, ok)
	}
	if f, ok := find("deleted.txt"); !ok || f.Added != 0 || f.Deleted == 0 {
		t.Errorf("deletion = %+v, %v", f, ok)
	}
	if f, ok := find("binary.dat"); !ok || f.Added != -1 || f.Deleted != -1 {
		t.Errorf("binary = %+v, %v", f, ok)
	}
	if f, ok := find("untracked-binary.dat"); !ok || !f.Untracked || f.Added != -1 || f.Deleted != -1 {
		t.Errorf("untracked binary = %+v, %v", f, ok)
	}
	if f, ok := find("untracked.txt"); !ok || !f.Untracked || f.Added == 0 {
		t.Errorf("untracked = %+v, %v", f, ok)
	}
	if !strings.Contains(string(comparison.Patch), "committed change") || !strings.Contains(string(comparison.Patch), "untracked change") {
		t.Errorf("patch omits working-tree changes: %q", comparison.Patch)
	}
	if !strings.Contains(string(comparison.Patch), "Binary files ") || strings.Contains(string(comparison.Patch), "GIT binary patch") {
		t.Errorf("binary patch lacks its indicator or includes an encoded blob: %q", comparison.Patch)
	}
	if strings.Contains(string(comparison.Patch), "base-only work") || strings.Contains(string(comparison.Patch), "only on the base branch") {
		t.Errorf("patch includes base-only commits: %q", comparison.Patch)
	}
	patchName := strings.NewReplacer("\t", `\t`, "\n", `\n`).Replace(strange)
	if !strings.Contains(string(comparison.Patch), patchName) {
		t.Errorf("patch omits unusual path %q: %q", strange, comparison.Patch)
	}
}

func TestNoIndexDiffAcceptsExitStatusOneWithWarnings(t *testing.T) {
	root, run := newRepo(t)
	write(t, root, "untracked.txt", "untracked change\n")
	run("config", "core.autocrlf", "true")
	run("config", "core.safecrlf", "warn")

	patch, err := noIndexDiff(context.Background(), root, "untracked.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(patch), "diff --git ") {
		t.Fatalf("untracked patch = %q", patch)
	}

	numstat, err := noIndexDiff(context.Background(), root, "untracked.txt", "--numstat", "-z")
	if err != nil {
		t.Fatal(err)
	}
	files := ParseNumstat(numstat)
	if len(files) != 1 || files[0].Path != "untracked.txt" || files[0].Added == 0 {
		t.Fatalf("untracked numstat = %+v from %q", files, numstat)
	}
}

func TestCompareBranchRejectsMissingAndUnrelatedRefs(t *testing.T) {
	root, run := newRepo(t)
	run("commit", "--allow-empty", "-qm", "shared")
	if _, err := CompareBranch(context.Background(), root, "refs/heads/missing"); err == nil {
		t.Fatal("missing ref succeeded")
	}
	run("switch", "--orphan", "unrelated")
	run("commit", "--allow-empty", "-qm", "unrelated")
	run("switch", "-q", "main")
	if _, err := CompareBranch(context.Background(), root, "refs/heads/unrelated"); err == nil {
		t.Fatal("unrelated histories succeeded")
	}
}

func TestCompareBranchEmpty(t *testing.T) {
	root, run := newRepo(t)
	write(t, root, "unchanged.txt", "same\n")
	run("add", "unchanged.txt")
	run("commit", "-qm", "base")

	comparison, err := CompareBranch(context.Background(), root, "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	if comparison.BaseHash == "" || comparison.MergeBase != comparison.BaseHash {
		t.Fatalf("empty comparison refs = base %q, merge base %q", comparison.BaseHash, comparison.MergeBase)
	}
	if len(comparison.Files) != 0 || len(comparison.Patch) != 0 {
		t.Fatalf("clean comparison = files %v, patch %q", comparison.Files, comparison.Patch)
	}
}

func TestCompareBranchDoesNotAlterWorktreeOrIndex(t *testing.T) {
	root, run := newRepo(t)
	write(t, root, "a.txt", "base\n")
	run("add", "a.txt")
	run("commit", "-qm", "base")
	run("switch", "-qc", "feature")
	write(t, root, "a.txt", "changed\n")
	before, err := Command(context.Background(), root, "status", "--porcelain=v1", "-z")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CompareBranch(context.Background(), root, "refs/heads/main"); err != nil {
		t.Fatal(err)
	}
	after, err := Command(context.Background(), root, "status", "--porcelain=v1", "-z")
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("comparison changed status: before %q, after %q", before, after)
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestBranchCommitsReversedAndMultiCommitDiff(t *testing.T) {
	root, run := newRepo(t)
	write(t, root, "shared.txt", "base\n")
	run("add", "shared.txt")
	run("commit", "-qm", "base")

	run("switch", "-qc", "feature")
	write(t, root, "feat1.txt", "first feature\n")
	run("add", "feat1.txt")
	run("commit", "-qm", "feat commit 1")
	c1 := strings.TrimSpace(run("rev-parse", "HEAD"))

	write(t, root, "feat2.txt", "second feature\n")
	run("add", "feat2.txt")
	run("commit", "-qm", "feat commit 2")
	c2 := strings.TrimSpace(run("rev-parse", "HEAD"))

	run("switch", "-q", "main")
	write(t, root, "main_only.txt", "base branch advance\n")
	run("add", "main_only.txt")
	run("commit", "-qm", "main advance")
	run("switch", "-q", "feature")

	commits, err := BranchCommits(context.Background(), root, "refs/heads/main", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 2 || commits[0].Hash != c2 || commits[1].Hash != c1 {
		t.Fatalf("BranchCommits = %+v, want [%s, %s]", commits, c2, c1)
	}

	rev, err := CompareBranchReversed(context.Background(), root, "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	if len(rev.Files) != 1 || rev.Files[0].Path != "main_only.txt" {
		t.Fatalf("CompareBranchReversed files = %+v, want main_only.txt", rev.Files)
	}

	stats, patch, err := MultiCommitPatch(context.Background(), root, []string{c2, c1}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(stats) != 1 || stats[0].Path != "feat2.txt" || !strings.Contains(string(patch), "+second feature") {
		t.Fatalf("MultiCommitPatch(c2,c1) = %+v %q", stats, patch)
	}
	revStats, revPatch, err := MultiCommitPatch(context.Background(), root, []string{c2, c1}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(revStats) != 1 || !strings.Contains(string(revPatch), "-second feature") {
		t.Fatalf("MultiCommitPatch reversed = %+v %q", revStats, revPatch)
	}
}

func TestLogSelectionTracksLineEvolution(t *testing.T) {
	root, run := newRepo(t)
	write(t, root, "code.go", "package p\n\nfunc calc() int {\n\treturn 1\n}\n")
	run("add", "code.go")
	run("commit", "-qm", "v1 calc")

	write(t, root, "code.go", "package p\n\nfunc calc() int {\n\treturn 2\n}\n")
	run("add", "code.go")
	run("commit", "-qm", "v2 calc")

	entries, err := LogSelection(context.Background(), root, "code.go", 3, 5, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("LogSelection returned %d entries, want 2", len(entries))
	}
	if entries[0].Commit.Subject != "v2 calc" || !strings.Contains(entries[0].Patch, "+	return 2") {
		t.Fatalf("entry[0] = %+v", entries[0])
	}
	if entries[1].Commit.Subject != "v1 calc" {
		t.Fatalf("entry[1] = %+v", entries[1])
	}
	if _, err := LogSelection(context.Background(), root, "-bad", 1, 2, 10); err == nil {
		t.Fatal("accepted path starting with '-'")
	}
	if _, err := LogSelection(context.Background(), root, "../escape.go", 1, 2, 10); err == nil {
		t.Fatal("accepted path traversal")
	}

	// Filenames containing ".." as part of a segment name must be allowed.
	write(t, root, "foo..bar.go", "package p\n\nvar x = 1\n")
	run("add", "foo..bar.go")
	run("commit", "-qm", "add double dot file")
	dotEntries, err := LogSelection(context.Background(), root, "foo..bar.go", 1, 3, 10)
	if err != nil || len(dotEntries) != 1 {
		t.Fatalf("LogSelection(foo..bar.go) = %+v err=%v", dotEntries, err)
	}
}

func TestMultiCommitPatchContiguousThreeCommitsDiffsDirectly(t *testing.T) {
	root, run := newRepo(t)
	write(t, root, "a.txt", "v0\n")
	run("add", "a.txt")
	run("commit", "-qm", "v0")

	write(t, root, "a.txt", "v1\n")
	run("add", "a.txt")
	run("commit", "-qm", "v1")
	c1 := strings.TrimSpace(run("rev-parse", "HEAD"))

	write(t, root, "a.txt", "v2\n")
	run("add", "a.txt")
	run("commit", "-qm", "v2")
	c2 := strings.TrimSpace(run("rev-parse", "HEAD"))

	write(t, root, "a.txt", "v3\n")
	run("add", "a.txt")
	run("commit", "-qm", "v3")
	c3 := strings.TrimSpace(run("rev-parse", "HEAD"))

	stats, patch, err := MultiCommitPatch(context.Background(), root, []string{c3, c2, c1}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(stats) != 1 || stats[0].Path != "a.txt" {
		t.Fatalf("stats = %+v, want single a.txt", stats)
	}
	if strings.Count(string(patch), "diff --git ") != 1 || !strings.Contains(string(patch), "-v0") || !strings.Contains(string(patch), "+v3") {
		t.Fatalf("contiguous 3-commit patch should be single direct diff v0->v3, got:\n%s", string(patch))
	}
}
