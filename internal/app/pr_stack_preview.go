package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/github"
	"see/internal/reviewstate"
	"see/locales"
)

// Testable seams for Combined Stack Preview loading and batch approval.
var (
	prStackOverviewLoad = func(ctx context.Context, client *github.Client, repo github.RepoRef, path []github.PullRequestSummary) (*github.StackOverview, error) {
		return client.LoadStackOverview(ctx, repo, path)
	}
	prStackApprove = func(ctx context.Context, client *github.Client, repo github.RepoRef, targets []github.StackApproveTarget) []github.StackApproveResult {
		return client.ApproveStack(ctx, repo, targets)
	}
)

// prLayerSnapshot preserves a single PR layer's complete review, drafts, and UI
// composer state across layer switches inside a Stack tab so switching PRs never
// leaks or corrupts another PR's persisted reviewstate.
type prLayerSnapshot struct {
	review       *github.Review
	scopes       [2][]reviewFile
	state        reviewstate.State
	stateCorrupt bool
	scope        int
	commitIndex  int
	commitFiles  map[string][]reviewFile
	replyDrafts  map[string]string
	replySigs    map[string]*ui.Signal[string]
	body         string
	event        string
	anchor       github.Draft
	note         string
	msg          string
}

type prStackState struct {
	path            []github.PullRequestSummary
	overviewMode    bool
	overview        *github.StackOverview
	overviewFiles   []reviewFile
	overviewViewed  map[string]string // session-local viewed map for overview, isolated from per-PR reviewstate
	layerFilter     int               // 0 = all layers, >0 = show only files touched by that PR number
	layerFilterOpen *ui.Signal[bool]
	layers          map[int]*prLayerSnapshot
	approving       bool
	approveSelected map[int]bool
	approveBody     string
	approveResults  []github.StackApproveResult
	pendingThreadID string
	pendingPath     string
}

func (st *prStackState) hasStack() bool {
	return len(st.path) >= 2
}

func (st *prStackState) activeLayerIndex(v *pullRequestReview) int {
	if st.overviewMode || v.review == nil {
		return -1
	}
	for i, pr := range st.path {
		if pr.Number == v.review.Number {
			return i
		}
	}
	return -1
}

func stackPathsMatch(a, b []github.PullRequestSummary) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Number != b[i].Number || (a[i].HeadSHA != "" && b[i].HeadSHA != "" && a[i].HeadSHA != b[i].HeadSHA) {
			return false
		}
	}
	return true
}

func prStackTabKey(repo github.RepoRef, rootNumber int) string {
	return diffTabPrefix + "pr-review:" + repo.Host + "/" + repo.FullName() + "/stack:" + strconv.Itoa(rootNumber)
}

func (a *App) openStackPreview(repo github.RepoRef, path []github.PullRequestSummary) {
	a.openStackTab(repo, path, 0, true)
}

func (a *App) openPullRequestInStack(repo github.RepoRef, number int, path []github.PullRequestSummary) {
	a.openStackTab(repo, path, number, false)
}

func (a *App) openStackTab(repo github.RepoRef, path []github.PullRequestSummary, targetNumber int, startOverview bool) {
	g := a.focus
	if g == nil || a.wsCtx == nil || !repo.Valid() || len(path) < 2 {
		if targetNumber > 0 && repo.Valid() {
			a.openPullRequestByRef(repo, targetNumber)
		}
		return
	}
	if !a.workspaceTrusted() {
		a.requestTrust(func() { a.openStackTab(repo, path, targetNumber, startOverview) })
		return
	}
	root := a.prWorkspaceRoot()
	key := prStackTabKey(repo, path[0].Number)
	for _, owner := range a.groups() {
		if d := owner.diffs[key]; d != nil && d.review != nil {
			a.activateIn(owner, key)
			v := d.review
			pathChanged := !stackPathsMatch(v.stack.path, path)
			v.stack.path = slices.Clone(path)
			if pathChanged {
				v.stack.overview = nil
				v.stack.overviewFiles = nil
			}
			if startOverview {
				a.switchStackToOverview(v)
			} else if targetNumber > 0 {
				a.switchStackToPR(v, targetNumber)
			}
			return
		}
	}

	v := &pullRequestReview{
		root: root,
		key:  key,
		repo: repo,
		stack: prStackState{
			path:           slices.Clone(path),
			overviewMode:   startOverview,
			overviewViewed: map[string]string{},
			layers:         map[int]*prLayerSnapshot{},
		},
	}
	title := fmt.Sprintf("Stack #%d (%d)", path[0].Number, len(path))
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	g.diffs[key] = &gitDiffTab{name: title, review: v}
	g.addTab(key, len(g.order))
	a.activateIn(g, key)
	a.bumpPRNavList()
	if startOverview {
		a.loadStackOverview(v)
	} else {
		a.switchStackToPR(v, targetNumber)
	}
}

