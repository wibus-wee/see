package app

import (
	"context"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"see/internal/github"
	"see/locales"
)

func stubStackPreview(
	t *testing.T,
	overview func(context.Context, *github.Client, github.RepoRef, []github.PullRequestSummary) (*github.StackOverview, error),
	approve func(context.Context, *github.Client, github.RepoRef, []github.StackApproveTarget) []github.StackApproveResult,
) {
	t.Helper()
	origOverview, origApprove := prStackOverviewLoad, prStackApprove
	if overview != nil {
		prStackOverviewLoad = overview
	}
	if approve != nil {
		prStackApprove = approve
	}
	t.Cleanup(func() {
		prStackOverviewLoad = origOverview
		prStackApprove = origApprove
	})
}

const sampleStackDiff = "diff --git a/shared.go b/shared.go\n--- a/shared.go\n+++ b/shared.go\n@@ -1 +1 @@\n-old\n+new\n" +
	"diff --git a/ui.go b/ui.go\n--- a/ui.go\n+++ b/ui.go\n@@ -1 +1 @@\n-a\n+b\n"

func TestPRNavigatorRendersStackGroupsAndOpensStackPreview(t *testing.T) {
	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.git.root = root
	h.a.trust()

	repo := github.RepoRef{Host: "github.com", Owner: "wibus-wee", Name: "see"}
	t0 := time.Now()
	prs := []github.PullRequestSummary{
		{Number: 101, Title: "Auth types", State: "OPEN", Author: "wibus", BaseRefName: "main", HeadRefName: "feat/types", BaseSHA: "b0", HeadSHA: "s101", HeadRepoFullName: repo.FullName(), UpdatedAt: t0},
		{Number: 102, Title: "Auth client", State: "OPEN", Author: "wibus", BaseRefName: "feat/types", HeadRefName: "feat/client", BaseSHA: "s101", HeadSHA: "s102", HeadRepoFullName: repo.FullName(), UpdatedAt: t0.Add(time.Minute)},
	}
	stubPRNavigator(t,
		func(context.Context, string, string) []prRemoteChoice {
			return []prRemoteChoice{{Name: "origin", Repo: repo}}
		},
		func(context.Context, *github.Client, github.RepoRef, github.ListOptions) (*github.PullRequestList, error) {
			return &github.PullRequestList{
				Repo:          repo,
				DefaultBranch: "main",
				Open:          prs,
				Forest:        github.BuildStacks(repo.FullName(), "main", prs),
			}, nil
		},
	)
	stubStackPreview(t,
		func(_ context.Context, _ *github.Client, gotRepo github.RepoRef, path []github.PullRequestSummary) (*github.StackOverview, error) {
			return &github.StackOverview{
				Repo: gotRepo,
				Path: path,
				Diff: sampleStackDiff,
				FilePRs: map[string][]int{
					"shared.go": {101, 102},
					"ui.go":     {102},
				},
			}, nil
		},
		nil,
	)

	h.a.showPullRequestsNavigator()
	h.settle(func() bool { return !h.a.github.nav.loading && h.a.currentPRList() != nil })
	h.tt.Frame()

	if err := h.tt.Click(prText("prStackPreview")); err != nil {
		t.Fatalf("failed to click Preview Stack in navigator: %v", err)
	}
	key := prStackTabKey(repo, 101)
	tab := h.a.focus.diffs[key]
	if tab == nil || tab.review == nil {
		t.Fatal("stack preview tab was not opened")
	}
	v := tab.review
	h.settle(func() bool { return !v.busy && v.stack.overview != nil })
	h.tt.Frame()

	if !v.stack.overviewMode || len(v.activeFiles()) != 2 {
		t.Fatalf("expected 2 net combined files in overview mode, got mode=%v files=%d", v.stack.overviewMode, len(v.activeFiles()))
	}
	if v.stack.overviewFiles[0].diff == nil || v.stack.overviewFiles[1].diff == nil {
		t.Fatal("Combined Stack Preview rendered blank diff pane (overviewFiles DiffState not initialized when v.review == nil)")
	}
	if got := v.fileStackPRs("shared.go"); len(got) != 2 || got[0] != 101 || got[1] != 102 {
		t.Fatalf("shared.go attribution = %v, want [101 102]", got)
	}

	// Filtering by layer #101 narrows the combined file tree to only files touched by #101.
	v.mutateNav(func() {
		v.stack.layerFilter = 101
		v.navTree = nil
	})
	if files := v.activeFiles(); len(files) != 1 || files[0].path != "shared.go" {
		t.Fatalf("layer filter #101 files = %+v, want [shared.go]", files)
	}
}

