package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/grammar"
	"see/internal/nav"
	"see/internal/staticnav"
	"see/internal/workspace"
	"see/locales"
)

func (a *App) ensureGrammarRegistry() *grammar.Registry {
	if a.grammarReg == nil {
		a.grammarReg = grammar.NewRegistry()
	}
	return a.grammarReg
}

func (a *App) reloadProjectGrammars() {
	if a.root == "" {
		return
	}
	dir := filepath.Join(a.root, ".see", "grammars")
	matches, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(matches) == 0 {
		return
	}
	reg := a.ensureGrammarRegistry()
	reg.LoadAsync(a.wsCtx, matches)
}

func snapshotLines(snap editor.Snapshot) []string {
	n := snap.LineCount()
	lines := make([]string, n)
	for i := 0; i < n; i++ {
		lines[i] = snap.Line(i)
	}
	return lines
}

func diffTabDiskPath(a *App, v *gitDiffTab) string {
	if v == nil || v.name == "" {
		return ""
	}
	if filepath.IsAbs(v.name) {
		return filepath.Clean(v.name)
	}
	root := v.root
	if root == "" {
		root = a.git.root
	}
	if root == "" {
		root = a.root
	}
	if root == "" {
		return filepath.Clean(v.name)
	}
	return filepath.Join(root, filepath.FromSlash(v.name))
}

// activeNavContext returns the active navigation target context for either a
// normal source editor or an active diff view (`REQ-NAV-080`).
func (a *App) activeNavContext() (g *group, d *doc, path string, buf *editor.Buffer, pos editor.Pos, ok bool) {
	g = a.focus
	if g == nil {
		return nil, nil, "", nil, editor.Pos{}, false
	}
	if st := a.activeEditor(); st != nil {
		p := a.activePath()
		docRef := a.docs[p]
		if docRef == nil || docRef.buf == nil {
			return nil, nil, "", nil, editor.Pos{}, false
		}
		return g, docRef, docRef.path, docRef.buf, st.CursorPos(), true
	}
	if isDiffTab(g.active) {
		v := g.diffs[g.active]
		if v == nil || v.state == nil {
			return nil, nil, "", nil, editor.Pos{}, false
		}
		b := v.state.New
		if v.state.ActiveSide() == editor.DiffOld && v.state.Old != nil {
			b = v.state.Old
		}
		if b == nil {
			return nil, nil, "", nil, editor.Pos{}, false
		}
		p := diffTabDiskPath(a, v)
		return g, a.docs[p], p, b, v.state.CursorPos(), true
	}
	return nil, nil, "", nil, editor.Pos{}, false
}

func (a *App) staticNavStillValid(path string, version uint64, pos editor.Pos) bool {
	_, _, curPath, curBuf, curPos, ok := a.activeNavContext()
	if !ok || curBuf == nil {
		return false
	}
	if canonicalDiskPath(curPath) != canonicalDiskPath(path) {
		return false
	}
	return curBuf.Version() == version && curPos == pos
}

func (a *App) dirtyNavOverlay() map[string]string {
	const maxDirtyOverlayBytes = 4 << 20
	out := make(map[string]string)
	for p, d := range a.docs {
		if d == nil || d.buf == nil || !d.buf.Modified() || p == "" {
			continue
		}
		snap := d.buf.Snapshot()
		if snap.Len() > maxDirtyOverlayBytes {
			continue
		}
		out[p] = strings.Join(snapshotLines(snap), "\n")
	}
	return out
}

func isStaticDeclaration(path string, snap editor.Snapshot, pos editor.Pos) bool {
	lang := staticnav.DetectLanguage(path)
	if lang == "" {
		return false
	}
	lines := snapshotLines(snap)
	if pos.Line < 0 || pos.Line >= len(lines) {
		return false
	}
	toks := staticnav.ScanTokens(lang, lines)
	id, ok := staticnav.IdentAt(lang, lines[pos.Line], pos.Col, toks[pos.Line])
	if !ok {
		return false
	}
	isDecl, _ := staticnav.IsDeclarationAt(lang, lines, toks, pos.Line, id.Start, id.Name)
	return isDecl
}

func staticNavTargets(res staticnav.Result) []target {
	if len(res.Locations) == 0 {
		return nil
	}
	var cache workspace.DiskSpellingCache
	targets := make([]target, 0, len(res.Locations))
	for _, loc := range res.Locations {
		targets = append(targets, target{
			name: res.Symbol,
			path: cache.Resolve(loc.Path),
			pos:  loc.Pos,
			end:  loc.End,
		})
	}
	return targets
}