func (v *pullRequestReview) snapshotCurrentLayer() {
	if v == nil || v.stack.overviewMode || v.review == nil || v.review.Number < 1 {
		return
	}
	if v.stack.layers == nil {
		v.stack.layers = map[int]*prLayerSnapshot{}
	}
	v.stack.layers[v.review.Number] = &prLayerSnapshot{
		review:       v.review,
		scopes:       v.scopes,
		state:        v.state,
		stateCorrupt: v.stateCorrupt,
		scope:        v.scope,
		commitIndex:  v.commitIndex,
		commitFiles:  v.commitFiles,
		replyDrafts:  v.replyDrafts,
		replySigs:    v.replySigs,
		body:         v.body,
		event:        v.event,
		anchor:       v.anchor,
		note:         v.note,
		msg:          v.msg,
	}
}

func (a *App) loadStackOverview(v *pullRequestReview) {
	if v == nil || !v.stack.hasStack() || v.mutating {
		return
	}
	if !a.workspaceTrusted() {
		a.requestTrust(func() { a.loadStackOverview(v) })
		return
	}
	if v.cancel != nil {
		v.cancel()
	}
	v.loadSeq++
	seq, gen := v.loadSeq, a.gen
	hadTab := a.hasPRReviewTab(v)
	parent := a.wsCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, prReviewLoadTimeout)
	v.cancel = cancel
	v.busy = true
	v.stack.overviewMode = true
	v.msg = locales.PrLoading()
	v.refreshView()

	repo := v.repo
	path := slices.Clone(v.stack.path)
	client := a.githubClient()
	load := prStackOverviewLoad
	a.safeGo("app/pr_stack/loadOverview", func() {
		defer cancel()
		ov, err := load(ctx, client, repo, path)
		var files []reviewFile
		if err == nil && ov != nil {
			files, err = reviewFiles("stack", ov.Diff)
		}
		ctxErr := ctx.Err()
		a.post.Post(func() {
			if a.gen != gen || v.loadSeq != seq || !a.workspaceTrusted() || (hadTab && !a.hasPRReviewTab(v)) {
				return
			}
			v.cancel = nil
			v.busy = false
			defer v.refreshView()
			if errors.Is(ctxErr, context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
				v.msg = "Timed out loading stack preview."
				return
			}
			if ctxErr != nil {
				return
			}
			if err != nil {
				v.msg = err.Error()
				return
			}
			v.stack.overview = ov
			v.stack.overviewFiles = files
			v.stack.path = slices.Clone(ov.Path)
			v.stack.overviewMode = true
			v.stack.layerFilter = 0
			v.navTree = nil
			v.selected = ""
			v.anchor = github.Draft{}
			v.submitting = false
			v.msg = ""
			v.refreshNav()
		})
	})
}

func (a *App) switchStackToOverview(v *pullRequestReview) {
	if v == nil || !v.stack.hasStack() || v.mutating {
		return
	}
	v.snapshotCurrentLayer()
	v.stack.overviewMode = true
	v.stack.approving = false
	v.anchor = github.Draft{}
	v.submitting = false
	v.draftsOpen = false
	v.navTree = nil
	v.selected = ""
	if v.stack.overview == nil {
		a.loadStackOverview(v)
		return
	}
	v.refreshNav()
	v.refreshView()
	a.bumpPRNavList()
}

func (a *App) switchStackToPR(v *pullRequestReview, number int) {
	if v == nil || number < 1 || v.mutating {
		return
	}
	v.snapshotCurrentLayer()

	v.stack.overviewMode = false
	v.stack.approving = false
	v.stack.approveResults = nil
	v.numberText = strconv.Itoa(number)

	if snap, ok := v.stack.layers[number]; ok && snap != nil && snap.review != nil {
		v.review = snap.review
		v.scopes = snap.scopes
		v.state = snap.state
		v.stateCorrupt = snap.stateCorrupt
		v.scope = snap.scope
		v.commitIndex = snap.commitIndex
		v.commitFiles = snap.commitFiles
		v.replyDrafts = snap.replyDrafts
		v.replySigs = snap.replySigs
		v.body = snap.body
		v.event = snap.event
		v.anchor = snap.anchor
		v.setNote(snap.note)
		v.msg = snap.msg
		v.navTree = nil
		v.selected = ""
		v.submitting = false
		v.draftsOpen = false
		v.applyPendingStackThreadJump()
		v.refreshNav()
		v.refreshView()
		a.bumpPRNavList()
		return
	}
	// Clear prior layer's state before loading a fresh PR layer so nothing leaks if load fails.
	v.review = nil
	v.state = reviewstate.State{Viewed: map[string]string{}}
	v.stateCorrupt = false
	v.scopes = [2][]reviewFile{}
	v.commitIndex = 0
	v.commitFiles = nil
	v.replyDrafts = nil
	v.replySigs = nil
	v.body, v.event = "", ""
	v.anchor = github.Draft{}
	v.setNote("")
	a.loadPullRequestReview(v)
}

