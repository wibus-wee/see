package app

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/search"
	"see/locales"
)

// searchEditTab is the tab of the find navigator's results as one
// editable document, as Zed's multibuffer: each file's matching lines,
// with a little context, edited in place and saved back to each file.
const searchEditTab = diffTabPrefix + "search"

// searchEditContext is how many lines show around a match.
const searchEditContext = 2

// searchEditMaxBytes bounds closed-file reads in Search Edit so oversized
// files return an error instead of exhausting memory.
const searchEditMaxBytes = 64 << 20

type searchEditView struct {
	opts     search.Options
	files    []*searchEditFile
	loading  bool
	loadSeq  uint64
	err      error
	note     string
	noteErr  bool
	saving   bool
	scroll   *ui.ScrollState
	revision *ui.Signal[int]
	matcher  *regexp.Regexp
}

type searchEditFile struct {
	path     string
	excerpts []*searchExcerpt
	matches  int
	err      error
}

// searchExcerpt is lines first.. of a file as read, and the editor that
// edits them.
type searchExcerpt struct {
	first    int
	orig     []string
	st       *editor.State
	focus    ui.Element
	bgsVer   uint64
	bgsValid bool
}

func searchEditText(key string) string { return locales.Catalog.Format(i18n.Locale(), key, nil) }

func searchEditCount(key string, n ...int) string {
	s := searchEditText(key)
	for _, v := range n {
		s = strings.Replace(s, "%d", fmt.Sprint(v), 1)
	}
	return s
}

// searchExcerptRanges merges the lines around matches into ranges of
// lines [start, end) of a file of lineCount lines.
func searchExcerptRanges(lines []int, lineCount, context int) [][2]int {
	lines = slices.Clone(lines)
	slices.Sort(lines)
	var out [][2]int
	for _, l := range lines {
		if l < 0 || l >= lineCount {
			continue
		}
		start, end := max(0, l-context), min(lineCount, l+context+1)
		if n := len(out); n > 0 && start <= out[n-1][1] {
			out[n-1][1] = max(out[n-1][1], end)
			continue
		}
		out = append(out, [2]int{start, end})
	}
	return out
}

// textLines splits a file's text into lines without their endings, and
// tells the ending it uses and whether its last line ends with one.
func textLines(text string) (lines []string, eol string, trailing bool) {
	eol = "\n"
	if strings.Contains(text, "\r\n") {
		eol = "\r\n"
		text = strings.ReplaceAll(text, "\r\n", "\n")
	}
	if text == "" {
		return nil, eol, false
	}
	trailing = strings.HasSuffix(text, "\n")
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n"), eol, trailing
}

// excerptLines are the lines an excerpt's editor holds: none when it
// was emptied.
func excerptLines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// lineEdit replaces lines first..first+len(old) of a file, which must
// still read old, with new.
type lineEdit struct {
	first    int
	old, new []string
}

// spliceLines applies edits, of disjoint ranges, to text, keeping its
// line endings; search.ErrStaleMatches when its lines are not the ones
// an edit was made over.
func spliceLines(text string, edits []lineEdit) (string, error) {
	lines, eol, trailing := textLines(text)
	edits = slices.Clone(edits)
	slices.SortFunc(edits, func(a, b lineEdit) int { return b.first - a.first })
	for _, e := range edits {
		end := e.first + len(e.old)
		if e.first < 0 || end > len(lines) || !slices.Equal(lines[e.first:end], e.old) {
			return "", search.ErrStaleMatches
		}
		lines = slices.Concat(lines[:e.first], e.new, lines[end:])
	}
	out := strings.Join(lines, eol)
	if trailing && len(lines) > 0 {
		out += eol
	}
	return out, nil
}

// searchMatcher finds the query in edited text as ripgrep did, for its
// highlights; nil when Go's regular expressions cannot.
func searchMatcher(o search.Options) *regexp.Regexp {
	q := o.Query
	if !o.Regexp {
		q = regexp.QuoteMeta(q)
	}
	if o.WholeWord {
		q = `\b(?:` + q + `)\b`
	}
	if !o.CaseSensitive {
		q = `(?i)` + q
	}
	re, err := regexp.Compile(q)
	if err != nil || o.Query == "" {
		return nil
	}
	return re
}

