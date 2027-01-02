package app

import (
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
	"see/internal/workspace"
	"see/locales"
)

const uncommittedFilesAtOnce = 20

type uncommittedReviewFile struct {
	key         string
	change      git.Change
	staged      bool
	untracked   bool
	binary      bool
	err         string
	fingerprint string
	diff        *editor.DiffState
	patch       editor.FilePatch
	partial     *gitPartialPatch
	added       int
	deleted     int
}

type uncommittedReviewView struct {
	viewRevision *ui.Signal[uint64]
	root         string
	files        []uncommittedReviewFile
	loading      bool
	err          string
	seq          uint64
	shown        int
	collapsed    map[string]bool
	viewed       map[string]bool
	state        reviewstate.State
	stateCorrupt bool
	notesUI      localNotesUI
	unviewedOnly bool
	singleFile   bool
	selectedKey  string
	selectedPath string
	jumpKey      string
	scroll       ui.ScrollState
}

func (v *uncommittedReviewView) viewedCount() (int, int) {
	viewed := 0
	for _, f := range v.files {
		if v.viewed[f.key] {
			viewed++
		}
	}
	return viewed, len(v.files)
}

func (v *uncommittedReviewView) nextUnviewedKey(after string) string {
	if len(v.files) == 0 {
		return ""
	}
	start := -1
	for i, f := range v.files {
		if f.key == after {
			start = i
			break
		}
	}
	for off := 1; off <= len(v.files); off++ {
		f := v.files[(start+off)%len(v.files)]
		if !v.viewed[f.key] {
			return f.key
		}
	}
	return ""
}

