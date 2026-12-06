package app

import (
	"cmp"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/i18n"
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
	tree     ui.OutlineState[problemKey]
	row      int
	seen     map[string]bool
	disk     map[string]*diskProblems
	started  bool
	starting int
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
		if !currentProblemBuffer(d) || !a.withinWorkspace(path) {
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

func currentProblemBuffer(d *doc) bool {
	return d != nil && d.buf != nil && !d.gone && d.diagnostics != nil && d.diagnosticVersion == d.buf.Version()
}

func (a *App) currentDiskProblems(path string, report *diskProblems) bool {
	if a.diagnosticsServerFor(path) != report.server || report.server.Current() != report.client {
		return false
	}
	d := a.docs[path]
	return d == nil || (!d.gone && !currentProblemBuffer(d) && (d.buf == nil || !d.buf.Modified()))
}

func (a *App) openProblem(p problemLocation) {
	d := a.docs[p.path]
	if p.disk != nil {
		if a.problems.disk[p.path] != p.disk || !a.currentDiskProblems(p.path, p.disk) {
			return
		}
	} else if !currentProblemBuffer(d) || d.diagnosticVersion != p.version || !slices.Contains(d.diagnostics, p.diagnostic) {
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

func (a *App) showProblems() {
	a.sidebarOff, a.navigator = false, navProblems
	a.startProjectDiagnostics()
}

func (a *App) startProjectDiagnostics() {
	if a.root == "" || a.problems.started || !a.workspaceTrusted() {
		return
	}
	a.problems.started = true
	a.problems.starting++
	gen, ctx := a.gen, a.wsCtx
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
	go func() {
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
			if gen != a.gen {
				return
			}
			a.problems.starting--
			if scanErr != nil {
				a.logf("project diagnostics: %v", scanErr)
			}
			for _, path := range found {
				a.startProblemServer(path)
			}
		})
	}()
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
	ctx, gen := a.wsCtx, a.gen
	a.problems.starting++
	go func() {
		_, _ = m.Get(ctx)
		a.post.Post(func() {
			if gen == a.gen {
				a.problems.starting--
			}
		})
	}()
}

// problemSeverityColor is a diagnostic's color: the editor theme's, so the
// navigator, the underlines and the inline messages tell severities in the
// same colors.
func (a *App) problemSeverityColor(severity editor.Severity) ui.Color {
	t := a.edTheme
	if t == nil {
		return ui.Color{}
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

func (a *App) problemsNavigator(c *ui.Context) {
	ui.Column(c).FillWidth().Padding(navigatorContentTop, 10).Gap(6).Children(func() {
		ui.SearchField(c, &a.problems.query).Label(problemText("filterProblems")).Placeholder(problemText("filterProblems")).FillWidth()
		ui.Text(c, problemText("problemsProject")).FontSize(11).TextColor(colors(c).Muted).FillWidth()
	})
	a.problemGroups = problemGroupsByFile(a.problemLocations())
	if len(a.problemGroups.files) == 0 {
		if a.root != "" && !a.workspaceTrusted() {
			ui.Column(c).Padding(6, 10).Gap(6).Children(func() {
				ui.Text(c, a.trustProblemDetail()).TextColor(colors(c).Muted).FillWidth()
				ui.Button(c, a.trustButtonLabel()).OnClick(func() { a.trustAsk = true })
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
		ui.Text(c, problemText(text)).TextColor(colors(c).Muted).Padding(6, 10).FillWidth()
		return
	}
	// Files open as they first report problems; the arrows and clicks fold
	// them, and the choice stays over restarts of the diagnostics.
	if a.problems.seen == nil {
		a.problems.seen = map[string]bool{}
	}
	for _, file := range a.problemGroups.files {
		if !a.problems.seen[file] {
			a.problems.seen[file] = true
			a.problems.tree.Open.Add(problemKey{path: file, item: -1})
		}
	}
	roots := make([]problemKey, len(a.problemGroups.files))
	for i, file := range a.problemGroups.files {
		roots[i] = problemKey{path: file, item: -1}
	}
	a.problems.tree.Indent = treeRowStep
	a.problems.tree.Prefix = outlinePrefix(c, treeRowStep)
	tree := ui.Outline(c, &a.problems.tree, roots, a.problemChildren, func(k problemKey) { a.problemRow(c, k) }).
		Grow(1).FillWidth().Padding(0, sidebarInset).Label(problemText("problemsList"))
	if tree.Submitted() && a.problems.row >= 0 && a.problems.row < a.problems.tree.Rows() {
		a.activateProblemRow(a.problems.tree.Item(a.problems.row))
	}
}

// activateProblemRow opens a diagnostic, or folds and unfolds its file.
func (a *App) activateProblemRow(k problemKey) {
	if k.item < 0 {
		key := problemKey{path: k.path, item: -1}
		if a.problems.tree.Open.Has(key) {
			a.problems.tree.Open.Remove(key)
		} else {
			a.problems.tree.Open.Add(key)
		}
		return
	}
	rows := a.problemGroups.items[k.path]
	if k.item >= len(rows) {
		return
	}
	a.openProblem(rows[k.item])
}

// chooseProblem selects the row showing key, as a click's list does.
func (a *App) chooseProblem(k problemKey) {
	for i := 0; i < a.problems.tree.Rows(); i++ {
		if a.problems.tree.Item(i) == k {
			a.problems.row = i
			break
		}
	}
}

func (a *App) problemRow(c *ui.Context, k problemKey) {
	if k.item < 0 {
		a.problemFileRow(c, k.path)
		return
	}
	rows := a.problemGroups.items[k.path]
	if k.item >= len(rows) {
		return
	}
	a.problemDiagnosticRow(c, rows[k.item], k)
}

// problemFileRow is a file's row: its icon, name and folder, with the
// count of its diagnostics at the end, as Xcode's group rows; a click
// folds it, as a folder's row in the project navigator.
func (a *App) problemFileRow(c *ui.Context, path string) {
	rel := a.workspacePath(path)
	name := filepath.Base(rel)
	dir := filepath.Dir(rel)
	row := ui.Row(c).Grow(1).Height(workspaceTreeRowHeight).AlignItems(ui.Center).Gap(6)
	row.Children(func() {
		fileIcon(c, name, 15)
		ui.Text(c, name).FontSize(12).FontWeight(500).SingleLine().Ellipsis("…").TruncateMiddle().MinWidth(0).Shrink(0)
		if dir != "." {
			ui.Text(c, filepath.ToSlash(dir)).FontSize(11).TextColor(colors(c).Dim).SingleLine().Ellipsis("…").TruncateMiddle().MinWidth(0).Shrink(1)
		}
		ui.Box(c).Grow(1)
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
					ui.Box(c).Width(2).Shrink(0)
				}
				ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
					symbolIcon(c, problemSeverityGlyph(severity), 10, a.problemSeverityColor(severity))
					ui.Text(c, fmt.Sprint(n)).FontSize(11).FontFeatures("tnum").TextColor(colors(c).Muted).SingleLine().Shrink(0)
				})
			}
		}
	})
	label := name
	if dir != "." {
		label += " — " + filepath.ToSlash(dir)
	}
	row.Label(label).Tooltip(rel).OnClick(func() {
		a.chooseProblem(problemKey{path: path, item: -1})
		a.activateProblemRow(problemKey{path: path, item: -1})
	})
}

// problemDiagnosticRow is a diagnostic's row: its severity's glyph and
// color, the message over the position and source in smaller, quieter
// text. A click goes to the diagnostic.
func (a *App) problemDiagnosticRow(c *ui.Context, p problemLocation, key problemKey) {
	severity := problemSeverityGlyph(p.diagnostic.Severity)
	color := a.problemSeverityColor(p.diagnostic.Severity)
	position := fmt.Sprintf("%d:%d", p.pos.Line+1, p.pos.Col+1)
	location := fmt.Sprintf("%s:%d:%d", a.workspacePath(p.path), p.pos.Line+1, p.pos.Col+1)
	label := problemSeverityLabel(p.diagnostic.Severity) + ": " + p.diagnostic.Message + " — " + location
	row := ui.Row(c).Grow(1).AlignItems(ui.Start).Gap(6).Padding(4, 0)
	row.Children(func() {
		ui.Row(c).Height(15).AlignItems(ui.Center).Shrink(0).Children(func() {
			symbolIcon(c, severity, 12, color)
		})
		ui.Column(c).FillWidth().MinWidth(0).Gap(1).Children(func() {
			ui.Text(c, p.diagnostic.Message).FontSize(12).FillWidth().Ellipsis("…").MinWidth(0)
			ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, position).FontSize(11).TextColor(colors(c).Muted).SingleLine().Shrink(0)
				if p.diagnostic.Source != "" {
					ui.Text(c, p.diagnostic.Source).FontSize(11).TextColor(colors(c).Dim).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
				}
			})
		})
	})
	row.Label(label).Tooltip(label).OnClick(func() {
		a.chooseProblem(key)
		a.activateProblemRow(key)
	})
}
