package app

import (
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

func TestWhitespaceDiffHidesOnlyWhitespaceChanges(t *testing.T) {
	p := editor.FilePatch{Hunks: []editor.PatchHunk{{
		OldStart: 1, OldLines: 4, NewStart: 1, NewLines: 4,
		Lines: []string{" a", "-b", "+b  ", "-c", "+C", " d"},
	}}}
	filtered := withoutWhitespaceChanges(p)
	d := &editor.DiffState{}
	d.SetPatch(filtered)
	if got := len(d.Hunks()); got != 1 {
		t.Fatalf("filtered hunks = %d, want 1", got)
	}
	h := d.Hunks()[0]
	if h.OldEnd-h.OldStart != 1 || h.NewEnd-h.NewStart != 1 {
		t.Fatalf("filtered hunk = %+v, want one changed line", h)
	}
}

// A commit tab's embedded diffs follow the whitespace preference too,
// as the log's already did.
func TestCommitTabFollowsWhitespacePreference(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "a\n"})
	writeFile(t, root, "a.txt", "a \n")
	gitRun(t, root, "commit", "-qam", "trailing space")

	h := newHarness(t, root)
	h.readGit()
	h.a.cfg.HideWhitespaceChanges = false
	h.a.updateDiffWhitespace()
	h.a.loadHistory(true)
	h.settle(func() bool { return !h.a.git.history.loading })
	cm := h.a.git.history.commits[0]
	h.a.openCommit(cm)
	h.settle(func() bool {
		v := h.a.focus.diffs[commitTab(cm.Hash)]
		return v != nil && !v.commit.loading
	})
	v := h.a.focus.diffs[commitTab(cm.Hash)]
	if len(v.commit.files) != 1 || v.commit.files[0].diff == nil {
		t.Fatalf("commit files %+v", v.commit.files)
	}
	if h.a.diffChangesHidden(v.commit.files[0].diff) {
		t.Fatal("a whitespace change is hidden while the preference is off")
	}

	h.a.cfg.HideWhitespaceChanges = true
	h.a.updateDiffWhitespace()
	if !h.a.diffChangesHidden(v.commit.files[0].diff) {
		t.Fatal("the commit tab kept a whitespace-only change")
	}
	h.a.cfg.HideWhitespaceChanges = false
	h.a.updateDiffWhitespace()
	if h.a.diffChangesHidden(v.commit.files[0].diff) {
		t.Fatal("the commit tab did not restore its whitespace change")
	}
}

func TestBufferWhitespaceDiffDisablesLineSelection(t *testing.T) {
	d := &editor.DiffState{LineSelection: true}
	setBufferDiffWhitespace(d, editor.NewBuffer("a\nb\n"), editor.NewBuffer("a\nb \n"), true)
	if got := len(d.Hunks()); got != 0 {
		t.Fatalf("whitespace-only hunks = %d, want 0", got)
	}
	if d.LineSelection {
		t.Fatal("line selection remains enabled while whitespace changes are hidden")
	}
}

func TestWorkingCopyDiffHonorsHideWhitespaceOnOpen(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "alpha\nbeta\n"})
	writeFile(t, root, "a.txt", "alpha  \nbeta\n")

	h := newHarness(t, root)
	h.a.cfg.HideWhitespaceChanges = true
	h.a.diffWhitespaceHidden = true
	h.readGit()

	if len(h.a.git.changes) == 0 {
		t.Fatal("expected unstaged change")
	}
	ch := h.a.git.changes[0]
	h.a.showGitDiff(ch, false)
	h.settle(func() bool {
		v := h.a.focus.diffs[h.a.focus.active]
		return v != nil && v.state != nil && !v.pending
	})
	v := h.a.focus.diffs[h.a.focus.active]
	if !h.a.diffChangesHidden(v.state) {
		t.Fatalf("working-copy diff kept whitespace-only change on open; hunks = %d", len(v.state.Hunks()))
	}
}

func TestToggleDiffLayoutOverridesExplicitDiffLayout(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "one\n"})
	writeFile(t, root, "a.txt", "two\n")

	h := newHarness(t, root)
	h.readGit()
	h.a.cfg.DiffLayout = "split"
	h.a.cfg.DiffUnified = false
	h.a.showGitDiff(h.a.git.changes[0], false)
	h.settle(func() bool {
		v := h.a.focus.diffs[h.a.focus.active]
		return v != nil && v.state != nil && !v.pending
	})
	v := h.a.focus.diffs[h.a.focus.active]
	if v.state.Layout != editor.DiffSplit {
		t.Fatalf("initial layout = %v, want DiffSplit", v.state.Layout)
	}

	h.a.toggleDiffLayout()
	if v.state.Layout != editor.DiffUnified {
		t.Fatalf("after first toggle layout = %v, want DiffUnified (DiffLayout=%q)", v.state.Layout, h.a.cfg.DiffLayout)
	}
	if h.a.cfg.DiffLayout != "unified" || !h.a.cfg.DiffUnified {
		t.Fatalf("config after toggle: DiffLayout=%q DiffUnified=%v", h.a.cfg.DiffLayout, h.a.cfg.DiffUnified)
	}

	h.a.toggleDiffLayout()
	if v.state.Layout != editor.DiffSplit {
		t.Fatalf("after second toggle layout = %v, want DiffSplit (DiffLayout=%q)", v.state.Layout, h.a.cfg.DiffLayout)
	}
	if h.a.cfg.DiffLayout != "split" || h.a.cfg.DiffUnified {
		t.Fatalf("config after second toggle: DiffLayout=%q DiffUnified=%v", h.a.cfg.DiffLayout, h.a.cfg.DiffUnified)
	}
}

func TestDiffLayoutAutoRespondsToWidth(t *testing.T) {
	h := newHarness(t, t.TempDir())
	h.a.cfg.DiffLayout = "auto"
	h.a.cfg.DiffUnified = false
	if got := h.a.resolveDiffLayout(600); got != editor.DiffUnified {
		t.Fatalf("narrow auto layout = %v, want DiffUnified", got)
	}
	if got := h.a.resolveDiffLayout(900); got != editor.DiffSplit {
		t.Fatalf("wide auto layout = %v, want DiffSplit", got)
	}
}

func TestDiffConnectorsDefaultEnabledAndConfigurable(t *testing.T) {
	h := newHarness(t, t.TempDir())
	d := &editor.DiffState{}
	h.a.applyDiffPrefs(d)
	if !d.Connectors {
		t.Fatal("Connectors should default to enabled")
	}
	h.a.cfg.DiffNoConnectors = true
	h.a.applyDiffPrefs(d)
	if d.Connectors {
		t.Fatal("Connectors should be disabled when DiffNoConnectors is true")
	}
}