func (v *pullRequestReview) applyPendingStackThreadJump() {
	if v.stack.pendingPath != "" {
		v.revealPath(v.stack.pendingPath)
		v.stack.pendingPath = ""
	}
	if v.stack.pendingThreadID != "" {
		if v.expanded == nil {
			v.expanded = map[string]bool{}
		}
		v.jumpThread = v.stack.pendingThreadID
		v.expanded[v.stack.pendingThreadID] = true
		v.stack.pendingThreadID = ""
	}
}

func (v *pullRequestReview) stackFilteredOverviewFiles() []reviewFile {
	if !v.stack.overviewMode {
		return nil
	}
	files := v.stack.overviewFiles
	if v.stack.layerFilter == 0 || v.stack.overview == nil {
		return files
	}
	out := make([]reviewFile, 0, len(files))
	for _, f := range files {
		if slices.Contains(v.stack.overview.FilePRs[f.path], v.stack.layerFilter) {
			out = append(out, f)
		}
	}
	return out
}

func (v *pullRequestReview) fileStackPRs(path string) []int {
	if !v.stack.overviewMode || v.stack.overview == nil {
		return nil
	}
	return v.stack.overview.FilePRs[path]
}

func (v *pullRequestReview) isFileViewed(f reviewFile) bool {
	if v.stack.overviewMode {
		return v.stack.overviewViewed[f.path] == f.fingerprint
	}
	return v.state.Viewed[v.viewKey(f.path)] == f.fingerprint
}

func (v *pullRequestReview) isPRStaleInStack(number int) bool {
	if v.stack.overview == nil {
		return false
	}
	for _, st := range v.stack.overview.StaleLinks {
		if st.ChildNumber == number {
			return true
		}
	}
	return false
}

func (v *pullRequestReview) isPRAlreadyApprovedInBatch(number int) bool {
	for _, res := range v.stack.approveResults {
		if res.Number == number && res.Approved {
			return true
		}
	}
	return false
}

func (a *App) openApproveStackModal(v *pullRequestReview) {
	if v == nil || !v.stack.hasStack() || v.busy {
		return
	}
	sel := make(map[int]bool, len(v.stack.path))
	for _, pr := range v.stack.path {
		eligible := strings.EqualFold(pr.State, "OPEN") && !pr.IsDraft && pr.HeadSHA != ""
		sel[pr.Number] = eligible && !v.isPRStaleInStack(pr.Number)
	}
	v.mutate(func() {
		v.stack.approving = true
		v.stack.approveSelected = sel
		v.stack.approveResults = nil
		v.submitting = false
		v.draftsOpen = false
		v.anchor = github.Draft{}
	})
}

