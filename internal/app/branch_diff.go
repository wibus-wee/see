package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
	"see/internal/reviewstate"
	"see/locales"
)

type branchDiffMode uint8

const (
	uncommittedMode branchDiffMode = iota
	compareBaseMode
)

const branchDiffFilesAtOnce = 20

type branchDiffFile struct {
	git.FileStat
	untracked   bool
	binary      bool
	fingerprint string
	diff        *editor.DiffState
	patch       editor.FilePatch
}
type branchDiffView struct {
	viewRevision      *ui.Signal[uint64]
	root              string
	baseRef, baseName string
	result            *git.BranchDiffResult
	files             []branchDiffFile
	loading           bool
	err               string
	seq               uint64
	fingerprint       string
	patch             []byte
	shown             int
	collapsed         map[string]bool
	viewed            map[string]bool
	state             reviewstate.State
	stateCorrupt      bool
	notesUI           localNotesUI
	commits           []git.Commit
	commitIndex       int // 0 = all changes since merge-base, 1..N = specific commit (index-1)
	swapped           bool
	unviewedOnly      bool
	singleFile        bool
	selectedPath      string
	jumpPath          string
	scroll            ui.ScrollState
}

func (v *branchDiffView) viewedCount() (int, int) {
	viewed := 0
	for _, f := range v.files {
		if v.viewed[f.Path] {
			viewed++
		}
	}
	return viewed, len(v.files)
}

func (v *branchDiffView) nextUnviewedPath(after string) string {
	if len(v.files) == 0 {
		return ""
	}
	start := -1
	for i, f := range v.files {
		if f.Path == after {
			start = i
			break
		}
	}
	for off := 1; off <= len(v.files); off++ {
		f := v.files[(start+off)%len(v.files)]
		if !v.viewed[f.Path] {
			return f.Path
		}
	}
	return ""
}

func (a *App) setBranchFileViewed(v *branchDiffView, path string, on, advance bool) {
	if v == nil || path == "" {
		return
	}
	var fp string
	for _, f := range v.files {
		if f.Path == path {
			fp = f.fingerprint
			break
		}
	}
	if v.viewed == nil {
		v.viewed = map[string]bool{}
	}
	if v.collapsed == nil {
		v.collapsed = map[string]bool{}
	}
	if v.state.Viewed == nil {
		v.state.Viewed = map[string]string{}
	}
	v.viewed[path] = on
	v.collapsed[path] = on
	if on && fp != "" {
		v.state.Viewed[path] = fp
	} else {
		delete(v.state.Viewed, path)
	}
	if a.git.branchPanel != nil && a.git.branchPanel != v && a.git.branchPanel.baseRef == v.baseRef {
		if a.git.branchPanel.viewed == nil {
			a.git.branchPanel.viewed = map[string]bool{}
		}
		a.git.branchPanel.viewed[path] = on
		if a.git.branchPanel.state.Viewed == nil {
			a.git.branchPanel.state.Viewed = map[string]string{}
		}
		if on && fp != "" {
			a.git.branchPanel.state.Viewed[path] = fp
		} else {
			delete(a.git.branchPanel.state.Viewed, path)
		}
		bumpGitView(a.git.viewRevision)
	}
	if v.root != "" && v.baseRef != "" {
		a.saveReviewStateAsync(v.root, "branch:"+v.baseRef, v.state, v.stateCorrupt, nil)
	}
	if on && advance {
		if next := v.nextUnviewedPath(path); next != "" {
			v.selectedPath = next
			v.jumpPath = next
			v.reveal(next)
		}
	}
	bumpGitView(v.revisionSignal())
}

func (v *branchDiffView) setSingleFile(on bool) {
	v.singleFile = on
	if on && v.selectedPath == "" && len(v.files) > 0 {
		v.selectedPath = v.files[0].Path
	}
	bumpGitView(v.revisionSignal())
}

func (v *branchDiffView) visibleIndices() []int {
	if !v.unviewedOnly {
		idx := make([]int, len(v.files))
		for i := range v.files {
			idx[i] = i
		}
		return idx
	}
	var idx []int
	for i, f := range v.files {
		if !v.viewed[f.Path] {
			idx = append(idx, i)
		}
	}
	return idx
}

func (v *branchDiffView) activeFileIndex() int {
	if len(v.files) == 0 {
		return -1
	}
	for i, f := range v.files {
		if f.Path == v.selectedPath {
			if !v.unviewedOnly || !v.viewed[f.Path] {
				return i
			}
			break
		}
	}
	if vis := v.visibleIndices(); len(vis) > 0 {
		return vis[0]
	}
	return 0
}

