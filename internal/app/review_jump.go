package app

import (
	"math"
	"path/filepath"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/workspace"
	"see/locales"
)

const diffAutoSplitWidth float32 = 720

func (a *App) setActiveDiffPaneWidth(w float32) {
	if w > 0 {
		a.activeDiffPaneW.Store(math.Float32bits(w))
	}
}

func (a *App) activeDiffPaneWidth() float32 {
	return math.Float32frombits(a.activeDiffPaneW.Load())
}

// diffLayoutMode is the single reading of the configured diff layout.
// An unchosen layout shows as Auto in settings, so it behaves like auto;
// the legacy DiffUnified flag still selects unified for configs written
// before the layout setting existed.
func (a *App) diffLayoutMode() string {
	switch a.cfg.DiffLayout {
	case "auto", "unified", "split":
		return a.cfg.DiffLayout
	default:
		if a.cfg.DiffUnified {
			return "unified"
		}
		return "auto"
	}
}

func (a *App) resolveDiffLayout(paneWidth float32) editor.DiffLayout {
	switch a.diffLayoutMode() {
	case "unified":
		return editor.DiffUnified
	case "auto":
		if paneWidth > 0 && paneWidth < diffAutoSplitWidth {
			return editor.DiffUnified
		}
		return editor.DiffSplit
	default:
		return editor.DiffSplit
	}
}

func (a *App) effectiveDiffUnified() bool {
	return a.resolveDiffLayout(a.activeDiffPaneWidth()) == editor.DiffUnified
}

func (a *App) effectiveDiffUnifiedFor(g *group) bool {
	var w float32
	if g != nil {
		w = g.focusHandle.Bounds().W
	}
	if w <= 0 {
		w = a.activeDiffPaneWidth()
	}
	return a.resolveDiffLayout(w) == editor.DiffUnified
}

func (a *App) syncPRReviewDiffLayouts(r *pullRequestReview, autoLayout editor.DiffLayout) bool {
	if r == nil {
		return false
	}
	isAuto := a.diffLayoutMode() == "auto"
	changed := false
	applySlice := func(files []reviewFile) {
		for i := range files {
			d := files[i].diff
			if d == nil {
				continue
			}
			want := autoLayout
			if isAuto && isOneSidedPatch(files[i].FilePatch) {
				want = editor.DiffUnified
			}
			if d.Layout != want {
				d.Layout = want
				d.Refresh()
				changed = true
			}
		}
	}
	for s := range r.scopes {
		applySlice(r.scopes[s])
	}
	for _, cf := range r.commitFiles {
		applySlice(cf)
	}
	applySlice(r.stack.overviewFiles)
	return changed
}

func (a *App) syncGroupDiffLayout(g *group, layout editor.DiffLayout) {
	if g == nil {
		return
	}
	changed := false
	for _, v := range g.diffs {
		if v == nil {
			continue
		}
		if v.review != nil {
			a.syncPRReviewDiffLayouts(v.review, layout)
			continue
		}
		tabChanged := false
		for _, d := range v.diffStates() {
			if d != nil && d.Layout != layout {
				d.Layout = layout
				d.Refresh()
				tabChanged = true
			}
		}
		if tabChanged {
			v.bumpView()
			changed = true
		}
	}
	if changed {
		g.touch()
	}
}

// toggleDiffLayout shows every diff inline, or side by side again, and
// keeps the choice for the next ones.
func (a *App) toggleDiffLayout() {
	unified := !a.effectiveDiffUnified()
	a.cfg.DiffUnified = unified
	if unified {
		a.cfg.DiffLayout = "unified"
	} else {
		a.cfg.DiffLayout = "split"
	}
	a.refreshAllDiffPrefs()
	a.saveConfig()
}

func (a *App) toggleDiffConnectors() {
	a.cfg.DiffNoConnectors = !a.cfg.DiffNoConnectors
	a.refreshAllDiffPrefs()
	a.saveConfig()
}

