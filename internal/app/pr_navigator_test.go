package app

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"see/internal/config"
	"see/internal/github"
	"see/locales"
)

func stubPRNavigator(
	t *testing.T,
	resolve func(context.Context, string, string) []prRemoteChoice,
	fetch func(context.Context, *github.Client, github.RepoRef, github.ListOptions) (*github.PullRequestList, error),
) {
	t.Helper()
	origResolve, origFetch := prResolveRemotes, prListFetch
	if resolve != nil {
		prResolveRemotes = resolve
	}
	if fetch != nil {
		prListFetch = fetch
	}
	t.Cleanup(func() {
		prResolveRemotes = origResolve
		prListFetch = origFetch
	})
}

func TestPRNavigatorUntrustedZeroNetworkAndTrustCTA(t *testing.T) {
	isolatePRStateHome(t)
	h := newHarness(t, t.TempDir())

	var resolveCalls, fetchCalls atomic.Int32
	stubPRNavigator(t,
		func(context.Context, string, string) []prRemoteChoice {
			resolveCalls.Add(1)
			return nil
		},
		func(context.Context, *github.Client, github.RepoRef, github.ListOptions) (*github.PullRequestList, error) {
			fetchCalls.Add(1)
			return nil, nil
		},
	)

	h.a.showPullRequestsNavigator()
	h.tt.Frame()

	if h.a.navigator.Get() != navPullRequests {
		t.Fatalf("navigator = %d, want navPullRequests (%d)", h.a.navigator.Get(), navPullRequests)
	}
	if resolveCalls.Load() != 0 || fetchCalls.Load() != 0 {
		t.Fatalf("untrusted workspace must perform zero remote/GitHub calls: resolve=%d fetch=%d", resolveCalls.Load(), fetchCalls.Load())
	}
	if _, ok := h.tt.Find(prText("prNavTrustAction")); !ok {
		t.Fatal("expected Trust Workspace CTA button in untrusted Pull Requests navigator")
	}
}

func TestPRNavigatorProactiveFetchBadgeAndSWRThrottle(t *testing.T) {
	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.git.root = root
	h.a.git.branch = "feat/ui"

	repo := github.RepoRef{Host: "github.com", Owner: "wibus-wee", Name: "see"}
	var fetchCalls atomic.Int32
	stubPRNavigator(t,
		func(context.Context, string, string) []prRemoteChoice {
			return []prRemoteChoice{{Name: "origin", Repo: repo}}
		},
		func(_ context.Context, _ *github.Client, gotRepo github.RepoRef, opts github.ListOptions) (*github.PullRequestList, error) {
			fetchCalls.Add(1)
			prs := []github.PullRequestSummary{
				{Number: 10, Title: "Review me", State: "OPEN", Author: "bob", ReviewRequested: true, HeadRefName: "feat/ui", BaseRefName: "main", HeadRepoFullName: gotRepo.FullName(), UpdatedAt: time.Now()},
			}
			return &github.PullRequestList{
				Repo:                 gotRepo,
				DefaultBranch:        "main",
				ViewerLogin:          "wibus",
				Open:                 prs,
				BranchPR:             &prs[0],
				ReviewRequestedCount: 2,
				Forest:               github.BuildStacks(gotRepo.FullName(), "main", prs),
				FetchedAt:            time.Now(),
			}, nil
		},
	)

	// Trusting the workspace triggers proactive fetch without visiting navPullRequests.
	origProactive := prProactiveFetch
	prProactiveFetch = func() bool { return true }
	t.Cleanup(func() { prProactiveFetch = origProactive })
	h.a.trust()
	h.settle(func() bool { return !h.a.github.nav.loading && h.a.currentPRList() != nil })

	if fetchCalls.Load() != 1 {
		t.Fatalf("expected 1 proactive fetch on trust, got %d", fetchCalls.Load())
	}
	if got := h.a.prReviewRequestedCount(); got != 2 {
		t.Fatalf("prReviewRequestedCount = %d, want 2", got)
	}

	// Opening navPullRequests within the 60s throttle window serves cached SWR data without re-fetching.
	h.a.showPullRequestsNavigator()
	h.tt.Frame()
	if fetchCalls.Load() != 1 {
		t.Fatalf("expected SWR throttle to avoid immediate re-fetch, got %d calls", fetchCalls.Load())
	}

	// Explicit force refresh bypasses the throttle.
	h.a.refreshPullRequestsIfStale(true)
	h.settle(func() bool { return !h.a.github.nav.loading })
	if fetchCalls.Load() != 2 {
		t.Fatalf("expected force refresh to re-fetch, got %d calls", fetchCalls.Load())
	}
}

