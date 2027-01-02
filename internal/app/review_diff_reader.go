package app

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"see/internal/github"
	"see/internal/reviewstate"
	"see/locales"
)

func isOneSidedPatch(p editor.FilePatch) bool {
	return p.OldName == "" || p.NewName == ""
}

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
		return 48
	}
	h := float32(60)
	if t.IsOutdated && len(t.Comments) > 0 && t.Comments[0].OriginalDiffHunk != "" {
		h += 88
	}
	bodyH := float32(0)
	for _, m := range t.Comments {
		lines := max(1, strings.Count(m.Body, "\n")+1+len(m.Body)/68)
		bodyH += float32(30 + lines*19)
	}
	h += min(bodyH, 280)
	if v.review != nil && strings.EqualFold(v.review.State, "OPEN") {
		h += 46
	}
	return min(h, 460)
}

func (a *App) applyPRFileDiffLayout(d *editor.DiffState, p editor.FilePatch) {
	if d == nil {
		return
	}
	a.applyDiffPrefs(d)
	// Purely added or purely deleted files have no counterpart lines to compare
	// side-by-side; in Auto layout mode, unified rendering avoids a dead 50%
	// empty pane while preserving explicit Split/Unified overrides.
	if a.diffLayoutMode() == "auto" && isOneSidedPatch(p) {
		d.Layout = editor.DiffUnified
	}
}

func (a *App) ensurePRFileDiff(v *pullRequestReview, f *reviewFile) (*editor.DiffState, map[string]bool) {
	matched := map[string]bool{}
	if f == nil || f.Binary || len(f.Hunks) == 0 {
		return nil, matched
	}
	if f.diff == nil {
		d := &editor.DiffState{Theme: a.edTheme}
		a.setDiffPatch(d, f.FilePatch, false)
		a.applyPRFileDiffLayout(d, f.FilePatch)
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

	// Visually highlight the active draft composer anchor line range inside the diff.
	if v.anchor.Path == f.path && v.anchor.Line > 0 {
		side := prDiffSideFromString(v.anchor.Side)
		if endBuf, ok := patchFileLineToBufLine(f.FilePatch, side, v.anchor.Line); ok {
			startBuf := endBuf
			if v.anchor.StartLine > 0 && v.anchor.StartLine < v.anchor.Line {
				if sb, ok2 := patchFileLineToBufLine(f.FilePatch, side, v.anchor.StartLine); ok2 && sb <= endBuf {
					startBuf = sb
				}
			}
			d.SetExtraSelectedLines([]editor.DiffLineRange{{Side: side, Start: startBuf, End: endBuf}})
		} else {
			d.SetExtraSelectedLines(nil)
		}
	} else {
		d.SetExtraSelectedLines(nil)
	}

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
		v.refreshNav()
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
			if v.jumpThread == t.ID && !d.FitContent {
				d.SetScrollY(max(0, d.LineTop(side, bufLine)-80))
			}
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
				Height: 46,
				Key:    key,
			})
			if v.jumpDraft == dr.ID && !d.FitContent {
				d.SetScrollY(max(0, d.LineTop(side, bufLine)-80))
			}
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
	card := ui.Row().Key("inline-draft:"+dr.ID).Style(
		style.Width(style.Fill), style.Padding(5, 16, 5, 34), style.Align(style.Center),
	)
	if v.jumpDraft == dr.ID {
		card.ScrollIntoView(ui.ScrollIntoViewOptions{Align: style.Center})
		v.jumpDraft = ""
	}
	card.Children(func() {
		ui.Row().Style(
			style.Width(style.Fill), style.MaxWidth(820), style.Height(34),
			style.Padding(0, 10), style.Gap(8), style.Align(style.Center),
			style.Background(p.InfoBg), style.Radius(7),
			style.BorderWidth(1), style.BorderColor(style.Palette.Accent.Alpha(0.28)),
		).Children(func() {
			ui.Text(prText("prDiffDraft")).Style(
				style.FontSize(10.5), style.FontWeight(style.Bold),
				style.TextColor(style.Palette.Accent), style.SingleLine(true), style.NoShrink(true),
			)
			ui.Text(strings.Join(strings.Fields(dr.Body), " ")).Style(
				style.FontSize(12), style.TextColor(p.Text),
				style.Grow(1), style.Shrink(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"),
			)
			ui.Button(locales.MsgEdit()).Style(style.FontSize(11), style.Height(22), style.Padding(0, 8), style.Radius(5), style.NoShrink(true)).OnClick(func() {
				a.editPRDraft(v, dr)
			})
			ui.Button(prText("prRemove")).Style(style.FontSize(11), style.Height(22), style.Padding(0, 8), style.Radius(5), style.NoShrink(true)).OnClick(func() {
				v.mutate(func() {
					for i := range v.state.Drafts {
						if v.state.Drafts[i].ID == dr.ID {
							v.state.Drafts = append(v.state.Drafts[:i], v.state.Drafts[i+1:]...)
							a.savePRReviewState(v)
							break
						}
					}
				})
			})
		})
	})
}

