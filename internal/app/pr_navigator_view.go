package app

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/github"
	"see/locales"
)

func prWarningColor() s.Color {
	return s.LightDark(s.RGB(0xc9, 0x74, 0x00), s.RGB(0xff, 0x9f, 0x0a))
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

		if nav.showURLInput {
			a.prNavigatorURLBar()
		}

		if nav.err != nil && a.currentPRList() == nil {
			if !a.isPRListTabActive() {
				a.prNavigatorErrorState(nav.err, 224)
				return
			}
		}

		if !nav.selectedRepo.Valid() {
			if nav.loading {
				a.prNavigatorLoading()
				return
			}
			a.prNavigatorUnavailable(
				icons.ReviewPR,
				prText("prNavTitle"),
				prText("prNavNoRemote"),
				func() {
					if !nav.showURLInput {
						ui.Button(prText("prNavOpenURLAction")).Style(s.Height(28), s.FontSize(12), s.Padding(0, 14), s.Radius(6)).OnClick(func() {
							nav.showURLInput = true
							a.bumpPRNav()
						})
					}
				},
			)
			return
		}

		list := a.currentPRList()

		if nav.err != nil && a.currentPRList() == nil {
			// When the PR List tab is active it displays the full-width error/auth
			// state, so avoid duplicating a second inline notice in the sidebar.
		} else if nav.err != nil {
			a.prNavigatorInlineNotice(icons.Warning, prWarningColor(), p.WarnBg, nav.err.Error())
		} else if nav.rateLimitedMsg != "" {
			a.prNavigatorInlineNotice(icons.Warning, prWarningColor(), p.WarnBg, prText("prNavRateLimited"))
		}

		if list == nil && nav.loading {
			a.prNavigatorLoading()
			return
		}

		ui.ScrollView().Key("pr-nav-scroll").Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).TrackScroll(nav.scroll).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(4, sidebarInset-2, 12, sidebarInset-2), s.Gap(2)).Children(func() {
				ui.DynamicOn(a.prNavListRevision().Get, func(uint64) {
					cur := a.currentPRList()
					a.prNavigatorList(cur)
					if cur != nil && ((nav.preset != prPresetClosed && cur.HasNextOpen) || (nav.preset == prPresetClosed && cur.HasNextClosed)) {
						ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(8, 0, 4, 0)).Children(func() {
							ui.Button(prText("prNavLoadMore")).Style(s.Height(24), s.FontSize(11.5), s.Padding(0, 12), s.Radius(6)).Disabled(nav.loadingMore).OnClick(func() {
								a.loadMorePullRequests()
							})
						})
					}
				})
			})
		})

		a.prNavigatorBottomBar()
	})
}

func (a *App) prNavigatorHeader() {
	p := colors()
	nav := &a.github.nav
	ui.Row().Style(s.Width(s.Fill), s.Height(30), s.Padding(4, 10, 4, 10), s.Gap(4), s.Align(s.Center)).Children(func() {
		if nav.selectedRepo.Valid() {
			label := nav.selectedRepo.FullName()
			if nav.selectedRepo.Host != "github.com" {
				label = nav.selectedRepo.Host + "/" + label
			}
			if len(nav.remotes) > 1 {
				if nav.openRemoteMenu == nil {
					nav.openRemoteMenu = ui.NewSignal(false)
				}
				btn := ui.ButtonBase().Key("pr-remote-picker").Style(
					s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(4),
					s.Padding(0, 6), s.Height(22), s.Radius(5), s.MinWidth(0), s.Shrink(1),
				).Label(label).Tooltip(label)
				btn.Style(s.Hover(s.Background(p.Pill)))
				btn.Children(func() {
					ui.Text(label).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(p.Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
					symbolIcon(icons.Chevron, 8, p.Muted).Style(s.Rotate(90))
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
				}, ui.PopoverMenuButtonOptions{Open: nav.openRemoteMenu, Panel: popoverMenuPanel()})
			} else {
				ui.Text(label).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(p.Text), s.Padding(0, 2), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
			}
		} else {
			ui.Text(prText("prNavTitle")).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(p.Muted), s.Padding(0, 2), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
		}
		ui.Box().Style(s.Grow(1))
		if nav.loading {
			ui.Spinner().Style(s.FontSize(10))
		}
		if a.workspaceTrusted() && nav.selectedRepo.Valid() {
			glyphButton(icons.OpenInTab, locales.MsgOpenInTab(), locales.MsgOpenInTab(), a.isPRListTabActive(), false).OnClick(func() {
				a.openPullRequestsListTab()
			})
		}
		glyphButton(icons.Link, prText("prNavOpenURLAction"), prText("prNavOpenURLPlaceholder"), nav.showURLInput, !a.workspaceTrusted()).OnClick(func() {
			nav.showURLInput = !nav.showURLInput
			nav.urlError = ""
			a.bumpPRNav()
		})
		glyphButton(icons.Refresh, locales.MsgRefresh(), locales.MsgRefresh(), false, !a.workspaceTrusted() || nav.loading).OnClick(func() {
			a.refreshPullRequestsIfStale(true)
		})
	})
}

// prNavigatorUnavailable renders an optically centered Apple HIG
// ContentUnavailableView aligned horizontally with the editor's "No Editor" state.
func (a *App) prNavigatorUnavailable(icon *ui.SVG, title, detail string, actions func()) {
	p := colors()
	ui.Column().Style(
		s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center),
		s.Padding(0, 18, 64, 18), s.Gap(8),
	).Children(func() {
		symbolIcon(icon, 28, p.Dim)
		if title != "" {
			ui.Text(title).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(p.Text), s.TextAlign(s.Center), s.Width(s.Fill))
		}
		if detail != "" {
			ui.Text(detail).Style(s.FontSize(11.5), s.TextColor(p.Muted), s.TextAlign(s.Center), s.Width(s.Fill), s.MaxWidth(220))
		}
		if actions != nil {
			ui.Column().Style(s.Align(s.Center), s.Padding(8, 0, 0, 0), s.Gap(10), s.Width(s.Fill)).Children(actions)
		}
	})
}