func (v *searchEditView) dirty() bool {
	for _, f := range v.files {
		if f.dirty() {
			return true
		}
	}
	return false
}

func (v *searchEditView) dirtyCount() int {
	n := 0
	for _, f := range v.files {
		if f.dirty() {
			n++
		}
	}
	return n
}

func (v *searchEditView) dirtyVersion() uint64 {
	var h uint64
	for _, f := range v.files {
		for _, x := range f.excerpts {
			if x.st.Buffer.Modified() {
				h = h*31 + x.st.Buffer.Version() + 1
			}
		}
	}
	return h
}

func (a *App) openDocForSearchPath(path string) *doc {
	if d := a.docs[path]; d != nil && d.buf != nil {
		return d
	}
	var fallback *doc
	for _, d := range a.docsForDiskPath(path) {
		if d == nil || d.buf == nil {
			continue
		}
		if d.buf.Modified() {
			return d
		}
		if fallback == nil {
			fallback = d
		}
	}
	return fallback
}

func (a *App) saveSearchEdits(views []*searchEditView) bool {
	allOK := true
	for _, v := range views {
		if v != nil && v.dirty() {
			if !a.saveSearchEdit(v) {
				allOK = false
			}
		}
	}
	return allOK
}

func (f *searchEditFile) dirty() bool {
	for _, x := range f.excerpts {
		if x.st.Buffer.Modified() {
			return true
		}
	}
	return false
}

// openSearchEdit shows the find navigator's results as an editable
// document, in the tab it has when one is open.
func (a *App) openSearchEdit() {
	f := &a.find
	if f.running || len(f.results) == 0 {
		return
	}
	for _, g := range a.groups() {
		if v := g.diffs[searchEditTab]; v != nil && g.has(searchEditTab) {
			if !v.search.dirty() && !v.search.saving {
				a.loadSearchEdit(v.search)
			}
			a.activateIn(g, searchEditTab)
			return
		}
	}
	g := a.focus
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	v := &searchEditView{scroll: ui.NewScrollState(), revision: ui.NewSignal(0)}
	g.diffs[searchEditTab] = &gitDiffTab{name: searchEditText("searchEditTab"), search: v}
	g.addTab(searchEditTab, len(g.order))
	a.activateIn(g, searchEditTab)
	a.term.setLayout(a.term.open, false, a.term.view)
	a.loadSearchEdit(v)
}

// loadSearchEdit reads the files of the displayed results for their
// excerpts, snapshotting open documents on the UI thread and reading
// closed files from disk off the UI thread.
func (a *App) loadSearchEdit(v *searchEditView) {
	if v == nil || v.saving {
		return
	}
	defer v.refreshView()
	v.loadSeq++
	loadSeq := v.loadSeq
	results := slices.Clone(a.find.results)
	v.opts, v.files, v.loading, v.err, v.note, v.noteErr = a.find.ran, nil, true, nil, "", false
	v.matcher = searchMatcher(v.opts)
	type read struct {
		text string
		snap editor.Snapshot
		open bool
		err  error
	}
	texts := make([]read, len(results))
	for i, r := range results {
		if d := a.openDocForSearchPath(r.Path); d != nil && d.buf != nil {
			texts[i] = read{snap: d.buf.Snapshot(), open: true}
		}
	}
	gen := a.gen
	a.safeGo("app/search_edit/loadSearchEdit", func() {
		for i, r := range results {
			if texts[i].open {
				texts[i].text = texts[i].snap.String()
				continue
			}
			b, err := readBoundedSearchEditFile(r.Path, searchEditMaxBytes)
			texts[i] = read{text: strings.TrimPrefix(string(b), "\ufeff"), err: err}
		}
		a.post.Post(func() {
			if a.gen != gen || v.saving || v.loadSeq != loadSeq {
				return
			}
			defer v.refreshView()
			v.loading = false
			for i, r := range results {
				file := &searchEditFile{path: r.Path, matches: len(r.Matches), err: texts[i].err}
				v.files = append(v.files, file)
				if file.err != nil {
					continue
				}
				lines, _, _ := textLines(texts[i].text)
				var at []int
				for _, m := range r.Matches {
					at = append(at, m.Line)
				}
				for _, rg := range searchExcerptRanges(at, len(lines), searchEditContext) {
					file.excerpts = append(file.excerpts, a.newSearchExcerpt(file, rg[0], lines[rg[0]:rg[1]]))
				}
			}
		})
	})
}

