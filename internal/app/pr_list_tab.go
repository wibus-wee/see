package app

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/github"
	"see/locales"
)

const prListTabKey = diffTabPrefix + "pr-list"

func (a *App) openPullRequestsListTab() {
	if !a.prNavEnabled() || a.focus == nil {
		return
	}
	for _, owner := range a.groups() {
		if d := owner.diffs[prListTabKey]; d != nil && d.prList {
			a.activateIn(owner, prListTabKey)
			a.bumpPRNavList()
			return
		}
	}
	g := a.focus
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	g.diffs[prListTabKey] = &gitDiffTab{
		name:   prText("prNavTitle"),
		prList: true,
	}
	g.addTab(prListTabKey, len(g.order))
	a.activateIn(g, prListTabKey)
	a.bumpPRNavList()
}

func (a *App) isPRListTabActive() bool {
	return a.focus != nil && a.focus.active == prListTabKey
}

func (a *App) pullRequestListTabContent(_ *group) {
	ui.DynamicOn(a.prNavRevision().Get, func(uint64) {
		a.renderPullRequestListTab()
	})
}

func (a *App) renderPullRequestListTab() {
	p := colors()
	nav := &a.github.nav
	if nav.listTabScroll == nil {
		nav.listTabScroll = ui.NewScrollState()
	}

	ui.Column().Style(
		s.Grow(1), s.Width(s.Fill), s.Height(s.Fill),
		s.MinHeight(0), s.MinWidth(0), s.Overflow(s.Clip), s.Background(p.Editor),
	).Children(func() {
		if !a.workspaceTrusted() {
			a.prNavigatorUnavailable(
				icons.Shield,
				prText("prNavTitle"),
				prText("prNavTrustRequired"),
				func() {
					ui.PrimaryButton(prText("prNavTrustAction")).Style(s.Height(28), s.FontSize(12), s.Padding(0, 16), s.Radius(6)).OnClick(func() {
						a.requestTrust(func() { a.refreshPullRequestsIfStale(true) })
					})
				},
			)
			return
		}

		if nav.err != nil && a.currentPRList() == nil {
			a.prNavigatorErrorState(nav.err, 360)
			return
		}

		if !nav.selectedRepo.Valid() {
			if nav.loading {
				a.prNavigatorLoading()
				return
			}
			a.prNavigatorUnavailable(icons.ReviewPR, prText("prNavTitle"), prText("prNavNoRemote"), nil)
			return
		}

		list := a.currentPRList()

		// Open macOS header over the scrollable PR list canvas (no bottom border rule).
		ui.Column().Style(
			s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center),
			s.Padding(16, 24, 6, 24),
		).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(960), s.Gap(10)).Children(func() {
				a.prListTabHeaderRow(list)
				a.prListTabSegmentedPresets(list)
				if nav.showURLInput {
					a.prNavigatorURLBar()
				}
				if nav.err != nil {
					a.prListTabNotice(icons.Warning, prWarningColor(), p.WarnBg, nav.err.Error())
				} else if nav.rateLimitedMsg != "" {
					a.prListTabNotice(icons.Warning, prWarningColor(), p.WarnBg, prText("prNavRateLimited"))
				}
			})
		})

		if list == nil && nav.loading {
			a.prNavigatorLoading()
			return
		}

		ui.ScrollView().Key("pr-list-tab-scroll").Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).TrackScroll(nav.listTabScroll).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(12, 24, 32, 24)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.MaxWidth(960), s.Gap(18)).Children(func() {
					ui.DynamicOn(a.prNavListRevision().Get, func(uint64) {
						cur := a.currentPRList()
						a.prListTabBody(cur)
						if cur != nil && ((nav.preset != prPresetClosed && cur.HasNextOpen) || (nav.preset == prPresetClosed && cur.HasNextClosed)) {
							ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(6, 0)).Children(func() {
								ui.Button(prText("prNavLoadMore")).Style(s.Height(26), s.FontSize(12), s.Padding(0, 14), s.Radius(6)).Disabled(nav.loadingMore).OnClick(func() {
									a.loadMorePullRequests()
								})
							})
						}
					})
				})
			})
		})
	})
}

