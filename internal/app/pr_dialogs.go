package app

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/github"
	"see/internal/reviewstate"
	"see/locales"
)

func prModalSheetShadow(dark bool) s.Attr {
	near, far := s.RGBA(0, 0, 0, 0.12), s.RGBA(0, 0, 0, 0.26)
	if dark {
		near, far = s.RGBA(0, 0, 0, 0.32), s.RGBA(0, 0, 0, 0.56)
	}
	return s.Shadow(
		s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: near},
		s.BoxShadow{X: 0, Y: 20, Blur: 48, Color: far},
	)
}

// prChooserSheet renders a centered macOS modal dialog to jump to another PR
// by number or URL, replacing the jarring full-width bar injected under the header.
func (a *App) prChooserSheet(v *pullRequestReview) {
	c := ui.Current()
	p := colors()
	r := v.review
	closeChooser := func() {
		if v.busy {
			return
		}
		v.mutate(func() {
			v.choosing = false
			if r != nil {
				v.numberText = strconv.Itoa(r.Number)
			}
		})
	}
	openChosen := func() {
		v.choosing = false
		a.loadPullRequestReview(v)
	}
	backdropColor := s.LightDark(s.RGBA(0, 0, 0, 0.16), s.RGBA(0, 0, 0, 0.34))

	ui.Overlay(func() {
		backdrop := ui.Column().Key("pr-chooser-backdrop").Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
			s.Align(s.Center), s.Justify(s.Center), s.Padding(20),
			s.Background(backdropColor),
		).Modal()
		backdrop.OverlayShortcut(0, ui.KeyEscape, closeChooser)
		backdrop.OnClick(closeChooser)
		backdrop.Children(func() {
			ui.Column().Key("pr-chooser-sheet").Style(
				s.Width(s.Fill), s.MaxWidth(380), s.Radius(12), s.Padding(18), s.Gap(14),
				s.Background(p.Popover), s.BorderWidth(1), s.BorderColor(p.PopoverEdge),
				s.Dynamic(func() s.Attr { return prModalSheetShadow(c.Theme().Dark) }),
			).OnClick(func() {}).Children(func() {
				sheetTitle := strings.TrimRight(prText("prChoose"), ".…")
				ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
					ui.Text(sheetTitle).Style(s.FontSize(14.5), s.FontWeight(600), s.TextColor(p.Text))
					if r != nil && r.Repo.Valid() {
						ui.Text(r.Repo.FullName()).Style(s.FontSize(11.5), s.TextColor(p.Muted), s.SingleLine(true))
					}
				})

				number := ui.NewSignal(v.numberText)
				ui.TextInput(number).
					Placeholder(prText("prNavOpenURLPlaceholder")).
					OnChange(func() { v.numberText = number.Get() }).
					OnSubmit(openChosen).
					Key("pr-choose-number").
					Label(prText("prNumber")).
					AutoFocus().
					Style(s.Width(s.Fill), s.Height(30), s.FontSize(12.5), s.Radius(7))

				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
					if r != nil {
						ui.Button(locales.Cancel()).Style(s.Height(26), s.FontSize(12), s.Padding(0, 14), s.Radius(6)).OnClick(closeChooser)
					}
					ui.PrimaryButton(prText("prOpen")).Style(s.Height(26), s.FontSize(12), s.Padding(0, 14), s.Radius(6)).OnClick(openChosen)
				})
			})
		})
	})
}