func TestStackPreviewStaleBannerLayerSwitchAndCaching(t *testing.T) {
	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.trust()

	repo := github.RepoRef{Host: "github.com", Owner: "o", Name: "r"}
	path := []github.PullRequestSummary{
		{Number: 10, Title: "Root", State: "OPEN", BaseSHA: "b0", HeadSHA: "s10"},
		{Number: 11, Title: "Child", State: "OPEN", BaseSHA: "s10-old", HeadSHA: "s11"},
	}

	var prLoads atomic.Int32
	origByRepo := prReviewLoadByRepo
	t.Cleanup(func() { prReviewLoadByRepo = origByRepo })
	prReviewLoadByRepo = func(_ context.Context, _ *github.Client, gotRepo github.RepoRef, number int) (*github.Review, error) {
		prLoads.Add(1)
		return &github.Review{
			Repo:        gotRepo,
			Number:      number,
			Title:       "Layer PR",
			URL:         "https://github.com/o/r/pull/10",
			State:       "OPEN",
			HeadSHA:     "s10",
			BaseRefName: "main",
			HeadRefName: "s1",
			Diff:        samplePRPatch,
			Threads:     []github.Thread{{ID: "t10", Path: "x.go", Line: 1, DiffSide: "RIGHT"}},
		}, nil
	}
	stubStackPreview(t,
		func(_ context.Context, _ *github.Client, gotRepo github.RepoRef, p []github.PullRequestSummary) (*github.StackOverview, error) {
			return &github.StackOverview{
				Repo:       gotRepo,
				Path:       p,
				Diff:       sampleStackDiff,
				FilePRs:    map[string][]int{"shared.go": {10, 11}},
				StaleLinks: []github.StaleLink{{ParentNumber: 10, ChildNumber: 11, Reason: "#11 is diverged relative to #10 (needs rebase)"}},
				Threads:    []github.StackThread{{PRNumber: 10, Thread: github.Thread{ID: "t10", Path: "x.go", Line: 1, DiffSide: "RIGHT"}}},
			}, nil
		},
		nil,
	)

	h.a.openStackPreview(repo, path)
	key := prStackTabKey(repo, 10)
	v := h.a.focus.diffs[key].review
	h.settle(func() bool { return !v.busy && v.stack.overview != nil })
	h.tt.Frame()

	// Stale banner exposes "Inspect layer by layer", which switches directly into SinglePR mode at #10.
	if err := h.tt.Click(prText("prStackStaleAction")); err != nil {
		t.Fatalf("stale banner action missing: %v", err)
	}
	h.settle(func() bool { return !v.busy && v.review != nil })
	if v.stack.overviewMode || v.review.Number != 10 || prLoads.Load() != 1 {
		t.Fatalf("expected SinglePR #10 loaded once: overview=%v review=%+v loads=%d", v.stack.overviewMode, v.review, prLoads.Load())
	}

	// Switching back to Overview and returning to #10 uses the cached layer with zero extra network calls.
	h.a.switchStackToOverview(v)
	if !v.stack.overviewMode {
		t.Fatal("expected overview mode")
	}
	h.a.switchStackToPR(v, 10)
	if v.stack.overviewMode || v.review.Number != 10 || prLoads.Load() != 1 {
		t.Fatalf("expected cached layer #10 without reload: loads=%d", prLoads.Load())
	}
}