func (a *App) prListTabHeaderRow(_ *github.PullRequestList) {
	p := colors()
	nav := &a.github.nav
	ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
		repoLabel := nav.selectedRepo.FullName()
		if nav.selectedRepo.Host != "github.com" {
			repoLabel = nav.selectedRepo.Host + "/" + repoLabel
		}
		if len(nav.remotes) > 1 {
			if nav.openTabRemoteMenu == nil {
				nav.openTabRemoteMenu = ui.NewSignal(false)
			}
			btn := ui.ButtonBase().Key("pr-tab-remote-picker").Style(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6),
				s.Padding(0, 8), s.Height(28), s.Radius(6),
				s.Hover(s.Background(p.Pill)),
			).Label(repoLabel).Tooltip(repoLabel)
			btn.Children(func() {
				a.personAvatar(nav.selectedRepo.Owner, "", 20)
				ui.Text(repoLabel).Style(s.FontSize(15), s.FontWeight(600), s.TextColor(p.Text), s.SingleLine(true))
				symbolIcon(icons.Chevron, 9, p.Muted).Style(s.Rotate(90))
			})
			btn.PopoverMenuButton(func(m *ui.Menu) {
				for _, rc := range nav.remotes {
					rc := rc
					itemLabel := rc.Repo.FullName()
					if rc.Repo.Host != "github.com" {
						itemLabel = rc.Repo.Host + "/" + itemLabel
					}
					m.Item(itemLabel).Trailing(rc.Name).Checked(rc.Name == nav.selectedRemote).OnClick(func() {
						a.switchPRRemote(rc.Name)
					})
				}
			}, ui.PopoverMenuButtonOptions{Open: nav.openTabRemoteMenu, Panel: popoverMenuPanel()})
		} else {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				a.personAvatar(nav.selectedRepo.Owner, "", 20)
				ui.Text(repoLabel).Style(s.FontSize(15), s.FontWeight(600), s.TextColor(p.Text), s.SingleLine(true))
			})
		}

		ui.Box().Style(s.Grow(1))

		sig := a.prNavFilterSignal()
		ui.SearchField(sig).Key("pr-tab-filter").OnChange(func() {
			nav.filterText = sig.Peek()
			a.bumpPRNavList()
		}).Placeholder(prText("prNavFilterPlaceholder")).Label(prText("prNavFilterPlaceholder")).Style(
			s.Width(220), s.Height(28), s.Radius(14), s.FontSize(12),
			s.Background(pillColor), s.BorderWidth(0),
		)

		ui.DynamicOn(a.prNavListRevision().Get, func(uint64) {
			raw := strings.TrimSpace(nav.filterText)
			if strings.HasPrefix(raw, "https://") || (strings.HasPrefix(raw, "#") && len(raw) > 1) {
				ui.Button(prText("prNavOpenURLAction")).Style(s.Height(26), s.FontSize(11.5), s.Padding(0, 10), s.Radius(6)).OnClick(func() {
					a.submitPRURLOrNumber(raw)
				})
			}
		})

		if nav.loading {
			ui.Spinner().Style(s.FontSize(11))
		}
		glyphButton(icons.Link, prText("prNavOpenURLAction"), prText("prNavOpenURLPlaceholder"), nav.showURLInput, false).OnClick(func() {
			nav.showURLInput = !nav.showURLInput
			nav.urlError = ""
			a.bumpPRNav()
		})
		glyphButton(icons.Refresh, locales.MsgRefresh(), locales.MsgRefresh(), false, nav.loading).OnClick(func() {
			a.refreshPullRequestsIfStale(true)
		})
	})
}

var prTabAnchorSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 280 * time.Millisecond, Bounce: 0.28}}