func (a *App) prNavigatorLoading() {
	p := colors()
	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(0, 18, 64, 18)).Children(func() {
		ui.Spinner()
		ui.Text(prText("prWorking")).Style(s.FontSize(11.5), s.TextColor(p.Muted))
	})
}

func (a *App) prNavigatorInlineNotice(icon *ui.SVG, tint, bg s.Color, text string) {
	p := colors()
	ui.Row().Style(s.Width(s.Fill), s.Padding(4, 10)).Children(func() {
		ui.Row().Style(
			s.Width(s.Fill), s.Padding(6, 8), s.Radius(6), s.Background(bg),
			s.BorderWidth(1), s.BorderColor(p.Hairline), s.Gap(6), s.Align(s.Center),
		).Children(func() {
			symbolIcon(icon, 12, tint)
			ui.Text(text).Style(s.FontSize(11), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0))
		})
	})
}

func (a *App) prNavigatorErrorState(err error, cardWidth float32) {
	p := colors()
	c := ui.Current()
	var authErr *github.NotAuthenticatedError
	switch {
	case errors.Is(err, github.ErrGHNotFound):
		a.prNavigatorUnavailable(icons.Warning, prText("prNavTitle"), prText("prNavGHMissing"), func() {
			ui.Button(prText("prNavRecheck")).Style(s.Height(28), s.FontSize(12), s.Padding(0, 14), s.Radius(6)).OnClick(func() {
				a.refreshPullRequestsIfStale(true)
			})
		})
	case errors.As(err, &authErr):
		cmd := authErr.LoginCommand()
		title := authErr.Host
		if title == "" {
			title = "github.com"
		}
		a.prNavigatorUnavailable(icons.Key, title, prText("prNavAuthRequired"), func() {
			ui.Column().Style(
				s.Width(s.Fill), s.MaxWidth(cardWidth), s.Padding(8, 12), s.Radius(8),
				s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Hairline),
				s.Align(s.Center), s.Justify(s.Center),
			).Children(func() {
				ui.Text(cmd).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(p.Text), s.TextAlign(s.Center), s.Width(s.Fill))
			})
			btnWidth := min(cardWidth, float32(236))
			ui.Row().Style(s.Width(s.Fill), s.MaxWidth(btnWidth), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Button(prText("prNavCopyCommand")).Style(s.Grow(1), s.Height(28), s.FontSize(11.5), s.Radius(6)).OnClick(func() {
					c.Clipboard().SetText(cmd)
				})
				ui.PrimaryButton(prText("prNavRecheck")).Style(s.Grow(1), s.Height(28), s.FontSize(11.5), s.Radius(6)).OnClick(func() {
					if a.github.client != nil {
						a.github.client.TokenProvider().Invalidate(authErr.Host)
					}
					a.refreshPullRequestsIfStale(true)
				})
			})
		})
	default:
		a.prNavigatorUnavailable(icons.Warning, prText("prNavTitle"), err.Error(), func() {
			ui.Button(prText("prNavRecheck")).Style(s.Height(28), s.FontSize(12), s.Padding(0, 14), s.Radius(6)).OnClick(func() {
				a.refreshPullRequestsIfStale(true)
			})
		})
	}
}

