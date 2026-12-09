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
	"see/internal/workspace"
)

const branchPreviewDebounce = 140 * time.Millisecond

// The branch picker, as Xcode's: the branch under the project's name in
// the toolbar opens a list of the branches to switch to, local ones then
// remote ones, with a field that filters them and makes a new one.

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
type branchPicker struct {
	open         bool
	query        string
	appliedQuery string
	sel          int
	list         ui.ListState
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
func (a *App) openBranchPicker(at ui.Rect) {
	if a.git.root == "" {
		a.fail(locales.MsgThisFolderIsNotInAGitRepository())
		return
	}
	p := &a.git.picker
	a.clearBranchPreview()
	a.clearBranchHover()
	p.open, p.query, p.appliedQuery, p.sel, p.err, p.loading, p.at = true, "", "", 0, "", true, at
	p.compare, p.target = false, nil
	p.list.Selected = &p.sel
	p.seq++
	seq, gen, scopeSeq, ctx, root := p.seq, a.gen, a.git.scopeSeq, a.wsCtx, a.git.root
	go func() {
		bs, err := git.Branches(ctx, root)
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq || p.seq != seq {
				return
			}
			p.loading, p.branches = false, bs
			if err != nil {
				p.err = err.Error()
			}
			p.sel = firstChoosable(a.branchItems())
			items := a.branchItems()
			if p.sel < len(items) {
				a.previewBranchItem(items[p.sel])
			}
		})
	}()
}

