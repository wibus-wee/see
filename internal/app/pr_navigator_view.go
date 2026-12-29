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
					ui.PrimaryButton(prText("prNavTrustAction")).Style(s.Height(26), s.FontSize(12), s.Padding(0, 14), s.Radius(6)).OnClick(func() {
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
			a.prNavigatorErrorState(nav.err)
			return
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
						ui.Button(prText("prNavOpenURLAction")).Style(s.Height(26), s.FontSize(12), s.Padding(0, 12), s.Radius(6)).OnClick(func() {
							nav.showURLInput = true
							a.bumpPRNav()
						})
					}
				},
			)
			return
		}

		list := a.currentPRList()

		if nav.err != nil {
			a.prNavigatorInlineNotice(icons.Warning, prWarningColor(), p.WarnBg, nav.err.Error())
		} else if nav.rateLimitedMsg != "" {
			a.prNavigatorInlineNotice(icons.Warning, prWarningColor(), p.WarnBg, prText("prNavRateLimited"))
		}

		if list == nil && nav.loading {
			a.prNavigatorLoading()
			return
		}

		ui.ScrollView().Key("pr-nav-scroll").Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).TrackScroll(nav.scroll).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(2, sidebarInset-2, 12, sidebarInset-2), s.Gap(0)).Children(func() {
				ui.DynamicOn(a.prNavListRevision().Get, func(uint64) {
					curList := a.currentPRList()
					a.prNavigatorListBody(curList)
					if curList != nil && ((nav.preset != prPresetClosed && curList.HasNextOpen) || (nav.preset == prPresetClosed && curList.HasNextClosed)) {
						ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(10, 0, 4, 0)).Children(func() {
							ui.Button(prText("prNavLoadMore")).Style(s.Height(24), s.FontSize(11), s.Padding(0, 10), s.Radius(6)).Disabled(nav.loadingMore).OnClick(func() {
								a.loadMorePullRequests()
							})
						})
					}
				})
			})
		})

		a.prNavigatorFilterControls(list)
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

// prNavigatorUnavailable renders an Apple HIG ContentUnavailableView centered
// in the sidebar rather than a top-left colored box.
func (a *App) prNavigatorUnavailable(icon *ui.SVG, title, detail string, actions func()) {
	p := colors()
	ui.Column().Style(
		s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center),
		s.Padding(24, 18), s.Gap(8),
	).Children(func() {
		symbolIcon(icon, 28, p.Dim)
		if title != "" {
			ui.Text(title).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(p.Text), s.TextAlign(s.Center))
		}
		if detail != "" {
			ui.Text(detail).Style(s.FontSize(11), s.TextColor(p.Muted), s.TextAlign(s.Center), s.Width(s.Fill), s.MaxWidth(216))
		}
		if actions != nil {
			ui.Column().Style(s.Align(s.Center), s.Padding(6, 0, 0, 0), s.Gap(8), s.Width(s.Fill)).Children(actions)
		}
	})
}

