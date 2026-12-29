package app

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/github"
	"see/internal/reviewstate"
	"see/locales"
)

func patchFileLineToBufLine(p editor.FilePatch, side editor.DiffSide, fileLine1 int) (int, bool) {
	if fileLine1 < 1 {
		return 0, false
	}
	oldBuf, newBuf := 0, 0
	for _, h := range p.Hunks {
		oldFile, newFile := h.OldStart, h.NewStart
		for _, l := range h.Lines {
			if l == "" || l[0] == '\\' {
				continue
			}
			if l[0] != '+' {
				if side == editor.DiffOld && oldFile == fileLine1 {
					return oldBuf, true
				}
				oldBuf++
				oldFile++
			}
			if l[0] != '-' {
				if side == editor.DiffNew && newFile == fileLine1 {
					return newBuf, true
				}
				newBuf++
				newFile++
			}
		}
	}
	return 0, false
}

func patchBufLineToFileLine(p editor.FilePatch, side editor.DiffSide, bufLine0 int) (int, bool) {
	if bufLine0 < 0 {
		return 0, false
	}
	oldBuf, newBuf := 0, 0
	for _, h := range p.Hunks {
		oldFile, newFile := h.OldStart, h.NewStart
		for _, l := range h.Lines {
			if l == "" || l[0] == '\\' {
				continue
			}
			if l[0] != '+' {
				if side == editor.DiffOld && oldBuf == bufLine0 {
					return oldFile, true
				}
				oldBuf++
				oldFile++
			}
			if l[0] != '-' {
				if side == editor.DiffNew && newBuf == bufLine0 {
					return newFile, true
				}
				newBuf++
				newFile++
			}
		}
	}
	return 0, false
}

func prDiffSideFromString(side string) editor.DiffSide {
	if side == "LEFT" {
		return editor.DiffOld
	}
	return editor.DiffNew
}

func prStringFromDiffSide(side editor.DiffSide) string {
	if side == editor.DiffOld {
		return "LEFT"
	}
	return "RIGHT"
}

func prThreadAnnotationHeight(v *pullRequestReview, t github.Thread) float32 {
	if !v.expanded[t.ID] {
		return 46
	}
	h := float32(58)
	if t.IsOutdated && len(t.Comments) > 0 && t.Comments[0].OriginalDiffHunk != "" {
		h += 88
	}
	for _, m := range t.Comments {
		lines := max(1, strings.Count(m.Body, "\n")+1+len(m.Body)/72)
		h += float32(28 + lines*18)
	}
	h += 42 // inline reply row
	return min(h, 460)
}