func (a *App) prFiles(g *group, v *pullRequestReview) {
	p := colors()
	if v.review == nil && !v.stack.overviewMode {
		return
	}
	files := v.activeFiles()
	if len(files) == 0 {
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Padding(48, 20), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
			symbolIcon(icons.Diff, 26, p.Dim)
			ui.Text(prText("prDiffEmpty")).Style(style.FontSize(13), style.TextColor(p.Muted))
		})
		return
	}
	if v.shown == 0 {
		v.shown = prDiffFilesAtOnce
	}
	if v.jump != "" && v.jumpThread == "" && v.jumpDraft == "" && v.jumpHunkFile == "" {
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
	if len(vis) == 0 && v.unviewedOnly {
		ui.Column().Style(style.Width(style.Fill), style.Padding(48, 20), style.Align(style.Center), style.Justify(style.Center), style.Gap(10)).Children(func() {
			symbolIcon(icons.CheckCircle, 28, a.gitStatusColor('A'))
			ui.Text(prText("prViewed")).Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(p.Text))
			ui.Button(locales.MsgAllFilesMode()).Style(style.Height(26), style.FontSize(12), style.Padding(0, 14), style.Radius(6)).OnClick(func() {
				v.unviewedOnly = false
				v.navTree = nil
				v.refreshNav()
				v.refreshView()
			})
		})
		return
	}
	matched := map[string]bool{}
	rendered := 0
	for _, i := range vis {
		if rendered >= v.shown {
			rest := len(vis) - rendered
			ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(4, 0)).Children(func() {
				ui.Button(branchDiffMoreFiles(rest)).Style(style.Height(28), style.FontSize(12), style.Padding(0, 16), style.Radius(7)).OnClick(func() {
					v.mutate(func() { v.shown += prDiffFilesAtOnce })
				})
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
				ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
					ui.Textf("%s:%d · %s", t.Path, max(t.Line, t.OriginalLine), prText("prDiffOutside")).Style(style.FontSize(11.5), style.TextColor(mutedColor), style.Padding(4, 12, 0, 12))
					a.prDiffThread(v, t)
				})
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
		ui.Row().Style(
			style.Width(style.Fill), style.Height(34), style.Padding(0, 12), style.Gap(8),
			style.Align(style.Center), style.Background(p.Sidebar),
			style.BorderColor(p.Hairline), style.BorderWidth(0, 0, 1, 0),
		).Children(func() {
			glyphButton(icons.Back, locales.MsgPreviousFile(), locales.MsgPreviousFile(), false, len(vis) <= 1).OnClick(func() {
				prev := vis[(visPos-1+len(vis))%len(vis)]
				a.jumpToPRFile(v, files[prev].path)
			})
			ui.Textf("%d / %d", visPos+1, len(vis)).Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(mutedColor), style.SingleLine(true), style.NoShrink(true))
			glyphButton(icons.Forward, locales.MsgNextFile(), locales.MsgNextFile(), false, len(vis) <= 1).OnClick(func() {
				next := vis[(visPos+1)%len(vis)]
				a.jumpToPRFile(v, files[next].path)
			})
			fileIcon(filepath.Base(f.path), 14)
			name := filepath.ToSlash(f.path)
			if f.OldName != "" && f.NewName != "" && f.OldName != f.NewName {
				name = filepath.ToSlash(f.OldName) + " → " + filepath.ToSlash(f.NewName)
			}
			ui.Text(name).Style(
				style.FontSize(12.5), style.FontWeight(600),
				style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1),
			).TruncateMiddle().Tooltip(name)
			ui.Box().Style(style.Grow(1))
			ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				ui.Textf("+%d", f.adds).Style(style.FontSize(11.5), style.FontWeight(500), style.FontFeatures("tnum"), style.TextColor(a.gitStatusColor('A')), style.SingleLine(true))
				ui.Textf("−%d", f.dels).Style(style.FontSize(11.5), style.FontWeight(500), style.FontFeatures("tnum"), style.TextColor(a.gitStatusColor('D')), style.SingleLine(true))
			})
			glyphButton(icons.Copy, prText("prCopyPath"), prText("prCopyPath"), false, false).OnClick(func() {
				a.copyText(f.path)
			})
			if !v.externalRepo && v.root != "" && a.workspaceTrusted() {
				glyphButton(icons.GitOpen, locales.CommandJumpToSource(), locales.CommandJumpToSource(), false, false).OnClick(func() {
					a.jumpToPRFileSource(g, v, f)
				})
			}
			viewed := ui.NewSignal(v.isFileViewed(*f))
			ui.Checkbox(viewed, prText("prDiffViewed")).Key("pr-single-viewed:"+f.path).Style(style.FontSize(11.5), style.NoShrink(true)).OnChange(func() {
				a.setPRFileViewed(v, *f, viewed.Get(), true)
			})
		})
		d, matched := a.ensurePRFileDiff(v, f)
		v.jump = ""
		v.jumpHunkFile = ""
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
			ui.Text(prText(key)).Style(style.FontSize(12), style.TextColor(mutedColor), style.Padding(14, 16))
		}
		if !v.stack.overviewMode && v.review != nil && v.commitIndex == 0 {
			for _, t := range v.review.Threads {
				if t.Path == f.path && !matched[t.ID] {
					ui.Textf("%s:%d · %s", t.Path, max(t.Line, t.OriginalLine), prText("prDiffOutside")).Style(style.FontSize(11.5), style.Padding(6, 14, 0, 14), style.TextColor(mutedColor))
					a.prDiffThread(v, t)
				}
			}
		}
	})
}