func (a *App) executeApproveStack(v *pullRequestReview) {
	if !a.workspaceTrusted() || v == nil || v.busy || !v.stack.hasStack() {
		return
	}
	var targets []github.StackApproveTarget
	for _, pr := range v.stack.path {
		if !v.stack.approveSelected[pr.Number] || v.isPRAlreadyApprovedInBatch(pr.Number) {
			continue
		}
		if !strings.EqualFold(pr.State, "OPEN") || pr.IsDraft || pr.HeadSHA == "" {
			continue
		}
		targets = append(targets, github.StackApproveTarget{
			Number:  pr.Number,
			HeadSHA: pr.HeadSHA,
			Body:    strings.TrimSpace(v.stack.approveBody),
		})
	}
	if len(targets) == 0 {
		v.setMessage("Select at least one open, non-draft PR to approve.")
		return
	}
	if v.cancel != nil {
		v.cancel()
	}
	v.mutationSeq++
	seq, gen := v.mutationSeq, a.gen
	hadTab := a.hasPRReviewTab(v)
	v.busy, v.mutating = true, true
	v.refreshView()

	parent := a.wsCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, prReviewMutationTimeout)
	v.cancel = cancel
	repo := v.repo
	client := a.githubClient()
	approve := prStackApprove
	a.safeGo("app/pr_stack/approve", func() {
		defer cancel()
		results := approve(ctx, client, repo, targets)
		ctxErr := ctx.Err()
		a.post.Post(func() {
			if a.gen != gen || v.mutationSeq != seq || !a.workspaceTrusted() || (hadTab && !a.hasPRReviewTab(v)) {
				return
			}
			v.cancel = nil
			v.busy, v.mutating = false, false
			defer v.refreshView()

			// Always surface per-PR results and reflect any approvals that succeeded
			// before timeout/cancellation so partial progress is never hidden.
			v.stack.approveResults = results
			approvedCount := 0
			failedCount := 0
			for _, res := range results {
				if res.Approved {
					approvedCount++
					v.stack.approveSelected[res.Number] = false
					for i := range v.stack.path {
						if v.stack.path[i].Number == res.Number {
							v.stack.path[i].ReviewDecision = github.ReviewDecisionApproved
						}
					}
				} else if res.Err != nil {
					failedCount++
				}
			}
			if approvedCount > 0 {
				a.invalidatePRNavAfterMutation(repo)
			}
			switch {
			case ctxErr != nil:
				v.msg = fmt.Sprintf("Stack approval interrupted (%d approved, %d unfinished). Verify on GitHub before retrying.", approvedCount, len(results)-approvedCount)
			case failedCount == 0:
				v.stack.approving = false
				v.stack.approveBody = ""
				v.msg = fmt.Sprintf("Approved %d pull request(s) in stack.", approvedCount)
			default:
				v.msg = fmt.Sprintf("Approved %d of %d pull requests; %d failed (see details below).", approvedCount, len(results), failedCount)
			}
		})
	})
}

func (a *App) prStackBar(v *pullRequestReview) {
	if !v.stack.hasStack() {
		return
	}
	p := colors()
	idx := v.stack.activeLayerIndex(v)

	ui.Row().Style(s.Shrink(1), s.MinWidth(0), s.Gap(4), s.Align(s.Center)).Children(func() {
		ui.ScrollView().Key("stack-bar-scroll").Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Shrink(1), s.MinWidth(0), s.Height(26)).Scrollbars(false).Children(func() {
			ui.Row().Key("stack-layer-strip").Style(s.Gap(3), s.Align(s.Center)).Children(func() {
				allLabel := fmt.Sprintf("%s (%d)", prText("prStackAllTab"), len(v.stack.path))
				allBtn := ui.ButtonBase().Key("stack-tab-all").Style(
					s.Direction(s.Horizontal), s.Height(24), s.Padding(0, 8), s.Radius(6),
					s.Gap(5), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				).Label(allLabel)
				if v.stack.overviewMode {
					allBtn.Style(s.Background(p.SelectedRow))
				} else {
					allBtn.Style(s.Hover(s.Background(p.Pill)))
				}
				allBtn.Children(func() {
					col, weight := p.Muted, 400
					if v.stack.overviewMode {
						col, weight = p.Text, 600
					}
					symbolIcon(icons.Worktree, 12, col)
					ui.Text(allLabel).Style(s.FontSize(11.5), s.FontWeight(weight), s.TextColor(col), s.SingleLine(true))
				})
				allBtn.OnClick(func() { a.switchStackToOverview(v) })

				ui.Box().Style(s.Width(1), s.Height(11), s.Background(p.Separator), s.NoShrink(true))

				for _, pr := range v.stack.path {
					pr := pr
					active := !v.stack.overviewMode && v.review != nil && v.review.Number == pr.Number
					numLabel := fmt.Sprintf("#%d", pr.Number)
					btn := ui.ButtonBase().Key(fmt.Sprintf("stack-tab-%d", pr.Number)).Style(
						s.Direction(s.Horizontal), s.Height(24), s.Padding(0, 8), s.Radius(6),
						s.Gap(4), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					).Label(numLabel).Tooltip(pr.Title)
					if active {
						btn.Style(s.Background(p.SelectedRow))
					} else {
						btn.Style(s.Hover(s.Background(p.Pill)))
					}
					btn.Children(func() {
						col, weight := p.Muted, 400
						if active {
							col, weight = p.Text, 600
						}
						ui.Text(numLabel).Style(s.FontSize(11.5), s.FontWeight(weight), s.FontFeatures("tnum"), s.TextColor(col), s.SingleLine(true))
						switch {
						case pr.IsDraft:
							symbolIcon(icons.DraftCircle, 10, p.Dim)
						case pr.ReviewDecision == github.ReviewDecisionApproved:
							symbolIcon(icons.CheckCircle, 10, a.gitStatusColor('A'))
						case pr.ReviewDecision == github.ReviewDecisionChangesRequested:
							symbolIcon(icons.XCircle, 10, p.Err)
						}
					})
					btn.OnClick(func() { a.switchStackToPR(v, pr.Number) })
				}
			})
		})

		ui.Row().Style(s.Gap(1), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			glyphButton(icons.Back, locales.MsgPreviousCommit(), locales.MsgPreviousCommit(), false, v.mutating || v.stack.overviewMode || idx <= 0).OnClick(func() {
				if idx > 0 {
					a.switchStackToPR(v, v.stack.path[idx-1].Number)
				}
			})
			glyphButton(icons.Forward, locales.MsgNextCommit(), locales.MsgNextCommit(), false, v.mutating || (!v.stack.overviewMode && idx >= len(v.stack.path)-1)).OnClick(func() {
				if v.stack.overviewMode {
					a.switchStackToPR(v, v.stack.path[0].Number)
					return
				}
				if idx >= 0 && idx < len(v.stack.path)-1 {
					a.switchStackToPR(v, v.stack.path[idx+1].Number)
				}
			})
		})
	})
}

