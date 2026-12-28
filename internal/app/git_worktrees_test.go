package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/internal/config"
	"see/internal/git"
	"see/locales"
)

// worktreeRepo is a repository with a linked worktree and one detached,
// as git worktree add leaves them.
func worktreeRepo(t *testing.T) (root, linked, detached string) {
	t.Helper()
	root = gitRepo(t, map[string]string{"a.txt": "base\n"})
	base := t.TempDir()
	linked = filepath.Join(base, "linked worktree")
	detached = filepath.Join(base, "detached")
	gitRun(t, root, "worktree", "add", "-q", linked, "-b", "topic")
	gitRun(t, root, "worktree", "add", "-q", "--detach", detached)
	return root, linked, detached
}

func (h *harness) showRepositories() {
	h.t.Helper()
	h.a.navigator.Set(navGit)
	h.a.git.repositoryView.open = true
	h.tt.Frame()
	h.settle(func() bool { return !h.a.git.worktrees.loading })
	h.tt.Frame()
}

func TestGitWorktreesNavigatorListsCheckouts(t *testing.T) {
	root, linked, detached := worktreeRepo(t)
	h := newHarness(t, root)
	h.readGit()
	h.showRepositories()

	for _, label := range []string{locales.GitRepositoryWorktrees(), filepath.Base(root), filepath.Base(linked), "topic"} {
		if !h.tt.HasText(label) {
			t.Fatalf("worktree tree is missing %q: %q", label, h.tt.Texts())
		}
	}
	for _, worktree := range h.a.git.worktrees.list {
		if worktree.Path == detached && worktree.ShortHead() == "" {
			t.Fatalf("detached worktree shows no commit: %+v", worktree)
		}
	}

	// Folding the section folds its rows.
	if err := h.tt.Click(locales.GitRepositoryWorktrees()); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	header, _ := h.tt.AccessByRole(ui.RoleButton, locales.GitRepositoryWorktrees())
	if header.Expanded || h.tt.HasText(h.a.gitRepositoryLabel(root)+" main") {
		t.Fatal("worktree rows remain after folding their section")
	}
}

// Choosing a worktree row shows its changes in the Working Copy page
// rather than opening it as another project, and the repository's own
// checkout stays the one opened.
func TestGitWorktreeRowShowsItsChanges(t *testing.T) {
	h, root, linked := worktreeChangesHarness(t)
	opened := ""
	h.host.openProject = func(path string) bool {
		opened = path
		return true
	}
	h.a.showWorktreesForTest()
	h.tt.Frame()

	if err := h.tt.Click(filepath.Base(linked) + " topic"); err != nil {
		t.Fatalf("click worktree row: %v; text=%q", err, h.tt.Texts())
	}
	h.tt.Frame()
	if opened != "" {
		t.Fatalf("choosing a worktree opened the project %q", opened)
	}
	if h.a.git.repositoryView.open {
		t.Fatal("choosing a worktree left the repository tree open over its changes")
	}
	if !h.tt.HasText("Unstaged diff: a.txt") {
		t.Fatalf("choosing a worktree did not unfold its changes: %q", h.tt.Texts())
	}

	// The checkout this window shows opens nothing: it is here already.
	if err := h.tt.Click(filepath.Base(root)); err != nil {
		t.Fatalf("click main row: %v", err)
	}
	if opened != "" {
		t.Fatalf("clicking the current checkout opened %q", opened)
	}
}

func TestGitWorktreeMenuCopiesItsPath(t *testing.T) {
	root, linked, _ := worktreeRepo(t)
	h := newHarness(t, root)
	h.readGit()
	h.showRepositories()

	if err := h.tt.RightClick(filepath.Base(linked)); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.ChooseMenuItem(locales.MsgCopyPath()); err != nil {
		t.Fatal(err)
	}
	if got := h.tt.Clipboard(); !sameDirectory(got, linked) {
		t.Fatalf("copied %q, want %q", got, linked)
	}
}

