package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/config"
	"see/internal/proc"
	"see/internal/search"
)

// ----- The find navigator: text in the workspace, with ripgrep -----

// findState is the find navigator's: its query and options, and the
// results streaming in from ripgrep.
type findState struct {
	opts                                               search.Options
	field                                              *ui.TextInputElement
	query, include, exclude, replaceText               *ui.Signal[string]
	caseSensitive, wholeWord, regexp, filters, replace *ui.Signal[bool]
	compactTree                                        *ui.Signal[bool]
	revision                                           *ui.Signal[int]
	focus                                              bool
	showFilters                                        bool
	showReplace                                        bool
	replacement                                        string
	replacing                                          bool
	confirm                                            bool
	replaceNote                                        string
	replaceErr                                         bool
	running                                            bool
	seq                                                int
	cancel                                             context.CancelFunc
	timer                                              *time.Timer
	ran                                                search.Options // what the results are of
	results                                            []search.File  // by path
	stats                                              search.Stats
	err                                                error
	walkFallbackNote                                   string
	rg                                                 string // ripgrep's path, found once per workspace
	rgErr                                              error
	expanded                                           *ui.Set[findKey]
	manualFolded                                       map[findKey]bool
	selected                                           *ui.Signal[findKey]
	list                                               *ui.TreeElement[findKey, findKey]
	modalNav                                           PanelModalNavigator
	collapseNew                                        bool // files a search in progress finds stay folded
	compactCache                                       *findCompactTree
}

// findKey is a row of the results: a directory, a file, or one of its matches.
type findKey struct {
	path  string
	match int // -2 for compact directory row, -1 for file row, >= 0 for match
	dir   bool
}

func (f *findState) init() {
	f.expanded = ui.NewSet[findKey]()
	f.manualFolded = make(map[findKey]bool)
	f.selected = ui.NewSignal(findKey{})
	f.query, f.include, f.exclude = ui.NewSignal(f.opts.Query), ui.NewSignal(f.opts.Include), ui.NewSignal(f.opts.Exclude)
	f.replaceText = ui.NewSignal(f.replacement)
	f.caseSensitive, f.wholeWord, f.regexp = ui.NewSignal(f.opts.CaseSensitive), ui.NewSignal(f.opts.WholeWord), ui.NewSignal(f.opts.Regexp)
	f.filters, f.replace = ui.NewSignal(f.showFilters), ui.NewSignal(f.showReplace)
	f.compactTree = ui.NewSignal(false)
	f.revision = ui.NewSignal(0)
}

func (f *findState) refreshView() {
	if f.revision != nil {
		f.revision.Set(f.revision.Peek() + 1)
	}
}

func (f *findState) syncInputs() {
	f.query.Set(f.opts.Query)
	f.include.Set(f.opts.Include)
	f.exclude.Set(f.opts.Exclude)
	f.caseSensitive.Set(f.opts.CaseSensitive)
	f.wholeWord.Set(f.opts.WholeWord)
	f.regexp.Set(f.opts.Regexp)
	f.filters.Set(f.showFilters)
	f.replace.Set(f.showReplace)
	f.replaceText.Set(f.replacement)
}

func (f *findState) focusField() {
	if f.field != nil && f.field.Valid() {
		f.focus = false
		f.field.Focus()
		f.field.SetTextSelection(0, len(f.opts.Query))
	}
}

func (f *findState) reset() {
	if f.cancel != nil {
		f.cancel()
	}
	if f.timer != nil {
		f.timer.Stop()
	}
	opts, field := f.opts, f.field
	query, include, exclude, replaceText := f.query, f.include, f.exclude, f.replaceText
	caseSensitive, wholeWord, regexp, filters, replace := f.caseSensitive, f.wholeWord, f.regexp, f.filters, f.replace
	revision, expanded, selected, compactTree := f.revision, f.expanded, f.selected, f.compactTree
	*f = findState{
		opts: opts, field: field, query: query, include: include, exclude: exclude, replaceText: replaceText,
		caseSensitive: caseSensitive, wholeWord: wholeWord, regexp: regexp, filters: filters, replace: replace,
		compactTree: compactTree, revision: revision, expanded: expanded, manualFolded: make(map[findKey]bool), selected: selected,
	}
	f.expanded.Clear()
	f.selected.Set(findKey{})
	f.syncInputs()
	f.refreshView()
}

