package app

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"see/internal/git"
	"see/internal/github"
	"see/locales"
)

// Testable seams for Pull Requests navigator fetching & remote discovery.
var (
	prNavThrottle    = 60 * time.Second
	prNavLoadTimeout = 30 * time.Second
	prProactiveFetch = func() bool { return !mobileUI && watchFiles != nil }
	prListFetch      = func(ctx context.Context, client *github.Client, repo github.RepoRef, opts github.ListOptions) (*github.PullRequestList, error) {
		return client.ListPullRequests(ctx, repo, opts)
	}
	prResolveRemotes = resolveGitHubRemotesForDir
)

type githubAppState struct {
	client *github.Client
	nav    prNavigatorState
}

type prNavPreset int

const (
	prPresetOpen prNavPreset = iota
	prPresetReviewRequested
	prPresetMine
	prPresetDraft
	prPresetClosed
)

type prRemoteChoice struct {
	Name       string
	Repo       github.RepoRef
	GHResolved string
	IsTracking bool
}

type prNavigatorState struct {
	viewRevision      *ui.Signal[uint64]
	listRevision      *ui.Signal[uint64]
	scroll            *ui.ScrollState
	listTabScroll     *ui.ScrollState
	remotes           []prRemoteChoice
	selectedRemote    string
	selectedRepo      github.RepoRef
	preset            prNavPreset
	presetSig         *ui.Signal[prNavPreset]
	filterText        string
	filterSig         *ui.Signal[string]
	urlInput          string
	urlSig            *ui.Signal[string]
	urlError          string
	showURLInput      bool
	lists             map[string]*github.PullRequestList
	openLoaded        map[string]bool
	lastFetch         map[string]time.Time
	loading           bool
	loadingMore       bool
	seq               uint64
	err               error
	rateLimitedMsg    string
	openRemoteMenu    *ui.Signal[bool]
	openTabRemoteMenu *ui.Signal[bool]
	openPresetMenu    *ui.Signal[bool]
	closedStacks      map[int]bool
	cancel            context.CancelFunc
}

func (a *App) prNavRevision() *ui.Signal[uint64] {
	if a.github.nav.viewRevision == nil {
		a.github.nav.viewRevision = ui.NewSignal(uint64(0))
	}
	return a.github.nav.viewRevision
}

func (a *App) prNavListRevision() *ui.Signal[uint64] {
	if a.github.nav.listRevision == nil {
		a.github.nav.listRevision = ui.NewSignal(uint64(0))
	}
	return a.github.nav.listRevision
}

func (a *App) prNavPresetSignal() *ui.Signal[prNavPreset] {
	if a.github.nav.presetSig == nil {
		a.github.nav.presetSig = ui.NewSignal(a.github.nav.preset)
	}
	return a.github.nav.presetSig
}

func (a *App) prNavFilterSignal() *ui.Signal[string] {
	if a.github.nav.filterSig == nil {
		a.github.nav.filterSig = ui.NewSignal(a.github.nav.filterText)
	}
	return a.github.nav.filterSig
}

func (a *App) prNavURLSignal() *ui.Signal[string] {
	if a.github.nav.urlSig == nil {
		a.github.nav.urlSig = ui.NewSignal(a.github.nav.urlInput)
	}
	return a.github.nav.urlSig
}

func (a *App) bumpPRNav() {
	bumpGitView(a.prNavRevision())
	bumpGitView(a.prNavListRevision())
}

func (a *App) bumpPRNavList() {
	bumpGitView(a.prNavListRevision())
}

func (a *App) prNavEnabled() bool {
	if a.cfg == nil {
		return true
	}
	return a.cfg.Modules.GitEnabled() && a.cfg.Modules.RemoteEnabled()
}

func (a *App) prRepoKey(repo github.RepoRef) string {
	return repo.Host + "/" + repo.FullName()
}

func (a *App) currentPRList() *github.PullRequestList {
	if !a.github.nav.selectedRepo.Valid() || a.github.nav.lists == nil {
		return nil
	}
	return a.github.nav.lists[a.prRepoKey(a.github.nav.selectedRepo)]
}

func (a *App) prReviewRequestedCount() int {
	if !a.workspaceTrusted() || !a.prNavEnabled() {
		return 0
	}
	if list := a.currentPRList(); list != nil {
		return list.ReviewRequestedCount
	}
	return 0
}

func (a *App) showPullRequestsNavigator() {
	if !a.prNavEnabled() {
		return
	}
	a.sidebarOff.Set(false)
	if a.rightNavigator == navPullRequests {
		a.setRightSidebarOpen(true)
		a.setRightSidebarTab(rightSidebarNavigatorTab)
	} else {
		a.navigator.Set(navPullRequests)
	}
	if a.workspaceTrusted() && a.focus != nil && len(a.focus.order) == 0 {
		a.openPullRequestsListTab()
	}
	a.refreshPullRequestsIfStale(false)
}

