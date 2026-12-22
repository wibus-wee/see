package app

import (
	"context"
	"fmt"
	"path/filepath"
	"see/locales"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/git"
	"see/internal/theme"
	"see/internal/workspace"
)

const branchPreviewDebounce = 140 * time.Millisecond

// The branch picker, as Xcode's: the branch under the project's name in
// the toolbar opens a list of the branches to switch to, local ones then
// remote ones, with a field that filters them and makes a new one.
type branchPicker struct {
	visible      *ui.Signal[bool]
	viewRevision *ui.Signal[uint64]
	open         bool
	query        string
	appliedQuery string
	sel          int
	list         *ui.ListElement[branchItem, string]
	selection    *ui.Signal[int]
	branches     []git.Branch
	loading      bool
	err          string
	seq          uint64
	at           ui.Rect // the button it hangs from
	anchor       ui.Rect // the toolbar's branch, as last drawn
	compare      bool
	target       *group

	previewTarget    string
	previewBranch    git.Branch
	preview          *git.BranchPreview
	previewFiles     []branchPreviewFile
	previewOpenCount int
	previewLoading   bool
	previewErr       string
	previewSeq       uint64
	previewTimer     *time.Timer
	previewCancel    context.CancelFunc
	hoveredBranchKey string
	pointerMoveSeq   uint64
	hoveredBranchSeq uint64
}

type branchPreviewOpenFile struct {
	path, relative string
	unsaved        bool
}

type branchPreviewFile struct {
	git.BranchFileChange
	unsaved bool
}

// branchItem is a row of the picker: a section's heading, a branch, or
// the row that makes a branch of the query.
type branchItem struct {
	heading string
	branch  *git.Branch
	create  string
}

func (it branchItem) choosable() bool { return it.heading == "" }

// openBranchPicker shows the branches, read again each time it opens.
func (a *App) openBranchPicker(at ui.Rect) { a.showBranchPicker(at, false, nil) }

func (a *App) showBranchPicker(at ui.Rect, compare bool, target *group) {
	if a.git.root == "" {
		a.fail(locales.MsgThisFolderIsNotInAGitRepository())
		return
	}
	p := &a.git.picker
	if p.visible == nil {
		p.visible = ui.NewSignal(false)
	}
	defer p.visible.Set(true)
	a.clearBranchPreview()
	a.clearBranchHover()
	p.open, p.query, p.appliedQuery, p.sel, p.err, p.loading, p.at = true, "", "", 0, "", true, at
	p.compare, p.target = compare, target
	p.seq++
	seq, gen, scopeSeq, ctx, root := p.seq, a.gen, a.git.scopeSeq, a.gitCtx(), a.git.root
	a.safeGo("app/branches/showBranchPicker", func() {
		bs, err := git.Branches(ctx, root)
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq || p.seq != seq {
				return
			}
			p.loading, p.branches = false, bs
			defer bumpGitView(p.viewRevision)
			if err != nil {
				p.err = err.Error()
			}
			p.sel = firstChoosable(a.branchItems())
			items := a.branchItems()
			if p.sel < len(items) {
				a.previewBranchItem(items[p.sel])
			}
		})
	})
}

func (a *App) closeBranchPicker() {
	p := &a.git.picker
	p.open = false
	if p.visible != nil {
		p.visible.Set(false)
	}
	p.seq++
	a.clearBranchPreview()
	a.clearBranchHover()
}

func (a *App) clearBranchPreview() {
	p := &a.git.picker
	p.previewSeq++
	if p.previewTimer != nil {
		p.previewTimer.Stop()
		p.previewTimer = nil
	}
	if p.previewCancel != nil {
		p.previewCancel()
		p.previewCancel = nil
	}
	p.previewTarget, p.previewErr = "", ""
	p.previewBranch = git.Branch{}
	p.preview = nil
	p.previewFiles = nil
	p.previewOpenCount = 0
	p.previewLoading = false
}

func (a *App) clearBranchHover() {
	p := &a.git.picker
	p.hoveredBranchKey = ""
	p.hoveredBranchSeq = p.pointerMoveSeq
}