func (a *App) prNavigatorURLBar() {
	p := colors()
	nav := &a.github.nav
	ui.Column().Style(s.Width(s.Fill), s.Padding(4, 10, 6, 10), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Align(s.Center)).Children(func() {
			sig := a.prNavURLSignal()
			ui.TextInput(sig).Placeholder(prText("prNavOpenURLPlaceholder")).OnSubmit(func() {
				a.submitPRURLOrNumber(sig.Peek())
			}).Key("pr-nav-url-input").OnChange(func() {
				nav.urlInput = sig.Peek()
				nav.urlError = ""
			}).Style(s.Grow(1), s.Height(26), s.FontSize(11.5), s.Radius(6))
			ui.Button(prText("prNavOpenURLAction")).Style(s.Height(26), s.FontSize(11.5), s.Padding(0, 10), s.Radius(6)).OnClick(func() {
				a.submitPRURLOrNumber(nav.urlInput)
			})
		})
		if nav.urlError != "" {
			ui.Text(nav.urlError).Style(s.FontSize(11), s.TextColor(p.Err), s.Width(s.Fill))
		}
	})
}

func prPresetTitle(preset prNavPreset) string {
	switch preset {
	case prPresetReviewRequested:
		return prText("prNavPresetReviewRequested")
	case prPresetMine:
		return prText("prNavPresetMine")
	case prPresetDraft:
		return prText("prNavPresetDraft")
	case prPresetClosed:
		return prText("prNavPresetClosed")
	default:
		return prText("prNavPresetOpen")
	}
}

func prPresetIcon(preset prNavPreset) *ui.SVG {
	switch preset {
	case prPresetReviewRequested:
		return icons.Bell
	case prPresetMine:
		return icons.GitCurrent
	case prPresetDraft:
		return icons.DraftCircle
	case prPresetClosed:
		return icons.CheckCircle
	default:
		return icons.ReviewPR
	}
}

func prPresetCount(list *github.PullRequestList, preset prNavPreset) int {
	if list == nil {
		return 0
	}
	if preset == prPresetClosed {
		return len(list.Closed)
	}
	n := 0
	for _, pr := range list.Open {
		if prMatchesPreset(pr, preset) {
			n++
		}
	}
	return n
}

func (a *App) prSidebarSectionHeader(icon *ui.SVG, title string, first bool, trailing func()) {
	p := colors()
	topPad := float32(14)
	if first {
		topPad = 4
	}
	ui.Row().Style(s.Width(s.Fill), s.Padding(topPad, 8, 4, 8), s.Gap(5), s.Align(s.Center)).Children(func() {
		if icon != nil {
			symbolIcon(icon, 11, p.Muted)
		}
		ui.Text(title).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
		ui.Box().Style(s.Grow(1))
		if trailing != nil {
			trailing()
		}
	})
}

func (a *App) isPRRowSelected(repo github.RepoRef, number int) bool {
	if a.focus == nil || a.focus.active == "" {
		return false
	}
	tab := a.focus.diffs[a.focus.active]
	if tab == nil || tab.review == nil {
		return false
	}
	v := tab.review
	if !strings.EqualFold(v.repo.Host, repo.Host) || !strings.EqualFold(v.repo.FullName(), repo.FullName()) {
		return false
	}
	if v.stack.overviewMode {
		return false
	}
	if v.review != nil {
		return v.review.Number == number
	}
	return v.numberText == strconv.Itoa(number)
}

func (a *App) isStackPreviewSelected(repo github.RepoRef, stackRoot int) bool {
	if a.focus == nil || a.focus.active == "" || stackRoot <= 0 {
		return false
	}
	tab := a.focus.diffs[a.focus.active]
	if tab == nil || tab.review == nil {
		return false
	}
	v := tab.review
	if !strings.EqualFold(v.repo.Host, repo.Host) || !strings.EqualFold(v.repo.FullName(), repo.FullName()) {
		return false
	}
	return v.stack.overviewMode && len(v.stack.path) > 0 && v.stack.path[0].Number == stackRoot
}

