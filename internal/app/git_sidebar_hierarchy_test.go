package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/locales"
)

// The Git navigator's folds narrow by one step per level: Changes holds
// each checkout, a checkout holds its sections, and a section holds its
// files. A regression here once left a checkout wider than the Changes
// head that folds it.
func TestGitFoldRowsNestInsideTheirParents(t *testing.T) {
	h, root, linked := worktreeChangesHarness(t)
	worktree := filepath.Base(linked) + " topic"
	if err := h.tt.Click(worktree); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()

	button := func(name string) ui.AccessInfo {
		t.Helper()
		info, ok := h.tt.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Fatalf("no button named %q among %v", name, h.tt.AccessAll())
		}
		return info
	}
	changes := button(locales.MsgChanges())
	checkout := button(h.a.gitRepositoryLabel(root))
	second := button(worktree)
	section := button(locales.MsgUnstagedChanges())

	if changes.Bounds.X != gitFoldInset(0) {
		t.Errorf("Changes starts at %v, want %v", changes.Bounds.X, gitFoldInset(0))
	}
	if checkout.Bounds.X != gitFoldInset(1) || second.Bounds.X != gitFoldInset(1) {
		t.Errorf("checkouts start at %v and %v, want %v", checkout.Bounds.X, second.Bounds.X, gitFoldInset(1))
	}
	if section.Bounds.X != gitFoldInset(2) {
		t.Errorf("a checkout's section starts at %v, want %v", section.Bounds.X, gitFoldInset(2))
	}
	if !(changes.Bounds.X < checkout.Bounds.X && checkout.Bounds.X < section.Bounds.X) {
		t.Fatalf("folds do not nest: Changes %v, checkout %v, section %v",
			changes.Bounds.X, checkout.Bounds.X, section.Bounds.X)
	}

	// A head's actions stand on the head's own line, inside its row: the
	// strip they share, not rows of their own.
	rowRight := checkout.Bounds.X + checkout.Bounds.W
	for _, name := range []string{locales.MsgStageAllChanges(), locales.MsgDiscardAllChanges()} {
		action := button(name)
		if abs(center(action)-center(section)) > 0.5 {
			t.Errorf("%q stands at %v, off the section's line %v", name, center(action), center(section))
		}
		if action.Bounds.X < section.Bounds.X || action.Bounds.X+action.Bounds.W > rowRight {
			t.Errorf("%q stands outside its section's row: action %v, row %v..%v", name, action.Bounds, section.Bounds.X, rowRight)
		}
	}
}

// Without checkouts to group, sections still step in from Changes and
// their files step in from them.
func TestGitChangesFilesStepInFromTheirSection(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "a\n"})
	writeFile(t, root, "a.txt", "changed\n")
	h := newHarness(t, root)
	h.readGit()
	h.a.navigator.Set(navGit)
	h.a.git.historyClosed = true
	h.tt.Frame()

	for _, want := range []struct {
		name string
		x    float32
	}{
		{locales.MsgChanges(), gitFoldInset(0)},
		{locales.MsgUnstagedChanges(), gitFoldInset(1)},
	} {
		info, ok := h.tt.AccessByRole(ui.RoleButton, want.name)
		if !ok {
			t.Fatalf("no button named %q among %v", want.name, h.tt.AccessAll())
		}
		if info.Bounds.X != want.x {
			t.Errorf("%q starts at %v, want %v", want.name, info.Bounds.X, want.x)
		}
	}
	file, ok := h.tt.AccessByRole(ui.RoleButton, "Unstaged diff: a.txt")
	if !ok {
		t.Fatalf("no changed file row among %v", h.tt.AccessAll())
	}
	section, _ := h.tt.AccessByRole(ui.RoleButton, locales.MsgUnstagedChanges())
	if file.Bounds.X <= section.Bounds.X {
		t.Errorf("a file starts at %v, not inside its section at %v", file.Bounds.X, section.Bounds.X)
	}
}