func (a *App) refreshAllDiffPrefs() {
	for _, g := range a.groups() {
		for _, v := range g.diffs {
			if v == nil {
				continue
			}
			if v.review != nil {
				r := v.review
				applySlice := func(files []reviewFile) {
					for i := range files {
						if files[i].diff != nil {
							a.applyPRFileDiffLayout(files[i].diff, files[i].FilePatch)
						}
					}
				}
				for s := range r.scopes {
					applySlice(r.scopes[s])
				}
				for _, cf := range r.commitFiles {
					applySlice(cf)
				}
				applySlice(r.stack.overviewFiles)
				v.bumpView()
				continue
			}
			for _, d := range v.diffStates() {
				a.applyDiffPrefs(d)
			}
			v.bumpView()
		}
		g.touch()
	}
}

func diffTargetLine(d *editor.DiffState) int {
	if d == nil {
		return 0
	}
	if sel, ok := d.SelectedLines(); ok {
		if sel.Side == editor.DiffNew {
			return max(0, sel.Start)
		}
		for _, h := range d.Hunks() {
			if sel.Start >= h.OldStart && sel.Start <= max(h.OldEnd, h.OldStart) {
				return max(0, h.NewStart)
			}
		}
	}
	hunks := d.Hunks()
	if i, inside := d.CurrentHunk(); inside && i >= 0 && i < len(hunks) {
		pos := d.CursorPos()
		if d.ActiveSide() == editor.DiffNew && pos.Line >= 0 {
			return pos.Line
		}
		return max(0, hunks[i].NewStart)
	}
	if d.ActiveSide() == editor.DiffNew {
		if pos := d.CursorPos(); pos.Line > 0 {
			return pos.Line
		}
	}
	if len(hunks) > 0 {
		return max(0, hunks[0].NewStart)
	}
	return 0
}

func diffHasHunks(v *gitDiffTab) bool {
	if v == nil {
		return false
	}
	for _, d := range v.diffStates() {
		if d != nil && len(d.Hunks()) > 0 {
			return true
		}
	}
	return false
}

func (a *App) diffSourceTarget(v *gitDiffTab) (root, rel string, line int, ok bool) {
	if v == nil {
		return "", "", 0, false
	}
	root = a.gitDiffRoot(v)
	if root == "" {
		root = a.root
	}
	switch {
	case v.branch != nil:
		b := v.branch
		if b.root != "" {
			root = b.root
		}
		if len(b.files) == 0 {
			return "", "", 0, false
		}
		idx := b.activeFileIndex()
		f := b.files[idx]
		return root, f.Path, diffTargetLine(f.diff), true
	case v.uncommitted != nil:
		u := v.uncommitted
		if u.root != "" {
			root = u.root
		}
		idx := u.activeFileIndex()
		if idx < 0 {
			return "", "", 0, false
		}
		f := u.files[idx]
		return root, f.change.Path, diffTargetLine(f.diff), true
	case v.review != nil:
		r := v.review
		if r.externalRepo || !a.workspaceTrusted() {
			return "", "", 0, false
		}
		if r.root != "" {
			root = r.root
		}
		files := r.activeFiles()
		idx := r.activeFileIndex()
		if idx < 0 || idx >= len(files) || filepath.IsAbs(files[idx].path) {
			return "", "", 0, false
		}
		f := files[idx]
		line0 := 0
		if f.diff != nil {
			if fl, ok2 := patchBufLineToFileLine(f.FilePatch, editor.DiffNew, diffTargetLine(f.diff)); ok2 {
				line0 = max(0, fl-1)
			}
		} else if len(f.Hunks) > 0 {
			line0 = max(0, f.Hunks[0].NewStart-1)
		}
		return root, f.path, line0, root != "" && f.path != ""
	case v.commit != nil:
		return a.commitSourceTarget(root, v.commit)
	case v.log != nil && v.log.detail != nil:
		return a.commitSourceTarget(root, v.log.detail)
	case v.revision != nil:
		return "", v.revision.path, diffTargetLine(v.state), v.revision.path != ""
	case v.localHistory != nil:
		return "", v.localHistory.path, diffTargetLine(v.state), v.localHistory.path != ""
	case v.state != nil && v.name != "":
		if filepath.IsAbs(v.name) {
			return "", v.name, diffTargetLine(v.state), true
		}
		return root, v.name, diffTargetLine(v.state), true
	default:
		return "", "", 0, false
	}
}