func (a *App) setUncommittedFileViewed(v *uncommittedReviewView, key string, on, advance bool) {
	if v == nil || key == "" {
		return
	}
	var fp string
	for _, f := range v.files {
		if f.key == key {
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
	v.viewed[key] = on
	v.collapsed[key] = on
	if on && fp != "" {
		v.state.Viewed[key] = fp
	} else {
		delete(v.state.Viewed, key)
	}
	if v.root != "" {
		a.saveReviewStateAsync(v.root, "uncommitted", v.state, v.stateCorrupt, nil)
	}
	if on && advance {
		if next := v.nextUnviewedKey(key); next != "" {
			v.selectFile(next, "")
			return
		}
	}
	bumpGitView(v.revisionSignal())
}

func (v *uncommittedReviewView) revisionSignal() *ui.Signal[uint64] {
	if v.viewRevision == nil {
		v.viewRevision = ui.NewSignal(uint64(0))
	}
	return v.viewRevision
}

func (v *uncommittedReviewView) setSingleFile(on bool) {
	v.singleFile = on
	if on && v.selectedKey == "" && len(v.files) > 0 {
		v.selectedKey = v.files[0].key
		v.selectedPath = v.files[0].change.Path
	}
	bumpGitView(v.revisionSignal())
}

func (v *uncommittedReviewView) selectFile(key, path string) {
	if key == "" && path != "" {
		for _, f := range v.files {
			if f.change.Path == path {
				key = f.key
				break
			}
		}
	}
	if key == "" {
		return
	}
	v.selectedKey = key
	if path != "" {
		v.selectedPath = path
	} else {
		for _, f := range v.files {
			if f.key == key {
				v.selectedPath = f.change.Path
				break
			}
		}
	}
	v.jumpKey = key
	if v.collapsed == nil {
		v.collapsed = map[string]bool{}
	}
	v.collapsed[key] = false
	for i, f := range v.files {
		if f.key == key {
			v.shown = max(v.shown, i+1)
			break
		}
	}
	bumpGitView(v.revisionSignal())
}

func (v *uncommittedReviewView) visibleIndices() []int {
	if !v.unviewedOnly {
		idx := make([]int, len(v.files))
		for i := range v.files {
			idx[i] = i
		}
		return idx
	}
	var idx []int
	for i, f := range v.files {
		if !v.viewed[f.key] {
			idx = append(idx, i)
		}
	}
	return idx
}

func (v *uncommittedReviewView) activeFileIndex() int {
	if len(v.files) == 0 {
		return -1
	}
	for i, f := range v.files {
		if f.key == v.selectedKey {
			if !v.unviewedOnly || !v.viewed[f.key] {
				return i
			}
			break
		}
	}
	if v.selectedPath != "" {
		for i, f := range v.files {
			if f.change.Path == v.selectedPath && (!v.unviewedOnly || !v.viewed[f.key]) {
				return i
			}
		}
	}
	if vis := v.visibleIndices(); len(vis) > 0 {
		return vis[0]
	}
	return 0
}

func uncommittedReviewTabKey(root string) string {
	return diffTabPrefix + "uncommitted:" + root
}

func uncommittedFileKey(staged bool, path string) string {
	if staged {
		return "staged:" + path
	}
	return "unstaged:" + path
}

func reviewUIText(key string) string {
	return locales.Catalog.Format(i18n.Locale(), key, nil)
}

func (a *App) diffViewedControls(v *gitDiffTab) {
	if v == nil {
		return
	}
	var viewed, total int
	var unviewedOnly bool
	var toggle func()
	switch {
	case v.uncommitted != nil:
		u := v.uncommitted
		viewed, total = u.viewedCount()
		unviewedOnly = u.unviewedOnly
		toggle = func() {
			u.unviewedOnly = !u.unviewedOnly
			bumpGitView(u.revisionSignal())
		}
	case v.branch != nil:
		b := v.branch
		viewed, total = b.viewedCount()
		unviewedOnly = b.unviewedOnly
		toggle = func() {
			b.unviewedOnly = !b.unviewedOnly
			bumpGitView(b.revisionSignal())
		}
	case v.review != nil && v.review.hasLoadedContent():
		r := v.review
		viewed, total = r.viewedCount()
		unviewedOnly = r.unviewedOnly
		toggle = func() {
			r.unviewedOnly = !r.unviewedOnly
			r.navTree = nil
			r.refreshNav()
			r.refreshView()
		}
	default:
		return
	}
	if total == 0 {
		return
	}
	ui.Textf("%s %d / %d", branchDiffText("gitViewed"), viewed, total).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(mutedColor), s.SingleLine(true), s.NoShrink(true))
	glyphToggle(icons.Check, locales.MsgUnviewedOnly(), locales.MsgUnviewedOnly(), unviewedOnly, false).OnClick(toggle)
	switch {
	case v.uncommitted != nil:
		u := v.uncommitted
		ui.Button(fmt.Sprintf("%s · %d", locales.MsgReviewNotes(), len(u.state.Notes))).Style(s.FontSize(11), s.Height(20), s.Padding(0, 6)).OnClick(func() {
			u.notesUI.drawerOpen = !u.notesUI.drawerOpen
			u.notesUI.anchor = localNoteAnchor{}
			bumpGitView(u.revisionSignal())
		})
	case v.branch != nil:
		b := v.branch
		ui.Button(fmt.Sprintf("%s · %d", locales.MsgReviewNotes(), len(b.state.Notes))).Style(s.FontSize(11), s.Height(20), s.Padding(0, 6)).OnClick(func() {
			b.notesUI.drawerOpen = !b.notesUI.drawerOpen
			b.notesUI.anchor = localNoteAnchor{}
			bumpGitView(b.revisionSignal())
		})
	}
}

func (a *App) openUncommittedReview(g *group, focusPath string) {
	root := a.git.root
	if root == "" {
		return
	}
	a.openUncommittedReviewAt(g, root, focusPath, false)
}

func (a *App) openUncommittedReviewAt(g *group, root, focusPath string, staged bool) {
	if g == nil {
		g = a.focus
	}
	if g == nil || root == "" {
		return
	}
	key := uncommittedReviewTabKey(root)
	if existing := g.diffs[key]; existing != nil && existing.uncommitted != nil {
		if focusPath != "" {
			existing.uncommitted.selectFile(uncommittedFileKey(staged, focusPath), focusPath)
		}
		a.activateIn(g, key)
		a.loadUncommittedReview(existing.uncommitted, false)
		return
	}
	v := &uncommittedReviewView{
		scroll:       *ui.NewScrollState(),
		root:         root,
		shown:        uncommittedFilesAtOnce,
		collapsed:    map[string]bool{},
		viewed:       map[string]bool{},
		selectedPath: focusPath,
	}
	if focusPath != "" {
		v.selectedKey = uncommittedFileKey(staged, focusPath)
		v.jumpKey = v.selectedKey
	}
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	g.diffs[key] = &gitDiffTab{
		name:        locales.CommandReviewUncommittedChanges(),
		root:        root,
		uncommitted: v,
	}
	g.addTab(key, len(g.order))
	a.activateIn(g, key)
	a.term.setLayout(a.term.open, false, a.term.view)
	a.loadUncommittedReview(v, true)
}

func (a *App) selectGitChangeFromSidebar(root string, ch git.Change, staged bool, workingCopy *gitWorkingCopy) {
	if a.focus != nil {
		if tab := a.focus.diffs[a.focus.active]; tab != nil && tab.uncommitted != nil {
			if tab.uncommitted.root == root || (root == "" && tab.uncommitted.root == a.git.root) || a.docPath(tab.uncommitted.root) == a.docPath(root) {
				tab.uncommitted.selectFile(uncommittedFileKey(staged, ch.Path), ch.Path)
				return
			}
		}
	}
	a.showGitDiffInRepository(root, ch, staged, a.focus, sideNone, len(a.focus.order), workingCopy)
}

func (a *App) refreshUncommittedReviews(root string) {
	if root == "" {
		return
	}
	for _, g := range a.groups() {
		for _, tab := range g.diffs {
			if tab != nil && tab.uncommitted != nil && tab.uncommitted.root == root {
				a.loadUncommittedReview(tab.uncommitted, true)
			}
		}
	}
}

func (a *App) changesForRoot(root string) []git.Change {
	if wc := a.workingCopyAt(root); wc != nil {
		return append([]git.Change(nil), wc.changes...)
	}
	if root == a.git.root {
		return append([]git.Change(nil), a.git.changes...)
	}
	return nil
}

func (a *App) loadUncommittedReview(v *uncommittedReviewView, force bool) {
	if v == nil || v.root == "" || a.wsCtx == nil || (v.loading && !force) {
		return
	}
	changes := a.changesForRoot(v.root)
	v.seq++
	v.loading, v.err = true, ""
	bumpGitView(v.revisionSignal())

	seq, gen, root, ctx := v.seq, a.gen, v.root, a.gitCtx()
	hideWhitespace := a.cfg.HideWhitespaceChanges

	type rawEntry struct {
		change git.Change
		staged bool
		view   gitChangeView
		binary bool
		err    string
		state  *editor.DiffState
	}

	a.safeGo("app/review_uncommitted/load", func() {
		saved, loadErr := reviewstate.Load(root, "uncommitted")
		var entries []rawEntry
		for _, staged := range []bool{true, false} {
			for _, ch := range changes {
				if ch.Conflicted() || !gitChangeInSection(ch, staged) {
					continue
				}
				view, err := readGitChangeView(ctx, root, ch, staged)
				if err != nil {
					if strings.HasPrefix(err.Error(), locales.MsgNoTextDiffAvailableFor()) {
						entries = append(entries, rawEntry{change: ch, staged: staged, binary: true})
					} else {
						entries = append(entries, rawEntry{change: ch, staged: staged, err: gitErrLine(err)})
					}
					continue
				}
				if view.file.OldName == "" && view.file.NewName == "" {
					continue
				}
				var state *editor.DiffState
				if !view.file.Binary && len(view.file.Hunks) > 0 {
					state = prepareGitChangeState(view, hideWhitespace)
				}
				entries = append(entries, rawEntry{
					change: ch,
					staged: staged,
					view:   view,
					binary: view.file.Binary,
					state:  state,
				})
			}
		}
		a.post.Post(func() {
			if a.gen != gen || v.seq != seq || v.root != root {
				return
			}
			v.loading = false
			if loadErr != nil {
				v.stateCorrupt = true
				a.fail(loadErr.Error())
				if v.state.Viewed == nil {
					v.state.Viewed = map[string]string{}
				}
			} else {
				v.stateCorrupt = false
				if saved.Viewed == nil {
					saved.Viewed = map[string]string{}
				}
				v.state = saved
			}
			v.viewed = map[string]bool{}
			files := make([]uncommittedReviewFile, 0, len(entries))
			for idx, e := range entries {
				fk := uncommittedFileKey(e.staged, e.change.Path)
				rawPatch, _ := json.Marshal(e.view.file)
				fp := reviewstate.Fingerprint(fk, string(rawPatch))
				if len(rawPatch) == 0 || string(rawPatch) == "null" {
					fp = reviewstate.Fingerprint(fk, fmt.Sprintf("%s:%c%c", e.change.Path, e.change.Index, e.change.Work))
				}
				f := uncommittedReviewFile{
					key:         fk,
					change:      e.change,
					staged:      e.staged,
					untracked:   e.change.Index == '?',
					binary:      e.binary,
					err:         e.err,
					fingerprint: fp,
					patch:       e.view.file,
					partial:     e.view.partial,
				}
				if v.state.Viewed[fk] == fp {
					v.viewed[fk] = true
					if v.collapsed == nil {
						v.collapsed = map[string]bool{}
					}
					v.collapsed[fk] = true
				}
				if e.state != nil {
					e.state.Theme = a.edTheme
					a.applyDiffPrefs(e.state)
					if patchHunkLarge(e.view.file) {
						e.state.Inline = editor.DiffInlineNone
					}
					if !e.staged {
						autoLoad := fk == v.selectedKey || e.change.Path == v.selectedPath || len(entries) <= 10 || idx == 0
						a.bindEditableWorkingDiff(e.state, e.view.file, root, e.change.Path, autoLoad)
					}
					f.diff = e.state
					a.attachUncommittedFileHunkActions(v, f)
					section := uncommittedNoteSection(e.staged)
					a.attachLocalNotesToDiff(root, "uncommitted", &v.state, v.stateCorrupt, &v.notesUI, e.change.Path, section, e.state, func() {
						bumpGitView(v.revisionSignal())
					})
					e.state.FitContent = !v.singleFile && !patchHunkLarge(e.view.file)
					f.added, f.deleted = e.state.Stats()
				}
				files = append(files, f)
			}
			v.files = files
			if v.shown == 0 {
				v.shown = uncommittedFilesAtOnce
			}
			if v.selectedKey != "" {
				found := false
				for _, f := range v.files {
					if f.key == v.selectedKey {
						found = true
						break
					}
				}
				if !found {
					v.selectedKey, v.selectedPath = "", ""
				}
			}
			if v.selectedKey == "" && len(v.files) > 0 {
				v.selectedKey = v.files[0].key
				v.selectedPath = v.files[0].change.Path
			}
			bumpGitView(v.revisionSignal())
		})
	})
}

func uncommittedNoteSection(staged bool) string {
	if staged {
		return "staged"
	}
	return "unstaged"
}

func (a *App) attachUncommittedFileHunkActions(v *uncommittedReviewView, f uncommittedReviewFile) {
	d := f.diff
	if d == nil {
		return
	}
	d.HunkActions = true
	d.RenderHunkActions = func(bar ui.Element, ha *editor.DiffHunkActions) {
		bar.Style(s.Direction(s.Horizontal), s.Gap(4), s.Align(s.Center), s.Padding(2, 4), s.Radius(4), s.Background(colors().Card))
		bar.Children(func() {
			if f.partial != nil {
				lbl := gitPartialText("gitStageHunk")
				if f.staged {
					lbl = gitPartialText("gitUnstageHunk")
				}
				ui.Button(lbl).Style(s.FontSize(10), s.Height(18), s.Padding(0, 6)).KeepFocus().OnClick(func() {
					tmp := &gitDiffTab{name: f.change.Path, root: v.root, staged: f.staged, partial: f.partial, patch: f.patch}
					a.applyGitDiffPart(tmp, gitDiffPart{hunk: ha.Hunk})
				})
			}
			if !f.staged && d.Editable {
				ui.Button(locales.MsgDiscardHunk()).Style(s.FontSize(10), s.Height(18), s.Padding(0, 6)).KeepFocus().OnClick(func() {
					if discardDiffHunk(d, ha.Index) {
						bumpGitView(v.revisionSignal())
					}
				})
			}
		})
	}
}

func patchEditable(p editor.FilePatch) bool {
	if p.Binary || p.NewName == "" || p.NewMode == "120000" {
		return false
	}
	_, _, full := patchFiles(p)
	return full
}

func isDocEditableForDiff(d *doc) bool {
	return d != nil && d.buf != nil && !d.lossy && !d.gone && !d.diskTextOmitted && !d.plain && d.largeDoc == nil
}

func (a *App) ensureBackingDoc(abs string) *doc {
	if abs == "" {
		return nil
	}
	if open := a.openDocForSearchPath(abs); open != nil {
		return open
	}
	path := workspace.DiskSpelling(a.docPath(abs))
	if existing := a.docs[path]; existing != nil {
		return existing
	}
	if a.docs == nil {
		a.docs = map[string]*doc{}
	}
	d := &doc{path: path, uri: uriOf(path), name: filepath.Base(path)}
	delete(a.discardedSessionDocs, path)
	a.docs[path] = d
	a.loadDoc(d)
	return d
}

// bindEditableWorkingDiff enables live editing on the working-tree side of a
// diff ONLY when backed by a real, live, full-file *doc buffer in a.docs.
// When autoLoad is true and the file is not yet open, it triggers an off-thread
// load via loadDoc and activates Editable once the document finishes loading.
func (a *App) bindEditableWorkingDiff(d *editor.DiffState, p editor.FilePatch, root, rel string, autoLoad bool) {
	if d == nil {
		return
	}
	if !patchEditable(p) || rel == "" || root == "" {
		d.Editable = false
		return
	}
	abs, ok := gitFilePath(root, rel)
	if !ok {
		d.Editable = false
		return
	}
	if open := a.openDocForSearchPath(abs); open != nil {
		if isDocEditableForDiff(open) {
			if !open.buf.Modified() && d.New != nil &&
				strings.ReplaceAll(open.buf.String(), "\r\n", "\n") != strings.ReplaceAll(d.New.String(), "\r\n", "\n") {
				d.Editable = false
				a.reloadDoc(open)
				return
			}
			d.New = open.buf
			d.Editable = true
			d.IgnoreWhitespace = a.cfg.HideWhitespaceChanges
			d.Refresh()
		} else {
			d.Editable = false
		}
		return
	}
	d.Editable = false
	if autoLoad {
		a.ensureBackingDoc(abs)
	}
}

func (a *App) rebindEditableDiffsForDoc(d *doc) {
	if !isDocEditableForDiff(d) {
		return
	}
	bindIfMatch := func(diff *editor.DiffState, p editor.FilePatch, root, rel string) bool {
		if diff == nil || !patchEditable(p) || root == "" || rel == "" {
			return false
		}
		if diff.Editable && diff.New == d.buf {
			return false
		}
		abs, ok := gitFilePath(root, rel)
		if !ok || a.openDocForSearchPath(abs) != d {
			return false
		}
		diff.New = d.buf
		diff.Editable = true
		diff.IgnoreWhitespace = a.cfg.HideWhitespaceChanges
		diff.Refresh()
		return true
	}
	for _, g := range a.groups() {
		for _, v := range g.diffs {
			if v == nil {
				continue
			}
			switch {
			case v.state != nil && v.change && !v.staged:
				if bindIfMatch(v.state, v.patch, a.gitDiffRoot(v), v.name) {
					bumpGitView(v.partRevision)
					g.touch()
				}
			case v.uncommitted != nil:
				changed := false
				for _, f := range v.uncommitted.files {
					if !f.staged && bindIfMatch(f.diff, f.patch, v.uncommitted.root, f.change.Path) {
						changed = true
					}
				}
				if changed {
					bumpGitView(v.uncommitted.revisionSignal())
				}
			case v.branch != nil && !v.branch.swapped && v.branch.commitIndex == 0:
				bRoot := v.branch.root
				if bRoot == "" {
					bRoot = a.git.root
				}
				changed := false
				for _, f := range v.branch.files {
					if bindIfMatch(f.diff, f.patch, bRoot, f.Path) {
						changed = true
					}
				}
				if changed {
					bumpGitView(v.branch.revisionSignal())
				}
			}
		}
	}
}

func (a *App) saveEditableDiffTab(v *gitDiffTab) bool {
	if v == nil {
		return false
	}
	var docs []*doc
	seen := map[*doc]bool{}
	collect := func(root, rel string, d *editor.DiffState) {
		if d == nil || !d.Editable || d.New == nil || !d.New.Modified() {
			return
		}
		abs, ok := gitFilePath(root, rel)
		if !ok {
			return
		}
		if open := a.openDocForSearchPath(abs); open != nil && open.buf == d.New && !seen[open] {
			seen[open] = true
			docs = append(docs, open)
		}
	}

	root := a.gitDiffRoot(v)
	if root == "" {
		root = a.root
	}
	switch {
	case v.state != nil && v.change && !v.staged:
		collect(root, v.name, v.state)
	case v.uncommitted != nil:
		for _, f := range v.uncommitted.files {
			if !f.staged {
				collect(v.uncommitted.root, f.change.Path, f.diff)
			}
		}
	case v.branch != nil && !v.branch.swapped && v.branch.commitIndex == 0:
		bRoot := v.branch.root
		if bRoot == "" {
			bRoot = root
		}
		for _, f := range v.branch.files {
			collect(bRoot, f.Path, f.diff)
		}
	}
	if len(docs) == 0 {
		return false
	}
	a.saveDocs(docs, func(ok bool) {
		if ok {
			a.refreshGitForUser()
		}
	})
	return true
}

func (a *App) uncommittedReviewContent(g *group, v *uncommittedReviewView) {
	ui.DynamicOn(v.revisionSignal().Get, func(uint64) {
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
			for i := range v.files {
				if v.files[i].diff != nil {
					a.attachLocalNotesToDiff(v.root, "uncommitted", &v.state, v.stateCorrupt, &v.notesUI, v.files[i].change.Path, uncommittedNoteSection(v.files[i].staged), v.files[i].diff, func() {
						bumpGitView(v.revisionSignal())
					})
				}
			}
			a.uncommittedReviewDocument(g, v)
			a.localNotesComposerAndDrawer(v.root, "uncommitted", locales.CommandReviewUncommittedChanges(), &v.state, v.stateCorrupt, &v.notesUI, func() {
				bumpGitView(v.revisionSignal())
			})
		})
	})
}