// prListTabSegmentedPresets renders GitHub-style borderless underline tabs
// without an enclosing rail, paired with a spring-animated floating anchor bar
// that glides between tabs on selection changes.
func (a *App) prListTabSegmentedPresets(_ *github.PullRequestList) {
	p := colors()
	presetSig := a.prNavPresetSignal()
	presets := []prNavPreset{
		prPresetOpen,
		prPresetReviewRequested,
		prPresetMine,
		prPresetDraft,
		prPresetClosed,
	}
	const tabGap float32 = 4
	const anchorInset float32 = 8

	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
		sizes := make([]ui.Reader[ui.Size], len(presets))
		tabRow := ui.Row().Key("pr-tab-underline-nav").Style(s.Gap(tabGap), s.Align(s.Center), s.Padding(0, 0, 6, 0))
		tabRow.Children(func() {
			for i, preset := range presets {
				i, preset := i, preset
				title := prPresetTitle(preset)
				btn := ui.ButtonBase().Key("pr-tab-preset-"+strconv.Itoa(int(preset))).Style(
					s.Direction(s.Horizontal), s.Height(28), s.Padding(0, 10), s.Radius(6),
					s.Gap(6), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					s.Hover(s.Background(p.Pill)),
				).Label(title)
				btn.Children(func() {
					ui.Dynamic(func() {
						a.prNavListRevision().Get()
						active := presetSig.Get() == preset
						col, iconCol, weight := p.Muted, p.Muted, 400
						if active {
							col, iconCol, weight = p.Text, s.Palette.Accent, 600
						}
						symbolIcon(prPresetIcon(preset), 13, iconCol)
						ui.Text(title).Style(s.FontSize(12), s.FontWeight(weight), s.TextColor(col), s.SingleLine(true))
						if cur := a.currentPRList(); cur != nil {
							if cnt := prPresetCount(cur, preset); cnt > 0 {
								gitSidebarCount(cnt)
							}
						}
					})
				})
				btn.OnClick(func() { a.setPRNavPreset(preset) })
				sizes[i] = btn.Size()
			}

			anchorX := ui.AnimateTo(func() float32 {
				active := presetSig.Get()
				var x float32
				for i, preset := range presets {
					if preset == active {
						return x + anchorInset
					}
					x += sizes[i].Get().Width + tabGap
				}
				return anchorInset
			}, prTabAnchorSpring)
			anchorW := ui.AnimateTo(func() float32 {
				active := presetSig.Get()
				for i, preset := range presets {
					if preset == active {
						w := sizes[i].Get().Width - 2*anchorInset
						if w < 12 {
							return 0
						}
						return w
					}
				}
				return 0
			}, prTabAnchorSpring)

			ui.Box().Key("pr-tab-anchor").Style(
				s.Position(s.Absolute),
				s.InsetStart(func() float32 { return anchorX.Get() }),
				s.Bottom(0),
				s.Width(func() float32 { return anchorW.Get() }),
				s.Height(2.5),
				s.Radius(1.25),
				s.Background(s.Palette.Accent),
			).PassThrough(true)
		})
	})
}

func (a *App) prListTabNotice(icon *ui.SVG, tint, bg s.Color, text string) {
	p := colors()
	ui.Row().Style(
		s.Width(s.Fill), s.Padding(7, 10), s.Radius(7), s.Background(bg),
		s.BorderWidth(1), s.BorderColor(p.Hairline), s.Gap(8), s.Align(s.Center),
	).Children(func() {
		symbolIcon(icon, 13, tint)
		ui.Text(text).Style(s.FontSize(12), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0))
	})
}

