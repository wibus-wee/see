package app

import (
	"cmp"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"see/internal/git"
	"see/internal/langserver"
	"see/internal/languages"
	"see/internal/lsp"
	"see/internal/workspace"
	"see/locales"
)

type problemsState struct {
	query    string
	expanded *ui.Set[problemKey]
	choice   *ui.Signal[problemKey]
	input    *ui.Signal[string]
	revision *ui.Signal[int]
	seen     map[string]bool
	disk     map[string]*diskProblems
	started  bool
	starting int

	initialized bool
	// selected is the chosen diagnostic's identity; problemKey.item is
	// only an index in its file, which another diagnostic takes over as
	// a refresh inserts or removes one before it. selOK tells whether
	// selected holds a diagnostic at all: the selection's row may be a
	// file's, or empty. selKey is the key the identity belongs to, told
	// apart from the rows the keys move over, whose keys differ.
	selected problemIdentity
	selOK    bool
	selKey   problemKey
}

// problemIdentity is a diagnostic as a row shows it: its file, position
// and message. problemLocations skips diagnostics of a stale buffer
// version, so the position it compares is the one the user saw.
type problemIdentity struct {
	path    string
	line    int
	col     int
	message string
}

func problemIdentityOf(p problemLocation) problemIdentity {
	return problemIdentity{path: p.path, line: p.pos.Line, col: p.pos.Col, message: p.diagnostic.Message}
}

func (p *problemsState) init() {
	p.expanded = ui.NewSet[problemKey]()
	p.choice = ui.NewSignal(problemKey{})
	p.input = ui.NewSignal(p.query)
	p.revision = ui.NewSignal(0)
	p.initialized = true
}

func (p *problemsState) refreshView() {
	if p.revision != nil {
		p.revision.Set(p.revision.Peek() + 1)
	}
}

func (p *problemsState) setQuery(query string) {
	p.query = query
	if p.input != nil {
		p.input.Set(query)
	}
}

type diskProblems struct {
	server   *langserver.Server
	client   langserver.Client
	encoding string
	items    []lsp.Diagnostic
}

type problemLocation struct {
	path       string
	version    uint64
	diagnostic editor.Diagnostic
	pos        editor.Pos
	disk       *diskProblems
	ordinal    int
}

// problemKey is a row of the Problems navigator: a file, or one of its
// diagnostics, which item indexes in the file's sorted rows.
type problemKey struct {
	path string
	item int
}

// problemGroups is the Problems navigator's rows by file: the files in
// order, and each file's diagnostics sorted by line, as Xcode's Issue
// Navigator groups its issues.
type problemGroups struct {
	files []string
	items map[string][]problemLocation
}

func problemText(key string) string { return locales.Catalog.Format(i18n.Locale(), key, nil) }

func (a *App) problemLocations() []problemLocation {
	var rows []problemLocation
	if a.root == "" {
		return nil
	}
	query := strings.ToLower(strings.TrimSpace(a.problems.query))
	matches := func(path, message, source string) bool {
		return query == "" || strings.Contains(strings.ToLower(a.workspacePath(path)+" "+message+" "+source), query)
	}
	for path, d := range a.docs {
		if !a.currentProblemBuffer(d) || !a.withinWorkspace(path) {
			continue
		}
		for i, diagnostic := range d.diagnostics {
			if diagnostic.Start < 0 || diagnostic.Start > d.buf.Len() {
				continue
			}
			if matches(path, diagnostic.Message, diagnostic.Source) {
				rows = append(rows, problemLocation{path: path, version: d.diagnosticVersion, diagnostic: diagnostic, pos: d.buf.Pos(diagnostic.Start), ordinal: i})
			}
		}
	}
	for path, report := range a.problems.disk {
		if !a.currentDiskProblems(path, report) {
			continue
		}
		for i, diagnostic := range report.items {
			if matches(path, diagnostic.Message, diagnostic.Source) {
				start := diagnostic.Range.Start
				rows = append(rows, problemLocation{
					path: path, disk: report, ordinal: i, pos: editor.Pos{Line: start.Line, Col: start.Character},
					diagnostic: editor.Diagnostic{Severity: diagnosticSeverity(diagnostic.Severity), Message: diagnostic.Message, Source: diagnostic.Source},
				})
			}
		}
	}
	slices.SortFunc(rows, func(a, b problemLocation) int {
		if n := cmp.Compare(a.path, b.path); n != 0 {
			return n
		}
		return problemOrder(a, b)
	})
	return rows
}