func (a *App) uncommittedReviewDocument(g *group, v *uncommittedReviewView) {
	switch {
	case v.loading && len(v.files) == 0:
		ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
			ui.Spinner()
			ui.Text(locales.MsgReading()).Style(s.FontSize(13), s.TextColor(mutedColor))
		})
	case v.err != "":
		ui.Text(v.err).Style(s.FontSize(13), s.TextColor(errColor), s.Padding(16))
	case len(v.files) == 0:
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(locales.MsgNoChanges()).Style(s.FontSize(14), s.TextColor(mutedColor))
		})
	case v.singleFile:
		idx := v.activeFileIndex()
		if idx < 0 {
			return
		}
		f := v.files[idx]
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
			a.uncommittedSingleFileBar(g, v, idx)
			if f.diff != nil {
				if !f.staged && !f.diff.Editable {
					a.bindEditableWorkingDiff(f.diff, f.patch, v.root, f.change.Path, true)
				}
				f.diff.FitContent = false
				if a.diffChangesHidden(f.diff) {
					a.hiddenWhitespaceDiff()
				} else {
					editor.DiffView(f.diff).Key("uncommitted-single:"+f.key).Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))
				}
			} else if f.err != "" {
				ui.Text(f.err).Style(s.FontSize(12), s.TextColor(errColor), s.Padding(12))
			} else if f.binary {
				ui.Text(branchDiffText("gitBinaryNotShown")).Style(s.FontSize(12), s.TextColor(mutedColor), s.Padding(12))
			} else {
				ui.Text(branchDiffText("gitNoTextDiff")).Style(s.FontSize(12), s.TextColor(mutedColor), s.Padding(12))
			}
		})
	default:
		ui.ScrollView().Key("uncommitted:"+v.root).Style(s.Grow(1), s.Width(s.Fill)).TrackScroll(&v.scroll).Label(locales.CommandReviewUncommittedChanges()).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12, 16, 16)).Children(func() {
				vis := v.visibleIndices()
				rendered := 0
				for _, i := range vis {
					f := v.files[i]
					if rendered >= v.shown {
						rest := len(vis) - rendered
						ui.Button(branchDiffMoreFiles(rest)).Style(s.FontSize(12)).OnClick(func() {
							v.shown += uncommittedFilesAtOnce
							bumpGitView(v.revisionSignal())
						})
						return
					}
					if rendered > 0 {
						ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(separatorColor))
					}
					rendered++
					a.uncommittedFileSection(g, v, f)
				}
			})
		})
	}
}

