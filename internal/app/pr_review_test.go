package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"see/internal/config"
	"see/internal/github"
	"see/internal/reviewstate"
	"see/locales"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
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
	v := &pullRequestReview{event: "APPROVE", review: &github.Review{HeadSHA: "new"}, state: reviewstate.State{Drafts: []reviewstate.Draft{{HeadSHA: "old"}}}}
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
	v := &pullRequestReview{key: key, scope: 1, review: &github.Review{URL: "https://example.test/o/r/pull/1", Number: 1, HeadSHA: "head", PreviousSHA: "before", State: "OPEN"}, scopes: [2][]reviewFile{files, nil}}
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
	if v.scopes[0][0].diff == nil || v.scopes[0][0].diff.OnGutterButton == nil {
		t.Fatal("PR file did not initialize native DiffState with gutter comment callback")
	}
	v.scopes[0][0].diff.OnGutterButton(editor.DiffLineRange{Side: editor.DiffNew, Start: 0, End: 0})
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
	h.settle(func() bool { return h.a.reviewStateSaves == 0 })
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
	v := &pullRequestReview{key: key, review: &github.Review{Number: 1, State: "OPEN"}, scopes: [2][]reviewFile{files, nil}}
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

func isolatePRStateHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("AppData", home)
}

func stubPRReview(
	t *testing.T,
	load func(context.Context, string, int) (*github.Review, error),
	submit func(context.Context, *github.Review, string, string, []github.Draft) error,
	setResolved func(context.Context, *github.Review, string, bool) error,
) {
	t.Helper()
	origLoad, origSubmit, origSetResolved := prReviewLoad, prReviewSubmit, prReviewSetResolved
	if load != nil {
		prReviewLoad = load
	}
	if submit != nil {
		prReviewSubmit = submit
	}
	if setResolved != nil {
		prReviewSetResolved = setResolved
	}
	t.Cleanup(func() {
		prReviewLoad = origLoad
		prReviewSubmit = origSubmit
		prReviewSetResolved = origSetResolved
	})
}

const samplePRPatch = "diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -1,2 +1,2 @@\n-old value\n+new value\n keep\n"

func TestOpenPullRequestReviewCreatesAndReusesTab(t *testing.T) {
	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.trust()

	var loadCalls int
	stubPRReview(t, func(_ context.Context, dir string, number int) (*github.Review, error) {
		loadCalls++
		return &github.Review{
			Number:      7,
			Title:       "Refactor parser",
			URL:         "https://example.test/o/r/pull/7",
			HeadSHA:     "head7",
			State:       "OPEN",
			Author:      "alice",
			BaseRefName: "main",
			HeadRefName: "feat/parser",
			Diff:        samplePRPatch,
		}, nil
	}, nil, nil)

	h.a.openPullRequestReview()
	key := diffTabPrefix + "pr-review:" + h.a.root
	tab := h.a.focus.diffs[key]
	if tab == nil || tab.review == nil {
		t.Fatal("openPullRequestReview did not create review tab")
	}
	v := tab.review
	h.settle(func() bool { return !v.busy })
	if loadCalls != 1 || v.review == nil || v.review.Number != 7 {
		t.Fatalf("after first open: loadCalls=%d review=%+v", loadCalls, v.review)
	}

	// Open another tab, then call openPullRequestReview again: must reuse existing tab without reloading.
	otherKey := diffTabPrefix + "other"
	h.a.focus.diffs[otherKey] = &gitDiffTab{name: "Other"}
	h.a.focus.addTab(otherKey, len(h.a.focus.order))
	h.a.activateIn(h.a.focus, otherKey)

	h.a.openPullRequestReview()
	if h.a.focus.active != key {
		t.Fatalf("active tab = %q, want reused %q", h.a.focus.active, key)
	}
	if loadCalls != 1 {
		t.Fatalf("expected tab reuse without extra load, got %d loads", loadCalls)
	}
}