func (a *App) commitSourceTarget(root string, cv *commitView) (string, string, int, bool) {
	if cv == nil || len(cv.files) == 0 {
		return "", "", 0, false
	}
	if cv.selectedPath != "" {
		for _, f := range cv.files {
			if f.path == cv.selectedPath {
				return root, f.path, diffTargetLine(f.diff), true
			}
		}
	}
	for _, f := range cv.files {
		if f.diff != nil {
			return root, f.path, diffTargetLine(f.diff), true
		}
	}
	return root, cv.files[0].path, 0, true
}

func (a *App) jumpToDiffSource() bool {
	if a.focus == nil {
		return false
	}
	return a.jumpToDiffSourceIn(a.focus)
}

func (a *App) jumpToDiffSourceIn(g *group) bool {
	if g == nil || !isDiffTab(g.active) {
		return false
	}
	v := g.diffs[g.active]
	if v == nil {
		return false
	}
	root, rel, line, ok := a.diffSourceTarget(v)
	if !ok || rel == "" {
		return false
	}
	return a.jumpToSourcePath(g, root, rel, line)
}

func (a *App) jumpToSourcePath(g *group, root, rel string, line int) bool {
	if rel == "" {
		return false
	}
	var abs string
	if filepath.IsAbs(rel) {
		abs = filepath.Clean(rel)
	} else {
		if root == "" {
			root = a.git.root
		}
		if root == "" {
			root = a.root
		}
		p, err := workspace.JoinRel(root, rel)
		if err != nil {
			a.fail(locales.MsgSourceFileMissing())
			return false
		}
		abs = p
	}
	if g != nil {
		a.setFocusedGroup(g)
	}
	pos := &editor.Pos{Line: max(0, line)}
	a.openFile(abs, pos)
	return true
}

type multiFileDiffEntry struct {
	path string
	diff *editor.DiffState
}

func (a *App) stepMultiFileChange(v *gitDiffTab, dir int) bool {
	if v == nil {
		return false
	}
	switch {
	case v.branch != nil:
		return a.stepBranchDiffChange(v.branch, dir)
	case v.uncommitted != nil:
		return a.stepUncommittedReviewChange(v.uncommitted, dir)
	case v.review != nil:
		return a.stepPRReviewChange(v.review, dir)
	case v.commit != nil:
		return a.stepCommitDiffChange(v.commit, dir)
	case v.log != nil && v.log.detail != nil:
		return a.stepCommitDiffChange(v.log.detail, dir)
	default:
		return false
	}
}

func (a *App) stepBranchDiffChange(b *branchDiffView, dir int) bool {
	if b == nil || len(b.files) == 0 {
		return false
	}
	entries := make([]multiFileDiffEntry, 0, len(b.files))
	for _, f := range b.files {
		if b.unviewedOnly && b.viewed[f.Path] {
			continue
		}
		if f.diff != nil && len(f.diff.Hunks()) > 0 {
			entries = append(entries, multiFileDiffEntry{path: f.Path, diff: f.diff})
		}
	}
	path, hunk, ok := nextMultiFileHunk(entries, b.selectedPath, dir)
	if !ok {
		return false
	}
	b.selectedPath = path
	b.jumpPath = path
	b.reveal(path)
	for _, e := range entries {
		if e.path == path {
			e.diff.GoToHunk(hunk)
			break
		}
	}
	if a.git.branchPanel != nil && a.git.branchPanel.baseRef == b.baseRef {
		a.git.branchPanel.selectedPath = path
	}
	bumpGitView(b.viewRevision)
	bumpGitView(a.git.viewRevision)
	return true
}

