package app

import (
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/prreview"
	"strings"
)

func (a *App) prFiles(g *group, v *pullRequestReview) {
	c := ui.Current()
	if v.review == nil {
		return
	}
	const page = 80
	threads := map[prreview.Draft][]prreview.Thread{}
	matched := map[string]bool{}
	drafts := map[prreview.Draft][]string{}
	for _, t := range v.review.Threads {
		if !t.IsOutdated && (v.scope == 0 || t.DiffSide == "RIGHT") {
			k := prreview.Draft{Path: t.Path, Side: t.DiffSide, Line: t.Line}
			threads[k] = append(threads[k], t)
		}
	}
	for _, d := range v.state.Drafts {
		if d.HeadSHA == v.review.HeadSHA && (v.scope == 0 || d.Side == "RIGHT") {
			k := prreview.Draft{Path: d.Path, Side: d.Side, Line: d.Line}
			drafts[k] = append(drafts[k], d.Body)
		}
	}
	files := v.scopes[v.scope]
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(files) == 0 {
		ui.Text(prText("prDiffEmpty"))
	}
	const filePage = 8
	pageKey := fmt.Sprintf("\x00files:%d", v.scope)
	if v.limits == nil {
		v.limits = map[string]int{}
	}
	start := min(v.limits[pageKey], max(0, len(files)-1))
	if v.jump != "" {
		for i, f := range files {
			if f.path == v.jump {
				start = i / filePage * filePage
				v.limits[pageKey] = start
				break
			}
		}
	}
	end := min(start+filePage, len(files))
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(files) > filePage {
		ui.Row().Style(style.Gap(6)).Children(func() {
			ui.Button(prText("prDiffPrevious")).Disabled(start == 0).OnClick(func() { v.limits[pageKey] = max(0, start-filePage) })
			ui.Textf("%d–%d / %d", start+1, end, len(files))
			ui.Button(prText("prDiffNext")).Disabled(end == len(files)).OnClick(func() { v.limits[pageKey] = end })
		})
	}
	edTheme := a.edTheme
	if edTheme == nil {
		edTheme = editor.DefaultTheme(c.Theme())
	}
	font := a.cfg.FontFamily
	if font == "" {
		font = "monospace"
	}
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, f := range files[start:end] {
		lang := editor.LanguageFor(f.path)
		folded := "\x00fold:" + f.path
		// TODO(mygo 1.0): .Border(colors().Hairline) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		a.activityRegion(ui.Column().Key(f.path), a.reviewActivityPath(v, f.path), true).Style(style.Width(style.Fill), style.BorderWidth(1), style.BorderColor(colors().Hairline)).Children(func() {
			// TODO(mygo 1.0): .Background(colors().Toolbar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(style.Width(style.Fill), style.Background(colors().Toolbar), style.Align(style.Center), style.Padding(9, 12), style.Gap(8)).Children(func() {
				turn := float32(90)
				if v.expanded[folded] {
					turn = 0
				}
				ui.ButtonBase().Style(style.Width(20), style.Height(20), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
					symbolIcon(icons.Chevron, 10, colors().Muted).Rotate(turn)
				}).Label(prText("prDiffFold")).OnClick(func() {
					if v.expanded == nil {
						v.expanded = map[string]bool{}
					}
					v.expanded[folded] = !v.expanded[folded]
				})
				name := f.path
				if f.OldName != "" && f.NewName != "" && f.OldName != f.NewName {
					name = f.OldName + " → " + f.NewName
				}
				// TODO(mygo 1.0): .Font(font) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Font(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				title := ui.Text(name).Style(style.Font(font), style.FontSize(14), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0)).Tooltip(name)
				ui.Textf("+%d  −%d", f.adds, f.dels).Style(style.Font("monospace"), style.FontSize(11))
				if v.jump == f.path {
					// TODO(mygo 1.0): .ScrollIntoView takes ui.ScrollIntoViewOptions{Align: …} in 1.0 (zero: as little as shows it) and returns nothing
					title.ScrollIntoView()
					v.jump = ""
				}
				key := v.viewKey(f.path)
				viewed := v.state.Viewed[key] == f.fingerprint
				// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep viewed in a *ui.Signal and pass it
				ui.Checkbox(&viewed, prText("prDiffViewed")).OnClick(func() {
					if viewed {
						if v.state.Viewed == nil {
							v.state.Viewed = map[string]string{}
						}
						v.state.Viewed[key] = f.fingerprint
					} else {
						delete(v.state.Viewed, key)
					}
					v.save()
				})
			})
			if v.expanded[folded] {
				return
			}
			if len(f.Hunks) == 0 {
				key := "prDiffNoText"
				if f.Binary {
					key = "prDiffBinary"
				}
				ui.Text(prText(key)).Style(style.Padding(6, 12))
			}
			limit := max(page, v.limits[f.path])
			shown := 0
			for _, h := range f.Hunks {
				if shown >= limit {
					break
				}
				// TODO(mygo 1.0): .Font(font) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Font(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(colors().Card) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(fmt.Sprintf("@@ −%d,%d +%d,%d @@", h.OldStart, h.OldLines, h.NewStart, h.NewLines)+"  "+h.Section).Style(style.Font(font), style.FontSize(12), style.Width(style.Fill), style.Padding(7, 12), style.Background(colors().Card), style.TextColor(colors().Muted))
				old, newLine := h.OldStart, h.NewStart
				for _, s := range h.Lines {
					if s == "" || s[0] == '\\' {
						continue
					}
					if shown >= limit {
						break
					}
					shown++
					k := prreview.Draft{Path: f.path, Side: "RIGHT", Line: newLine}
					if s[0] == '-' {
						k.Side = "LEFT"
						k.Line = old
					}
					if s[0] != '+' {
						old++
					}
					if s[0] != '-' {
						newLine++
					}
					row := ui.Row().Style(style.Width(style.Fill), style.Height(22), style.Align(style.Center), style.Padding(0, 6)).Tooltip(s)
					switch s[0] {
					case '-':
						// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
						row.Background(colors().Err.Alpha(.10))
					case '+':
						// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
						row.Background(style.RGB(47, 150, 82).Alpha(.12))
					}
					if v.anchor == k {
						// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
						row.Background(colors().SelectedRow)
					}
					row.OnClick(func() {
						if v.anchor != k && v.note != "" {
							v.msg = prText("prDiffFinishDraft")
							return
						}
						v.selected = f.path
						v.anchor = k
					}).Children(func() {
						// TODO(mygo 1.0): .Font(font) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Font(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Textf("%5d", k.Line).Style(style.Font(font), style.Width(44), style.NoShrink(true), style.FontSize(12), style.TextColor(colors().Muted))
						// TODO(mygo 1.0): .Font(font) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Font(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(string(s[0])).Style(style.Width(18), style.NoShrink(true), style.Font(font), style.FontSize(13), style.TextColor(colors().Muted))
						source := strings.ReplaceAll(s[1:], "\t", "    ")
						if len(source) > 4096 {
							// TODO(mygo 1.0): .Font(font) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Font(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(source).Style(style.Font(font), style.FontSize(13), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1))
						} else {
							// TODO(mygo 1.0): .Font(font) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Font(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Spans(stickySpans(source, lang, edTheme)).Style(style.Font(font), style.FontSize(13), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"))
						}
					})
					for _, t := range threads[k] {
						a.prDiffThread(v, t)
						matched[t.ID] = true
					}
					for _, body := range drafts[k] {
						ui.Text(prText("prDiffDraft") + " · " + body).Style(style.Padding(6, 12, 6, 68))
					}
				}
			}
			total := 0
			for _, h := range f.Hunks {
				total += len(h.Lines)
			}
			if shown == limit && total > shown {
				ui.Button(prText("prDiffMore")).OnClick(func() {
					if v.limits == nil {
						v.limits = map[string]int{}
					}
					v.limits[f.path] = limit + page
				})
			}
		})
	}
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, t := range v.review.Threads {
		if !matched[t.ID] {
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%s:%d · %s", t.Path, max(t.Line, t.OriginalLine), prText("prDiffOutside")).Style(style.TextColor(colors().Muted))
			a.prDiffThread(v, t)
		}
	}
}
func (a *App) prDiffThread(v *pullRequestReview, t prreview.Thread) {
	p := colors()
	open := v.expanded[t.ID]
	label := prText("prDiffThread")
	if t.IsOutdated {
		label += " · " + prText("prDiffOutdated")
	}
	if t.IsResolved {
		label += " · " + prText("prDiffResolved")
	}
	ui.Column().Key(t.ID).Style(style.Width(style.Fill), style.Padding(6, 16, 6, 34)).Children(func() {
		// TODO(mygo 1.0): .Border(p.Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(p.Editor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Width(style.Fill), style.MaxWidth(760), style.Radius(6), style.BorderWidth(1), style.BorderColor(p.Separator), style.Background(p.Editor)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Padding(0, 8), style.Align(style.Center)).Children(func() {
				h := ui.ButtonBase().Key("discussion").Style(style.Direction(style.Horizontal), style.Grow(1), style.MinWidth(0), style.Height(31), style.Gap(7), style.Padding(0, 4), style.Align(style.Center), style.Justify(style.Start)).Label(label).Tooltip(label)
				h.Children(func() {
					turn := float32(0)
					if open {
						turn = 90
					}
					// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
					symbolIcon(icons.Chevron, 9, p.Muted).Rotate(turn)
					if len(t.Comments) > 0 {
						m := t.Comments[0]
						a.personAvatar(m.Author.Login, "", 16)
						ui.Text(m.Author.Login).Style(style.FontSize(12), style.FontWeight(600), style.SingleLine(true))
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if !open {
							// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(strings.Join(strings.Fields(m.Body), " ")).Style(style.FontSize(12), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
						}
					} else {
						ui.Text(label).Style(style.FontSize(12))
					}
					if t.IsOutdated {
						prCaption(prText("prDiffOutdated"))
					}
					if t.IsResolved {
						prCaption(prText("prDiffResolved"))
					}
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if !open && len(t.Comments) > 1 {
						ui.Box().Style(style.Grow(1))
						// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Textf("%s · %d", prText("prDiffReplies"), len(t.Comments)-1).Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
					}
				})
				if v.jumpThread == t.ID {
					// TODO(mygo 1.0): .ScrollIntoView takes ui.ScrollIntoViewOptions{Align: …} in 1.0 (zero: as little as shows it) and returns nothing
					h.ScrollIntoView()
					v.jumpThread = ""
				}
				h.OnClick(func() { v.expanded[t.ID] = !open; v.confirmThread = "" })
				if open {
					a.prThreadAction(v, t)
				}
			})
			if !open {
				return
			}
			if t.IsOutdated && len(t.Comments) > 0 {
				lines := strings.Split(t.Comments[0].OriginalDiffHunk, "\n")
				// TODO(mygo 1.0): .Background(p.Card) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(strings.Join(lines[max(0, len(lines)-8):], "\n")).Style(style.Font("monospace"), style.FontSize(12), style.Padding(6, 14), style.Background(p.Card))
			}
			for i, m := range t.Comments {
				if i > 0 {
					ui.Row().Style(style.Padding(8, 12, 3, 28), style.Align(style.Center), style.Gap(7)).Children(func() {
						a.personAvatar(m.Author.Login, "", 16)
						ui.Text(m.Author.Login).Style(style.FontSize(12), style.FontWeight(600))
					})
				}
				ui.Text(m.Body).Style(style.Width(style.Fill), style.FontSize(13), style.Padding(0, 14, 9, 51))
			}
		})
	})
}
func (a *App) prThreadAction(v *pullRequestReview, t prreview.Thread) {
	act := prText("prDiffResolve")
	if t.IsResolved {
		act = prText("prDiffReopen")
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if v.confirmThread == t.ID {
		ui.Button(prText("prDiffConfirm") + " · " + act).Style(style.FontSize(11)).OnClick(func() { v.confirmThread = ""; a.setPRResolved(v, t) })
		ui.Button(prText("prDiffCancel")).Style(style.FontSize(11)).OnClick(func() { v.confirmThread = "" })
		return
	}
	btn := ui.ButtonBase().Style(style.Direction(style.Horizontal), style.Height(24), style.Gap(4), style.Align(style.Center), style.Padding(0, 6), style.Radius(4)).Label(act)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if btn.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(colors().Pill)
	}
	btn.Children(func() {
		if !t.IsResolved {
			symbolIcon(icons.Check, 11, colors().Muted)
		}
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(act).Style(style.FontSize(11), style.TextColor(colors().Muted))
	})
	btn.OnClick(func() { v.confirmThread = t.ID })
}