func (a *App) closeBranchPicker() {
	p := &a.git.picker
	p.open = false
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
	openFiles := a.branchPreviewOpenFiles()
	p.previewOpenCount = len(openFiles)
	branches := slices.Clone(p.branches)
	root, gen, seq := a.git.root, a.gen, p.previewSeq
	ctx, cancel := context.WithCancel(a.wsCtx)
	p.previewCancel = cancel
	p.previewTimer = time.AfterFunc(branchPreviewDebounce, func() {
		if ctx.Err() != nil {
			return
		}
		a.post.Post(func() {
			if !a.branchPreviewCurrent(key, gen, seq, ctx) {
				return
			}
			go func() {
				preview, err := git.PreviewBranch(ctx, root, b, branches)
				files := affectedOpenBranchFiles(openFiles, preview.Changes)
				a.post.Post(func() { a.finishBranchPreview(key, gen, seq, ctx, preview, files, err, cancel) })
			}()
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
			p.list.ScrollTo(i, style.Center)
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
		ctx, root := a.wsCtx, a.git.root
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
			b, all := *it.branch, p.branches
			ctx, root := a.wsCtx, a.git.root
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
	if a.git.busy {
		return
	}
	a.git.busy = true
	gen, scopeSeq := a.gen, a.git.scopeSeq
	go func() {
		err := job()
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq {
				return
			}
			a.git.busy = false
			if err != nil {
				a.fail(locales.MsgGit() + gitErrLine(err))
			} else {
				a.flash(done)
				if !a.watching {
					a.refreshAll()
				}
			}
			a.refreshGit()
		})
	}()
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
	// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
	b := ui.ButtonBase().Label(locales.MsgSwitchBranch()).Tooltip(locales.MsgSwitchBranch2()+a.git.branch).
		Style(style.Padding(0, 4, 0, 2), style.Radius(5), style.Shrink(1)).KeepFocus().Bind(&a.branchHandle)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	if b.Hovered() || b.Pressed() || a.git.picker.open {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(colors().Pill)
	}
	b.OnClick(func() {
		if a.git.picker.open {
			a.closeBranchPicker()
			return
		}
		a.openBranchPicker(a.git.picker.anchor)
	})
	b.Children(func() {
		ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
			symbolIcon(icons.Git, 11, colors().Muted).Style(style.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(a.git.branch).Style(style.FontSize(11), style.TextColor(colors().Muted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if s := aheadBehind(a.git.ahead, a.git.behind); s != "" {
				// TODO(mygo 1.0): .TextColor(colors().Dim) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(s).Style(style.FontSize(10), style.TextColor(colors().Dim), style.SingleLine(true), style.NoShrink(true))
			}
			symbolIcon(icons.Chevron, 8, colors().Dim).Style(style.NoShrink(true))
		})
	})
}

// branchPickerPanel is the picker's popover, under its button.
func (a *App) branchPickerPanel() {
	c := ui.Current()
	p := &a.git.picker
	items := a.branchItems()
	p.sel = min(max(p.sel, 0), max(len(items)-1, 0))
	ui.Overlay(func() {
		backdrop := ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0))
		backdrop.OnClick(a.closeBranchPicker)
		// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
		w, h := c.Size()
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
		if c.Theme().Dark {
			near, far = style.RGBA(0, 0, 0, 0.28), style.RGBA(0, 0, 0, 0.44)
		}
		// TODO(mygo 1.0): .Left(left) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Width(width) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .MaxHeight(height) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		panel := ui.Column().Style(style.Position(style.Absolute), style.Left(left), style.Width(width), style.MaxHeight(height))
		if opensAbove {
			// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
			panel.Bottom(bottom)
		} else {
			// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
			panel.Top(top)
		}
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		panel.Radius(12).Padding(6).Gap(4).Material(popoverGlass()).Border(1, colors().PopoverEdge)
		if !p.compare {
			panel.Role(ui.RoleGroup).Label(locales.MsgBranches())
		}
		// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(s.BoxShadow{X, Y, Blur, Spread, Color}) in the element's Style, given a signal or a function of the state; an element's shadows, outer and inset, are one s.Shadow(first, more…), in their order
		panel.Shadow(0, 1, 3, 0, near).Shadow(0, 12, 32, 0, far)
		panel.OnClick(func() {})
		panel.Children(func() {
			ui.Row().Style(style.Padding(4, 6), style.Gap(6), style.Align(style.Center)).Children(func() {
				symbolIcon(icons.Search, 14, colors().Muted)
				placeholder, label := locales.MsgFilterOrNameANewBranch(), locales.MsgFilterBranches()
				if p.compare {
					placeholder, label = branchDiffText("gitSearchBaseBranch"), branchDiffText("gitChooseBaseBranch")
				}
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep p.query in a *ui.Signal and pass it
				in := ui.TextInput(&p.query).Placeholder(placeholder).Label(label).
					Style(style.FontSize(13), style.Grow(1), style.Background(style.Transparent), style.BorderWidth(0)).AutoFocus()
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
				// TODO(mygo 1.0): an element's shortcuts are .OnShortcut(mods, key, fn) in 1.0, or .OnKey(func(ev ui.KeyEvent) bool { … }) returning whether it took the key; window-wide, ui.Shortcut(mods, key, fn)
				switch {
				case in.Changed():
					if p.query == p.appliedQuery {
						break
					}
					p.appliedQuery = p.query
					filtered := a.branchItems()
					p.sel = firstChoosable(filtered)
					if p.sel < len(filtered) {
						a.previewBranchItem(filtered[p.sel])
					}
				case in.Submitted():
					if p.sel < len(items) {
						a.chooseBranch(items[p.sel])
					}
				case in.Shortcut(0, ui.KeyEscape):
					a.closeBranchPicker()
				case in.Shortcut(0, ui.KeyDown):
					a.moveBranchSel(items, 1)
				case in.Shortcut(0, ui.KeyUp):
					a.moveBranchSel(items, -1)
				}
			})
			// TODO(mygo 1.0): .Background(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(colors().Separator))
			unsaved := a.branchPreviewUnsavedFiles()
			showNotice := !p.compare && (p.previewErr != "" || len(unsaved) > 0)
			noticeReserve := float32(0)
			if showNotice {
				noticeReserve = 92
			}
			listMax := min(float32(360), max(80, height-54-noticeReserve))
			// TODO(mygo 1.0): .MaxHeight(listMax) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			a.branchPickerList(items, listMax).Style(style.MaxHeight(listMax), style.Width(style.Fill))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if showNotice {
				// TODO(mygo 1.0): .Background(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(colors().Separator))
				a.branchPickerNotice(unsaved)
			}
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
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.MsgReadingBranches()).Style(style.FontSize(12), style.TextColor(colors().Muted))
		})
	case p.err != "":
		// TODO(mygo 1.0): .TextColor(colors().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		return ui.Text(p.err).Style(style.FontSize(12), style.TextColor(colors().Err), style.Padding(8))
	case len(items) == 0:
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		return ui.Text(locales.MsgNoBranches()).Style(style.FontSize(12), style.TextColor(colors().Muted), style.Padding(8))
	default:
		hoveredBranch := false
		// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
		// TODO(mygo 1.0): .MinHeight(branchPickerListMinHeight(items, maxHeight)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		list := ui.List(&p.list, len(items), func(i int) { a.branchRow(items, i, &hoveredBranch) }).
			Style(style.MaxHeight(maxHeight), style.MinHeight(branchPickerListMinHeight(items, maxHeight))).Label(locales.MsgBranches())
		if !p.compare && !hoveredBranch {
			a.clearBranchHover()
		}
		return list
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
				// TODO(mygo 1.0): .TextColor(colors().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(branchPreviewText("gitBranchPreviewError")).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(colors().Err))
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(p.previewErr).Style(style.FontSize(11), style.TextColor(colors().Muted))
				return
			}
			for i, file := range unsaved {
				path := file.Path
				if file.OldPath != "" {
					path = file.OldPath + " → " + file.Path
				}
				ui.Row().Key(fmt.Sprintf("branch-preview-unsaved-%d", i)).Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
					// TODO(mygo 1.0): .TextColor(a.gitStatusColor(file.Status)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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

func (a *App) branchRow(items []branchItem, i int, hoveredBranch *bool) {
	p := &a.git.picker
	it := items[i]
	if it.heading != "" {
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(it.heading).Key(i).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(colors().Muted), style.Padding(8, 8, 3, 8))
		return
	}
	row := ui.Row().Key(i).Style(style.Width(style.Fill), style.Padding(5, 8), style.Gap(8), style.Radius(6), style.Align(style.Center), style.Cursor(style.CursorPointer))
	if !p.compare {
		// TODO(mygo 1.0): HandleInput is gone: use OnPointer, OnPointerMove, OnKey, OnScroll and OnTouch
		row.HandleInput(func(ev ui.InputEvent) bool {
			// TODO(mygo 1.0): this ui.InputKind is gone: use OnPointer (ui.PointerEvent), OnPointerMove, OnKey (ui.KeyEvent), OnScroll, OnPinch and OnTouch
			if ev.Kind == ui.InputPointerMove {
				p.pointerMoveSeq++
			}
			return false
		})
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	hovered := row.Hovered()
	if !p.compare && hovered && it.branch != nil {
		*hoveredBranch = true
		key := branchPreviewKey(*it.branch)
		if p.hoveredBranchKey != key || p.hoveredBranchSeq != p.pointerMoveSeq {
			p.hoveredBranchKey, p.hoveredBranchSeq = key, p.pointerMoveSeq
			p.sel = i
			a.previewBranchItem(it)
		}
	}
	selected := i == p.sel
	text, sub := colors().Text, colors().Muted
	if selected {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(style.Palette.Accent)
		text, sub = style.RGB(0xff, 0xff, 0xff), style.RGBA(0xff, 0xff, 0xff, 0.75)
	}
	if hovered && !selected {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(colors().Pill)
	}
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
			symbolIcon(icons.Plus, 13, text)
			// TODO(mygo 1.0): .TextColor(text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.MsgCreateBranch()+it.create+"”").Style(style.FontSize(13), style.TextColor(text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
			return
		}
		b := it.branch
		check := ui.Box().Style(style.Width(13), style.Height(13), style.NoShrink(true))
		if b.Current {
			check.Children(func() { symbolIcon(icons.Check, 13, text) })
		}
		ui.Column().Style(style.Grow(1), style.Shrink(1)).Children(func() {
			// TODO(mygo 1.0): .TextColor(text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(b.Name).Style(style.FontSize(13), style.TextColor(text), style.SingleLine(true), style.Ellipsis("…"))
			detail := b.Subject
			if b.Track != "" {
				detail = b.Track + " · " + detail
			}
			// TODO(mygo 1.0): .TextColor(sub) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			commitSubject(detail, commitSubjectCaption).Style(style.TextColor(sub))
		})
		if !b.Date.IsZero() {
			// TODO(mygo 1.0): .TextColor(sub) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
