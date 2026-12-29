package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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
	viewRevision   *ui.Signal[uint64]
	listRevision   *ui.Signal[uint64]
	scroll         *ui.ScrollState
	remotes        []prRemoteChoice
	selectedRemote string
	selectedRepo   github.RepoRef
	preset         prNavPreset
	filterText     string
	filterSig      *ui.Signal[string]
	urlInput       string
	urlSig         *ui.Signal[string]
	urlError       string
	showURLInput   bool
	lists          map[string]*github.PullRequestList
	openLoaded     map[string]bool
	lastFetch      map[string]time.Time
	loading        bool
	loadingMore    bool
	seq            uint64
	err            error
	rateLimitedMsg string
	openRemoteMenu *ui.Signal[bool]
	cancel         context.CancelFunc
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
	a.bumpPRNav()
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

func (a *App) pullRequestsNavigator() {
	ui.DynamicOn(a.prNavRevision().Get, func(uint64) {
		a.renderPullRequestsNavigator()
	})
}

func (a *App) renderPullRequestsNavigator() {
	p := colors()
	nav := &a.github.nav
	if nav.scroll == nil {
		nav.scroll = ui.NewScrollState()
	}

	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Overflow(s.Clip)).Children(func() {
		a.prNavigatorHeader()

		if !a.workspaceTrusted() {
			a.prNavigatorUntrustedCard()
			return
		}

		if nav.showURLInput || (!nav.loading && !nav.selectedRepo.Valid()) {
			a.prNavigatorURLBar()
		}

		if nav.err != nil {
			a.prNavigatorErrorCard(nav.err)
			if a.currentPRList() == nil {
				return
			}
		}

		if nav.rateLimitedMsg != "" {
			ui.Text(prText("prNavRateLimited")).Style(s.Padding(6, 10), s.FontSize(11), s.Background(p.InfoBg), s.Width(s.Fill))
		}

		if !nav.selectedRepo.Valid() {
			if nav.loading {
				ui.Row().Style(s.Padding(12), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Spinner()
					ui.Text(prText("prWorking")).Style(s.FontSize(12), s.TextColor(p.Muted))
				})
				return
			}
			ui.Text(prText("prNavNoRemote")).Style(s.Padding(10, 12), s.FontSize(12), s.TextColor(p.Muted), s.Width(s.Fill))
			return
		}

		list := a.currentPRList()
		a.prNavigatorPresets(list)
		a.prNavigatorFilterBar()

		if list == nil && nav.loading {
			ui.Row().Style(s.Padding(12), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Spinner()
				ui.Text(prText("prWorking")).Style(s.FontSize(12), s.TextColor(p.Muted))
			})
			return
		}

		ui.ScrollView().Key("pr-nav-scroll").Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).TrackScroll(nav.scroll).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(4, 6, 12, 6), s.Gap(4)).Children(func() {
				ui.DynamicOn(a.prNavListRevision().Get, func(uint64) {
					curList := a.currentPRList()
					if curList != nil && curList.BranchPR != nil && nav.preset != prPresetClosed && prMatchesFilter(*curList.BranchPR, nav.filterText) {
						a.prNavigatorBranchCard(curList, *curList.BranchPR)
					}
					a.prNavigatorListBody(curList)
					if curList != nil && ((nav.preset != prPresetClosed && curList.HasNextOpen) || (nav.preset == prPresetClosed && curList.HasNextClosed)) {
						ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(6, 0)).Children(func() {
							ui.Button(prText("prNavLoadMore")).Disabled(nav.loadingMore).OnClick(func() {
								a.loadMorePullRequests()
							})
						})
					}
				})
			})
		})
	})
}

