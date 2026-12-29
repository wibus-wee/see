package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

func TestCompareWithPreviousVersionSmartTarget(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.go": "package p\nfunc a() int { return 1 }\n"})
	writeFile(t, root, "a.go", "package p\nfunc a() int { return 2 }\n")
	gitRun(t, root, "add", "a.go")
	gitRun(t, root, "commit", "-qm", "second version")
	headHash := strings.TrimSpace(gitOutput(t, root, "rev-parse", "HEAD"))
	prevHash := strings.TrimSpace(gitOutput(t, root, "rev-parse", "HEAD~1"))

	h := newHarness(t, root)
	h.readGit()
	abs := filepath.Join(root, "a.go")
	d := h.open("a.go")

	// Matches HEAD -> should compare with previous commit (HEAD~1).
	h.a.compareWithPreviousVersion()
	revKey := revisionPrefix + abs
	h.settle(func() bool {
		v := h.a.focus.diffs[revKey]
		return v != nil && v.revision != nil && !v.revision.loading && v.revision.selected >= 0
	})
	rv := h.a.focus.diffs[revKey].revision
	if got := rv.commits[rv.selected].Hash; got != prevHash {
		t.Fatalf("when matching HEAD compared with %s, want prev %s", got, prevHash)
	}

	// Local edit -> should compare with HEAD.
	h.a.activateIn(h.a.focus, abs)
	d.buf.Set("package p\nfunc a() int { return 99 }\n")
	h.a.compareWithPreviousVersion()
	h.settle(func() bool {
		v := h.a.focus.diffs[revKey]
		return v != nil && v.revision != nil && !v.revision.loading && v.revision.selected >= 0 && v.revision.commits[v.revision.selected].Hash == headHash
	})
	if got := rv.commits[rv.selected].Hash; got != headHash {
		t.Fatalf("with local edit compared with %s, want HEAD %s", got, headHash)
	}
}

func TestShowSelectionHistoryLoadsEntriesAndDiff(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.go": "package p\n\nfunc a() int {\n\treturn 1\n}\n"})
	writeFile(t, root, "a.go", "package p\n\nfunc a() int {\n\treturn 2\n}\n")
	gitRun(t, root, "add", "a.go")
	gitRun(t, root, "commit", "-qm", "update return")

	h := newHarness(t, root)
	h.readGit()
	d := h.open("a.go")
	st := h.a.activeEditor()
	start := d.buf.Offset(editor.Pos{Line: 2, Col: 0})
	end := d.buf.Offset(editor.Pos{Line: 4, Col: 1})
	st.Select(start, end)

	h.a.showSelectionHistory()
	selKey := selectionHistoryPrefix + d.path
	h.settle(func() bool {
		v := h.a.focus.diffs[selKey]
		return v != nil && v.selectionHistory != nil && !v.selectionHistory.loading && len(v.selectionHistory.entries) == 2
	})
	sv := h.a.focus.diffs[selKey].selectionHistory
	if sv.diff == nil || len(sv.diff.Hunks()) == 0 {
		t.Fatalf("selection history diff missing hunks: %+v", sv.diff)
	}
}