func (f *findState) currentQuery() config.SavedFindQuery {
	opts := f.opts
	repl := ""
	if f.showReplace {
		repl = f.replacement
	}
	return config.SavedFindQuery{
		Query: opts.Query, CaseSensitive: opts.CaseSensitive, WholeWord: opts.WholeWord,
		Regexp: opts.Regexp, Include: opts.Include, Exclude: opts.Exclude,
		Replacement: repl,
	}
}

func (a *App) setSavedFindQuery(query config.SavedFindQuery, save bool) {
	if a.workspaceID == "" || strings.TrimSpace(query.Query) == "" {
		return
	}
	byWorkspace := a.cfg.SavedFindQueries
	queries := byWorkspace[a.workspaceID]
	i := slices.Index(queries, query)
	if save == (i >= 0) {
		return
	}
	if save {
		if byWorkspace == nil {
			byWorkspace = make(map[string][]config.SavedFindQuery)
			a.cfg.SavedFindQueries = byWorkspace
		}
		byWorkspace[a.workspaceID] = slices.Insert(queries, 0, query)
	} else if len(queries) == 1 {
		delete(byWorkspace, a.workspaceID)
	} else {
		byWorkspace[a.workspaceID] = slices.Delete(queries, i, i+1)
	}
	a.saveConfigSoon()
}

func (a *App) rerunSavedFindQuery(query config.SavedFindQuery) {
	f := &a.find
	if f.replacing {
		return
	}
	f.opts = search.Options{
		Query: query.Query, CaseSensitive: query.CaseSensitive, WholeWord: query.WholeWord,
		Regexp: query.Regexp, Include: query.Include, Exclude: query.Exclude,
		MaxMatches: f.opts.MaxMatches,
	}
	f.showFilters = query.Include != "" || query.Exclude != ""
	f.showReplace = query.Replacement != ""
	f.replacement, f.replaceNote, f.replaceErr = query.Replacement, "", false
	f.syncInputs()
	a.runFind()
}

// openFindNavigator shows the Find navigator, as Cmd+Shift+F. The text
// the editor has selected, or the word the caret is on when nothing is
// selected, seeds the query — but only as the panel is revealed, or
// when a selection is there to seed from: the query of a panel already
// open is the user's, and revealing it does not retype it, as VS Code
// seeds only on reveal.
func (a *App) openFindNavigator() {
	reveal := a.sidebarOff.Get() || a.navigator.Get() != navFind
	a.sidebarOff.Set(false)
	a.navigator.Set(navFind)
	a.find.focus = true
	seed := ""
	if reveal || a.hasSelection() {
		seed = a.findQuerySeed()
	}
	if seed != "" && seed != a.find.opts.Query {
		a.find.opts.Query = seed
		a.find.query.Set(seed)
		a.findSoon()
	}
	a.find.focusField()
}

// hasSelection reports whether the active editor has text selected.
func (a *App) hasSelection() bool {
	st := a.activeEditor()
	return st != nil && !st.Selection().Empty()
}

// findQuerySeed is the text a workspace search starts from: the first
// line of the editor's selection, or the word at the caret when nothing
// is selected; "" when neither exists. A selection of whitespace seeds
// nothing — and keeps the caret's word out of it, as VS Code's seeding
// of an empty selection does.
func (a *App) findQuerySeed() string {
	st := a.activeEditor()
	if st == nil {
		return ""
	}
	if sel := st.Selection(); !sel.Empty() {
		text := st.SelectedText()
		first, _, _ := strings.Cut(text, "\n")
		return strings.TrimSpace(first)
	}
	pos := st.CursorPos()
	if pos.Line < 0 || pos.Line >= st.Buffer.LineCount() {
		return ""
	}
	line := st.Buffer.Line(pos.Line)
	start, end := wordAt(line, pos.Col)
	return line[start:end]
}

// findSoon searches once typing stops for a moment.
func (a *App) findSoon() {
	a.find.confirm = false
	a.find.refreshView()
	if a.find.timer != nil {
		a.find.timer.Stop()
	}
	a.find.timer = time.AfterFunc(250*time.Millisecond, func() { a.post.Post(a.runFind) })
}