func TestLoadPullRequestReviewValidationScopeErrorAndCancel(t *testing.T) {
	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.trust()

	v := &pullRequestReview{root: root, key: diffTabPrefix + "pr-load"}

	// Invalid PR numbers are rejected synchronously without invoking prReviewLoad.
	var calls int
	stubPRReview(t, func(context.Context, string, int) (*github.Review, error) {
		calls++
		return nil, errors.New("should not run")
	}, nil, nil)
	for _, bad := range []string{"abc", "0", "-4", "#0"} {
		v.numberText = bad
		v.msg = ""
		h.a.loadPullRequestReview(v)
		if v.busy || v.msg != locales.PrPositiveNumber() || calls != 0 {
			t.Fatalf("numberText=%q: busy=%v msg=%q calls=%d", bad, v.busy, v.msg, calls)
		}
	}

	// Interval scope selected when PreviousSHA is present and IntervalError is empty.
	var gotNumber int
	stubPRReview(t, func(_ context.Context, _ string, number int) (*github.Review, error) {
		gotNumber = number
		return &github.Review{
			Number:       42,
			URL:          "https://example.test/o/r/pull/42",
			HeadSHA:      "head42",
			PreviousSHA:  "prev42",
			State:        "OPEN",
			Diff:         samplePRPatch,
			IntervalDiff: samplePRPatch,
		}, nil
	}, nil, nil)
	v.numberText = "#42"
	h.a.loadPullRequestReview(v)
	h.settle(func() bool { return !v.busy })
	if gotNumber != 42 || v.scope != 1 || v.msg != "" || v.numberText != "42" {
		t.Fatalf("interval load: gotNumber=%d scope=%d msg=%q numberText=%q", gotNumber, v.scope, v.msg, v.numberText)
	}

	// Interval error falls back to full scope and surfaces IntervalError in msg.
	stubPRReview(t, func(context.Context, string, int) (*github.Review, error) {
		return &github.Review{
			Number:        43,
			URL:           "https://example.test/o/r/pull/43",
			HeadSHA:       "head43",
			PreviousSHA:   "prev43",
			IntervalError: "previous commit unavailable",
			State:         "OPEN",
			Diff:          samplePRPatch,
		}, nil
	}, nil, nil)
	v.numberText = "43"
	h.a.loadPullRequestReview(v)
	h.settle(func() bool { return !v.busy })
	if v.scope != 0 || v.msg != "previous commit unavailable" {
		t.Fatalf("interval error fallback: scope=%d msg=%q", v.scope, v.msg)
	}

	// Async load error displays error message and clears busy.
	stubPRReview(t, func(context.Context, string, int) (*github.Review, error) {
		return nil, errors.New("gh api failed")
	}, nil, nil)
	v.numberText = "44"
	h.a.loadPullRequestReview(v)
	h.settle(func() bool { return !v.busy })
	if v.msg != "gh api failed" {
		t.Fatalf("async error msg = %q, want %q", v.msg, "gh api failed")
	}

	// Starting a second load cancels the first load's context and ignores its late result.
	firstStarted := make(chan struct{})
	firstCancelled := make(chan struct{})
	releaseFirst := make(chan struct{})
	var mu sync.Mutex
	loadCount := 0
	stubPRReview(t, func(ctx context.Context, _ string, number int) (*github.Review, error) {
		mu.Lock()
		loadCount++
		n := loadCount
		mu.Unlock()
		if n == 1 {
			close(firstStarted)
			<-ctx.Done()
			close(firstCancelled)
			<-releaseFirst
			return &github.Review{Number: 100, URL: "https://example.test/o/r/pull/100", HeadSHA: "stale"}, nil
		}
		return &github.Review{
			Number:  200,
			URL:     "https://example.test/o/r/pull/200",
			HeadSHA: "fresh",
			State:   "OPEN",
			Diff:    samplePRPatch,
		}, nil
	}, nil, nil)

	v.numberText = "100"
	h.a.loadPullRequestReview(v)
	<-firstStarted
	v.numberText = "200"
	h.a.loadPullRequestReview(v)
	<-firstCancelled
	close(releaseFirst)
	h.settle(func() bool { return !v.busy && v.review != nil && v.review.Number == 200 })
	if v.review.Number != 200 || v.review.HeadSHA != "fresh" {
		t.Fatalf("cancelled first load overwrote second load: %+v", v.review)
	}
}