func TestPRNavigatorPresetsRealTimeFilterAndRemoteSwitch(t *testing.T) {
	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.git.root = root
	h.a.trust()

	upstream := github.RepoRef{Host: "github.com", Owner: "upstream-org", Name: "see"}
	origin := github.RepoRef{Host: "github.com", Owner: "me", Name: "see"}

	var closedRequested atomic.Int32
	stubPRNavigator(t,
		func(context.Context, string, string) []prRemoteChoice {
			return []prRemoteChoice{
				{Name: "upstream", Repo: upstream},
				{Name: "origin", Repo: origin},
			}
		},
		func(_ context.Context, _ *github.Client, repo github.RepoRef, opts github.ListOptions) (*github.PullRequestList, error) {
			if opts.IncludeClosed {
				closedRequested.Add(1)
				return &github.PullRequestList{
					Repo:   repo,
					Closed: []github.PullRequestSummary{{Number: 99, Title: "Merged old fix", State: "MERGED", Author: "me"}},
				}, nil
			}
			if repo.Owner == "me" {
				return &github.PullRequestList{
					Repo: repo,
					Open: []github.PullRequestSummary{{Number: 5, Title: "Fork experiment", State: "OPEN", Author: "me", AuthoredByViewer: true}},
				}, nil
			}
			open := []github.PullRequestSummary{
				{Number: 1, Title: "Add parser", State: "OPEN", Author: "alice", ReviewRequested: true, Labels: []string{"core"}},
				{Number: 2, Title: "WIP theme", State: "OPEN", IsDraft: true, Author: "me", AuthoredByViewer: true, HeadRefName: "feat/theme"},
			}
			return &github.PullRequestList{
				Repo:                 repo,
				Open:                 open,
				ReviewRequestedCount: 1,
				Forest:               github.BuildStacks(repo.FullName(), "main", open),
			}, nil
		},
	)

	h.a.showPullRequestsNavigator()
	h.settle(func() bool { return !h.a.github.nav.loading && h.a.currentPRList() != nil })

	list := h.a.currentPRList()
	if got := filteredPRListItems(list, prPresetReviewRequested, ""); len(got) != 1 || got[0].Number != 1 {
		t.Fatalf("review requested filter = %+v, want [#1]", got)
	}
	if got := filteredPRListItems(list, prPresetDraft, ""); len(got) != 1 || got[0].Number != 2 {
		t.Fatalf("draft filter = %+v, want [#2]", got)
	}
	if got := filteredPRListItems(list, prPresetOpen, "core"); len(got) != 1 || got[0].Number != 1 {
		t.Fatalf("label filter = %+v, want [#1]", got)
	}
	if got := filteredPRListItems(list, prPresetOpen, "#2"); len(got) != 1 || got[0].Number != 2 {
		t.Fatalf("#number filter = %+v, want [#2]", got)
	}

	// Switching to Closed preset lazy-loads closed/merged PRs.
	h.a.setPRNavPreset(prPresetClosed)
	h.settle(func() bool { return !h.a.github.nav.loading })
	if closedRequested.Load() != 1 || len(h.a.currentPRList().Closed) != 1 {
		t.Fatalf("expected lazy closed fetch: calls=%d closed=%+v", closedRequested.Load(), h.a.currentPRList().Closed)
	}

	// Switching remote updates selectedRepo and fetches that remote's list.
	h.a.setPRNavPreset(prPresetOpen)
	h.a.switchPRRemote("origin")
	h.settle(func() bool { return !h.a.github.nav.loading })
	if h.a.github.nav.selectedRepo != origin || len(h.a.currentPRList().Open) != 1 || h.a.currentPRList().Open[0].Number != 5 {
		t.Fatalf("remote switch to origin failed: repo=%+v list=%+v", h.a.github.nav.selectedRepo, h.a.currentPRList())
	}
}