func (a *App) prListTabBody(list *github.PullRequestList) {
	p := colors()
	nav := &a.github.nav
	if list == nil {
		return
	}

	if nav.preset == prPresetClosed {
		items := filteredPRListItems(list, nav.preset, nav.filterText)
		if len(items) == 0 {
			a.prNavigatorUnavailable(icons.ReviewPR, "", prText("prNavEmpty"), nil)
			return
		}
		a.prListTabGroupCard(prText("prNavPresetClosed"), len(items), nil, func() {
			for i, pr := range items {
				a.prListTabRow(list.Repo, pr, prListTabRowOpts{first: i == 0})
			}
		})
		return
	}

	matching := make(map[int]bool, len(list.Open))
	for _, pr := range filteredPRListItems(list, nav.preset, nav.filterText) {
		matching[pr.Number] = true
	}
	if len(matching) == 0 {
		a.prNavigatorUnavailable(icons.ReviewPR, "", prText("prNavEmpty"), nil)
		return
	}

	branchNum := 0
	if list.BranchPR != nil && matching[list.BranchPR.Number] {
		branchNum = list.BranchPR.Number
	}

	// Hoist stack containing current branch to the top.
	orderedStacks := make([]github.StackGroup, 0, len(list.Forest.Stacks))
	for _, group := range list.Forest.Stacks {
		hasMatch := false
		hasBranch := false
		for _, node := range group.Nodes {
			if matching[node.PR.Number] {
				hasMatch = true
			}
			if branchNum > 0 && node.PR.Number == branchNum {
				hasBranch = true
			}
		}
		if !hasMatch {
			continue
		}
		if hasBranch {
			orderedStacks = append([]github.StackGroup{group}, orderedStacks...)
		} else {
			orderedStacks = append(orderedStacks, group)
		}
	}

	for _, group := range orderedStacks {
		group := group
		a.prListTabStackCard(list, group, matching, branchNum)
	}

	var standalone []github.PullRequestSummary
	for _, pr := range list.Forest.Standalone {
		if matching[pr.Number] {
			standalone = append(standalone, pr)
		}
	}
	if len(standalone) > 0 {
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Padding(0, 2), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(prText("prNavTitle")).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(p.Muted))
				gitSidebarCount(len(standalone))
			})
			a.prListTabGroupCard("", 0, nil, func() {
				for i, pr := range standalone {
					a.prListTabRow(list.Repo, pr, prListTabRowOpts{
						first:           i == 0,
						isCurrentBranch: branchNum > 0 && pr.Number == branchNum,
					})
				}
			})
		})
	}
}

func (a *App) prListTabStackCard(list *github.PullRequestList, group github.StackGroup, matching map[int]bool, branchNum int) {
	p := colors()
	primaryPath := group.Paths[0]
	rootPR := primaryPath[0]
	tipPR := primaryPath[len(primaryPath)-1]

	var visible []github.StackNode
	var totalAdds, totalDels int
	for _, node := range group.Nodes {
		totalAdds += node.PR.Additions
		totalDels += node.PR.Deletions
		if matching[node.PR.Number] {
			visible = append(visible, node)
		}
	}
	if len(visible) == 0 {
		return
	}

	title := fmt.Sprintf("%s → %s", tipPR.HeadRefName, rootPR.BaseRefName)
	ui.Column().Key(fmt.Sprintf("pr-tab-stack-%d", group.RootNumber)).Style(
		s.Width(s.Fill), s.Radius(10), s.Background(p.Card),
		s.BorderWidth(1), s.BorderColor(p.Hairline), s.Overflow(s.Clip),
	).Children(func() {
		ui.Row().Style(
			s.Width(s.Fill), s.Padding(10, 14), s.Gap(8), s.Align(s.Center),
			s.Background(p.TabHover), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Hairline),
		).Children(func() {
			symbolIcon(icons.Worktree, 14, s.Palette.Accent)
			ui.Text(prText("prStackBadge")).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(p.Text), s.SingleLine(true))
			gitSidebarCount(len(group.Nodes))
			ui.Text(title).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
			ui.Box().Style(s.Grow(1))
			if totalAdds > 0 || totalDels > 0 {
				ui.Row().Style(s.Gap(5), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					ui.Textf("+%d", totalAdds).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(a.gitStatusColor('A')))
					ui.Textf("−%d", totalDels).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(a.gitStatusColor('D')))
				})
			}
			ui.Button(prText("prStackPreview")).Key(fmt.Sprintf("tab-preview-stack-%d", group.RootNumber)).Style(
				s.Height(24), s.FontSize(11.5), s.Padding(0, 10), s.Radius(6), s.NoShrink(true),
			).OnClick(func() {
				a.openStackPreview(list.Repo, primaryPath)
			})
		})
		for i, node := range visible {
			node := node
			nodePath := list.Forest.PreferredPathForPR(node.PR.Number)
			if group.IsBranching && node.IsLeaf {
				nodePath = list.Forest.PathToPR(node.PR.Number)
			}
			a.prListTabRow(list.Repo, node.PR, prListTabRowOpts{
				first:           i == 0,
				stackStep:       fmt.Sprintf("%d/%d", node.Position, node.Total),
				stackPath:       nodePath,
				isCurrentBranch: branchNum > 0 && node.PR.Number == branchNum,
			})
		}
	})
}