func TestGitWorktreesReloadAfterRepositoryRefresh(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "base\n"})
	h := newHarness(t, root)
	h.readGit()
	h.showRepositories()
	before := len(h.a.git.worktrees.list)

	second := filepath.Join(t.TempDir(), "second")
	gitRun(t, root, "worktree", "add", "-q", second, "-b", "second")
	h.a.markGitWorktreesStale()
	h.a.refreshGit()
	h.settle(func() bool { return !h.a.git.loading })
	h.settle(func() bool { return !h.a.git.worktrees.loading && len(h.a.git.worktrees.list) == before+1 })
	h.tt.Frame()
	if !h.tt.HasText("second") {
		t.Fatalf("new worktree not shown: %q", h.tt.Texts())
	}
}

func TestGitWorktreesMarkAMissingCheckout(t *testing.T) {
	root, linked, _ := worktreeRepo(t)
	if err := os.RemoveAll(linked); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, root)
	h.readGit()
	h.showRepositories()
	if !h.tt.HasText(locales.GitWorktreePrunable()) {
		t.Fatalf("missing checkout is not marked: %q", h.tt.Texts())
	}
}

func TestGitWorktreeRowIsAButton(t *testing.T) {
	root, linked, _ := worktreeRepo(t)
	h := newHarness(t, root)
	h.readGit()
	h.showRepositories()
	button, ok := h.tt.AccessByRole(ui.RoleButton, filepath.Base(linked)+" topic")
	if !ok || button.Disabled {
		t.Fatalf("worktree row is not an enabled button: %+v (%v)", button, ok)
	}
}

// worktreeChangesHarness shows a repository whose worktree has a change,
// as a worker's checkout usually does.
func worktreeChangesHarness(t *testing.T) (h *harness, root, linked string) {
	t.Helper()
	root, linked, _ = worktreeRepo(t)
	writeFile(t, linked, "a.txt", "worktree change\n")
	h = newHarness(t, root)
	h.readGit()
	h.a.navigator.Set(navGit)
	// The Changes view reads the worktree list itself; choosing the row
	// then starts that checkout's status read.
	h.tt.Frame()
	h.settle(func() bool { return !h.a.git.worktrees.loading && len(h.a.git.worktrees.list) > 0 })
	h.a.revealGitWorktreeChanges(linked)
	h.settle(func() bool {
		workingCopy := h.a.workingCopyAt(linked)
		return workingCopy != nil && !workingCopy.loading && len(workingCopy.changes) == 1
	})
	h.tt.Frame()
	return h, root, linked
}

// A linked checkout is only a row in Repositories until the user chooses
// it: Changes neither scans nor counts it by default.
func TestGitWorktreeChangesStayClosedUntilChosen(t *testing.T) {
	root, linked, _ := worktreeRepo(t)
	writeFile(t, root, "a.txt", "repository change\n")
	writeFile(t, linked, "a.txt", "worktree change\n")
	h := newHarness(t, root)
	h.readGit()
	h.a.navigator.Set(navGit)
	h.tt.Frame()
	h.settle(func() bool { return !h.a.git.worktrees.loading && len(h.a.git.worktrees.list) > 0 })

	if h.a.showsRepositoryChanges() {
		t.Fatalf("an unchosen worktree grouped the changes: %+v", h.a.workingCopyRoots())
	}
	if workingCopy := h.a.workingCopyAt(linked); workingCopy != nil {
		t.Fatalf("an unchosen worktree was scanned: %+v", workingCopy)
	}
	if got := h.a.gitUncommittedCount(); got != 1 {
		t.Fatalf("uncommitted count = %d, want only the repository's one change", got)
	}
}