func (a *App) startStaticNavigation(g *group, from nav.Entry, path string, snap editor.Snapshot, pos editor.Pos, goal staticnav.QueryKind, navKind string, existingSeq uint64, existingGen int, fallbackErr error) {
	if !staticnav.SupportsLanguage(path) {
		return
	}
	a.observeFocusedGroup(g)
	origCaret := pos
	if _, _, _, _, curPos, ok := a.activeNavContext(); ok {
		origCaret = curPos
	}
	if a.navTimer != nil {
		a.navTimer.Stop()
		a.navTimer = nil
	}
	if a.navCancel != nil {
		a.navCancel()
		a.navCancel = nil
	}
	a.navSeq++
	seq, gen := a.navSeq, a.gen
	_ = existingSeq
	_ = existingGen
	version := snap.Version()
	lines := snapshotLines(snap)
	dirty := a.dirtyNavOverlay()
	roots := existingWorkspaceRoots(a.workspaceFolderPaths())
	rootExcludes := make(map[string]workspaceExcludeRules, len(roots))
	for _, r := range roots {
		rootExcludes[r] = mergedSearchExcludes(a.settingsForRoot(r))
	}
	skipFn := func(root, slashRel string, _ bool) bool {
		return excludedByRules(rootExcludes[root], root, slashRel)
	}
	ctx, cancel := context.WithTimeout(a.wsCtx, 15*time.Second)
	a.navCancel = cancel
	a.navTimer = time.AfterFunc(300*time.Millisecond, func() {
		a.post.Post(func() {
			if a.gen == gen && a.navSeq == seq && a.navCancel != nil {
				a.finding = true
				a.findingLabel = "Resolving statically…"
			}
		})
	})

	a.safeGo("app/static_nav/startStaticNavigation", func() {
		defer cancel()
		res, err := staticnav.Find(ctx, staticnav.Request{
			Kind:                goal,
			Root:                a.root,
			Roots:               roots,
			Path:                path,
			Lines:               lines,
			Line:                pos.Line,
			Col:                 pos.Col,
			DirtyFiles:          dirty,
			IncludeDependencies: true,
			Skip:                skipFn,
		})
		targets := staticNavTargets(res)
		a.post.Post(func() {
			if a.navTimer != nil {
				a.navTimer.Stop()
				a.navTimer = nil
			}
			if a.gen != gen || a.navSeq != seq || errors.Is(err, context.Canceled) {
				return
			}
			a.finding = false
			a.findingLabel = ""
			a.navCancel = nil
			if !a.staticNavStillValid(path, version, origCaret) {
				return // Stale result discarded after cursor move/edit/tab switch
			}
			// Do not flip to usages in peek mode, and treat a solitary self-hit on
			// the current declaration line as no external target.
			onlySelf := len(targets) == 1 && canonicalDiskPath(targets[0].path) == canonicalDiskPath(path) && targets[0].pos.Line == pos.Line
			if onlySelf && (res.FlippedToUsages || navKind == "peek" || navKind == "definition") {
				targets = nil
			}
			if len(targets) == 0 {
				if fallbackErr != nil {
					a.locationFound(g, from, nil, "", 0, fallbackErr, navKind)
					return
				}
				if res.FlippedToUsages && navKind == "definition" {
					a.note(locales.MsgNoReferencesFound())
					return
				}
				a.locationFound(g, from, nil, "utf-8", 0, err, navKind)
				return
			}
			if res.FlippedToUsages && navKind == "definition" {
				ch := &defChoices{g: g, from: from, enc: "utf-8", locs: targets, title: "references"}
				a.setChoices(ch)
				a.setGitPeek(nil)
				a.loadRelatedPreviews(ch)
				return
			}
			if navKind == "references" {
				ch := &defChoices{g: g, from: from, enc: "utf-8", locs: targets, title: "references"}
				a.setChoices(ch)
				a.setGitPeek(nil)
				a.loadRelatedPreviews(ch)
				return
			}
			a.locationFound(g, from, targets, "utf-8", 0, err, navKind)
		})
	})
}