func (a *App) openPullRequestURLPrompt() {
	if !a.prNavEnabled() {
		return
	}
	a.showPullRequestsNavigator()
	a.github.nav.showURLInput = true
	a.github.nav.urlError = ""
	a.bumpPRNav()
}

func (a *App) resetPRNavigator() {
	if a.github.nav.cancel != nil {
		a.github.nav.cancel()
		a.github.nav.cancel = nil
	}
	rev := a.github.nav.viewRevision
	listRev := a.github.nav.listRevision
	a.github.nav = prNavigatorState{viewRevision: rev, listRevision: listRev}
	a.bumpPRNav()
}

func (a *App) invalidatePRNavAfterMutation(repo github.RepoRef) {
	if a.github.client != nil && repo.Valid() {
		a.github.client.InvalidateRepo(repo)
	}
	if a.github.nav.lastFetch != nil && repo.Valid() {
		delete(a.github.nav.lastFetch, a.prRepoKey(repo))
	}
	if a.workspaceTrusted() && a.prNavEnabled() && repo.Valid() &&
		strings.EqualFold(a.github.nav.selectedRepo.FullName(), repo.FullName()) &&
		strings.EqualFold(a.github.nav.selectedRepo.Host, repo.Host) {
		a.refreshPullRequestsIfStale(true)
	}
}

func resolveGitHubRemotesForDir(ctx context.Context, dir, upstream string) []prRemoteChoice {
	if dir == "" {
		return nil
	}
	targets := git.RemoteTargets(ctx, dir, upstream)
	seen := make(map[string]bool, len(targets))
	out := make([]prRemoteChoice, 0, len(targets))
	for _, t := range targets {
		ref, err := github.ParseRepoURL(t.FetchURL)
		if err != nil {
			ref, err = github.ParseRepoURL(t.WebURL)
		}
		if err != nil || !ref.Valid() {
			continue
		}
		key := t.Name + "\x00" + ref.Host + "/" + ref.FullName()
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, prRemoteChoice{
			Name:       t.Name,
			Repo:       ref,
			GHResolved: t.GHResolved,
			IsTracking: t.IsTracking,
		})
	}
	return out
}

func (a *App) prWorkspaceRoot() string {
	if a.git.root != "" {
		return a.git.root
	}
	return a.root
}