// runFind searches the workspace for the query, dropping the search on
// its way; results come in batches as ripgrep finds them.
func (a *App) runFind() {
	f := &a.find
	defer f.refreshView()
	if f.timer != nil {
		f.timer.Stop()
		f.timer = nil
	}
	f.confirm = false
	if f.replacing {
		return
	}
	if f.cancel != nil {
		f.cancel()
		f.cancel = nil
	}
	sameQuery := f.ran == f.opts && len(f.results) > 0
	f.seq++
	f.results, f.stats, f.err, f.walkFallbackNote = nil, search.Stats{}, nil, ""
	f.compactCache = nil

	if !sameQuery {
		f.expanded.Clear()
		f.manualFolded = make(map[findKey]bool)
		f.collapseNew = false
	} else if f.manualFolded == nil {
		f.manualFolded = make(map[findKey]bool)
	}
	f.selected.Set(findKey{})
	f.ran = f.opts
	if strings.TrimSpace(f.opts.Query) == "" || a.root == "" {
		f.running = false
		return
	}
	if f.rg == "" && f.rgErr == nil {
		f.rg, f.rgErr = findRipgrep(a.root)
	}
	forceWalk := false
	fallbackNote := ""
	if f.rgErr != nil {
		switch {
		case errors.Is(f.rgErr, search.ErrNoRipgrep):
			forceWalk = true
			fallbackNote = "Built-in search active (ripgrep not found)"
		case errors.Is(f.rgErr, proc.ErrUntrustedExecutable):
			forceWalk = true
			fallbackNote = "Built-in safe search active (workspace ripgrep ignored)"
		default:
			f.err = f.rgErr
			f.running = false
			return
		}
	}
	if opts := f.opts; opts.Regexp && (search.NeedsBacktrackingEngine(opts.Query) || search.IsMultilineQuery(opts.Query, true)) {
		forceWalk = true
	}
	seq, gen, opts, rg := f.seq, a.gen, f.opts, f.rg
	if forceWalk {
		rg = ""
	}
	roots := existingWorkspaceRoots(a.workspaceFolderPaths())
	type findRootConfig struct {
		root            string
		excludePatterns workspaceExcludeRules
		excludeArgs     []string
		ignoreFiles     search.IgnoreFileOptions
	}
	rootConfigs := make([]findRootConfig, 0, len(roots))
	rootConfigMap := make(map[string]findRootConfig, len(roots))
	for _, root := range roots {
		settings := a.settingsForRoot(root)
		ep := mergedSearchExcludes(settings)
		rc := findRootConfig{
			root:            root,
			excludePatterns: ep,
			excludeArgs:     ripgrepExcludeGlobsForRules(ep),
			ignoreFiles:     ignoreFileOptions(settings),
		}
		rootConfigs = append(rootConfigs, rc)
		rootConfigMap[root] = rc
	}
	type dirtySnapshot struct {
		path, canon, rel, root string
		snap                   editor.Snapshot
		excludes               workspaceExcludeRules
		ignoreFiles            search.IgnoreFileOptions
	}
	var dirtyDocs []dirtySnapshot
	dirtyPaths := make(map[string]bool)
	hiddenNames := ""
	if a.cfg != nil {
		hiddenNames = a.cfg.HiddenNames
	}
	for docPath, d := range a.docs {
		if d == nil || d.buf == nil || !d.buf.Modified() || docPath == "" {
			continue
		}
		canon := canonicalDiskPath(docPath)
		root := a.workspaceRootForPath(docPath)
		rel := ""
		if root != "" {
			if r, err := filepath.Rel(root, docPath); err == nil {
				rel = filepath.ToSlash(r)
			}
		}
		rc := rootConfigMap[root]
		dirtyPaths[canon] = true
		dirtyDocs = append(dirtyDocs, dirtySnapshot{
			path:        docPath,
			canon:       canon,
			rel:         rel,
			root:        root,
			snap:        d.buf.Snapshot(),
			excludes:    rc.excludePatterns,
			ignoreFiles: rc.ignoreFiles,
		})
	}
	ctx, cancel := context.WithCancel(a.wsCtx)
	f.cancel = cancel
	f.running = true
	a.safeGo("app/find/runFind", func() {
		defer cancel()
		var mu sync.Mutex
		var batch []search.File
		last := time.Now()
		flush := func() {
			mu.Lock()
			b := batch
			batch = nil
			mu.Unlock()
			if len(b) == 0 {
				return
			}
			a.post.Post(func() {
				a.addFindResultsForSearch(gen, seq, b)
			})
		}
		limit := opts.MaxMatches
		if limit <= 0 {
			limit = 20000
		}
		var total search.Stats
		var searchErr error
		if len(dirtyDocs) > 0 {
			if m, err := search.CompileMatcher(opts); err == nil {
				for _, ds := range dirtyDocs {
					if ctx.Err() != nil || total.Matches >= limit {
						break
					}
					if ds.rel != "" {
						if excludedByRules(ds.excludes, ds.root, ds.rel) ||
							search.MatchFilter(ds.rel, opts.Include, opts.Exclude) ||
							matchHiddenPart(ds.rel, hiddenNames) ||
							(!ds.ignoreFiles.All && nestedGitIgnored(ds.root, ds.rel, false)) {
							continue
						}
					}
					ms, hitCap := searchDirtySnapshot(m, ds.snap, limit-total.Matches)
					if hitCap {
						total.BacktrackCappedFiles++
					}
					if len(ms) > 0 {
						mu.Lock()
						batch = append(batch, search.File{Path: ds.path, Matches: ms, FromUnsaved: true})
						mu.Unlock()
						total.Files++
						total.Matches += len(ms)
						if total.Matches >= limit {
							total.Truncated = true
						}
					}
				}
			}
		}
		for _, rc := range rootConfigs {
			if total.Truncated || ctx.Err() != nil {
				break
			}
			rootOpts := opts
			rootOpts.NoIgnoreFiles = rc.ignoreFiles
			rootOpts.MaxMatches = limit - total.Matches
			if rootOpts.MaxMatches <= 0 {
				break
			}
			extra := append(slices.Clone(rc.excludeArgs), nestedWorkspaceRootGlobs(rc.root, roots)...)
			run := func(emit func(search.File)) (search.Stats, error) {
				return search.Run(ctx, rg, rc.root, rootOpts, extra, emit)
			}
			if rg == "" {
				run = func(emit func(search.File)) (search.Stats, error) {
					return search.RunWalk(ctx, rc.root, rootOpts, extra, emit)
				}
			}
			st, err := run(func(file search.File) {
				if dirtyPaths[canonicalDiskPath(file.Path)] {
					return
				}
				if rel, relErr := filepath.Rel(rc.root, file.Path); relErr == nil && excludedByRules(rc.excludePatterns, rc.root, filepath.ToSlash(rel)) {
					return
				}
				mu.Lock()
				batch = append(batch, file)
				mu.Unlock()
				if time.Since(last) > 80*time.Millisecond {
					last = time.Now()
					flush()
				}
			})
			total.Files += st.Files
			total.Matches += st.Matches
			total.Truncated = total.Truncated || st.Truncated
			total.BacktrackCappedFiles += st.BacktrackCappedFiles
			total.WalkErrors += st.WalkErrors
			if err != nil {
				searchErr = errors.Join(searchErr, err)
				if errors.Is(err, context.Canceled) {
					break
				}
			}
			if total.Truncated {
				break
			}
		}
		flush()
		a.post.Post(func() {
			if !a.findResultCurrent(gen, seq) {
				return
			}
			defer a.find.refreshView()
			a.find.running, a.find.cancel = false, nil
			a.find.stats.Files = len(a.find.results)
			a.find.stats.Matches = 0
			for _, file := range a.find.results {
				a.find.stats.Matches += len(file.Matches)
			}
			a.find.stats.Truncated = total.Truncated
			a.find.stats.BacktrackCappedFiles = total.BacktrackCappedFiles
			a.find.stats.WalkErrors = total.WalkErrors
			a.find.walkFallbackNote = fallbackNote
			if searchErr != nil && !errors.Is(searchErr, context.Canceled) {
				a.find.err = searchErr
			}
		})
	})
}