func (a *App) previewBranchItem(it branchItem) {
	p := &a.git.picker
	if p.compare || !p.open || it.branch == nil {
		a.clearBranchPreview()
		return
	}
	b := *it.branch
	key := branchPreviewKey(b)
	if p.previewTarget == key && (p.previewLoading || p.preview != nil || p.previewErr != "") {
		return
	}
	a.clearBranchPreview()
	p.previewTarget, p.previewBranch = key, b
	p.previewLoading = true
	bumpGitView(p.viewRevision)
	openFiles := a.branchPreviewOpenFiles()
	p.previewOpenCount = len(openFiles)
	branches := slices.Clone(p.branches)
	root, gen, seq := a.git.root, a.gen, p.previewSeq
	ctx, cancel := context.WithCancel(a.gitCtx())
	p.previewCancel = cancel
	p.previewTimer = time.AfterFunc(branchPreviewDebounce, func() {
		if ctx.Err() != nil {
			return
		}
		a.post.Post(func() {
			if !a.branchPreviewCurrent(key, gen, seq, ctx) {
				return
			}
			a.safeGo("app/branches/previewBranchItem", func() {
				preview, err := git.PreviewBranch(ctx, root, b, branches)
				files := affectedOpenBranchFiles(openFiles, preview.Changes)
				a.post.Post(func() { a.finishBranchPreview(key, gen, seq, ctx, preview, files, err, cancel) })
			})
		})
	})
}

func (a *App) finishBranchPreview(key string, gen int, seq uint64, ctx context.Context, preview git.BranchPreview, files []branchPreviewFile, err error, cancel context.CancelFunc) {
	if !a.branchPreviewCurrent(key, gen, seq, ctx) {
		return
	}
	p := &a.git.picker
	if p.previewTimer != nil {
		p.previewTimer.Stop()
		p.previewTimer = nil
	}
	p.previewCancel, p.previewLoading = nil, false
	defer bumpGitView(p.viewRevision)
	if err != nil {
		p.previewErr = err.Error()
	} else {
		p.preview, p.previewFiles = &preview, files
	}
	if cancel != nil {
		cancel()
	}
}

func branchPreviewKey(b git.Branch) string {
	if b.Remote {
		return "remote\x00" + b.Name
	}
	return "local\x00" + b.Name
}

func (a *App) branchPreviewCurrent(key string, gen int, seq uint64, ctx context.Context) bool {
	p := &a.git.picker
	return ctx.Err() == nil && a.gen == gen && p.open && !p.compare && p.previewSeq == seq && p.previewTarget == key
}

func (a *App) branchPreviewOpenFiles() []branchPreviewOpenFile {
	root := a.branchPreviewRoot()
	if a.root == "" || root == "" {
		return nil
	}
	seen := map[string]bool{}
	var files []branchPreviewOpenFile
	for _, g := range a.groups() {
		for _, tab := range g.order {
			if isDiffTab(tab) {
				continue
			}
			path := tabPath(tab)
			d := a.docs[path]
			if path == "" || d == nil || d.untitled || !a.withinWorkspace(path) || !workspace.Within(root, path) {
				continue
			}
			path = filepath.Clean(path)
			if seen[path] {
				continue
			}
			seen[path] = true
			rel, err := filepath.Rel(root, path)
			if err != nil || rel == "." || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				continue
			}
			files = append(files, branchPreviewOpenFile{
				path: path, relative: filepath.ToSlash(rel),
				unsaved: d.buf != nil && d.buf.Modified(),
			})
		}
	}
	return files
}

