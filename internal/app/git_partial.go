package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
	"see/locales"
)

func gitPartialText(key string) string { return locales.Catalog.Format(i18n.Locale(), key, nil) }

type gitPartialPatch struct {
	digest           [sha256.Size]byte
	preimageOID      string
	oldMode, newMode string
}

func partialGitPatch(raw []byte, p editor.FilePatch, ch git.Change, staged bool) *gitPartialPatch {
	if ch.Status() == '!' || staged && ch.OldPath != "" || p.Binary || len(p.Hunks) != 1 ||
		p.OldName != "" && p.OldName != ch.Path || p.NewName != "" && p.NewName != ch.Path ||
		p.Hunks[0].OldStart != gitFirstLine(p.Hunks[0].OldLines) || p.Hunks[0].NewStart != gitFirstLine(p.Hunks[0].NewLines) {
		return nil
	}
	oldMode, newMode := p.OldMode, p.NewMode
	for line := range strings.SplitSeq(string(raw), "\n") {
		if strings.HasPrefix(line, "@@") {
			break
		}
		if fields := strings.Fields(line); len(fields) == 3 && fields[0] == "index" {
			oldMode, newMode = fields[2], fields[2]
		}
	}
	regular := func(mode string) bool { return mode == "100644" || mode == "100755" }
	if (p.OldName != "" && !regular(oldMode)) || (p.NewName != "" && !regular(newMode)) ||
		(p.OldName == "" && oldMode != "") || (p.NewName == "" && newMode != "") {
		return nil
	}
	return &gitPartialPatch{digest: sha256.Sum256(raw), oldMode: oldMode, newMode: newMode}
}

func gitFirstLine(count int) int {
	if count == 0 {
		return 0
	}
	return 1
}

type gitDiffPart struct {
	hunk      editor.DiffHunk
	lines     editor.DiffLineRange
	selection bool
}

func (p gitDiffPart) includes(side editor.DiffSide, line int) bool {
	if p.selection {
		return p.lines.Side == side && p.lines.Start <= line && line <= p.lines.End
	}
	if side == editor.DiffOld {
		return p.hunk.OldStart <= line && line < p.hunk.OldEnd
	}
	return p.hunk.NewStart <= line && line < p.hunk.NewEnd
}

func gitSelectedPart(state *editor.DiffState, hunks []editor.DiffHunk) (gitDiffPart, bool) {
	lines, ok := state.SelectedLines()
	part := gitDiffPart{lines: lines, selection: true}
	if ok {
		for _, h := range hunks {
			first, end := h.NewStart, h.NewEnd
			if lines.Side == editor.DiffOld {
				first, end = h.OldStart, h.OldEnd
			}
			if max(first, lines.Start) < min(end, lines.End+1) {
				return part, true
			}
		}
	}
	return gitDiffPart{}, false
}

func (p *gitPartialPatch) apply(ctx context.Context, root, name string, staged bool, file editor.FilePatch, part gitDiffPart) error {
	var before, after []string
	var oldLine, newLine int
	lines := file.Hunks[0].Lines
	for i, row := range lines {
		if len(row) == 0 || row[0] == '\\' {
			continue
		}
		line := row[1:]
		if i+1 == len(lines) || !strings.HasPrefix(lines[i+1], "\\") {
			line += "\n"
		}
		switch row[0] {
		case ' ':
			before, after = append(before, line), append(after, line)
			oldLine++
			newLine++
		case '-':
			if !staged {
				before = append(before, line)
			}
			if part.includes(editor.DiffOld, oldLine) == staged {
				after = append(after, line)
			}
			oldLine++
		case '+':
			if staged {
				before = append(before, line)
			}
			if part.includes(editor.DiffNew, newLine) != staged {
				after = append(after, line)
			}
			newLine++
		}
	}
	// A line that used to be last can become interior if only one side
	// of the EOF change was chosen.
	for i, line := range after[:max(0, len(after)-1)] {
		if !strings.HasSuffix(line, "\n") {
			after[i] += "\n"
		}
	}
	indexMode, otherMode := p.oldMode, p.newMode
	if staged {
		indexMode, otherMode = otherMode, indexMode
	}
	targetMode := indexMode
	if indexMode == "" || otherMode == "" && len(after) == 0 {
		targetMode = otherMode
	}
	if indexMode == targetMode && slices.Equal(before, after) {
		return nil
	}
	return git.ApplyIndexText(ctx, root, name, indexMode, targetMode, before, after)
}

type gitChangeView struct {
	file      editor.FilePatch
	partial   *gitPartialPatch
	untracked bool
}

func parseGitChangeView(raw []byte, ch git.Change, staged bool) (gitChangeView, error) {
	if len(raw) == 0 {
		return gitChangeView{}, nil
	}
	patches, err := editor.ParsePatch(string(raw))
	if err != nil || len(patches) == 0 || patches[0].Binary {
		return gitChangeView{}, errors.New(locales.MsgNoTextDiffAvailableFor() + ch.Path)
	}
	v := gitChangeView{file: patches[0], untracked: ch.Index == '?'}
	if len(patches) == 1 {
		v.partial = partialGitPatch(raw, v.file, ch, staged)
	}
	return v, nil
}