// problemOrder places a diagnostic in its file: by line, then column, as
// Xcode orders a file's issues. The rest only keep the order stable.
func problemOrder(a, b problemLocation) int {
	if n := cmp.Compare(a.pos.Line, b.pos.Line); n != 0 {
		return n
	}
	if n := cmp.Compare(a.pos.Col, b.pos.Col); n != 0 {
		return n
	}
	if n := cmp.Compare(a.diagnostic.Severity, b.diagnostic.Severity); n != 0 {
		return n
	}
	if n := cmp.Compare(a.diagnostic.Message, b.diagnostic.Message); n != 0 {
		return n
	}
	return cmp.Compare(a.ordinal, b.ordinal)
}

// problemGroupsByFile arranges locations, sorted as problemLocations',
// into files in path order, each file's rows in line order.
func problemGroupsByFile(locations []problemLocation) problemGroups {
	files := problemGroups{items: map[string][]problemLocation{}}
	for _, location := range locations {
		if len(files.items[location.path]) == 0 {
			files.files = append(files.files, location.path)
		}
		files.items[location.path] = append(files.items[location.path], location)
	}
	return files
}

func (a *App) currentProblemBuffer(d *doc) bool {
	if d == nil || d.buf == nil || d.gone || d.diagnostics == nil || d.diagnosticVersion != d.buf.Version() {
		return false
	}
	if d.diagnosticServer != nil {
		if a.diagnosticsServerFor(d.path) != d.diagnosticServer || d.diagnosticServer.Current() != d.diagnosticClient {
			return false
		}
		state, _ := d.diagnosticServer.Status()
		return state != langserver.Failed && state != langserver.Stopping
	}
	if m := a.diagnosticsServerFor(d.path); m != nil {
		if state, _ := m.Status(); state == langserver.Failed || state == langserver.Stopping {
			return false
		}
	}
	return true
}

func (a *App) currentDiskProblems(path string, report *diskProblems) bool {
	if a.diagnosticsServerFor(path) != report.server || report.server.Current() != report.client {
		return false
	}
	d := a.docs[path]
	return d == nil || (!d.gone && !a.currentProblemBuffer(d) && (d.buf == nil || !d.buf.Modified()))
}

func (a *App) openProblem(p problemLocation) {
	d := a.docs[p.path]
	if p.disk != nil {
		if a.problems.disk[p.path] != p.disk || !a.currentDiskProblems(p.path, p.disk) {
			a.problems.refreshView()
			return
		}
	} else if !a.currentProblemBuffer(d) || d.diagnosticVersion != p.version || !slices.Contains(d.diagnostics, p.diagnostic) {
		a.problems.refreshView()
		return
	}
	if here, ok := a.here(); ok {
		a.hist.Push(here)
	}
	a.cancelNav()
	to := goTo{pos: &p.pos}
	if p.disk != nil {
		pos := p.disk.items[p.ordinal].Range.Start
		to = goTo{lsp: &pos, enc: p.disk.encoding}
	}
	a.openFileAt(p.path, to)
}

// previewProblem places an already open editor at the diagnostic without
// touching the keyboard, as a file's click in the project navigator
// previews: Down and Enter must keep walking the rows after a click, so
// the row's click cannot take the keys to the editor the way opening
// with a position does. A file without an editor does not open on a
// click, as a preview neither.
func (a *App) previewProblem(p problemLocation) bool {
	g := a.focus
	if g == nil {
		return false
	}
	path := a.docPath(p.path)
	if d := a.docs[path]; d != nil {
		path = d.path
	}
	st := g.eds[path]
	d := a.docs[path]
	if st == nil || d == nil || d.buf == nil {
		return false
	}
	// The cursor moving to the diagnostic is a jump Go Back undoes; the
	// keyboard is the preview's only difference from opening, staying
	// with the rows so Down and Enter keep walking them.
	if here, ok := a.here(); ok {
		a.hist.Push(here)
	}
	a.cancelNav()
	st.GoTo(clampPos(d.buf, p.pos))
	st.Refresh()
	d.previewOpened = true
	a.activateIn(g, path)
	a.focusPreview = ""
	return true
}