func TestApproveStackConfirmationAndPartialFailure(t *testing.T) {
	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.trust()

	repo := github.RepoRef{Host: "github.com", Owner: "o", Name: "r"}
	path := []github.PullRequestSummary{
		{Number: 1, Title: "Layer 1", State: "OPEN", HeadSHA: "sha1"},
		{Number: 2, Title: "Layer 2", State: "OPEN", HeadSHA: "sha2"},
		{Number: 3, Title: "Draft layer", State: "OPEN", IsDraft: true, HeadSHA: "sha3"},
	}

	var approvedTargets []github.StackApproveTarget
	stubStackPreview(t,
		func(_ context.Context, _ *github.Client, gotRepo github.RepoRef, p []github.PullRequestSummary) (*github.StackOverview, error) {
			return &github.StackOverview{Repo: gotRepo, Path: p, Diff: sampleStackDiff}, nil
		},
		func(_ context.Context, _ *github.Client, _ github.RepoRef, targets []github.StackApproveTarget) []github.StackApproveResult {
			approvedTargets = targets
			return []github.StackApproveResult{
				{Number: 1, Approved: true},
				{Number: 2, Err: errors.New("pull request head changed; reload before submitting")},
			}
		},
	)

	h.a.openStackPreview(repo, path)
	key := prStackTabKey(repo, 1)
	v := h.a.focus.diffs[key].review
	h.settle(func() bool { return !v.busy && v.stack.overview != nil })

	h.a.openApproveStackModal(v)
	if !v.stack.approving || !v.stack.approveSelected[1] || !v.stack.approveSelected[2] || v.stack.approveSelected[3] {
		t.Fatalf("unexpected default approval selection (draft #3 must be unchecked): %+v", v.stack.approveSelected)
	}

	h.a.executeApproveStack(v)
	h.settle(func() bool { return !v.busy })

	if len(approvedTargets) != 2 {
		t.Fatalf("expected 2 non-draft targets submitted, got %+v", approvedTargets)
	}
	if !v.stack.approving || len(v.stack.approveResults) != 2 || !strings.Contains(v.msg, "1 failed") {
		t.Fatalf("partial failure must stay visible and report failure honestly: approving=%v msg=%q results=%+v", v.stack.approving, v.msg, v.stack.approveResults)
	}
	if v.stack.path[0].ReviewDecision != github.ReviewDecisionApproved {
		t.Fatalf("PR #1 should reflect APPROVED locally after success")
	}
	if v.stack.approveSelected[1] {
		t.Fatal("PR #1 should be unchecked after approval succeeds so retrying does not re-approve it")
	}
}

func TestStackLayerSwitchPreservesPerPRStateAndGuardsMutation(t *testing.T) {
	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.trust()

	repo := github.RepoRef{Host: "github.com", Owner: "o", Name: "r"}
	path := []github.PullRequestSummary{
		{Number: 101, Title: "Layer 1", State: "OPEN", HeadSHA: "s101"},
		{Number: 102, Title: "Layer 2", State: "OPEN", HeadSHA: "s102"},
	}

	origByRepo := prReviewLoadByRepo
	t.Cleanup(func() { prReviewLoadByRepo = origByRepo })
	prReviewLoadByRepo = func(_ context.Context, _ *github.Client, gotRepo github.RepoRef, number int) (*github.Review, error) {
		return &github.Review{
			Repo:    gotRepo,
			Number:  number,
			Title:   "PR",
			URL:     "https://github.com/o/r/pull/" + string(rune('0'+number%10)),
			State:   "OPEN",
			HeadSHA: "sha",
			Diff:    samplePRPatch,
		}, nil
	}

	h.a.openPullRequestInStack(repo, 101, path)
	key := prStackTabKey(repo, 101)
	v := h.a.focus.diffs[key].review
	h.settle(func() bool { return !v.busy && v.review != nil })

	// Add draft and body on #101.
	v.body = "draft for 101"
	v.state.Viewed = map[string]string{"x.go": "fp101"}

	// Switch to #102: #101's state must NOT leak into #102.
	h.a.switchStackToPR(v, 102)
	h.settle(func() bool { return !v.busy && v.review != nil && v.review.Number == 102 })
	if v.body != "" || v.state.Viewed["x.go"] == "fp101" {
		t.Fatalf("layer #101 state leaked into #102: body=%q viewed=%+v", v.body, v.state.Viewed)
	}
	v.body = "draft for 102"

	// Switching while mutating must be rejected.
	v.mutating = true
	h.a.switchStackToPR(v, 101)
	if v.review.Number != 102 {
		t.Fatal("switchStackToPR must not switch layers while a mutation is in flight")
	}
	v.mutating = false

	// Switch back to #101: #101's exact state must be restored.
	h.a.switchStackToPR(v, 101)
	if v.review.Number != 101 || v.body != "draft for 101" || v.state.Viewed["x.go"] != "fp101" {
		t.Fatalf("layer #101 state was not restored cleanly: num=%d body=%q viewed=%+v", v.review.Number, v.body, v.state.Viewed)
	}
}

