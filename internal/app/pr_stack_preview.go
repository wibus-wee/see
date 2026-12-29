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

type prStackState struct {
	path            []github.PullRequestSummary
	overviewMode    bool
	overview        *github.StackOverview
	overviewFiles   []reviewFile
	layerFilter     int // 0 = all layers, >0 = show only files touched by that PR number
	layerReviews    map[int]*github.Review
	layerScopes     map[int][2][]reviewFile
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
			v.stack.path = slices.Clone(path)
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
			path:         slices.Clone(path),
			overviewMode: startOverview,
			layerReviews: map[int]*github.Review{},
			layerScopes:  map[int][2][]reviewFile{},
		},
	}
	title := fmt.Sprintf("Stack #%d (%d)", path[0].Number, len(path))
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	g.diffs[key] = &gitDiffTab{name: title, review: v}
	g.addTab(key, len(g.order))
	a.activateIn(g, key)
	if startOverview {
		a.loadStackOverview(v)
	} else {
		a.switchStackToPR(v, targetNumber)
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
			if a.gen != gen || v.loadSeq != seq {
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
	if v == nil || !v.stack.hasStack() {
		return
	}
	v.stack.overviewMode = true
	v.stack.approving = false
	v.anchor = github.Draft{}
	v.submitting = false
	v.navTree = nil
	v.selected = ""
	if v.stack.overview == nil {
		a.loadStackOverview(v)
		return
	}
	v.refreshNav()
	v.refreshView()
}

func (a *App) switchStackToPR(v *pullRequestReview, number int) {
	if v == nil || number < 1 {
		return
	}
	// Cache the currently loaded single PR before switching away.
	if !v.stack.overviewMode && v.review != nil {
		if v.stack.layerReviews == nil {
			v.stack.layerReviews = map[int]*github.Review{}
		}
		if v.stack.layerScopes == nil {
			v.stack.layerScopes = map[int][2][]reviewFile{}
		}
		v.stack.layerReviews[v.review.Number] = v.review
		v.stack.layerScopes[v.review.Number] = v.scopes
	}

	v.stack.overviewMode = false
	v.stack.approving = false
	v.stack.approveResults = nil
	v.numberText = strconv.Itoa(number)

	if cached, ok := v.stack.layerReviews[number]; ok && cached != nil {
		v.review = cached
		v.scopes = v.stack.layerScopes[number]
		v.scope = 0
		if cached.PreviousSHA != "" && cached.IntervalError == "" {
			v.scope = 1
		}
		v.commitIndex = 0
		v.commitFiles = nil
		v.navTree = nil
		v.selected = ""
		v.anchor = github.Draft{}
		v.applyPendingStackThreadJump()
		v.refreshNav()
		v.refreshView()
		return
	}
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

func (a *App) openApproveStackModal(v *pullRequestReview) {
	if v == nil || !v.stack.hasStack() || v.busy {
		return
	}
	sel := make(map[int]bool, len(v.stack.path))
	for _, pr := range v.stack.path {
		eligible := strings.EqualFold(pr.State, "OPEN") && !pr.IsDraft && pr.HeadSHA != ""
		sel[pr.Number] = eligible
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
		if !v.stack.approveSelected[pr.Number] {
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
			if a.gen != gen || v.mutationSeq != seq || (hadTab && !a.hasPRReviewTab(v)) {
				return
			}
			v.cancel = nil
			v.busy, v.mutating = false, false
			defer v.refreshView()
			if ctxErr != nil {
				v.msg = "Stack approval interrupted. Refresh to verify on GitHub before retrying."
				return
			}
			v.stack.approveResults = results
			approvedCount := 0
			failedCount := 0
			for _, res := range results {
				if res.Approved {
					approvedCount++
					for i := range v.stack.path {
						if v.stack.path[i].Number == res.Number {
							v.stack.path[i].ReviewDecision = github.ReviewDecisionApproved
						}
					}
				} else if res.Err != nil {
					failedCount++
				}
			}
			if failedCount == 0 {
				v.stack.approving = false
				v.stack.approveBody = ""
				v.msg = fmt.Sprintf("Approved %d pull request(s) in stack.", approvedCount)
			} else {
				v.msg = fmt.Sprintf("Approved %d of %d pull requests; %d failed (see details below).", approvedCount, len(results), failedCount)
			}
			a.invalidatePRNavAfterMutation(repo)
		})
	})
}