func (a *App) branchPreviewRoot() string {
	root := a.git.root
	realWorkspaceRoot := a.realRoot
	if realWorkspaceRoot == "" {
		realWorkspaceRoot = a.root
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	if resolved, err := filepath.EvalSymlinks(realWorkspaceRoot); err == nil {
		realWorkspaceRoot = resolved
	}
	if workspace.Within(realWorkspaceRoot, root) || workspace.Within(root, realWorkspaceRoot) {
		if rel, err := filepath.Rel(realWorkspaceRoot, root); err == nil {
			return filepath.Clean(filepath.Join(a.root, rel))
		}
	}
	return workspace.DocPath(a.root, a.realRoot, a.git.root)
}

func affectedOpenBranchFiles(open []branchPreviewOpenFile, changes []git.BranchFileChange) []branchPreviewFile {
	var files []branchPreviewFile
	for _, file := range open {
		for _, change := range changes {
			if file.relative == change.Path || file.relative == change.OldPath {
				files = append(files, branchPreviewFile{BranchFileChange: change, unsaved: file.unsaved})
				break
			}
		}
	}
	return files
}

// branchItems are the picker's rows for its query.
func (a *App) branchItems() []branchItem {
	p := &a.git.picker
	q := strings.ToLower(strings.TrimSpace(p.query))
	var items []branchItem
	exact := false
	section := func(heading string, remote bool) {
		first := true
		for i := range p.branches {
			b := &p.branches[i]
			if b.Remote != remote || q != "" && !strings.Contains(strings.ToLower(b.Name), q) {
				continue
			}
			if strings.EqualFold(b.Name, strings.TrimSpace(p.query)) {
				exact = true
			}
			if first {
				items = append(items, branchItem{heading: heading})
				first = false
			}
			items = append(items, branchItem{branch: b})
		}
	}
	section("Branches", false)
	section("Remote Branches", true)
	// Last, so that Return takes the first branch that matches.
	if name := strings.TrimSpace(p.query); name != "" && !exact && !p.compare {
		items = append(items, branchItem{create: name})
	}
	return items
}

func firstChoosable(items []branchItem) int {
	for i, it := range items {
		if it.choosable() {
			return i
		}
	}
	return 0
}

// moveBranchSel moves the selection by dir, over the headings.
func (a *App) moveBranchSel(items []branchItem, dir int) {
	p := &a.git.picker
	for i := p.sel + dir; i >= 0 && i < len(items); i += dir {
		if items[i].choosable() {
			p.sel = i
			if p.selection != nil {
				p.selection.Set(i)
			}
			if p.list != nil {
				p.list.ScrollTo(i, style.Center)
			}
			a.previewBranchItem(items[i])
			return
		}
	}
}

func (a *App) chooseBranch(it branchItem) {
	p := &a.git.picker
	switch {
	case it.create != "":
		a.closeBranchPicker()
		if len(a.dirtyDocsInCheckout(a.git.root)) > 0 {
			a.fail(locales.MsgSaveOrRevertUnsavedEditsFirst())
			return
		}
		ctx, root := a.gitCtx(), a.git.root
		a.runBranchJob("Created and switched to "+it.create+".", func() error {
			return git.CreateBranch(ctx, root, it.create)
		})
	case it.branch != nil && it.branch.Current:
		if p.compare {
			a.closeBranchPicker()
			a.selectBranchBase(*it.branch, p.target)
		} else {
			a.closeBranchPicker()
		}
	case it.branch != nil:
		a.closeBranchPicker()
		if p.compare {
			a.selectBranchBase(*it.branch, p.target)
		} else {
			if len(a.dirtyDocsInCheckout(a.git.root)) > 0 {
				a.fail(locales.MsgSaveOrRevertUnsavedEditsFirst())
				return
			}
			b, all := *it.branch, p.branches
			ctx, root := a.gitCtx(), a.git.root
			a.runBranchJob("Switched to "+b.LocalName()+".", func() error {
				return git.Switch(ctx, root, b, all)
			})
		}
	}
}

// runBranchJob switches the working tree off the UI thread; the files it
// changes come back through the watcher, and the tree is read again for
// a folder that is not watched.
func (a *App) runBranchJob(done string, job func() error) {
	lock, ok := a.beginGitCheckoutOp(a.git.root)
	if !ok {
		return
	}
	a.safeGo("app/branches/runBranchJob", func() {
		err := job()
		a.post.Post(func() {
			if !a.gitCheckoutOpCurrent(lock) {
				return
			}
			a.endGitCheckoutOp(lock, false)
			if err != nil {
				a.fail(locales.MsgGit() + gitErrLine(err))
			} else {
				a.flash(done)
				if !a.watchers.isWorkspaceHealthy() {
					a.refreshAll()
				}
			}
			a.refreshGit()
		})
	})
}

// gitErrLine is the part of a git error worth a line: its fatal or error
// message, else its first line.
func gitErrLine(err error) string {
	s := err.Error()
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(line)
		if i := strings.Index(line, "error: "); i >= 0 {
			return line[i+len("error: "):]
		}
		if i := strings.Index(line, "fatal: "); i >= 0 {
			return line[i+len("fatal: "):]
		}
	}
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// branchButton is the branch under the project's name in the toolbar.
func (a *App) branchButton() {
	if a.git.branch == "" {
		return
	}
	a.git.picker.anchor = a.branchHandle.Bounds()
	b := ui.ButtonBase().Label(locales.MsgSwitchBranch()).Tooltip(locales.MsgSwitchBranch2()+a.git.branch).
		Style(style.Padding(0, 4, 0, 2), style.Radius(5), style.Shrink(1)).KeepFocus().Ref(&a.branchHandle)
	b.Style(pressBackground(pillColor))
	c := ui.Current()
	b.Style(style.Dynamic(func() style.Attr {
		if p := &a.git.picker; p.visible != nil && p.visible.Get() {
			return style.Background(theme.For(c.Theme().Dark).Pill)
		}
		return style.Of()
	}))
	b.OnClick(func() {
		if a.git.picker.open {
			a.closeBranchPicker()
			return
		}
		a.openBranchPicker(b.Bounds())
	})
	b.Children(func() {
		ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
			symbolIcon(icons.Git, 11, colors().Muted).Style(style.NoShrink(true))
			ui.Text(a.git.branch).Style(style.FontSize(11), style.TextColor(mutedColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if s := aheadBehind(a.git.ahead, a.git.behind); s != "" {
				ui.Text(s).Style(style.FontSize(10), style.TextColor(dimColor), style.SingleLine(true), style.NoShrink(true))
			}
			symbolIcon(icons.Chevron, 8, colors().Dim).Style(style.NoShrink(true))
		})
	})
}

// branchPickerPanel is the picker's popover, under its button.
func (a *App) branchPickerPanel() {
	p := &a.git.picker
	if p.visible == nil {
		p.visible = ui.NewSignal(p.open)
	}
	ui.Show(p.visible.Get, a.branchPickerOverlay)
}

func (a *App) branchPickerOverlay() {
	c := ui.Current()
	p := &a.git.picker
	if p.viewRevision == nil {
		p.viewRevision = ui.NewSignal(uint64(0))
	}
	items := a.branchItems()
	p.sel = min(max(p.sel, 0), max(len(items)-1, 0))
	query := ui.NewSignal(p.query)
	ui.Overlay(func() {
		backdrop := ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0))
		backdrop.OnClick(a.closeBranchPicker)
		size := c.Size().Peek()
		w, h := size.Width, size.Height
		var bounds ui.Rect
		opensAbove := false
		if p.compare {
			bounds = compareBranchPickerBounds(p.at, w, h)
			opensAbove = bounds.Y < p.at.Y
		} else {
			bounds, opensAbove = branchPickerBounds(p.at, w, h)
		}
		left, top, width, height := bounds.X, bounds.Y, bounds.W, bounds.H
		bottom := float32(0)
		if opensAbove {
			margin := min(float32(8), max(0, min(w, h)/2))
			panelBottom := max(margin, min(p.at.Y-6, h-margin))
			bottom = h - panelBottom
		}
		near, far := style.RGBA(0, 0, 0, 0.08), style.RGBA(0, 0, 0, 0.18)
		if ui.Untrack(c.Theme).Dark {
			near, far = style.RGBA(0, 0, 0, 0.28), style.RGBA(0, 0, 0, 0.44)
		}
		panel := ui.Column().Style(style.Position(style.Absolute), style.Left(left), style.Width(width), style.MaxHeight(height))
		if opensAbove {
			panel.Style(style.Bottom(bottom))
		} else {
			panel.Style(style.Top(top))
		}
		panel.Style(style.Radius(12), style.Padding(6), style.Gap(4), style.BorderWidth(1), style.BorderColor(func() style.Color { return colors().PopoverEdge })).Material(popoverGlass())
		if !p.compare {
			panel.Role(ui.RoleGroup).Label(locales.MsgBranches())
		}
		panel.Style(style.Shadow(style.BoxShadow{Y: 1, Blur: 3, Color: near}, style.BoxShadow{Y: 12, Blur: 32, Color: far}))
		panel.OnClick(func() {})
		panel.Children(func() {
			ui.Row().Style(style.Padding(4, 6), style.Gap(6), style.Align(style.Center)).Children(func() {
				symbolIcon(icons.Search, 14, colors().Muted)
				placeholder, label := locales.MsgFilterOrNameANewBranch(), locales.MsgFilterBranches()
				if p.compare {
					placeholder, label = branchDiffText("gitSearchBaseBranch"), branchDiffText("gitChooseBaseBranch")
				}
				in := ui.TextInput(query).Placeholder(placeholder)
				in.Label(label).Style(style.FontSize(13), style.Grow(1), style.Background(style.Transparent), style.BorderWidth(0)).AutoFocus()
				in.OnChange(func() {
					p.query = query.Get()
					if p.query == p.appliedQuery {
						return
					}
					p.appliedQuery = p.query
					filtered := a.branchItems()
					p.sel = firstChoosable(filtered)
					if p.sel < len(filtered) {
						a.previewBranchItem(filtered[p.sel])
					}
				})
				in.OnSubmit(func() {
					items := a.branchItems()
					if p.sel < len(items) {
						a.chooseBranch(items[p.sel])
					}
				})
				in.OnShortcut(0, ui.KeyEscape, a.closeBranchPicker)
				in.OnShortcut(0, ui.KeyDown, func() { a.moveBranchSel(a.branchItems(), 1) })
				in.OnShortcut(0, ui.KeyUp, func() { a.moveBranchSel(a.branchItems(), -1) })
			})
			ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(separatorColor))
			ui.Dynamic(func() {
				p.viewRevision.Get()
				query.Get()
				unsaved := a.branchPreviewUnsavedFiles()
				showNotice := !p.compare && (p.previewErr != "" || len(unsaved) > 0)
				noticeReserve := float32(0)
				if showNotice {
					noticeReserve = 92
				}
				listMax := min(float32(360), max(80, height-54-noticeReserve))
				a.branchPickerList(a.branchItems(), listMax).Style(style.MaxHeight(listMax), style.Width(style.Fill))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if showNotice {
					ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(separatorColor))
					a.branchPickerNotice(unsaved)
				}
			})
		})
	})
}

