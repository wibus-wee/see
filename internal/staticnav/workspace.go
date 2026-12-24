package staticnav

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"

	"see/internal/encoding"
	"see/internal/lsp"
	"see/internal/safego"
	"see/internal/workspace"
)

// QueryKind selects Go-to-Definition vs Find-References/Usages.
type QueryKind uint8

const (
	QueryDefinition QueryKind = iota
	QueryReferences
)

// Request configures a zero-process read-only static code navigation lookup.
type Request struct {
	Kind                QueryKind
	Root                string
	Roots               []string
	Path                string
	Lines               []string
	Line                int
	Col                 int
	DirtyFiles          map[string]string // canonical or cleaned path -> unsaved UTF-8 content
	IncludeDependencies bool
	Skip                func(root, slashRel string, isDir bool) bool
}

// Location is a resolved static definition or reference site.
type Location struct {
	Path    string
	Pos     lsp.Position
	End     lsp.Position
	Preview string
	IsDecl  bool
	Score   int
}

// Result summarizes static code navigation output.
type Result struct {
	Symbol          string
	FlippedToUsages bool
	LocalScoped     bool
	UsedDependency  bool
	Locations       []Location
}

var dependencyDirs = map[string]bool{
	"node_modules": true,
	"vendor":       true,
	".venv":        true,
	"venv":         true,
	"target":       true,
}

// Find executes two-phase parallel static code navigation (coarse candidate scan
// + dirty-buffer overlay -> bounded lexical denoising, family & declaration
// classification, and receiver-type heuristic ranking) strictly in-process.
func Find(ctx context.Context, req Request) (Result, error) {
	if len(req.Lines) == 0 || req.Line < 0 || req.Line >= len(req.Lines) {
		return Result{}, nil
	}
	lang := DetectLanguage(req.Path)
	if lang == "" {
		return Result{}, nil
	}
	activeTokens := ScanTokens(lang, req.Lines)
	ident, ok := IdentAt(lang, req.Lines[req.Line], req.Col, activeTokens[req.Line])
	if !ok {
		return Result{}, nil
	}

	res := Result{Symbol: ident.Name}
	effKind := req.Kind

	// REQ-NAV-030: Definition-to-Usages flip when caret is on a declaration.
	if req.Kind == QueryDefinition {
		isDecl, _ := IsDeclarationAt(lang, req.Lines, activeTokens, req.Line, ident.Start, ident.Name)
		if isDecl {
			effKind = QueryReferences
			res.FlippedToUsages = true
		}
	}

	foldCase := specFor(lang).foldCase
	symbolRe := compileSymbolRegexp(ident.Bare, foldCase)

	// REQ-NAV-060: Local scope isolation (parameters/local variables stay within enclosing function).
	if scope, isLocal := EnclosingLocalScope(lang, req.Lines, activeTokens, req.Line, ident.Bare); isLocal {
		res.LocalScoped = true
		locs := searchLinesForSymbol(lang, req.Path, req.Lines, activeTokens, scope.StartLine, scope.EndLine, symbolRe, effKind, nil)
		if effKind == QueryDefinition {
			var decls []Location
			for _, l := range locs {
				if l.IsDecl {
					decls = append(decls, l)
				}
			}
			if len(decls) > 0 {
				locs = decls
			}
		}
		res.Locations = locs
		return res, nil
	}

	var receiverTypes []string
	if ident.Receiver != "" {
		scopeStart := 0
		if b, ok := findEnclosingFuncBounds(lang, req.Lines, activeTokens, req.Line); ok {
			scopeStart = b.StartLine
		}
		receiverTypes = InferReceiverTypes(req.Lines, activeTokens, scopeStart, req.Line, ident.Receiver)
	}

	// Build normalized dirty map
	dirtyNorm := make(map[string]string, len(req.DirtyFiles)+1)
	activeCanon := canonicalPath(req.Path)
	dirtyNorm[activeCanon] = strings.Join(req.Lines, "\n")
	for p, txt := range req.DirtyFiles {
		dirtyNorm[canonicalPath(p)] = txt
	}

	roots := req.Roots
	if len(roots) == 0 && req.Root != "" {
		roots = []string{req.Root}
	}

	// Phase 1 + 2: primary project files (skipping dependency directories)
	locs, err := twoPhaseWorkspaceSearch(ctx, req, roots, activeCanon, dirtyNorm, ident.Bare, foldCase, symbolRe, effKind, receiverTypes, false)
	if err != nil {
		return Result{}, err
	}

	// Fallback into read-only dependency directories if definition search found 0 hits
	if len(locs) == 0 && effKind == QueryDefinition && req.IncludeDependencies && ctx.Err() == nil {
		depLocs, depErr := twoPhaseWorkspaceSearch(ctx, req, roots, activeCanon, nil, ident.Bare, foldCase, symbolRe, effKind, receiverTypes, true)
		if depErr != nil {
			return Result{}, depErr
		}
		if len(depLocs) > 0 {
			res.UsedDependency = true
			locs = depLocs
		}
	}

	res.Locations = locs
	return res, nil
}

