package git

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWorktreesListsCheckouts(t *testing.T) {
	root, run := newRepo(t)
	ctx := context.Background()
	write(t, root, "a", "a\n")
	run("add", "a")
	run("commit", "-qm", "first")
	base := t.TempDir()
	linked := filepath.Join(base, "linked worktree")
	detached := filepath.Join(base, "detached")
	run("worktree", "add", "-q", linked, "-b", "topic")
	run("worktree", "add", "-q", "--detach", detached)
	run("worktree", "lock", linked, "--reason", "on usb")

	worktrees, err := Worktrees(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	linkedState, err := Sync(ctx, linked, false)
	if err != nil {
		t.Fatal(err)
	}
	resolved := func(path string) string {
		t.Helper()
		if real, err := filepath.EvalSymlinks(path); err == nil {
			return real
		}
		return filepath.Clean(path)
	}
	if len(worktrees) != 3 {
		t.Fatalf("worktrees = %+v", worktrees)
	}
	gitdirFile, err := os.ReadFile(filepath.Join(linked, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	wantGitDir := resolved(strings.TrimSpace(strings.TrimPrefix(string(gitdirFile), "gitdir: ")))
	if linkedState.GitDir != wantGitDir || linkedState.CommonDir != filepath.Join(resolved(root), ".git") {
		t.Fatalf("linked metadata dirs = %q, %q; want %q, %q", linkedState.GitDir, linkedState.CommonDir, wantGitDir, filepath.Join(resolved(root), ".git"))
	}
	main := worktrees[0]
	if !main.Main || main.Branch != "main" || main.Detached || resolved(main.Path) != resolved(root) {
		t.Fatalf("main worktree = %+v, want %q", main, root)
	}
	got := []Worktree{worktrees[1], worktrees[2]}
	slices.SortFunc(got, func(a, b Worktree) int { return cmpResolved(a.Path, b.Path) })
	want := []Worktree{
		{Path: detached, Detached: true},
		{Path: linked, Branch: "topic", Locked: true},
	}
	for i := range want {
		want[i].Path = resolved(want[i].Path)
		got[i].Path = resolved(got[i].Path)
		if got[i].Path != want[i].Path || got[i].Branch != want[i].Branch ||
			got[i].Detached != want[i].Detached || got[i].Locked != want[i].Locked || got[i].Main {
			t.Fatalf("worktree %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	// A checked-out folder that is gone leaves a prunable record, which
	// the navigator still lists rather than dropping.
	gone := filepath.Join(base, "gone")
	run("worktree", "add", "-q", gone, "-b", "gone")
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	worktrees, err = Worktrees(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(worktrees) != 4 {
		t.Fatalf("worktrees = %+v", worktrees)
	}
	var pruned *Worktree
	for i := range worktrees {
		if worktrees[i].Branch == "gone" {
			pruned = &worktrees[i]
		}
	}
	if pruned == nil || !pruned.Prunable {
		t.Fatalf("prunable worktree = %+v", worktrees)
	}
}

func TestParseWorktreesWithoutZ(t *testing.T) {
	out := "worktree /repo\nHEAD abc\nbranch refs/heads/main\n\n" +
		"worktree /repo/linked\nHEAD def\ndetached\nlocked on usb\nprunable gitdir file points to non-existent location\n\n"
	worktrees := parseWorktrees(out, "\n")
	if len(worktrees) != 2 {
		t.Fatalf("worktrees = %+v", worktrees)
	}
	if !worktrees[0].Main || worktrees[0].Branch != "main" || worktrees[0].Path != filepath.Clean("/repo") {
		t.Fatalf("main worktree = %+v", worktrees[0])
	}
	linked := worktrees[1]
	if linked.Main || linked.Branch != "" || !linked.Detached || !linked.Locked || !linked.Prunable {
		t.Fatalf("linked worktree = %+v", linked)
	}
	if worktrees := parseWorktrees("", "\x00"); worktrees != nil {
		t.Fatalf("empty output = %+v", worktrees)
	}
}

func TestParseWorktreesReadsSpacedPathWithZ(t *testing.T) {
	out := "worktree /repo with space\x00HEAD abc\x00branch refs/heads/main\x00\x00worktree /linked\x00detached\x00\x00"
	worktrees := parseWorktrees(out, "\x00")
	if len(worktrees) != 2 || worktrees[0].Branch != "main" || !worktrees[1].Detached {
		t.Fatalf("worktrees = %+v", worktrees)
	}
	if got := worktrees[0].Path; got != filepath.Clean("/repo with space") {
		t.Fatalf("path = %q", got)
	}
}

func cmpResolved(a, b string) int {
	if real, err := filepath.EvalSymlinks(a); err == nil {
		a = real
	}
	if real, err := filepath.EvalSymlinks(b); err == nil {
		b = real
	}
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// A bare repository's own record is no checkout to open, so only the
// worktrees added to it are listed.
func TestWorktreesSkipsABareRepository(t *testing.T) {
	bare := t.TempDir()
	ctx := context.Background()
	if out, err := Command(ctx, bare, "init", "-q", "--bare"); err != nil {
		t.Fatalf("init --bare: %v (%s)", err, out)
	}
	ctx = context.Background()
	worktrees, err := Worktrees(ctx, bare)
	if err != nil {
		t.Fatal(err)
	}
	if len(worktrees) != 0 {
		t.Fatalf("bare repository worktrees = %+v", worktrees)
	}
	out := "worktree /repo.git\x00bare\x00\x00worktree /checkout\x00HEAD abc\x00branch refs/heads/main\x00\x00"
	worktrees = parseWorktrees(out, "\x00")
	if len(worktrees) != 1 || worktrees[0].Main || worktrees[0].Path != filepath.Clean("/checkout") || worktrees[0].Branch != "main" {
		t.Fatalf("worktrees of a bare repository = %+v", worktrees)
	}
}

// Removing a worktree leaves its branch, and its dirty or locked state
// is what git asks force for.
func TestRemoveWorktree(t *testing.T) {
	root, run := newRepo(t)
	ctx := context.Background()
	write(t, root, "a", "a\n")
	run("add", "a")
	run("commit", "-qm", "first")
	base := t.TempDir()
	clean := filepath.Join(base, "clean")
	dirty := filepath.Join(base, "dirty")
	locked := filepath.Join(base, "locked")
	run("worktree", "add", "-q", clean, "-b", "clean")
	run("worktree", "add", "-q", dirty, "-b", "dirty")
	run("worktree", "add", "-q", locked, "-b", "locked")

	if err := RemoveWorktree(ctx, root, clean, false); err != nil {
		t.Fatalf("removing a clean worktree: %v", err)
	}
	if _, err := os.Stat(clean); !os.IsNotExist(err) {
		t.Fatalf("clean worktree stayed: %v", err)
	}
	if out, err := Command(ctx, root, "rev-parse", "--verify", "refs/heads/clean"); err != nil {
		t.Fatalf("removing a worktree took its branch: %v (%s)", err, out)
	}

	write(t, dirty, "a", "changed\n")
	err := RemoveWorktree(ctx, root, dirty, false)
	if err == nil || !WorktreeRemoveDirty(err) || !WorktreeRemoveNeedsForce(err) || WorktreeRemoveLocked(err) {
		t.Fatalf("dirty removal = %v", err)
	}
	if err := RemoveWorktree(ctx, root, dirty, true); err != nil {
		t.Fatalf("forced dirty removal: %v", err)
	}

	run("worktree", "lock", locked)
	err = RemoveWorktree(ctx, root, locked, false)
	if err == nil || !WorktreeRemoveLocked(err) || !WorktreeRemoveNeedsForce(err) || WorktreeRemoveDirty(err) {
		t.Fatalf("locked removal = %v", err)
	}
	if err := RemoveWorktree(ctx, root, locked, true); err != nil {
		t.Fatalf("forced locked removal: %v", err)
	}
	if _, err := os.Stat(locked); !os.IsNotExist(err) {
		t.Fatalf("locked worktree stayed: %v", err)
	}

	// The main checkout is the repository's own, and is not git's to
	// remove; neither is a path git no longer lists.
	if err := RemoveWorktree(ctx, root, root, true); err == nil {
		t.Fatal("removing the main checkout succeeded")
	}
	if err := RemoveWorktree(ctx, root, "", false); err == nil {
		t.Fatal("removing an empty path succeeded")
	}
}