func (a *App) branchPickerList(items []branchItem, maxHeight float32) ui.Element {
	p := &a.git.picker
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case p.loading:
		return ui.Row().Style(style.Padding(8), style.Gap(8)).Children(func() {
			ui.Spinner()
			ui.Text(locales.MsgReadingBranches()).Style(style.FontSize(12), style.TextColor(mutedColor))
		})
	case p.err != "":
		return ui.Text(p.err).Style(style.FontSize(12), style.TextColor(errColor), style.Padding(8))
	case len(items) == 0:
		return ui.Text(locales.MsgNoBranches()).Style(style.FontSize(12), style.TextColor(mutedColor), style.Padding(8))
	default:
		p.selection = ui.NewSignal(p.sel)
		p.list = ui.List(items, func(it branchItem) string {
			switch {
			case it.branch != nil:
				return "branch:" + branchPreviewKey(*it.branch)
			case it.create != "":
				return "create:" + it.create
			default:
				return "heading:" + it.heading
			}
		}, func(it branchItem, row ui.ListRow) { a.branchRow(it, row.Index()) }).EstimatedRowHeight(42).Style(style.MaxHeight(maxHeight), style.MinHeight(branchPickerListMinHeight(items, maxHeight)))
		p.list.Label(locales.MsgBranches())
		return p.list.Element
	}
}

