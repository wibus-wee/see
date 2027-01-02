package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/config"
	"see/internal/github"
	"see/internal/reviewstate"
	"see/locales"
)

func TestPRRightSidebarInspectorJumpToSourceAndOneSidedDiffLayout(t *testing.T) {
	isolatePRStateHome(t)
	root := gitRepo(t, map[string]string{
		"pkg/sub/mod.go": "package sub\n\nfunc Old() {}\n\nfunc Target() {\n\tprintln(42)\n}\n",
	})
	h := newHarnessSized(t, root, &config.Config{ConfirmClose: true}, 1360, 860)
	h.a.trust()

	// Normal workspace starts with right sidebar closed.
	if h.a.rightSidebarShown() {
		t.Fatal("expected right sidebar closed before opening a PR review")
	}

	patch := strings.Join([]string{
		"diff --git a/pkg/sub/added.go b/pkg/sub/added.go",
		"new file mode 100644",
		"--- /dev/null",
		"+++ b/pkg/sub/added.go",
		"@@ -0,0 +1,3 @@",
		"+package sub",
		"+",
		"+func Added() {}",
		"diff --git a/pkg/sub/mod.go b/pkg/sub/mod.go",
		"--- a/pkg/sub/mod.go",
		"+++ b/pkg/sub/mod.go",
		"@@ -5,3 +5,3 @@",
		" func Target() {",
		"-\tprintln(1)",
		"+\tprintln(42)",
		" }",
		"",
	}, "\n")
	files, err := reviewFiles("full", patch)
	if err != nil {
		t.Fatal(err)
	}
	commitFiles, err := reviewFiles("commit:c1", patch)
	if err != nil {
		t.Fatal(err)
	}

	key := diffTabPrefix + "pr-inspector-test"
	v := &pullRequestReview{
		root: root,
		key:  key,
		repo: github.RepoRef{Host: "github.com", Owner: "wibus-wee", Name: "see"},
		review: &github.Review{
			Repo:           github.RepoRef{Host: "github.com", Owner: "wibus-wee", Name: "see"},
			Number:         5619,
			Title:          "Polish PR review inspector and jumps",
			Body:           "## Summary\n\nImproves **PR review** right-sidebar navigation.",
			URL:            "https://github.com/wibus-wee/see/pull/5619",
			State:          "OPEN",
			Author:         "alice",
			BaseRefName:    "main",
			HeadRefName:    "fix/pr-ui",
			HeadSHA:        "head5619",
			ReviewDecision: github.ReviewDecisionApproved,
			CheckState:     github.CheckStateSuccess,
			Commits:        []github.PRCommit{{SHA: "c1abcdef", Subject: "feat: initial pass"}},
			Threads: []github.Thread{{
				ID:       "t-mod",
				Path:     "pkg/sub/mod.go",
				Line:     6,
				DiffSide: "RIGHT",
				Comments: []github.Comment{{Author: struct{ Login string }{Login: "bob"}, Body: "Check Target line"}},
			}},
		},
		scopes:      [2][]reviewFile{files, nil},
		commitFiles: map[string][]reviewFile{"c1abcdef": commitFiles},
		state: reviewstate.State{
			Viewed: map[string]string{},
			Drafts: []reviewstate.Draft{{
				ID: "dr-1", HeadSHA: "head5619", Path: "pkg/sub/mod.go", Line: 6, Side: "RIGHT", Body: "Local draft note",
			}},
		},
	}

	g := h.a.focus
	g.diffs = map[string]*gitDiffTab{key: {name: "PR #5619", review: v}}
	g.addTab(key, len(g.order))
	h.a.activateIn(g, key)
	h.tt.Frame()

	// 1. Right sidebar auto-shows for loaded PR tab, and toggleRightSidebar hides/re-shows it cleanly.
	if !h.a.rightSidebarShown() {
		t.Fatal("expected right sidebar to auto-show PR inspector when PR tab is focused")
	}
	h.a.toggleRightSidebar()
	h.tt.Frame()
	if h.a.rightSidebarShown() || !v.inspectorHidden {
		t.Fatal("toggleRightSidebar did not hide PR inspector")
	}
	if err := h.tt.Click(prText("prChangedFiles")); err != nil {
		t.Fatalf("click reopen inspector pill in PR header: %v", err)
	}
	h.tt.Frame()
	if !h.a.rightSidebarShown() || v.inspectorHidden {
		t.Fatal("reopen inspector pill did not restore PR right sidebar")
	}

	// 2. Auto diff layout renders pure-added files Unified while keeping modified files Split in wide panes.
	if v.scopes[0][0].diff == nil || v.scopes[0][1].diff == nil {
		t.Fatal("expected PR file DiffStates to be initialized")
	}
	if v.scopes[0][0].diff.Layout != editor.DiffUnified {
		t.Fatalf("pure-added file layout = %v, want DiffUnified in auto mode", v.scopes[0][0].diff.Layout)
	}
	if v.scopes[0][1].diff.Layout != editor.DiffSplit {
		t.Fatalf("modified file layout = %v, want DiffSplit in wide pane", v.scopes[0][1].diff.Layout)
	}

	// 3. Flat list / Tree view toggle in Right Sidebar Changed Files.
	if err := h.tt.Click(locales.MsgListView()); err != nil {
		t.Fatalf("click flat list toggle: %v", err)
	}
	h.tt.Frame()
	if !v.flatFiles {
		t.Fatal("expected flatFiles=true after clicking list view toggle")
	}
	if err := h.tt.Click("pkg/sub/mod.go"); err != nil {
		t.Fatalf("click file in flat list: %v", err)
	}
	h.tt.Frame()
	if v.selected != "pkg/sub/mod.go" {
		t.Fatalf("selected = %q, want pkg/sub/mod.go", v.selected)
	}

	// 4. Overview tab renders Markdown PR description & lets user select commit, then Discussions tab jumps back to full PR thread.
	h.a.setPRInspectorTab(v, prInspectorTabOverview)
	h.tt.Frame()
	if !h.tt.HasText("Summary") {
		t.Fatalf("PR description markdown missing from Overview inspector: %v", h.tt.Texts())
	}
	if err := h.tt.Click("c1abcde feat: initial pass"); err != nil {
		t.Fatalf("click commit in Overview inspector: %v", err)
	}
	h.tt.Frame()
	if v.commitIndex != 1 {
		t.Fatalf("commitIndex = %d, want 1", v.commitIndex)
	}

	// Mark mod.go viewed in full PR scope, switch back to commit 1, and enable unviewedOnly;
	// jumping to the thread from Discussions tab must reset commitIndex to 0, clear unviewedOnly, and expand t-mod.
	v.commitIndex = 0
	h.a.setPRFileViewed(v, v.scopes[0][1], true, false)
	v.commitIndex = 1
	v.unviewedOnly = true
	h.a.setPRInspectorTab(v, prInspectorTabDiscussions)
	h.tt.Frame()
	if err := h.tt.Click("Check Target line"); err != nil {
		t.Fatalf("click thread card in Discussions inspector: %v", err)
	}
	h.tt.Frame()
	if v.commitIndex != 0 || v.unviewedOnly || !v.expanded["t-mod"] || v.selected != "pkg/sub/mod.go" {
		t.Fatalf("thread jump from inspector did not reveal thread: commit=%d unviewedOnly=%v expanded=%v selected=%q",
			v.commitIndex, v.unviewedOnly, v.expanded["t-mod"], v.selected)
	}

	// 5. Jump to local source (F4 / 'o' / jumpToDiffSource) opens local pkg/sub/mod.go at changed line 6 (0-based line 5),
	// and switching focus to the code tab hides the auto-opened PR right sidebar.
	if !h.a.jumpToDiffSource() {
		t.Fatal("jumpToDiffSource returned false for local PR file")
	}
	wantAbs := filepath.Join(root, "pkg", "sub", "mod.go")
	h.settle(func() bool { return g.active == wantAbs && g.eds[wantAbs] != nil })
	if got := g.eds[wantAbs].CursorPos().Line; got != 5 {
		t.Fatalf("jumped cursor line = %d, want 5", got)
	}
	if h.a.rightSidebarShown() {
		t.Fatal("expected auto-opened PR right sidebar to close when switching back to a regular code tab")
	}
}
