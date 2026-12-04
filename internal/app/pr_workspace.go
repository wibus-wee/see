package app

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"see/internal/prreview"
	"see/internal/reviewstate"
	"see/locales"
)

type prReviewPresentation struct {
	selected, confirmThread, jumpThread string
	expanded                            map[string]bool
	limits                              map[string]int
	choosing, submitting, draftsOpen    bool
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
		ui.Row(c).FillWidth().Padding(9, 14).Gap(8).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Separator).Children(func() {
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				prCaption(c, fmt.Sprintf("PULL REQUEST   /   #%d", r.Number))
				ui.Text(c, r.Title).FontSize(18).Bold().SingleLine().Ellipsis("…").FillWidth()
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					a.personAvatar(c, r.Author, "", 16)
					ui.Text(c, r.Author).FontSize(11)
					ui.Text(c, r.HeadRefName+" → "+r.BaseRefName).FontSize(11).TextColor(p.Muted).SingleLine().Shrink(1)
				})
			})
			if glyphButton(c, icRefresh, locales.MsgRefresh(), locales.MsgRefresh(), false, false).Clicked() {
				v.numberText = strconv.Itoa(r.Number)
				a.loadPullRequestReview(v)
			}
			ui.Button(c, prText("prFinish")).Disabled(r.State != "OPEN" || v.note != "").Bold().OnClick(func() { v.submitting = true; v.event = "COMMENT" })
		})
		ui.Row(c).Grow(1).MinHeight(0).Clip().FillWidth().Children(func() {
			a.prNavigation(c, v)
			ui.Scroll(c.Key("pr-reader")).Grow(1).FillHeight().MinWidth(0).TrackScroll(&v.scroll).Children(func() { ui.Column(c).FillWidth().Gap(10).Padding(12).Children(func() { a.prFiles(c, g, v) }) })
		})
		if v.submitting {
			a.prSubmitPanel(c, v)
		} else if v.anchor.Line > 0 {
			a.prDraftPanel(c, g, v)
		} else if v.draftsOpen {
			a.prDraftList(c, v)
		}
	})
}
func (a *App) prNavigation(c *ui.Context, v *pullRequestReview) {
	p := colors(c)
	r := v.review
	files := v.scopes[v.scope]
	ui.Column(c).Width(165).Shrink(1).FillHeight().Background(p.Sidebar).BorderWidth(0, 1, 0, 0).BorderColor(p.Separator).Padding(9).Gap(5).Children(func() {
		prCaption(c, prText("prScope"))
		for i, k := range []string{"prFull", "prSince"} {
			row := ui.ButtonBase(c.Key(k)).Row().FillWidth().Height(25).Radius(5).AlignItems(ui.Center).Padding(0, 6).Label(prText(k)).Disabled(i == 1 && (r.PreviousSHA == "" || r.IntervalError != ""))
			if i == v.scope {
				row.Background(p.SelectedRow)
			}
			row.Children(func() {
				ui.Text(c, prText(k)).FontSize(12).Grow(1)
				if v.scope == i {
					ui.Text(c, "✓").TextColor(c.Theme().Accent)
				}
			})
			row.OnClick(func() {
				if i != v.scope {
					v.scope = i
					v.scroll = ui.ScrollState{}
					v.anchor = prreview.Draft{}
					v.note = ""
					v.selected = ""
				}
			})
		}
		done := 0
		for _, f := range files {
			if v.state.Viewed[v.viewKey(f.path)] == f.fingerprint {
				done++
			}
		}
		ui.Box(c).Height(5)
		prCaption(c, fmt.Sprintf("%s  %d / %d", prText("prViewed"), done, len(files)))
		ui.Box(c).FillWidth().Height(1).Background(p.Separator)
		ui.Scroll(c.Key("pr-files")).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				for _, f := range files {
					row := ui.ButtonBase(c.Key(f.path)).Row().Height(26).Padding(0, 4).Gap(5).FillWidth().Radius(4).AlignItems(ui.Center).Label(f.path).Tooltip(f.path)
					if f.path == v.selected {
						row.Background(p.SelectedRow)
					} else if row.Hovered() {
						row.Background(p.Pill)
					}
					row.Children(func() {
						fileIcon(c, filepath.Base(f.path), 13)
						ui.Text(c, f.path).FontSize(12).MinWidth(0).Grow(1).Shrink(1).SingleLine().Ellipsis("…").TruncateMiddle()
						if v.state.Viewed[v.viewKey(f.path)] == f.fingerprint {
							ui.Text(c, "✓").FontSize(11)
						}
					})
					row.OnClick(func() { v.selected = f.path; v.jump = f.path })
				}
				open := 0
				for _, t := range r.Threads {
					if !t.IsResolved {
						open++
					}
				}
				if open > 0 {
					ui.Box(c).Height(12)
					prCaption(c, fmt.Sprintf("%s · %d", prText("prUnresolved"), open))
				}
				for _, t := range r.Threads {
					if t.IsResolved {
						continue
					}
					name := fmt.Sprintf("%s:%d", filepath.Base(t.Path), max(t.Line, t.OriginalLine))
					ui.ButtonBase(c.Key(t.ID)).FillWidth().Height(24).Padding(0, 5).Label(name).Tooltip(t.Path).Children(func() { ui.Text(c, "◌  "+name).FontSize(11).SingleLine().Ellipsis("…").TruncateMiddle() }).OnClick(func() { v.jumpThread = t.ID; v.expanded[t.ID] = true })
				}
			})
		})
		ui.Button(c, fmt.Sprintf("%s · %d", prText("prDrafts"), len(v.state.Drafts))).OnClick(func() { v.draftsOpen = !v.draftsOpen; v.submitting = false; v.anchor = prreview.Draft{} })
		ui.Button(c, prText("prChoose")).OnClick(func() { v.choosing = true; v.numberText = "" })
	})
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