func (a *App) staticFallbackPinnedReferences(g *group, from nav.Entry, path string, snap editor.Snapshot, pos editor.Pos, version uint64) {
	if !staticnav.SupportsLanguage(path) {
		return
	}
	rl := &a.references
	rl.loading, rl.err, rl.noServer = true, nil, false
	rl.refreshView()
	if a.navTimer != nil {
		a.navTimer.Stop()
		a.navTimer = nil
	}
	a.cancelNav()
	seq, gen := a.navSeq, a.gen
	lines := snapshotLines(snap)
	dirty := a.dirtyNavOverlay()
	roots := existingWorkspaceRoots(a.workspaceFolderPaths())
	rootExcludes := make(map[string]workspaceExcludeRules, len(roots))
	for _, r := range roots {
		rootExcludes[r] = mergedSearchExcludes(a.settingsForRoot(r))
	}
	ctx, cancel := context.WithTimeout(a.wsCtx, 15*time.Second)
	a.navCancel = cancel
	a.navTimer = time.AfterFunc(300*time.Millisecond, func() {
		a.post.Post(func() {
			if a.gen == gen && a.navSeq == seq && a.navCancel != nil {
				a.finding = true
				a.findingLabel = "Finding references…"
			}
		})
	})

	a.safeGo("app/static_nav/staticFallbackPinnedReferences", func() {
		defer cancel()
		res, err := staticnav.Find(ctx, staticnav.Request{
			Kind:       staticnav.QueryReferences,
			Root:       a.root,
			Roots:      roots,
			Path:       path,
			Lines:      lines,
			Line:       pos.Line,
			Col:        pos.Col,
			DirtyFiles: dirty,
			Skip: func(root, slashRel string, _ bool) bool {
				return excludedByRules(rootExcludes[root], root, slashRel)
			},
		})
		targets := staticNavTargets(res)
		a.post.Post(func() {
			defer a.references.refreshView()
			if a.navTimer != nil {
				a.navTimer.Stop()
				a.navTimer = nil
			}
			if a.gen != gen || a.navSeq != seq {
				return
			}
			a.finding = false
			a.findingLabel = ""
			a.navCancel = nil
			rl.loading = false
			if !a.staticNavStillValid(path, version, pos) {
				return
			}
			if err != nil {
				rl.err = err
				return
			}
			if len(targets) == 0 {
				a.referencesEmpty = true
				return
			}
			ch := &defChoices{g: g, from: from, enc: "utf-8", locs: targets, title: "references"}
			a.setGitPeek(nil)
			a.pushReferenceRun(&referenceRun{
				choices:   ch,
				from:      from,
				version:   version,
				symbol:    rl.symbol,
				collapsed: make(map[string]bool),
			})
			a.loadRelatedPreviews(ch)
			a.selectRelated(ch, ch.selected)
		})
	})
}

// goToDiffLocation supports Go-to-Definition / Peek / Impl / TypeDef inside an
// active Git Diff view (`REQ-NAV-080`).
func (a *App) goToDiffLocation(kind string) bool {
	g, _, path, buf, pos, ok := a.activeNavContext()
	if !ok || g == nil || !isDiffTab(g.active) || buf == nil {
		return false
	}
	snap := buf.Snapshot()
	from := nav.Entry{Path: path, Line: pos.Line, ByteColumn: pos.Col}
	goal := staticnav.QueryDefinition
	if kind == "references" {
		goal = staticnav.QueryReferences
	}
	a.startStaticNavigation(g, from, path, snap, pos, goal, kind, 0, a.gen, nil)
	return true
}

func (a *App) grammarLanguageFor(name string) *editor.Language {
	if a == nil || a.grammarReg == nil {
		return nil
	}
	cg := a.grammarReg.MatchFile(name)
	if cg == nil {
		return nil
	}
	reg := a.grammarReg
	return &editor.Language{
		Name:        cg.Def.Name,
		Extensions:  slices.Clone(cg.Def.Extensions),
		LineComment: cg.Def.LineComment,
		Tokenizer: editor.TokenizerFunc(func(line string, state uint64, tokens []editor.Token) ([]editor.Token, uint64) {
			hl := reg.HighlightLineCached(cg, line)
			for _, sp := range hl.Spans {
				kind := editor.TokenText
				switch sp.Kind {
				case grammar.TokenKeyword:
					kind = editor.TokenKeyword
				case grammar.TokenType:
					kind = editor.TokenType
				case grammar.TokenString:
					kind = editor.TokenString
				case grammar.TokenComment:
					kind = editor.TokenComment
				case grammar.TokenNumber:
					kind = editor.TokenNumber
				case grammar.TokenFunc:
					kind = editor.TokenFunction
				}
				if sp.End > 0 && (len(tokens) == 0 || sp.End > tokens[len(tokens)-1].End) {
					tokens = append(tokens, editor.Token{End: sp.End, Kind: kind})
				}
			}
			return tokens, state
		}),
	}
}