func (a *App) uncommittedSingleFileBar(g *group, v *uncommittedReviewView, idx int) {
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
	p := colors()
	ui.Row().Style(s.Width(s.Fill), s.Height(30), s.Padding(0, 10), s.Gap(8), s.Align(s.Center), s.Background(p.Card), s.BorderColor(p.Separator), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		glyphButton(icons.Back, locales.MsgPreviousFile(), locales.MsgPreviousFile(), false, len(vis) <= 1).OnClick(func() {
			prev := vis[(visPos-1+len(vis))%len(vis)]
			v.selectFile(v.files[prev].key, v.files[prev].change.Path)
		})
		ui.Textf("%d / %d", visPos+1, len(vis)).Style(s.FontSize(11), s.TextColor(mutedColor), s.SingleLine(true))
		glyphButton(icons.Forward, locales.MsgNextFile(), locales.MsgNextFile(), false, len(vis) <= 1).OnClick(func() {
			next := vis[(visPos+1)%len(vis)]
			v.selectFile(v.files[next].key, v.files[next].change.Path)
		})
		fileIcon(filepath.Base(f.change.Path), 14)
		ui.Text(filepath.ToSlash(f.change.Path)).Style(s.FontSize(12), s.FontWeight(s.Bold), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1)).TruncateMiddle()
		tag := locales.MsgUnstaged()
		if f.staged {
			tag = locales.MsgStaged()
		}
		ui.Text(tag).Style(s.FontSize(10), s.TextColor(mutedColor), s.SingleLine(true))
		ui.Box().Style(s.Grow(1))
		ui.Textf("+%d", f.added).Style(s.FontSize(11), s.TextColor(a.gitStatusColor('A')))
		ui.Textf("−%d", f.deleted).Style(s.FontSize(11), s.TextColor(a.gitStatusColor('D')))
		glyphButton(icons.GitOpen, locales.CommandJumpToSource(), locales.CommandJumpToSource(), false, false).OnClick(func() {
			a.jumpToSourcePath(g, v.root, f.change.Path, diffTargetLine(f.diff))
		})
		viewed := ui.NewSignal(v.viewed[f.key])
		ui.Checkbox(viewed, branchDiffText("gitViewed")).Key("u-single-viewed:"+f.key).Style(s.FontSize(11), s.NoShrink(true)).OnChange(func() {
			a.setUncommittedFileViewed(v, f.key, viewed.Get(), true)
		})
	})
}

