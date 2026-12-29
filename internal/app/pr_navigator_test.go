package app

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"see/internal/config"
	"see/internal/github"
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