func (a *App) prListTabGroupCard(title string, count int, trailing func(), body func()) {
	p := colors()
	ui.Column().Style(
		s.Width(s.Fill), s.Radius(10), s.Background(p.Card),
		s.BorderWidth(1), s.BorderColor(p.Hairline), s.Overflow(s.Clip),
	).Children(func() {
		if title != "" {
			ui.Row().Style(
				s.Width(s.Fill), s.Padding(10, 14), s.Gap(8), s.Align(s.Center),
				s.Background(p.TabHover), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Hairline),
			).Children(func() {
				ui.Text(title).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(p.Text))
				gitSidebarCount(count)
				ui.Box().Style(s.Grow(1))
				if trailing != nil {
					trailing()
				}
			})
		}
		body()
	})
}

type prListTabRowOpts struct {
	first           bool
	stackStep       string
	stackPath       []github.PullRequestSummary
	isCurrentBranch bool
}

func (a *App) prListTabRow(repo github.RepoRef, pr github.PullRequestSummary, opts prListTabRowOpts) {
	p := colors()
	rowStyle := s.Of(
		s.Direction(s.Horizontal), s.Width(s.Fill), s.Padding(11, 14),
		s.Gap(10), s.Align(s.Center), s.Hover(s.Background(p.TabHover)),
	)
	if !opts.first {
		rowStyle = s.Of(rowStyle, s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.Hairline))
	}

	stateColor := a.gitStatusColor('A')
	stateIcon := icons.ReviewPR
	switch {
	case pr.IsDraft:
		stateColor = p.Dim
		stateIcon = icons.DraftCircle
	case strings.EqualFold(pr.State, "MERGED"):
		stateColor = s.Palette.Accent
	case strings.EqualFold(pr.State, "CLOSED"):
		stateColor = p.Err
	}

	row := ui.ButtonBase().Key(fmt.Sprintf("pr-tab-row-%d", pr.Number)).Style(rowStyle).Label(fmt.Sprintf("#%d %s", pr.Number, pr.Title))
	row.Children(func() {
		if opts.stackStep != "" {
			ui.Text(opts.stackStep).Style(s.Width(24), s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(p.Dim), s.SingleLine(true), s.NoShrink(true))
		}
		symbolIcon(stateIcon, 14, stateColor)

		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(pr.Title).Style(
					s.FontSize(13), s.FontWeight(500), s.TextColor(p.Text),
					s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
				if opts.isCurrentBranch {
					ui.Row().Style(
						s.Gap(4), s.Padding(1, 6), s.Radius(4), s.Align(s.Center),
						s.Background(s.Palette.Accent.Alpha(0.14)), s.NoShrink(true),
					).Children(func() {
						symbolIcon(icons.Git, 10, s.Palette.Accent)
						ui.Text(prText("prNavCurrentBranch")).Style(s.FontSize(10), s.FontWeight(500), s.TextColor(s.Palette.Accent), s.SingleLine(true))
					})
				}
			})

			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Textf("#%d", pr.Number).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(p.Muted), s.SingleLine(true), s.NoShrink(true))
				if pr.Author != "" {
					ui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						a.personAvatar(pr.Author, "", 14)
						ui.Text(pr.Author).Style(s.FontSize(11.5), s.TextColor(p.Muted), s.SingleLine(true))
					})
				}
				if rel := prCompactTime(pr.UpdatedAt, time.Now()); rel != "" {
					ui.Text("· "+rel).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(p.Muted), s.SingleLine(true), s.NoShrink(true))
				}
				if pr.HeadRefName != "" && pr.BaseRefName != "" {
					ui.Text(pr.HeadRefName+" → "+pr.BaseRefName).Style(
						s.Font("monospace"), s.FontSize(11), s.TextColor(p.Dim),
						s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
					)
				}
			})
		})

		// Right-aligned 2-line metadata stack mirroring the left 2-line rhythm:
		// Line 1: review/CI status; Line 2: tabular diff stats + discussion count.
		ui.Column().Style(s.Align(s.End), s.Justify(s.Center), s.Gap(3), s.NoShrink(true)).Children(func() {
			a.prListTabStatusLabel(pr)
			if pr.Additions > 0 || pr.Deletions > 0 || pr.UnresolvedThreads > 0 {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					if pr.Additions > 0 || pr.Deletions > 0 {
						ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
							ui.Textf("+%d", pr.Additions).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(a.gitStatusColor('A')))
							ui.Textf("−%d", pr.Deletions).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(a.gitStatusColor('D')))
						})
					}
					if pr.UnresolvedThreads > 0 {
						ui.Row().Style(s.Gap(3), s.Align(s.Center)).Children(func() {
							symbolIcon(icons.ReviewDiscussion, 11, p.Muted)
							ui.Text(strconv.Itoa(pr.UnresolvedThreads)).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(p.Muted))
						})
					}
				})
			}
		})
	})

	row.OnClick(func() {
		if len(opts.stackPath) >= 2 {
			a.openPullRequestInStack(repo, pr.Number, opts.stackPath)
			return
		}
		a.openPullRequestByRef(repo, pr.Number)
	})
}