func (a *App) prStackOverviewHeading(v *pullRequestReview, compact bool) {
	p := colors()
	ov := v.stack.overview
	path := v.stack.path
	rootPR := path[0]
	tipPR := path[len(path)-1]
	files := v.activeFiles()

	var adds, dels int
	for _, f := range v.stack.overviewFiles {
		adds += f.adds
		dels += f.dels
	}

	ui.Column().Style(s.Width(s.Fill), s.Gap(9)).Children(func() {
		// Row 1: Stack badge + Title on the left + primary actions on the right.
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Row().Style(
				s.Height(22), s.Padding(0, 8, 0, 7), s.Radius(6), s.Gap(4),
				s.Align(s.Center), s.NoShrink(true),
				s.Background(s.Palette.Accent.Alpha(0.14)),
			).Children(func() {
				symbolIcon(icons.Worktree, 11, s.Palette.Accent)
				ui.Textf("%s · %d", prText("prStackBadge"), len(path)).Style(
					s.FontSize(11), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(s.Palette.Accent), s.SingleLine(true),
				)
			})
			title := fmt.Sprintf("#%d–#%d · %s", rootPR.Number, tipPR.Number, tipPR.Title)
			ui.Text(title).Tooltip(title).Style(
				s.FontSize(15.5), s.FontWeight(600), s.TextColor(p.Text),
				s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.Shrink(1), s.MinWidth(0),
			)
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				if v.busy {
					a.prInlineBusyChip(v)
				}
				a.prStackThreadPicker(v)
				glyphButton(icons.Refresh, locales.MsgRefresh(), locales.MsgRefresh(), false, v.busy).OnClick(func() {
					a.loadStackOverview(v)
				})
				if v.inspectorHidden {
					filesBtn := ui.ButtonBase().Key("pr-stack-reopen-inspector").
						Label(prText("prChangedFiles")).Tooltip(rightSidebarText("rightSidebarShowTip")).
						Style(
							s.Direction(s.Horizontal), s.Height(25), s.Padding(0, 8), s.Radius(6),
							s.Gap(5), s.Align(s.Center), s.NoShrink(true),
							s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Hairline),
							s.Hover(s.Background(p.Pill)),
						)
					filesBtn.Children(func() {
						symbolIcon(icons.RightSidebar, 12, p.Muted)
						ui.Text(strconv.Itoa(len(files))).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(p.Text), s.SingleLine(true))
					})
					filesBtn.OnClick(func() {
						a.setPRInspectorTab(v, prInspectorTabFiles)
					})
				}
				ui.PrimaryButton(prText("prStackApprove")).Style(s.Height(27), s.FontSize(12), s.Padding(0, 13), s.Radius(6)).Disabled(v.busy).OnClick(func() {
					a.openApproveStackModal(v)
				})
			})
		})

		// Row 2: Monochrome Stack layer switcher + quiet branch & diff stats.
		ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
			a.prStackBar(v)
			ui.Box().Style(s.Grow(1))
			if !compact {
				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					if tipPR.HeadRefName != "" && rootPR.BaseRefName != "" {
						ui.Row().Style(
							s.Height(22), s.Padding(0, 8), s.Radius(5), s.Gap(5),
							s.Align(s.Center), s.Background(p.Card),
						).Children(func() {
							symbolIcon(icons.Branches, 11, p.Muted)
							ui.Text(tipPR.HeadRefName+" → "+rootPR.BaseRefName).Style(
								s.Font("monospace"), s.FontSize(11), s.TextColor(p.Muted),
								s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(240),
							)
						})
					}
					ui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						ui.Textf("+%d", adds).Style(s.FontSize(11.5), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(a.gitStatusColor('A')), s.SingleLine(true))
						ui.Textf("−%d", dels).Style(s.FontSize(11.5), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(a.gitStatusColor('D')), s.SingleLine(true))
					})
				})
			}
		})

		// Row 3: Subtle Apple HIG warning callout when stack links are stale.
		if ov != nil && len(ov.StaleLinks) > 0 {
			var reasons []string
			for _, st := range ov.StaleLinks {
				reasons = append(reasons, st.Reason)
			}
			ui.Row().Key("stack-stale-banner").Style(
				s.Width(s.Fill), s.Padding(7, 10), s.Radius(7), s.Background(p.WarnBg),
				s.BorderWidth(1), s.BorderColor(p.Hairline), s.Gap(8), s.Align(s.Center),
			).Children(func() {
				symbolIcon(icons.Warning, 13, prWarningColor())
				ui.Text("Stale stack: "+strings.Join(reasons, "; ")).Style(
					s.FontSize(12), s.TextColor(p.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				)
				ui.Button(prText("prStackStaleAction")).Style(
					s.Height(22), s.FontSize(11), s.Padding(0, 8), s.Radius(5), s.NoShrink(true),
				).OnClick(func() {
					a.switchStackToPR(v, path[0].Number)
				})
			})
		}
	})
}

