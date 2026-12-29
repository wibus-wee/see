package app

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/prreview"
	"see/locales"
)

func (a *App) reviewStepFile(dir int) bool {
	if a.focus == nil || !isDiffTab(a.focus.active) {
		return false
	}
	v := a.focus.diffs[a.focus.active]
	if v == nil {
		return false
	}
	step := func(idx, n int) int {
		if dir < 0 {
			return (idx - 1 + n) % n
		}
		return (idx + 1) % n
	}
	switch {
	case v.uncommitted != nil:
		u := v.uncommitted
		vis := u.visibleIndices()
		if len(vis) == 0 {
			return false
		}
		cur := u.activeFileIndex()
		pos := 0
		for i, fi := range vis {
			if fi == cur {
				pos = i
				break
			}
		}
		next := vis[step(pos, len(vis))]
		u.selectFile(u.files[next].key, u.files[next].change.Path)
		return true
	case v.branch != nil:
		b := v.branch
		vis := b.visibleIndices()
		if len(vis) == 0 {
			return false
		}
		cur := b.activeFileIndex()
		pos := 0
		for i, fi := range vis {
			if fi == cur {
				pos = i
				break
			}
		}
		next := vis[step(pos, len(vis))]
		b.selectedPath = b.files[next].Path
		b.jumpPath = b.selectedPath
		b.reveal(b.selectedPath)
		bumpGitView(b.revisionSignal())
		return true
	case v.review != nil:
		r := v.review
		files := r.activeFiles()
		vis := r.visibleIndices()
		if len(vis) == 0 {
			return false
		}
		cur := r.activeFileIndex()
		pos := 0
		for i, fi := range vis {
			if fi == cur {
				pos = i
				break
			}
		}
		next := vis[step(pos, len(vis))]
		r.mutate(func() { r.revealPath(files[next].path) })
		r.refreshNav()
		return true
	case v.commit != nil:
		cv := v.commit
		if len(cv.files) == 0 {
			return false
		}
		idx := 0
		for i, f := range cv.files {
			if f.path == cv.selectedPath {
				idx = i
				break
			}
		}
		next := step(idx, len(cv.files))
		cv.selectedPath = cv.files[next].path
		bumpGitView(cv.viewRevision)
		return true
	default:
		return false
	}
}

func (a *App) reviewMarkViewedAndNext() bool {
	if a.focus == nil || !isDiffTab(a.focus.active) {
		return false
	}
	v := a.focus.diffs[a.focus.active]
	if v == nil {
		return false
	}
	switch {
	case v.uncommitted != nil:
		u := v.uncommitted
		idx := u.activeFileIndex()
		if idx < 0 {
			return false
		}
		a.setUncommittedFileViewed(u, u.files[idx].key, true, true)
		return true
	case v.branch != nil:
		b := v.branch
		idx := b.activeFileIndex()
		if idx < 0 {
			return false
		}
		a.setBranchFileViewed(b, b.files[idx].Path, true, true)
		return true
	case v.review != nil:
		r := v.review
		idx := r.activeFileIndex()
		files := r.activeFiles()
		if idx < 0 || idx >= len(files) {
			return false
		}
		a.setPRFileViewed(r, files[idx], true, true)
		return true
	default:
		return false
	}
}

func (a *App) reviewAddCommentAtActive() bool {
	if a.focus == nil || !isDiffTab(a.focus.active) {
		return false
	}
	v := a.focus.diffs[a.focus.active]
	if v == nil {
		return false
	}
	switch {
	case v.review != nil:
		r := v.review
		idx := r.activeFileIndex()
		files := r.activeFiles()
		if idx < 0 || idx >= len(files) {
			return false
		}
		f := &files[idx]
		startLine := 0
		line1 := 1
		side := "RIGHT"
		if f.diff != nil {
			if sel, ok := f.diff.SelectedLines(); ok {
				if fl, ok2 := patchBufLineToFileLine(f.FilePatch, sel.Side, sel.End); ok2 {
					line1 = fl
					side = prStringFromDiffSide(sel.Side)
					if sel.Start < sel.End {
						if sl, ok3 := patchBufLineToFileLine(f.FilePatch, sel.Side, sel.Start); ok3 && sl < fl {
							startLine = sl
						}
					}
				}
			} else if activeSide := f.diff.ActiveSide(); activeSide == editor.DiffOld {
				if fl, ok2 := patchBufLineToFileLine(f.FilePatch, editor.DiffOld, f.diff.CursorPos().Line); ok2 {
					line1 = fl
					side = "LEFT"
				} else if fl, ok2 := patchBufLineToFileLine(f.FilePatch, editor.DiffNew, diffTargetLine(f.diff)); ok2 {
					line1 = fl
				}
			} else if fl, ok2 := patchBufLineToFileLine(f.FilePatch, editor.DiffNew, diffTargetLine(f.diff)); ok2 {
				line1 = fl
			}
		} else if len(f.Hunks) > 0 {
			line1 = max(1, f.Hunks[0].NewStart)
		}
		r.mutate(func() {
			r.selected = f.path
			r.editingDraftID = ""
			r.setNote("")
			r.anchor = prreview.Draft{Path: f.path, Side: side, StartLine: startLine, Line: line1}
		})
		return true
	case v.uncommitted != nil:
		return a.openLocalNoteForActiveDiff(v)
	case v.branch != nil:
		return a.openLocalNoteForActiveDiff(v)
	default:
		return false
	}
}