// prSubmitSheet renders the GitHub review submission composer as a centered
// macOS modal sheet (matching prApproveStackSheet), replacing the raw bottom slab.
func (a *App) prSubmitSheet(v *pullRequestReview) {
	c := ui.Current()
	p := colors()
	closeSheet := func() {
		if v.mutating {
			a.cancelPullRequestReviewMutation(v)
			return
		}
		if !v.busy {
			v.mutate(func() { v.submitting = false; v.event = "" })
		}
	}
	backdropColor := s.LightDark(s.RGBA(0, 0, 0, 0.16), s.RGBA(0, 0, 0, 0.34))

	ui.Overlay(func() {
		backdrop := ui.Column().Key("pr-submit-backdrop").Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
			s.Align(s.Center), s.Justify(s.Center), s.Padding(20),
			s.Background(backdropColor),
		).Modal()
		backdrop.OverlayShortcut(0, ui.KeyEscape, closeSheet)
		backdrop.OnClick(func() {
			if !v.mutating {
				closeSheet()
			}
		})
		backdrop.Children(func() {
			ui.Column().Key("pr-submit-sheet").Style(
				s.Width(s.Fill), s.MaxWidth(472), s.Radius(12), s.Padding(20), s.Gap(14),
				s.Background(p.Popover), s.BorderWidth(1), s.BorderColor(p.PopoverEdge),
				s.Dynamic(func() s.Attr { return prModalSheetShadow(c.Theme().Dark) }),
			).OnClick(func() {}).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Textf("%s #%d", prText("prSendTo"), v.review.Number).Style(
							s.FontSize(15), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(p.Text), s.SingleLine(true),
						)
						ui.Text(v.review.Title).Style(
							s.FontSize(12), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"), s.Width(s.Fill),
						)
					})
					if len(v.state.Drafts) > 0 {
						ui.Row().Style(
							s.Height(22), s.Padding(0, 8), s.Radius(6),
							s.Background(s.Palette.Accent.Alpha(0.14)), s.Align(s.Center), s.NoShrink(true),
						).Children(func() {
							ui.Textf("%s · %d", prText("prDrafts"), len(v.state.Drafts)).Style(
								s.FontSize(11), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(s.Palette.Accent), s.SingleLine(true),
							)
						})
					}
				})

				if strings.TrimSpace(v.msg) != "" && !v.busy {
					ui.Row().Style(
						s.Width(s.Fill), s.Padding(7, 10), s.Radius(8),
						s.Background(p.WarnBg), s.BorderWidth(1), s.BorderColor(p.Hairline),
						s.Gap(8), s.Align(s.Center),
					).Children(func() {
						symbolIcon(icons.Warning, 13, prWarningColor())
						ui.Text(v.msg).Style(s.FontSize(12), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0))
					})
				}

				choice := 0
				events := []string{"COMMENT", "APPROVE", "REQUEST_CHANGES"}
				labels := []string{prText("prComment"), prText("prApprove"), prText("prRequest")}
				eventIcons := []*ui.SVG{icons.ReviewDiscussion, icons.CheckCircle, icons.Warning}
				for i, e := range events {
					if e == v.event {
						choice = i
					}
				}
				event := ui.NewSignal(choice)
				segParts := ui.SegmentedBase(event)
				segParts.Group.Label(prText("prSendTo")).
					OnChange(func() {
						if idx := event.Peek(); idx >= 0 && idx < len(events) {
							v.mutate(func() { v.event = events[idx] })
						}
					}).
					Style(
						s.Width(s.Fill), s.Height(32), s.Padding(3), s.Gap(3), s.Radius(8),
						s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Hairline),
					)
				segParts.Group.Children(func() {
					for i, lbl := range labels {
						i := i
						lbl := lbl
						active := choice == i
						seg := segParts.Segment().Label(lbl).Style(
							s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Height(24), s.Radius(5),
							s.Gap(5), s.Align(s.Center), s.Justify(s.Center),
						)
						if active {
							seg.Style(s.Background(p.Editor), s.BorderWidth(1), s.BorderColor(p.Hairline))
						} else {
							seg.Style(s.Hover(s.Background(p.Pill)))
						}
						seg.Children(func() {
							icCol, txtCol, weight := p.Muted, p.Muted, 500
							if active {
								txtCol, weight = p.Text, 600
								switch i {
								case 1:
									icCol = a.gitStatusColor('A')
								case 2:
									icCol = prWarningColor()
								default:
									icCol = s.Palette.Accent
								}
							}
							symbolIcon(eventIcons[i], 12, icCol)
							ui.Text(lbl).Style(s.FontSize(12), s.FontWeight(weight), s.TextColor(txtCol), s.SingleLine(true))
						})
					}
				})

				body := ui.NewSignal(v.body)
				ui.TextArea(body).
					Label(prText("prSummary")).
					Placeholder(prText("prSummary")).
					OnChange(func() { v.body = body.Get() }).
					Style(s.Width(s.Fill), s.Height(96), s.FontSize(12.5), s.Radius(8))

				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Padding(2, 0, 0, 0)).Children(func() {
					if v.mutating {
						ui.Row().Style(s.Grow(1), s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Spinner().Style(s.FontSize(10))
							ui.Text(prText("prWorking")).Style(s.FontSize(11.5), s.TextColor(p.Muted), s.SingleLine(true))
						})
					}
					ui.Button(locales.Cancel()).Style(s.Height(26), s.FontSize(12), s.Padding(0, 14), s.Radius(6)).OnClick(closeSheet)
					ui.PrimaryButton(prText("prPublish")).Style(s.Height(26), s.FontSize(12), s.Padding(0, 14), s.Radius(6)).Disabled(v.busy).OnClick(func() {
						a.submitPullRequestReview(v)
					})
				})
			})
		})
	})
}