func (a *App) prNavigatorHeader() {
	p := colors()
	nav := &a.github.nav
	ui.Row().Style(s.Width(s.Fill), s.Height(28), s.Padding(0, 8), s.Gap(4), s.Align(s.Center)).Children(func() {
		if nav.selectedRepo.Valid() {
			label := nav.selectedRepo.FullName()
			if nav.selectedRepo.Host != "github.com" {
				label = nav.selectedRepo.Host + "/" + label
			}
			if len(nav.remotes) > 1 {
				if nav.openRemoteMenu == nil {
					nav.openRemoteMenu = ui.NewSignal(false)
				}
				btn := ui.ButtonBase().Key("pr-remote-picker").Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(4), s.Padding(0, 6), s.Height(22), s.Radius(4), s.MinWidth(0), s.Shrink(1)).Tooltip(label)
				btn.Style(s.Hover(s.Background(p.Pill)))
				btn.Children(func() {
					ui.Text(label).Style(s.FontSize(11), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
					symbolIcon(icons.Chevron, 8, p.Muted).Style(s.Rotate(90))
				})
				btn.PopoverMenuButton(func(m *ui.Menu) {
					for _, rc := range nav.remotes {
						rc := rc
						itemLabel := fmt.Sprintf("%s  ·  %s", rc.Name, rc.Repo.FullName())
						if rc.Repo.Host != "github.com" {
							itemLabel += " (" + rc.Repo.Host + ")"
						}
						m.Item(itemLabel).OnClick(func() { a.switchPRRemote(rc.Name) })
					}
				}, ui.PopoverMenuButtonOptions{Open: nav.openRemoteMenu, Panel: popoverMenuPanel()})
			} else {
				ui.Text(label).Style(s.FontSize(11), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
			}
		} else {
			gitSidebarMainLabel(prText("prNavTitle"))
		}
		ui.Box().Style(s.Grow(1))
		if nav.loading {
			ui.Spinner().Style(s.FontSize(10))
		}
		glyphButton(icons.ReviewPR, prText("prNavOpenURLAction"), prText("prNavOpenURLPlaceholder"), nav.showURLInput, !a.workspaceTrusted()).OnClick(func() {
			nav.showURLInput = !nav.showURLInput
			nav.urlError = ""
			a.bumpPRNav()
		})
		glyphButton(icons.Refresh, locales.MsgRefresh(), locales.MsgRefresh(), false, !a.workspaceTrusted() || nav.loading).OnClick(func() {
			a.refreshPullRequestsIfStale(true)
		})
	})
}

func (a *App) prNavigatorUntrustedCard() {
	p := colors()
	ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
		ui.Text(prText("prNavTrustRequired")).Style(s.FontSize(12), s.TextColor(p.Muted), s.Width(s.Fill))
		ui.PrimaryButton(prText("prNavTrustAction")).OnClick(func() {
			a.requestTrust(func() { a.refreshPullRequestsIfStale(true) })
		})
	})
}

func (a *App) prNavigatorErrorCard(err error) {
	p := colors()
	c := ui.Current()
	ui.Column().Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(6), s.Background(p.InfoBg)).Children(func() {
		var authErr *github.NotAuthenticatedError
		switch {
		case errors.Is(err, github.ErrGHNotFound):
			ui.Text(prText("prNavGHMissing")).Style(s.FontSize(12), s.Width(s.Fill))
		case errors.As(err, &authErr):
			cmd := authErr.LoginCommand()
			ui.Text(prText("prNavAuthRequired")).Style(s.FontSize(12), s.Width(s.Fill))
			ui.Text(cmd).Style(s.Font("monospace"), s.FontSize(11), s.Padding(4, 6), s.Radius(4), s.Background(p.Editor), s.Width(s.Fill))
			ui.Row().Style(s.Gap(6)).Children(func() {
				ui.Button(prText("prNavCopyCommand")).OnClick(func() {
					c.Clipboard().SetText(cmd)
				})
				ui.Button(prText("prNavRecheck")).OnClick(func() {
					if a.github.client != nil {
						a.github.client.TokenProvider().Invalidate(authErr.Host)
					}
					a.refreshPullRequestsIfStale(true)
				})
			})
			return
		default:
			ui.Text(err.Error()).Style(s.FontSize(12), s.Width(s.Fill))
		}
		ui.Row().Style(s.Gap(6)).Children(func() {
			ui.Button(prText("prNavRecheck")).OnClick(func() {
				a.refreshPullRequestsIfStale(true)
			})
		})
	})
}