func (a *App) prStackThreadPicker(v *pullRequestReview) {
	if v.stack.overview == nil || len(v.stack.overview.Threads) == 0 {
		return
	}
	p := colors()
	threads := v.stack.overview.Threads
	title := prText("prUnresolved")
	b := ui.ButtonBase().Key("pr-stack-discussions").
		Style(
			s.Direction(s.Horizontal), s.Height(25), s.Align(s.Center), s.Gap(5),
			s.Radius(6), s.Padding(0, 8), s.NoShrink(true),
			s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Hairline),
			s.Hover(s.Background(p.Pill)),
		).
		Label(title).Tooltip(title)
	b.Children(func() {
		symbolIcon(icons.ReviewDiscussion, 12.5, s.Palette.Accent)
		ui.Text(strconv.Itoa(len(threads))).Style(s.FontSize(11.5), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(p.Text), s.SingleLine(true))
	})
	b.PopoverMenuButton(func(m *ui.Menu) {
		for _, st := range threads {
			st := st
			label := fmt.Sprintf("#%d · %s:%d", st.PRNumber, st.Thread.Path, max(st.Thread.OriginalLine, st.Thread.Line))
			if len(st.Thread.Comments) > 0 {
				body := []rune(strings.Join(strings.Fields(st.Thread.Comments[0].Body), " "))
				if len(body) > 42 {
					body = append(body[:42], '…')
				}
				label += "  ·  " + string(body)
			}
			m.Item(label).OnClick(func() {
				v.stack.pendingPath = st.Thread.Path
				v.stack.pendingThreadID = st.Thread.ID
				a.switchStackToPR(v, st.PRNumber)
			})
		}
	}, ui.PopoverMenuButtonOptions{Panel: popoverMenuPanel()})
}