func TestSubmitPullRequestReviewValidationSuccessAndErrorRetention(t *testing.T) {
	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.trust()

	files, err := reviewFiles("full", samplePRPatch)
	if err != nil {
		t.Fatal(err)
	}
	draft := reviewstate.Draft{ID: "d1", HeadSHA: "head1", Path: "x.go", Line: 1, Side: "RIGHT", Body: "fix typo"}
	v := &pullRequestReview{
		root: root,
		review: &github.Review{
			Number:  9,
			URL:     "https://example.test/o/r/pull/9",
			HeadSHA: "head1",
			State:   "OPEN",
		},
		scopes: [2][]reviewFile{files, nil},
	}

	var submitCalls int
	stubPRReview(t, nil, func(context.Context, *github.Review, string, string, []github.Draft) error {
		submitCalls++
		return nil
	}, nil)

	// REQUEST_CHANGES requires a non-empty summary body.
	v.event = "REQUEST_CHANGES"
	v.body = "   "
	h.a.submitPullRequestReview(v)
	if v.busy || v.msg != locales.PrDescribeChanges() || submitCalls != 0 {
		t.Fatalf("REQUEST_CHANGES empty body: busy=%v msg=%q calls=%d", v.busy, v.msg, submitCalls)
	}

	// COMMENT with empty body and zero drafts is rejected.
	v.event = "COMMENT"
	v.body = ""
	v.state.Drafts = nil
	h.a.submitPullRequestReview(v)
	if v.busy || v.msg != locales.PrMissingComment() || submitCalls != 0 {
		t.Fatalf("COMMENT empty body & drafts: busy=%v msg=%q calls=%d", v.busy, v.msg, submitCalls)
	}

	// Error during submission retains drafts and body.
	v.state.Drafts = []reviewstate.Draft{draft}
	v.event = "COMMENT"
	v.body = "summary text"
	stubPRReview(t, nil, func(context.Context, *github.Review, string, string, []github.Draft) error {
		return errors.New("network down")
	}, nil)
	h.a.submitPullRequestReview(v)
	h.settle(func() bool { return !v.busy })
	if v.mutating || v.msg != "network down" || len(v.state.Drafts) != 1 || v.body != "summary text" {
		t.Fatalf("error retention failed: mutating=%v msg=%q drafts=%d body=%q", v.mutating, v.msg, len(v.state.Drafts), v.body)
	}

	// Successful submission clears drafts and body, sets message, and persists cleared state.
	if err := reviewstate.Save(v.review.URL, "9", v.state); err != nil {
		t.Fatal(err)
	}
	var gotEvent, gotBody string
	var gotDrafts []github.Draft
	stubPRReview(t, nil, func(_ context.Context, _ *github.Review, event, body string, drafts []github.Draft) error {
		gotEvent, gotBody, gotDrafts = event, body, drafts
		return nil
	}, nil)
	v.event = "COMMENT"
	h.a.submitPullRequestReview(v)
	h.settle(func() bool { return !v.busy && h.a.reviewStateSaves == 0 })
	if v.mutating || v.msg != locales.PrSubmitted() || len(v.state.Drafts) != 0 || v.body != "" {
		t.Fatalf("after submit: mutating=%v msg=%q drafts=%d body=%q", v.mutating, v.msg, len(v.state.Drafts), v.body)
	}
	if gotEvent != "COMMENT" || gotBody != "summary text" || len(gotDrafts) != 1 || gotDrafts[0].Body != "fix typo" {
		t.Fatalf("submitted payload: event=%q body=%q drafts=%+v", gotEvent, gotBody, gotDrafts)
	}
	saved, err := reviewstate.Load(v.review.URL, "9")
	if err != nil || len(saved.Drafts) != 0 {
		t.Fatalf("persisted state after submit: %+v (%v)", saved, err)
	}
}

func TestSetPRResolvedTogglesAndHandlesErrors(t *testing.T) {
	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.trust()

	v := &pullRequestReview{
		root: root,
		review: &github.Review{
			Number: 11,
			URL:    "https://example.test/o/r/pull/11",
			Threads: []github.Thread{
				{ID: "t1", Path: "x.go", Line: 1, DiffSide: "RIGHT", IsResolved: false},
			},
		},
	}

	var calls []struct {
		id       string
		resolved bool
	}
	stubPRReview(t, nil, nil, func(_ context.Context, _ *github.Review, id string, resolved bool) error {
		calls = append(calls, struct {
			id       string
			resolved bool
		}{id: id, resolved: resolved})
		return nil
	})

	// Resolve thread.
	h.a.setPRResolved(v, v.review.Threads[0])
	h.settle(func() bool { return !v.busy })
	if v.mutating || !v.review.Threads[0].IsResolved {
		t.Fatalf("expected thread resolved, got %+v", v.review.Threads[0])
	}

	// Reopen thread.
	h.a.setPRResolved(v, v.review.Threads[0])
	h.settle(func() bool { return !v.busy })
	if v.mutating || v.review.Threads[0].IsResolved {
		t.Fatalf("expected thread reopened, got %+v", v.review.Threads[0])
	}
	if len(calls) != 2 || !calls[0].resolved || calls[1].resolved || calls[0].id != "t1" {
		t.Fatalf("unexpected setResolved calls: %+v", calls)
	}

	// Error leaves state unchanged and sets v.msg.
	stubPRReview(t, nil, nil, func(context.Context, *github.Review, string, bool) error {
		return errors.New("forbidden")
	})
	h.a.setPRResolved(v, v.review.Threads[0])
	h.settle(func() bool { return !v.busy })
	if v.review.Threads[0].IsResolved || v.msg != "forbidden" {
		t.Fatalf("error handling: resolved=%v msg=%q", v.review.Threads[0].IsResolved, v.msg)
	}
}