// prDraftComposerDock renders an elevated, bordered bottom composer bar when
// adding or editing a private inline draft comment on a diff line.
func (a *App) prDraftComposerDock(g *group, v *pullRequestReview) {
	p := colors()
	d := v.anchor
	allowed := v.scope == 0 || (d.Side == "RIGHT" && v.inFullPatch(d))

	saveDraft := func() {
		if strings.TrimSpace(v.note) == "" {
			return
		}
		if v.editingDraftID != "" {
			for i := range v.state.Drafts {
				if v.state.Drafts[i].ID == v.editingDraftID {
					v.state.Drafts[i].Body = v.note
					break
				}
			}
		} else {
			v.state.Drafts = append(v.state.Drafts, reviewstate.Draft{
				ID:        strconv.FormatInt(time.Now().UnixNano(), 36),
				HeadSHA:   v.review.HeadSHA,
				Path:      d.Path,
				StartLine: d.StartLine,
				Line:      d.Line,
				Side:      d.Side,
				Body:      v.note,
			})
		}
		a.savePRReviewState(v)
		v.anchor = github.Draft{}
		v.setNote("")
		v.editingDraftID = ""
		v.refreshView()
	}
	cancelDraft := func() {
		v.mutate(func() {
			v.anchor = github.Draft{}
			v.setNote("")
			v.editingDraftID = ""
		})
	}

	ui.Column().Key("pr-draft-composer").Style(
		s.Width(s.Fill), s.NoShrink(true), s.Gap(8), s.Padding(10, 16, 12, 16),
		s.Background(p.Sidebar), s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.Separator),
	).OnShortcut(0, ui.KeyEscape, cancelDraft).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			fileIcon(filepath.Base(d.Path), 14)
			ui.Text(filepath.ToSlash(d.Path)).Style(
				s.FontSize(12), s.FontWeight(600), s.TextColor(p.Text),
				s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1),
			).TruncateMiddle()
			lineLabel := fmt.Sprintf("L%d", d.Line)
			if d.StartLine > 0 && d.StartLine < d.Line {
				lineLabel = fmt.Sprintf("L%d–%d", d.StartLine, d.Line)
			}
			if d.Side == "LEFT" {
				lineLabel += " · " + prText("prOldSide")
			}
			ui.Row().Style(
				s.Height(20), s.Padding(0, 7), s.Radius(5),
				s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Hairline),
				s.Align(s.Center), s.NoShrink(true),
			).Children(func() {
				ui.Text(lineLabel).Style(s.Font("monospace"), s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(s.Palette.Accent), s.SingleLine(true))
			})
			if v.editingDraftID != "" {
				ui.Text(prText("prEditDraft")).Style(s.FontSize(11), s.TextColor(p.Muted), s.SingleLine(true), s.NoShrink(true))
			}
			ui.Box().Style(s.Grow(1))
			if d.Side == "RIGHT" && !v.externalRepo {
				ui.Button(prText("prSource")).Style(s.Height(24), s.FontSize(11.5), s.Padding(0, 10), s.Radius(6)).OnClick(func() {
					a.inspectPRCallers(g, v, d.Path, d.Line)
				})
			}
			ui.Button(locales.Cancel()).Style(s.Height(24), s.FontSize(11.5), s.Padding(0, 10), s.Radius(6)).OnClick(cancelDraft)
		})
		if !allowed {
			ui.Text(prText("prNoAnchor")).Style(s.FontSize(12), s.TextColor(prWarningColor()))
			return
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			note := v.noteSignal()
			ui.TextInput(note).
				OnChange(func() { v.note = note.Get() }).
				OnSubmit(saveDraft).
				Placeholder(prText("prDraftHint")).
				Label(prText("prDraftHint")).
				Style(s.Grow(1), s.MinWidth(0), s.Height(30), s.FontSize(12.5), s.Radius(7))
			ui.PrimaryButton(prText("prSaveDraft")).
				Style(s.Height(30), s.FontSize(12), s.Padding(0, 14), s.Radius(7), s.NoShrink(true)).
				Disabled(func() bool { return strings.TrimSpace(note.Get()) == "" }).
				OnClick(saveDraft)
		})
	})
}