func (v *branchDiffView) revisionSignal() *ui.Signal[uint64] {
	if v.viewRevision == nil {
		v.viewRevision = ui.NewSignal(uint64(0))
	}
	return v.viewRevision
}

func branchDiffTab(baseRef string) string { return diffTabPrefix + "branch:" + baseRef }

func branchDiffText(key string) string {
	return locales.Catalog.Format(i18n.Locale(), key, nil)
}

func branchDiffMoreFiles(n int) string {
	return strings.Replace(branchDiffText("gitShowMoreFiles"), "%d", fmt.Sprint(n), 1)
}

func (a *App) branchDiffModePicker() {
	mode := &a.git.branchDiffMode
	choice := ui.NewSignal(*mode)
	selected := branchDiffText("gitUncommitted")
	if *mode == compareBaseMode {
		selected = branchDiffText("gitCompareAgainstBase")
	}
	iconColor := colors().Muted
	if *mode == compareBaseMode {
		iconColor = s.Palette.Accent
	}
	selectMode := ui.SelectBase(choice)
	selectMode.Trigger.Key("git-change-mode")
	selectMode.Trigger.Label(selected).Tooltip(locales.Catalog.Format(i18n.Locale(), "msgCurrentModeSClickToChangeComparisonMode", map[string]any{"mode": selected})).Style(s.Padding(2, 5), s.Radius(6), s.Gap(4), s.Align(s.Center)).KeepFocus()
	selectMode.Trigger.Children(func() {
		ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			symbolIcon(icons.DiffSplit, 14, iconColor).Style(s.NoShrink(true))
			symbolIcon(icons.Chevron, 9, colors().Muted).Style(s.NoShrink(true))
		})
	})
	selectMode.Popup(func(panel ui.Element) {
		panel.Style(s.Padding(4), s.Radius(8), s.BorderWidth(1), s.BorderColor(func() s.Color { return colors().PopoverEdge })).Material(popoverGlass())
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, option := range []struct {
			value branchDiffMode
			label string
		}{{uncommittedMode, branchDiffText("gitUncommitted")}, {compareBaseMode, branchDiffText("gitCompareAgainstBase")}} {
			item := selectMode.Item(option.value).Style(s.Padding(6, 8), s.Radius(5), hoverBackground(pillColor))
			item.Children(func() { ui.Text(option.label).Style(s.FontSize(12)) })
		}
	})
	selectMode.Trigger.OnChange(func() {
		*mode = choice.Get()
		defer bumpGitView(a.git.viewRevision)
		if *mode != compareBaseMode {
			return
		}
		if a.git.branchPanel == nil {
			a.openBaseBranchPicker(selectMode.Trigger.Bounds(), nil)
		} else {
			a.openBranchDiff(a.focus, a.git.branchPanel.baseRef, a.git.branchPanel.baseName, "")
		}
	})
}

