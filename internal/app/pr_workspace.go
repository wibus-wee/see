package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"see/internal/prreview"
	"see/internal/reviewstate"
	"see/locales"
)

const prReadingWidth = 1000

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
func prCaption(text string) {
	// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(text).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(colors().Muted), s.SingleLine(true))
}
func (a *App) pullRequestReviewContent(g *group, v *pullRequestReview) {
	p := colors()
	r := v.review
	// TODO(mygo 1.0): .Background(p.Editor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Overflow(s.Clip), s.MinWidth(0), s.Background(p.Editor)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if v.msg != "" && !v.busy {
			// TODO(mygo 1.0): .Background(p.InfoBg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(v.msg).Style(s.Padding(7, 12), s.FontSize(12), s.Background(p.InfoBg), s.Width(s.Fill))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if v.busy {
			ui.Row().Style(s.Width(s.Fill), s.Padding(12), s.Gap(8)).Children(func() { ui.Spinner(); ui.Text(prText("prWorking")) })
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if r == nil || v.choosing {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Padding(12), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep v.numberText in a *ui.Signal and pass it
				ui.TextInput(&v.numberText).Placeholder(prText("prNumber")).Style(s.Width(165))
				ui.Button(prText("prOpen")).OnClick(func() { v.choosing = false; a.loadPullRequestReview(v) })
				if r != nil {
					ui.Button(locales.Cancel()).OnClick(func() { v.choosing = false; v.numberText = strconv.Itoa(r.Number) })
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
		width := g.focusHandle.Bounds().W
		compact := width > 0 && width < 680
		rail := min(float32(228), max(float32(176), width*.19))
		inset := float32(24)
		if compact {
			inset = 12
		}
		ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip), s.Width(s.Fill)).Children(func() {
			if !compact || v.showNavigation {
				a.prNavigation(v, rail, compact)
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Height(s.Fill), s.Overflow(s.Clip)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Padding(inset, inset, 18, inset)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.MaxWidth(prReadingWidth)).Children(func() { a.prHeading(v, compact) })
				})
				ui.ScrollView().Key("pr-reader").Style(s.Grow(1), s.MinWidth(0), s.Width(s.Fill)).TrackScroll(&v.scroll).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(0, inset, inset, inset)).Children(func() {
						ui.Column().Style(s.Width(s.Fill), s.MaxWidth(prReadingWidth), s.Gap(18)).Children(func() { a.prFiles(g, v) })
					})
				})
				if v.submitting {
					a.prSubmitPanel(v)
				} else if v.anchor.Line > 0 {
					a.prDraftPanel(g, v)
				} else if v.draftsOpen {
					a.prDraftList(v)
				}
			})
		})
	})
}
func (a *App) prHeading(v *pullRequestReview, compact bool) {
	r := v.review
	p := colors()
	ui.Column().Style(s.Width(s.Fill), s.Gap(7)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(7), s.Align(s.Center)).Children(func() {
			if compact {
				// TODO(mygo 1.0): this handler changes v.showNavigation, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				glyphButton(icons.Sidebar, locales.MsgNavigator(), locales.MsgNavigator(), false, false).OnClick(func() {
					v.showNavigation = !v.showNavigation
				})
			}
			symbolIcon(icons.ReviewPR, 14, s.Palette.Accent)
			ui.Button(fmt.Sprintf("%s / #%d ▾", filepath.Base(v.root), r.Number)).Style(s.Height(25), s.FontSize(12)).Tooltip(prText("prChoose")).OnClick(func() { v.choosing = true; v.numberText = "" })
			ui.Box().Style(s.Grow(1))
			a.prThreadPicker(v)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(v.state.Drafts) > 0 {
				ui.Button(fmt.Sprintf("%s · %d", prText("prDrafts"), len(v.state.Drafts))).Style(s.Height(28), s.FontSize(12)).OnClick(func() { v.draftsOpen = !v.draftsOpen; v.submitting = false; v.anchor = prreview.Draft{} })
			}
			// TODO(mygo 1.0): this handler changes v.numberText, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			glyphButton(icons.Refresh, locales.MsgRefresh(), locales.MsgRefresh(), false, false).OnClick(func() {
				v.numberText = strconv.Itoa(r.Number)
				a.loadPullRequestReview(v)
			})
			ui.PrimaryButton(prText("prFinish")).Style(s.Height(28), s.FontSize(12), s.Padding(0, 12)).Disabled(r.State != "OPEN" || v.note != "").OnClick(func() { v.submitting = true; v.event = "COMMENT" })
		})
		ui.Text(r.Title).Style(s.FontSize(22), s.FontWeight(600), s.Width(s.Fill))
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(7)).Children(func() {
			a.personAvatar(r.Author, "", 16)
			ui.Text(r.Author).Style(s.FontSize(12))
			// TODO(mygo 1.0): .Background(p.Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Width(1), s.Height(12), s.Background(p.Separator))
			a.prScopePicker(v)
			// TODO(mygo 1.0): .Background(p.Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Width(1), s.Height(12), s.Background(p.Separator))
			// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(r.HeadRefName+" → "+r.BaseRefName).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
		})
	})
}
func (a *App) prNavigation(v *pullRequestReview, width float32, compact bool) {
	p := colors()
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
	// TODO(mygo 1.0): .Background(p.Sidebar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(p.Hairline) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(width), s.NoShrink(true), s.Height(s.Fill), s.Background(p.Sidebar), s.BorderColor(p.Hairline), s.Padding(8, 6), s.BorderWidth(0, 1, 0, 0)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(27), s.Padding(0, 8), s.Gap(6), s.Align(s.Center)).Children(func() {
			gitSidebarMainLabel(prText("prChangedFiles"))
			ui.Box().Style(s.Grow(1))
			// TODO(mygo 1.0): .TextColor(a.gitStatusColor('A')) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("+%d", adds).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(a.gitStatusColor('A')))
			// TODO(mygo 1.0): .TextColor(a.gitStatusColor('D')) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("−%d", dels).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(a.gitStatusColor('D')))
		})
		ui.ScrollView().Key("pr-files").Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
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
						row := ui.ButtonBase().Key(item.path).Style(s.Direction(s.Horizontal), s.Width(s.Fill), s.Height(gitSidebarRowHeight), s.Gap(5), s.Align(s.Center), s.Justify(s.Start), s.Padding(0, 8, 0, treeInset(7, min(depth, 6))), s.Radius(5)).Label(item.path).Tooltip(item.path)
						// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
						if !isDir && selected == item.path {
							// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
							row.Background(p.SelectedRow)
						} else if row.Hovered() {
							// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
							row.Background(p.Pill)
						}
						row.Children(func() {
							if isDir {
								treeChevron(open)
							} else {
								treeArrowSpace()
							}
							treeLabel(treeLabelOptions{Name: name, Dir: isDir, Open: open, IconSize: 14, FontSize: 12})
							if !isDir {
								ui.Box().Style(s.Grow(1))
								f := item.item
								if v.state.Viewed[v.viewKey(f.path)] == f.fingerprint {
									symbolIcon(icons.Check, 11, p.Muted)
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
								// TODO(mygo 1.0): .TextColor(a.gitStatusColor(status)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text(string(status)).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(a.gitStatusColor(status)))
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
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if len(v.navTree) == 0 && query != "" {
					// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.MsgNoMatches()).Style(s.FontSize(12), s.TextColor(p.Muted), s.Padding(8))
				}
			})
		})
		// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep v.fileFilter in a *ui.Signal and pass it
		ui.SearchField(&v.fileFilter).Placeholder(locales.CommandFilterFiles()).Key("filter-review-files").Label(locales.CommandFilterFiles()).Style(s.Width(s.Fill), s.Height(25), s.FontSize(12), s.Radius(6))
	})
}
func (a *App) prScopePicker(v *pullRequestReview) {
	r := v.review
	p := colors()
	keys := []string{"prFull", "prSince"}
	picker := ui.ButtonBase().Key("scope-picker").Style(s.Direction(s.Horizontal), s.Justify(s.Start), s.Align(s.Center), s.Padding(0, 8), s.Gap(5), s.Height(24), s.Radius(4)).Label(prText("prScope")).Tooltip(prText("prScope"))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if picker.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		picker.Background(p.Pill)
	}
	picker.Children(func() {
		// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(prText(keys[v.scope])).Style(s.FontSize(12), s.TextColor(p.Muted))
		// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
		symbolIcon(icons.Chevron, 8, p.Muted).Rotate(90)
	})
	picker.PopoverMenuButton(func(m *ui.Menu) {
		for i, k := range keys {
			// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
			if m.Item(prText(k)).Disabled(i == 1 && (r.PreviousSHA == "" || r.IntervalError != "")).Chosen() && i != v.scope {
				v.scope = i
				// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
				v.scroll = ui.ScrollState{}
				v.anchor = prreview.Draft{}
				v.note = ""
				v.selected = ""
				v.showNavigation = false
			}
		}
	}, ui.PopoverMenuButtonOptions{Open: &v.scopeOpen, Panel: popoverMenuPanel})
}
func (a *App) prThreadPicker(v *pullRequestReview) {
	unresolved := slices.DeleteFunc(slices.Clone(v.review.Threads), func(t prreview.Thread) bool { return t.IsResolved })
	if len(unresolved) == 0 {
		return
	}
	title := prText("prUnresolved")
	b := ui.ButtonBase().Key("pr-discussions").Style(s.Direction(s.Horizontal), s.Height(24), s.Align(s.Center), s.Gap(4), s.Radius(4), s.Padding(0, 5)).Label(title).Tooltip(title)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if b.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(colors().Pill)
	}
	b.Children(func() {
		symbolIcon(icons.ReviewDiscussion, 14, colors().Muted)
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(strconv.Itoa(len(unresolved))).Style(s.FontSize(12), s.TextColor(colors().Muted))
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
			// TODO(mygo 1.0): this handler changes v.jumpThread, v.expanded[t.ID], which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			m.Item(label).OnClick(func() {
				v.jumpThread = t.ID
				v.expanded[t.ID] = true
			})
		}
	}, ui.PopoverMenuButtonOptions{Panel: popoverMenuPanel})
}
func (a *App) prDraftPanel(g *group, v *pullRequestReview) {
	d := v.anchor
	allowed := v.scope == 0 || d.Side == "RIGHT" && v.inFullPatch(d)
	// TODO(mygo 1.0): .Background(colors().Sidebar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Gap(5), s.Width(s.Fill), s.Padding(8, 12), s.Background(colors().Sidebar)).Children(func() {
		ui.Row().Style(s.Gap(7), s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			prCaption(fmt.Sprintf("%s:%d · %s", d.Path, d.Line, d.Side))
			ui.Box().Style(s.Grow(1))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if d.Side == "RIGHT" {
				ui.Button(prText("prSource")).OnClick(func() { a.inspectPRCallers(g, v, d.Path, d.Line) })
			}
			ui.Button(locales.Cancel()).OnClick(func() { v.anchor = prreview.Draft{}; v.note = "" })
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !allowed {
			ui.Text(prText("prNoAnchor")).Style(s.FontSize(12))
			return
		}
		ui.Row().Style(s.Gap(6), s.Width(s.Fill)).Children(func() {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep v.note in a *ui.Signal and pass it
			ui.TextInput(&v.note).Placeholder(prText("prDraftHint")).Style(s.Grow(1))
			ui.Button(prText("prSaveDraft")).Disabled(strings.TrimSpace(v.note) == "").OnClick(func() {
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
func (a *App) prDraftList(v *pullRequestReview) {
	// TODO(mygo 1.0): .Background(colors().Sidebar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(110), s.Background(colors().Sidebar)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Padding(8, 12)).Children(func() {
			prCaption(prText("prDrafts"))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(v.state.Drafts) == 0 {
				ui.Text(prText("prDraftHint")).Style(s.FontSize(12))
			}
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, d := range v.state.Drafts {
				ui.Row().Key(d.ID).Style(s.Gap(6), s.Width(s.Fill)).Children(func() {
					label := fmt.Sprintf("%s:%d · %s", d.Path, d.Line, d.Body)
					if d.HeadSHA != v.review.HeadSHA {
						label = prText("prStale") + " · " + label
					}
					ui.Text(label).Style(s.Grow(1), s.FontSize(12))
					ui.Button(prText("prRemove")).OnClick(func() { v.state.Drafts = append(v.state.Drafts[:i], v.state.Drafts[i+1:]...); v.save() })
				})
			}
		})
	})
}
func (a *App) prSubmitPanel(v *pullRequestReview) {
	// TODO(mygo 1.0): .Background(colors().Sidebar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(s.Fill), s.Background(colors().Sidebar), s.Padding(10, 14), s.Gap(7)).Children(func() {
		prCaption(fmt.Sprintf("%s #%d · %s: %d", prText("prSendTo"), v.review.Number, prText("prDrafts"), len(v.state.Drafts)))
		choice := 0
		events := []string{"COMMENT", "APPROVE", "REQUEST_CHANGES"}
		for i, e := range events {
			if e == v.event {
				choice = i
			}
		}
		// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep choice in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ui.Segmented(&choice, prText("prComment"), prText("prApprove"), prText("prRequest")).Changed() {
			v.event = events[choice]
		}
		// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep v.body in a *ui.Signal and pass it
		ui.TextArea(&v.body).Placeholder(prText("prSummary")).Style(s.Width(s.Fill), s.Height(58))
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(6)).Children(func() {
			ui.Button(locales.Cancel()).OnClick(func() { v.submitting = false; v.event = "" })
			ui.Button(prText("prPublish")).OnClick(func() {
				a.submitPullRequestReview(v)
				if v.busy {
					v.submitting = false
				}
			})
		})
	})
}