func (a *App) stepCommitDiffChange(cv *commitView, dir int) bool {
	if cv == nil || len(cv.files) == 0 {
		return false
	}
	entries := make([]multiFileDiffEntry, 0, len(cv.files))
	for _, f := range cv.files {
		if f.diff != nil && len(f.diff.Hunks()) > 0 {
			entries = append(entries, multiFileDiffEntry{path: f.path, diff: f.diff})
		}
	}
	path, hunk, ok := nextMultiFileHunk(entries, cv.selectedPath, dir)
	if !ok {
		return false
	}
	cv.selectedPath = path
	for _, e := range entries {
		if e.path == path {
			e.diff.GoToHunk(hunk)
			break
		}
	}
	bumpGitView(cv.viewRevision)
	return true
}

func (a *App) stepUncommittedReviewChange(u *uncommittedReviewView, dir int) bool {
	if u == nil || len(u.files) == 0 {
		return false
	}
	entries := make([]multiFileDiffEntry, 0, len(u.files))
	for _, f := range u.files {
		if u.unviewedOnly && u.viewed[f.key] {
			continue
		}
		if f.diff != nil && len(f.diff.Hunks()) > 0 {
			entries = append(entries, multiFileDiffEntry{path: f.key, diff: f.diff})
		}
	}
	key, hunk, ok := nextMultiFileHunk(entries, u.selectedKey, dir)
	if !ok {
		return false
	}
	u.selectFile(key, "")
	for _, e := range entries {
		if e.path == key {
			e.diff.GoToHunk(hunk)
			break
		}
	}
	bumpGitView(u.viewRevision)
	return true
}

func (a *App) stepPRReviewChange(v *pullRequestReview, dir int) bool {
	if v == nil {
		return false
	}
	files := v.activeFiles()
	if len(files) == 0 {
		return false
	}
	entries := make([]multiFileDiffEntry, 0, len(files))
	for i := range files {
		if v.unviewedOnly && v.isFileViewed(files[i]) {
			continue
		}
		d, _ := a.ensurePRFileDiff(v, &files[i])
		if d != nil && len(d.Hunks()) > 0 {
			entries = append(entries, multiFileDiffEntry{path: files[i].path, diff: d})
		}
	}
	path, hunk, ok := nextMultiFileHunk(entries, v.selected, dir)
	if !ok {
		return false
	}
	v.revealPath(path)
	v.jump = ""
	v.jumpHunkFile = path
	v.jumpHunkIdx = hunk
	for _, e := range entries {
		if e.path == path {
			e.diff.GoToHunk(hunk)
			e.diff.Focus()
			break
		}
	}
	v.refreshView()
	v.refreshNav()
	return true
}

func nextMultiFileHunk(entries []multiFileDiffEntry, currentPath string, dir int) (string, int, bool) {
	if len(entries) == 0 {
		return "", 0, false
	}
	idx := -1
	for i, e := range entries {
		if e.path == currentPath {
			idx = i
			break
		}
	}
	if idx < 0 {
		if dir < 0 {
			last := entries[len(entries)-1]
			return last.path, max(0, len(last.diff.Hunks())-1), true
		}
		return entries[0].path, 0, true
	}
	cur := entries[idx]
	n := len(cur.diff.Hunks())
	curHunk, inside := cur.diff.CurrentHunk()
	if dir >= 0 {
		next := curHunk + 1
		if !inside {
			next = curHunk + 1
		}
		if next < n {
			return cur.path, max(0, next), true
		}
		nextFile := entries[(idx+1)%len(entries)]
		return nextFile.path, 0, true
	}
	prev := curHunk
	if inside {
		prev = curHunk - 1
	}
	if prev >= 0 && prev < n {
		return cur.path, prev, true
	}
	prevFile := entries[(idx-1+len(entries))%len(entries)]
	return prevFile.path, max(0, len(prevFile.diff.Hunks())-1), true
}