// prNavigatorList renders the inline Pull Requests list in the sidebar,
// grouping Stacked PRs under collapsible disclosure headers above standalone PRs.
func (a *App) prNavigatorList(list *github.PullRequestList) {
	nav := &a.github.nav
	if list == nil {
		return
	}

	if nav.preset == prPresetClosed {
		items := filteredPRListItems(list, nav.preset, nav.filterText)
		if len(items) == 0 {
			a.prSidebarEmptyState()
			return
		}
		for _, pr := range items {
			a.prSidebarRow(list.Repo, pr, nil, false)
		}
		return
	}

	matching := make(map[int]bool, len(list.Open))
	for _, pr := range filteredPRListItems(list, nav.preset, nav.filterText) {
		matching[pr.Number] = true
	}
	if len(matching) == 0 {
		a.prSidebarEmptyState()
		return
	}

	branchNum := 0
	if list.BranchPR != nil && matching[list.BranchPR.Number] {
		branchNum = list.BranchPR.Number
	}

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
		a.prSidebarStackGroup(list, group, matching, branchNum)
	}

	var standalone []github.PullRequestSummary
	for _, pr := range list.Forest.Standalone {
		if !matching[pr.Number] {
			continue
		}
		if branchNum > 0 && pr.Number == branchNum {
			standalone = append([]github.PullRequestSummary{pr}, standalone...)
		} else {
			standalone = append(standalone, pr)
		}
	}

	if len(standalone) > 0 {
		if len(orderedStacks) > 0 {
			a.prSidebarSectionHeader(nil, prText("prNavTitle"), false, func() {
				gitSidebarCount(len(standalone))
			})
		}
		for _, pr := range standalone {
			a.prSidebarRow(list.Repo, pr, nil, branchNum > 0 && pr.Number == branchNum)
		}
	}
}

func (a *App) prSidebarEmptyState() {
	p := colors()
	raw := strings.TrimSpace(a.github.nav.filterText)
	canDirectOpen := strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://") || (strings.HasPrefix(raw, "#") && len(raw) > 1)
	ui.Column().Style(
		s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center),
		s.Padding(40, 14, 24, 14), s.Gap(8),
	).Children(func() {
		symbolIcon(icons.ReviewPR, 24, p.Dim)
		ui.Text(prText("prNavEmpty")).Style(s.FontSize(11.5), s.TextColor(p.Muted), s.TextAlign(s.Center), s.Width(s.Fill))
		if canDirectOpen {
			ui.Button(prText("prNavOpenURLAction")).Style(s.Height(26), s.FontSize(11.5), s.Padding(0, 12), s.Radius(6)).OnClick(func() {
				a.submitPRURLOrNumber(raw)
			})
		}
	})
}