func TestPRReviewUIThreadsPickerDraftListAndSubmitPanel(t *testing.T) {
	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.trust()

	files, err := reviewFiles("full", samplePRPatch)
	if err != nil {
		t.Fatal(err)
	}
	intervalPatch := "diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -10,1 +10,1 @@\n-old interval\n+new interval\n"
	intervalFiles, err := reviewFiles("prev", intervalPatch)
	if err != nil {
		t.Fatal(err)
	}

	var resolvedIDs []string
	var submittedEvent, submittedBody string
	stubPRReview(t, nil,
		func(_ context.Context, _ *github.Review, event, body string, _ []github.Draft) error {
			submittedEvent, submittedBody = event, body
			return nil
		},
		func(_ context.Context, _ *github.Review, id string, resolved bool) error {
			resolvedIDs = append(resolvedIDs, fmt.Sprintf("%s=%v", id, resolved))
			return nil
		},
	)

	longBody := strings.Repeat("word ", 15)
	review := &github.Review{
		Number:      15,
		Title:       "UI review flow",
		URL:         "https://example.test/o/r/pull/15",
		HeadSHA:     "head15",
		PreviousSHA: "prev15",
		State:       "OPEN",
		Author:      "bob",
		BaseRefName: "main",
		HeadRefName: "feat/ui",
		Threads: []github.Thread{
			{
				ID:       "t-inline",
				Path:     "x.go",
				Line:     1,
				DiffSide: "RIGHT",
				Comments: []github.Comment{
					{Author: struct{ Login string }{Login: "carol"}, Body: longBody},
					{Author: struct{ Login string }{Login: "dave"}, Body: "second reply"},
				},
			},
			{
				ID:           "t-outdated",
				Path:         "x.go",
				OriginalLine: 5,
				DiffSide:     "RIGHT",
				IsOutdated:   true,
				Comments: []github.Comment{
					{Author: struct{ Login string }{Login: "eve"}, Body: "old note", OriginalDiffHunk: "@@ -4,2 +4,2 @@\n-old\n+new"},
				},
			},
			{
				ID:         "t-resolved",
				Path:       "x.go",
				Line:       2,
				DiffSide:   "RIGHT",
				IsResolved: true,
				Comments: []github.Comment{
					{Author: struct{ Login string }{Login: "frank"}, Body: "already done"},
				},
			},
		},
	}

	key := diffTabPrefix + "pr-ui"
	v := &pullRequestReview{
		root:   root,
		key:    key,
		scope:  0,
		review: review,
		scopes: [2][]reviewFile{files, intervalFiles},
		state: reviewstate.State{
			Drafts: []reviewstate.Draft{
				{ID: "d-cur", HeadSHA: "head15", Path: "x.go", Line: 1, Side: "RIGHT", Body: "current draft"},
				{ID: "d-stale", HeadSHA: "oldsha", Path: "x.go", Line: 1, Side: "RIGHT", Body: "stale draft"},
			},
		},
	}

	// Verify inFullPatch directly.
	if !v.inFullPatch(github.Draft{Path: "x.go", Line: 1}) ||
		v.inFullPatch(github.Draft{Path: "x.go", Line: 10}) ||
		v.inFullPatch(github.Draft{Path: "other.go", Line: 1}) {
		t.Fatal("inFullPatch returned unexpected result")
	}

	g := h.a.focus
	g.diffs = map[string]*gitDiffTab{key: {name: "PR #15", review: v}}
	g.addTab(key, len(g.order))
	h.a.activateIn(g, key)
	h.tt.Frame()

	// 1. prThreadPicker: open unresolved menu and pick t-inline -> expands thread.
	if err := h.tt.Click(prText("prUnresolved")); err != nil {
		t.Fatalf("click prUnresolved: %v", err)
	}
	h.tt.Frame()
	pickerLabel := "x.go:1  ·  " + string(append([]rune(strings.Join(strings.Fields(longBody), " "))[:48], '…'))
	if err := h.tt.Click(pickerLabel); err != nil {
		t.Fatalf("click thread picker item %q: %v", pickerLabel, err)
	}
	h.tt.Frame()
	if !v.expanded["t-inline"] {
		t.Fatal("picking thread from prThreadPicker did not expand it")
	}
	if _, ok := h.tt.Find("second reply"); !ok {
		t.Fatal("expanded thread did not render reply comment")
	}

	// 2. prThreadAction: Resolve -> Cancel, then Resolve -> Confirm · Resolve.
	if err := h.tt.Click(prText("prDiffResolve")); err != nil {
		t.Fatalf("click resolve: %v", err)
	}
	h.tt.Frame()
	if v.confirmThread != "t-inline" {
		t.Fatalf("confirmThread = %q, want t-inline", v.confirmThread)
	}
	if err := h.tt.Click(prText("prDiffCancel")); err != nil {
		t.Fatalf("click cancel confirm: %v", err)
	}
	h.tt.Frame()
	if v.confirmThread != "" {
		t.Fatalf("confirmThread after cancel = %q, want empty", v.confirmThread)
	}
	if err := h.tt.Click(prText("prDiffResolve")); err != nil {
		t.Fatalf("click resolve again: %v", err)
	}
	h.tt.Frame()
	if err := h.tt.Click(prText("prDiffConfirm") + " · " + prText("prDiffResolve")); err != nil {
		t.Fatalf("click confirm resolve: %v", err)
	}
	h.settle(func() bool { return !v.busy })
	if !review.Threads[0].IsResolved || len(resolvedIDs) != 1 || resolvedIDs[0] != "t-inline=true" {
		t.Fatalf("thread not resolved: resolved=%v calls=%v", review.Threads[0].IsResolved, resolvedIDs)
	}

	// Expand outdated thread via its header button to exercise prDiffThread OnClick and OriginalDiffHunk rendering.
	outdatedHeader := prText("prDiffThread") + " · " + prText("prDiffOutdated")
	if err := h.tt.Click(outdatedHeader); err != nil {
		t.Fatalf("click outdated thread header: %v", err)
	}
	h.tt.Frame()
	if !v.expanded["t-outdated"] {
		t.Fatal("clicking outdated thread header did not expand it")
	}
	if _, ok := h.tt.Find("@@ -4,2 +4,2 @@\n-old\n+new"); !ok {
		t.Fatal("expanded outdated thread did not render OriginalDiffHunk")
	}

	// 3. prDraftList: open drafts drawer, verify stale marker, remove both drafts.
	if err := h.tt.Click(fmt.Sprintf("%s · %d", prText("prDrafts"), 2)); err != nil {
		t.Fatalf("click drafts button: %v", err)
	}
	h.tt.Frame()
	if _, ok := h.tt.Find(prText("prStale") + " · x.go:1 · stale draft"); !ok {
		t.Fatal("stale draft label not shown in prDraftList")
	}
	if err := h.tt.Click(prText("prRemove")); err != nil {
		t.Fatalf("click remove first draft: %v", err)
	}
	h.tt.Frame()
	if len(v.state.Drafts) != 1 {
		t.Fatalf("expected 1 draft after remove, got %d", len(v.state.Drafts))
	}
	if err := h.tt.Click(prText("prRemove")); err != nil {
		t.Fatalf("click remove second draft: %v", err)
	}
	h.tt.Frame()
	if len(v.state.Drafts) != 0 {
		t.Fatalf("expected 0 drafts after second remove, got %d", len(v.state.Drafts))
	}
	if _, ok := h.tt.Find(prText("prDraftHint")); !ok {
		t.Fatal("empty prDraftList did not show hint")
	}

	// 4. Interval scope + inFullPatch guard in prDraftPanel.
	v.mutate(func() {
		v.draftsOpen = false
		v.scope = 1
		v.anchor = github.Draft{Path: "x.go", Line: 10, Side: "RIGHT"}
	})
	h.tt.Frame()
	if _, ok := h.tt.Find(prText("prNoAnchor")); !ok {
		t.Fatal("interval anchor outside full patch did not show prNoAnchor")
	}
	v.mutate(func() { v.scope = 0; v.anchor = github.Draft{} })
	h.tt.Frame()

	// 5. prSubmitPanel: open, cancel, reopen, pick Approve, type summary, publish.
	if err := h.tt.Click(prText("prFinish")); err != nil {
		t.Fatalf("click prFinish: %v", err)
	}
	h.tt.Frame()
	if !v.submitting {
		t.Fatal("prFinish did not open prSubmitPanel")
	}
	if err := h.tt.Click(locales.Cancel()); err != nil {
		t.Fatalf("click submit cancel: %v", err)
	}
	h.tt.Frame()
	if v.submitting || v.event != "" {
		t.Fatalf("cancel did not close submit panel: submitting=%v event=%q", v.submitting, v.event)
	}
	if err := h.tt.Click(prText("prFinish")); err != nil {
		t.Fatalf("click prFinish second time: %v", err)
	}
	h.tt.Frame()
	if err := h.tt.Click(prText("prApprove")); err != nil {
		t.Fatalf("click prApprove: %v", err)
	}
	h.tt.Frame()
	if err := h.tt.Click(prText("prSummary")); err != nil {
		t.Fatalf("click prSummary: %v", err)
	}
	h.tt.Type("Looks great")
	h.tt.Frame()
	if err := h.tt.Click(prText("prPublish")); err != nil {
		t.Fatalf("click prPublish: %v", err)
	}
	h.settle(func() bool { return !v.busy })
	if v.submitting || submittedEvent != "APPROVE" || submittedBody != "Looks great" || v.msg != locales.PrSubmitted() {
		t.Fatalf("after publish: submitting=%v event=%q body=%q msg=%q", v.submitting, submittedEvent, submittedBody, v.msg)
	}
}