func (a *App) ensurePRFileDiff(v *pullRequestReview, f *reviewFile) (*editor.DiffState, map[string]bool) {
	matched := map[string]bool{}
	if f == nil || f.Binary || len(f.Hunks) == 0 {
		return nil, matched
	}
	if f.diff == nil {
		d := &editor.DiffState{Theme: a.edTheme}
		a.setDiffPatch(d, f.FilePatch, false)
		a.applyDiffPrefs(d)
		if patchHunkLarge(f.FilePatch) {
			d.Inline = editor.DiffInlineNone
		}
		d.Editable = false
		d.LineSelection = true
		f.diff = d
	}
	d := f.diff
	d.Editable = false
	d.LineSelection = true

	filePath := f.path
	filePatch := f.FilePatch
	selectAnchor := func(r editor.DiffLineRange) {
		if sel, ok := d.SelectedLines(); ok && sel.Side == r.Side && r.Start >= sel.Start && r.End <= sel.End {
			r = sel
		}
		endLine, ok := patchBufLineToFileLine(filePatch, r.Side, r.End)
		if !ok {
			return
		}
		startLine := 0
		if r.Start < r.End {
			if sl, ok2 := patchBufLineToFileLine(filePatch, r.Side, r.Start); ok2 && sl < endLine {
				startLine = sl
			}
		}
		anchor := github.Draft{Path: filePath, Side: prStringFromDiffSide(r.Side), StartLine: startLine, Line: endLine}
		if v.anchor != anchor && v.note != "" {
			v.msg = prText("prDiffFinishDraft")
			v.refreshView()
			return
		}
		v.selected = filePath
		v.anchor = anchor
		v.editingDraftID = ""
		v.setNote("")
		v.refreshView()
	}
	if v.stack.overviewMode {
		d.OnGutterButton = nil
	} else {
		d.OnGutterButton = selectAnchor
	}
	d.OnLineSelection = nil

	var anns []editor.DiffAnnotation
	threadByKey := map[string]github.Thread{}
	draftByKey := map[string]reviewstate.Draft{}

	if !v.stack.overviewMode && v.review != nil && v.commitIndex == 0 {
		for _, t := range v.review.Threads {
			if t.Path != f.path || t.IsOutdated || (v.scope != 0 && t.DiffSide != "RIGHT") {
				continue
			}
			side := prDiffSideFromString(t.DiffSide)
			bufLine, ok := patchFileLineToBufLine(f.FilePatch, side, t.Line)
			if !ok {
				continue
			}
			key := "thread:" + t.ID
			threadByKey[key] = t
			anns = append(anns, editor.DiffAnnotation{
				Side:   side,
				Line:   bufLine,
				Height: prThreadAnnotationHeight(v, t),
				Key:    key,
			})
			matched[t.ID] = true
		}
		for _, dr := range v.state.Drafts {
			if dr.Path != f.path || dr.HeadSHA != v.review.HeadSHA || (v.scope != 0 && dr.Side != "RIGHT") {
				continue
			}
			side := prDiffSideFromString(dr.Side)
			bufLine, ok := patchFileLineToBufLine(f.FilePatch, side, dr.Line)
			if !ok {
				continue
			}
			key := "draft:" + dr.ID
			draftByKey[key] = dr
			anns = append(anns, editor.DiffAnnotation{
				Side:   side,
				Line:   bufLine,
				Height: 42,
				Key:    key,
			})
		}
	}
	d.RenderAnnotation = func(ann editor.DiffAnnotation) {
		key, _ := ann.Key.(string)
		ui.DynamicOn(v.revisionSignal().Get, func(uint64) {
			if strings.HasPrefix(key, "thread:") {
				id := strings.TrimPrefix(key, "thread:")
				for _, cur := range v.review.Threads {
					if cur.ID == id {
						a.prDiffThread(v, cur)
						return
					}
				}
				if t, ok := threadByKey[key]; ok {
					a.prDiffThread(v, t)
				}
				return
			}
			if strings.HasPrefix(key, "draft:") {
				id := strings.TrimPrefix(key, "draft:")
				for _, cur := range v.state.Drafts {
					if cur.ID == id {
						a.prInlineDraftCard(v, cur)
						return
					}
				}
				if dr, ok := draftByKey[key]; ok {
					a.prInlineDraftCard(v, dr)
				}
			}
		})
	}
	if !diffAnnotationsEqual(d.Annotations, anns) {
		d.Annotations = anns
		d.Refresh()
	}
	return d, matched
}

func (a *App) prInlineDraftCard(v *pullRequestReview, dr reviewstate.Draft) {
	p := colors()
	ui.Row().Style(style.Width(style.Fill), style.Padding(6, 12), style.Gap(8), style.Align(style.Center), style.Background(p.InfoBg), style.Radius(6)).Children(func() {
		ui.Text(prText("prDiffDraft")).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(style.Palette.Accent), style.SingleLine(true))
		ui.Text(dr.Body).Style(style.FontSize(12), style.Grow(1), style.MinWidth(0))
		ui.Button(locales.MsgEdit()).Style(style.FontSize(11), style.Height(20), style.Padding(0, 6)).OnClick(func() {
			v.mutate(func() {
				v.editingDraftID = dr.ID
				v.anchor = github.Draft{Path: dr.Path, StartLine: dr.StartLine, Line: dr.Line, Side: dr.Side}
				v.setNote(dr.Body)
			})
		})
	})
}