// Choosing a worktree row opts that checkout into Working Copy's Changes:
// its status is read then, and its group opens beside the repository's own.
func TestChoosingGitWorktreeShowsItsChanges(t *testing.T) {
	root, linked, _ := worktreeRepo(t)
	writeFile(t, root, "a.txt", "repository change\n")
	writeFile(t, linked, "a.txt", "worktree change\n")
	h := newHarness(t, root)
	h.readGit()
	h.a.showWorktreesForTest()
	h.tt.Frame()
	h.settle(func() bool { return !h.a.git.worktrees.loading && len(h.a.git.worktrees.list) > 0 })
	if h.a.workingCopyAt(linked) != nil {
		t.Fatal("the worktree was scanned before it was chosen")
	}

	if err := h.tt.Click(filepath.Base(linked) + " topic"); err != nil {
		t.Fatalf("click worktree row: %v; text=%q", err, h.tt.Texts())
	}
	h.tt.Frame()
	h.settle(func() bool {
		workingCopy := h.a.workingCopyAt(linked)
		return workingCopy != nil && !workingCopy.loading && len(workingCopy.changes) == 1
	})
	h.tt.Frame()

	if !h.a.showsRepositoryChanges() {
		t.Fatalf("the chosen worktree did not group the changes: %+v", h.a.workingCopyRoots())
	}
	if workingCopy := h.a.workingCopyAt(linked); workingCopy == nil || workingCopy.closed {
		t.Fatalf("the chosen worktree did not open: %+v", workingCopy)
	}
	if !h.tt.HasText("Unstaged diff: a.txt") {
		t.Fatalf("the chosen worktree's change did not show: %q", h.tt.Texts())
	}
	if got := h.a.gitUncommittedCount(); got != 2 {
		t.Fatalf("uncommitted count = %d, want the repository's and chosen worktree's changes", got)
	}
}

// Opening a linked checkout does not make the repository's main checkout
// unreachable: its row can be chosen for Changes like any other.
func TestChoosingMainCheckoutFromLinkedWorktree(t *testing.T) {
	root, linked, _ := worktreeRepo(t)
	writeFile(t, root, "a.txt", "main checkout change\n")
	h := newHarness(t, linked)
	h.readGit()
	h.a.showWorktreesForTest()
	h.tt.Frame()
	h.settle(func() bool { return !h.a.git.worktrees.loading && len(h.a.git.worktrees.list) > 0 })

	if err := h.tt.Click(filepath.Base(root) + " main"); err != nil {
		t.Fatalf("click main checkout row: %v; text=%q", err, h.tt.Texts())
	}
	h.tt.Frame()
	h.settle(func() bool {
		workingCopy := h.a.workingCopyAt(root)
		return workingCopy != nil && !workingCopy.loading && len(workingCopy.changes) == 1
	})
	if !h.a.showsRepositoryChanges() {
		t.Fatalf("the chosen main checkout did not group the changes: %+v", h.a.workingCopyRoots())
	}
}

// A chosen worktree's changes show under Working Copy's Changes, next to
// the repository's own, rather than as a project of their own.
func TestGitWorktreeChangesShowUnderChanges(t *testing.T) {
	h, root, linked := worktreeChangesHarness(t)
	if !h.a.showsRepositoryChanges() {
		t.Fatalf("the chosen worktree did not group the changes: %+v", h.a.git.worktrees.list)
	}
	if !h.tt.HasText(filepath.Base(linked) + " topic") {
		t.Fatalf("Changes is missing the chosen worktree: %q", h.tt.Texts())
	}
	if workingCopy := h.a.workingCopyAt(linked); workingCopy == nil || workingCopy.closed {
		t.Fatalf("the chosen worktree did not open: %+v", workingCopy)
	}
	if !h.tt.HasText("Unstaged diff: a.txt") {
		t.Fatalf("the chosen worktree shows no change: %q", h.tt.Texts())
	}
	if !h.a.sameDirectoryGroup(root) {
		t.Fatalf("the repository's own changes are not grouped beside the worktree's: %v", h.a.workingCopyRoots())
	}
}

func (a *App) sameDirectoryGroup(root string) bool {
	for _, candidate := range a.workingCopyRoots() {
		if sameDirectory(candidate, root) {
			return true
		}
	}
	return false
}

// worktreeMenu opens the Repositories page and the worktree row's menu.
func worktreeMenu(t *testing.T, h *harness, linked string) {
	t.Helper()
	h.a.showWorktreesForTest()
	h.tt.Frame()
	if err := h.tt.RightClick(filepath.Base(linked)); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.ChooseMenuItem(locales.GitWorktreeRemove()); err != nil {
		t.Fatal(err)
	}
}