func (a *App) showProblems() {
	a.sidebarOff.Set(false)
	a.navigator.Set(navProblems)
	a.startProjectDiagnostics()
}

func (a *App) startProjectDiagnostics() {
	if a.root == "" || a.problems.started || !a.workspaceTrusted() {
		return
	}
	a.problems.started = true
	a.problems.starting++
	a.problems.refreshView()
	gen, trustGen, ctx := a.gen, a.trustGeneration(), a.wsCtx
	folders := slices.Clone(a.workspaceFolders)
	type scanRoot struct {
		root, realRoot string
		ignored        *git.Ignored
	}
	roots := make([]scanRoot, 0, len(folders))
	for _, folder := range folders {
		realRoot := folder.Path
		if resolved, err := filepath.EvalSymlinks(folder.Path); err == nil {
			realRoot = resolved
		}
		roots = append(roots, scanRoot{root: folder.Path, realRoot: realRoot, ignored: a.ignored[folder.Path]})
	}
	type lane struct {
		server *langserver.Server
		covers func(string) bool
	}
	lanes := []lane{
		{a.lsp, func(path string) bool {
			name := filepath.Base(path)
			return strings.EqualFold(filepath.Ext(path), ".go") || name == "go.mod" || name == "go.work"
		}},
		{a.tsLSP, func(path string) bool { return languages.TypeScriptLanguage(path) != "" }},
		{a.cmakeLSP, func(path string) bool { return languages.CMakeLanguage(path) != "" }},
		{a.clangLSP, func(path string) bool { return languages.ClangLanguage(path) != "" }},
	}
	for i := range a.customLSPSpecs {
		lanes = append(lanes, lane{a.customLSPs[i], a.customCovers[i]})
	}
	lanes = append(lanes, lane{a.swiftLSP, func(path string) bool { return languages.SwiftLanguage(path) != "" }})
	a.safeGo("app/problems/startProjectDiagnostics", func() {
		found := map[*langserver.Server]string{}
		var scanErr error
		for _, scan := range roots {
			if len(found) == len(lanes) || ctx.Err() != nil {
				break
			}
			err := filepath.WalkDir(scan.realRoot, func(path string, entry fs.DirEntry, err error) error {
				if ctx.Err() != nil || len(found) == len(lanes) {
					return fs.SkipAll
				}
				if err != nil {
					return nil
				}
				rel, _ := filepath.Rel(scan.realRoot, path)
				if entry.IsDir() {
					if path != scan.realRoot && (workspace.Ignored(entry.Name()) || scan.ignored.Dir(filepath.ToSlash(rel))) {
						return fs.SkipDir
					}
					return nil
				}
				if entry.Type().IsRegular() {
					p := filepath.Join(scan.root, rel)
					for _, lane := range lanes {
						if lane.server != nil && lane.covers(p) {
							if _, ok := found[lane.server]; !ok {
								found[lane.server] = p
							}
							break
						}
					}
				}
				return nil
			})
			if err != nil && scanErr == nil {
				scanErr = err
			}
		}
		a.post.Post(func() {
			if gen != a.gen || trustGen != a.trustGeneration() {
				return
			}
			a.problems.starting--
			defer a.problems.refreshView()
			if scanErr != nil {
				a.logErrorf("project diagnostics: %v", scanErr)
			}
			for _, path := range found {
				a.startProblemServer(path)
			}
		})
	})
}

func (a *App) startProblemServer(path string) {
	if !a.workspaceTrusted() {
		return
	}
	m := a.diagnosticsServerFor(path)
	if m == nil {
		return
	}
	if state, _ := m.Status(); state != langserver.Off {
		return
	}
	ctx, gen, trustGen := a.wsCtx, a.gen, a.trustGeneration()
	a.problems.starting++
	a.problems.refreshView()
	a.safeGo("app/problems/startProblemServer", func() {
		_, _ = m.Get(ctx)
		a.post.Post(func() {
			if gen == a.gen && trustGen == a.trustGeneration() {
				a.problems.starting--
				a.problems.refreshView()
			}
		})
	})
}