func (a *App) prFiles(g *group, v *pullRequestReview) {
	if v.review == nil {
		return
	}
	files := v.activeFiles()
	if len(files) == 0 {
		ui.Text(prText("prDiffEmpty"))
		return
	}
	if v.shown == 0 {
		v.shown = prDiffFilesAtOnce
	}
	if v.jump != "" {
		v.revealPath(v.jump)
	}
	if v.singleFile {
		idx := v.activeFileIndex()
		if idx < 0 {
			return
		}
		a.prSingleFileView(g, v, idx)
		return
	}
	inScopePaths := make(map[string]bool, len(files))
	for _, f := range files {
		inScopePaths[f.path] = true
	}
	vis := v.visibleIndices()
	matched := map[string]bool{}
	rendered := 0
	for _, i := range vis {
		if rendered >= v.shown {
			rest := len(vis) - rendered
			ui.Button(branchDiffMoreFiles(rest)).Style(style.FontSize(12)).OnClick(func() {
				v.mutate(func() { v.shown += prDiffFilesAtOnce })
			})
			break
		}
		rendered++
		fileMatched := a.prFileCard(g, v, &files[i], false)
		for id := range fileMatched {
			matched[id] = true
		}
	}
	if !v.stack.overviewMode && v.review != nil && v.commitIndex == 0 {
		for _, t := range v.review.Threads {
			if !matched[t.ID] && !inScopePaths[t.Path] {
				ui.Textf("%s:%d · %s", t.Path, max(t.Line, t.OriginalLine), prText("prDiffOutside")).Style(style.TextColor(mutedColor))
				a.prDiffThread(v, t)
			}
		}
	}
}

func (a *App) prSingleFileView(g *group, v *pullRequestReview, idx int) {
	files := v.activeFiles()
	f := &files[idx]
	vis := v.visibleIndices()
	if len(vis) == 0 {
		for i := range files {
			vis = append(vis, i)
		}
	}
	visPos := 0
	for i, fi := range vis {
		if fi == idx {
			visPos = i
			break
		}
	}
	p := colors()
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Height(30), style.Padding(0, 10), style.Gap(8), style.Align(style.Center), style.Background(p.Card), style.BorderColor(p.Separator), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			glyphButton(icons.Back, locales.MsgPreviousFile(), locales.MsgPreviousFile(), false, len(vis) <= 1).OnClick(func() {
				prev := vis[(visPos-1+len(vis))%len(vis)]
				v.mutate(func() { v.revealPath(files[prev].path) })
			})
			ui.Textf("%d / %d", visPos+1, len(vis)).Style(style.FontSize(11), style.TextColor(mutedColor), style.SingleLine(true))
			glyphButton(icons.Forward, locales.MsgNextFile(), locales.MsgNextFile(), false, len(vis) <= 1).OnClick(func() {
				next := vis[(visPos+1)%len(vis)]
				v.mutate(func() { v.revealPath(files[next].path) })
			})
			fileIcon(filepath.Base(f.path), 14)
			ui.Text(f.path).Style(style.FontSize(12), style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).TruncateMiddle()
			ui.Box().Style(style.Grow(1))
			ui.Textf("+%d  −%d", f.adds, f.dels).Style(style.Font("monospace"), style.FontSize(11))
			key := v.viewKey(f.path)
			viewed := ui.NewSignal(v.state.Viewed[key] == f.fingerprint)
			ui.Checkbox(viewed, prText("prDiffViewed")).Key("pr-single-viewed:" + f.path).OnChange(func() {
				a.setPRFileViewed(v, *f, viewed.Get(), true)
			})
		})
		d, matched := a.ensurePRFileDiff(v, f)
		if d != nil {
			d.FitContent = false
			if a.diffChangesHidden(d) {
				a.hiddenWhitespaceDiff()
			} else {
				editor.DiffView(d).Key("pr-single-diff:"+f.path).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0))
			}
		} else {
			key := "prDiffNoText"
			if f.Binary {
				key = "prDiffBinary"
			}
			ui.Text(prText(key)).Style(style.Padding(12))
		}
		if !v.stack.overviewMode && v.review != nil && v.commitIndex == 0 {
			for _, t := range v.review.Threads {
				if t.Path == f.path && !matched[t.ID] {
					ui.Textf("%s:%d · %s", t.Path, max(t.Line, t.OriginalLine), prText("prDiffOutside")).Style(style.Padding(4, 12), style.TextColor(mutedColor))
					a.prDiffThread(v, t)
				}
			}
		}
	})
}