func readGitChangeView(ctx context.Context, root string, ch git.Change, staged bool) (gitChangeView, error) {
	raw, err := git.ChangePatch(ctx, root, ch.Path, staged, ch.Index == '?')
	if err != nil {
		return gitChangeView{}, err
	}
	v, err := parseGitChangeView(raw, ch, staged)
	if err == nil && v.partial != nil {
		if oid, oerr := git.IndexObjectOID(ctx, root, ch.Path); oerr == nil {
			v.partial.preimageOID = oid
		}
	}
	return v, err
}

// prepareGitChangeState prepares a working-copy diff away from the UI
// thread. Full-context patches rebuild both sides of the file, which is
// too much work for the post that only installs the result. Reactive
// DiffState operations (Hunks, GoToHunk) stay on the UI thread in
// setGitChangeViewState.
func prepareGitChangeState(view gitChangeView, hideWhitespace bool) *editor.DiffState {
	d := &editor.DiffState{}
	p := view.file
	if hideWhitespace {
		p = withoutWhitespaceChanges(p)
	}
	setPatch(d, p)
	return d
}

func (a *App) setGitChangeViewState(v *gitDiffTab, view gitChangeView, d *editor.DiffState, hunk int) {
	d.Theme = a.edTheme
	a.applyDiffPrefs(d)
	if patchHunkLarge(view.file) {
		d.Inline = editor.DiffInlineNone
	}
	d.GoToHunk(max(0, min(hunk, len(d.Hunks())-1)))
	v.patch, v.partial, v.untracked = view.file, view.partial, view.untracked
	v.state = d
	v.state.LineSelection = v.partial != nil
	v.state.OnLineSelection = func(editor.DiffLineRange) { bumpGitView(v.partRevision) }
	v.state.SetSelectedLines(editor.DiffLineRange{}, false)
	if v.change && !v.staged && !view.file.Binary {
		a.bindEditableWorkingDiff(v.state, view.file, a.gitDiffRoot(v), v.name, true)
	}
	if v.change {
		a.attachWorkingDiffHunkActions(v, v.state, v.staged)
	}
	bumpGitView(v.partRevision)
}

func (a *App) setGitChangeView(v *gitDiffTab, view gitChangeView, hunk int) {
	a.setGitChangeViewState(v, view, prepareGitChangeState(view, a.cfg.HideWhitespaceChanges), hunk)
}

func (a *App) applyGitDiffPart(v *gitDiffTab, part gitDiffPart) {
	root := v.root
	if root == "" {
		root = a.git.root
	}
	workingCopy := a.workingCopyAt(root)
	groupScoped := workingCopy != nil
	busy := a.git.busy
	if groupScoped {
		busy = workingCopy.busy || root == a.git.root && a.git.busy
	}
	if busy || root == "" || v.partial == nil {
		return
	}
	if groupScoped {
		a.setGitWorkingCopyBusy(workingCopy, true)
		if root == a.git.root {
			a.setGitBusy(true)
		}
	} else {
		a.setGitBusy(true)
	}
	if workingCopy != nil {
		workingCopy.refreshSeq++
		workingCopy.loading = false
		workingCopy.diffSeq++
	}
	ctx, gen, scopeSeq := a.gitCtx(), a.gen, a.git.scopeSeq
	name, staged, digest, preimageOID := v.name, v.staged, v.partial.digest, v.partial.preimageOID
	a.safeGo("app/git_partial/applyGitDiffPart", func() {
		err := applyCurrentGitDiffPart(ctx, root, name, staged, digest, preimageOID, part)
		var working, index gitChangeView
		ch, refreshErr := git.PathChange(ctx, root, name)
		if refreshErr == nil && ch.Path != "" {
			if ch.Work != ' ' || ch.Index == '?' {
				working, refreshErr = readGitChangeView(ctx, root, ch, false)
			}
			if refreshErr == nil && ch.Index != ' ' && ch.Index != '?' {
				index, refreshErr = readGitChangeView(ctx, root, ch, true)
			}
		}
		a.post.Post(func() {
			if a.gen != gen || groupScoped && a.workingCopyAt(root) != workingCopy ||
				!groupScoped && (a.git.scopeSeq != scopeSeq || a.git.root != root) {
				return
			}
			if groupScoped {
				a.setGitWorkingCopyBusy(workingCopy, false)
				if root == a.git.root {
					a.setGitBusy(false)
				}
			} else {
				a.setGitBusy(false)
			}
			if err != nil {
				a.fail(locales.MsgGit() + gitErrLine(err))
			}
			if refreshErr == nil {
				a.updateGitChangeViews(root, name, working, index)
			}
			if root == a.git.root {
				a.refreshGit()
			} else {
				workingCopy.refreshSeq++
				workingCopy.loading = false
				a.refreshGitWorkingCopy(root)
			}
		})
	})
}