func TestPRMutationTimeoutCancelRetentionAndLifecycleGuards(t *testing.T) {
	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.trust()

	files, err := reviewFiles("full", samplePRPatch)
	if err != nil {
		t.Fatal(err)
	}
	draft := reviewstate.Draft{ID: "d1", HeadSHA: "head20", Path: "x.go", Line: 1, Side: "RIGHT", Body: "check nil"}
	key := diffTabPrefix + "pr-mutation"
	v := &pullRequestReview{
		root: root,
		key:  key,
		review: &github.Review{
			Number:  20,
			URL:     "https://example.test/o/r/pull/20",
			HeadSHA: "head20",
			State:   "OPEN",
			Threads: []github.Thread{{ID: "t1", Path: "x.go", Line: 1, DiffSide: "RIGHT", IsResolved: false}},
		},
		scopes: [2][]reviewFile{files, nil},
		state:  reviewstate.State{Drafts: []reviewstate.Draft{draft}},
	}
	g := h.a.focus
	g.diffs = map[string]*gitDiffTab{key: {name: "PR #20", review: v}}
	g.addTab(key, len(g.order))
	h.a.activateIn(g, key)

	// 1. Submit timeout clears busy/mutating/cancel and preserves submitting, event, body, and drafts.
	origTimeout := prReviewMutationTimeout
	prReviewMutationTimeout = 25 * time.Millisecond
	t.Cleanup(func() { prReviewMutationTimeout = origTimeout })

	stubPRReview(t, nil, func(ctx context.Context, _ *github.Review, _, _ string, _ []github.Draft) error {
		<-ctx.Done()
		return ctx.Err()
	}, nil)

	v.submitting = true
	v.event = "APPROVE"
	v.body = "ship it"
	h.a.submitPullRequestReview(v)
	h.settle(func() bool { return !v.busy })
	if v.mutating || v.cancel != nil {
		t.Fatalf("after submit timeout: mutating=%v cancel!=nil:%v", v.mutating, v.cancel != nil)
	}
	if !strings.Contains(strings.ToLower(v.msg), "timed out") {
		t.Fatalf("submit timeout msg = %q, want timeout message", v.msg)
	}
	if !v.submitting || v.event != "APPROVE" || v.body != "ship it" || len(v.state.Drafts) != 1 {
		t.Fatalf("submit timeout lost state: submitting=%v event=%q body=%q drafts=%d", v.submitting, v.event, v.body, len(v.state.Drafts))
	}

	// 2. User clicking Cancel during an active submit cancels context, preserves state, and ignores late callback.
	prReviewMutationTimeout = 5 * time.Second
	started := make(chan struct{})
	cancelled := make(chan struct{})
	release := make(chan struct{})
	stubPRReview(t, nil, func(ctx context.Context, _ *github.Review, _, _ string, _ []github.Draft) error {
		close(started)
		<-ctx.Done()
		close(cancelled)
		<-release
		return nil // late success must be ignored
	}, nil)

	h.tt.Frame()
	if err := h.tt.Click(prText("prPublish")); err != nil {
		t.Fatalf("click prPublish: %v", err)
	}
	<-started
	h.tt.Frame()
	if err := h.tt.Click(locales.Cancel()); err != nil {
		t.Fatalf("Cancel button not rendered during submit mutation: %v", err)
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("Cancel button did not cancel active submit context")
	}
	close(release)
	h.tt.Frame()
	if v.busy || v.mutating || v.cancel != nil {
		t.Fatalf("after submit cancel: busy=%v mutating=%v cancel!=nil:%v", v.busy, v.mutating, v.cancel != nil)
	}
	if !v.submitting || v.event != "APPROVE" || v.body != "ship it" || len(v.state.Drafts) != 1 {
		t.Fatalf("submit cancel lost state: submitting=%v event=%q body=%q drafts=%d", v.submitting, v.event, v.body, len(v.state.Drafts))
	}

	// 3. Resolve timeout and cancel.
	prReviewMutationTimeout = 25 * time.Millisecond
	stubPRReview(t, nil, nil, func(ctx context.Context, _ *github.Review, _ string, _ bool) error {
		<-ctx.Done()
		return ctx.Err()
	})
	h.a.setPRResolved(v, v.review.Threads[0])
	h.settle(func() bool { return !v.busy })
	if v.mutating || v.cancel != nil || v.review.Threads[0].IsResolved || !strings.Contains(strings.ToLower(v.msg), "timed out") {
		t.Fatalf("resolve timeout unexpected state: mutating=%v cancel!=nil:%v resolved=%v msg=%q", v.mutating, v.cancel != nil, v.review.Threads[0].IsResolved, v.msg)
	}

	// 4. Workspace generation change (a.gen++) ignores late mutation callback.
	prReviewMutationTimeout = 5 * time.Second
	genStarted := make(chan struct{})
	genRelease := make(chan struct{})
	stubPRReview(t, nil, nil, func(_ context.Context, _ *github.Review, _ string, _ bool) error {
		close(genStarted)
		<-genRelease
		return nil
	})
	h.a.setPRResolved(v, v.review.Threads[0])
	<-genStarted
	h.a.gen++
	close(genRelease)
	h.tt.Frame()
	if v.review.Threads[0].IsResolved {
		t.Fatal("late resolve callback mutated thread after a.gen++")
	}
	// Reset v state for next check.
	v.busy, v.mutating, v.cancel = false, false, nil

	// 5. Tab removal during in-flight mutation ignores late callback.
	tabStarted := make(chan struct{})
	tabRelease := make(chan struct{})
	stubPRReview(t, nil, nil, func(_ context.Context, _ *github.Review, _ string, _ bool) error {
		close(tabStarted)
		<-tabRelease
		return nil
	})
	h.a.setPRResolved(v, v.review.Threads[0])
	<-tabStarted
	delete(g.diffs, key)
	close(tabRelease)
	h.tt.Frame()
	if v.review.Threads[0].IsResolved {
		t.Fatal("late resolve callback mutated thread after tab was removed")
	}
}