func (a *App) prSidebarStackGroup(list *github.PullRequestList, group github.StackGroup, matching map[int]bool, branchNum int) {
	p := colors()
	nav := &a.github.nav
	primaryPath := group.Paths[0]
	tipPR := primaryPath[len(primaryPath)-1]
	stackTitle := fmt.Sprintf("#%d–#%d", primaryPath[0].Number, tipPR.Number)
	if tipPR.HeadRefName != "" {
		stackTitle = tipPR.HeadRefName
	}

	var visible []github.StackNode
	for _, node := range group.Nodes {
		if matching[node.PR.Number] {
			visible = append(visible, node)
		}
	}
	if len(visible) == 0 {
		return
	}

	collapsed := nav.closedStacks != nil && nav.closedStacks[group.RootNumber]
	selected := a.isStackPreviewSelected(list.Repo, group.RootNumber)

	ui.Column().Key(fmt.Sprintf("pr-nav-stack-%d", group.RootNumber)).Style(s.Width(s.Fill), s.Gap(1)).Children(func() {
		headerRow := ui.Row().Style(
			s.Width(s.Fill), s.Height(28), s.Radius(6), s.Align(s.Center),
		)
		if selected {
			headerRow.Style(s.Background(p.SelectedRow))
		} else {
			headerRow.Style(s.Hover(s.Background(p.Pill)))
		}
		headerRow.Children(func() {
			turn := float32(90)
			if collapsed {
				turn = 0
			}
			toggle := ui.ButtonBase().Key(fmt.Sprintf("toggle-stack-%d", group.RootNumber)).Style(
				s.Width(20), s.Height(28), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true),
			).Label(fmt.Sprintf("Toggle stack #%d", group.RootNumber)).Expanded(!collapsed)
			toggle.Children(func() {
				symbolIcon(icons.Chevron, 8, p.Dim).Style(s.Rotate(turn))
			})
			toggle.OnClick(func() {
				if nav.closedStacks == nil {
					nav.closedStacks = map[int]bool{}
				}
				nav.closedStacks[group.RootNumber] = !collapsed
				a.bumpPRNavList()
			})

			preview := ui.ButtonBase().Key(fmt.Sprintf("preview-stack-%d", group.RootNumber)).Style(
				s.Direction(s.Horizontal), s.Grow(1), s.MinWidth(0), s.Height(28),
				s.Padding(0, 6, 0, 2), s.Gap(6), s.Align(s.Center),
			).Label(prText("prStackPreview")).Tooltip(fmt.Sprintf("%s · %d PRs", stackTitle, len(group.Nodes)))
			preview.Children(func() {
				iconCol := p.Muted
				if selected {
					iconCol = p.Text
				}
				symbolIcon(icons.Worktree, 13, iconCol)
				ui.Text(stackTitle).Style(
					s.FontSize(12), s.FontWeight(500), s.TextColor(p.Text),
					s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				)
				gitSidebarCount(len(group.Nodes))
				symbolIcon(icons.Forward, 9, p.Dim)
			})
			preview.OnClick(func() { a.openStackPreview(list.Repo, primaryPath) })
		})

		if !collapsed {
			ui.Row().Style(s.Width(s.Fill), s.Padding(1, 0, 4, 9)).Children(func() {
				ui.Column().Style(
					s.Grow(1), s.MinWidth(0), s.Padding(0, 0, 0, 7),
					s.BorderWidth(0, 0, 0, 1), s.BorderColor(p.Hairline), s.Gap(1),
				).Children(func() {
					for _, node := range visible {
						node := node
						nodePath := list.Forest.PreferredPathForPR(node.PR.Number)
						if group.IsBranching && node.IsLeaf {
							nodePath = list.Forest.PathToPR(node.PR.Number)
						}
						isBranch := branchNum > 0 && node.PR.Number == branchNum
						if group.IsBranching && node.Depth > 0 {
							indent := float32(min(node.Depth, 2) * 8)
							ui.Row().Style(s.Width(s.Fill), s.Padding(0, 0, 0, indent)).Children(func() {
								a.prSidebarRow(list.Repo, node.PR, nodePath, isBranch)
							})
						} else {
							a.prSidebarRow(list.Repo, node.PR, nodePath, isBranch)
						}
					}
				})
			})
		}
	})
}

func (a *App) prSidebarRow(repo github.RepoRef, pr github.PullRequestSummary, stackPath []github.PullRequestSummary, isCurrentBranch bool) {
	p := colors()
	selected := a.isPRRowSelected(repo, pr.Number)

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

	row := ui.ButtonBase().Key(fmt.Sprintf("pr-nav-row-%d", pr.Number)).Style(
		s.Direction(s.Vertical), s.Width(s.Fill), s.Padding(6, 8), s.Gap(2), s.Radius(6),
	).Label(fmt.Sprintf("#%d %s", pr.Number, pr.Title)).Tooltip(pr.Title)
	if selected {
		row.Style(s.Background(p.SelectedRow))
	} else {
		row.Style(s.Hover(s.Background(p.Pill)))
	}

	titleWeight := 400
	if selected {
		titleWeight = 500
	}

	metaParts := make([]string, 0, 3)
	metaParts = append(metaParts, fmt.Sprintf("#%d", pr.Number))
	if pr.Author != "" {
		metaParts = append(metaParts, pr.Author)
	}
	if rel := prCompactTime(pr.UpdatedAt, time.Now()); rel != "" {
		metaParts = append(metaParts, rel)
	}
	meta := strings.Join(metaParts, " · ")

	row.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			symbolIcon(stateIcon, 13, stateColor)
			ui.Text(pr.Title).Style(
				s.FontSize(12), s.FontWeight(titleWeight), s.TextColor(p.Text),
				s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
			)
		})
		ui.Row().Style(s.Width(s.Fill), s.Padding(0, 0, 0, 19), s.Gap(5), s.Align(s.Center)).Children(func() {
			if isCurrentBranch {
				symbolIcon(icons.Git, 10, s.Palette.Accent)
			}
			ui.Text(meta).Style(
				s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(p.Muted),
				s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
			)
			ui.Row().Style(s.Gap(5), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				if pr.UnresolvedThreads > 0 {
					ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
						symbolIcon(icons.ReviewDiscussion, 10, p.Muted)
						ui.Text(strconv.Itoa(pr.UnresolvedThreads)).Style(s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(p.Muted), s.SingleLine(true))
					})
				}
				a.prSidebarStatusGlyph(pr)
			})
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