func (a *App) prStackBar(v *pullRequestReview) {
	if !v.stack.hasStack() {
		return
	}
	p := colors()
	idx := v.stack.activeLayerIndex(v)
	ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Align(s.Center), s.Padding(4, 0, 2, 0)).Children(func() {
		// Combined Stack Overview pill.
		allLabel := fmt.Sprintf("%s (%d)", prText("prStackAllTab"), len(v.stack.path))
		allBtn := ui.ButtonBase().Key("stack-tab-all").Style(s.Height(24), s.Padding(0, 8), s.Radius(12), s.Align(s.Center)).Label(allLabel)
		if v.stack.overviewMode {
			allBtn.Style(s.Background(p.SelectedRow))
		} else {
			allBtn.Style(s.Hover(s.Background(p.Pill)))
		}
		allBtn.Children(func() {
			ui.Text(allLabel).Style(s.FontSize(11), s.FontWeight(600), s.SingleLine(true))
		})
		allBtn.OnClick(func() { a.switchStackToOverview(v) })

		for _, pr := range v.stack.path {
			pr := pr
			active := !v.stack.overviewMode && v.review != nil && v.review.Number == pr.Number
			label := fmt.Sprintf("#%d", pr.Number)
			if pr.IsDraft {
				label += " Draft"
			} else if badge, _ := prReviewDecisionBadge(pr.ReviewDecision, a); badge != "" {
				label += " " + badge
			}
			btn := ui.ButtonBase().Key(fmt.Sprintf("stack-tab-%d", pr.Number)).Style(s.Height(24), s.Padding(0, 8), s.Radius(12), s.Align(s.Center)).Label(label).Tooltip(pr.Title)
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
				ui.Text(label).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(col), s.SingleLine(true))
			})
			btn.OnClick(func() { a.switchStackToPR(v, pr.Number) })
		}

		ui.Box().Style(s.Grow(1))
		// Previous / Next layer stepping buttons.
		glyphButton(icons.Back, locales.MsgPreviousCommit(), locales.MsgPreviousCommit(), false, v.stack.overviewMode || idx <= 0).OnClick(func() {
			if idx > 0 {
				a.switchStackToPR(v, v.stack.path[idx-1].Number)
			}
		})
		glyphButton(icons.Forward, locales.MsgNextCommit(), locales.MsgNextCommit(), false, !v.stack.overviewMode && idx >= len(v.stack.path)-1).OnClick(func() {
			if v.stack.overviewMode {
				a.switchStackToPR(v, v.stack.path[0].Number)
				return
			}
			if idx >= 0 && idx < len(v.stack.path)-1 {
				a.switchStackToPR(v, v.stack.path[idx+1].Number)
			}
		})
	})
}