func (a *App) reviewIsReadOnlyTab(v *gitDiffTab) bool {
	if v == nil {
		return false
	}
	switch {
	case v.review != nil, v.commit != nil, v.log != nil, v.selectionHistory != nil, v.revision != nil, v.localHistory != nil:
		return true
	case v.state != nil:
		return !v.state.Editable
	default:
		return false
	}
}

func (a *App) reviewTextInputActive(v *gitDiffTab) bool {
	if v == nil {
		return true
	}
	if (a.quick.open != nil && a.quick.open.Peek()) ||
		a.git.stashing ||
		(a.confirm != nil && a.confirm.Get() != nil) ||
		(a.deleteConfirm != nil && a.deleteConfirm.Get() != nil) ||
		a.createEntry != nil ||
		a.renameEntry != nil ||
		a.jumpDate.open {
		return true
	}
	if v.review != nil {
		r := v.review
		if r.choosing || r.submitting || r.anchor.Line > 0 || r.note != "" {
			return true
		}
		for _, draft := range r.replyDrafts {
			if strings.TrimSpace(draft) != "" {
				return true
			}
		}
	}
	if v.uncommitted != nil && v.uncommitted.notesUI.anchor.path != "" {
		return true
	}
	if v.branch != nil && v.branch.notesUI.anchor.path != "" {
		return true
	}
	for _, d := range v.diffStates() {
		if d != nil && d.BarOpen() {
			return true
		}
	}
	return false
}

func (a *App) handleReadOnlyReviewKey(g *group, v *gitDiffTab, mods ui.Modifiers, key ui.Key) bool {
	if !a.reviewIsReadOnlyTab(v) || a.reviewTextInputActive(v) {
		return false
	}
	if mods == ui.Shift && key == ui.KeySlash {
		a.toggleReviewShortcutsHelp()
		return true
	}
	if mods != 0 {
		return false
	}
	if g != nil {
		a.setFocusedGroup(g)
	}
	switch key {
	case ui.KeyJ:
		a.goToChange(1)
		return true
	case ui.KeyK:
		a.goToChange(-1)
		return true
	case ui.KeyN:
		return a.reviewStepFile(1)
	case ui.KeyP:
		return a.reviewStepFile(-1)
	case ui.KeyV:
		return a.reviewMarkViewedAndNext()
	case ui.KeyC:
		return a.reviewAddCommentAtActive()
	case ui.KeyO:
		return a.jumpToDiffSourceIn(g)
	case ui.KeyS:
		a.toggleDiffLayout()
		return true
	case ui.KeyW:
		a.toggleDiffWhitespace()
		return true
	}
	return false
}

func (a *App) bindReadOnlyReviewShortcuts(el ui.Element, g *group, v *gitDiffTab) {
	if !a.reviewIsReadOnlyTab(v) {
		return
	}
	keys := []ui.Key{ui.KeyJ, ui.KeyK, ui.KeyN, ui.KeyP, ui.KeyV, ui.KeyC, ui.KeyO, ui.KeyS, ui.KeyW}
	for _, k := range keys {
		key := k
		el.OnShortcut(0, key, func() { a.handleReadOnlyReviewKey(g, v, 0, key) })
	}
	el.OnShortcut(ui.Shift, ui.KeySlash, func() { a.handleReadOnlyReviewKey(g, v, ui.Shift, ui.KeySlash) })
}

func (a *App) toggleReviewShortcutsHelp() {
	if a.reviewHelpOpen == nil {
		a.reviewHelpOpen = ui.NewSignal(false)
	}
	a.reviewHelpOpen.Set(!a.reviewHelpOpen.Get())
}