func TestPRReviewNativeDiffViewLayoutWhitespaceAndThreadJump(t *testing.T) {
	h := newHarness(t, "")
	g := h.a.focus
	key := diffTabPrefix + "pr-native"

	var raw strings.Builder
	for i := 0; i < 12; i++ {
		name := fmt.Sprintf("file_%02d.go", i)
		fmt.Fprintf(&raw, "diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n@@ -100,2 +100,2 @@\n-old%d\n+old%d  \n-real%d\n+changed%d\n", name, name, name, name, i, i, i, i)
	}
	files, err := reviewFiles("full", raw.String())
	if err != nil {
		t.Fatal(err)
	}
	v := &pullRequestReview{
		key:   key,
		scope: 0,
		review: &github.Review{
			Number:  99,
			Title:   "Native diff view PR",
			URL:     "https://example.test/o/r/pull/99",
			HeadSHA: "head99",
			State:   "OPEN",
			Threads: []github.Thread{
				{
					ID:       "t-deep",
					Path:     "file_11.go",
					Line:     101,
					DiffSide: "RIGHT",
					Comments: []github.Comment{{Author: struct{ Login string }{Login: "alice"}, Body: "deep thread comment"}},
				},
			},
		},
		scopes: [2][]reviewFile{files, nil},
		shown:  4,
	}
	g.diffs = map[string]*gitDiffTab{key: {name: "PR #99", review: v}}
	g.addTab(key, len(g.order))
	h.a.activateIn(g, key)
	h.tt.Frame()

	// Layout toggle applies to PR DiffStates.
	h.a.cfg.DiffLayout = "split"
	h.a.refreshAllDiffPrefs()
	if v.scopes[0][0].diff == nil {
		t.Fatal("expected PR file 0 to create a native DiffState")
	}
	if v.scopes[0][0].diff.Layout != editor.DiffSplit {
		t.Fatalf("PR diff layout = %v, want DiffSplit", v.scopes[0][0].diff.Layout)
	}
	h.a.toggleDiffLayout()
	if v.scopes[0][0].diff.Layout != editor.DiffUnified {
		t.Fatalf("PR diff layout after toggle = %v, want DiffUnified", v.scopes[0][0].diff.Layout)
	}

	// Whitespace toggle applies to PR DiffStates.
	h.a.toggleDiffWhitespace()
	if got := len(v.scopes[0][0].diff.Hunks()); got != 1 {
		t.Fatalf("after hiding whitespace PR hunks = %d, want 1", got)
	}
	h.tt.Frame()

	// Thread picker jumps past initial shown limit and expands file_11.go + t-deep.
	if err := h.tt.Click(prText("prUnresolved")); err != nil {
		t.Fatalf("click prUnresolved: %v", err)
	}
	h.tt.Frame()
	if err := h.tt.Click("file_11.go:101  ·  deep thread comment"); err != nil {
		t.Fatalf("click deep thread item: %v", err)
	}
	h.tt.Frame()
	if v.selected != "file_11.go" || v.shown < 12 || !v.expanded["t-deep"] {
		t.Fatalf("deep jump state: selected=%q shown=%d expanded=%v", v.selected, v.shown, v.expanded["t-deep"])
	}
	if v.scopes[0][11].diff == nil || len(v.scopes[0][11].diff.Annotations) != 1 {
		t.Fatalf("expected annotation on file_11.go DiffState, got %+v", v.scopes[0][11].diff)
	}
	if v.scopes[0][11].diff.OnLineSelection != nil {
		t.Fatal("OnLineSelection should not auto-open draft composer on drag selection")
	}
}

