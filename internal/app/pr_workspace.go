package app

import (
	"fmt"
	"path/filepath"
	"sort"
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
			ui.Text(c, r.HeadRefName+" → "+r.BaseRefName).Font("monospace").FontSize(12).TextColor(p.Muted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		})
	})
}
func (a *App) prNavigation(c *ui.Context, v *pullRequestReview, width float32, compact bool) {
	p := colors(c)
	r := v.review
	files := v.scopes[v.scope]
	ui.Column(c).Width(width).Shrink(0).FillHeight().Background(p.Sidebar).BorderWidth(0, 1, 0, 0).BorderColor(p.Hairline).Children(func() {
		ui.Scroll(c.Key("pr-files")).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(22, 12).Children(func() {
				done := 0
				for _, f := range files {
					if v.state.Viewed[v.viewKey(f.path)] == f.fingerprint {
						done++
					}
				}
				prRailHeading(c, prText("prChangedFiles"), fmt.Sprintf("✓ %d / %d", done, len(files)))
				keys := []string{"prFull", "prSince"}
				picker := ui.ButtonBase(c.Key("scope-picker")).Row().Label(prText("prScope")).Tooltip(prText("prScope")).Justify(ui.Start).AlignItems(ui.Center).Padding(0, 8).Gap(5).FillWidth().Height(26).Radius(4)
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
							if compact {
								v.showNavigation = false
							}
						}
					}
				}, ui.PopoverMenuButtonOptions{Open: &v.scopeOpen, Panel: popoverMenuPanel})
				ui.Box(c).Height(8)
				threads := map[string][]prreview.Thread{}
				for _, t := range r.Threads {
					if !t.IsResolved {
						threads[t.Path] = append(threads[t.Path], t)
					}
				}
				drawThread := func(t prreview.Thread, indent float32, label string) {
					row := prRailRow(c.Key(t.ID), fmt.Sprintf("%s:%d", t.Path, max(t.Line, t.OriginalLine)), false).Padding(0, 4, 0, indent).Height(22)
					row.Children(func() {
						symbolIcon(c, icReviewDiscussion, 12, p.Muted)
						ui.Text(c, label).FontSize(11).FontFeatures("tnum").TextColor(p.Muted).SingleLine().MaxWidth(90).Shrink(0).Ellipsis("…")
						if len(t.Comments) > 0 {
							body := strings.Join(strings.Fields(t.Comments[0].Body), " ")
							row.Tooltip(body)
							ui.Text(c, body).FontSize(11).TextColor(p.Muted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
						}
					})
					row.OnClick(func() {
						v.jumpThread = t.ID
						v.expanded[t.ID] = true
						if compact {
							v.showNavigation = false
						}
					})
				}
				ordered := append([]reviewFile(nil), files...)
				sort.SliceStable(ordered, func(i, j int) bool {
					return strings.ReplaceAll(ordered[i].path, "/", "\x00") < strings.ReplaceAll(ordered[j].path, "/", "\x00")
				})
				shown := map[string]bool{}
				for _, f := range ordered {
					parts := strings.Split(f.path, "/")
					for i, part := range parts[:len(parts)-1] {
						dir := strings.Join(parts[:i+1], "/")
						if shown[dir] {
							continue
						}
						shown[dir] = true
						ui.Row(c).Height(24).AlignItems(ui.Center).Padding(0, 4, 0, float32(6+10*min(i, 6))).Gap(5).Children(func() {
							symbolIcon(c, icFolder, 13, p.Muted)
							ui.Text(c, part).FontSize(12).SingleLine().Ellipsis("…").Tooltip(dir)
						})
					}
					indent := float32(6 + 10*min(len(parts)-1, 7))
					row := prRailRow(c.Key(f.path), f.path, f.path == v.selected).Tooltip(f.path).Padding(0, 4, 0, indent)
					row.Children(func() {
						fileIcon(c, filepath.Base(f.path), 14)
						ui.Text(c, filepath.Base(f.path)).FontSize(13).MinWidth(0).Grow(1).Shrink(1).SingleLine().Ellipsis("…").TruncateMiddle()
						if v.state.Viewed[v.viewKey(f.path)] == f.fingerprint {
							ui.Text(c, "✓").FontSize(12)
						}
					})
					row.OnClick(func() {
						v.selected = f.path
						v.jump = f.path
						if compact {
							v.showNavigation = false
						}
					})
					for _, t := range threads[f.path] {
						drawThread(t, indent+13, fmt.Sprintf("L%d", max(t.Line, t.OriginalLine)))
					}
					delete(threads, f.path)
				}
				for _, t := range r.Threads {
					if !t.IsResolved && len(threads[t.Path]) > 0 {
						drawThread(t, 8, fmt.Sprintf("%s:%d", t.Path, max(t.Line, t.OriginalLine)))
					}
				}
			})
		})
	})
}
func prRailHeading(c *ui.Context, title, count string) {
	ui.Row(c).Height(25).FillWidth().AlignItems(ui.Center).Padding(0, 8).Children(func() {
		ui.Text(c, title).FontSize(14).FontWeight(600).Grow(1).SingleLine()
		if count != "" {
			ui.Text(c, count).FontSize(11).FontFeatures("tnum").TextColor(colors(c).Muted)
		}
	})
}
func prRailRow(c *ui.Context, label string, selected bool) ui.Element {
	r := ui.ButtonBase(c).Row().FillWidth().Height(30).Gap(8).AlignItems(ui.Center).Justify(ui.Start).Padding(0, 8).Radius(5).Label(label)
	if selected {
		r.Background(colors(c).SelectedRow)
	} else if r.Hovered() {
		r.Background(colors(c).Pill)
	}
	return r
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