func (a *App) branchDiffNavigator() {
	v := a.git.branchPanel
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if v == nil {
		ui.Row().Style(s.Height(gitSidebarGroupHeaderHeight), s.Padding(0, sidebarInset+gitSidebarTreeIndent)).Children(func() {
			button := ui.Button(branchDiffText("gitChooseBaseBranch")).Style(s.FontSize(gitSidebarGroupLabelSize), s.Height(gitSidebarGroupHeaderHeight), s.Padding(0, 4), s.MinWidth(0), s.Grow(1), s.Justify(s.Start), s.Shrink(1))
			button.OnClick(func() {
				a.openBaseBranchPicker(button.Bounds(), nil)
			})
		})
		return
	}
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case v.loading && v.result == nil:
		ui.Row().Style(s.Height(gitSidebarGroupHeaderHeight), s.Padding(0, sidebarInset+gitSidebarTreeIndent), s.Gap(8)).Children(func() {
			ui.Spinner()
			ui.Text(branchDiffText("gitReadingBranchDiff")).Style(s.FontSize(gitSidebarGroupLabelSize), s.TextColor(mutedColor))
		})
	case v.err != "":
		ui.Text(v.err).Style(s.FontSize(a.sidebarFontSize), s.TextColor(errColor), s.Padding(gitSidebarStatusInset, sidebarInset+gitSidebarTreeIndent), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
	case v.result == nil:
		ui.Text(branchDiffText("gitChooseBaseBranch")).Style(s.FontSize(a.sidebarFontSize), s.TextColor(mutedColor), s.Padding(gitSidebarStatusInset, sidebarInset+gitSidebarTreeIndent), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
	case len(v.files) == 0:
		ui.Text(branchDiffText("gitNoBranchChanges")).Style(s.FontSize(a.sidebarFontSize), s.TextColor(mutedColor), s.Padding(gitSidebarStatusInset, sidebarInset+gitSidebarTreeIndent), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
	default:
		list := func(files []branchDiffFile) {
			for _, f := range files {
				row := ui.Row().Key(f.Path).Style(s.Width(s.Fill), s.Height(a.sidebarRowHeight), s.Padding(0, sidebarInset+gitSidebarTreeIndent), s.Gap(gitSidebarColumnGap), s.Align(s.Center), s.Cursor(s.CursorPointer)).Label(f.Path).Tooltip(branchDiffRowTooltip(f.Path, f.OldPath))
				if v.selectedPath == f.Path {
					row.Style(s.Background(func() s.Color { return colors().SelectedRow }))
				} else {
					row.Style(hoverBackground(pillColor))
				}
				row.OnClick(func() { a.openBranchDiff(a.focus, v.baseRef, v.baseName, f.Path) })
				row.Children(func() {
					fileIcon(filepath.Base(f.Path), gitSidebarIconColumn)
					gitFileNameAndPath(f.Path, f.OldPath, a.sidebarFontSize)
					if v.viewed[f.Path] {
						symbolIcon(icons.Check, 11, colors().Muted).Style(s.NoShrink(true))
					}
					if f.Added < 0 {
						ui.Text(branchDiffText("gitBinary")).Style(s.FontSize(11), s.TextColor(mutedColor), s.SingleLine(true), s.NoShrink(true))
					} else {
						if f.Added > 0 {
							ui.Textf("+%d", f.Added).Style(s.FontSize(11), s.TextColor(a.gitStatusColor('A')), s.SingleLine(true), s.NoShrink(true))
						}
						if f.Deleted > 0 {
							ui.Textf("−%d", f.Deleted).Style(s.FontSize(11), s.TextColor(a.gitStatusColor('D')), s.SingleLine(true), s.NoShrink(true))
						}
					}
				})
			}
		}
		ui.Column().Key("branch-diff-files").Style(s.Width(s.Fill), s.Padding(0, 0, gitSidebarEmptyInset)).Children(func() {
			list(v.files)
		})
	}
}

func branchDiffRowTooltip(path, oldPath string) string {
	path = filepath.ToSlash(path)
	if oldPath != "" {
		path = filepath.ToSlash(oldPath) + " → " + path
	}
	return branchDiffText("gitReadOnly") + ": " + path
}

func (a *App) branchDiffTotals(files []branchDiffFile) (added, deleted int) {
	for _, f := range files {
		if f.Added >= 0 {
			plus, minus := a.diffStats(f.diff, f.Added, f.Deleted)
			added += plus
			deleted += minus
		}
	}
	return added, deleted
}

func branchRef(b git.Branch) string {
	if b.Remote {
		return "refs/remotes/" + b.Name
	}
	return "refs/heads/" + b.Name
}

func (a *App) openBaseBranchPicker(at ui.Rect, target *group) {
	if a.git.root == "" {
		return
	}
	a.showBranchPicker(at, true, target)
}

func (a *App) selectBranchBase(b git.Branch, target *group) {
	ref, name := branchRef(b), b.Name
	if a.git.branchPanel == nil || a.git.branchPanel.baseRef != ref {
		a.git.branchPanel = &branchDiffView{scroll: *ui.NewScrollState(), baseRef: ref, baseName: name, shown: branchDiffFilesAtOnce, collapsed: map[string]bool{}, viewed: map[string]bool{}}
	}
	a.git.branchDiffMode = compareBaseMode
	a.loadBranchDiff(a.git.branchPanel, false)
	a.openBranchDiff(target, ref, name, "")
}

func (a *App) openBranchDiff(g *group, baseRef, baseName, path string) {
	if g == nil {
		g = a.focus
	}
	if g == nil {
		return
	}
	a.git.branchDiffMode = compareBaseMode
	defer bumpGitView(a.git.viewRevision)
	if a.git.branchPanel == nil || a.git.branchPanel.baseRef != baseRef {
		a.git.branchPanel = &branchDiffView{scroll: *ui.NewScrollState(), baseRef: baseRef, baseName: baseName, shown: branchDiffFilesAtOnce, collapsed: map[string]bool{}, viewed: map[string]bool{}}
		a.loadBranchDiff(a.git.branchPanel, false)
	}
	if path != "" {
		a.git.branchPanel.selectedPath = path
	}
	key := branchDiffTab(baseRef)
	if v := g.diffs[key]; v != nil && v.branch != nil {
		defer bumpGitView(v.branch.viewRevision)
		v.branch.jumpPath = path
		if path != "" {
			v.branch.selectedPath = path
		}
		if path == "" {
			v.branch.scroll.ScrollTo(0, 0)
		} else {
			v.branch.reveal(path)
		}
		a.activateIn(g, key)
		return
	}
	panel := a.git.branchPanel
	selectedPath := ""
	if panel.baseRef == baseRef {
		selectedPath = panel.selectedPath
	}
	if path != "" {
		selectedPath = path
	}
	v := &branchDiffView{scroll: *ui.NewScrollState(), baseRef: baseRef, baseName: baseName, shown: branchDiffFilesAtOnce, collapsed: map[string]bool{}, viewed: map[string]bool{}, selectedPath: selectedPath, jumpPath: path}
	if panel.baseRef == baseRef && panel.result != nil && panel.fingerprint == a.git.branchFingerprint {
		*v = *panel
		v.scroll, v.jumpPath, v.selectedPath = *ui.NewScrollState(), path, selectedPath
		v.collapsed = cloneBoolMap(panel.collapsed)
		v.viewed = cloneBoolMap(panel.viewed)
		v.seq = 0
		v.reveal(path)
	} else {
		a.loadBranchDiff(v, false)
	}
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	g.diffs[key] = &gitDiffTab{name: branchDiffText("gitSince") + " " + baseName, branch: v}
	g.addTab(key, len(g.order))
	a.activateIn(g, key)
	a.term.setLayout(a.term.open, false, a.term.view)
}

func (v *branchDiffView) reveal(path string) {
	if path == "" {
		return
	}
	if v.collapsed == nil {
		v.collapsed = map[string]bool{}
	}
	v.collapsed[path] = false
	for i, f := range v.files {
		if f.Path == path {
			v.shown = max(v.shown, i+1)
			return
		}
	}
}

func cloneBoolMap(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func (a *App) refreshBranchDiffs() {
	seen := map[*branchDiffView]bool{}
	refresh := func(v *branchDiffView) {
		if v != nil && !seen[v] {
			seen[v] = true
			a.loadBranchDiff(v, false)
		}
	}
	refresh(a.git.branchPanel)
	for _, g := range a.groups() {
		for _, v := range g.diffs {
			if v != nil {
				refresh(v.branch)
			}
		}
	}
}

func (a *App) loadBranchDiff(v *branchDiffView, force bool) {
	if v == nil || v.baseRef == "" || a.git.root == "" || a.wsCtx == nil || v.loading && !force {
		return
	}
	fingerprint := a.git.branchFingerprint
	if !force && v.fingerprint == fingerprint && (v.result != nil || v.err != "") {
		return
	}
	v.seq++
	v.loading, v.err = true, ""
	bumpGitView(v.revisionSignal())
	seq, gen, baseRef, root, ctx := v.seq, a.gen, v.baseRef, a.git.root, a.gitCtx()
	hadResult := v.result != nil
	previousPatch := v.patch
	swapped := v.swapped
	commitIdx := v.commitIndex
	commitsSnapshot := append([]git.Commit(nil), v.commits...)
	a.safeGo("app/branch_diff/loadBranchDiff", func() {
		commits, _ := git.BranchCommits(ctx, root, baseRef, 200)
		if len(commits) == 0 && len(commitsSnapshot) > 0 {
			commits = commitsSnapshot
		}
		var result git.BranchDiffResult
		var err error
		if commitIdx > 0 && commitIdx <= len(commits) {
			cm := commits[commitIdx-1]
			details, derr := git.Show(ctx, root, cm.Hash)
			err = derr
			if err == nil {
				patch, perr := git.CommitPatch(ctx, root, cm.Hash)
				err = perr
				if err == nil {
					for _, f := range details.Files {
						result.Files = append(result.Files, git.BranchDiffFile{FileStat: f})
					}
					result.Patch = patch
				}
			}
		} else if swapped {
			result, err = git.CompareBranchReversed(ctx, root, baseRef)
		} else {
			result, err = git.CompareBranch(ctx, root, baseRef)
		}
		var files []branchDiffFile
		var saved reviewstate.State
		var stateErr error
		if err == nil {
			saved, stateErr = reviewstate.Load(root, "branch:"+baseRef)
			if !(hadResult && !swapped && commitIdx == 0 && bytes.Equal(previousPatch, result.Patch)) {
				var patches []editor.FilePatch
				patches, err = editor.ParsePatch(string(result.Patch))
				if err == nil {
					files = a.branchDiffFiles(baseRef, result.Files, patches)
				}
			}
		}
		a.post.Post(func() {
			v.commits = commits
			a.acceptBranchDiffWithState(v, seq, gen, baseRef, root, fingerprint, result, files, saved, stateErr, err)
		})
	})
}

func (a *App) branchDiffFiles(baseRef string, stats []git.BranchDiffFile, patches []editor.FilePatch) []branchDiffFile {
	byName := make(map[string]editor.FilePatch, len(patches))
	for _, p := range patches {
		name := p.NewName
		if name == "" {
			name = p.OldName
		}
		byName[name] = p
	}
	files := make([]branchDiffFile, 0, len(stats))
	for _, f := range stats {
		bf := branchDiffFile{FileStat: f.FileStat, untracked: f.Untracked}
		if p, ok := byName[f.Path]; ok {
			bf.binary = p.Binary
			raw, _ := json.Marshal(p)
			bf.fingerprint = reviewstate.Fingerprint("branch:"+baseRef, string(raw))
			if !p.Binary && len(p.Hunks) > 0 {
				bf.diff = a.newEmbeddedPatchDiff(p, true)
				bf.patch = p
			}
		} else {
			bf.fingerprint = reviewstate.Fingerprint("branch:"+baseRef, fmt.Sprintf("%s:%d:%d", f.Path, f.Added, f.Deleted))
		}
		files = append(files, bf)
	}
	return files
}

func (a *App) acceptBranchDiff(v *branchDiffView, seq uint64, gen int, baseRef, root, fingerprint string, result git.BranchDiffResult, files []branchDiffFile, err error) {
	a.acceptBranchDiffWithState(v, seq, gen, baseRef, root, fingerprint, result, files, v.state, nil, err)
}

func (a *App) acceptBranchDiffWithState(v *branchDiffView, seq uint64, gen int, baseRef, root, fingerprint string, result git.BranchDiffResult, files []branchDiffFile, saved reviewstate.State, stateErr, err error) {
	if a.gen != gen || a.git.root != root || v.seq != seq || v.baseRef != baseRef {
		return
	}
	v.loading = false
	defer bumpGitView(v.revisionSignal())
	defer bumpGitView(a.git.viewRevision)
	if err != nil {
		v.err = gitErrLine(err)
		v.fingerprint = fingerprint
		return
	}
	v.root = root
	if stateErr != nil {
		v.stateCorrupt = true
		a.fail(stateErr.Error())
		if v.state.Viewed == nil {
			v.state.Viewed = map[string]string{}
		}
	} else {
		v.stateCorrupt = false
		if saved.Viewed == nil {
			saved.Viewed = map[string]string{}
		}
		for path, fp := range v.state.Viewed {
			if fp != "" {
				saved.Viewed[path] = fp
			}
		}
		v.state = saved
	}
	if v.result != nil && bytes.Equal(v.patch, result.Patch) {
		v.result, v.fingerprint = &result, fingerprint
		v.reveal(v.jumpPath)
		return
	}
	v.viewed = map[string]bool{}
	for _, f := range files {
		if f.fingerprint != "" && v.state.Viewed[f.Path] == f.fingerprint {
			v.viewed[f.Path] = true
			if v.collapsed == nil {
				v.collapsed = map[string]bool{}
			}
			v.collapsed[f.Path] = true
		}
	}
	v.result, v.files, v.patch, v.fingerprint = &result, files, bytes.Clone(result.Patch), fingerprint
	if !v.swapped && v.commitIndex == 0 {
		for i := range v.files {
			if v.files[i].diff != nil && !v.files[i].binary {
				autoLoad := v.files[i].Path == v.selectedPath || len(v.files) <= 10
				a.bindEditableWorkingDiff(v.files[i].diff, v.files[i].patch, v.root, v.files[i].Path, autoLoad)
			}
		}
	}
	if v.shown == 0 {
		v.shown = branchDiffFilesAtOnce
	}
	v.reveal(v.jumpPath)
}

func (a *App) branchDiffContent(g *group, v *branchDiffView) {
	ui.DynamicOn(v.revisionSignal().Get, func(uint64) {
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
			scope := "branch:" + v.baseRef
			for i := range v.files {
				if v.files[i].diff != nil {
					a.attachLocalNotesToDiff(v.root, scope, &v.state, v.stateCorrupt, &v.notesUI, v.files[i].Path, "", v.files[i].diff, func() {
						bumpGitView(v.revisionSignal())
					})
				}
			}
			a.branchDiffDocument(g, v)
			a.localNotesComposerAndDrawer(v.root, scope, branchDiffText("gitSince")+" "+v.baseName, &v.state, v.stateCorrupt, &v.notesUI, func() {
				bumpGitView(v.revisionSignal())
			})
		})
	})
}

func (a *App) branchDiffDocument(g *group, v *branchDiffView) {
	switch {
	case v.loading && v.result == nil:
		ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
			ui.Spinner()
			ui.Text(branchDiffText("gitReadingBranchDiff")).Style(s.FontSize(13), s.TextColor(mutedColor))
		})
	case v.err != "":
		ui.Text(v.err).Style(s.FontSize(13), s.TextColor(errColor), s.Padding(16))
	case v.result == nil:
		ui.Text(branchDiffText("gitReadingBranchDiff")).Style(s.FontSize(13), s.TextColor(mutedColor), s.Padding(16))
	case len(v.files) == 0:
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(branchDiffText("gitNoBranchChanges")).Style(s.FontSize(14), s.TextColor(mutedColor))
		})
	case v.singleFile:
		idx := v.activeFileIndex()
		if idx < 0 {
			return
		}
		f := v.files[idx]
		vis := v.visibleIndices()
		if len(vis) == 0 {
			for i := range v.files {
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
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
			p := colors()
			ui.Row().Style(s.Width(s.Fill), s.Height(30), s.Padding(0, 10), s.Gap(8), s.Align(s.Center), s.Background(p.Card), s.BorderColor(p.Separator), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				glyphButton(icons.Back, locales.MsgPreviousFile(), locales.MsgPreviousFile(), false, len(vis) <= 1).OnClick(func() {
					prev := vis[(visPos-1+len(vis))%len(vis)]
					v.selectedPath = v.files[prev].Path
					bumpGitView(v.revisionSignal())
				})
				ui.Textf("%d / %d", visPos+1, len(vis)).Style(s.FontSize(11), s.TextColor(mutedColor), s.SingleLine(true))
				glyphButton(icons.Forward, locales.MsgNextFile(), locales.MsgNextFile(), false, len(vis) <= 1).OnClick(func() {
					next := vis[(visPos+1)%len(vis)]
					v.selectedPath = v.files[next].Path
					bumpGitView(v.revisionSignal())
				})
				fileIcon(filepath.Base(f.Path), 14)
				ui.Text(filepath.ToSlash(f.Path)).Style(s.FontSize(12), s.FontWeight(s.Bold), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1)).TruncateMiddle()
				ui.Box().Style(s.Grow(1))
				glyphButton(icons.GitOpen, locales.CommandJumpToSource(), locales.CommandJumpToSource(), false, false).OnClick(func() {
					a.jumpToSourcePath(g, v.root, f.Path, diffTargetLine(f.diff))
				})
				viewed := ui.NewSignal(v.viewed[f.Path])
				ui.Checkbox(viewed, branchDiffText("gitViewed")).Key("b-single-viewed:"+f.Path).Style(s.FontSize(11), s.NoShrink(true)).OnChange(func() {
					a.setBranchFileViewed(v, f.Path, viewed.Get(), true)
				})
			})
			if f.diff != nil {
				if !v.swapped && v.commitIndex == 0 && !f.diff.Editable {
					a.bindEditableWorkingDiff(f.diff, f.patch, v.root, f.Path, true)
				}
				f.diff.FitContent = false
				if a.diffChangesHidden(f.diff) {
					a.hiddenWhitespaceDiff()
				} else {
					editor.DiffView(f.diff).Key("branch-single:"+f.Path).Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))
				}
			} else if f.binary {
				ui.Text(branchDiffText("gitBinaryNotShown")).Style(s.FontSize(12), s.TextColor(mutedColor), s.Padding(12))
			} else {
				ui.Text(branchDiffText("gitNoTextDiff")).Style(s.FontSize(12), s.TextColor(mutedColor), s.Padding(12))
			}
		})
	default:
		ui.ScrollView().Key(v.baseRef).Style(s.Grow(1), s.Width(s.Fill)).TrackScroll(&v.scroll).Label(branchDiffText("gitCompareAgainstBase")).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12, 16, 16)).Children(func() {
				vis := v.visibleIndices()
				rendered := 0
				for _, i := range vis {
					f := v.files[i]
					if rendered >= v.shown {
						rest := len(vis) - rendered
						ui.Button(branchDiffMoreFiles(rest)).Style(s.FontSize(12)).OnClick(func() {
							v.shown += branchDiffFilesAtOnce
							bumpGitView(v.revisionSignal())
						})
						return
					}
					if rendered > 0 {
						ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(separatorColor))
					}
					rendered++
					a.activityRegion(ui.Column().Key(f.Path), filepath.Join(v.root, f.Path), true).Style(s.Width(s.Fill)).Children(func() {
						header := ui.Row().Style(s.Width(s.Fill), s.Height(28), s.Padding(0, 8), s.Gap(8), s.Align(s.Center), s.Cursor(s.CursorPointer)).Label(f.Path)
						header.Style(hoverBackground(pillColor))
						header.OnClick(func() { v.collapsed[f.Path] = !v.collapsed[f.Path]; bumpGitView(v.viewRevision) })
						if v.jumpPath == f.Path {
							header.ScrollIntoView(ui.ScrollIntoViewOptions{})
							v.jumpPath = ""
						}
						header.Children(func() {
							turn := float32(90)
							if v.collapsed[f.Path] {
								turn = 0
							}
							symbolIcon(icons.Chevron, 9, colors().Muted).Style(s.Rotate(turn))
							fileIcon(filepath.Base(f.Path), 14)
							name := filepath.ToSlash(f.Path)
							if f.OldPath != "" {
								name = filepath.ToSlash(f.OldPath) + " → " + name
							}
							nameText := ui.Text(name).Style(s.FontSize(12), s.FontWeight(s.Bold), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1)).TruncateMiddle()
							if v.viewed[f.Path] {
								nameText.Style(s.TextColor(mutedColor))
							}
							ui.Box().Style(s.Grow(1))
							if f.untracked {
								ui.Text(branchDiffText("gitUntracked")).Style(s.FontSize(10), s.TextColor(mutedColor))
							}
							if f.Added < 0 {
								ui.Text(branchDiffText("gitBinary")).Style(s.FontSize(11), s.TextColor(mutedColor))
							} else {
								added, deleted := a.diffStats(f.diff, f.Added, f.Deleted)
								ui.Textf("+%d", added).Style(s.FontSize(11), s.TextColor(a.gitStatusColor('A')))
								ui.Textf("−%d", deleted).Style(s.FontSize(11), s.TextColor(a.gitStatusColor('D')))
							}
							viewed := ui.NewSignal(v.viewed[f.Path])
							ui.Checkbox(viewed, branchDiffText("gitViewed")).Key("viewed:"+f.Path).Style(s.FontSize(11), s.NoShrink(true)).OnChange(func() {
								a.setBranchFileViewed(v, f.Path, viewed.Get(), false)
							})
						})
						if v.collapsed[f.Path] {
							return
						}
						switch {
						case f.diff != nil && a.diffChangesHidden(f.diff):
							a.hiddenWhitespaceDiff()
						case f.diff != nil:
							embeddedPatchDiffView(f.diff)
						case f.binary:
							ui.Text(branchDiffText("gitBinaryNotShown")).Style(s.FontSize(12), s.TextColor(mutedColor), s.Padding(8, 10))
						default:
							ui.Text(branchDiffText("gitNoTextDiff")).Style(s.FontSize(12), s.TextColor(mutedColor), s.Padding(8, 10))
						}
					})
				}
			})
		})
	}
}