// refreshPullRequestsIfStale loads or revalidates the Pull Requests list using SWR.
// It is strictly gated on workspace trust: untrusted workspaces perform zero git/gh/network calls.
func (a *App) refreshPullRequestsIfStale(force bool) {
	if a.wsCtx == nil || !a.workspaceTrusted() || !a.prNavEnabled() {
		a.bumpPRNav()
		return
	}
	root := a.prWorkspaceRoot()
	if root == "" {
		a.bumpPRNav()
		return
	}

	nav := &a.github.nav
	if !force && nav.loading {
		return
	}
	if !force && nav.selectedRepo.Valid() && nav.lastFetch != nil {
		if ts, ok := nav.lastFetch[a.prRepoKey(nav.selectedRepo)]; ok && time.Since(ts) < prNavThrottle {
			return
		}
	}

	if nav.cancel != nil {
		nav.cancel()
	}
	nav.seq++
	seq, gen := nav.seq, a.gen
	nav.loading = true
	if force {
		nav.err = nil
		nav.rateLimitedMsg = ""
	}
	a.bumpPRNav()

	parent := a.wsCtx
	ctx, cancel := context.WithTimeout(parent, prNavLoadTimeout)
	nav.cancel = cancel

	selectedRemote := nav.selectedRemote
	selectedRepo := nav.selectedRepo
	branch := a.git.branch
	upstream := a.git.upstream
	includeClosed := nav.preset == prPresetClosed
	client := a.githubClient()
	resolveRemotes := prResolveRemotes
	fetch := prListFetch

	a.safeGo("app/pr_navigator/refresh", func() {
		defer cancel()
		remotes := resolveRemotes(ctx, root, upstream)
		repo := selectedRepo
		chosenName := selectedRemote
		if chosenName != "" {
			found := false
			for _, rc := range remotes {
				if rc.Name == chosenName {
					repo = rc.Repo
					found = true
					break
				}
			}
			if !found {
				chosenName = ""
				repo = github.RepoRef{}
			}
		}
		if !repo.Valid() && len(remotes) > 0 {
			repo = remotes[0].Repo
			chosenName = remotes[0].Name
		}

		var list *github.PullRequestList
		var fetchErr error
		if repo.Valid() {
			list, fetchErr = fetch(ctx, client, repo, github.ListOptions{
				CurrentBranch: branch,
				First:         50,
				IncludeClosed: includeClosed,
			})
		}

		ctxErr := ctx.Err()
		a.post.Post(func() {
			if a.gen != gen || a.github.nav.seq != seq || !a.workspaceTrusted() {
				return
			}
			a.github.nav.cancel = nil
			a.github.nav.loading = false
			defer a.bumpPRNav()
			if ctxErr != nil {
				return
			}
			a.github.nav.remotes = remotes
			a.github.nav.selectedRemote = chosenName
			a.github.nav.selectedRepo = repo
			if !repo.Valid() {
				a.github.nav.err = nil
				return
			}
			key := a.prRepoKey(repo)
			if fetchErr != nil {
				var rlErr *github.RateLimitError
				if errors.As(fetchErr, &rlErr) && a.github.nav.lists != nil && a.github.nav.lists[key] != nil {
					a.github.nav.rateLimitedMsg = rlErr.Error()
					return
				}
				a.github.nav.err = fetchErr
				return
			}
			a.github.nav.err = nil
			a.github.nav.rateLimitedMsg = ""
			if a.github.nav.lists == nil {
				a.github.nav.lists = map[string]*github.PullRequestList{}
			}
			if a.github.nav.openLoaded == nil {
				a.github.nav.openLoaded = map[string]bool{}
			}
			if a.github.nav.lastFetch == nil {
				a.github.nav.lastFetch = map[string]time.Time{}
			}
			if includeClosed {
				prev := a.github.nav.lists[key]
				if prev == nil {
					prev = &github.PullRequestList{Repo: repo}
				}
				prev.Closed = list.Closed
				prev.HasNextClosed = list.HasNextClosed
				prev.EndCursorClosed = list.EndCursorClosed
				a.github.nav.lists[key] = prev
			} else {
				if prev := a.github.nav.lists[key]; prev != nil && len(prev.Closed) > 0 {
					list.Closed = prev.Closed
					list.HasNextClosed = prev.HasNextClosed
					list.EndCursorClosed = prev.EndCursorClosed
				}
				a.github.nav.lists[key] = list
				a.github.nav.openLoaded[key] = true
				a.github.nav.lastFetch[key] = time.Now()
			}
		})
	})
}

func (a *App) loadMorePullRequests() {
	if a.wsCtx == nil || !a.workspaceTrusted() || !a.prNavEnabled() {
		return
	}
	nav := &a.github.nav
	if nav.loading || nav.loadingMore || !nav.selectedRepo.Valid() {
		return
	}
	list := a.currentPRList()
	if list == nil {
		return
	}
	includeClosed := nav.preset == prPresetClosed
	var cursor string
	if includeClosed {
		if !list.HasNextClosed || list.EndCursorClosed == "" {
			return
		}
		cursor = list.EndCursorClosed
	} else {
		if !list.HasNextOpen || list.EndCursorOpen == "" {
			return
		}
		cursor = list.EndCursorOpen
	}

	nav.loadingMore = true
	seq, gen := nav.seq, a.gen
	repo := nav.selectedRepo
	branch := a.git.branch
	client := a.githubClient()
	fetch := prListFetch
	a.bumpPRNav()

	ctx, cancel := context.WithTimeout(a.wsCtx, prNavLoadTimeout)
	a.safeGo("app/pr_navigator/loadMore", func() {
		defer cancel()
		opts := github.ListOptions{
			CurrentBranch: branch,
			First:         50,
			IncludeClosed: includeClosed,
		}
		if includeClosed {
			opts.ClosedAfter = cursor
		} else {
			opts.After = cursor
		}
		nextPage, err := fetch(ctx, client, repo, opts)
		a.post.Post(func() {
			if a.gen != gen || a.github.nav.seq != seq || !a.workspaceTrusted() {
				return
			}
			a.github.nav.loadingMore = false
			defer a.bumpPRNav()
			if err != nil {
				a.github.nav.err = err
				return
			}
			cur := a.currentPRList()
			if cur == nil {
				return
			}
			if includeClosed {
				cur.Closed = dedupePRSummaries(cur.Closed, nextPage.Closed)
				cur.HasNextClosed = nextPage.HasNextClosed
				cur.EndCursorClosed = nextPage.EndCursorClosed
			} else {
				merged := dedupePRSummaries(cur.Open, nextPage.Open)
				cur.Forest = github.BuildStacks(repo.FullName(), cur.DefaultBranch, merged)
				cur.Open = merged
				cur.HasNextOpen = nextPage.HasNextOpen
				cur.EndCursorOpen = nextPage.EndCursorOpen
			}
		})
	})
}