// problemSeverityColor is a diagnostic's color: the editor theme's, so the
// navigator, the underlines and the inline messages tell severities in the
// same colors.
func (a *App) problemSeverityColor(severity editor.Severity) s.Color {
	t := a.edTheme
	if t == nil {
		return s.Color{}
	}
	switch severity {
	case editor.SeverityWarning:
		return t.Warning
	case editor.SeverityInfo:
		return t.Info
	case editor.SeverityHint:
		return t.Hint
	}
	return t.Error
}

// problemSeverityGlyph is a diagnostic's icon, as Xcode's: a filled
// octagon, triangle, or circle. problemSeverityLabel names the severity
// for assistive technology.
func problemSeverityGlyph(severity editor.Severity) *ui.SVG {
	switch severity {
	case editor.SeverityWarning:
		return icons.Warning
	case editor.SeverityInfo, editor.SeverityHint:
		return icons.InfoFilled
	}
	return icons.Error
}

func problemSeverityLabel(severity editor.Severity) string {
	switch severity {
	case editor.SeverityWarning:
		return problemText("problemWarning")
	case editor.SeverityInfo:
		return problemText("problemInfo")
	case editor.SeverityHint:
		return problemText("problemHint")
	}
	return problemText("problemError")
}

func (a *App) problemChildren(k problemKey) []problemKey {
	if k.item >= 0 {
		return nil
	}
	rows := a.problemGroups.items[k.path]
	if len(rows) == 0 {
		return nil
	}
	out := make([]problemKey, len(rows))
	for i := range rows {
		out[i] = problemKey{path: k.path, item: i}
	}
	return out
}

func (a *App) problemsNavigator() {
	if !a.problems.initialized {
		a.problems.init()
	}
	a.filter.initView()
	ui.Column().Style(s.Width(s.Fill), s.Padding(navigatorContentTop, 10), s.Gap(6)).Children(func() {
		ui.SearchField(a.problems.input).OnChange(func() { a.problems.setQuery(a.problems.input.Peek()) }).Placeholder(problemText("filterProblems")).Label(problemText("filterProblems")).Style(s.Width(s.Fill))
		ui.Text(problemText("problemsProject")).Style(s.FontSize(11), s.TextColor(mutedColor), s.Width(s.Fill))
	})
	type problemsSnapshot struct {
		root      string
		trusted   bool
		starting  bool
		query     string
		locations []problemLocation
	}
	results := ui.NewSignal((*problemGroups)(nil))
	ui.WatchFunc(func() problemsSnapshot {
		a.problems.input.Get()
		a.problems.revision.Get()
		a.trustSignal().Get()
		a.workspace.Get()
		a.filter.revision.Get()
		if a.layout != nil {
			a.layout.revisionSignal().Get()
		}
		for _, g := range a.groups() {
			g.revisionSignal().Get()
		}
		for _, d := range a.docs {
			if d != nil {
				d.diagnosticsRevision().Get()
				d.bufVersionSignal().Get()
				d.diskStatusSignal().Get()
			}
		}
		return problemsSnapshot{
			root:      a.root,
			trusted:   a.workspaceTrusted(),
			starting:  a.problems.starting > 0,
			query:     a.problems.query,
			locations: a.problemLocations(),
		}
	}, func(next, _ problemsSnapshot) {
		if a.problems.seen == nil {
			a.problems.seen = map[string]bool{}
		}
		for _, row := range next.locations {
			if !a.problems.seen[row.path] {
				a.problems.seen[row.path] = true
				a.problems.expanded.Add(problemKey{path: row.path, item: -1})
			}
		}
		groups := problemGroupsByFile(next.locations)
		results.Set(&groups)
	}, func(prev, next problemsSnapshot) bool {
		return prev.root == next.root &&
			prev.trusted == next.trusted &&
			prev.starting == next.starting &&
			prev.query == next.query &&
			slices.Equal(prev.locations, next.locations)
	})
	ui.Dynamic(func() {
		if groups := results.Get(); groups != nil {
			a.problemResults(*groups)
		}
	})
}