// Removing a clean worktree from the Repositories page asks once,
// removes the checkout, and leaves its branch and changes group behind.
func TestGitWorktreeRemoveAsksAndRemoves(t *testing.T) {
	h, root, linked := worktreeChangesHarness(t)
	gitRun(t, linked, "restore", "--worktree", "--", "a.txt")
	h.a.markGitWorktreesStale()
	worktreeMenu(t, h, linked)

	if want := locales.GitWorktreeRemoveQuestion(filepath.Base(linked) + " topic"); h.a.deleteConfirm.Get() == nil || h.a.deleteConfirm.Get().message != want {
		t.Fatalf("removing a worktree did not ask plainly: %+v", h.a.deleteConfirm.Get())
	}
	h.a.deleteConfirm.Get().actions[0].fn()
	h.settle(func() bool { return !h.a.git.busy })
	h.settle(func() bool { return !h.a.git.worktrees.loading })
	if _, err := os.Stat(linked); !os.IsNotExist(err) {
		t.Fatalf("worktree stayed at %q: %v", linked, err)
	}
	if git.Resolve(context.Background(), root, "refs/heads/topic") == "" {
		t.Fatal("removing the worktree deleted its branch")
	}
	if h.a.workingCopyAt(linked) != nil {
		t.Fatalf("removed worktree still groups changes: %v", h.a.workingCopyRoots())
	}
}

// A checkout with changes is git's to refuse: the refusal asks again,
// saying what force deletes, and force removes it.
func TestGitWorktreeRemoveDirtyAsksAgain(t *testing.T) {
	h, root, linked := worktreeChangesHarness(t)
	worktreeMenu(t, h, linked)

	h.a.deleteConfirm.Get().actions[0].fn()
	h.settle(func() bool { return !h.a.git.busy && h.a.deleteConfirm.Get() != nil })
	want := locales.GitWorktreeRemoveDirtyQuestion(filepath.Base(linked) + " topic")
	if h.a.deleteConfirm.Get().message != want {
		t.Fatalf("a dirty worktree asked %q, want %q", h.a.deleteConfirm.Get().message, want)
	}
	h.a.deleteConfirm.Get().actions[0].fn()
	h.settle(func() bool { return !h.a.git.busy })
	h.settle(func() bool { return !h.a.git.worktrees.loading })
	if _, err := os.Stat(linked); !os.IsNotExist(err) {
		t.Fatalf("forced removal left %q: %v", linked, err)
	}
	if git.Resolve(context.Background(), root, "refs/heads/topic") == "" {
		t.Fatal("forced removal deleted the branch")
	}
}

// A locked checkout needs force twice as git asks, and removing it
// unlocks it rather than leaving a lock that names nothing.
func TestGitWorktreeRemoveLockedAsksAgain(t *testing.T) {
	h, _, linked := worktreeChangesHarness(t)
	gitRun(t, linked, "restore", "--worktree", "--", "a.txt")
	gitRun(t, h.a.git.root, "worktree", "lock", linked)
	h.a.markGitWorktreesStale()
	h.settle(func() bool { return !h.a.git.worktrees.loading })
	worktreeMenu(t, h, linked)

	h.a.deleteConfirm.Get().actions[0].fn()
	h.settle(func() bool { return !h.a.git.busy && h.a.deleteConfirm.Get() != nil })
	want := locales.GitWorktreeRemoveLockedQuestion(filepath.Base(linked) + " topic")
	if h.a.deleteConfirm.Get().message != want {
		t.Fatalf("a locked worktree asked %q, want %q", h.a.deleteConfirm.Get().message, want)
	}
	h.a.deleteConfirm.Get().actions[0].fn()
	h.settle(func() bool { return !h.a.git.busy })
	h.settle(func() bool { return !h.a.git.worktrees.loading })
	if _, err := os.Stat(linked); !os.IsNotExist(err) {
		t.Fatalf("locked removal left %q: %v", linked, err)
	}
}

