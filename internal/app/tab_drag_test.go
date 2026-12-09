package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/internal/git"
)

// A commit page dropped into another group moves after the pass that
// reports the drop, not while both groups are still building it.
func TestCommitTabDropIntoAnotherGroup(t *testing.T) {
	root := historyRepo(t)
	h := newHarness(t, root)
	h.readGit()
	h.a.loadHistory(true)
	h.settle(func() bool { return !h.a.git.history.loading })
	commit := func(subject string) git.Commit {
		t.Helper()
		for _, cm := range h.a.git.history.commits {
			if cm.Subject == subject {
				return cm
			}
		}
		t.Fatalf("no commit %q", subject)
		return git.Commit{}
	}
	moved, targetCommit := commit("Add A"), commit("Merge side")

	h.open("a.go")
	left := h.a.focus
	h.a.openCommit(moved)
	h.settle(func() bool {
		v := left.diffs[commitTab(moved.Hash)]
		return v != nil && !v.commit.loading
	})
	right := h.a.splitBeside(left, sideRight)
	h.a.setFocusedGroup(right)
	h.a.openCommit(targetCommit)
	h.settle(func() bool {
		v := right.diffs[commitTab(targetCommit.Hash)]
		return v != nil && !v.commit.loading
	})
	h.tt.Frame()

	tab := func(name string) ui.AccessInfo {
		t.Helper()
		for _, access := range h.tt.AccessAll() {
			if access.Role == ui.RoleTab && strings.Contains(access.Name, name) {
				return access
			}
		}
		t.Fatalf("the commit tab %q is missing: %v", name, h.tt.AccessAll())
		return ui.AccessInfo{}
	}
	source, target := tab("Add A"), tab("Merge side")
	x := target.Bounds.X + target.Bounds.W/2
	y := float32(400)
	h.tt.Press(ui.Point{X: source.Bounds.X + source.Bounds.W/2, Y: source.Bounds.Y + source.Bounds.H/2}, 0)
	h.tt.MoveTo(ui.Point{X: x, Y: y})
	h.tt.Release(ui.Point{X: x, Y: y})
	h.settle(func() bool { return right.has(commitTab(moved.Hash)) })
	h.tt.Frame()

	if left.has(commitTab(moved.Hash)) || !right.has(commitTab(moved.Hash)) {
		t.Fatalf("moved tab left=%v right=%v", left.has(commitTab(moved.Hash)), right.has(commitTab(moved.Hash)))
	}
}