func TestPRCommitByCommitViewKeyAndThreadIsolation(t *testing.T) {
	isolatePRStateHome(t)
	h := newHarness(t, t.TempDir())
	commitPatch := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-old\n+new\n"
	cFiles, err := reviewFiles("commit:sha1", commitPatch)
	if err != nil {
		t.Fatal(err)
	}
	v := &pullRequestReview{
		review: &github.Review{
			Number:  9,
			HeadSHA: "head9",
			Commits: []github.PRCommit{{SHA: "sha1", Subject: "first"}},
			Threads: []github.Thread{{ID: "t1", Path: "a.go", Line: 1, DiffSide: "RIGHT"}},
		},
		commitIndex: 1,
		commitFiles: map[string][]reviewFile{"sha1": cFiles},
	}
	if got := v.viewKey("a.go"); got != "commit:sha1\x00a.go" {
		t.Fatalf("commit viewKey = %q, want commit:sha1\\x00a.go", got)
	}
	d, matched := h.a.ensurePRFileDiff(v, &v.commitFiles["sha1"][0])
	if d == nil || len(matched) != 0 || len(d.Annotations) != 0 {
		t.Fatalf("commit-by-commit diff should not attach full-PR threads: matched=%v anns=%+v", matched, d.Annotations)
	}
	tab := &gitDiffTab{review: v}
	if states := tab.diffStates(); len(states) != 1 || states[0] != d {
		t.Fatalf("gitDiffTab.diffStates() missing PR commitFiles diff: %+v", states)
	}
}