func branchPickerListMinHeight(items []branchItem, maxHeight float32) float32 {
	c := ui.Current()
	var height float32
	for _, item := range items {
		switch {
		case item.heading != "":
			height += c.Theme().Space(8)
		case item.branch != nil:
			height += c.Theme().Space(14)
		default:
			height += c.Theme().Space(9)
		}
		if height >= maxHeight {
			return maxHeight
		}
	}
	return height
}

func (a *App) branchPreviewUnsavedFiles() []branchPreviewFile {
	var out []branchPreviewFile
	for _, f := range a.git.picker.previewFiles {
		if f.unsaved {
			out = append(out, f)
		}
	}
	return out
}

func (a *App) branchPickerNotice(unsaved []branchPreviewFile) {
	p := &a.git.picker
	ui.ScrollView().Key("branch-preview-notice").Style(style.MaxHeight(84), style.Width(style.Fill)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(4, 8), style.Gap(4)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if p.previewErr != "" {
				ui.Text(branchPreviewText("gitBranchPreviewError")).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(errColor))
				ui.Text(p.previewErr).Style(style.FontSize(11), style.TextColor(mutedColor))
				return
			}
			for i, file := range unsaved {
				path := file.Path
				if file.OldPath != "" {
					path = file.OldPath + " → " + file.Path
				}
				ui.Row().Key(fmt.Sprintf("branch-preview-unsaved-%d", i)).Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.Text(string(file.Status)).Style(style.FontSize(10), style.FontWeight(style.Bold), style.TextColor(a.gitStatusColor(file.Status)), style.NoShrink(true))
					ui.Text(path).Style(style.FontSize(11), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1), style.Shrink(1)).TruncateMiddle()
					ui.Text(branchPreviewText("gitBranchPreviewUnsaved")).Style(style.FontSize(10), style.TextColor(style.Palette.Warning), style.SingleLine(true), style.NoShrink(true))
				})
			}
		})
	})
}