func matchHiddenPart(slashRel, hiddenNames string) bool {
	if hiddenNames == "" || slashRel == "" {
		return false
	}
	for _, part := range strings.Split(slashRel, "/") {
		for _, name := range strings.Split(hiddenNames, ",") {
			if name = strings.TrimSpace(name); name != "" && part == name {
				return true
			}
		}
	}
	return false
}

func searchDirtySnapshot(matcher *search.Matcher, snap editor.Snapshot, limit int) ([]search.Match, bool) {
	if limit <= 0 {
		return nil, false
	}
	if matcher.Multiline() {
		const maxMultilineDirtyBytes = 4 << 20
		if snap.Len() > maxMultilineDirtyBytes {
			return nil, false
		}
		var sb strings.Builder
		sb.Grow(snap.Len())
		snap.Chunks(0, snap.Len(), func(chunk string) bool {
			sb.WriteString(chunk)
			return true
		})
		return matcher.SearchText(sb.String(), limit)
	}
	lineCount := snap.LineCount()
	var out []search.Match
	capped := false
	for i := 0; i < lineCount; i++ {
		if len(out) >= limit {
			break
		}
		found, hitCap := matcher.SearchLine(i, snap.Line(i), limit-len(out))
		out = append(out, found...)
		if hitCap {
			capped = true
		}
	}
	return out, capped
}