func (a *App) prNavigatorURLBar() {
	nav := &a.github.nav
	ui.Column().Style(s.Width(s.Fill), s.Padding(4, 8), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
			sig := a.prNavURLSignal()
			ui.TextInput(sig).Placeholder(prText("prNavOpenURLPlaceholder")).OnSubmit(func() {
				a.submitPRURLOrNumber(sig.Peek())
			}).Key("pr-nav-url-input").OnChange(func() {
				nav.urlInput = sig.Peek()
				nav.urlError = ""
			}).Style(s.Grow(1), s.Height(24), s.FontSize(11))
			ui.Button(prText("prNavOpenURLAction")).Style(s.Height(24), s.FontSize(11), s.Padding(0, 8)).OnClick(func() {
				a.submitPRURLOrNumber(nav.urlInput)
			})
		})
		if nav.urlError != "" {
			ui.Text(nav.urlError).Style(s.FontSize(11), s.TextColor(a.gitStatusColor('D')), s.Width(s.Fill))
		}
	})
}

func (a *App) prNavigatorPresets(list *github.PullRequestList) {
	p := colors()
	nav := &a.github.nav
	type presetItem struct {
		preset prNavPreset
		label  string
	}
	reviewLabel := prText("prNavPresetReviewRequested")
	if list != nil && list.ReviewRequestedCount > 0 {
		reviewLabel = fmt.Sprintf("%s · %d", reviewLabel, list.ReviewRequestedCount)
	}
	items := []presetItem{
		{prPresetOpen, prText("prNavPresetOpen")},
		{prPresetReviewRequested, reviewLabel},
		{prPresetMine, prText("prNavPresetMine")},
		{prPresetDraft, prText("prNavPresetDraft")},
		{prPresetClosed, prText("prNavPresetClosed")},
	}
	ui.ScrollView().Key("pr-nav-presets").Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill), s.Height(28)).Scrollbars(false).Children(func() {
		ui.Row().Style(s.Padding(2, 8), s.Gap(4), s.Align(s.Center)).Children(func() {
			for _, it := range items {
				it := it
				active := nav.preset == it.preset
				btn := ui.ButtonBase().Key("preset-"+strconv.Itoa(int(it.preset))).Style(s.Height(22), s.Padding(0, 8), s.Radius(11), s.Align(s.Center), s.Justify(s.Center)).Label(it.label)
				if active {
					btn.Style(s.Background(p.SelectedRow))
				} else {
					btn.Style(s.Hover(s.Background(p.Pill)))
				}
				btn.Children(func() {
					col := p.Muted
					if active {
						col = p.Text
					}
					ui.Text(it.label).Style(s.FontSize(11), s.TextColor(col), s.SingleLine(true))
				})
				btn.OnClick(func() { a.setPRNavPreset(it.preset) })
			}
		})
	})
}

func (a *App) prNavigatorFilterBar() {
	nav := &a.github.nav
	ui.Row().Style(s.Width(s.Fill), s.Padding(4, 8), s.Gap(4), s.Align(s.Center)).Children(func() {
		sig := a.prNavFilterSignal()
		ui.SearchField(sig).Key("pr-nav-filter").OnChange(func() {
			nav.filterText = sig.Peek()
			a.bumpPRNavList()
		}).Placeholder(prText("prNavFilterPlaceholder")).Label(prText("prNavFilterPlaceholder")).Style(s.Grow(1), s.Height(24), s.FontSize(11), s.Radius(6))

		ui.DynamicOn(a.prNavListRevision().Get, func(uint64) {
			raw := strings.TrimSpace(nav.filterText)
			if strings.HasPrefix(raw, "https://") || (strings.HasPrefix(raw, "#") && len(raw) > 1) {
				ui.Button(prText("prNavOpenURLAction")).Style(s.Height(24), s.FontSize(11), s.Padding(0, 8)).OnClick(func() {
					a.submitPRURLOrNumber(raw)
				})
			}
		})
	})
}