func (a *App) branchDiffStatusBar(g *group, v *branchDiffView) {
	ui.DynamicOn(v.revisionSignal().Get, func(uint64) {
		palette := colors()
		baseTint, treeTint := laneColor(1), laneColor(3)
		baseBackground := palette.WarnBg
		treeBackground := palette.Editor.Mix(treeTint, 0.14)
		ui.Row().Style(s.Width(s.Fill), s.Height(26), s.Padding(0, 8), s.Gap(7), s.Align(s.Center), s.BorderColor(palette.Separator), s.Background(palette.Editor), s.BorderWidth(1, 0, 0, 0)).Children(func() {
			base := ui.ButtonBase().Label(branchDiffText("gitChangeBase")).Tooltip(branchDiffText("gitChangeBase")).
				Style(s.Height(20), s.Padding(0, 7), s.Radius(10)).KeepFocus()
			base.Style(s.Background(baseBackground))
			base.Style(s.Hover(s.Background(baseBackground.Mix(palette.Text, 0.06))))
			base.Children(func() {
				ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
					ui.Text(branchDiffText("gitBase")+" "+v.baseName).Style(s.FontSize(11), s.TextColor(palette.Text.Mix(baseTint, 0.22)), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
					symbolIcon(icons.Chevron, 9, palette.Muted)
				})
			})
			base.OnClick(func() {
				a.openBaseBranchPicker(base.Bounds(), g)
			})
			ui.Text("→").Style(s.FontSize(11), s.TextColor(palette.Dim), s.SingleLine(true))
			targetLabel := branchDiffText("gitWorkingTree")
			if v.swapped {
				targetLabel = branchDiffText("gitBase") + " " + v.baseName
			}
			ui.Row().Style(s.Height(20), s.Padding(0, 7), s.Radius(10), s.Align(s.Center), s.Background(treeBackground)).Children(func() {
				ui.Text(targetLabel).Style(s.FontSize(11), s.TextColor(palette.Text.Mix(treeTint, 0.22)), s.SingleLine(true))
			})
			ui.Button(locales.MsgSwapSides()).Style(s.FontSize(11), s.Height(20), s.Padding(0, 6)).OnClick(func() {
				a.toggleBranchDiffSwap(v)
			})
			if len(v.commits) > 0 {
				a.branchCommitStepper(v)
			}
			ui.Box().Style(s.Grow(1))
			if v.result != nil {
				added, deleted := a.branchDiffTotals(v.files)
				ui.Textf("%d", len(v.files)).Style(s.FontSize(11), s.TextColor(palette.Muted), s.SingleLine(true))
				ui.Textf("+%d", added).Style(s.FontSize(11), s.TextColor(a.gitStatusColor('A')), s.SingleLine(true))
				ui.Textf("−%d", deleted).Style(s.FontSize(11), s.TextColor(a.gitStatusColor('D')), s.SingleLine(true))
			}
			refresh := glyphButton(icons.Refresh, branchDiffText("gitRefreshComparison"), branchDiffText("gitRefreshComparison"), false, v.loading)
			refresh.OnClick(func() {
				a.loadBranchDiff(v, true)
			})
		})
	})
}