func branchPreviewText(key string) string {
	return locales.Catalog.Format(i18n.Locale(), key, nil)
}

func branchPickerBounds(at ui.Rect, width, height float32) (ui.Rect, bool) {
	margin := min(float32(8), max(0, min(width, height)/2))
	panelWidth := min(float32(340), max(0, width-2*margin))
	maxHeight := min(float32(440), max(0, height-2*margin))
	left := max(margin, min(at.X-8, width-panelWidth-margin))
	top := at.Y + at.H + 6
	panelHeight := min(maxHeight, max(0, height-margin-top))
	above := false
	if panelHeight < min(maxHeight, 240) {
		aboveHeight := max(0, at.Y-margin-6)
		if aboveHeight > panelHeight {
			panelHeight = min(maxHeight, aboveHeight)
			top = at.Y - 6 - panelHeight
			above = true
		}
	}
	top = max(margin, min(top, height-margin-panelHeight))
	return ui.Rect{X: left, Y: top, W: panelWidth, H: panelHeight}, above
}

func compareBranchPickerBounds(at ui.Rect, width, height float32) ui.Rect {
	margin := min(float32(8), max(0, min(width, height)/2))
	panelWidth := min(float32(360), max(0, width-2*margin))
	maxHeight := min(float32(440), max(0, height-2*margin))
	left := max(margin, min(at.X-8, width-panelWidth-margin))
	top := at.Y + at.H + 6
	panelHeight := min(maxHeight, max(0, height-margin-top))
	if panelHeight < min(maxHeight, 220) {
		above := max(0, at.Y-margin-6)
		if above > panelHeight {
			panelHeight = min(maxHeight, above)
			top = at.Y - 6 - panelHeight
		}
	}
	top = max(margin, min(top, height-margin-panelHeight))
	return ui.Rect{X: left, Y: top, W: panelWidth, H: panelHeight}
}