func TestPRNavigatorAuthErrorCardAndModuleToggle(t *testing.T) {
	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.git.root = root
	h.a.trust()

	ghe := github.RepoRef{Host: "ghe.corp.internal", Owner: "eng", Name: "see"}
	stubPRNavigator(t,
		func(context.Context, string, string) []prRemoteChoice {
			return []prRemoteChoice{{Name: "origin", Repo: ghe}}
		},
		func(context.Context, *github.Client, github.RepoRef, github.ListOptions) (*github.PullRequestList, error) {
			return nil, &github.NotAuthenticatedError{Host: "ghe.corp.internal"}
		},
	)

	h.a.showPullRequestsNavigator()
	h.settle(func() bool { return !h.a.github.nav.loading })
	h.tt.Frame()

	if _, ok := h.tt.Find(prText("prNavCopyCommand")); !ok {
		t.Fatal("expected Copy command CTA when gh is not authenticated for host")
	}

	// Moving navPullRequests to the right sidebar works like other navigators.
	h.a.moveNavigatorRight(navPullRequests)
	if h.a.rightNavigator != navPullRequests {
		t.Fatalf("rightNavigator = %d, want navPullRequests", h.a.rightNavigator)
	}

	// Disabling Remote module hides navPullRequests cleanly.
	prev := h.a.cfg.Modules
	disabled := false
	h.a.cfg.Modules = config.ModulesConfig{Remote: &disabled}
	h.a.applyModuleTogglesDiff(prev)
	if h.a.rightNavigator == navPullRequests || h.a.prNavEnabled() {
		t.Fatal("disabling Remote module did not hide navPullRequests")
	}
}

func TestTrustRevocationClearsGitHubClientAndDropsInFlightFetch(t *testing.T) {
	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.git.root = root
	h.a.trust()

	repo := github.RepoRef{Host: "github.com", Owner: "o", Name: "r"}
	started := make(chan struct{})
	release := make(chan struct{})
	stubPRNavigator(t,
		func(context.Context, string, string) []prRemoteChoice {
			return []prRemoteChoice{{Name: "origin", Repo: repo}}
		},
		func(ctx context.Context, _ *github.Client, gotRepo github.RepoRef, _ github.ListOptions) (*github.PullRequestList, error) {
			close(started)
			<-release
			return &github.PullRequestList{
				Repo: gotRepo,
				Open: []github.PullRequestSummary{{Number: 77, Title: "Should be dropped", State: "OPEN"}},
			}, nil
		},
	)

	h.a.showPullRequestsNavigator()
	<-started

	// Revoke trust while fetch is in flight.
	h.a.removeTrust(root)
	close(release)
	h.settle(func() bool { return !h.a.github.nav.loading })

	if h.a.github.client != nil {
		t.Fatal("revoking trust must clear in-memory GitHub client and tokens")
	}
	if h.a.currentPRList() != nil {
		t.Fatalf("in-flight GitHub response populated state after trust revocation: %+v", h.a.currentPRList())
	}
}