// Under a repository, the rows its folds hold — branches, tags, worktrees
// — step in and stop at the sidebar's inset, so their selection never runs
// wider than the fold above them.
func TestGitRepositoryRowsFoldInsideTheirSection(t *testing.T) {
	root, _, _ := worktreeRepo(t)
	h := newHarness(t, root)
	h.readGit()
	h.showRepositories()

	button := func(name string) ui.AccessInfo {
		t.Helper()
		info, ok := h.tt.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Fatalf("no button named %q among %v", name, h.tt.AccessAll())
		}
		return info
	}
	checkout := button(h.a.gitRepositoryLabel(root))
	branches := button(locales.GitRepositoryBranches())
	branch := button(locales.GitCurrentBranch("main"))
	worktrees := button(locales.GitRepositoryWorktrees())
	worktree := button(h.a.gitRepositoryLabel(root) + " main")

	for _, want := range []struct {
		name string
		info ui.AccessInfo
		x    float32
	}{
		{locales.GitRepositoryBranches(), branches, gitFoldInset(1)},
		{locales.GitCurrentBranch("main"), branch, gitFoldRowInset(1)},
		{locales.GitRepositoryWorktrees(), worktrees, gitFoldInset(1)},
		{"the repository's own worktree", worktree, gitFoldRowInset(1)},
	} {
		if want.info.Bounds.X != want.x {
			t.Errorf("%q starts at %v, want %v", want.name, want.info.Bounds.X, want.x)
		}
	}
	right := checkout.Bounds.X + checkout.Bounds.W
	for _, leaf := range []ui.AccessInfo{branch, worktree} {
		if leaf.Bounds.X <= branches.Bounds.X {
			t.Errorf("a leaf starts at %v, not inside its section at %v", leaf.Bounds.X, branches.Bounds.X)
		}
		if leaf.Bounds.X+leaf.Bounds.W != right {
			t.Errorf("a leaf ends at %v, want the sidebar's inset %v", leaf.Bounds.X+leaf.Bounds.W, right)
		}
	}
	if branch.Bounds.W >= branches.Bounds.W {
		t.Errorf("a branch row is %v wide, not narrower than its section's %v", branch.Bounds.W, branches.Bounds.W)
	}
}

func center(info ui.AccessInfo) float32 {
	return info.Bounds.Y + info.Bounds.H/2
}

// The History head breathes under the split's divider, and its first
// commit under the head: without the room, the head's row started on the
// divider's line and the 40px rows read cramped against it.
func TestGitHistoryBreathesUnderTheDivider(t *testing.T) {
	h := newHarness(t, historyRepo(t))
	h.readGit()
	h.a.navigator.Set(navGit)
	h.tt.Frame()
	h.settle(func() bool { return !h.a.git.history.loading })

	var divider ui.AccessInfo
	found := false
	for _, access := range h.tt.AccessAll() {
		if access.Role == ui.RoleSplitter && access.Bounds.W > 100 && access.Bounds.H <= 6 {
			divider, found = access, true
			break
		}
	}
	if !found {
		t.Fatalf("the split's divider is missing: %v", h.tt.AccessAll())
	}
	head, ok := h.tt.AccessByRole(ui.RoleButton, locales.MsgHistory())
	if !ok {
		t.Fatalf("the History head is missing: %v", h.tt.AccessAll())
	}
	// The splitter's bounds are its drag grip, which spans past the 1
	// DIP line it drags by (grip − 1)/2 on either side; the line is what
	// the head stands under.
	gripOverhang := (divider.Bounds.H - 1) / 2
	gap := head.Bounds.Y - (divider.Bounds.Y + divider.Bounds.H - gripOverhang)
	if gap < gitSidebarSectionTop {
		t.Errorf("the History head starts %v under the divider, want at least %v", gap, gitSidebarSectionTop)
	}
	first, ok := h.tt.AccessByRole(ui.RoleListItem, "Merge side")
	if !ok {
		t.Fatalf("the first commit row is missing: %v", h.tt.AccessAll())
	}
	under := first.Bounds.Y - (head.Bounds.Y + head.Bounds.H)
	if under < gitSidebarSectionListTop {
		t.Errorf("the first commit starts %v under the head, want at least %v", under, gitSidebarSectionListTop)
	}
}
