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
			ui.Column().Style(s.Width(s.Fill), s.Padding(4, sidebarInset-2, 16, sidebarInset-2), s.Gap(0)).Children(func() {
				ui.DynamicOn(a.prNavListRevision().Get, func(uint64) {
					a.prNavigatorSourceList(a.currentPRList())
				})
			})
		})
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
			glyphButton(icons.OpenInTab, prText("prNavTitle"), prText("prNavTitle"), a.isPRListTabActive(), false).OnClick(func() {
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

// prNavigatorSourceList renders an airy Apple Mail / NavigationSplitView-style
// macOS source list: 1-line 28pt navigation rows for Filters, Current Branch,
// and Stacks, delegating the rich full-width PR table to the Pull Requests Tab.
func (a *App) prNavigatorSourceList(list *github.PullRequestList) {
	p := colors()
	nav := &a.github.nav
	listTabOpen := a.isPRListTabActive()

	// Section 1: Smart Filter Views (clicking opens/updates the full-width Pull Requests Tab).
	presets := []prNavPreset{
		prPresetOpen,
		prPresetReviewRequested,
		prPresetMine,
		prPresetDraft,
		prPresetClosed,
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		for _, preset := range presets {
			preset := preset
			selected := listTabOpen && nav.preset == preset
			title := prPresetTitle(preset)
			cnt := prPresetCount(list, preset)
			row := ui.ButtonBase().Key("pr-source-preset-"+strconv.Itoa(int(preset))).Style(
				s.Direction(s.Horizontal), s.Width(s.Fill), s.Height(28),
				s.Padding(0, 8), s.Gap(8), s.Radius(6), s.Align(s.Center),
			).Label(title)
			if selected {
				row.Style(s.Background(p.SelectedRow))
			} else {
				row.Style(s.Hover(s.Background(p.Pill)))
			}
			row.Children(func() {
				iconCol := p.Muted
				if selected {
					iconCol = s.Palette.Accent
				}
				symbolIcon(prPresetIcon(preset), 13, iconCol)
				weight := 400
				if selected {
					weight = 500
				}
				ui.Text(title).Style(s.FontSize(12.5), s.FontWeight(weight), s.TextColor(p.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
				if list != nil && cnt > 0 {
					ui.Text(strconv.Itoa(cnt)).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(p.Muted), s.SingleLine(true), s.NoShrink(true))
				}
			})
			row.OnClick(func() {
				a.setPRNavPreset(preset)
				a.openPullRequestsListTab()
			})
		}
	})

	if list == nil {
		return
	}

	// Section 2: Current Branch quick jump.
	if list.BranchPR != nil {
		pr := *list.BranchPR
		selected := a.isPRRowSelected(list.Repo, pr.Number)
		a.prSidebarSectionHeader(nil, prText("prNavCurrentBranch"), false, nil)
		row := ui.ButtonBase().Key("pr-source-branch").Style(
			s.Direction(s.Horizontal), s.Width(s.Fill), s.Height(28),
			s.Padding(0, 8), s.Gap(8), s.Radius(6), s.Align(s.Center),
		).Label(fmt.Sprintf("#%d %s", pr.Number, pr.Title)).Tooltip(pr.Title)
		if selected {
			row.Style(s.Background(p.SelectedRow))
		} else {
			row.Style(s.Hover(s.Background(p.Pill)))
		}
		row.Children(func() {
			symbolIcon(icons.Git, 13, s.Palette.Accent)
			branchLabel := pr.HeadRefName
			if branchLabel == "" {
				branchLabel = pr.Title
			}
			ui.Text(branchLabel).Style(s.FontSize(12), s.FontWeight(400), s.TextColor(p.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
			ui.Textf("#%d", pr.Number).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(p.Muted), s.SingleLine(true), s.NoShrink(true))
		})
		row.OnClick(func() {
			if path := list.Forest.PreferredPathForPR(pr.Number); len(path) >= 2 {
				a.openPullRequestInStack(list.Repo, pr.Number, path)
				return
			}
			a.openPullRequestByRef(list.Repo, pr.Number)
		})
	}

	// Section 3: Stacks (clean 1-line entries opening Combined Stack Preview).
	if len(list.Forest.Stacks) > 0 {
		a.prSidebarSectionHeader(nil, prText("prStackBadge"), false, func() {
			gitSidebarCount(len(list.Forest.Stacks))
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			for _, group := range list.Forest.Stacks {
				group := group
				primaryPath := group.Paths[0]
				tipPR := primaryPath[len(primaryPath)-1]
				stackTitle := fmt.Sprintf("#%d–#%d", primaryPath[0].Number, tipPR.Number)
				if tipPR.HeadRefName != "" {
					stackTitle = tipPR.HeadRefName
				}
				selected := a.isStackPreviewSelected(list.Repo, group.RootNumber)
				row := ui.ButtonBase().Key(fmt.Sprintf("preview-stack-%d", group.RootNumber)).Style(
					s.Direction(s.Horizontal), s.Width(s.Fill), s.Height(28),
					s.Padding(0, 8), s.Gap(8), s.Radius(6), s.Align(s.Center),
				).Label(prText("prStackPreview")).Tooltip(fmt.Sprintf("%s · %d PRs", stackTitle, len(group.Nodes)))
				if selected {
					row.Style(s.Background(p.SelectedRow))
				} else {
					row.Style(s.Hover(s.Background(p.Pill)))
				}
				row.Children(func() {
					iconCol := p.Muted
					if selected {
						iconCol = s.Palette.Accent
					}
					symbolIcon(icons.Worktree, 13, iconCol)
					weight := 400
					if selected {
						weight = 500
					}
					ui.Text(stackTitle).Style(s.FontSize(12), s.FontWeight(weight), s.TextColor(p.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
					ui.Text(strconv.Itoa(len(group.Nodes))).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(p.Muted), s.SingleLine(true), s.NoShrink(true))
					symbolIcon(icons.Forward, 9, p.Dim)
				})
				row.OnClick(func() { a.openStackPreview(list.Repo, primaryPath) })
			}
		})
	}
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