func (a *App) problemResults(groups problemGroups) {
	a.problemGroups = groups
	if len(a.problemGroups.files) == 0 {
		if a.root != "" && !a.workspaceTrusted() {
			ui.Column().Style(s.Padding(6, 10), s.Gap(6)).Children(func() {
				ui.Text(a.trustProblemDetail()).Style(s.TextColor(mutedColor), s.Width(s.Fill))
				ui.Button(a.trustButtonLabel()).OnClick(func() { a.requestTrust(nil) })
			})
			return
		}
		text := "noProblemsReported"
		switch {
		case strings.TrimSpace(a.problems.query) != "":
			text = "noMatchingProblems"
		case a.problems.starting > 0:
			text = "problemsStarting"
		}
		ui.Text(problemText(text)).Style(s.TextColor(mutedColor), s.Padding(6, 10), s.Width(s.Fill))
		return
	}
	roots := make([]problemKey, len(a.problemGroups.files))
	for i, file := range a.problemGroups.files {
		roots[i] = problemKey{path: file, item: -1}
	}
	var tree *ui.TreeElement[problemKey, problemKey]
	tree = ui.Tree(roots, treeKey[problemKey], a.problemChildren, func(k problemKey, _ ui.TreeRow) {
		a.problemRow(k, func() {
			a.problems.choice.Set(k)
			tree.Focus()
		})
	}).
		Expanded(a.problems.expanded).Prefix(outlinePrefix(treeRowStep)).Select(a.problems.choice).OnActivate(a.activateProblemRow).
		Style(s.Grow(1), s.Width(s.Fill), s.Padding(0, sidebarInset)).Label(problemText("problemsList"))
	ui.WatchFunc(func() problemKey {
		k := a.problems.choice.Get()
		if k.item >= 0 {
			a.problems.expanded.Has(problemKey{path: k.path, item: -1})
		}
		return k
	}, func(k, _ problemKey) { a.reconcileProblemSelection(k) }, nil)
}

// reconcileProblemSelection keeps the selection's identity honest after
// a build: the list follows the chosen row's key across rebuilds, and
// the key's item is only a diagnostic's index in its file, so a refresh
// inserting or removing one before it retargets the row to a neighbor.
// Then the row's key is the chosen one's while its identity is not:
// the row of the diagnostic still naming it takes the choice back, or
// it is gone and the choice clears. A row of another key is one the
// keys or a click chose, which becomes the choice.
func (a *App) reconcileProblemSelection(k problemKey) {
	p := &a.problems
	if k.path == "" || (k.item >= 0 && !p.expanded.Has(problemKey{path: k.path, item: -1})) {
		// The choice may already be gone with its rows, as a filter
		// hiding its key; Choose(-1) here would be the app clearing a
		// choice the user just made again.
		p.selected, p.selOK = problemIdentity{}, false
		return
	}
	if k.item < 0 {
		p.selected, p.selOK = problemIdentity{}, false
		return
	}
	rows := a.problemGroups.items[k.path]
	if k.item < len(rows) {
		identity := problemIdentityOf(rows[k.item])
		if !p.selOK || p.selKey != k || p.selected == identity {
			p.selected, p.selOK, p.selKey = identity, true, k
			return
		}
	}
	if p.selected.path == k.path {
		for i, row := range rows {
			if problemIdentityOf(row) == p.selected {
				p.selKey = problemKey{path: k.path, item: i}
				p.choice.Set(p.selKey)
				return
			}
		}
	}
	p.selected, p.selOK = problemIdentity{}, false
	p.choice.Set(problemKey{})
}

// activateProblemRow opens a diagnostic, or folds and unfolds its file.
// A keyboard activation naming another diagnostic than the chosen one
// is dropped: the row's index is only a place in its file, and an
// activation behind a refresh must not jump to a neighbor.
func (a *App) activateProblemRow(k problemKey) {
	if k.item < 0 {
		key := problemKey{path: k.path, item: -1}
		if a.problems.expanded.Has(key) {
			a.problems.expanded.Delete(key)
		} else {
			a.problems.expanded.Add(key)
		}
		return
	}
	rows := a.problemGroups.items[k.path]
	if k.item >= len(rows) {
		return
	}
	if a.problems.selOK && problemIdentityOf(rows[k.item]) != a.problems.selected {
		return
	}
	a.openProblem(rows[k.item])
}

func (a *App) problemRow(k problemKey, choose func()) {
	if k.item < 0 {
		a.problemFileRow(k.path)
		return
	}
	rows := a.problemGroups.items[k.path]
	if k.item >= len(rows) {
		return
	}
	a.problemDiagnosticRow(rows[k.item], k, choose)
}