func dedupePRSummaries(existing, added []github.PullRequestSummary) []github.PullRequestSummary {
	out := make([]github.PullRequestSummary, 0, len(existing)+len(added))
	seen := make(map[int]int, len(existing)+len(added))
	for _, pr := range existing {
		seen[pr.Number] = len(out)
		out = append(out, pr)
	}
	for _, pr := range added {
		if idx, ok := seen[pr.Number]; ok {
			out[idx].ReviewRequested = out[idx].ReviewRequested || pr.ReviewRequested
			out[idx].AuthoredByViewer = out[idx].AuthoredByViewer || pr.AuthoredByViewer
			continue
		}
		seen[pr.Number] = len(out)
		out = append(out, pr)
	}
	return out
}

func (a *App) switchPRRemote(name string) {
	nav := &a.github.nav
	for _, rc := range nav.remotes {
		if rc.Name == name {
			nav.selectedRemote = rc.Name
			nav.selectedRepo = rc.Repo
			nav.err = nil
			nav.rateLimitedMsg = ""
			a.bumpPRNav()
			a.refreshPullRequestsIfStale(true)
			return
		}
	}
}

func (a *App) setPRNavPreset(preset prNavPreset) {
	if a.github.nav.preset == preset {
		return
	}
	a.github.nav.preset = preset
	a.prNavPresetSignal().Set(preset)
	a.bumpPRNavList()
	if preset == prPresetClosed {
		if list := a.currentPRList(); list == nil || len(list.Closed) == 0 {
			a.refreshPullRequestsIfStale(true)
		}
		return
	}
	if a.github.nav.selectedRepo.Valid() && !a.github.nav.openLoaded[a.prRepoKey(a.github.nav.selectedRepo)] {
		a.refreshPullRequestsIfStale(true)
	}
}

func (a *App) submitPRURLOrNumber(raw string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return
	}
	if strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://") {
		if err := a.openPullRequestByURL(raw); err != nil {
			a.github.nav.urlError = err.Error()
			a.bumpPRNav()
			return
		}
		a.github.nav.urlInput = ""
		if a.github.nav.urlSig != nil {
			a.github.nav.urlSig.Set("")
		}
		a.github.nav.urlError = ""
		a.github.nav.showURLInput = false
		a.bumpPRNav()
		return
	}
	n, err := strconv.Atoi(strings.TrimPrefix(raw, "#"))
	if err != nil || n < 1 {
		a.github.nav.urlError = locales.PrPositiveNumber()
		a.bumpPRNav()
		return
	}
	if !a.github.nav.selectedRepo.Valid() {
		a.github.nav.urlError = prText("prNavNoRemote")
		a.bumpPRNav()
		return
	}
	a.github.nav.urlInput = ""
	if a.github.nav.urlSig != nil {
		a.github.nav.urlSig.Set("")
	}
	a.github.nav.urlError = ""
	a.github.nav.showURLInput = false
	a.bumpPRNav()
	a.openPullRequestByRef(a.github.nav.selectedRepo, n)
}

func prMatchesFilter(pr github.PullRequestSummary, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	if strings.HasPrefix(q, "#") {
		if strconv.Itoa(pr.Number) == strings.TrimPrefix(q, "#") {
			return true
		}
	}
	if strings.Contains(strconv.Itoa(pr.Number), q) ||
		strings.Contains(strings.ToLower(pr.Title), q) ||
		strings.Contains(strings.ToLower(pr.Author), q) ||
		strings.Contains(strings.ToLower(pr.HeadRefName), q) ||
		strings.Contains(strings.ToLower(pr.BaseRefName), q) {
		return true
	}
	for _, lbl := range pr.Labels {
		if strings.Contains(strings.ToLower(lbl), q) {
			return true
		}
	}
	return false
}

func prMatchesPreset(pr github.PullRequestSummary, preset prNavPreset) bool {
	switch preset {
	case prPresetReviewRequested:
		return pr.ReviewRequested
	case prPresetMine:
		return pr.AuthoredByViewer
	case prPresetDraft:
		return pr.IsDraft
	case prPresetClosed:
		return strings.EqualFold(pr.State, "CLOSED") || strings.EqualFold(pr.State, "MERGED")
	default:
		return strings.EqualFold(pr.State, "OPEN")
	}
}

func filteredPRListItems(list *github.PullRequestList, preset prNavPreset, query string) []github.PullRequestSummary {
	if list == nil {
		return nil
	}
	src := list.Open
	if preset == prPresetClosed {
		src = list.Closed
	}
	out := make([]github.PullRequestSummary, 0, len(src))
	for _, pr := range src {
		if !prMatchesPreset(pr, preset) {
			continue
		}
		if !prMatchesFilter(pr, query) {
			continue
		}
		out = append(out, pr)
	}
	return out
}