func (a *App) prFileCard(g *group, v *pullRequestReview, f *reviewFile, single bool) map[string]bool {
	matched := map[string]bool{}
	font := a.cfg.FontFamily
	if font == "" {
		font = "monospace"
	}
	folded := "\x00fold:" + f.path
	a.activityRegion(ui.Column().Key(f.path), a.reviewActivityPath(v, f.path), true).Style(style.Width(style.Fill), style.BorderWidth(1), style.BorderColor(hairlineColor)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Background(toolbarColor), style.Align(style.Center), style.Padding(9, 12), style.Gap(8)).Children(func() {
			turn := float32(90)
			if v.expanded[folded] {
				turn = 0
			}
			ui.ButtonBase().Style(style.Width(20), style.Height(20), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				symbolIcon(icons.Chevron, 10, colors().Muted).Style(style.Rotate(turn))
			}).Label(prText("prDiffFold")).OnClick(func() {
				v.mutate(func() {
					if v.expanded == nil {
						v.expanded = map[string]bool{}
					}
					v.expanded[folded] = !v.expanded[folded]
				})
			})
			name := f.path
			if f.OldName != "" && f.NewName != "" && f.OldName != f.NewName {
				name = f.OldName + " → " + f.NewName
			}
			title := ui.Text(name).Style(style.Font(font), style.FontSize(14), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0)).Tooltip(name)
			ui.Textf("+%d  −%d", f.adds, f.dels).Style(style.Font("monospace"), style.FontSize(11))
			if v.jump == f.path {
				title.ScrollIntoView(ui.ScrollIntoViewOptions{})
				v.jump = ""
			}
			key := v.viewKey(f.path)
			viewed := ui.NewSignal(v.state.Viewed[key] == f.fingerprint)
			ui.Checkbox(viewed, prText("prDiffViewed")).OnChange(func() {
				a.setPRFileViewed(v, *f, viewed.Get(), false)
			})
		})
		if v.expanded[folded] {
			return
		}
		if len(f.Hunks) == 0 || f.Binary {
			key := "prDiffNoText"
			if f.Binary {
				key = "prDiffBinary"
			}
			ui.Text(prText(key)).Style(style.Padding(6, 12))
		} else {
			d, fileMatched := a.ensurePRFileDiff(v, f)
			for id := range fileMatched {
				matched[id] = true
			}
			if d != nil {
				if a.diffChangesHidden(d) {
					a.hiddenWhitespaceDiff()
				} else {
					d.FitContent = !single && !patchHunkLarge(f.FilePatch)
					embeddedPatchDiffView(d)
				}
			}
		}
		if !v.stack.overviewMode && v.review != nil && v.commitIndex == 0 {
			for _, t := range v.review.Threads {
				if t.Path == f.path && !matched[t.ID] {
					matched[t.ID] = true
					ui.Textf("%s:%d · %s", t.Path, max(t.Line, t.OriginalLine), prText("prDiffOutside")).Style(style.Padding(4, 12), style.TextColor(mutedColor))
					a.prDiffThread(v, t)
				}
			}
		}
	})
	return matched
}