// prStackLayerFilterMenu renders a compact macOS capsule Pop-Up button inside
// the file rail's bottom filter bar to scope combined stack files by layer.
func (a *App) prStackLayerFilterMenu(v *pullRequestReview) {
	if !v.stack.overviewMode || !v.stack.hasStack() {
		return
	}
	p := colors()
	if v.stack.layerFilterOpen == nil {
		v.stack.layerFilterOpen = ui.NewSignal(false)
	}
	fullLabel := prText("prStackLayerFilterAll")
	shortLabel := "All"
	if v.stack.layerFilter > 0 {
		fullLabel = fmt.Sprintf("#%d", v.stack.layerFilter)
		shortLabel = fullLabel
	}
	btn := ui.ButtonBase().Key("stack-layer-filter-menu").Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(4), s.NoShrink(true),
		s.Height(28), s.Padding(0, 10), s.Radius(14),
		s.Background(pillColor), s.Hover(s.Background(p.SelectedRow)),
	).Label(fullLabel).Tooltip(fullLabel)
	btn.Children(func() {
		symbolIcon(icons.Layers, 11, p.Muted)
		ui.Text(shortLabel).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(p.Text), s.SingleLine(true))
		symbolIcon(icons.Chevron, 8, p.Muted).Style(s.Rotate(90))
	})
	btn.PopoverMenuButton(func(m *ui.Menu) {
		m.Item(prText("prStackLayerFilterAll")).Trailing(strconv.Itoa(len(v.stack.overviewFiles))).Checked(v.stack.layerFilter == 0).OnClick(func() {
			v.mutateNav(func() {
				v.stack.layerFilter = 0
				v.navTree = nil
			})
			v.refreshView()
		})
		m.Separator()
		for _, pr := range v.stack.path {
			pr := pr
			cnt := 0
			if v.stack.overview != nil {
				for _, f := range v.stack.overviewFiles {
					if slices.Contains(v.stack.overview.FilePRs[f.path], pr.Number) {
						cnt++
					}
				}
			}
			label := fmt.Sprintf("#%d  %s", pr.Number, pr.Title)
			if runes := []rune(label); len(runes) > 36 {
				label = string(runes[:36]) + "…"
			}
			m.Item(label).Trailing(strconv.Itoa(cnt)).Checked(v.stack.layerFilter == pr.Number).OnClick(func() {
				v.mutateNav(func() {
					v.stack.layerFilter = pr.Number
					v.navTree = nil
				})
				v.refreshView()
			})
		}
	}, ui.PopoverMenuButtonOptions{Open: v.stack.layerFilterOpen, Panel: popoverMenuPanel()})
}

