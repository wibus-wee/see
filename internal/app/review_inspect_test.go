package app

import (
	"path/filepath"
	"testing"

	"see/internal/git"
	"see/internal/prreview"
	"see/internal/workspace"
)

func TestReviewSourceRequiresExactLocalBlob(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.go": "package a\n\nfunc A() {}\n"})
	ctx := t.Context()
	head := git.Head(ctx, root)
	for _, tc := range []struct {
		path, sha string
		line      int
		want      bool
	}{{"a.go", head, 3, true}, {"a.go", head, 4, false}, {"../a.go", head, 1, false}, {"a.go", "deadbeef", 1, false}} {
		if _, _, ok := matchingReviewSource(ctx, root, tc.sha, tc.path, tc.line); ok != tc.want {
			t.Fatalf("%+v got %t", tc, ok)
		}
	}
	writeFile(t, root, "a.go", "package b\n\nfunc B() {}\n")
	if _, _, ok := matchingReviewSource(ctx, root, head, "a.go", 3); ok {
		t.Fatal("accepted different worktree bytes")
	}
}

func TestInspectReviewSourceRetainsReviewAndProtectsDirtyBuffer(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "first\nsecond\n"})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	source := workspace.DiskSpelling(h.a.docPath(filepath.Join(root, "a.txt")))
	g := h.a.focus
	v := &pullRequestReview{root: root, key: diffTabPrefix + "pr-review:" + root, review: &prreview.Review{HeadSHA: git.Head(t.Context(), root)}}
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	g.diffs[v.key] = &gitDiffTab{review: v}
	g.addTab(v.key, len(g.order))
	h.a.activateIn(g, v.key)
	h.a.inspectPRCallers(g, v, "a.txt", 2)
	h.settle(func() bool { return g.active == source || v.msg != "" })
	if g.active != source || h.a.activeEditor().CursorPos().Line != 1 || !g.has(v.key) {
		t.Fatalf("source not reached from retained review: %q %q", g.active, v.msg)
	}
	d := h.a.docs[source]
	d.buf.Set("edited")
	h.a.activateIn(g, v.key)
	h.a.inspectPRCallers(g, v, "a.txt", 2)
	h.settle(func() bool { return v.msg != "" })
	if g.active != v.key || d.buf.String() != "edited" {
		t.Fatal("dirty source opened or overwritten")
	}
}