func (a *App) prNavigatorBranchCard(list *github.PullRequestList, pr github.PullRequestSummary) {
	p := colors()
	ui.Column().Key("pr-current-branch").Style(s.Width(s.Fill), s.Padding(6, 8), s.Radius(6), s.Background(p.InfoBg), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Text(prText("prNavCurrentBranch")).Style(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent))
			ui.Box().Style(s.Grow(1))
			if path := list.Forest.PreferredPathForPR(pr.Number); len(path) >= 2 {
				ui.Button(prText("prStackPreview")).Style(s.Height(20), s.FontSize(10), s.Padding(0, 6)).OnClick(func() {
					a.openStackPreview(list.Repo, path)
				})
			}
		})
		a.prNavigatorRow(list.Repo, pr, "", 0, list.Forest.PreferredPathForPR(pr.Number))
	})
}

func (a *App) prNavigatorListBody(list *github.PullRequestList) {
	p := colors()
	nav := &a.github.nav
	if list == nil {
		return
	}
	if nav.preset == prPresetClosed {
		items := filteredPRListItems(list, nav.preset, nav.filterText)
		if len(items) == 0 {
			ui.Text(prText("prNavEmpty")).Style(s.FontSize(12), s.TextColor(p.Muted), s.Padding(12))
			return
		}
		for _, pr := range items {
			a.prNavigatorRow(list.Repo, pr, "", 0, nil)
		}
		return
	}

	matching := make(map[int]bool, len(list.Open))
	for _, pr := range filteredPRListItems(list, nav.preset, nav.filterText) {
		matching[pr.Number] = true
	}
	if len(matching) == 0 {
		ui.Text(prText("prNavEmpty")).Style(s.FontSize(12), s.TextColor(p.Muted), s.Padding(12))
		return
	}

	for _, group := range list.Forest.Stacks {
		group := group
		hasMatch := false
		for _, node := range group.Nodes {
			if matching[node.PR.Number] {
				hasMatch = true
				break
			}
		}
		if !hasMatch {
			continue
		}
		a.prNavigatorStackGroup(list, group, matching)
	}

	for _, pr := range list.Forest.Standalone {
		if !matching[pr.Number] {
			continue
		}
		a.prNavigatorRow(list.Repo, pr, "", 0, nil)
	}
}

func (a *App) prNavigatorStackGroup(list *github.PullRequestList, group github.StackGroup, matching map[int]bool) {
	p := colors()
	primaryPath := group.Paths[0]
	ui.Column().Key(fmt.Sprintf("pr-stack-group-%d", group.RootNumber)).Style(
		s.Width(s.Fill), s.Padding(4, 4, 4, 6), s.Radius(6),
		s.BorderWidth(1), s.BorderColor(p.Hairline), s.Gap(2),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(2, 4), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Textf("%s · %d PRs", prText("prStackBadge"), len(group.Nodes)).Style(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent))
			ui.Box().Style(s.Grow(1))
			ui.Button(prText("prStackPreview")).Key(fmt.Sprintf("preview-stack-%d", group.RootNumber)).Style(s.Height(20), s.FontSize(10), s.Padding(0, 6)).OnClick(func() {
				a.openStackPreview(list.Repo, primaryPath)
			})
		})
		for _, node := range group.Nodes {
			if !matching[node.PR.Number] {
				continue
			}
			node := node
			nodePath := list.Forest.PreferredPathForPR(node.PR.Number)
			if group.IsBranching && node.IsLeaf {
				nodePath = list.Forest.PathToPR(node.PR.Number)
			}
			pos := fmt.Sprintf("%d/%d", node.Position, node.Total)
			a.prNavigatorRow(list.Repo, node.PR, pos, node.Depth, nodePath)
		}
	})
}