func (a *App) branchRow(it branchItem, i int) {
	p := &a.git.picker
	selection := p.selection
	if it.heading != "" {
		ui.Text(it.heading).Key(i).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(mutedColor), style.Padding(8, 8, 3, 8))
		return
	}
	row := ui.Row().Key(i).Style(style.Width(style.Fill), style.Padding(5, 8), style.Gap(8), style.Radius(6), style.Align(style.Center), style.Cursor(style.CursorPointer))
	if !p.compare && it.branch != nil {
		key := branchPreviewKey(*it.branch)
		row.OnPointerMove(func(_, _ float32) {
			p.pointerMoveSeq++
			p.hoveredBranchKey, p.hoveredBranchSeq = key, p.pointerMoveSeq
			p.sel = i
			selection.Set(i)
			a.previewBranchItem(it)
		})
		row.OnHover(func(in bool) {
			if !in && p.hoveredBranchKey == key {
				a.clearBranchHover()
			}
		})
	}
	selected := func() bool { return selection.Get() == i }
	text := func() style.Color {
		if selected() {
			return style.RGB(0xff, 0xff, 0xff)
		}
		return textColor()
	}
	sub := func() style.Color {
		if selected() {
			return style.RGBA(0xff, 0xff, 0xff, 0.75)
		}
		return mutedColor()
	}
	row.Style(style.Dynamic(func() style.Attr {
		if selected() {
			return style.Background(style.Palette.Accent)
		}
		return style.Hover(style.Background(pillColor()))
	}))
	row.OnClick(func() { a.chooseBranch(it) })
	if it.branch != nil {
		b := it.branch
		row.ContextMenu(func(m *ui.Menu) {
			m.Item(logText("gitLogRevealBranch") + b.Name).OnClick(func() {
				a.closeBranchPicker()
				a.revealLogRef(b.Name)
			})
		})
	}
	row.Children(func() {
		if it.create != "" {
			symbolIcon(icons.Plus, 13, text())
			ui.Text(locales.MsgCreateBranch()+it.create+"”").Style(style.FontSize(13), style.TextColor(text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
			return
		}
		b := it.branch
		check := ui.Box().Style(style.Width(13), style.Height(13), style.NoShrink(true))
		if b.Current {
			check.Children(func() { symbolIcon(icons.Check, 13, text()) })
		}
		ui.Column().Style(style.Grow(1), style.Shrink(1)).Children(func() {
			ui.Text(b.Name).Style(style.FontSize(13), style.TextColor(text), style.SingleLine(true), style.Ellipsis("…"))
			detail := b.Subject
			if b.Track != "" {
				detail = b.Track + " · " + detail
			}
			commitSubject(detail, commitSubjectCaption).Style(style.TextColor(sub))
		})
		if !b.Date.IsZero() {
			ui.Text(relativeTime(b.Date, time.Now())).Style(style.FontSize(11), style.TextColor(sub), style.SingleLine(true), style.NoShrink(true))
		}
	})
}

// relativeTime tells how long ago t was, as Xcode's source control
// navigator: "5 min ago", "Yesterday", or the date.
func relativeTime(t, now time.Time) string {
	return relativeTimeIn(t, now, i18n.Locale())
}

func relativeTimeIn(t, now time.Time, locale string) string {
	text := func(key string) string { return locales.Catalog.Format(locale, key, nil) }
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return text("relativeJustNow")
	case d < time.Hour:
		return fmt.Sprintf(text("relativeMinutesAgo"), int(d/time.Minute))
	case d < 24*time.Hour && t.Day() == now.Day():
		return fmt.Sprintf(text("relativeHoursAgo"), int(d/time.Hour))
	case d < 48*time.Hour && t.Day() == now.AddDate(0, 0, -1).Day():
		return text("relativeYesterday")
	case d < 7*24*time.Hour:
		return text("relative" + t.Weekday().String())
	case t.Year() == now.Year():
		return t.Format(text("relativeDateThisYear"))
	}
	return t.Format(text("relativeDateWithYear"))
}