// problemFileRow is a file's row: its icon, name and folder, with the
// count of its diagnostics at the end, as Xcode's group rows; a click
// folds it, as a folder's row in the project navigator.
func (a *App) problemFileRow(path string) {
	rel := a.workspacePath(path)
	name := filepath.Base(rel)
	dir := filepath.Dir(rel)
	row := ui.Row().Style(s.Grow(1), s.Height(a.sidebarRowHeight), s.Align(s.Center), s.Gap(6))
	row.Children(func() {
		ui.Dynamic(func() { fileIcon(name, a.sidebarIconSize()) })
		ui.Text(name).Style(s.FontSize(a.sidebarFontSize), s.FontWeight(500), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.NoShrink(true)).TruncateMiddle()
		if dir != "." {
			ui.Text(filepath.ToSlash(dir)).Style(s.FontSize(a.sidebarFontSize), s.TextColor(dimColor), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1)).TruncateMiddle()
		}
		ui.Box().Style(s.Grow(1))
		// Errors, warnings and lesser diagnostics count apart, each in its
		// severity's color, as the Problems panel's badges do in VSCode.
		bySeverity := map[editor.Severity]int{}
		for _, p := range a.problemGroups.items[path] {
			bySeverity[p.diagnostic.Severity]++
		}
		lesser := 0
		for _, severity := range []editor.Severity{editor.SeverityInfo, editor.SeverityHint} {
			lesser += bySeverity[severity]
			delete(bySeverity, severity)
		}
		bySeverity[editor.SeverityInfo] = lesser
		for i, severity := range []editor.Severity{editor.SeverityError, editor.SeverityWarning, editor.SeverityInfo} {
			if n := bySeverity[severity]; n > 0 {
				if i > 0 {
					ui.Box().Style(s.Width(2), s.NoShrink(true))
				}
				ui.Row().Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					symbolIcon(problemSeverityGlyph(severity), 10, a.problemSeverityColor(severity))
					ui.Text(fmt.Sprint(n)).Style(s.FontSize(a.sidebarFontSize), s.FontFeatures("tnum"), s.TextColor(mutedColor), s.SingleLine(true), s.NoShrink(true))
				})
			}
		}
	})
	label := name
	if dir != "." {
		label += " — " + filepath.ToSlash(dir)
	}
	row.Label(label).Tooltip(rel)
	row.OnClick(func() {
		a.activateProblemRow(problemKey{path: path, item: -1})
	})
}

// problemDiagnosticRow is a diagnostic's row: its severity's glyph and
// color, the message and its position. A click goes to the diagnostic.
func (a *App) problemDiagnosticRow(p problemLocation, key problemKey, choose func()) {
	severity := problemSeverityGlyph(p.diagnostic.Severity)
	color := a.problemSeverityColor(p.diagnostic.Severity)
	position := fmt.Sprintf("%d:%d", p.pos.Line+1, p.pos.Col+1)
	location := fmt.Sprintf("%s:%d:%d", a.workspacePath(p.path), p.pos.Line+1, p.pos.Col+1)
	label := problemSeverityLabel(p.diagnostic.Severity) + ": " + p.diagnostic.Message + " — " + location
	tip := label
	if p.diagnostic.Source != "" {
		tip += " · " + p.diagnostic.Source
	}
	row := ui.Row().Style(s.Grow(1), s.Height(a.sidebarRowHeight), s.Align(s.Center), s.Gap(6))
	row.Children(func() {
		ui.Dynamic(func() { symbolIcon(severity, a.sidebarIconSize(), color) })
		ui.Text(p.diagnostic.Message).Style(s.FontSize(a.sidebarFontSize), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
		ui.Text(position).Style(s.FontSize(a.sidebarFontSize), s.TextColor(mutedColor), s.SingleLine(true), s.NoShrink(true))
		if p.diagnostic.Source != "" {
			ui.Text(p.diagnostic.Source).Style(s.FontSize(a.sidebarFontSize), s.TextColor(dimColor), s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(s.Percent(25)), s.MinWidth(0))
		}
	})
	row.Label(label).Tooltip(tip)
	row.OnClick(func() {
		rows := a.problemGroups.items[key.path]
		if key.item < len(rows) {
			if !a.previewProblem(rows[key.item]) {
				a.openProblem(rows[key.item])
			}
			choose()
		}
	})
}