type fileCandidate struct {
	path     string
	content  string
	hasMem   bool
	isActive bool
}

type rankedLocation struct {
	loc      Location
	isActive bool
}

func twoPhaseWorkspaceSearch(ctx context.Context, req Request, roots []string, activeCanon string, dirtyNorm map[string]string, symbol string, foldCase bool, symbolRe *regexp.Regexp, effKind QueryKind, receiverTypes []string, depPass bool) ([]Location, error) {
	var candidates []fileCandidate
	seen := make(map[string]bool)

	if !depPass {
		for cp, mem := range dirtyNorm {
			if RelatedLanguages(req.Path, cp) && containsIdentQuick(mem, symbol, foldCase) {
				seen[cp] = true
				candidates = append(candidates, fileCandidate{
					path:     cp,
					content:  mem,
					hasMem:   true,
					isActive: cp == activeCanon,
				})
			}
		}
	}

	for _, root := range roots {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		walkRootCandidates(ctx, root, activeCanon, req, depPass, seen, &candidates)
	}

	if len(candidates) == 0 {
		return nil, nil
	}

	// Phase 2: bounded worker pool performing stateful lexing + declaration/receiver classification
	workers := min(max(runtime.GOMAXPROCS(0), 1), 8)
	jobs := make(chan fileCandidate, len(candidates))
	for _, c := range candidates {
		jobs <- c
	}
	close(jobs)

	var (
		mu      sync.Mutex
		allLocs []rankedLocation
		wg      sync.WaitGroup
	)
	for range workers {
		wg.Add(1)
		safego.Go("staticnav/worker", func() {
			defer wg.Done()
			for cand := range jobs {
				if ctx.Err() != nil {
					return
				}
				txt := cand.content
				if !cand.hasMem {
					b, err := os.ReadFile(cand.path)
					if err != nil || isBinaryQuick(b) {
						continue
					}
					if utf8Valid := encoding.DetectAndDecode(b, ""); !utf8Valid.Binary {
						txt = utf8Valid.Text
					} else {
						continue
					}
				}
				if !containsIdentQuick(txt, symbol, foldCase) {
					continue
				}
				lines := splitStrictLines(txt)
				lang := DetectLanguage(cand.path)
				toks := ScanTokens(lang, lines)
				locs := searchLinesForSymbol(lang, cand.path, lines, toks, 0, len(lines)-1, symbolRe, effKind, receiverTypes)
				if len(locs) > 0 {
					mu.Lock()
					for _, l := range locs {
						allLocs = append(allLocs, rankedLocation{loc: l, isActive: cand.isActive})
					}
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	if effKind == QueryDefinition {
		var decls []rankedLocation
		for _, l := range allLocs {
			if l.loc.IsDecl {
				decls = append(decls, l)
			}
		}
		if len(decls) > 0 {
			allLocs = decls
		} else {
			return nil, nil
		}
	}

	sort.Slice(allLocs, func(i, j int) bool {
		a, b := allLocs[i], allLocs[j]
		if a.loc.Score != b.loc.Score {
			return a.loc.Score > b.loc.Score
		}
		if a.isActive != b.isActive {
			return a.isActive
		}
		if a.loc.Path != b.loc.Path {
			return a.loc.Path < b.loc.Path
		}
		if a.loc.Pos.Line != b.loc.Pos.Line {
			return a.loc.Pos.Line < b.loc.Pos.Line
		}
		return a.loc.Pos.Character < b.loc.Pos.Character
	})
	out := make([]Location, len(allLocs))
	for i, r := range allLocs {
		out[i] = r.loc
	}
	return out, nil
}

func walkRootCandidates(ctx context.Context, root, activeCanon string, req Request, depPass bool, seen map[string]bool, out *[]fileCandidate) {
	const maxFileSize = 4 << 20
	rootCanon := canonicalPath(root)
	var visit func(dir, relDir string, insideDep bool, stack *workspace.GitIgnoreStack)
	visit = func(dir, relDir string, insideDep bool, stack *workspace.GitIgnoreStack) {
		if ctx.Err() != nil {
			return
		}
		curStack := stack.Clone()
		if !depPass {
			curStack.PushDir(dir, relDir)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if ctx.Err() != nil {
				return
			}
			name := entry.Name()
			if entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			rel := name
			if relDir != "" {
				rel = relDir + "/" + name
			}
			full := filepath.Join(dir, name)
			if entry.IsDir() {
				if name == ".git" || workspace.Ignored(name) {
					continue
				}
				isDep := dependencyDirs[name]
				if !depPass {
					if isDep || curStack.Match(rel, true) || (req.Skip != nil && req.Skip(root, rel, true)) {
						continue
					}
					visit(full, rel, false, curStack)
				} else {
					if insideDep || isDep {
						visit(full, rel, true, nil)
					} else if !curStack.Match(rel, true) {
						visit(full, rel, false, curStack)
					}
				}
				continue
			}
			if depPass && !insideDep {
				continue
			}
			if !entry.Type().IsRegular() || !RelatedLanguages(req.Path, full) {
				continue
			}
			if !depPass && (curStack.Match(rel, false) || (req.Skip != nil && req.Skip(root, rel, false))) {
				continue
			}
			cp := filepath.Join(rootCanon, filepath.FromSlash(rel))
			if seen[cp] {
				continue
			}
			if info, statErr := entry.Info(); statErr != nil || info.Size() > maxFileSize {
				continue
			}
			seen[cp] = true
			*out = append(*out, fileCandidate{
				path:     full,
				isActive: cp == activeCanon,
			})
		}
	}
	visit(root, "", false, &workspace.GitIgnoreStack{})
}

func compileSymbolRegexp(symbol string, foldCase bool) *regexp.Regexp {
	pat := `\b` + regexp.QuoteMeta(symbol) + `\b`
	if foldCase {
		pat = `(?i)` + pat
	}
	return regexp.MustCompile(pat)
}

func searchLinesForSymbol(lang, path string, lines []string, tokens []LineTokens, startLine, endLine int, re *regexp.Regexp, effKind QueryKind, receiverTypes []string) []Location {
	var out []Location
	baseLower := strings.ToLower(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	lo := max(0, startLine)
	hi := min(len(lines)-1, endLine)
	for li := lo; li <= hi; li++ {
		raw := lines[li]
		for _, m := range re.FindAllStringIndex(raw, -1) {
			col, end := m[0], m[1]
			kind := tokens[li].KindAt(col)
			if kind == TokenComment || kind == TokenRegex || kind == TokenFence {
				continue
			}
			if kind == TokenString && !IsWhitelistedStringAt(lang, raw, col, end) {
				continue
			}
			// Guard hyphenated identifiers (css foo-bar shouldn't falsely match bare foo).
			if specFor(lang).allowHyphen {
				if (col > 0 && raw[col-1] == '-') || (end < len(raw) && raw[end] == '-') {
					continue
				}
			}
			isDecl, dk := IsDeclarationAt(lang, lines, tokens, li, col, raw[col:end])
			score := 0
			if isDecl {
				score += 50
				if dk == DeclTopLevel {
					score += 20
				}
			}
			for _, rt := range receiverTypes {
				rtl := strings.ToLower(rt)
				if strings.Contains(baseLower, rtl) || strings.Contains(strings.ToLower(raw), rtl) {
					score += 100
				}
				// Check enclosing type block name above li
				for back := li - 1; back >= max(0, li-30); back-- {
					if strings.Contains(MaskCode(lines[back], tokens[back]), rt) {
						score += 80
						break
					}
				}
			}
			out = append(out, Location{
				Path:    path,
				Pos:     lsp.Position{Line: li, Character: lsp.ColumnToLSP(raw, col, "")},
				End:     lsp.Position{Line: li, Character: lsp.ColumnToLSP(raw, end, "")},
				Preview: strings.TrimSpace(raw),
				IsDecl:  isDecl,
				Score:   score,
			})
		}
	}
	return out
}

func containsIdentQuick(txt, ident string, foldCase bool) bool {
	if foldCase {
		return strings.Contains(strings.ToLower(txt), strings.ToLower(ident))
	}
	return strings.Contains(txt, ident)
}

func isBinaryQuick(b []byte) bool {
	if len(b) > 8000 {
		b = b[:8000]
	}
	return bytes.IndexByte(b, 0) >= 0
}

func splitStrictLines(s string) []string {
	if s == "" {
		return []string{""}
	}
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		} else if s[i] == '\r' {
			out = append(out, s[start:i])
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			start = i + 1
		}
	}
	if start <= len(s) {
		out = append(out, s[start:])
	}
	return out
}

func canonicalPath(p string) string {
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return resolved
	}
	return clean
}

var _ = slices.Contains[[]string, string]
