package app

import (
	"see/internal/config"
	"see/internal/prreview"
	"see/internal/reviewstate"
	"see/locales"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestReviewDoesNotStartGitHubBeforeTrust(t *testing.T) {
	h := newHarness(t, t.TempDir())
	h.a.openPullRequestReview()
	if !h.a.trustAsk || h.a.afterTrust == nil || len(h.a.focus.diffs) != 0 {
		t.Fatal("untrusted checkout opened a review")
	}
}
func TestReviewRetainsOldHeadDraftInsteadOfSubmitting(t *testing.T) {
	root := t.TempDir()
	a := &App{root: root, cfg: &config.Config{Trusted: []string{root}}}
	v := &pullRequestReview{event: "APPROVE", review: &prreview.Review{HeadSHA: "new"}, state: reviewstate.State{Drafts: []reviewstate.Draft{{HeadSHA: "old"}}}}
	a.submitPullRequestReview(v)
	if v.busy || v.msg == "" || len(v.state.Drafts) != 1 {
		t.Fatal("stale draft lost or submitted")
	}
}

func TestReviewAnchorValidatesSideInFullPatch(t *testing.T) {
	files, e := reviewFiles("full", "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -8,2 +8,1 @@\n context\n-deletion\n")
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		side string
		line int
		ok   bool
	}{{"LEFT", 9, true}, {"RIGHT", 9, false}, {"RIGHT", 8, true}, {"LEFT", 7, false}} {
		if reviewAnchorExists(files, reviewstate.Draft{Path: "x", Side: tc.side, Line: tc.line}) != tc.ok {
			t.Errorf("unexpected anchor validity %+v", tc)
		}
	}
}

func TestReviewWorkspaceSwitchesScopeAndSavesInlineDraft(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("AppData", home)
	h := newHarness(t, "")
	g := h.a.focus
	key := diffTabPrefix + "pr-test"
	patch := "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1 @@\n-old value\n+new value\n"
	files, e := reviewFiles("full", patch)
	if e != nil {
		t.Fatal(e)
	}
	v := &pullRequestReview{key: key, scope: 1, review: &prreview.Review{URL: "https://example.test/o/r/pull/1", Number: 1, HeadSHA: "head", PreviousSHA: "before", State: "OPEN"}, scopes: [2][]reviewFile{files, nil}}
	g.diffs = map[string]*gitDiffTab{key: {name: "PR", review: v}}
	g.addTab(key, len(g.order))
	h.a.activateIn(g, key)
	h.tt.Frame()
	if err := h.tt.Click(prText("prScope")); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if err := h.tt.Click(prText("prFull")); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if v.scope != 0 {
		t.Fatal("full scope not selected")
	}
	if err := h.tt.Click("new value"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if v.anchor.Line != 1 || v.anchor.Side != "RIGHT" {
		t.Fatalf("selected anchor: %+v", v.anchor)
	}
	if err := h.tt.Click(prText("prDraftHint")); err != nil {
		t.Fatal(err)
	}
	h.tt.Type("Please clarify")
	h.tt.Frame()
	if err := h.tt.Click(prText("prSaveDraft")); err != nil {
		t.Fatal(err)
	}
	saved, e := reviewstate.Load(v.review.URL, "1")
	if e != nil || len(saved.Drafts) != 1 || saved.Drafts[0].HeadSHA != "head" || saved.Drafts[0].Path != "x" {
		t.Fatalf("saved: %+v, %v", saved, e)
	}
}

func TestReviewFileFilterRevealsFoldedPathWithoutLosingFold(t *testing.T) {
	h := newHarness(t, "")
	g := h.a.focus
	key := diffTabPrefix + "rail"
	root := "internal/pipe"
	name := root + "/worker.go"
	files := []reviewFile{{path: name}, {path: root + "/worker_test.go"}}
	v := &pullRequestReview{key: key, review: &prreview.Review{Number: 1, State: "OPEN"}, scopes: [2][]reviewFile{files, nil}}
	g.diffs = map[string]*gitDiffTab{key: {name: "PR", review: v}}
	g.addTab(key, len(g.order))
	h.a.activateIn(g, key)
	h.tt.Frame()
	if err := h.tt.Click(root); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if !v.folderClosed[root] {
		t.Fatal("compact directory did not fold")
	}
	if err := h.tt.Click(locales.CommandFilterFiles()); err != nil {
		t.Fatal(err)
	}
	h.tt.Type("_TEST.go")
	h.tt.Frame()
	if _, ok := h.tt.Find("worker_test.go"); !ok {
		t.Fatal("matching file hidden inside folded directory")
	}
	if _, ok := h.tt.Find("worker.go"); ok {
		t.Fatal("nonmatching file still in navigator")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if _, ok := h.tt.Find("worker_test.go"); ok {
		t.Fatal("clearing filter lost directory fold")
	}
}