func (a *App) newSearchExcerpt(f *searchEditFile, first int, lines []string) *searchExcerpt {
	x := &searchExcerpt{first: first, orig: slices.Clone(lines)}
	buf := editor.NewBuffer(strings.Join(lines, "\n"))
	buf.SetLanguage(languageFor(filepath.Base(f.path), ""))
	x.st = &editor.State{
		Buffer:          buf,
		Label:           fmt.Sprintf("%s:%d", a.workspacePath(f.path), first+1),
		Bindings:        editorBindings(),
		Theme:           a.edTheme,
		FitContent:      true,
		NoScrollbars:    true,
		NoFolding:       true,
		NoScrollPastEnd: true,
		NoIndentGuides:  true,
	}
	a.applyEditorPrefs(x.st)
	x.st.SoftWrap = false
	x.st.LineNumbers = editor.LineNumbersOff
	return x
}

// excerptBackgrounds highlights the query in an excerpt as it reads now.
func (v *searchEditView) excerptBackgrounds(x *searchExcerpt, color style.Color) {
	ver := x.st.Buffer.Version()
	if x.bgsValid && x.bgsVer == ver {
		return
	}
	x.bgsValid, x.bgsVer = true, ver
	x.st.TextBackgrounds = x.st.TextBackgrounds[:0]
	if v.matcher == nil {
		return
	}
	text := x.st.Buffer.String()
	for _, m := range v.matcher.FindAllStringIndex(text, -1) {
		if m[1] > m[0] {
			x.st.TextBackgrounds = append(x.st.TextBackgrounds, editor.TextBackground{Start: m[0], End: m[1], Color: color})
		}
	}
}

// saveSearchEdit writes each edited file's excerpts back: into its
// open document, saved, or into the file on disk. It returns true when
// every dirty file was saved cleanly.
func (a *App) saveSearchEdit(v *searchEditView) bool {
	if v == nil || v.saving {
		return false
	}
	if !v.dirty() {
		return true
	}
	v.saving = true
	defer func() {
		v.saving = false
		v.refreshView()
	}()
	saved, failed := 0, 0
	var firstIssue string
	issue := func(path string, err error) {
		failed++
		if firstIssue == "" {
			firstIssue = replaceIssue(path, err)
		}
	}
	for _, f := range v.files {
		if !f.dirty() {
			continue
		}
		var edits []lineEdit
		for _, x := range f.excerpts {
			if x.st.Buffer.Modified() {
				edits = append(edits, lineEdit{first: x.first, old: x.orig, new: excerptLines(x.st.Buffer.String())})
			}
		}
		if a.replaceProtected(f.path) {
			failed++
			if firstIssue == "" {
				firstIssue = locales.MsgReplaceProtected(filepath.Base(f.path))
			}
			continue
		}
		var d *doc
		for _, cand := range a.docsForDiskPath(f.path) {
			if cand != nil && cand.buf != nil {
				d = cand
				if cand.path == f.path {
					break
				}
			}
		}
		if d != nil {
			text, err := spliceLines(d.buf.String(), edits)
			if err != nil {
				issue(f.path, err)
				continue
			}
			beforeVer := d.buf.Version()
			d.buf.Set(text)
			if !a.saveDoc(d, false) {
				steps := d.buf.Version() - beforeVer
				for range steps {
					if !d.buf.Undo() {
						break
					}
				}
				issue(f.path, errors.New(searchEditText("searchEditSaveFailed")))
				continue
			}
		} else if err := a.writeSearchEdits(f.path, edits); err != nil {
			issue(f.path, err)
			continue
		} else {
			a.recordWakaTime(f.path, false, true)
		}
		f.settle()
		saved++
	}
	v.noteErr = failed > 0
	v.note = searchEditCount("searchEditSaved", saved)
	if failed > 0 {
		v.note += " " + locales.MsgWorkspaceReplaceSkipped(failed) + " " + firstIssue
	}
	if saved > 0 {
		a.invalidateHover()
		a.refreshGit()
		if a.find.ran == v.opts {
			a.runFind()
		}
	}
	return failed == 0 && !v.dirty()
}

