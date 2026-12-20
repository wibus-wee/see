package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/internal/config"
	"see/internal/git"
)

func installGitStatCounter(t *testing.T) *atomic.Int64 {
	t.Helper()
	var calls atomic.Int64
	prev := gitStat
	gitStat = func(name string) (os.FileInfo, error) {
		calls.Add(1)
		return prev(name)
	}
	t.Cleanup(func() {
		gitStat = prev
	})
	return &calls
}

func setupGitSidebarBenchApp(tb testing.TB, repoCount, worktreeCount, totalChanges int) *App {
	tb.Helper()
	base := tb.TempDir()

	cfg := &config.Config{
		ConfirmClose:    true,
		GitAutoDiscover: true,
	}
	cfg.SetGitAutoFetch(false)
	a := newApp(cfg)
	a.root = base
	a.realRoot = base
	a.navigator.Set(navGit)
	a.git.repositoriesLoaded = true

	repos := make([]string, repoCount)
	for i := range repoCount {
		dir := filepath.Join(base, fmt.Sprintf("repo-%d", i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			tb.Fatal(err)
		}
		repos[i] = dir
		a.noteGitDirIdentity(dir, resolveGitDirIdentity(dir))
	}
	a.git.repositories = repos
	a.setGitRoot(repos[0], a.gitDirIdentityFor(repos[0]))
	a.git.worktrees.root = repos[0]
	a.git.worktrees.read = true

	worktrees := make([]git.Worktree, 0, worktreeCount+1)
	identities := make([]gitDirIdentity, 0, worktreeCount+1)
	worktrees = append(worktrees, git.Worktree{
		Path:   repos[0],
		Branch: "main",
		Main:   true,
	})
	identities = append(identities, a.gitDirIdentityFor(repos[0]))
	for i := range worktreeCount {
		dir := filepath.Join(base, fmt.Sprintf("worktree-%d", i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			tb.Fatal(err)
		}
		id := resolveGitDirIdentity(dir)
		a.noteGitDirIdentity(dir, id)
		worktrees = append(worktrees, git.Worktree{
			Path:   dir,
			Branch: fmt.Sprintf("topic-%d", i),
		})
		identities = append(identities, id)
		a.git.worktrees.revealIdentity(dir, id)
	}
	a.git.worktrees.list = worktrees
	a.git.worktrees.identities = identities
	a.reconcileGitWorkingCopies()

	roots := a.workingCopyRoots()
	if len(roots) != repoCount+worktreeCount {
		tb.Fatalf("got %d working copy roots, want %d", len(roots), repoCount+worktreeCount)
	}
	perRoot := totalChanges / len(roots)
	rem := totalChanges % len(roots)
	for idx, root := range roots {
		n := perRoot
		if idx < rem {
			n++
		}
		changes := make([]git.Change, n)
		for j := range n {
			changes[j] = git.Change{
				Path:  fmt.Sprintf("pkg/dir%d/file%03d.go", j%10, j),
				Index: ' ',
				Work:  'M',
			}
		}
		wc := a.workingCopyAt(root)
		wc.changes = changes
		wc.read = true
	}
	return a
}

func TestGitSidebarRebuildsIssueZeroStatCalls(t *testing.T) {
	a := setupGitSidebarBenchApp(t, 5, 5, 500)
	// Add conflicted and staged changes to exercise gitConflictRowIn and gitRowIn.
	for _, root := range a.workingCopyRoots() {
		wc := a.workingCopyAt(root)
		wc.changes = append(wc.changes,
			git.Change{Path: "conflict.txt", Index: 'U', Work: 'U'},
			git.Change{Path: "staged.txt", Index: 'M', Work: ' '},
		)
	}
	a.git.repositoryView.open = true

	tt := ui.NewTester(func() {
		ui.DynamicOn(func() uint64 { return a.gitViewRevision().Get() }, func(uint64) {
			a.gitWorkingCopiesNavigator()
			a.gitWorktreesNavigator()
		})
	}, 320, 900)
	tt.Frame()

	statCalls := installGitStatCounter(t)

	// Tree view rebuild.
	a.git.changesFlat = false
	bumpGitView(a.git.viewRevision)
	tt.Frame()

	// Flat list view rebuild.
	a.git.changesFlat = true
	bumpGitView(a.git.viewRevision)
	tt.Frame()

	// Direct calls to sidebar helpers on the UI thread.
	_ = a.selectedRepositoryHasRevealedWorktrees()
	roots := a.workingCopyRoots()
	for _, root := range roots {
		_ = a.workingCopyAt(root)
		_, _ = a.gitCheckoutAt(root)
		_ = a.gitChangeTabKey(root, git.Change{Path: "shared.txt", Index: ' ', Work: 'M'}, false)
		_ = a.gitConflictTabKey(root, "conflict.txt")
	}

	if got := statCalls.Load(); got != 0 {
		t.Fatalf("UI-thread Git sidebar rebuilds issued %d os.Stat calls, want 0", got)
	}
}

func TestGitSidebarSymlinkedRootAndWorktreesZeroStatCalls(t *testing.T) {
	realRoot, linked, _ := worktreeRepo(t)
	linkDir := t.TempDir()
	symlinkRoot := filepath.Join(linkDir, "repo-link")
	if err := os.Symlink(realRoot, symlinkRoot); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	symlinkLinked := filepath.Join(linkDir, "linked-link")
	if err := os.Symlink(linked, symlinkLinked); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	unseenSymlinkRoot := filepath.Join(linkDir, "repo-link-unseen")
	if err := os.Symlink(realRoot, unseenSymlinkRoot); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	unseenSymlinkLinked := filepath.Join(linkDir, "linked-link-unseen")
	if err := os.Symlink(linked, unseenSymlinkLinked); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	writeFile(t, realRoot, "a.txt", "main edit\n")
	writeFile(t, linked, "a.txt", "worktree edit\n")

	h := newHarness(t, symlinkRoot)
	h.readGit()
	h.showRepositories()

	// refreshSelectedGit should have pre-indexed symlinkRoot off the UI thread,
	// so checking symlinkRoot right away issues zero os.Stat calls.
	if _, ok := h.a.lookupGitDirIdentity(symlinkRoot); !ok {
		t.Fatalf("expected symlinkRoot %q to be pre-indexed by refreshSelectedGit", symlinkRoot)
	}

	// Pass an unseen symlink alias (simulating macOS /var -> /private/var
	// where git worktree list returns the resolved path while callers pass
	// the symlinked path) without manually pre-calling noteGitDirIdentity.
	h.a.revealGitWorktreeChanges(symlinkLinked)
	h.settle(func() bool {
		wc := h.a.workingCopyAt(symlinkLinked)
		return wc != nil && !wc.loading && wc.read
	})

	// Precomputed identities should deduplicate the symlinked root and
	// the real root without creating duplicate groups.
	roots := h.a.workingCopyRoots()
	if len(roots) != 2 {
		t.Fatalf("expected 2 deduplicated working copy roots (main + linked), got %d: %v", len(roots), roots)
	}

	// Verify unseen symlink aliases resolve lazily on first lookup without
	// any manual noteGitDirIdentity calls.
	if !h.a.isSelectedGitRoot(unseenSymlinkRoot) {
		t.Fatalf("isSelectedGitRoot failed for unseen symlink root %q (git.root=%q)", unseenSymlinkRoot, h.a.git.root)
	}
	if h.a.workingCopyAt(unseenSymlinkLinked) == nil {
		t.Fatalf("workingCopyAt failed for unseen symlink linked worktree %q", unseenSymlinkLinked)
	}
	if _, ok := h.a.gitCheckoutAt(unseenSymlinkLinked); !ok {
		t.Fatalf("gitCheckoutAt failed for unseen symlink linked worktree %q", unseenSymlinkLinked)
	}
	ch := git.Change{Path: "a.txt", Index: ' ', Work: 'M'}
	if key := h.a.gitChangeTabKey(symlinkLinked, ch, false); key != diffTab(symlinkLinked+"\x00a.txt", false) {
		t.Fatalf("symlink linked worktree tab key = %q, want %q", key, diffTab(symlinkLinked+"\x00a.txt", false))
	}
	if key := h.a.gitChangeTabKey(unseenSymlinkLinked, ch, false); key != diffTab(unseenSymlinkLinked+"\x00a.txt", false) {
		t.Fatalf("unseen symlink linked worktree tab key = %q, want %q", key, diffTab(unseenSymlinkLinked+"\x00a.txt", false))
	}
	// Warm realRoot and linked as well (on macOS t.TempDir() itself is under /var -> /private/var).
	if !h.a.isSelectedGitRoot(realRoot) || h.a.workingCopyAt(linked) == nil {
		t.Fatalf("realRoot/linked lookup failed")
	}

	statCalls := installGitStatCounter(t)

	if !h.a.isSelectedGitRoot(symlinkRoot) || !h.a.isSelectedGitRoot(unseenSymlinkRoot) || !h.a.isSelectedGitRoot(realRoot) {
		t.Fatalf("selected root check failed for symlink=%q real=%q (git.root=%q)", symlinkRoot, realRoot, h.a.git.root)
	}
	if h.a.workingCopyAt(symlinkRoot) == nil || h.a.workingCopyAt(realRoot) == nil {
		t.Fatalf("workingCopyAt failed for symlinked/real root")
	}
	if h.a.workingCopyAt(symlinkLinked) == nil || h.a.workingCopyAt(unseenSymlinkLinked) == nil || h.a.workingCopyAt(linked) == nil {
		t.Fatalf("workingCopyAt failed for symlinked/real linked worktree")
	}
	if _, ok := h.a.gitCheckoutAt(symlinkLinked); !ok {
		t.Fatalf("gitCheckoutAt failed for symlinked linked worktree")
	}

	// Identical relative paths across checkouts keep distinct tab keys.
	mainKey := h.a.gitChangeTabKey(symlinkRoot, ch, false)
	linkedKey := h.a.gitChangeTabKey(linked, ch, false)
	symlinkLinkedKey := h.a.gitChangeTabKey(symlinkLinked, ch, false)
	if mainKey != diffTab("a.txt", false) {
		t.Fatalf("selected checkout tab key = %q, want %q", mainKey, diffTab("a.txt", false))
	}
	if linkedKey != diffTab(linked+"\x00a.txt", false) {
		t.Fatalf("linked worktree tab key = %q, want %q", linkedKey, diffTab(linked+"\x00a.txt", false))
	}
	if symlinkLinkedKey != diffTab(symlinkLinked+"\x00a.txt", false) {
		t.Fatalf("symlink linked worktree tab key = %q, want %q", symlinkLinkedKey, diffTab(symlinkLinked+"\x00a.txt", false))
	}
	mainConflict := h.a.gitConflictTabKey(symlinkRoot, "a.txt")
	linkedConflict := h.a.gitConflictTabKey(linked, "a.txt")
	symlinkLinkedConflict := h.a.gitConflictTabKey(symlinkLinked, "a.txt")
	if mainConflict != conflictTab("a.txt") {
		t.Fatalf("selected checkout conflict tab key = %q, want %q", mainConflict, conflictTab("a.txt"))
	}
	if linkedConflict != conflictTab(linked+"\x00a.txt") {
		t.Fatalf("linked worktree conflict tab key = %q, want %q", linkedConflict, conflictTab(linked+"\x00a.txt"))
	}
	if symlinkLinkedConflict != conflictTab(symlinkLinked+"\x00a.txt") {
		t.Fatalf("symlink linked worktree conflict tab key = %q, want %q", symlinkLinkedConflict, conflictTab(symlinkLinked+"\x00a.txt"))
	}

	// Rebuild both navigators and verify zero stat calls.
	h.a.git.repositoryView.open = true
	bumpGitView(h.a.git.viewRevision)
	h.tt.Frame()
	h.a.git.repositoryView.open = false
	bumpGitView(h.a.git.viewRevision)
	h.tt.Frame()

	if got := statCalls.Load(); got != 0 {
		t.Fatalf("symlinked sidebar rebuild issued %d os.Stat calls, want 0", got)
	}
}

func TestGitDirIdentityCaseVariantAndSameFileFallback(t *testing.T) {
	base := t.TempDir()
	repoA := filepath.Join(base, "RepoA")
	repoB := filepath.Join(base, "RepoB")
	if err := os.MkdirAll(repoA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoB, 0o755); err != nil {
		t.Fatal(err)
	}
	infoA, err := os.Stat(repoA)
	if err != nil {
		t.Fatal(err)
	}
	infoB, err := os.Stat(repoB)
	if err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{ConfirmClose: true, GitAutoDiscover: true}
	cfg.SetGitAutoFetch(false)
	a := newApp(cfg)
	a.git.repositoriesLoaded = true

	// Case-variant spelling mapped to the same canonical key (as DiskSpelling produces on case-insensitive FS).
	caseVariantA := filepath.Join(base, "repoa")
	canonicalA := resolveGitDirIdentity(repoA)
	a.noteGitDirIdentity(repoA, canonicalA)
	a.noteGitDirIdentity(caseVariantA, canonicalA)

	// Bind-mount simulation: different canonical key string, same os.FileInfo snapshot.
	bindAliasB := filepath.Join(base, "bind-mount-b")
	idB := gitDirIdentity{key: repoB, info: infoB}
	idBindB := gitDirIdentity{key: bindAliasB, info: infoB}
	a.noteGitDirIdentity(repoB, idB)
	a.noteGitDirIdentity(bindAliasB, idBindB)

	a.git.repositories = []string{repoA, repoB}
	a.setGitRoot(repoA, canonicalA)
	a.git.worktrees.list = []git.Worktree{
		{Path: caseVariantA, Main: true, Branch: "main"},
		{Path: bindAliasB, Branch: "topic"},
	}
	a.git.worktrees.identities = []gitDirIdentity{canonicalA, idBindB}
	a.git.worktrees.revealIdentity(repoB, idB)
	a.reconcileGitWorkingCopies()

	statCalls := installGitStatCounter(t)

	// Case-variant matches selected root.
	if !a.isSelectedGitRoot(caseVariantA) {
		t.Fatal("case-variant path did not match selected git root")
	}
	// Bind-mount alias matches revealed worktree and deduplicates against repoB.
	if !a.selectedRepositoryHasRevealedWorktrees() {
		t.Fatal("bind-mount worktree was not recognized as revealed via in-memory os.SameFile")
	}
	roots := a.workingCopyRoots()
	if len(roots) != 2 {
		t.Fatalf("bind-mount worktree was not deduplicated against repoB: %v", roots)
	}
	if a.workingCopyAt(caseVariantA) == nil {
		t.Fatal("workingCopyAt failed for case-variant path")
	}
	if a.workingCopyAt(bindAliasB) == nil {
		t.Fatal("workingCopyAt failed for bind-mount alias via os.SameFile fallback")
	}
	if _, ok := a.gitCheckoutAt(repoB); !ok {
		t.Fatal("gitCheckoutAt failed for bind-mount alias via os.SameFile fallback")
	}
	if !sameGitDirIdentity(gitDirIdentity{key: "/a", info: infoA}, gitDirIdentity{key: "/b", info: infoA}) {
		t.Fatal("sameGitDirIdentity failed os.SameFile fallback for identical FileInfo")
	}
	if sameGitDirIdentity(gitDirIdentity{key: "/a", info: infoA}, gitDirIdentity{key: "/b", info: infoB}) {
		t.Fatal("sameGitDirIdentity falsely matched distinct FileInfos")
	}

	if got := statCalls.Load(); got != 0 {
		t.Fatalf("identity lookups issued %d os.Stat calls, want 0", got)
	}
}

func TestGitSidebarDirectMutationCleanFallback(t *testing.T) {
	cfg := &config.Config{ConfirmClose: true, GitAutoDiscover: true}
	cfg.SetGitAutoFetch(false)
	a := newApp(cfg)
	a.git.repositoriesLoaded = true

	// Mutate a.git.root and a.git.repositories directly without background goroutines.
	repo1 := filepath.Join("/virtual", "workspace", "one")
	repo2 := filepath.Join("/virtual", "workspace", "two")
	a.git.repositories = []string{repo1, repo2}
	a.git.root = repo1
	a.reconcileGitWorkingCopies()

	statCalls := installGitStatCounter(t)

	// Uncleaned alias of repo1 should still match via filepath.Clean fallback.
	uncleaned1 := repo1 + string(filepath.Separator) + "."
	if !a.isSelectedGitRoot(uncleaned1) {
		t.Fatalf("uncleaned path %q did not match direct-mutated root %q", uncleaned1, repo1)
	}
	if a.workingCopyAt(uncleaned1) == nil {
		t.Fatalf("workingCopyAt failed for uncleaned path %q", uncleaned1)
	}
	if key := a.gitChangeTabKey(uncleaned1, git.Change{Path: "file.go", Index: ' ', Work: 'M'}, false); key != diffTab("file.go", false) {
		t.Fatalf("unexpected tab key for selected root: %q", key)
	}
	if key := a.gitChangeTabKey(repo2, git.Change{Path: "file.go", Index: ' ', Work: 'M'}, false); !strings.Contains(key, repo2) {
		t.Fatalf("non-selected repo tab key %q missing repo root %q", key, repo2)
	}

	// Mutating a.git.root directly invalidates cached workingCopyRoots via cache key.
	a.git.root = repo2
	if !a.isSelectedGitRoot(repo2) {
		t.Fatal("direct mutation of a.git.root was not reflected by isSelectedGitRoot")
	}
	if a.isSelectedGitRoot(repo1) {
		t.Fatal("old root still matched after direct mutation of a.git.root")
	}
	if got := statCalls.Load(); got != 0 {
		t.Fatalf("direct-mutation fallback issued %d os.Stat calls, want 0", got)
	}
}

func BenchmarkWorkingCopyRoots(b *testing.B) {
	a := setupGitSidebarBenchApp(b, 5, 5, 500)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		roots := a.workingCopyRoots()
		if len(roots) != 10 {
			b.Fatalf("unexpected roots len %d", len(roots))
		}
	}
}

func BenchmarkGitWorkingCopiesNavigator(b *testing.B) {
	a := setupGitSidebarBenchApp(b, 5, 5, 500)
	tt := ui.NewTester(func() {
		ui.DynamicOn(func() uint64 { return a.gitViewRevision().Get() }, func(uint64) {
			a.gitWorkingCopiesNavigator()
		})
	}, 320, 900)
	tt.Frame()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		bumpGitView(a.git.viewRevision)
		tt.Frame()
	}
}