func (a *App) uncommittedFileSection(g *group, v *uncommittedReviewView, f uncommittedReviewFile) {
	a.activityRegion(ui.Column().Key(f.key), filepath.Join(v.root, f.change.Path), true).Style(s.Width(s.Fill)).Children(func() {
		header := ui.Row().Style(s.Width(s.Fill), s.Height(28), s.Padding(0, 8), s.Gap(8), s.Align(s.Center), s.Cursor(s.CursorPointer)).Label(f.change.Path)
		header.Style(hoverBackground(pillColor))
		header.OnClick(func() {
			v.selectedKey = f.key
			v.selectedPath = f.change.Path
			v.collapsed[f.key] = !v.collapsed[f.key]
			bumpGitView(v.revisionSignal())
		})
		if v.jumpKey == f.key {
			header.ScrollIntoView(ui.ScrollIntoViewOptions{})
			v.jumpKey = ""
		}
		header.Children(func() {
			turn := float32(90)
			if v.collapsed[f.key] {
				turn = 0
			}
			symbolIcon(icons.Chevron, 9, colors().Muted).Style(s.Rotate(turn))
			fileIcon(filepath.Base(f.change.Path), 14)
			name := filepath.ToSlash(f.change.Path)
			if f.change.OldPath != "" {
				name = filepath.ToSlash(f.change.OldPath) + " → " + name
			}
			nameText := ui.Text(name).Style(s.FontSize(12), s.FontWeight(s.Bold), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1)).TruncateMiddle()
			if v.viewed[f.key] {
				nameText.Style(s.TextColor(mutedColor))
			}
			badge := locales.MsgUnstaged()
			if f.staged {
				badge = locales.MsgStaged()
			} else if f.untracked {
				badge = branchDiffText("gitUntracked")
			}
			ui.Text(strings.TrimSpace(badge)).Style(s.FontSize(10), s.TextColor(mutedColor), s.SingleLine(true))
			ui.Box().Style(s.Grow(1))
			if f.binary {
				ui.Text(branchDiffText("gitBinary")).Style(s.FontSize(11), s.TextColor(mutedColor))
			} else {
				ui.Textf("+%d", f.added).Style(s.FontSize(11), s.TextColor(a.gitStatusColor('A')))
				ui.Textf("−%d", f.deleted).Style(s.FontSize(11), s.TextColor(a.gitStatusColor('D')))
			}
			glyphButton(icons.GitOpen, locales.CommandJumpToSource(), locales.CommandJumpToSource(), false, false).OnClick(func() {
				a.jumpToSourcePath(g, v.root, f.change.Path, diffTargetLine(f.diff))
			})
			viewed := ui.NewSignal(v.viewed[f.key])
			ui.Checkbox(viewed, branchDiffText("gitViewed")).Key("u-viewed:"+f.key).Style(s.FontSize(11), s.NoShrink(true)).OnChange(func() {
				a.setUncommittedFileViewed(v, f.key, viewed.Get(), false)
			})
		})
		if v.collapsed[f.key] {
			return
		}
		switch {
		case f.diff != nil && a.diffChangesHidden(f.diff):
			a.hiddenWhitespaceDiff()
		case f.diff != nil:
			f.diff.FitContent = !patchHunkLarge(f.patch)
			embeddedPatchDiffView(f.diff)
		case f.err != "":
			ui.Text(f.err).Style(s.FontSize(12), s.TextColor(errColor), s.Padding(8, 10))
		case f.binary:
			ui.Text(branchDiffText("gitBinaryNotShown")).Style(s.FontSize(12), s.TextColor(mutedColor), s.Padding(8, 10))
		default:
			ui.Text(branchDiffText("gitNoTextDiff")).Style(s.FontSize(12), s.TextColor(mutedColor), s.Padding(8, 10))
		}
	})
}