func (a *App) toggleBranchDiffSwap(v *branchDiffView) {
	if v == nil {
		return
	}
	v.swapped = !v.swapped
	v.commitIndex = 0
	v.result = nil
	v.patch = nil
	a.loadBranchDiff(v, true)
}

func (a *App) selectBranchCommit(v *branchDiffView, idx int) {
	if v == nil {
		return
	}
	if idx < 0 || idx > len(v.commits) {
		return
	}
	v.commitIndex = idx
	v.swapped = false
	v.result = nil
	v.patch = nil
	a.loadBranchDiff(v, true)
}

func (a *App) branchCommitStepper(v *branchDiffView) {
	label := locales.MsgAllCommits()
	if v.commitIndex > 0 && v.commitIndex <= len(v.commits) {
		cm := v.commits[v.commitIndex-1]
		label = fmt.Sprintf("%d/%d %s", v.commitIndex, len(v.commits), cm.Short)
	}
	ui.Row().Style(s.Gap(3), s.Align(s.Center)).Children(func() {
		glyphButton(icons.Back, locales.MsgPreviousCommit(), locales.MsgPreviousCommit(), false, v.commitIndex <= 0).OnClick(func() {
			a.selectBranchCommit(v, v.commitIndex-1)
		})
		ui.Button(label).Style(s.FontSize(11), s.Height(20), s.Padding(0, 6)).OnClick(func() {
			if v.commitIndex > 0 {
				a.selectBranchCommit(v, 0)
			} else if len(v.commits) > 0 {
				a.selectBranchCommit(v, 1)
			}
		})
		glyphButton(icons.Forward, locales.MsgNextCommit(), locales.MsgNextCommit(), false, v.commitIndex >= len(v.commits)).OnClick(func() {
			a.selectBranchCommit(v, v.commitIndex+1)
		})
	})
}