func (a *App) prListTabStatusLabel(pr github.PullRequestSummary) {
	p := colors()
	switch {
	case pr.IsDraft:
		ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			symbolIcon(icons.DraftCircle, 11, p.Dim)
			ui.Text(prText("prNavPresetDraft")).Style(s.FontSize(11), s.TextColor(p.Dim))
		})
	case pr.ReviewDecision == github.ReviewDecisionChangesRequested ||
		pr.CheckState == github.CheckStateFailure || pr.CheckState == github.CheckStateError:
		ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			symbolIcon(icons.XCircle, 11, p.Err)
			label := "Changes"
			if pr.CheckState == github.CheckStateFailure || pr.CheckState == github.CheckStateError {
				label = "Checks failed"
			}
			ui.Text(label).Style(s.FontSize(11), s.TextColor(p.Err))
		})
	case pr.ReviewDecision == github.ReviewDecisionApproved:
		ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			symbolIcon(icons.CheckCircle, 11, a.gitStatusColor('A'))
			ui.Text("Approved").Style(s.FontSize(11), s.TextColor(a.gitStatusColor('A')))
		})
	case pr.CheckState == github.CheckStatePending || pr.CheckState == github.CheckStateExpected:
		ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			symbolIcon(icons.PendingCircle, 11, prWarningColor())
			ui.Text("Pending").Style(s.FontSize(11), s.TextColor(prWarningColor()))
		})
	case pr.CheckState == github.CheckStateSuccess:
		ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			symbolIcon(icons.CheckCircle, 11, a.gitStatusColor('A'))
			ui.Text("Passing").Style(s.FontSize(11), s.TextColor(p.Muted))
		})
	}
}