func TestPRNavigatorRendersInlinePRListAndOptionalFullWidthTab(t *testing.T) {
	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.git.root = root
	h.a.git.branch = "feat/standalone"
	h.a.trust()

	repo := github.RepoRef{Host: "github.com", Owner: "wibus-wee", Name: "see"}
	now := time.Now()
	prs := []github.PullRequestSummary{
		{
			Number: 101, Title: "Stack base PR", State: "OPEN", Author: "wibus",
			BaseRefName: "main", HeadRefName: "feat/base", BaseSHA: "b0", HeadSHA: "s101",
			HeadRepoFullName: repo.FullName(), UpdatedAt: now.Add(-2 * time.Hour),
		},
		{
			Number: 102, Title: "Stack child PR", State: "OPEN", IsDraft: true, Author: "wibus",
			BaseRefName: "feat/base", HeadRefName: "feat/child", BaseSHA: "s101", HeadSHA: "s102",
			HeadRepoFullName: repo.FullName(), UpdatedAt: now.Add(-1 * time.Hour),
		},
		{
			Number: 205, Title: "Standalone bug fix", State: "OPEN", Author: "alice",
			BaseRefName: "main", HeadRefName: "feat/standalone", BaseSHA: "b0", HeadSHA: "s205",
			HeadRepoFullName: repo.FullName(), ReviewRequested: true, UpdatedAt: now.Add(-10 * time.Minute),
		},
	}

	origByRepo := prReviewLoadByRepo
	t.Cleanup(func() { prReviewLoadByRepo = origByRepo })
	var loadedPR atomic.Int32
	prReviewLoadByRepo = func(_ context.Context, _ *github.Client, gotRepo github.RepoRef, number int) (*github.Review, error) {
		loadedPR.Store(int32(number))
		return &github.Review{
			Repo:        gotRepo,
			Number:      number,
			Title:       "Standalone bug fix",
			URL:         "https://github.com/wibus-wee/see/pull/205",
			State:       "OPEN",
			HeadSHA:     "s205",
			BaseRefName: "main",
			HeadRefName: "feat/standalone",
			Diff:        samplePRPatch,
		}, nil
	}

	stubPRNavigator(t,
		func(context.Context, string, string) []prRemoteChoice {
			return []prRemoteChoice{{Name: "origin", Repo: repo}}
		},
		func(context.Context, *github.Client, github.RepoRef, github.ListOptions) (*github.PullRequestList, error) {
			return &github.PullRequestList{
				Repo:                 repo,
				DefaultBranch:        "main",
				ViewerLogin:          "wibus",
				Open:                 prs,
				BranchPR:             &prs[2],
				ReviewRequestedCount: 1,
				Forest:               github.BuildStacks(repo.FullName(), "main", prs),
				FetchedAt:            now,
			}, nil
		},
	)

	// Opening the PR navigator renders PRs directly in the sidebar without auto-opening the full-width tab.
	h.a.showPullRequestsNavigator()
	h.settle(func() bool { return !h.a.github.nav.loading && h.a.currentPRList() != nil })
	h.tt.Frame()

	if h.a.isPRListTabActive() {
		t.Fatal("opening PR navigator must not auto-open the optional full-width Pull Requests tab")
	}
	for _, want := range []string{"#101 Stack base PR", "#102 Stack child PR", "#205 Standalone bug fix"} {
		if _, ok := h.tt.Find(want); !ok {
			t.Fatalf("expected PR row %q to be rendered directly in sidebar", want)
		}
	}

	// Collapsing a stack hides its child rows; re-expanding restores them.
	if err := h.tt.Click("Toggle stack #101"); err != nil {
		t.Fatalf("failed to click stack disclosure toggle: %v", err)
	}
	h.tt.Frame()
	if _, ok := h.tt.Find("#101 Stack base PR"); ok {
		t.Fatal("expected collapsed stack to hide child PR #101")
	}
	if err := h.tt.Click("Toggle stack #101"); err != nil {
		t.Fatalf("failed to re-expand stack disclosure toggle: %v", err)
	}
	h.tt.Frame()
	if _, ok := h.tt.Find("#101 Stack base PR"); !ok {
		t.Fatal("expected re-expanded stack to show child PR #101")
	}

	// Switching preset filters the inline sidebar list directly.
	h.a.setPRNavPreset(prPresetDraft)
	h.tt.Frame()
	if _, ok := h.tt.Find("#102 Stack child PR"); !ok {
		t.Fatal("expected Draft preset to keep #102 in sidebar")
	}
	if _, ok := h.tt.Find("#205 Standalone bug fix"); ok {
		t.Fatal("expected Draft preset to hide non-draft #205 in sidebar")
	}
	h.a.setPRNavPreset(prPresetOpen)
	h.tt.Frame()

	// Clicking a standalone PR row in the sidebar opens its review tab.
	if err := h.tt.Click("#205 Standalone bug fix"); err != nil {
		t.Fatalf("failed to click standalone PR #205 in sidebar: %v", err)
	}
	h.settle(func() bool { return loadedPR.Load() == 205 })

	// Expanding into the optional full-width Pull Requests tab works via header button.
	if err := h.tt.Click(locales.MsgOpenInTab()); err != nil {
		t.Fatalf("failed to click optional full-width Pull Requests tab button: %v", err)
	}
	h.tt.Frame()
	if !h.a.isPRListTabActive() {
		t.Fatal("expected clicking OpenInTab button to activate optional full-width Pull Requests tab")
	}
}