func (a *App) prNavigatorLoading() {
	p := colors()
	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(24)).Children(func() {
		ui.Spinner()
		ui.Text(prText("prWorking")).Style(s.FontSize(11), s.TextColor(p.Muted))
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

func (a *App) prNavigatorErrorState(err error) {
	p := colors()
	c := ui.Current()
	var authErr *github.NotAuthenticatedError
	switch {
	case errors.Is(err, github.ErrGHNotFound):
		a.prNavigatorUnavailable(icons.Warning, prText("prNavTitle"), prText("prNavGHMissing"), func() {
			ui.Button(prText("prNavRecheck")).Style(s.Height(26), s.FontSize(12), s.Padding(0, 12), s.Radius(6)).OnClick(func() {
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
			ui.Row().Style(
				s.Width(s.Fill), s.MaxWidth(224), s.Padding(6, 8), s.Radius(7),
				s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Hairline),
				s.Align(s.Center), s.Gap(4),
			).Children(func() {
				ui.Text(cmd).Style(s.Font("monospace"), s.FontSize(10), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0))
			})
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Button(prText("prNavCopyCommand")).Style(s.Height(26), s.FontSize(11), s.Padding(0, 10), s.Radius(6)).OnClick(func() {
					c.Clipboard().SetText(cmd)
				})
				ui.PrimaryButton(prText("prNavRecheck")).Style(s.Height(26), s.FontSize(11), s.Padding(0, 10), s.Radius(6)).OnClick(func() {
					if a.github.client != nil {
						a.github.client.TokenProvider().Invalidate(authErr.Host)
					}
					a.refreshPullRequestsIfStale(true)
				})
			})
		})
	default:
		a.prNavigatorUnavailable(icons.Warning, prText("prNavTitle"), err.Error(), func() {
			ui.Button(prText("prNavRecheck")).Style(s.Height(26), s.FontSize(12), s.Padding(0, 12), s.Radius(6)).OnClick(func() {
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
			}).Style(s.Grow(1), s.Height(25), s.FontSize(11), s.Radius(6))
			ui.Button(prText("prNavOpenURLAction")).Style(s.Height(25), s.FontSize(11), s.Padding(0, 8), s.Radius(6)).OnClick(func() {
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

func prPresetShortTitle(preset prNavPreset) string {
	if preset == prPresetReviewRequested {
		return "Review"
	}
	return prPresetTitle(preset)
}

// prNavigatorFilterControls sits at the bottom of the sidebar — matching
// Xcode's and See's Project Navigator filter bar — combining the capsule search
// field and the preset Pop-Up button on one compact row with zero orphan rows.
func (a *App) prNavigatorFilterControls(list *github.PullRequestList) {
	p := colors()
	nav := &a.github.nav

	ui.Row().Style(s.NoShrink(true), s.Width(s.Fill), s.Padding(6, sidebarInset, 10, sidebarInset), s.Gap(6), s.Align(s.Center)).Children(func() {
		sig := a.prNavFilterSignal()
		ui.SearchField(sig).Key("pr-nav-filter").OnChange(func() {
			nav.filterText = sig.Peek()
			a.bumpPRNavList()
		}).Placeholder(prText("prNavFilterPlaceholder")).Label(prText("prNavFilterPlaceholder")).Style(
			s.Grow(1), s.MinWidth(0), s.Height(28), s.Radius(14), s.FontSize(12),
			s.Background(pillColor), s.BorderWidth(0),
		)

		ui.DynamicOn(a.prNavListRevision().Get, func(uint64) {
			raw := strings.TrimSpace(nav.filterText)
			if strings.HasPrefix(raw, "https://") || (strings.HasPrefix(raw, "#") && len(raw) > 1) {
				ui.Button(prText("prNavOpenURLAction")).Style(s.Height(26), s.FontSize(11), s.Padding(0, 8), s.Radius(13), s.NoShrink(true)).OnClick(func() {
					a.submitPRURLOrNumber(raw)
				})
			}
		})

		if nav.openPresetMenu == nil {
			nav.openPresetMenu = ui.NewSignal(false)
		}
		fullTitle := prPresetTitle(nav.preset)
		shortTitle := prPresetShortTitle(nav.preset)
		picker := ui.ButtonBase().Key("pr-preset-picker").Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(4), s.NoShrink(true),
			s.Height(28), s.Padding(0, 10), s.Radius(14),
			s.Background(pillColor), s.Hover(s.Background(p.SelectedRow)),
		).Label(fullTitle).Tooltip(fullTitle)
		picker.Children(func() {
			ui.Text(shortTitle).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(p.Text), s.SingleLine(true))
			symbolIcon(icons.Chevron, 8, p.Muted).Style(s.Rotate(90))
		})
		presets := []prNavPreset{
			prPresetOpen,
			prPresetReviewRequested,
			prPresetMine,
			prPresetDraft,
			prPresetClosed,
		}
		picker.PopoverMenuButton(func(m *ui.Menu) {
			for _, preset := range presets {
				preset := preset
				item := m.Item(prPresetTitle(preset)).Checked(nav.preset == preset)
				if list != nil && (preset != prPresetClosed || len(list.Closed) > 0) {
					if cnt := prPresetCount(list, preset); cnt > 0 {
						item.Trailing(strconv.Itoa(cnt))
					}
				}
				item.OnClick(func() { a.setPRNavPreset(preset) })
			}
		}, ui.PopoverMenuButtonOptions{Open: nav.openPresetMenu, Panel: popoverMenuPanel()})
	})
}

func (a *App) prSidebarSectionHeader(icon *ui.SVG, title string, first bool, trailing func()) {
	p := colors()
	topPad := float32(12)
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
	return !v.stack.overviewMode && v.review != nil && v.review.Number == number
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

func (a *App) prNavigatorListBody(list *github.PullRequestList) {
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
		a.prSidebarSectionHeader(nil, prText("prNavPresetClosed"), true, nil)
		for _, pr := range items {
			a.prNavigatorRow(list.Repo, pr, prRowOpts{})
		}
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

	// Identify if the current branch PR belongs to a visible stack so we hoist
	// that stack to the top instead of duplicating the row in two sections.
	branchInStack := false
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
			branchInStack = true
			orderedStacks = append([]github.StackGroup{group}, orderedStacks...)
		} else {
			orderedStacks = append(orderedStacks, group)
		}
	}

	firstSection := true
	if branchNum > 0 && !branchInStack {
		a.prSidebarSectionHeader(icons.Git, prText("prNavCurrentBranch"), firstSection, nil)
		firstSection = false
		a.prNavigatorRow(list.Repo, *list.BranchPR, prRowOpts{isCurrentBranch: true})
	}

	for _, group := range orderedStacks {
		group := group
		a.prNavigatorStackSection(list, group, matching, branchNum, firstSection)
		firstSection = false
	}

	var standalone []github.PullRequestSummary
	for _, pr := range list.Forest.Standalone {
		if !matching[pr.Number] {
			continue
		}
		if branchNum > 0 && !branchInStack && pr.Number == branchNum {
			continue
		}
		standalone = append(standalone, pr)
	}
	if len(standalone) > 0 {
		a.prSidebarSectionHeader(nil, prText("prNavTitle"), firstSection, func() {
			gitSidebarCount(len(standalone))
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			for _, pr := range standalone {
				a.prNavigatorRow(list.Repo, pr, prRowOpts{})
			}
		})
	}
}

func (a *App) prNavigatorStackSection(list *github.PullRequestList, group github.StackGroup, matching map[int]bool, branchNum int, first bool) {
	p := colors()
	nav := &a.github.nav
	primaryPath := group.Paths[0]
	var visible []github.StackNode
	for _, node := range group.Nodes {
		if matching[node.PR.Number] {
			visible = append(visible, node)
		}
	}
	if len(visible) == 0 {
		return
	}

	closed := nav.closedStacks[group.RootNumber]
	open := !closed
	stackSelected := a.isStackPreviewSelected(list.Repo, group.RootNumber)
	tipPR := primaryPath[len(primaryPath)-1]
	stackTitle := fmt.Sprintf("#%d–#%d", primaryPath[0].Number, tipPR.Number)
	if tipPR.HeadRefName != "" {
		stackTitle = tipPR.HeadRefName
	}

	topPad := float32(8)
	if first {
		topPad = 2
	}

	ui.Column().Key(fmt.Sprintf("pr-stack-group-%d", group.RootNumber)).Style(s.Width(s.Fill), s.Padding(topPad, 0, 2, 0), s.Gap(2)).Children(func() {
		// Native macOS DisclosureGroup parent row: clicking the chevron toggles
		// collapse; clicking the row itself opens Combined Stack Preview.
		headStyle := s.Of(
			s.Direction(s.Horizontal), s.Width(s.Fill), s.Height(28),
			s.Padding(0, 8, 0, 4), s.Gap(5), s.Radius(6), s.Align(s.Center),
		)
		if stackSelected {
			headStyle = s.Of(headStyle, s.Background(p.SelectedRow))
		} else {
			headStyle = s.Of(headStyle, s.Hover(s.Background(p.Pill)))
		}
		ui.Row().Style(headStyle).Children(func() {
			chev := ui.ButtonBase().Key(fmt.Sprintf("toggle-stack-%d", group.RootNumber)).Style(
				s.Width(18), s.Height(22), s.Align(s.Center), s.Justify(s.Center), s.Radius(4), s.NoShrink(true),
				s.Hover(s.Background(p.Pill)),
			).Label(prText("prStackBadge")).OnClick(func() {
				if nav.closedStacks == nil {
					nav.closedStacks = map[int]bool{}
				}
				nav.closedStacks[group.RootNumber] = !closed
				a.bumpPRNavList()
			})
			chev.Children(func() { treeChevron(open) })

			trigger := ui.ButtonBase().Key(fmt.Sprintf("preview-stack-%d", group.RootNumber)).Style(
				s.Direction(s.Horizontal), s.Grow(1), s.MinWidth(0), s.Height(28),
				s.Gap(6), s.Align(s.Center),
			).Label(prText("prStackPreview")).Tooltip(fmt.Sprintf("%s (%d PRs)", prText("prStackPreview"), len(group.Nodes)))
			trigger.Children(func() {
				iconCol := p.Muted
				if stackSelected {
					iconCol = s.Palette.Accent
				}
				symbolIcon(icons.Worktree, 13, iconCol)
				ui.Text(stackTitle).Style(
					s.FontSize(12), s.FontWeight(500), s.TextColor(p.Text),
					s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				)
				gitSidebarCount(len(group.Nodes))
				symbolIcon(icons.Forward, 9, p.Dim)
			})
			trigger.OnClick(func() { a.openStackPreview(list.Repo, primaryPath) })
		})

		if open {
			// Indented child PR rows with a whisper-quiet macOS 1px vertical
			// tree guide aligned under the disclosure chevron.
			guideColor := p.Hairline
			ui.Row().Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
				ui.Box().Style(s.Width(16), s.NoShrink(true)).Draw(func(pt *ui.Painter, r ui.Rect) {
					x := r.X + 12.5
					pt.Line(x, r.Y+2, x, r.Y+r.H-4, 1, guideColor)
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					for _, node := range visible {
						node := node
						nodePath := list.Forest.PreferredPathForPR(node.PR.Number)
						if group.IsBranching && node.IsLeaf {
							nodePath = list.Forest.PathToPR(node.PR.Number)
						}
						a.prNavigatorRow(list.Repo, node.PR, prRowOpts{
							inStack:         true,
							stackPath:       nodePath,
							isCurrentBranch: branchNum > 0 && node.PR.Number == branchNum,
						})
					}
				})
			})
		}
	})
}

type prRowOpts struct {
	inStack         bool
	stackPath       []github.PullRequestSummary
	isCurrentBranch bool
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

func (a *App) prNavigatorRow(repo github.RepoRef, pr github.PullRequestSummary, opts prRowOpts) {
	p := colors()
	selected := a.isPRRowSelected(repo, pr.Number)

	leftPad := float32(8)
	if opts.inStack {
		leftPad = 6
	}
	row := ui.ButtonBase().Key(fmt.Sprintf("pr-row-%d", pr.Number)).Style(
		s.Direction(s.Horizontal), s.Width(s.Fill), s.Height(40),
		s.Padding(0, 8, 0, leftPad), s.Gap(7), s.Radius(6), s.Align(s.Center),
	).Label(fmt.Sprintf("#%d %s", pr.Number, pr.Title)).Tooltip(fmt.Sprintf("#%d · %s → %s", pr.Number, pr.HeadRefName, pr.BaseRefName))

	if selected {
		row.Style(s.Background(p.SelectedRow))
	} else {
		row.Style(s.Hover(s.Background(p.Pill)))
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

	row.Children(func() {
		ui.Column().Style(s.Width(14), s.Height(40), s.Padding(7, 0, 0, 0), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			symbolIcon(stateIcon, 13, stateColor)
		})

		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2), s.Justify(s.Center)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Align(s.Center)).Children(func() {
				titleWeight := 400
				if opts.isCurrentBranch || selected {
					titleWeight = 500
				}
				ui.Text(pr.Title).Style(
					s.FontSize(12), s.FontWeight(titleWeight), s.TextColor(p.Text),
					s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				)
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
				if opts.isCurrentBranch {
					symbolIcon(icons.Git, 10, s.Palette.Accent)
				}
				metaParts := make([]string, 0, 3)
				metaParts = append(metaParts, fmt.Sprintf("#%d", pr.Number))
				if pr.Author != "" {
					metaParts = append(metaParts, pr.Author)
				}
				if rel := prCompactTime(pr.UpdatedAt, time.Now()); rel != "" {
					metaParts = append(metaParts, rel)
				}
				ui.Text(strings.Join(metaParts, " · ")).Style(
					s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(p.Muted),
					s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
				ui.Box().Style(s.Grow(1))
				a.prRowTrailingStatus(pr)
			})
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

// prRowTrailingStatus shows at most two calm native SF Symbol status signals:
// one review/CI indicator and an optional unresolved-thread count.
func (a *App) prRowTrailingStatus(pr github.PullRequestSummary) {
	p := colors()
	ui.Row().Style(s.Gap(5), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		switch {
		case pr.IsDraft:
			ui.Text(prText("prNavPresetDraft")).Style(s.FontSize(10), s.TextColor(p.Dim), s.SingleLine(true))
		case pr.ReviewDecision == github.ReviewDecisionChangesRequested ||
			pr.CheckState == github.CheckStateFailure || pr.CheckState == github.CheckStateError:
			symbolIcon(icons.XCircle, 11, p.Err)
		case pr.ReviewDecision == github.ReviewDecisionApproved:
			symbolIcon(icons.CheckCircle, 11, a.gitStatusColor('A'))
		case pr.CheckState == github.CheckStatePending || pr.CheckState == github.CheckStateExpected:
			symbolIcon(icons.PendingCircle, 11, prWarningColor())
		case pr.CheckState == github.CheckStateSuccess:
			symbolIcon(icons.CheckCircle, 11, a.gitStatusColor('A'))
		}
		if pr.UnresolvedThreads > 0 {
			ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
				symbolIcon(icons.ReviewDiscussion, 10, p.Muted)
				ui.Text(strconv.Itoa(pr.UnresolvedThreads)).Style(s.FontSize(10), s.FontFeatures("tnum"), s.TextColor(p.Muted), s.SingleLine(true))
			})
		}
	})
}