// settle makes a file's excerpts, as saved, the lines they edit.
func (f *searchEditFile) settle() {
	shift := 0
	for _, x := range f.excerpts {
		x.first += shift
		lines := excerptLines(x.st.Buffer.String())
		shift += len(lines) - len(x.orig)
		x.orig = lines
		x.st.Buffer.MarkSaved()
	}
}

// writeSearchEdits writes edits to a file no document has open, confined inside
// its workspace root via *os.Root while rejecting symlinks and external TOCTOU
// modifications between reading the initial preimage and atomic rename.
func (a *App) writeSearchEdits(path string, edits []lineEdit) error {
	clean := filepath.Clean(path)
	rootDir := a.workspaceRootForPath(clean)
	if rootDir == "" {
		rootDir = filepath.Dir(clean)
	}
	rel, err := filepath.Rel(rootDir, clean)
	if err != nil || !filepath.IsLocal(rel) {
		return os.ErrPermission
	}
	wsRoot, err := os.OpenRoot(rootDir)
	if err != nil {
		return err
	}
	defer wsRoot.Close()
	relDir, name := filepath.Split(filepath.Clean(rel))
	if relDir == "" {
		relDir = "."
	}
	parent, err := wsRoot.OpenRoot(filepath.Clean(relDir))
	if err != nil {
		return err
	}
	defer parent.Close()
	beforeBytes, beforeInfo, err := readConfinedSearchTarget(parent, name)
	if err != nil {
		return err
	}
	before := string(beforeBytes)
	bom := strings.HasPrefix(before, "\ufeff")
	text := strings.TrimPrefix(before, "\ufeff")
	after, err := spliceLines(text, edits)
	if err != nil {
		return err
	}
	if bom {
		after = "\ufeff" + after
	}
	if after == before {
		return nil
	}
	tmpName := ".see-searchedit-" + rand.Text()
	tmp, err := parent.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer parent.Remove(tmpName)
	if _, err = io.WriteString(tmp, after); err == nil {
		err = tmp.Chmod(beforeInfo.Mode().Perm())
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	curBytes, curInfo, err := readConfinedSearchTarget(parent, name)
	if err != nil {
		return err
	}
	if string(curBytes) != before || !os.SameFile(beforeInfo, curInfo) || beforeInfo.Mode() != curInfo.Mode() {
		return search.ErrStaleMatches
	}
	return parent.Rename(tmpName, name)
}

func readConfinedSearchTarget(parent *os.Root, name string) ([]byte, os.FileInfo, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, search.ErrNotText
	}
	if info.Mode().Perm()&0o222 == 0 {
		return nil, nil, os.ErrPermission
	}
	f, err := parent.OpenFile(name, os.O_RDONLY, 0)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !os.SameFile(info, opened) {
		return nil, nil, search.ErrStaleMatches
	}
	b, err := io.ReadAll(io.LimitReader(f, searchEditMaxBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if len(b) > searchEditMaxBytes {
		return nil, nil, search.ErrNotText
	}
	return b, info, nil
}

func readBoundedSearchEditFile(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > maxBytes {
		return nil, search.ErrNotText
	}
	return b, nil
}

// revertSearchEdit takes back every unsaved edit of the results.
func (v *searchEditView) revert() {
	defer v.refreshView()
	for _, f := range v.files {
		for _, x := range f.excerpts {
			if x.st.Buffer.Modified() {
				x.st.Buffer.Set(strings.Join(x.orig, "\n"))
				x.st.Buffer.MarkSaved()
			}
		}
	}
	v.note, v.noteErr = "", false
}

// excerptAfter is the excerpt following x in the results, or before it
// with dir -1.
func (v *searchEditView) excerptAfter(x *searchExcerpt, dir int) *searchExcerpt {
	var all []*searchExcerpt
	for _, f := range v.files {
		all = append(all, f.excerpts...)
	}
	i := slices.Index(all, x) + dir
	if i < 0 || i >= len(all) {
		return nil
	}
	return all[i]
}

func (a *App) searchEditContent(g *group, v *searchEditView) {
	ui.Dynamic(func() {
		v.revision.Get()
		a.searchEditResults(g, v)
	})
}

func (v *searchEditView) refreshView() {
	if v.revision != nil {
		v.revision.Set(v.revision.Peek() + 1)
	}
}

func (a *App) searchEditResults(g *group, v *searchEditView) {
	switch {
	case v.loading:
		ui.Row().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
			ui.Spinner()
			ui.Text(searchEditText("searchEditReading")).Style(style.FontSize(13), style.TextColor(mutedColor))
		})
		return
	case len(v.files) == 0:
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Text(searchEditText("searchEditEmpty")).Style(style.FontSize(14), style.TextColor(mutedColor))
		})
		return
	}
	match := colors().Match
	ui.ScrollView().Key(v).Style(style.Grow(1), style.Width(style.Fill)).TrackScroll(v.scroll).Label(searchEditText("searchEditTab")).Children(func() {
		ui.Column().Style(style.Width(style.Fill)).Children(func() {
			for _, f := range v.files {
				ui.Column().Key(f).Style(style.Width(style.Fill)).Children(func() {
					a.searchEditHeader(g, v, f)
					if f.err != nil {
						ui.Text(describeErr(f.err)).Style(style.FontSize(12), style.TextColor(errColor), style.Padding(4, 10))
						return
					}
					for i, x := range f.excerpts {
						if i > 0 {
							ui.Row().Style(style.Width(style.Fill), style.Height(14), style.Padding(0, 10), style.Align(style.Center), style.Background(colors().TabBar)).Children(func() {
								ui.Text("⋯").Style(style.FontSize(10), style.TextColor(dimColor), style.SingleLine(true))
							})
						}
						v.excerptBackgrounds(x, match)
						a.searchExcerptView(g, v, f, x)
					}
				})
			}
		})
	})
}