func (a *App) reviewShortcutsOverlay() {
	if a.reviewHelpOpen == nil {
		a.reviewHelpOpen = ui.NewSignal(false)
	}
	ui.Show(a.reviewHelpOpen, func() {
		p := colors()
		closeOverlay := func() { a.reviewHelpOpen.Set(false) }
		ui.Overlay(func() {
			backdrop := ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Align(s.Center), s.Background(s.RGBA(0, 0, 0, 0.18)))
			backdrop.OnClick(closeOverlay)
			backdrop.Children(func() {
				panel := ui.Column().Key("review-shortcuts-help").Style(
					s.Margin(90, 0, 0, 0), s.Width(420), s.Padding(16), s.Gap(8), s.Radius(12),
					s.BorderWidth(1), s.BorderColor(p.PopoverEdge),
					s.Background(p.Editor),
				).Material(popoverGlass())
				panel.OnClick(func() {})
				panel.OnShortcut(0, ui.KeyEscape, closeOverlay)
				panel.OnShortcut(ui.Shift, ui.KeySlash, closeOverlay)
				panel.Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
						ui.Text(locales.MsgReviewShortcutsTitle()).Style(s.FontSize(14), s.FontWeight(s.Bold), s.Grow(1))
						glyphButton(icons.Close, locales.MsgClose(), locales.MsgClose(), false, false).OnClick(closeOverlay)
					})
					rows := [][2]string{
						{"F7 / ⇧F7  (j / k)", locales.CommandNextChange() + " / " + locales.CommandPreviousChange()},
						{"⌥⌘↓ / ⌥⌘↑  (n / p)", locales.CommandReviewNextFile() + " / " + locales.CommandReviewPreviousFile()},
						{"⌥⌘V  (v)", locales.CommandReviewMarkViewedNext()},
						{"⇧⌥C  (c)", locales.CommandReviewAddComment()},
						{"F4  (o)", locales.CommandJumpToSource()},
						{"⌥⌘D  (s)", locales.CommandToggleInlineDiff()},
						{"⌥⌘W  (w)", locales.CommandToggleWhitespace()},
					}
					for _, row := range rows {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(2, 0)).Children(func() {
							ui.Text(row[0]).Style(s.Font("monospace"), s.FontSize(11), s.Width(155), s.TextColor(p.Muted))
							ui.Text(row[1]).Style(s.FontSize(12), s.Grow(1))
						})
					}
				})
			})
		})
	})
}

func discardDiffHunk(d *editor.DiffState, hunkIdx int) bool {
	if d == nil || !d.Editable || d.New == nil {
		return false
	}
	hunks := d.Hunks()
	if hunkIdx < 0 || hunkIdx >= len(hunks) {
		return false
	}
	d.Revert(hunkIdx)
	return true
}

func discardDiffPart(d *editor.DiffState, part gitDiffPart) bool {
	if d == nil || !d.Editable || d.New == nil || d.Old == nil {
		return false
	}
	hunks := d.Hunks()
	if len(hunks) == 0 {
		return false
	}
	if !part.selection {
		idx := -1
		for i, h := range hunks {
			if h == part.hunk {
				idx = i
				break
			}
		}
		if idx < 0 {
			i, _ := d.CurrentHunk()
			idx = max(0, min(i, len(hunks)-1))
		}
		return discardDiffHunk(d, idx)
	}
	// Selected lines on the new side: if the selection intersects a replacement
	// hunk (OldEnd > OldStart), revert that hunk so deleted old lines are
	// restored instead of leaving a hole. For pure insertions, drop only the
	// selected inserted lines inside a single undoable Set.
	if part.lines.Side == editor.DiffNew {
		for i, h := range hunks {
			if max(h.NewStart, part.lines.Start) < min(h.NewEnd, part.lines.End+1) && h.OldEnd > h.OldStart {
				return discardDiffHunk(d, i)
			}
		}
		newText := d.New.String()
		newLines := strings.SplitAfter(newText, "\n")
		if len(newLines) > 0 && newLines[len(newLines)-1] == "" {
			newLines = newLines[:len(newLines)-1]
		}
		var out strings.Builder
		changed := false
		for i, line := range newLines {
			inSel := i >= part.lines.Start && i <= part.lines.End
			inHunk := false
			for _, h := range hunks {
				if i >= h.NewStart && i < h.NewEnd {
					inHunk = true
					break
				}
			}
			if inSel && inHunk {
				changed = true
				continue
			}
			out.WriteString(line)
		}
		if !changed {
			return false
		}
		d.New.Set(out.String())
		d.Refresh()
		return true
	}
	// Selected lines on the old side: restore the containing hunk.
	for i, h := range hunks {
		if max(h.OldStart, part.lines.Start) < min(h.OldEnd, part.lines.End+1) {
			return discardDiffHunk(d, i)
		}
	}
	return false
}

func (a *App) attachWorkingDiffHunkActions(v *gitDiffTab, d *editor.DiffState, staged bool) {
	if d == nil {
		return
	}
	d.HunkActions = true
	d.RenderHunkActions = func(bar ui.Element, ha *editor.DiffHunkActions) {
		bar.Style(s.Direction(s.Horizontal), s.Gap(4), s.Align(s.Center), s.Padding(2, 4), s.Radius(4), s.Background(colors().Card))
		bar.Children(func() {
			if v != nil && v.partial != nil {
				lbl := gitPartialText("gitStageHunk")
				if staged {
					lbl = gitPartialText("gitUnstageHunk")
				}
				ui.Button(lbl).Style(s.FontSize(10), s.Height(18), s.Padding(0, 6)).KeepFocus().OnClick(func() {
					a.applyGitDiffPart(v, gitDiffPart{hunk: ha.Hunk})
				})
			}
			if !staged && d.Editable {
				ui.Button(locales.MsgDiscardHunk()).Style(s.FontSize(10), s.Height(18), s.Padding(0, 6)).KeepFocus().OnClick(func() {
					if discardDiffHunk(d, ha.Index) {
						if v != nil {
							bumpGitView(v.partRevision)
						}
					}
				})
			}
		})
	}
}