// A lock can hide Git's dirty-worktree refusal. The force confirmation
// must disclose that both modified and untracked files can be deleted.
func TestGitWorktreeRemoveLockedDirtyWarnsAndCancelPreservesFiles(t *testing.T) {
	root, linked, _ := worktreeRepo(t)
	writeFile(t, linked, "a.txt", "saved change\n")
	writeFile(t, linked, "untracked.txt", "new file\n")
	gitRun(t, root, "worktree", "lock", linked)
	h := newHarness(t, root)
	h.readGit()
	h.showRepositories()
	worktreeMenu(t, h, linked)

	h.a.deleteConfirm.Get().actions[0].fn()
	h.settle(func() bool { return !h.a.git.busy && h.a.deleteConfirm.Get() != nil })
	q := h.a.deleteConfirm.Get()
	want := "“" + filepath.Base(linked) + " topic” is locked. Unlock and remove it? Modified and untracked files in the worktree will be deleted. Its branch stays."
	if q.message != want {
		t.Fatalf("force confirmation = %q, want %q", q.message, want)
	}
	q.actions[1].fn()
	if h.a.deleteConfirm.Get() != nil {
		t.Fatal("cancel did not close the force confirmation")
	}
	for name, want := range map[string]string{"a.txt": "saved change\n", "untracked.txt": "new file\n"} {
		got, err := os.ReadFile(filepath.Join(linked, name))
		if err != nil || string(got) != want {
			t.Fatalf("cancel changed %s: %q, %v", name, got, err)
		}
	}
	if git.Resolve(context.Background(), root, "refs/heads/topic") == "" {
		t.Fatal("cancel removed the branch")
	}
}

// The current checkout and a bare repository are no rows to remove.
func TestGitWorktreeRemoveSkipsTheMainCheckout(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "base\n"})
	h := newHarness(t, root)
	h.readGit()
	h.showRepositories()
	if h.a.deleteConfirm.Get() != nil {
		t.Fatal("asking to remove the repository's own checkout")
	}
	h.a.confirmRemoveGitWorktree(git.Worktree{Path: root, Main: true})
	if h.a.deleteConfirm.Get() != nil {
		t.Fatal("removing the repository's own checkout asked instead of refusing")
	}
}

func (a *App) showWorktreesForTest() {
	a.navigator.Set(navGit)
	a.git.repositoryView.open = true
	// Fold Changes so a checkout's name names only its Worktrees row.
	a.git.changesClosed = true
	bumpGitView(a.git.viewRevision)
}

// The same relative path changed in two checkouts is two diffs: each tab
// key names its checkout, so opening one does not replace the other.
func TestGitWorktreeDiffsKeepTheirCheckout(t *testing.T) {
	h, root, linked := worktreeChangesHarness(t)
	writeFile(t, root, "a.txt", "repository change\n")
	h.a.refreshGit()
	h.settle(func() bool { return !h.a.git.loading })
	h.settle(func() bool {
		workingCopy := h.a.workingCopyAt(linked)
		return workingCopy != nil && !workingCopy.loading && len(workingCopy.changes) == 1
	})

	repositoryChange := git.Change{Path: "a.txt", Index: ' ', Work: 'M'}
	worktreeChange := git.Change{Path: "a.txt", Index: ' ', Work: 'M'}
	repositoryKey := h.a.gitChangeTabKey(root, repositoryChange, false)
	worktreeKey := h.a.gitChangeTabKey(linked, worktreeChange, false)
	if repositoryKey == worktreeKey {
		t.Fatalf("two checkouts share the tab key %q", repositoryKey)
	}
	if !strings.Contains(worktreeKey, linked) {
		t.Fatalf("worktree tab key %q does not name its checkout", worktreeKey)
	}

	h.a.showGitWorkingCopyDiff(root, repositoryChange, false, h.a.focus, sideNone, len(h.a.focus.order), h.a.workingCopyAt(root))
	h.a.showGitWorkingCopyDiff(linked, worktreeChange, false, h.a.focus, sideNone, len(h.a.focus.order), h.a.workingCopyAt(linked))
	h.settle(func() bool {
		return h.a.focus.diffs[repositoryKey] != nil && h.a.focus.diffs[worktreeKey] != nil
	})
	if h.a.focus.diffs[repositoryKey].root != "" && !sameDirectory(h.a.focus.diffs[repositoryKey].root, root) {
		t.Fatalf("the repository's diff is rooted at %q", h.a.focus.diffs[repositoryKey].root)
	}
	if !sameDirectory(h.a.focus.diffs[worktreeKey].root, linked) {
		t.Fatalf("the worktree's diff is rooted at %q", h.a.focus.diffs[worktreeKey].root)
	}
}