func applyCurrentGitDiffPart(ctx context.Context, root, name string, staged bool, digest [sha256.Size]byte, preimageOID string, part gitDiffPart) error {
	if preimageOID != "" {
		if err := git.VerifyIndexPreimage(ctx, root, name, preimageOID); err != nil {
			return err
		}
	}
	ch, err := git.PathChange(ctx, root, name)
	if err != nil {
		return err
	}
	if ch.Path != "" && ch.Status() != '!' && !(staged && ch.Index == '?') {
		view, err := readGitChangeView(ctx, root, ch, staged)
		if err != nil {
			return err
		}
		if view.partial != nil && view.partial.digest == digest {
			if preimageOID != "" && view.partial.preimageOID != "" && view.partial.preimageOID != preimageOID {
				return git.ErrPreimageMismatch
			}
			return view.partial.apply(ctx, root, name, staged, view.file, part)
		}
	}
	return errors.New(gitPartialText("gitPartialDiffChanged"))
}

func (a *App) updateGitChangeViews(root, name string, working, index gitChangeView) {
	type target struct {
		g    *group
		key  string
		v    *gitDiffTab
		view gitChangeView
		hunk int
		seq  uint64
	}
	var targets []target
	for _, g := range a.groups() {
		for _, view := range []struct {
			staged bool
			patch  gitChangeView
		}{{false, working}, {true, index}} {
			key := a.gitChangeTabKey(root, git.Change{Path: name}, view.staged)
			v := g.diffs[key]
			if v == nil || v.state == nil || !v.change || v.root != root && !(v.root == "" && root == a.git.root) {
				continue
			}
			if !v.staged && v.state.Editable && v.state.New != nil && v.state.New.Modified() {
				continue
			}
			if v.partial != nil && view.patch.partial != nil && v.partial.digest == view.patch.partial.digest {
				continue
			}
			hunk, _ := v.state.CurrentHunk()
			targets = append(targets, target{g: g, key: key, v: v, view: view.patch, hunk: hunk, seq: v.changeRefreshSeq})
		}
	}
	if len(targets) == 0 {
		return
	}
	hideWhitespace := a.cfg.HideWhitespaceChanges
	a.safeGo("app/git_partial/updateGitChangeViews", func() {
		type prepared struct {
			target target
			state  *editor.DiffState
		}
		states := make([]prepared, 0, len(targets))
		for _, target := range targets {
			states = append(states, prepared{target, prepareGitChangeState(target.view, hideWhitespace)})
		}
		a.post.Post(func() {
			for _, item := range states {
				target := item.target
				if target.g.diffs[target.key] != target.v || target.v.changeRefreshSeq != target.seq {
					continue
				}
				a.setGitChangeViewState(target.v, target.view, item.state, target.hunk)
			}
		})
	})
}

func (a *App) refreshGitWorkingDiffs(root string, changes []git.Change) {
	if root == "" || a.wsCtx == nil {
		return
	}
	byPath := make(map[string]git.Change, len(changes))
	for _, change := range changes {
		byPath[change.Path] = change
	}
	ctx, gen := a.gitCtx(), a.gen
	workingCopy := a.workingCopyAt(root)
	for _, g := range a.groups() {
		for key, view := range g.diffs {
			if view == nil || !view.change || view.state == nil || a.gitDiffRoot(view) != root {
				continue
			}
			if !view.staged && view.state.Editable && view.state.New != nil && view.state.New.Modified() {
				continue
			}
			view.changeRefreshSeq++
			seq := view.changeRefreshSeq
			change, ok := byPath[view.name]
			if !ok || change.Conflicted() || !gitChangeInSection(change, view.staged) {
				a.setGitChangeView(view, gitChangeView{}, 0)
				continue
			}
			hunk, _ := view.state.CurrentHunk()
			hideWhitespace := a.cfg.HideWhitespaceChanges
			g, key, view, seq, change, staged, hunk := g, key, view, seq, change, view.staged, hunk
			a.safeGo("app/git-change-refresh", func() {
				updated, err := readGitChangeView(ctx, root, change, staged)
				var state *editor.DiffState
				if err == nil {
					state = prepareGitChangeState(updated, hideWhitespace)
				}
				a.post.Post(func() {
					if a.gen != gen || g.diffs[key] != view || view.changeRefreshSeq != seq ||
						a.gitDiffRoot(view) != root || workingCopy != nil && a.workingCopyAt(root) != workingCopy {
						return
					}
					if err != nil {
						a.fail(locales.MsgGitDiff() + err.Error())
						updated = gitChangeView{}
					}
					targetHunk := hunk
					if state == nil {
						state = prepareGitChangeState(updated, a.cfg.HideWhitespaceChanges)
						targetHunk = 0
					}
					a.setGitChangeViewState(view, updated, state, targetHunk)
				})
			})
		}
	}
}