func TestPRStackLoadingRefreshAndErrorStates(t *testing.T) {
	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.trust()

	repo := github.RepoRef{Host: "github.com", Owner: "wibus-wee", Name: "see"}
	path := []github.PullRequestSummary{
		{Number: 2410, Title: "Auth types", State: "OPEN", BaseRefName: "main", HeadRefName: "feat/types", BaseSHA: "b0", HeadSHA: "s1"},
		{Number: 2411, Title: "Auth client", State: "OPEN", BaseRefName: "feat/types", HeadRefName: "feat/client", BaseSHA: "s1", HeadSHA: "s2"},
	}

	// 1. Initial load shows centered context (title + repo/branch + working + cancel),
	// and cancelling transitions to a recoverable Retry/Inspect view instead of a blank screen.
	firstStarted := make(chan struct{})
	firstCancelled := make(chan struct{})
	attempt := atomic.Int32{}
	var refreshStarted, refreshCancelled chan struct{}

	stubStackPreview(t,
		func(ctx context.Context, _ *github.Client, gotRepo github.RepoRef, p []github.PullRequestSummary) (*github.StackOverview, error) {
			switch attempt.Add(1) {
			case 1:
				close(firstStarted)
				<-ctx.Done()
				close(firstCancelled)
				return nil, ctx.Err()
			case 2:
				return nil, errors.New("connection timed out")
			case 3:
				return &github.StackOverview{
					Repo:    gotRepo,
					Path:    p,
					Diff:    sampleStackDiff,
					FilePRs: map[string][]int{"shared.go": {2410, 2411}, "ui.go": {2411}},
				}, nil
			default:
				close(refreshStarted)
				<-ctx.Done()
				close(refreshCancelled)
				return nil, ctx.Err()
			}
		},
		nil,
	)

	h.a.openStackPreview(repo, path)
	key := prStackTabKey(repo, 2410)
	v := h.a.focus.diffs[key].review
	<-firstStarted
	h.tt.Frame()

	if !h.tt.HasText("wibus-wee/see · feat/client → main") {
		t.Fatalf("initial stack loading view missing repo/branch context: %v", h.tt.Texts())
	}
	if !h.tt.HasText(prText("prWorking")) {
		t.Fatalf("initial stack loading view missing working text: %v", h.tt.Texts())
	}
	if err := h.tt.Click(locales.Cancel()); err != nil {
		t.Fatalf("click Cancel during initial load: %v", err)
	}
	select {
	case <-firstCancelled:
	case <-time.After(time.Second):
		t.Fatal("Cancel did not cancel initial stack overview load")
	}
	h.tt.Frame()

	// 2. Cancelled state offers Retry; retry fails -> error state shows error + Retry + Inspect layer by layer;
	// second Retry succeeds and loads the stack overview.
	if !h.tt.HasText(locales.Retry()) || !h.tt.HasText(prText("prStackStaleAction")) {
		t.Fatalf("cancelled stack view missing Retry / Inspect actions: %v", h.tt.Texts())
	}
	if err := h.tt.Click(locales.Retry()); err != nil {
		t.Fatalf("click Retry after cancel: %v", err)
	}
	h.settle(func() bool { return !v.busy })
	h.tt.Frame()
	if !h.tt.HasText("connection timed out") || !h.tt.HasText(locales.Retry()) {
		t.Fatalf("error stack view missing error detail or Retry button: %v", h.tt.Texts())
	}
	if err := h.tt.Click(locales.Retry()); err != nil {
		t.Fatalf("click Retry after error: %v", err)
	}
	h.settle(func() bool { return !v.busy && v.stack.overview != nil })
	h.tt.Frame()

	// 3. Non-destructive refresh keeps loaded heading & file rail visible while busy,
	// and inline Cancel aborts the refresh without clearing overview content.
	refreshStarted = make(chan struct{})
	refreshCancelled = make(chan struct{})
	h.a.loadStackOverview(v)
	<-refreshStarted
	h.tt.Frame()

	if !h.tt.HasText("#2410–#2411 · Auth client") {
		t.Fatalf("refresh wiped out loaded stack heading: %v", h.tt.Texts())
	}
	if !h.tt.HasText("shared.go") {
		t.Fatalf("refresh wiped out loaded changed files rail: %v", h.tt.Texts())
	}
	if !h.tt.HasText(prText("prWorking")) {
		t.Fatalf("refresh missing inline busy indicator: %v", h.tt.Texts())
	}
	if err := h.tt.Click(locales.Cancel()); err != nil {
		t.Fatalf("click inline Cancel during refresh: %v", err)
	}
	select {
	case <-refreshCancelled:
	case <-time.After(time.Second):
		t.Fatal("inline Cancel did not abort active refresh")
	}
	h.tt.Frame()
	if v.stack.overview == nil || !h.tt.HasText("shared.go") {
		t.Fatal("cancelling refresh lost previously loaded stack overview")
	}
}