func (a *App) findResultCurrent(gen int, seq int) bool {
	return a.gen == gen && a.find.seq == seq
}

func (a *App) addFindResultsForSearch(gen int, seq int, files []search.File) {
	if a.findResultCurrent(gen, seq) {
		a.addFindResults(files)
	}
}

type findMatchDelta struct {
	path  string
	delta int
}

// addFindResults puts files of results in path order, open. Overlapping
// workspace roots can find the same file twice; its matches merge into one
// file identity instead of becoming two replace targets.
func (a *App) addFindResults(files []search.File) {
	f := &a.find
	defer f.refreshView()
	if f.manualFolded == nil {
		f.manualFolded = make(map[findKey]bool)
	}
	if len(files) == 0 {
		return
	}
	incoming := slices.Clone(files)
	slices.SortFunc(incoming, func(x, y search.File) int { return strings.Compare(x.Path, y.Path) })
	n := 0
	for _, file := range incoming {
		if n > 0 && incoming[n-1].Path == file.Path {
			incoming[n-1].Matches = mergeFindMatches(incoming[n-1].Matches, file.Matches)
			incoming[n-1].FromUnsaved = incoming[n-1].FromUnsaved || file.FromUnsaved
			continue
		}
		incoming[n] = file
		n++
	}
	incoming = incoming[:n]

	var added []search.File
	var updated []findMatchDelta
	lo := 0
	for _, file := range incoming {
		rel, found := slices.BinarySearchFunc(f.results[lo:], file.Path, func(r search.File, p string) int { return strings.Compare(r.Path, p) })
		i := lo + rel
		if found {
			before := len(f.results[i].Matches)
			f.results[i].Matches = mergeFindMatches(f.results[i].Matches, file.Matches)
			f.results[i].FromUnsaved = f.results[i].FromUnsaved || file.FromUnsaved
			if delta := len(f.results[i].Matches) - before; delta != 0 {
				f.stats.Matches += delta
				updated = append(updated, findMatchDelta{path: file.Path, delta: delta})
			}
			lo = i + 1
			continue
		}
		lo = i
		added = append(added, file)
		fileKey := findKey{path: file.Path, match: -1}
		if !f.collapseNew && !f.manualFolded[fileKey] {
			f.expanded.Add(fileKey)
		}
		f.stats.Files++
		f.stats.Matches += len(file.Matches)
	}
	if len(added) > 0 {
		oldLen := len(f.results)
		f.results = slices.Grow(f.results, len(added))[:oldLen+len(added)]
		for i, j, k := oldLen-1, len(added)-1, len(f.results)-1; j >= 0; k-- {
			if i >= 0 && f.results[i].Path > added[j].Path {
				f.results[k] = f.results[i]
				i--
			} else {
				f.results[k] = added[j]
				j--
			}
		}
	}
	if f.compactTree == nil || !f.compactTree.Peek() {
		f.compactCache = nil
		return
	}
	if f.compactCache != nil {
		newDirs := f.compactCache.applyBatch(a, added, updated)
		if !f.collapseNew {
			for _, k := range newDirs {
				if !f.manualFolded[k] {
					f.expanded.Add(k)
				}
			}
		}
		return
	}
	if !f.collapseNew {
		a.expandCompactFindDirs()
	} else {
		a.ensureCompactFindTree()
	}
}

