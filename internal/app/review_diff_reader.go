package app

import (
	"fmt"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"see/internal/prreview"
	"strings"
)

func (a *App) prFiles(c *ui.Context, g *group, v *pullRequestReview) {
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
	if len(files) == 0 {
		ui.Text(c, prText("prDiffEmpty"))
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
	if len(files) > filePage {
		ui.Row(c).Gap(6).Children(func() {
			ui.Button(c, prText("prDiffPrevious")).Disabled(start == 0).OnClick(func() { v.limits[pageKey] = max(0, start-filePage) })
			ui.Text(c, fmt.Sprintf("%d–%d / %d", start+1, end, len(files)))
			ui.Button(c, prText("prDiffNext")).Disabled(end == len(files)).OnClick(func() { v.limits[pageKey] = end })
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
	for _, f := range files[start:end] {
		lang := editor.LanguageFor(f.path)
		folded := "\x00fold:" + f.path
		ui.Column(c.Key(f.path)).FillWidth().Border(1, colors(c).Hairline).Children(func() {
			ui.Row(c).FillWidth().Background(colors(c).Toolbar).AlignItems(ui.Center).Padding(9, 12).Gap(8).Children(func() {
				disclosure := "▾"
				if v.expanded[folded] {
					disclosure = "▸"
				}
				ui.ButtonBase(c).Size(20, 20).Center().Children(func() { ui.Text(c, disclosure).FontSize(12) }).Label(prText("prDiffFold")).OnClick(func() {
					if v.expanded == nil {
						v.expanded = map[string]bool{}
					}
					v.expanded[folded] = !v.expanded[folded]
				})
				name := f.path
				if f.OldName != "" && f.NewName != "" && f.OldName != f.NewName {
					name = f.OldName + " → " + f.NewName
				}
				title := ui.Text(c, name).Font(font).FontSize(14).Bold().Grow(1).MinWidth(0).Tooltip(name)
				adds, dels := 0, 0
				for _, h := range f.Hunks {
					for _, line := range h.Lines {
						if strings.HasPrefix(line, "+") {
							adds++
						} else if strings.HasPrefix(line, "-") {
							dels++
						}
					}
				}
				ui.Text(c, fmt.Sprintf("+%d  −%d", adds, dels)).Font("monospace").FontSize(11)
				if v.jump == f.path {
					title.ScrollIntoView()
					v.jump = ""
				}
				key := v.viewKey(f.path)
				viewed := v.state.Viewed[key] == f.fingerprint
				ui.Checkbox(c, &viewed, prText("prDiffViewed")).OnClick(func() {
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
				ui.Text(c, prText(key)).Padding(6, 12)
			}
			limit := max(page, v.limits[f.path])
			shown := 0
			for _, h := range f.Hunks {
				if shown >= limit {
					break
				}
				ui.Text(c, fmt.Sprintf("@@ −%d,%d +%d,%d @@", h.OldStart, h.OldLines, h.NewStart, h.NewLines)+"  "+h.Section).Font(font).FontSize(12).FillWidth().Padding(7, 12).Background(colors(c).Card).TextColor(colors(c).Muted)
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
					row := ui.Row(c).FillWidth().Height(22).AlignItems(ui.Center).Padding(0, 6).Tooltip(s)
					switch s[0] {
					case '-':
						row.Background(colors(c).Err.Alpha(.10))
					case '+':
						row.Background(ui.RGB(47, 150, 82).Alpha(.12))
					}
					if v.anchor == k {
						row.Background(colors(c).SelectedRow)
					}
					row.OnClick(func() {
						if v.anchor != k && v.note != "" {
							v.msg = prText("prDiffFinishDraft")
							return
						}
						v.selected = f.path
						v.anchor = k
					}).Children(func() {
						ui.Text(c, fmt.Sprintf("%5d", k.Line)).Font(font).Width(44).Shrink(0).FontSize(12).TextColor(colors(c).Muted)
						ui.Text(c, string(s[0])).Width(18).Shrink(0).Font(font).FontSize(13).TextColor(colors(c).Muted)
						source := strings.ReplaceAll(s[1:], "\t", "    ")
						if len(source) > 4096 {
							ui.Text(c, source).Font(font).FontSize(13).SingleLine().Ellipsis("…").Grow(1)
						} else {
							ui.RichText(c, stickySpans(source, lang, edTheme)...).Font(font).FontSize(13).Grow(1).SingleLine().Ellipsis("…")
						}
					})
					for _, t := range threads[k] {
						a.prDiffThread(c, v, t)
						matched[t.ID] = true
					}
					for _, body := range drafts[k] {
						ui.Text(c, prText("prDiffDraft")+" · "+body).Padding(6, 12, 6, 68)
					}
				}
			}
			total := 0
			for _, h := range f.Hunks {
				total += len(h.Lines)
			}
			if shown == limit && total > shown {
				ui.Button(c, prText("prDiffMore")).OnClick(func() {
					if v.limits == nil {
						v.limits = map[string]int{}
					}
					v.limits[f.path] = limit + page
				})
			}
		})
	}
	for _, t := range v.review.Threads {
		if !matched[t.ID] {
			ui.Text(c, fmt.Sprintf("%s:%d · %s", t.Path, max(t.Line, t.OriginalLine), prText("prDiffOutside"))).TextColor(colors(c).Muted)
			a.prDiffThread(c, v, t)
		}
	}
}
func (a *App) prDiffThread(c *ui.Context, v *pullRequestReview, t prreview.Thread) {
	ui.Column(c.Key(t.ID)).FillWidth().Padding(9, 14, 9, 68).Gap(6).Background(colors(c).Card).Children(func() {
		label := prText("prDiffThread")
		if t.IsOutdated {
			label += " · " + prText("prDiffOutdated")
		}
		if t.IsResolved {
			label += " · " + prText("prDiffResolved")
		}
		header := ui.ButtonBase(c).FillWidth().MaxWidth(700).Height(30).Gap(8).Padding(0, 5).AlignItems(ui.Center).Border(1, colors(c).Hairline).Radius(4).Label(label).Children(func() {
			glyph := "▸"
			if v.expanded[t.ID] {
				glyph = "▾"
			}
			ui.Text(c, glyph).FontSize(11).TextColor(colors(c).Muted)
			if len(t.Comments) > 0 && !v.expanded[t.ID] {
				m := t.Comments[0]
				a.personAvatar(c, m.Author.Login, "", 16)
				ui.Text(c, m.Author.Login).FontSize(12).Bold()
				ui.Text(c, strings.Join(strings.Fields(m.Body), " ")).FontSize(12).SingleLine().Ellipsis("…").MinWidth(0).Grow(1)
				if n := len(t.Comments) - 1; n > 0 {
					ui.Text(c, prText("prDiffReplies")+fmt.Sprintf(" · %d", n)).FontSize(11).TextColor(colors(c).Muted)
				}
			} else {
				ui.Text(c, prText("prDiffThread")).Grow(1)
			}
			if t.IsOutdated {
				prCaption(c, prText("prDiffOutdated"))
			}
			if t.IsResolved {
				prCaption(c, prText("prDiffResolved"))
			}
		})
		if v.jumpThread == t.ID {
			header.ScrollIntoView()
			v.jumpThread = ""
		}
		header.OnClick(func() {
			if v.expanded == nil {
				v.expanded = map[string]bool{}
			}
			v.expanded[t.ID] = !v.expanded[t.ID]
		})
		if !v.expanded[t.ID] {
			return
		}
		if t.IsOutdated && len(t.Comments) > 0 {
			lines := strings.Split(t.Comments[0].OriginalDiffHunk, "\n")
			ui.Text(c, strings.Join(lines[max(0, len(lines)-8):], "\n")).Font("monospace").FontSize(12)
		}
		for _, m := range t.Comments {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() { a.personAvatar(c, m.Author.Login, "", 16); ui.Text(c, m.Author.Login).Bold() })
			ui.Text(c, m.Body).FontSize(14).MaxWidth(680).Padding(0, 0, 6, 24)
		}
		act := "prDiffResolve"
		if t.IsResolved {
			act = "prDiffReopen"
		}
		ui.Row(c).Gap(6).Children(func() {
			if v.confirmThread == t.ID {
				ui.Button(c, prText("prDiffConfirm")+" · "+prText(act)).OnClick(func() { v.confirmThread = ""; a.setPRResolved(v, t) })
				ui.Button(c, prText("prDiffCancel")).OnClick(func() { v.confirmThread = "" })
			} else {
				ui.Button(c, prText(act)).OnClick(func() { v.confirmThread = t.ID })
			}
		})
	})
}