func (a *App) jumpToPRFileSource(g *group, v *pullRequestReview, f *reviewFile) bool {
	if v == nil || f == nil || v.externalRepo || !a.workspaceTrusted() || filepath.IsAbs(f.path) {
		return false
	}
	root := v.root
	if root == "" {
		root = a.git.root
	}
	if root == "" {
		root = a.root
	}
	line0 := 0
	if f.diff != nil {
		if fl, ok := patchBufLineToFileLine(f.FilePatch, editor.DiffNew, diffTargetLine(f.diff)); ok {
			line0 = max(0, fl-1)
		}
	} else if len(f.Hunks) > 0 {
		line0 = max(0, f.Hunks[0].NewStart-1)
	}
	return a.jumpToSourcePath(g, root, f.path, line0)
}

func (a *App) prFileCard(g *group, v *pullRequestReview, f *reviewFile, single bool) map[string]bool {
	matched := map[string]bool{}
	p := colors()
	foldedKey := "\x00fold:" + f.path
	isFolded := v.expanded[foldedKey]
	isViewed := v.isFileViewed(*f)
	isActive := v.selected == f.path

	borderCol := p.Separator
	if isActive {
		borderCol = style.Palette.Accent.Alpha(0.45)
	}
	card := a.activityRegion(ui.Column().Key(f.path), a.reviewActivityPath(v, f.path), true).Style(
		style.Width(style.Fill), style.Radius(8), style.Overflow(style.Clip),
		style.BorderWidth(1), style.BorderColor(borderCol), style.Background(p.Editor),
	)
	if v.jump == f.path && v.jumpThread == "" && v.jumpDraft == "" && v.jumpHunkFile == "" {
		card.ScrollIntoView(ui.ScrollIntoViewOptions{Align: style.Start})
		v.jump = ""
	}

	card.Children(func() {
		headerStyle := style.Of(
			style.Width(style.Fill), style.Height(35), style.Background(p.Sidebar),
			style.Align(style.Center), style.Padding(0, 12, 0, 8), style.Gap(7),
		)
		if !isFolded {
			headerStyle = style.Of(headerStyle, style.BorderWidth(0, 0, 1, 0), style.BorderColor(p.Hairline))
		}
		ui.Row().Style(headerStyle).Children(func() {
			turn := float32(90)
			if isFolded {
				turn = 0
			}
			foldBtn := ui.ButtonBase().Style(
				style.Width(22), style.Height(22), style.Radius(5),
				style.Align(style.Center), style.Justify(style.Center),
				style.NoShrink(true), style.Hover(style.Background(p.Pill)),
			).Label(prText("prDiffFold")).Tooltip(prText("prDiffFold"))
			foldBtn.Children(func() {
				symbolIcon(icons.Chevron, 9.5, p.Muted).Style(style.Rotate(turn))
			})
			foldBtn.OnClick(func() {
				v.mutate(func() {
					if v.expanded == nil {
						v.expanded = map[string]bool{}
					}
					v.selected = f.path
					v.expanded[foldedKey] = !v.expanded[foldedKey]
				})
				v.refreshNav()
			})

			fileIcon(filepath.Base(f.path), 14)

			name := filepath.ToSlash(f.path)
			if f.OldName != "" && f.NewName != "" && f.OldName != f.NewName {
				name = filepath.ToSlash(f.OldName) + " → " + filepath.ToSlash(f.NewName)
			}
			nameCol := p.Text
			if isViewed {
				nameCol = p.Muted
			}
			pathBtn := ui.ButtonBase().Label(name).Tooltip(name).Style(
				style.Direction(style.Horizontal), style.Grow(1), style.Shrink(1), style.MinWidth(0),
				style.Align(style.Center), style.Justify(style.Start), style.Gap(6),
			)
			pathBtn.Children(func() {
				ui.Text(name).Style(
					style.FontSize(12.5), style.FontWeight(600), style.TextColor(nameCol),
					style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1),
				).TruncateMiddle()

				status := prFileStatusByte(*f)
				if status != 'M' {
					stCol := a.gitStatusColor(status)
					ui.Row().Style(
						style.Height(18), style.Padding(0, 5), style.Radius(4),
						style.Background(stCol.Alpha(0.14)), style.Align(style.Center), style.NoShrink(true),
					).Children(func() {
						ui.Text(string(status)).Style(style.FontSize(10), style.FontWeight(700), style.TextColor(stCol), style.SingleLine(true))
					})
				}
				if prs := v.fileStackPRs(f.path); len(prs) > 0 {
					label := fmt.Sprintf("#%d", prs[0])
					if len(prs) > 1 {
						label = fmt.Sprintf("#%d+%d", prs[0], len(prs)-1)
					}
					ui.Row().Style(
						style.Height(18), style.Padding(0, 6), style.Radius(4),
						style.Background(p.Card), style.BorderWidth(1), style.BorderColor(p.Hairline),
						style.Align(style.Center), style.NoShrink(true),
					).Children(func() {
						ui.Text(label).Style(style.FontSize(10), style.FontFeatures("tnum"), style.TextColor(p.Muted), style.SingleLine(true))
					})
				}
			})
			pathBtn.OnClick(func() {
				v.mutate(func() {
					v.selected = f.path
					if isFolded {
						v.expanded[foldedKey] = false
					}
				})
				v.refreshNav()
			})

			ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				ui.Textf("+%d", f.adds).Style(style.FontSize(11.5), style.FontWeight(500), style.FontFeatures("tnum"), style.TextColor(a.gitStatusColor('A')), style.SingleLine(true))
				ui.Textf("−%d", f.dels).Style(style.FontSize(11.5), style.FontWeight(500), style.FontFeatures("tnum"), style.TextColor(a.gitStatusColor('D')), style.SingleLine(true))
			})

			glyphButton(icons.Copy, prText("prCopyPath"), prText("prCopyPath"), false, false).OnClick(func() {
				a.copyText(f.path)
			})
			if !v.externalRepo && v.root != "" && a.workspaceTrusted() {
				glyphButton(icons.GitOpen, locales.CommandJumpToSource(), locales.CommandJumpToSource(), false, false).OnClick(func() {
					a.jumpToPRFileSource(g, v, f)
				})
			}

			viewed := ui.NewSignal(isViewed)
			ui.Checkbox(viewed, prText("prDiffViewed")).Style(style.FontSize(11.5), style.NoShrink(true)).OnChange(func() {
				a.setPRFileViewed(v, *f, viewed.Get(), false)
			})
		})

		if isFolded {
			return
		}
		if len(f.Hunks) == 0 || f.Binary {
			key := "prDiffNoText"
			if f.Binary {
				key = "prDiffBinary"
			}
			ui.Text(prText(key)).Style(style.FontSize(12), style.TextColor(p.Muted), style.Padding(10, 14))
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
					if d.FitContent && v.jumpHunkFile == f.path {
						hunks := d.Hunks()
						top := float32(0)
						if v.jumpHunkIdx >= 0 && v.jumpHunkIdx < len(hunks) {
							hk := hunks[v.jumpHunkIdx]
							top = float32(d.LineTop(editor.DiffNew, hk.NewStart))
						}
						v.jumpHunkFile = ""
						ui.Column().Style(style.Position(style.Relative), style.Width(style.Fill)).Children(func() {
							embeddedPatchDiffView(d)
							anchor := ui.Box().Style(
								style.Position(style.Absolute), style.Left(0), style.Top(max(0, top-24)),
								style.Width(1), style.Height(32),
							).PassThrough(true)
							anchor.ScrollIntoView(ui.ScrollIntoViewOptions{Align: style.Center})
						})
					} else {
						if v.jumpHunkFile == f.path {
							v.jumpHunkFile = ""
						}
						embeddedPatchDiffView(d)
					}
				}
			}
		}
		if !v.stack.overviewMode && v.review != nil && v.commitIndex == 0 {
			for _, t := range v.review.Threads {
				if t.Path == f.path && !matched[t.ID] {
					matched[t.ID] = true
					ui.Column().Style(style.Width(style.Fill), style.BorderWidth(1, 0, 0, 0), style.BorderColor(p.Hairline), style.Padding(4, 0)).Children(func() {
						ui.Textf("%s:%d · %s", t.Path, max(t.Line, t.OriginalLine), prText("prDiffOutside")).Style(style.FontSize(11.5), style.Padding(4, 16, 0, 34), style.TextColor(mutedColor))
						a.prDiffThread(v, t)
					})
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

	edgeCol := style.Palette.Accent.Alpha(0.35)
	if t.IsResolved {
		edgeCol = p.Separator
	} else if t.IsOutdated {
		edgeCol = prWarningColor().Alpha(0.45)
	}

	outer := ui.Column().Key(t.ID).Style(style.Width(style.Fill), style.Padding(6, 16, 6, 34))
	if v.jumpThread == t.ID {
		outer.ScrollIntoView(ui.ScrollIntoViewOptions{Align: style.Center})
		v.jumpThread = ""
	}

	outer.Children(func() {
		ui.Column().Style(
			style.Width(style.Fill), style.MaxWidth(820), style.Radius(8), style.Overflow(style.Clip),
			style.BorderWidth(1), style.BorderColor(edgeCol), style.Background(p.Editor),
		).Children(func() {
			hdrStyle := style.Of(style.Width(style.Fill), style.Height(34), style.Padding(0, 8), style.Gap(6), style.Align(style.Center), style.Background(p.Card))
			if open {
				hdrStyle = style.Of(hdrStyle, style.BorderWidth(0, 0, 1, 0), style.BorderColor(p.Hairline))
			}
			ui.Row().Style(hdrStyle).Children(func() {
				h := ui.ButtonBase().Key("discussion").Style(
					style.Direction(style.Horizontal), style.Grow(1), style.Shrink(1), style.MinWidth(0),
					style.Height(28), style.Gap(7), style.Padding(0, 4), style.Radius(5),
					style.Align(style.Center), style.Justify(style.Start),
				).Label(label).Tooltip(label)
				h.Children(func() {
					turn := float32(0)
					if open {
						turn = 90
					}
					symbolIcon(icons.Chevron, 9, p.Muted).Style(style.Rotate(turn))
					if len(t.Comments) > 0 {
						m := t.Comments[0]
						a.personAvatar(m.Author.Login, "", 16)
						ui.Text(m.Author.Login).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Text), style.SingleLine(true), style.NoShrink(true))
						if !open {
							ui.Text(strings.Join(strings.Fields(m.Body), " ")).Style(
								style.FontSize(12), style.TextColor(p.Muted),
								style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1),
							)
						}
					} else {
						ui.Text(label).Style(style.FontSize(12), style.TextColor(p.Text))
					}
					if t.IsOutdated {
						ui.Row().Style(style.Height(18), style.Padding(0, 6), style.Radius(4), style.Background(prWarningColor().Alpha(0.14)), style.Align(style.Center), style.NoShrink(true)).Children(func() {
							ui.Text(prText("prDiffOutdated")).Style(style.FontSize(10), style.FontWeight(600), style.TextColor(prWarningColor()), style.SingleLine(true))
						})
					}
					if t.IsResolved {
						ui.Row().Style(style.Height(18), style.Padding(0, 6), style.Radius(4), style.Background(p.Pill), style.Align(style.Center), style.NoShrink(true)).Children(func() {
							ui.Text(prText("prDiffResolved")).Style(style.FontSize(10), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
						})
					}
					if !open && len(t.Comments) > 1 {
						ui.Box().Style(style.Grow(1))
						ui.Textf("%s · %d", prText("prDiffReplies"), len(t.Comments)-1).Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(p.Muted), style.SingleLine(true), style.NoShrink(true))
					}
				})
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
			if t.IsOutdated && len(t.Comments) > 0 && t.Comments[0].OriginalDiffHunk != "" {
				lines := strings.Split(t.Comments[0].OriginalDiffHunk, "\n")
				ui.Box().Style(style.Width(style.Fill), style.Padding(6, 12), style.Background(p.Sidebar), style.BorderWidth(0, 0, 1, 0), style.BorderColor(p.Hairline)).Children(func() {
					ui.Text(strings.Join(lines[max(0, len(lines)-8):], "\n")).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(p.Muted))
				})
			}
			// Scrollable comment stack prevents long threads from clipping inside fixed-height DiffAnnotations.
			ui.ScrollView().Key("thread-comments:"+t.ID).Style(style.Width(style.Fill), style.MaxHeight(280)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(8)).Children(func() {
					for i, m := range t.Comments {
						if i > 0 {
							ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(p.Hairline))
							ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
								a.personAvatar(m.Author.Login, "", 15)
								ui.Text(m.Author.Login).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Text))
							})
						}
						ui.Column().Style(style.Width(style.Fill), style.Padding(0, 2, 0, 22)).Children(func() {
							markdown.View(m.Body, popoverProseOptions(a.openDocLink))
						})
					}
				})
			})
			if v.review != nil && strings.EqualFold(v.review.State, "OPEN") {
				if v.replyDrafts == nil {
					v.replyDrafts = map[string]string{}
				}
				replySig := v.replySignal(t.ID)
				sendReply := func() {
					if strings.TrimSpace(replySig.Get()) == "" || v.busy {
						return
					}
					a.replyPRThread(v, t, v.replyDrafts[t.ID])
				}
				ui.Row().Style(
					style.Width(style.Fill), style.Padding(6, 10), style.Gap(6),
					style.Align(style.Center), style.Background(p.Card),
					style.BorderWidth(1, 0, 0, 0), style.BorderColor(p.Hairline),
				).Children(func() {
					ui.TextInput(replySig).
						OnChange(func() { v.replyDrafts[t.ID] = replySig.Get() }).
						OnSubmit(sendReply).
						Placeholder(locales.MsgReplyHint()).
						Label(locales.MsgReplyHint()).
						Style(style.Grow(1), style.MinWidth(0), style.Height(26), style.FontSize(12), style.Radius(6))
					ui.Button(locales.MsgReply()).
						Style(style.FontSize(11.5), style.Height(26), style.Padding(0, 10), style.Radius(6), style.NoShrink(true)).
						Disabled(func() bool { return strings.TrimSpace(replySig.Get()) == "" || v.busy }).
						OnClick(sendReply)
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
		ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			ui.Button(prText("prDiffConfirm")+" · "+act).
				Style(style.Height(22), style.FontSize(11), style.Padding(0, 8), style.Radius(5)).
				OnClick(func() {
					v.mutate(func() { v.confirmThread = "" })
					a.setPRResolved(v, t)
				})
			ui.Button(prText("prDiffCancel")).
				Style(style.Height(22), style.FontSize(11), style.Padding(0, 8), style.Radius(5)).
				OnClick(func() {
					v.mutate(func() { v.confirmThread = "" })
				})
		})
		return
	}
	btn := ui.ButtonBase().Style(
		style.Direction(style.Horizontal), style.Height(22), style.Gap(4),
		style.Align(style.Center), style.Padding(0, 7), style.Radius(5), style.NoShrink(true),
	).Label(act).Tooltip(act)
	btn.Style(hoverBackground(pillColor))
	btn.Children(func() {
		if !t.IsResolved {
			symbolIcon(icons.Check, 11, colors().Muted)
		}
		ui.Text(act).Style(style.FontSize(11), style.TextColor(mutedColor), style.SingleLine(true))
	})
	btn.OnClick(func() { v.mutate(func() { v.confirmThread = t.ID }) })
}