func mergeFindMatches(base, extra []search.Match) []search.Match {
	type key struct{ line, col, end int }
	seen := make(map[key]bool, len(base)+len(extra))
	out := make([]search.Match, 0, len(base)+len(extra))
	for _, m := range slices.Concat(base, extra) {
		k := key{m.Line, m.Col, m.End}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b search.Match) int {
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		return a.Col - b.Col
	})
	return out
}

func (a *App) findFile(path string) *search.File {
	i, ok := slices.BinarySearchFunc(a.find.results, path, func(r search.File, p string) int { return strings.Compare(r.Path, p) })
	if !ok {
		return nil
	}
	return &a.find.results[i]
}

func (f *findState) toggleFindKey(key findKey) {
	if f.manualFolded == nil {
		f.manualFolded = make(map[findKey]bool)
	}
	if f.expanded.Has(key) {
		f.expanded.Delete(key)
		f.manualFolded[key] = true
	} else {
		f.expanded.Add(key)
		delete(f.manualFolded, key)
	}
}

// collapseAll folds every file and directory row, and any new items arriving while searching.
func (f *findState) collapseAll() {
	if f.manualFolded == nil {
		f.manualFolded = make(map[findKey]bool)
	}
	for _, r := range f.results {
		f.manualFolded[findKey{path: r.Path, match: -1}] = true
	}
	if f.compactCache != nil {
		for k := range f.compactCache.nodes {
			f.manualFolded[k] = true
		}
	}
	f.expanded.Clear()
	f.collapseNew = true
}

// expandAll shows every file's matches and compact directory, clearing manual folds.
func (f *findState) expandAll() {
	f.manualFolded = make(map[findKey]bool)
	for _, r := range f.results {
		f.expanded.Add(findKey{path: r.Path, match: -1})
	}
	if f.compactCache != nil {
		for k := range f.compactCache.nodes {
			f.expanded.Add(k)
		}
	}
	f.collapseNew = false
}

// findChildren lists a result row's children: a compact directory's children,
// or a file's matches.
func (a *App) findChildren(k findKey) []findKey {
	if k.dir {
		tree := a.ensureCompactFindTree()
		if node := tree.nodes[k]; node != nil {
			return node.childrenKeys()
		}
		return nil
	}
	if k.match >= 0 {
		return nil
	}
	file := a.findFile(k.path)
	if file == nil {
		return nil
	}
	out := make([]findKey, len(file.Matches))
	for i := range file.Matches {
		out[i] = findKey{path: k.path, match: i}
	}
	return out
}

func (a *App) findRoots() []findKey {
	f := &a.find
	if f.compactTree != nil && f.compactTree.Get() {
		return a.ensureCompactFindTree().roots
	}
	roots := make([]findKey, len(f.results))
	for i, r := range f.results {
		roots[i] = findKey{path: r.Path, match: -1}
	}
	return roots
}

// activateFindRow folds a file or directory row, or opens the match a match row names.
func (a *App) activateFindRow(k findKey) {
	if k.dir || k.match < 0 {
		a.find.toggleFindKey(k)
		return
	}
	a.openMatch(k)
}

// openMatch shows a match in the focused group, selected.
func (a *App) openMatch(k findKey) {
	file := a.findFile(k.path)
	if file == nil || k.match < 0 || k.match >= len(file.Matches) {
		return
	}
	m := file.Matches[k.match]
	a.cancelNav()
	pos := editor.Pos{Line: m.Line, Col: m.Col}
	a.recordSourceOpen(a.openIn(a.focus, k.path, goTo{pos: &pos, selLen: m.End - m.Col}))
}