// A checkout holding the workspace, or one the window shows, is never
// deleted from under the user.
func TestGitWorktreeRemoveRefusesTheWorkspaceCheckout(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "repo")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "init", "-q", "-b", "main")
	writeFile(t, root, "a.txt", "base\n")
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-qm", "first")
	linked := filepath.Join(root, "inside", "checkout")
	os.MkdirAll(filepath.Join(root, "inside"), 0o700)
	gitRun(t, root, "worktree", "add", "-q", linked, "-b", "topic")
	h := newHarness(t, filepath.Join(root, "inside"))
	h.readGit()
	h.settle(func() bool { return !h.a.git.worktrees.loading })
	if h.a.canRemoveGitWorktree(root) {
		t.Fatal("the repository's own checkout is removable")
	}
	if h.a.canRemoveGitWorktree(filepath.Join(root, "inside")) {
		t.Fatal("the workspace's checkout is removable")
	}
}

// Staging from a worktree's group stages in that checkout's index, not
// the repository's.
func TestGitWorktreeStagesInItsOwnIndex(t *testing.T) {
	h, root, linked := worktreeChangesHarness(t)
	linkedCopy := h.a.workingCopyAt(linked)
	h.a.stageGitChanges(linked, linkedCopy, false, linkedCopy.changes)
	h.settle(func() bool {
		workingCopy := h.a.workingCopyAt(linked)
		return workingCopy != nil && !workingCopy.busy && len(workingCopy.changes) == 1 && workingCopy.changes[0].Index != ' '
	})
	if got := h.a.workingCopyAt(linked).changes[0]; got.Index != 'M' || got.Work != ' ' {
		t.Fatalf("worktree staged state = %+v", got)
	}
	h.a.refreshGit()
	h.settle(func() bool { return !h.a.git.loading })
	if len(h.a.git.changes) != 0 {
		t.Fatalf("staging in the worktree changed the repository's index: %+v", h.a.git.changes)
	}
	if status := git.Resolve(context.Background(), root, "HEAD"); status == "" {
		t.Fatal("repository lost HEAD")
	}
}

func TestChoosingWorktreeRefreshesOnlyThatCheckout(t *testing.T) {
	workspace := t.TempDir()
	alpha := nestedGitRepo(t, filepath.Join(workspace, "alpha"), "alpha.txt", "base\n", "changed\n")
	beta := nestedGitRepo(t, filepath.Join(workspace, "beta"), "beta.txt", "base\n", "changed\n")
	cfg := config.Load(filepath.Join(t.TempDir(), "settings.json"))
	cfg.GitAutoDiscover = true
	h := newHarnessWithConfig(t, workspace, cfg)
	h.a.refreshGitDiscovery()
	h.settle(func() bool {
		alphaCopy := h.a.git.workingCopies[alpha]
		betaCopy := h.a.git.workingCopies[beta]
		return h.a.git.repositoriesLoaded && alphaCopy != nil && betaCopy != nil && !alphaCopy.loading && !betaCopy.loading
	})
	h.a.selectGitRepository(alpha)
	h.settle(func() bool { return h.a.git.root == alpha && !h.a.git.loading && !h.a.git.worktrees.loading })
	betaCopy := h.a.git.workingCopies[beta]
	betaRefreshes := betaCopy.refreshSeq

	linked := filepath.Join(t.TempDir(), "linked")
	gitRun(t, alpha, "worktree", "add", "-q", "-b", "linked", linked)
	h.a.markGitWorktreesStale()
	h.a.syncGitWorktrees()
	h.settle(func() bool { return !h.a.git.worktrees.loading })
	if h.a.workingCopyAt(linked) != nil {
		t.Fatal("a newly listed worktree was scanned before it was chosen")
	}
	h.a.revealGitWorktreeChanges(linked)
	h.settle(func() bool {
		linkedCopy := h.a.workingCopyAt(linked)
		return linkedCopy != nil && !linkedCopy.loading
	})
	if betaCopy.refreshSeq != betaRefreshes {
		t.Fatalf("choosing a worktree refreshed unrelated beta: before=%d after=%d", betaRefreshes, betaCopy.refreshSeq)
	}
}