func (a *App) searchEditHeader(g *group, v *searchEditView, f *searchEditFile) {
	header := ui.Row().Style(style.Width(style.Fill), style.Height(26), style.Padding(0, 10), style.Gap(6), style.Align(style.Center), style.Background(colors().TabBar), style.BorderColor(hairlineColor), style.Cursor(style.CursorPointer), style.BorderWidth(1, 0, 1, 0)).Label(f.path).Tooltip(searchEditText("searchEditOpenFile"))
	header.OnClick(func() {
		a.observeFocusedGroup(g)
		var pos *editor.Pos
		if len(f.excerpts) > 0 {
			pos = &editor.Pos{Line: f.excerpts[0].first}
		}
		a.recordSourceOpen(a.openIn(g, f.path, goTo{pos: pos}))
	})
	header.Children(func() {
		fileIcon(filepath.Base(f.path), 14)
		ui.Text(filepath.Base(f.path)).Style(style.FontSize(12), style.FontWeight(style.Bold), style.SingleLine(true), style.NoShrink(true))
		if dir := filepath.Dir(a.workspacePath(f.path)); dir != "." {
			ui.Text(filepath.ToSlash(dir)).Style(style.FontSize(11), style.TextColor(dimColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).TruncateMiddle()
		}
		ui.Show(func() bool {
			for _, x := range f.excerpts {
				x.st.Version()
			}
			return f.dirty()
		}, func() {
			ui.Text("●").Style(style.FontSize(10), style.TextColor(style.Palette.Accent)).Tooltip(searchEditText("searchEditEdited"))
		})
		ui.Box().Style(style.Grow(1))
		ui.Dynamic(func() {
			for _, x := range f.excerpts {
				x.st.Version()
			}
			if n := v.fileMatches(f); n > 0 {
				ui.Text(fmt.Sprint(n)).Style(style.FontSize(11), style.TextColor(mutedColor), style.Padding(0, 6), style.Radius(8), style.Background(pillColor))
			}
		})
	})
}

// searchExcerptView is an excerpt's editor, numbered with the file's
// lines in a gutter of its own.
func (a *App) searchExcerptView(g *group, v *searchEditView, f *searchEditFile, x *searchExcerpt) {
	st := x.st
	lines := st.Buffer.LineCount()
	rowH := float32(st.LineTop(1) - st.LineTop(0))
	if rowH <= 0 {
		rowH = float32(a.cfg.EditorFontSize()) * 1.5
	}
	last := f.excerpts[len(f.excerpts)-1]
	digits := len(fmt.Sprint(last.first + last.st.Buffer.LineCount()))
	st.OnInput = func(ev editor.InputEvent) bool {
		if ev.Kind != editor.InputKeyDown || ev.Mods != 0 {
			return false
		}
		pos := st.CursorPos()
		var next *searchExcerpt
		switch {
		case ev.Key == ui.KeyDown && pos.Line == st.Buffer.LineCount()-1:
			next = v.excerptAfter(x, 1)
			if next != nil {
				next.st.GoTo(editor.Pos{Line: 0, Col: pos.Col})
			}
		case ev.Key == ui.KeyUp && pos.Line == 0:
			next = v.excerptAfter(x, -1)
			if next != nil {
				next.st.GoTo(editor.Pos{Line: next.st.Buffer.LineCount() - 1, Col: pos.Col})
			}
		}
		if next == nil {
			return false
		}
		next.focus.Focus()
		return true
	}
	ui.Row().Key(x).Style(style.Width(style.Fill), style.Align(style.Start)).Children(func() {
		gutter := ui.Column().Style(style.Width(float32(digits)*7.5+16), style.NoShrink(true), style.Padding(0, 8, 0, 4))
		gutter.Children(func() {
			for i := range lines {
				line := x.first + i

				n := ui.Row().Style(style.Height(rowH), style.Width(style.Fill), style.Justify(style.End), style.Align(style.Center), style.Cursor(style.CursorPointer)).
					Tooltip(searchEditText("searchEditOpenLine"))
				n.OnClick(func() {
					a.observeFocusedGroup(g)
					a.recordSourceOpen(a.openIn(g, f.path, goTo{pos: &editor.Pos{Line: line}}))
				})
				n.Children(func() {
					ui.Text(fmt.Sprint(line+1)).Style(style.FontSize(11), style.TextColor(dimColor), style.SingleLine(true))
				})
			}
		})
		view := editor.View(st).Style(style.Grow(1)).Ref(&x.focus)
		ui.Effect(func() {
			if view.FocusWithin() {
				a.observeFocusedGroup(g)
			}
		})
	})
}

func (a *App) searchEditStatusBar(g *group, v *searchEditView) {
	ui.Row().Style(style.Width(style.Fill), style.Height(26), style.Padding(0, 8), style.Gap(7), style.Align(style.Center), style.BorderColor(separatorColor), style.Background(colors().Editor), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		ui.Dynamic(func() {
			v.revision.Get()
			edited := 0
			for _, f := range v.files {
				for _, x := range f.excerpts {
					x.st.Version()
				}
				if f.dirty() {
					edited++
				}
			}
			switch {
			case v.note != "" && edited == 0:
				color := colors().Muted
				if v.noteErr {
					color = colors().Err
				}
				ui.Text(v.note).Style(style.FontSize(11), style.TextColor(color), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).Role(ui.RoleStatus)
			case edited > 0:
				ui.Text(searchEditCount("searchEditEditedFiles", edited)).Style(style.FontSize(11), style.TextColor(style.Palette.Accent), style.SingleLine(true))
			default:
				ui.Text(searchEditText("searchEditHint")).Style(style.FontSize(11), style.TextColor(mutedColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
			}
			ui.Box().Style(style.Grow(1))
			ui.Button(searchEditText("searchEditRevert")).Style(style.FontSize(11), style.Height(20), style.Padding(1, 7)).Disabled(edited == 0).KeepFocus().
				OnClick(func() { v.revert() })
			ui.PrimaryButton(searchEditText("searchEditSave")).Style(style.FontSize(11), style.Height(20), style.Padding(1, 7)).Disabled(edited == 0).KeepFocus().
				Tooltip(keyLabel("Cmd+", "S")).OnClick(func() { a.saveSearchEdit(v) })
		})
	})
}

func (v *searchEditView) summary() string {
	matches, files := v.matchCount()
	return searchEditCount("searchEditSummary", matches, files)
}

// fileMatches counts the query in a file's excerpts as they read now.
func (v *searchEditView) fileMatches(f *searchEditFile) int {
	if v.matcher == nil {
		return f.matches
	}
	n := 0
	for _, x := range f.excerpts {
		n += len(v.matcher.FindAllStringIndex(x.st.Buffer.String(), -1))
	}
	return n
}

// matchCount counts the matches, and the files with any, as the
// excerpts read now.
func (v *searchEditView) matchCount() (matches, files int) {
	for _, f := range v.files {
		if n := v.fileMatches(f); n > 0 {
			matches += n
			files++
		}
	}
	return matches, files
}