func (a *App) prSidebarStatusGlyph(pr github.PullRequestSummary) {
	p := colors()
	switch {
	case pr.IsDraft:
		ui.Text(prText("prNavPresetDraft")).Style(s.FontSize(10.5), s.TextColor(p.Dim), s.SingleLine(true))
	case pr.ReviewDecision == github.ReviewDecisionChangesRequested ||
		pr.CheckState == github.CheckStateFailure || pr.CheckState == github.CheckStateError:
		symbolIcon(icons.XCircle, 11, p.Err)
	case pr.ReviewDecision == github.ReviewDecisionApproved:
		symbolIcon(icons.CheckCircle, 11, a.gitStatusColor('A'))
	case pr.CheckState == github.CheckStatePending || pr.CheckState == github.CheckStateExpected:
		symbolIcon(icons.PendingCircle, 11, prWarningColor())
	case pr.CheckState == github.CheckStateSuccess:
		symbolIcon(icons.CheckCircle, 11, p.Muted)
	}
}

// prNavigatorBottomBar aligns the search field and preset capsule picker with
// See's Files sidebar filterBar and the PR diff file rail.
func (a *App) prNavigatorBottomBar() {
	nav := &a.github.nav
	ui.Row().Style(
		s.NoShrink(true), s.Width(s.Fill),
		s.Padding(6, sidebarInset, 10, sidebarInset), s.Gap(6), s.Align(s.Center),
	).Children(func() {
		sig := a.prNavFilterSignal()
		ui.SearchField(sig).Placeholder(prText("prNavFilterPlaceholder")).OnSubmit(func() {
			raw := strings.TrimSpace(sig.Peek())
			if strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://") || (strings.HasPrefix(raw, "#") && len(raw) > 1) {
				a.submitPRURLOrNumber(raw)
			}
		}).Key("pr-nav-filter").Label(prText("prNavFilterPlaceholder")).OnChange(func() {
			nav.filterText = sig.Peek()
			a.bumpPRNavList()
		}).Style(
			s.Grow(1), s.MinWidth(0), s.Height(28), s.FontSize(12), s.Radius(14),
			s.Background(pillColor), s.BorderWidth(0),
		)
		a.prNavigatorPresetMenu()
	})
}

func (a *App) prNavigatorPresetMenu() {
	p := colors()
	nav := &a.github.nav
	if nav.openPresetMenu == nil {
		nav.openPresetMenu = ui.NewSignal(false)
	}
	presets := []prNavPreset{
		prPresetOpen,
		prPresetReviewRequested,
		prPresetMine,
		prPresetDraft,
		prPresetClosed,
	}
	ui.Dynamic(func() {
		a.prNavListRevision().Get()
		active := a.prNavPresetSignal().Get()
		cur := a.currentPRList()
		title := prPresetTitle(active)
		btn := ui.ButtonBase().Key("pr-nav-preset-menu").Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(4), s.NoShrink(true),
			s.Height(28), s.Padding(0, 9), s.Radius(14), s.MaxWidth(118),
			s.Background(pillColor), s.Hover(s.Background(p.SelectedRow)),
		).Label(title).Tooltip(title)
		btn.Children(func() {
			ui.Text(title).Style(
				s.FontSize(11.5), s.FontWeight(500), s.TextColor(p.Text),
				s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
			)
			symbolIcon(icons.Chevron, 8, p.Muted).Style(s.Rotate(90))
		})
		btn.PopoverMenuButton(func(m *ui.Menu) {
			for _, preset := range presets {
				preset := preset
				item := m.Item(prPresetTitle(preset)).Checked(preset == active).OnClick(func() {
					a.setPRNavPreset(preset)
				})
				if cnt := prPresetCount(cur, preset); cnt > 0 {
					item.Trailing(strconv.Itoa(cnt))
				}
			}
		}, ui.PopoverMenuButtonOptions{Open: nav.openPresetMenu, Panel: popoverMenuPanel()})
	})
}

func prCompactTime(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 14*24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	default:
		return fmt.Sprintf("%dw", int(d.Hours()/(24*7)))
	}
}