// TestRenderGitHubIntegrationShots captures real native See screenshots of the
// Pull Requests navigator, Stacked PR grouping, Combined Stack Preview, Approve
// Stack confirmation panel, and auth-required fallback when SEE_GH_PREVIEW_SHOTS is set.
func TestRenderGitHubIntegrationShots(t *testing.T) {
	dir := os.Getenv("SEE_GH_PREVIEW_SHOTS")
	if dir == "" {
		t.Skip("SEE_GH_PREVIEW_SHOTS not set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	save := func(h *harness, name string) {
		t.Helper()
		h.tt.Frame()
		h.tt.Advance(500 * time.Millisecond)
		h.tt.Frame()
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, h.tt.Image()); err != nil {
			f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s", filepath.Join(dir, name))
	}

	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.tt.Resize(1360, 860)
	h.a.git.root = root
	h.a.git.branch = "feat/github-client"
	h.a.trust()

	repo := github.RepoRef{Host: "github.com", Owner: "wibus-wee", Name: "see"}
	now := time.Now()
	prs := []github.PullRequestSummary{
		{
			Number: 420, Title: "feat(github): zero-persistence gh token provider & ETag HTTP/2 client",
			URL: "https://github.com/wibus-wee/see/pull/420", State: "OPEN", Author: "wibus",
			BaseRefName: "main", HeadRefName: "feat/github-core", BaseSHA: "ba4811b", HeadSHA: "a4dfffe",
			HeadRepoFullName: repo.FullName(), Additions: 482, Deletions: 14, ChangedFiles: 5,
			ReviewDecision: github.ReviewDecisionApproved, CheckState: github.CheckStateSuccess,
			AuthoredByViewer: true, UpdatedAt: now.Add(-3 * time.Hour),
		},
		{
			Number: 421, Title: "feat(github): dedicated Pull Requests sidebar with triage presets",
			URL: "https://github.com/wibus-wee/see/pull/421", State: "OPEN", Author: "wibus",
			BaseRefName: "feat/github-core", HeadRefName: "feat/github-client", BaseSHA: "a4dfffe", HeadSHA: "1de5988",
			HeadRepoFullName: repo.FullName(), Additions: 615, Deletions: 28, ChangedFiles: 7,
			ReviewDecision: github.ReviewDecisionReviewRequired, CheckState: github.CheckStatePending,
			ReviewRequested: true, AuthoredByViewer: true, UnresolvedThreads: 2, UpdatedAt: now.Add(-25 * time.Minute),
		},
		{
			Number: 422, Title: "feat(github): Stacked PR grouping & Combined Stack Preview",
			URL: "https://github.com/wibus-wee/see/pull/422", State: "OPEN", IsDraft: true, Author: "wibus",
			BaseRefName: "feat/github-client", HeadRefName: "feat/github-stack-ui", BaseSHA: "1de5980", HeadSHA: "a5f3b0d",
			HeadRepoFullName: repo.FullName(), Additions: 390, Deletions: 12, ChangedFiles: 4,
			CheckState: github.CheckStateSuccess, AuthoredByViewer: true, UpdatedAt: now.Add(-6 * time.Minute),
		},
		{
			Number: 418, Title: "fix(config): treat empty diffLayout as auto",
			URL: "https://github.com/wibus-wee/see/pull/418", State: "OPEN", Author: "alice",
			BaseRefName: "main", HeadRefName: "fix/diff-layout", BaseSHA: "ba4811b", HeadSHA: "b06f228",
			HeadRepoFullName: repo.FullName(), Additions: 24, Deletions: 6, ChangedFiles: 2,
			ReviewDecision: github.ReviewDecisionReviewRequired, CheckState: github.CheckStateSuccess,
			ReviewRequested: true, UnresolvedThreads: 1, UpdatedAt: now.Add(-42 * time.Minute),
		},
		{
			Number: 415, Title: "fix(app): offer preview and hex for untitled language-marked docs",
			URL: "https://github.com/wibus-wee/see/pull/415", State: "OPEN", Author: "bob",
			BaseRefName: "main", HeadRefName: "fix/untitled-preview", BaseSHA: "ba4811b", HeadSHA: "3f0c623",
			HeadRepoFullName: repo.FullName(), Additions: 88, Deletions: 19, ChangedFiles: 3,
			ReviewDecision: github.ReviewDecisionChangesRequested, CheckState: github.CheckStateFailure,
			UnresolvedThreads: 3, UpdatedAt: now.Add(-5 * time.Hour),
		},
	}

	richStackDiff := strings.Join([]string{
		"diff --git a/internal/github/auth.go b/internal/github/auth.go",
		"new file mode 100644",
		"--- /dev/null",
		"+++ b/internal/github/auth.go",
		"@@ -0,0 +1,11 @@",
		"+package github",
		"+",
		"+// GHTokenProvider reads ephemeral tokens via `gh auth token --hostname`.",
		"+// Tokens remain strictly in memory per host and are zeroed on Clear().",
		"+func (p *GHTokenProvider) Token(ctx context.Context, host string) (string, error) {",
		"+    normHost, err := NormalizeHost(host)",
		"+    if err != nil {",
		"+        return \"\", err",
		"+    }",
		"+    return p.cachedOrFetch(ctx, normHost)",
		"+}",
		"diff --git a/internal/app/pr_navigator.go b/internal/app/pr_navigator.go",
		"--- a/internal/app/pr_navigator.go",
		"+++ b/internal/app/pr_navigator.go",
		"@@ -12,3 +12,9 @@",
		" func (a *App) prReviewRequestedCount() int {",
		"-    return 0",
		"+    if !a.workspaceTrusted() || !a.prNavEnabled() {",
		"+        return 0",
		"+    }",
		"+    if list := a.currentPRList(); list != nil {",
		"+        return list.ReviewRequestedCount",
		"+    }",
		"+    return 0",
		" }",
		"diff --git a/internal/app/pr_stack_preview.go b/internal/app/pr_stack_preview.go",
		"new file mode 100644",
		"--- /dev/null",
		"+++ b/internal/app/pr_stack_preview.go",
		"@@ -0,0 +1,6 @@",
		"+package app",
		"+",
		"+// openStackPreview opens or focuses the unified Combined Stack Preview tab.",
		"+func (a *App) openStackPreview(repo github.RepoRef, path []github.PullRequestSummary) {",
		"+    a.openStackTab(repo, path, 0, true)",
		"+}",
		"",
	}, "\n")

	stubPRNavigator(t,
		func(context.Context, string, string) []prRemoteChoice {
			return []prRemoteChoice{
				{Name: "upstream", Repo: repo, GHResolved: "base"},
				{Name: "origin", Repo: github.RepoRef{Host: "github.com", Owner: "contributor", Name: "see"}},
			}
		},
		func(context.Context, *github.Client, github.RepoRef, github.ListOptions) (*github.PullRequestList, error) {
			return &github.PullRequestList{
				Repo:                 repo,
				DefaultBranch:        "main",
				ViewerLogin:          "wibus",
				Open:                 prs,
				BranchPR:             &prs[1],
				ReviewRequestedCount: 2,
				Forest:               github.BuildStacks(repo.FullName(), "main", prs),
				FetchedAt:            now,
			}, nil
		},
	)
	stubStackPreview(t,
		func(_ context.Context, _ *github.Client, gotRepo github.RepoRef, path []github.PullRequestSummary) (*github.StackOverview, error) {
			return &github.StackOverview{
				Repo: gotRepo,
				Path: path,
				Diff: richStackDiff,
				FilePRs: map[string][]int{
					"internal/github/auth.go":          {420},
					"internal/app/pr_navigator.go":     {421, 422},
					"internal/app/pr_stack_preview.go": {422},
				},
				StaleLinks: []github.StaleLink{
					{ParentNumber: 421, ChildNumber: 422, Reason: "#422 is diverged relative to #421 (needs rebase)"},
				},
				Threads: []github.StackThread{
					{
						PRNumber: 421,
						Thread: github.Thread{
							ID: "t421", Path: "internal/app/pr_navigator.go", Line: 15, DiffSide: "RIGHT",
							Comments: []github.Comment{{Body: "Nice SWR throttle — check edge case when switching remote."}},
						},
					},
				},
			}, nil
		},
		nil,
	)

	h.a.showPullRequestsNavigator()
	h.settle(func() bool { return !h.a.github.nav.loading && h.a.currentPRList() != nil })

	// 1. Light + Dark: Apple HIG NavigationSplitView sidebar + dedicated Pull Requests List Tab.
	h.a.openPullRequestsListTab()
	h.tt.SetDark(false)
	save(h, "pr-list-tab-light.png")

	h.tt.SetDark(true)
	save(h, "pr-list-tab-dark.png")

	// 2. Light + Dark: Pull Requests sidebar + Combined Stack Preview Tab.
	h.a.openStackPreview(repo, prs[:3])
	key := prStackTabKey(repo, 420)
	v := h.a.focus.diffs[key].review
	h.settle(func() bool { return !v.busy && v.stack.overview != nil })

	h.tt.SetDark(false)
	save(h, "stack-preview-light.png")

	h.tt.SetDark(true)
	save(h, "stack-preview-dark.png")

	// 3. Dark: Approve Stack modal sheet.
	h.a.openApproveStackModal(v)
	save(h, "stack-approve-dark.png")

	// 4. Dark + Light: Initial Stack loading, non-destructive refresh, and centered error states.
	hLoad := newHarness(t, t.TempDir())
	hLoad.tt.Resize(1120, 680)
	hLoad.a.git.root = hLoad.a.root
	hLoad.a.git.branch = "feat/github-client"
	hLoad.a.trust()
	loadBlock := make(chan struct{})
	stubStackPreview(t,
		func(ctx context.Context, _ *github.Client, _ github.RepoRef, _ []github.PullRequestSummary) (*github.StackOverview, error) {
			select {
			case <-loadBlock:
			case <-ctx.Done():
			}
			return nil, ctx.Err()
		},
		nil,
	)
	hLoad.a.openStackPreview(repo, prs[:3])
	hLoad.tt.SetDark(true)
	save(hLoad, "stack-loading-dark.png")
	hLoad.tt.SetDark(false)
	save(hLoad, "stack-loading-light.png")

	vLoad := hLoad.a.focus.diffs[prStackTabKey(repo, 420)].review
	hLoad.a.cancelPullRequestReviewLoad(vLoad)
	vLoad.setMessage("Timed out loading stack preview.")
	hLoad.tt.SetDark(true)
	save(hLoad, "stack-error-dark.png")
	close(loadBlock)

	// Non-destructive refresh over already-loaded stack preview.
	v.mutate(func() {
		v.stack.approving = false
		v.busy = true
		v.mutating = false
	})
	h.tt.SetDark(true)
	save(h, "stack-refreshing-dark.png")
	v.mutate(func() { v.busy = false })

	// 5. Light: Untrusted workspace CTA & gh Auth-Required state.
	h2 := newHarness(t, t.TempDir())
	h2.tt.Resize(900, 620)
	h2.a.showPullRequestsNavigator()
	h2.tt.SetDark(false)
	save(h2, "pr-nav-untrusted-light.png")

	h3 := newHarness(t, t.TempDir())
	h3.tt.Resize(900, 620)
	h3.a.git.root = h3.a.root
	h3.a.trust()
	stubPRNavigator(t,
		func(context.Context, string, string) []prRemoteChoice {
			return []prRemoteChoice{{Name: "origin", Repo: github.RepoRef{Host: "ghe.corp.internal", Owner: "platform", Name: "see"}}}
		},
		func(context.Context, *github.Client, github.RepoRef, github.ListOptions) (*github.PullRequestList, error) {
			return nil, &github.NotAuthenticatedError{Host: "ghe.corp.internal"}
		},
	)
	h3.a.showPullRequestsNavigator()
	h3.settle(func() bool { return !h3.a.github.nav.loading })
	h3.tt.SetDark(true)
	save(h3, "pr-nav-auth-ghe-dark.png")
}