func (a *App) prStackOverviewHeading(v *pullRequestReview, compact bool) {
	p := colors()
	ov := v.stack.overview
	path := v.stack.path
	rootPR := path[0]
	tipPR := path[len(path)-1]

	ui.Column().Style(s.Width(s.Fill), s.Gap(7)).Children(func() {
		a.prStackBar(v)
		ui.Row().Style(s.Width(s.Fill), s.Gap(7), s.Align(s.Center)).Children(func() {
			if compact {
				glyphButton(icons.Sidebar, locales.MsgNavigator(), locales.MsgNavigator(), false, false).OnClick(func() {
					v.mutate(func() { v.showNavigation = !v.showNavigation })
				})
			}
			symbolIcon(icons.ReviewPR, 14, s.Palette.Accent)
			ui.Textf("%s · %s (%d PRs)", v.repo.FullName(), prText("prStackBadge"), len(path)).Style(s.FontSize(12), s.FontWeight(600))
			ui.Box().Style(s.Grow(1))
			a.prStackThreadPicker(v)
			glyphButton(icons.Refresh, locales.MsgRefresh(), locales.MsgRefresh(), false, false).OnClick(func() {
				a.loadStackOverview(v)
			})
			ui.PrimaryButton(prText("prStackApprove")).Style(s.Height(28), s.FontSize(12), s.Padding(0, 12)).OnClick(func() {
				a.openApproveStackModal(v)
			})
		})
		ui.Textf("%s → #%d %s", rootPR.Title, tipPR.Number, tipPR.Title).Style(s.FontSize(20), s.FontWeight(600), s.Width(s.Fill))
		ui.Text(tipPR.HeadRefName+" → "+rootPR.BaseRefName).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"))

		if ov != nil && len(ov.StaleLinks) > 0 {
			var reasons []string
			for _, st := range ov.StaleLinks {
				reasons = append(reasons, st.Reason)
			}
			ui.Row().Key("stack-stale-banner").Style(s.Width(s.Fill), s.Padding(8, 10), s.Radius(6), s.Background(p.InfoBg), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text("Stale stack: "+strings.Join(reasons, "; ")).Style(s.FontSize(12), s.TextColor(a.gitStatusColor('M')), s.Grow(1), s.MinWidth(0))
				ui.Button(prText("prStackStaleAction")).Style(s.Height(24), s.FontSize(11), s.Padding(0, 8)).OnClick(func() {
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
	threads := v.stack.overview.Threads
	title := prText("prUnresolved")
	b := ui.ButtonBase().Key("pr-stack-discussions").Style(s.Direction(s.Horizontal), s.Height(24), s.Align(s.Center), s.Gap(4), s.Radius(4), s.Padding(0, 5)).Label(title).Tooltip(title)
	b.Style(hoverBackground(pillColor))
	b.Children(func() {
		symbolIcon(icons.ReviewDiscussion, 14, colors().Muted)
		ui.Text(strconv.Itoa(len(threads))).Style(s.FontSize(12), s.TextColor(mutedColor))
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

func (a *App) prStackLayerFilterChips(v *pullRequestReview) {
	if !v.stack.overviewMode || !v.stack.hasStack() {
		return
	}
	p := colors()
	ui.ScrollView().Key("stack-layer-filters").Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill), s.Height(26)).Scrollbars(false).Children(func() {
		ui.Row().Style(s.Padding(2, 6), s.Gap(4), s.Align(s.Center)).Children(func() {
			allActive := v.stack.layerFilter == 0
			allBtn := ui.ButtonBase().Key("layer-filter-all").Style(s.Height(20), s.Padding(0, 6), s.Radius(10), s.Align(s.Center)).Label(prText("prStackLayerFilterAll"))
			if allActive {
				allBtn.Style(s.Background(p.SelectedRow))
			} else {
				allBtn.Style(s.Hover(s.Background(p.Pill)))
			}
			allBtn.Children(func() {
				ui.Text(prText("prStackLayerFilterAll")).Style(s.FontSize(10), s.SingleLine(true))
			})
			allBtn.OnClick(func() {
				v.mutateNav(func() {
					v.stack.layerFilter = 0
					v.navTree = nil
				})
				v.refreshView()
			})

			for _, pr := range v.stack.path {
				pr := pr
				active := v.stack.layerFilter == pr.Number
				lbl := fmt.Sprintf("#%d", pr.Number)
				btn := ui.ButtonBase().Key(fmt.Sprintf("layer-filter-%d", pr.Number)).Style(s.Height(20), s.Padding(0, 6), s.Radius(10), s.Align(s.Center)).Label(lbl)
				if active {
					btn.Style(s.Background(p.SelectedRow))
				} else {
					btn.Style(s.Hover(s.Background(p.Pill)))
				}
				btn.Children(func() {
					ui.Text(lbl).Style(s.FontSize(10), s.FontFeatures("tnum"), s.SingleLine(true))
				})
				btn.OnClick(func() {
					v.mutateNav(func() {
						v.stack.layerFilter = pr.Number
						v.navTree = nil
					})
					v.refreshView()
				})
			}
		})
	})
}

func (a *App) prApproveStackPanel(v *pullRequestReview) {
	p := colors()
	ui.Column().Key("approve-stack-panel").Style(s.Width(s.Fill), s.Background(p.Sidebar), s.Padding(10, 14), s.Gap(7), s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.Hairline)).Children(func() {
		prCaption(prText("prStackApproveConfirm"))
		for _, pr := range v.stack.path {
			pr := pr
			eligible := strings.EqualFold(pr.State, "OPEN") && !pr.IsDraft && pr.HeadSHA != ""
			short := pr.HeadSHA
			if len(short) > 7 {
				short = short[:7]
			}
			checked := ui.NewSignal(v.stack.approveSelected[pr.Number])
			ui.Row().Key(fmt.Sprintf("approve-pr-%d", pr.Number)).Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Checkbox(checked, fmt.Sprintf("#%d", pr.Number)).Disabled(!eligible).OnChange(func() {
					v.stack.approveSelected[pr.Number] = checked.Peek()
				})
				ui.Text(pr.Title).Style(s.FontSize(12), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
				if short != "" {
					ui.Text(short).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(p.Muted))
				}
				if pr.IsDraft {
					ui.Text("Draft").Style(s.FontSize(10), s.TextColor(p.Muted))
				}
			})
		}
		if len(v.stack.approveResults) > 0 {
			ui.Column().Style(s.Width(s.Fill), s.Gap(3), s.Padding(4, 0)).Children(func() {
				for _, res := range v.stack.approveResults {
					res := res
					switch {
					case res.Approved:
						ui.Textf("#%d · Approved", res.Number).Style(s.FontSize(11), s.TextColor(a.gitStatusColor('A')))
					case res.Err != nil:
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Textf("#%d · Failed: %s", res.Number, res.Err.Error()).Style(s.FontSize(11), s.TextColor(a.gitStatusColor('D')), s.Grow(1), s.MinWidth(0))
							ui.Button(fmt.Sprintf("Open #%d", res.Number)).Style(s.Height(20), s.FontSize(10), s.Padding(0, 6)).OnClick(func() {
								a.switchStackToPR(v, res.Number)
							})
						})
					}
				}
			})
		}
		bodySig := ui.NewSignal(v.stack.approveBody)
		ui.TextInput(bodySig).OnChange(func() { v.stack.approveBody = bodySig.Peek() }).Placeholder(prText("prSummary")).Style(s.Width(s.Fill))
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(6)).Children(func() {
			ui.Button(locales.Cancel()).OnClick(func() {
				v.mutate(func() { v.stack.approving = false })
			})
			ui.PrimaryButton(prText("prApprove")).OnClick(func() {
				a.executeApproveStack(v)
			})
		})
	})
}