// prApproveStackSheet renders the batch approval confirmation as a centered
// macOS modal Sheet with a SwiftUI .formStyle(.grouped) inset card.
func (a *App) prApproveStackSheet(v *pullRequestReview) {
	c := ui.Current()
	p := colors()
	closeSheet := func() {
		if !v.busy {
			v.mutate(func() { v.stack.approving = false })
		}
	}
	backdropColor := s.LightDark(s.RGBA(0, 0, 0, 0.16), s.RGBA(0, 0, 0, 0.34))
	sheetShadow := func() s.Attr {
		near, far := s.RGBA(0, 0, 0, 0.12), s.RGBA(0, 0, 0, 0.26)
		if c.Theme().Dark {
			near, far = s.RGBA(0, 0, 0, 0.32), s.RGBA(0, 0, 0, 0.56)
		}
		return s.Shadow(
			s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: near},
			s.BoxShadow{X: 0, Y: 20, Blur: 48, Color: far},
		)
	}

	ui.Overlay(func() {
		backdrop := ui.Column().Key("approve-stack-backdrop").Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
			s.Align(s.Center), s.Justify(s.Center), s.Padding(20),
			s.Background(backdropColor),
		).Modal()
		backdrop.OverlayShortcut(0, ui.KeyEscape, closeSheet)
		backdrop.OnClick(closeSheet)
		backdrop.Children(func() {
			ui.Column().Key("approve-stack-panel").Style(
				s.Width(s.Fill), s.MaxWidth(456), s.Radius(12), s.Padding(20), s.Gap(14),
				s.Background(p.Popover), s.BorderWidth(1), s.BorderColor(p.PopoverEdge), s.Dynamic(sheetShadow),
			).OnClick(func() {}).Children(func() {
				// Header (macOS sheets omit the trailing ellipsis shown on trigger buttons)
				sheetTitle := strings.TrimRight(prText("prStackApprove"), ".…")
				ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					ui.Text(sheetTitle).Style(s.FontSize(15), s.FontWeight(600), s.TextColor(p.Text))
					ui.Text(prText("prStackApproveConfirm")).Style(s.FontSize(12), s.TextColor(p.Muted), s.Width(s.Fill))
				})

				// SwiftUI .formStyle(.grouped) inset PR list card
				ui.Column().Style(
					s.Width(s.Fill), s.Radius(8), s.Background(p.Card),
					s.BorderWidth(1), s.BorderColor(p.Hairline), s.Overflow(s.Clip),
				).Children(func() {
					for i, pr := range v.stack.path {
						pr := pr
						alreadyApproved := v.isPRAlreadyApprovedInBatch(pr.Number)
						eligible := strings.EqualFold(pr.State, "OPEN") && !pr.IsDraft && pr.HeadSHA != "" && !alreadyApproved
						stale := v.isPRStaleInStack(pr.Number)
						short := pr.HeadSHA
						if len(short) > 7 {
							short = short[:7]
						}
						checked := ui.NewSignal(v.stack.approveSelected[pr.Number] && !alreadyApproved)
						rowStyle := s.Of(s.Width(s.Fill), s.Padding(9, 12), s.Gap(8), s.Align(s.Center))
						if i > 0 {
							rowStyle = s.Of(rowStyle, s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.Hairline))
						}
						ui.Row().Key(fmt.Sprintf("approve-pr-%d", pr.Number)).Style(rowStyle).Children(func() {
							ui.Checkbox(checked, fmt.Sprintf("#%d", pr.Number)).Disabled(!eligible).OnChange(func() {
								v.stack.approveSelected[pr.Number] = checked.Peek()
							})
							titleCol := p.Text
							if !eligible {
								titleCol = p.Muted
							}
							ui.Text(pr.Title).Style(s.FontSize(12), s.TextColor(titleCol), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
							if short != "" {
								ui.Text(short).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(p.Dim), s.NoShrink(true))
							}
							switch {
							case alreadyApproved:
								ui.Row().Style(s.Gap(3), s.Align(s.Center), s.NoShrink(true)).Children(func() {
									symbolIcon(icons.CheckCircle, 11, a.gitStatusColor('A'))
									ui.Text("Approved").Style(s.FontSize(10.5), s.TextColor(a.gitStatusColor('A')))
								})
							case pr.IsDraft:
								ui.Row().Style(s.Gap(3), s.Align(s.Center), s.NoShrink(true)).Children(func() {
									symbolIcon(icons.DraftCircle, 11, p.Dim)
									ui.Text("Draft").Style(s.FontSize(10.5), s.TextColor(p.Dim))
								})
							case stale:
								ui.Row().Style(s.Gap(3), s.Align(s.Center), s.NoShrink(true)).Children(func() {
									symbolIcon(icons.Warning, 11, prWarningColor())
									ui.Text("Stale").Style(s.FontSize(10.5), s.FontWeight(500), s.TextColor(prWarningColor()))
								})
							}
						})
					}
				})

				if len(v.stack.approveResults) > 0 {
					ui.Column().Style(
						s.Width(s.Fill), s.Radius(8), s.Background(p.Card),
						s.BorderWidth(1), s.BorderColor(p.Hairline), s.Padding(8, 10), s.Gap(5),
					).Children(func() {
						for _, res := range v.stack.approveResults {
							res := res
							switch {
							case res.Approved:
								ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
									symbolIcon(icons.CheckCircle, 12, a.gitStatusColor('A'))
									ui.Textf("#%d · Approved", res.Number).Style(s.FontSize(11), s.TextColor(a.gitStatusColor('A')))
								})
							case res.Err != nil:
								ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
									symbolIcon(icons.XCircle, 12, p.Err)
									ui.Textf("#%d · %s", res.Number, res.Err.Error()).Style(s.FontSize(11), s.TextColor(p.Err), s.Grow(1), s.MinWidth(0))
									ui.Button(fmt.Sprintf("Open #%d", res.Number)).Style(s.Height(22), s.FontSize(10.5), s.Padding(0, 8), s.Radius(5)).OnClick(func() {
										a.switchStackToPR(v, res.Number)
									})
								})
							}
						}
					})
				}

				// Optional summary input
				ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
					ui.Text(prText("prSummary")).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(p.Muted))
					bodySig := ui.NewSignal(v.stack.approveBody)
					ui.TextInput(bodySig).OnChange(func() { v.stack.approveBody = bodySig.Peek() }).Placeholder(prText("prSummary")).Style(s.Width(s.Fill), s.Height(28), s.FontSize(12), s.Radius(6))
				})

				// Standard macOS right-aligned modal footer
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Padding(2, 0, 0, 0)).Children(func() {
					if v.mutating {
						ui.Row().Style(s.Grow(1), s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Spinner().Style(s.FontSize(10))
							ui.Text(prText("prWorking")).Style(s.FontSize(11.5), s.TextColor(p.Muted), s.SingleLine(true))
						})
					}
					ui.Button(locales.Cancel()).Style(s.Height(26), s.FontSize(12), s.Padding(0, 14), s.Radius(6)).OnClick(func() {
						if v.mutating {
							a.cancelPullRequestReviewMutation(v)
							return
						}
						closeSheet()
					})
					ui.PrimaryButton(prText("prApprove")).Style(s.Height(26), s.FontSize(12), s.Padding(0, 14), s.Radius(6)).Disabled(v.busy).OnClick(func() {
						a.executeApproveStack(v)
					})
				})
			})
		})
	})
}