func TestOpenPullRequestByURLMultiTabAndExternalRepoSourceGuard(t *testing.T) {
	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.trust()

	origByRepo := prReviewLoadByRepo
	t.Cleanup(func() { prReviewLoadByRepo = origByRepo })
	var loaded []string
	prReviewLoadByRepo = func(_ context.Context, _ *github.Client, repo github.RepoRef, number int) (*github.Review, error) {
		loaded = append(loaded, fmt.Sprintf("%s#%d", repo.FullName(), number))
		return &github.Review{
			Repo:        repo,
			Number:      number,
			Title:       fmt.Sprintf("PR %d", number),
			URL:         fmt.Sprintf("https://%s/%s/pull/%d", repo.Host, repo.FullName(), number),
			HeadSHA:     fmt.Sprintf("head-%d", number),
			State:       "OPEN",
			Author:      "alice",
			BaseRefName: "main",
			HeadRefName: "feat/x",
			Diff:        samplePRPatch,
		}, nil
	}

	if err := h.a.openPullRequestByURL("https://github.com/other/repo/pull/12/files"); err != nil {
		t.Fatalf("openPullRequestByURL(12) failed: %v", err)
	}
	if err := h.a.openPullRequestByURL("https://github.com/other/repo/pull/13"); err != nil {
		t.Fatalf("openPullRequestByURL(13) failed: %v", err)
	}
	key12 := prTabKeyForRef(github.RepoRef{Host: "github.com", Owner: "other", Name: "repo"}, 12)
	key13 := prTabKeyForRef(github.RepoRef{Host: "github.com", Owner: "other", Name: "repo"}, 13)
	v12 := h.a.focus.diffs[key12].review
	v13 := h.a.focus.diffs[key13].review
	h.settle(func() bool { return !v12.busy && !v13.busy })

	if len(loaded) != 2 || !v12.externalRepo || !v13.externalRepo {
		t.Fatalf("expected 2 independent external PR tabs, loaded=%v ext=(%v,%v)", loaded, v12.externalRepo, v13.externalRepo)
	}

	// Re-opening PR #12 must reuse its tab without reloading.
	if err := h.a.openPullRequestByURL("https://github.com/other/repo/pull/12"); err != nil {
		t.Fatal(err)
	}
	if h.a.focus.active != key12 || len(loaded) != 2 {
		t.Fatalf("expected tab reuse for PR #12: active=%q loaded=%v", h.a.focus.active, loaded)
	}

	// External PR must refuse local source inspection cleanly while keeping GitHub review submission allowed.
	h.a.inspectPRCallers(h.a.focus, v12, "x.go", 1)
	if v12.msg != reviewSourceMessage(reviewSourceUnavailable) {
		t.Fatalf("external PR inspectPRCallers msg = %q, want unavailable", v12.msg)
	}
	if h.a.jumpToDiffSource() {
		t.Fatal("external PR must not jump to local workspace source")
	}
}