func (a *App) prDiffThread(v *pullRequestReview, t github.Thread) {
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
		ui.Column().Style(style.Width(style.Fill), style.MaxWidth(760), style.Radius(6), style.BorderWidth(1), style.BorderColor(p.Separator), style.Background(p.Editor)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Padding(0, 8), style.Align(style.Center)).Children(func() {
				h := ui.ButtonBase().Key("discussion").Style(style.Direction(style.Horizontal), style.Grow(1), style.MinWidth(0), style.Height(31), style.Gap(7), style.Padding(0, 4), style.Align(style.Center), style.Justify(style.Start)).Label(label).Tooltip(label)
				h.Children(func() {
					turn := float32(0)
					if open {
						turn = 90
					}
					symbolIcon(icons.Chevron, 9, p.Muted).Style(style.Rotate(turn))
					if len(t.Comments) > 0 {
						m := t.Comments[0]
						a.personAvatar(m.Author.Login, "", 16)
						ui.Text(m.Author.Login).Style(style.FontSize(12), style.FontWeight(600), style.SingleLine(true))
						if !open {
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
					if !open && len(t.Comments) > 1 {
						ui.Box().Style(style.Grow(1))
						ui.Textf("%s · %d", prText("prDiffReplies"), len(t.Comments)-1).Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
					}
				})
				if v.jumpThread == t.ID {
					h.ScrollIntoView(ui.ScrollIntoViewOptions{})
					v.jumpThread = ""
				}
				h.OnClick(func() {
					v.mutate(func() {
						if v.expanded == nil {
							v.expanded = map[string]bool{}
						}
						v.expanded[t.ID] = !open
						v.confirmThread = ""
					})
				})
				if open {
					a.prThreadAction(v, t)
				}
			})
			if !open {
				return
			}
			if t.IsOutdated && len(t.Comments) > 0 {
				lines := strings.Split(t.Comments[0].OriginalDiffHunk, "\n")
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
			if v.review != nil && v.review.State == "OPEN" {
				if v.replyDrafts == nil {
					v.replyDrafts = map[string]string{}
				}
				replySig := v.replySignal(t.ID)
				ui.Row().Style(style.Width(style.Fill), style.Padding(4, 14, 8, 14), style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.TextInput(replySig).OnChange(func() { v.replyDrafts[t.ID] = replySig.Get() }).Placeholder(locales.MsgReplyHint()).Label(locales.MsgReplyHint()).Style(style.Grow(1), style.Height(26))
					ui.Button(locales.MsgReply()).Style(style.FontSize(11), style.Height(26), style.Padding(0, 10)).Disabled(func() bool { return strings.TrimSpace(replySig.Get()) == "" || v.busy }).OnClick(func() {
						a.replyPRThread(v, t, v.replyDrafts[t.ID])
					})
				})
			}
		})
	})
}

func (a *App) prThreadAction(v *pullRequestReview, t github.Thread) {
	act := prText("prDiffResolve")
	if t.IsResolved {
		act = prText("prDiffReopen")
	}
	if v.confirmThread == t.ID {
		ui.Button(prText("prDiffConfirm") + " · " + act).Style(style.FontSize(11)).OnClick(func() {
			v.mutate(func() { v.confirmThread = "" })
			a.setPRResolved(v, t)
		})
		ui.Button(prText("prDiffCancel")).Style(style.FontSize(11)).OnClick(func() {
			v.mutate(func() { v.confirmThread = "" })
		})
		return
	}
	btn := ui.ButtonBase().Style(style.Direction(style.Horizontal), style.Height(24), style.Gap(4), style.Align(style.Center), style.Padding(0, 6), style.Radius(4)).Label(act)
	btn.Style(hoverBackground(pillColor))
	btn.Children(func() {
		if !t.IsResolved {
			symbolIcon(icons.Check, 11, colors().Muted)
		}
		ui.Text(act).Style(style.FontSize(11), style.TextColor(mutedColor))
	})
	btn.OnClick(func() { v.mutate(func() { v.confirmThread = t.ID }) })
}