func (a *App) prDraftListDrawer(v *pullRequestReview) {
	p := colors()
	ui.Column().Key("pr-drafts-drawer").Style(
		s.Width(s.Fill), s.NoShrink(true),
		s.Background(p.Sidebar), s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.Separator),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(32), s.Padding(0, 12, 0, 16), s.Gap(8), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Hairline)).Children(func() {
			prCaption(fmt.Sprintf("%s · %d", prText("prDrafts"), len(v.state.Drafts)))
			ui.Box().Style(s.Grow(1))
			glyphButton(icons.Close, locales.Close(), locales.Close(), false, false).OnClick(func() {
				v.mutate(func() { v.draftsOpen = false })
			})
		})
		ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(156)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Padding(8, 16)).Children(func() {
				if len(v.state.Drafts) == 0 {
					ui.Text(prText("prDraftHint")).Style(s.FontSize(12), s.TextColor(p.Muted))
					return
				}
				for i, d := range v.state.Drafts {
					d := d
					idx := i
					ui.Row().Key(d.ID).Style(
						s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Padding(5, 8),
						s.Radius(6), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Hairline),
					).Children(func() {
						label := fmt.Sprintf("%s:%d · %s", d.Path, d.Line, d.Body)
						if d.HeadSHA != v.review.HeadSHA {
							label = prText("prStale") + " · " + label
						}
						jumpBtn := ui.ButtonBase().Label(label).Tooltip(d.Path).Style(
							s.Direction(s.Horizontal), s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Align(s.Center), s.Justify(s.Start),
						)
						jumpBtn.Children(func() {
							ui.Text(label).Style(s.FontSize(12), s.TextColor(p.Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
						})
						jumpBtn.OnClick(func() { a.jumpToPRDraft(v, d) })

						ui.Button(locales.MsgEdit()).Style(s.Height(22), s.FontSize(11), s.Padding(0, 8), s.Radius(5), s.NoShrink(true)).OnClick(func() {
							a.editPRDraft(v, d)
						})
						ui.Button(prText("prRemove")).Style(s.Height(22), s.FontSize(11), s.Padding(0, 8), s.Radius(5), s.NoShrink(true)).OnClick(func() {
							v.mutate(func() {
								if idx >= 0 && idx < len(v.state.Drafts) {
									v.state.Drafts = append(v.state.Drafts[:idx], v.state.Drafts[idx+1:]...)
									a.savePRReviewState(v)
								}
							})
						})
					})
				}
			})
		})
	})
}
