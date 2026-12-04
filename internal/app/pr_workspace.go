package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"see/internal/prreview"
	"see/internal/reviewstate"
	"see/locales"
)

const prReadingWidth = 1000

var icReviewDiscussion = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round"><path d="M3.5 2.5h9a1 1 0 0 1 1 1v6a1 1 0 0 1-1 1h-5l-4 3v-3h-1v-7a1 1 0 0 1 1-1Z"/></svg>`))

type prReviewPresentation struct {
	fileFilter                                                  string
	navTree                                                     []*pathTreeNode[reviewFile]
	navFilter                                                   string
	navScope                                                    int
	folderClosed                                                map[string]bool
	selected, confirmThread, jumpThread                         string
	expanded                                                    map[string]bool
	limits                                                      map[string]int
	scopeOpen, choosing, submitting, draftsOpen, showNavigation bool
}

func prText(key string) string { return locales.Catalog.Format(i18n.Locale(), key, nil) }
func prCaption(c *ui.Context, text string) {
	ui.Text(c, text).FontSize(11).Bold().TextColor(colors(c).Muted).SingleLine()
}
func (a *App) pullRequestReviewContent(c *ui.Context, g *group, v *pullRequestReview) {
	p := colors(c)
	r := v.review
	ui.Column(c).Grow(1).FillWidth().MinHeight(0).Clip().MinWidth(0).Background(p.Editor).Children(func() {
		if v.msg != "" && !v.busy {
			ui.Text(c, v.msg).Padding(7, 12).FontSize(12).Background(p.InfoBg).FillWidth()
		}
		if v.busy {
			ui.Row(c).FillWidth().Padding(12).Gap(8).Children(func() { ui.Spinner(c); ui.Text(c, prText("prWorking")) })
			return
		}
		if r == nil || v.choosing {
			ui.Row(c).FillWidth().Gap(8).Padding(12).AlignItems(ui.Center).Children(func() {
				ui.TextInput(c, &v.numberText).Width(165).Placeholder(prText("prNumber"))
				ui.Button(c, prText("prOpen")).OnClick(func() { v.choosing = false; a.loadPullRequestReview(v) })
				if r != nil {
					ui.Button(c, locales.Cancel()).OnClick(func() { v.choosing = false; v.numberText = strconv.Itoa(r.Number) })
				}
			})
			if r == nil {
				return
			}
		}
		if v.expanded == nil {
			v.expanded = map[string]bool{}
		}
		if v.limits == nil {
			v.limits = map[string]int{}
		}
		width := g.focusHandle.Bounds(c).W
		compact := width > 0 && width < 680
		rail := min(float32(228), max(float32(176), width*.19))
		inset := float32(24)
		if compact {
			inset = 12
		}
		ui.Row(c).Grow(1).MinHeight(0).Clip().FillWidth().Children(func() {
			if !compact || v.showNavigation {
				a.prNavigation(c, v, rail, compact)
			}
			ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).FillHeight().Clip().Children(func() {
				ui.Column(c).FillWidth().Shrink(0).AlignItems(ui.Center).Padding(inset, inset, 18, inset).Children(func() {
					ui.Column(c).FillWidth().MaxWidth(prReadingWidth).Children(func() { a.prHeading(c, v, compact) })
				})
				ui.Scroll(c.Key("pr-reader")).Grow(1).MinWidth(0).FillWidth().TrackScroll(&v.scroll).Children(func() {
					ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(0, inset, inset, inset).Children(func() {
						ui.Column(c).FillWidth().MaxWidth(prReadingWidth).Gap(18).Children(func() { a.prFiles(c, g, v) })
					})
				})
				if v.submitting {
					a.prSubmitPanel(c, v)
				} else if v.anchor.Line > 0 {
					a.prDraftPanel(c, g, v)
				} else if v.draftsOpen {
					a.prDraftList(c, v)
				}
			})
		})
	})
}
func (a *App) prHeading(c *ui.Context, v *pullRequestReview, compact bool) {
	r := v.review
	p := colors(c)
	ui.Column(c).FillWidth().Gap(7).Children(func() {
		ui.Row(c).FillWidth().Gap(7).AlignItems(ui.Center).Children(func() {
			if compact {
				if glyphButton(c, icSidebar, locales.MsgNavigator(), locales.MsgNavigator(), false, false).Clicked() {
					v.showNavigation = !v.showNavigation
				}
			}
			symbolIcon(c, icReviewPR, 14, c.Theme().Accent)
			ui.Button(c, fmt.Sprintf("%s / #%d ▾", filepath.Base(v.root), r.Number)).Height(25).FontSize(12).Tooltip(prText("prChoose")).OnClick(func() { v.choosing = true; v.numberText = "" })
			ui.Box(c).Grow(1)
			a.prThreadPicker(c, v)
			if len(v.state.Drafts) > 0 {
				ui.Button(c, fmt.Sprintf("%s · %d", prText("prDrafts"), len(v.state.Drafts))).Height(28).FontSize(12).OnClick(func() { v.draftsOpen = !v.draftsOpen; v.submitting = false; v.anchor = prreview.Draft{} })
			}
			if glyphButton(c, icRefresh, locales.MsgRefresh(), locales.MsgRefresh(), false, false).Clicked() {
				v.numberText = strconv.Itoa(r.Number)
				a.loadPullRequestReview(v)
			}
			ui.PrimaryButton(c, prText("prFinish")).Height(28).FontSize(12).Padding(0, 12).Disabled(r.State != "OPEN" || v.note != "").OnClick(func() { v.submitting = true; v.event = "COMMENT" })
		})
		ui.Text(c, r.Title).FontSize(22).FontWeight(600).FillWidth()
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(7).Children(func() {
			a.personAvatar(c, r.Author, "", 16)
			ui.Text(c, r.Author).FontSize(12)
			ui.Box(c).Size(1, 12).Background(p.Separator)
			a.prScopePicker(c, v)
			ui.Box(c).Size(1, 12).Background(p.Separator)
			ui.Text(c, r.HeadRefName+" → "+r.BaseRefName).Font("monospace").FontSize(12).TextColor(p.Muted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		})
	})
}
func (a *App) prNavigation(c *ui.Context, v *pullRequestReview, width float32, compact bool) {
	p := colors(c)
	files := v.scopes[v.scope]
	query := strings.ToLower(strings.TrimSpace(v.fileFilter))
	if v.navTree == nil || v.navFilter != query || v.navScope != v.scope {
		filtered := make([]reviewFile, 0, len(files))
		for _, f := range files {
			if strings.Contains(strings.ToLower(f.path), query) {
				filtered = append(filtered, f)
			}
		}
		v.navTree = buildPathTree(filtered, func(f reviewFile) string { return f.path })
		v.navScope = v.scope
		v.navFilter = query
	}
	if v.folderClosed == nil {
		v.folderClosed = map[string]bool{}
	}
	var adds, dels int
	for _, f := range files {
		adds += f.adds
		dels += f.dels
	}
	ui.Column(c).Width(width).Shrink(0).FillHeight().Background(p.Sidebar).BorderWidth(0, 1, 0, 0).BorderColor(p.Hairline).Padding(8, 6).Children(func() {
		ui.Row(c).FillWidth().Height(27).Padding(0, 8).Gap(6).AlignItems(ui.Center).Children(func() {
			gitSidebarMainLabel(c, prText("prChangedFiles"))
			ui.Box(c).Grow(1)
			ui.Text(c, fmt.Sprintf("+%d", adds)).FontSize(11).FontFeatures("tnum").TextColor(a.gitStatusColor('A'))
			ui.Text(c, fmt.Sprintf("−%d", dels)).FontSize(11).FontFeatures("tnum").TextColor(a.gitStatusColor('D'))
		})
		ui.Scroll(c.Key("pr-files")).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				var draw func([]*pathTreeNode[reviewFile], int)
				draw = func(nodes []*pathTreeNode[reviewFile], depth int) {
					for _, node := range nodes {
						name := node.name
						for !node.leaf && len(node.children) == 1 && !node.children[0].leaf {
							node = node.children[0]
							name += "/" + node.name
						}
						item := node
						isDir := !item.leaf
						open := query != "" || !v.folderClosed[item.path]
						selected := v.selected
						if selected == "" && len(files) > 0 {
							selected = files[0].path
						}
						row := ui.ButtonBase(c.Key(item.path)).Row().FillWidth().Height(gitSidebarRowHeight).Gap(5).AlignItems(ui.Center).Justify(ui.Start).Padding(0, 8, 0, treeInset(7, min(depth, 6))).Radius(5).Label(item.path).Tooltip(item.path)
						if !isDir && selected == item.path {
							row.Background(p.SelectedRow)
						} else if row.Hovered() {
							row.Background(p.Pill)
						}
						row.Children(func() {
							if isDir {
								treeChevron(c, open)
							} else {
								treeArrowSpace(c)
							}
							treeLabel(c, treeLabelOptions{Name: name, Dir: isDir, Open: open, IconSize: 14, FontSize: 12})
							if !isDir {
								ui.Box(c).Grow(1)
								f := item.item
								if v.state.Viewed[v.viewKey(f.path)] == f.fingerprint {
									symbolIcon(c, icCheck, 11, p.Muted)
								}
								status := byte('M')
								switch {
								case f.OldName == "":
									status = 'A'
								case f.NewName == "":
									status = 'D'
								case f.NewName != f.OldName:
									status = 'R'
								}
								ui.Text(c, string(status)).FontSize(11).FontWeight(600).TextColor(a.gitStatusColor(status))
							}
						})
						row.OnClick(func() {
							if isDir {
								if query == "" {
									v.folderClosed[item.path] = open
								}
								return
							}
							v.selected = item.path
							v.jump = item.path
							a.recordWakaTime(a.reviewActivityPath(v, item.path), true, false)
							if compact {
								v.showNavigation = false
							}
						})
						if isDir && open {
							draw(item.children, depth+1)
						}
					}
				}
				draw(v.navTree, 0)
				if len(v.navTree) == 0 && query != "" {
					ui.Text(c, locales.MsgNoMatches()).FontSize(12).TextColor(p.Muted).Padding(8)
				}
			})
		})
		ui.SearchField(c.Key("filter-review-files"), &v.fileFilter).Label(locales.CommandFilterFiles()).Placeholder(locales.CommandFilterFiles()).FillWidth().Height(25).FontSize(12).Radius(6)
	})
}
func (a *App) prScopePicker(c *ui.Context, v *pullRequestReview) {
	r := v.review
	p := colors(c)
	keys := []string{"prFull", "prSince"}
	picker := ui.ButtonBase(c.Key("scope-picker")).Row().Label(prText("prScope")).Tooltip(prText("prScope")).Justify(ui.Start).AlignItems(ui.Center).Padding(0, 8).Gap(5).Height(24).Radius(4)
	if picker.Hovered() {
		picker.Background(p.Pill)
	}
	picker.Children(func() {
		ui.Text(c, prText(keys[v.scope])).FontSize(12).TextColor(p.Muted)
		symbolIcon(c, icChevron, 8, p.Muted).Rotate(90)
	})
	picker.PopoverMenuButton(func(m *ui.Menu) {
		for i, k := range keys {
			if m.Item(prText(k)).Disabled(i == 1 && (r.PreviousSHA == "" || r.IntervalError != "")).Chosen() && i != v.scope {
				v.scope = i
				v.scroll = ui.ScrollState{}
				v.anchor = prreview.Draft{}
				v.note = ""
				v.selected = ""
				v.showNavigation = false
			}
		}
	}, ui.PopoverMenuButtonOptions{Open: &v.scopeOpen, Panel: popoverMenuPanel})
}
func (a *App) prThreadPicker(c *ui.Context, v *pullRequestReview) {
	unresolved := slices.DeleteFunc(slices.Clone(v.review.Threads), func(t prreview.Thread) bool { return t.IsResolved })
	if len(unresolved) == 0 {
		return
	}
	title := prText("prUnresolved")
	b := ui.ButtonBase(c.Key("pr-discussions")).Row().Height(24).AlignItems(ui.Center).Gap(4).Radius(4).Padding(0, 5).Label(title).Tooltip(title)
	if b.Hovered() {
		b.Background(colors(c).Pill)
	}
	b.Children(func() {
		symbolIcon(c, icReviewDiscussion, 14, colors(c).Muted)
		ui.Text(c, strconv.Itoa(len(unresolved))).FontSize(12).TextColor(colors(c).Muted)
	})
	b.PopoverMenuButton(func(m *ui.Menu) {
		for _, t := range unresolved {
			label := fmt.Sprintf("%s:%d", t.Path, max(t.OriginalLine, t.Line))
			if len(t.Comments) > 0 {
				body := []rune(strings.Join(strings.Fields(t.Comments[0].Body), " "))
				if len(body) > 48 {
					body = append(body[:48], '…')
				}
				label += "  ·  " + string(body)
			}
			if m.Item(label).Chosen() {
				v.jumpThread = t.ID
				v.expanded[t.ID] = true
			}
		}
	}, ui.PopoverMenuButtonOptions{Panel: popoverMenuPanel})
}
func (a *App) prDraftPanel(c *ui.Context, g *group, v *pullRequestReview) {
	d := v.anchor
	allowed := v.scope == 0 || d.Side == "RIGHT" && v.inFullPatch(d)
	ui.Column(c).Gap(5).FillWidth().Padding(8, 12).Background(colors(c).Sidebar).Children(func() {
		ui.Row(c).Gap(7).FillWidth().AlignItems(ui.Center).Children(func() {
			prCaption(c, fmt.Sprintf("%s:%d · %s", d.Path, d.Line, d.Side))
			ui.Box(c).Grow(1)
			if d.Side == "RIGHT" {
				ui.Button(c, prText("prSource")).OnClick(func() { a.inspectPRCallers(g, v, d.Path, d.Line) })
			}
			ui.Button(c, locales.Cancel()).OnClick(func() { v.anchor = prreview.Draft{}; v.note = "" })
		})
		if !allowed {
			ui.Text(c, prText("prNoAnchor")).FontSize(12)
			return
		}
		ui.Row(c).Gap(6).FillWidth().Children(func() {
			ui.TextInput(c, &v.note).Grow(1).Placeholder(prText("prDraftHint"))
			ui.Button(c, prText("prSaveDraft")).Disabled(strings.TrimSpace(v.note) == "").OnClick(func() {
				v.state.Drafts = append(v.state.Drafts, reviewstate.Draft{ID: strconv.FormatInt(time.Now().UnixNano(), 36), HeadSHA: v.review.HeadSHA, Path: d.Path, Line: d.Line, Side: d.Side, Body: v.note})
				v.save()
				v.anchor = prreview.Draft{}
				v.note = ""
			})
		})
	})
}
func (v *pullRequestReview) inFullPatch(d prreview.Draft) bool {
	for _, f := range v.scopes[0] {
		if f.path == d.Path {
			for _, h := range f.Hunks {
				if d.Line >= h.NewStart && d.Line < h.NewStart+h.NewLines {
					return true
				}
			}
		}
	}
	return false
}
func (a *App) prDraftList(c *ui.Context, v *pullRequestReview) {
	ui.Scroll(c).FillWidth().Height(110).Background(colors(c).Sidebar).Children(func() {
		ui.Column(c).FillWidth().Gap(4).Padding(8, 12).Children(func() {
			prCaption(c, prText("prDrafts"))
			if len(v.state.Drafts) == 0 {
				ui.Text(c, prText("prDraftHint")).FontSize(12)
			}
			for i, d := range v.state.Drafts {
				ui.Row(c.Key(d.ID)).Gap(6).FillWidth().Children(func() {
					label := fmt.Sprintf("%s:%d · %s", d.Path, d.Line, d.Body)
					if d.HeadSHA != v.review.HeadSHA {
						label = prText("prStale") + " · " + label
					}
					ui.Text(c, label).Grow(1).FontSize(12)
					ui.Button(c, prText("prRemove")).OnClick(func() { v.state.Drafts = append(v.state.Drafts[:i], v.state.Drafts[i+1:]...); v.save() })
				})
			}
		})
	})
}
func (a *App) prSubmitPanel(c *ui.Context, v *pullRequestReview) {
	ui.Column(c).FillWidth().Background(colors(c).Sidebar).Padding(10, 14).Gap(7).Children(func() {
		prCaption(c, fmt.Sprintf("%s #%d · %s: %d", prText("prSendTo"), v.review.Number, prText("prDrafts"), len(v.state.Drafts)))
		choice := 0
		events := []string{"COMMENT", "APPROVE", "REQUEST_CHANGES"}
		for i, e := range events {
			if e == v.event {
				choice = i
			}
		}
		if ui.Segmented(c, &choice, prText("prComment"), prText("prApprove"), prText("prRequest")).Changed() {
			v.event = events[choice]
		}
		ui.TextArea(c, &v.body).FillWidth().Height(58).Placeholder(prText("prSummary"))
		ui.Row(c).FillWidth().Justify(ui.End).Gap(6).Children(func() {
			ui.Button(c, locales.Cancel()).OnClick(func() { v.submitting = false; v.event = "" })
			ui.Button(c, prText("prPublish")).OnClick(func() {
				a.submitPullRequestReview(v)
				if v.busy {
					v.submitting = false
				}
			})
		})
	})
}