func (a *App) prNavigatorRow(repo github.RepoRef, pr github.PullRequestSummary, stackPos string, indent int, stackPath []github.PullRequestSummary) {
	p := colors()
	leftPad := float32(6 + min(indent, 3)*8)
	row := ui.ButtonBase().Key(fmt.Sprintf("pr-row-%d", pr.Number)).Style(
		s.Direction(s.Vertical), s.Width(s.Fill), s.Padding(5, 6, 5, leftPad),
		s.Gap(2), s.Radius(5), s.Align(s.Start), s.Hover(s.Background(p.Pill)),
	).Label(fmt.Sprintf("#%d %s", pr.Number, pr.Title)).Tooltip(fmt.Sprintf("#%d · %s → %s", pr.Number, pr.HeadRefName, pr.BaseRefName))

	row.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
			stateColor := a.gitStatusColor('A')
			if pr.IsDraft {
				stateColor = p.Muted
			} else if strings.EqualFold(pr.State, "MERGED") {
				stateColor = s.Palette.Accent
			} else if strings.EqualFold(pr.State, "CLOSED") {
				stateColor = a.gitStatusColor('D')
			}
			symbolIcon(icons.ReviewPR, 12, stateColor)
			if stackPos != "" {
				ui.Text(stackPos).Style(s.FontSize(10), s.FontFeatures("tnum"), s.TextColor(p.Muted), s.SingleLine(true), s.NoShrink(true))
			}
			ui.Text(pr.Title).Style(s.FontSize(12), s.FontWeight(500), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
			ui.Textf("#%d", pr.Number).Style(s.FontSize(10), s.FontFeatures("tnum"), s.TextColor(p.Muted), s.SingleLine(true), s.NoShrink(true))
			if pr.Author != "" {
				ui.Text(pr.Author).Style(s.FontSize(10), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
			}
			if badge, col := prReviewDecisionBadge(pr.ReviewDecision, a); badge != "" {
				ui.Text(badge).Style(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(col), s.SingleLine(true), s.NoShrink(true))
			}
			if dot, col := prCheckStateBadge(pr.CheckState, a); dot != "" {
				ui.Text(dot).Style(s.FontSize(10), s.TextColor(col), s.SingleLine(true), s.NoShrink(true))
			}
			if pr.Additions > 0 || pr.Deletions > 0 {
				ui.Textf("+%d", pr.Additions).Style(s.FontSize(10), s.FontFeatures("tnum"), s.TextColor(a.gitStatusColor('A')), s.SingleLine(true), s.NoShrink(true))
				ui.Textf("−%d", pr.Deletions).Style(s.FontSize(10), s.FontFeatures("tnum"), s.TextColor(a.gitStatusColor('D')), s.SingleLine(true), s.NoShrink(true))
			}
			if pr.UnresolvedThreads > 0 {
				ui.Textf("💬%d", pr.UnresolvedThreads).Style(s.FontSize(10), s.FontFeatures("tnum"), s.TextColor(p.Muted), s.SingleLine(true), s.NoShrink(true))
			}
			ui.Box().Style(s.Grow(1))
			if !pr.UpdatedAt.IsZero() {
				ui.Text(relativeTime(pr.UpdatedAt, time.Now())).Style(s.FontSize(10), s.TextColor(p.Muted), s.SingleLine(true), s.NoShrink(true))
			}
		})
	})

	row.OnClick(func() {
		if len(stackPath) >= 2 {
			a.openPullRequestInStack(repo, pr.Number, stackPath)
			return
		}
		a.openPullRequestByRef(repo, pr.Number)
	})
}

func prReviewDecisionBadge(dec github.ReviewDecision, a *App) (string, s.Color) {
	switch dec {
	case github.ReviewDecisionApproved:
		return "✓", a.gitStatusColor('A')
	case github.ReviewDecisionChangesRequested:
		return "!", a.gitStatusColor('D')
	case github.ReviewDecisionReviewRequired:
		return "?", colors().Muted
	default:
		return "", colors().Muted
	}
}

func prCheckStateBadge(st github.CheckRollupState, a *App) (string, s.Color) {
	switch st {
	case github.CheckStateSuccess:
		return "●", a.gitStatusColor('A')
	case github.CheckStateFailure, github.CheckStateError:
		return "●", a.gitStatusColor('D')
	case github.CheckStatePending, github.CheckStateExpected:
		return "●", a.gitStatusColor('M')
	default:
		return "", colors().Muted
	}
}
