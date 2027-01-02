package app

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/langserver"
	"see/internal/languages"
	"see/internal/lsp"
	"see/internal/nav"
	"see/internal/operr"
	"see/internal/proc"
	"see/internal/staticnav"
	"see/internal/uri"
	"see/internal/workspace"
	"see/locales"
)

// goToDefinition asks the language server where the symbol at offset of d is defined
// and goes there, in g. Only the latest navigation the user asked for
// wins: a response to an older one is dropped.
func (a *App) goToDefinition(g *group, d *doc, offset int) {
	// A Cmd+click on a document link opens its target instead of asking
	// for a definition; anything else falls through to the server.
	if l := linkAt(d, offset); l != nil {
		a.openDocLinkTarget(d, l)
		return
	}
	a.goToLocation(g, d, offset, "definition")
}

// peekDefinition asks for the definition of the symbol at offset of d,
// as Go to Definition does, but shows it in a peek of the editor instead
// of going there.
func (a *App) peekDefinition(g *group, d *doc, offset int) {
	a.goToLocation(g, d, offset, "peek")
}

func (a *App) goToLocation(g *group, d *doc, offset int, kind string) {
	if d.buf == nil {
		return
	}
	a.observeFocusedGroup(g)
	snap := d.buf.Snapshot()
	pos := snap.Pos(offset)
	from := nav.Entry{Path: d.path, Line: pos.Line, ByteColumn: pos.Col}
	version := snap.Version()
	goal := staticnav.QueryDefinition
	if kind == "references" {
		goal = staticnav.QueryReferences
	}
	m := a.serverFor(d.path)
	if m == nil {
		if staticnav.SupportsLanguage(d.path) {
			a.startStaticNavigation(g, from, d.path, snap, pos, goal, kind, 0, a.gen, nil)
			return
		}
		a.note(locales.MsgNoLanguageServerIsConfiguredForThisFile())
		return
	}
	if !a.workspaceTrusted() {
		a.requestTrust(func() { a.goToLocation(g, d, offset, kind) })
		if staticnav.SupportsLanguage(d.path) {
			a.startStaticNavigation(g, from, d.path, snap, pos, goal, kind, 0, a.gen, nil)
		}
		return
	}
	a.cancelNav()
	line := snap.Line(pos.Line)
	seq, gen := a.navSeq, a.gen
	flipToUsages := kind == "definition" && isStaticDeclaration(d.path, snap, pos)
	ctx, cancel := context.WithTimeout(a.wsCtx, 20*time.Second)
	a.navCancel = cancel
	label := "Finding definition…"
	if kind != "definition" && kind != "peek" {
		label = navigationText(kind, "Finding")
	}
	a.setFinding(true, label)
	a.safeGo("app/app/goToLocation", func() {
		defer cancel()
		var locs []lsp.Location
		var enc string
		var err error
		effKind := kind
		if flipToUsages {
			var c langserver.Client
			c, err = m.Get(ctx)
			if err == nil {
				err = m.Sync(ctx, c, d.uri, snap)
			}
			if err == nil {
				enc = c.Encoding()
				if refClient, ok := c.(interface {
					References(context.Context, string, lsp.Position) ([]lsp.Location, error)
				}); ok {
					at := lsp.Position{Line: pos.Line, Character: lsp.ColumnToLSP(line, pos.Col, enc)}
					locs, err = refClient.References(ctx, d.uri, at)
					effKind = "references"
				}
			}
			if err != nil || len(locs) == 0 {
				effKind = kind
				locs, enc, err = locationRequest(ctx, m, d.uri, snap, pos, line, kind)
			}
		} else {
			locs, enc, err = locationRequest(ctx, m, d.uri, snap, pos, line, kind)
		}
		targets, skipped := targetsOf(locs)
		a.post.Post(func() {
			if a.gen != gen || a.navSeq != seq {
				return // the user has moved on
			}
			a.setFinding(false, "")
			a.navCancel = nil
			if a.docs[d.path] != d || d.buf == nil || d.buf.Version() != version {
				return // discard stale navigation result after edits
			}
			if (err != nil || (len(targets) == 0 && skipped == 0)) && !errors.Is(err, context.Canceled) &&
				(kind == "definition" || kind == "peek" || kind == "references") && staticnav.SupportsLanguage(d.path) {
				a.startStaticNavigation(g, from, d.path, snap, pos, goal, kind, seq, gen, err)
				return
			}
			if effKind == "references" && len(targets) > 0 {
				ch := &defChoices{g: g, from: from, enc: enc, locs: targets, title: "references"}
				a.setChoices(ch)
				a.setGitPeek(nil)
				a.loadRelatedPreviews(ch)
				return
			}
			a.locationFound(g, from, targets, enc, skipped, err, kind)
		})
	})
}

func targetsOf(locs []lsp.Location) (targets []target, skipped int) {
	for _, l := range locs {
		p, err := uri.ToPath(l.URI)
		if err != nil {
			skipped++
			continue
		}
		// Where a server answers is spelled as the server spells it;
		// the disk's spelling is the identity the user lands in, so two
		// spellings of one file are one target, not two windows into it.
		targets = append(targets, target{name: l.Name, path: workspace.DiskSpelling(p), pos: l.Range.Start, end: l.Range.End})
	}
	return targets, skipped
}

func definition(ctx context.Context, m *langserver.Server, docURI string, snap editor.Snapshot, pos editor.Pos, line string) ([]lsp.Location, string, error) {
	return locationRequest(ctx, m, docURI, snap, pos, line, "definition")
}

func locationRequest(ctx context.Context, m *langserver.Server, docURI string, snap editor.Snapshot, pos editor.Pos, line, kind string) ([]lsp.Location, string, error) {
	c, err := m.Get(ctx)
	if err != nil {
		return nil, "", err
	}
	if !supportsNavigation(c, kind) {
		return nil, "", errors.New(navigationText(kind, "Unsupported"))
	}
	if err := m.Sync(ctx, c, docURI, snap); err != nil {
		return nil, "", err
	}
	enc := c.Encoding()
	position := lsp.Position{Line: pos.Line, Character: lsp.ColumnToLSP(line, pos.Col, enc)}
	if kind == "peek" {
		kind = "definition"
	}
	var locs []lsp.Location
	switch kind {
	case "implementation":
		locs, err = c.(implementationClient).Implementation(ctx, docURI, position)
	case "typeDefinition":
		locs, err = c.(typeDefinitionClient).TypeDefinition(ctx, docURI, position)
	default:
		locs, err = c.Definition(ctx, docURI, position)
	}
	return locs, enc, err
}

func (a *App) locationFound(g *group, from nav.Entry, targets []target, enc string, skipped int, err error, kind string) {
	if kind == "peek" {
		a.peekFound(g, from, targets, enc, skipped, err)
		return
	}
	switch {
	case err != nil:
		a.lspFailure(err)
	case len(targets) == 0 && skipped > 0:
		if kind != "definition" {
			a.note(navigationText(kind, "Unavailable"))
			return
		}
		a.note(locales.MsgTheDefinitionIsInAPlaceThatIs())
	case len(targets) == 0:
		if kind != "definition" {
			a.note(navigationText(kind, "Empty"))
			return
		}
		a.note(locales.MsgNoDefinitionFound())
	case len(targets) == 1:
		a.jump(g, from, targets[0], enc)
	default:
		ch := &defChoices{g: g, from: from, enc: enc, locs: targets, title: "definitions"}
		if kind != "definition" {
			ch.title = navigationText(kind, "Results")
			ch.navigation = kind
		}
		a.setChoices(ch)
		a.setGitPeek(nil)
		a.loadRelatedPreviews(ch)
	}
}

// lspFailure reports why a language server request failed.
func (a *App) lspFailure(err error) {
	var failure *operr.Error
	switch {
	case errors.As(err, &failure) && failure.Kind == operr.Unsupported:
		a.note(locales.Unavailable() + ": " + failure.Operation)
	case errors.As(err, &failure) && failure.Status == operr.Persistent:
		// A spent restart budget surfaces as bare "unexpected (persistent)"
		// in Error(); the user needs the server named and the way back.
		name := ""
		if m := a.serverFor(a.activePath()); m != nil {
			name = m.Name()
		}
		a.fail(strings.TrimSpace(name + " " + locales.MsgServerCrashedRepeatedly()))
	case errors.Is(err, proc.ErrUntrustedExecutable):
		a.fail("Denied: executables inside this workspace are never run.")
	case errors.Is(err, languages.ErrNoGopls):
		a.fail(locales.MsgGoToDefinitionNeedsGoplsInstallItWith())
	case errors.Is(err, languages.ErrNoCMakeServer):
		a.fail(locales.MsgInstallCmakeLanguageServerAndMakeItAvailable())
	case errors.Is(err, languages.ErrNoSourceKitLSP):
		a.fail(locales.MsgInstallSwiftToolchain())
	case errors.Is(err, languages.ErrNoClangd):
		a.fail(locales.MsgInstallClangdAndMakeItAvailableOnPATH())
	case errors.Is(err, languages.ErrNoTypeScriptServer):
		a.fail(locales.MsgInstallTheTypeScriptLanguageServerInSettingsThen())
	case errors.Is(err, context.DeadlineExceeded):
		a.fail(locales.MsgTheLanguageServerTookTooLongToAnswer())
	case errors.Is(err, context.Canceled):
	default:
		a.fail(locales.MsgLanguageServerFailed() + err.Error())
	}
}

// jump goes to a definition in g, recording where it came from.
func (a *App) jump(g *group, from nav.Entry, t target, enc string) {
	a.setChoices(nil)
	a.hist.Push(from)
	pos := t.pos
	a.recordSourceOpen(a.openIn(g, t.path, goTo{lsp: &pos, enc: enc}))
}

func (a *App) retryLSP() {
	if a.lsp != nil {
		a.retryServer(a.lsp, "gopls")
		if a.problems.started {
			a.startProblemServer(filepath.Join(a.root, "go.mod"))
		}
	}
}

// describeErr phrases a file error for the user, without the path.
func describeErr(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "it does not exist"
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	case errors.Is(err, workspace.ErrNotDir):
		return "it is not a folder"
	case errors.Is(err, workspace.ErrNotRegular):
		return "it is not a regular file"
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

func (a *App) serverFor(path string) *langserver.Server {
	if strings.EqualFold(filepath.Ext(path), ".go") {
		return a.lsp
	}
	if languages.TypeScriptLanguage(path) != "" {
		return a.tsLSP
	}
	if languages.CMakeLanguage(path) != "" {
		return a.cmakeLSP
	}
	if languages.ClangLanguage(path) != "" {
		return a.clangLSP
	}
	if m := a.configuredServerFor(path); m != nil {
		return m
	}
	if languages.SwiftLanguage(path) != "" {
		return a.swiftLSP
	}
	return nil
}

// customServerFor returns the configured server for path, or nil when a
// built-in server already claims it or none is configured for it.
func (a *App) customServerFor(path string) *langserver.Server {
	if path == "" {
		return nil
	}
	if strings.EqualFold(filepath.Ext(path), ".go") ||
		languages.TypeScriptLanguage(path) != "" ||
		languages.CMakeLanguage(path) != "" ||
		languages.ClangLanguage(path) != "" {
		return nil
	}
	return a.configuredServerFor(path)
}

func (a *App) configuredServerFor(path string) *langserver.Server {
	for i := range a.customLSPSpecs {
		if m := a.customLSPs[i]; m != nil && a.customCovers[i](path) {
			return m
		}
	}
	return nil
}

// customIndex finds a configured server's index by its Server.
func (a *App) customIndex(m *langserver.Server) int {
	if m == nil {
		return -1
	}
	for i, s := range a.customLSPs {
		if s == m {
			return i
		}
	}
	return -1
}

func (a *App) retryCustomLSP(idx int) {
	m := a.customLSPs[idx]
	if m == nil {
		return
	}
	name := ""
	if idx >= 0 && idx < len(a.customLSPSpecs) {
		name = a.customLSPSpecs[idx].Name
	}
	a.retryServer(m, name)
}

func (a *App) openLanguageDocument(m *langserver.Server, ctx context.Context, d *doc, docURI string) {
	client, err := m.Get(ctx)
	if err != nil {
		return
	}
	a.post.Post(func() {
		if d.uri == docURI && a.docs[d.path] == d && a.serverFor(d.path) == m && d.buf != nil && m.Open(client, docURI, d.buf.Snapshot()) {
			a.upgradeLanguage(d, m, client)
		}
	})
}

// upgradeLanguage wraps the document buffer's language in a
// highlighter layering semantic tokens and folding ranges over the tokenizer,
// and following edits to keep cached inlay offsets current. It
// runs when the document first syncs, and again whenever a server
// takes over — start, restart and retry all reach it through
// openLanguageDocument — and when a lane learns its capability.
func (a *App) upgradeLanguage(d *doc, m *langserver.Server, client langserver.Client) {
	if a.docs[d.path] != d || d.buf == nil || d.plain || d.lossy || a.serverFor(d.path) != m || a.wsCtx == nil {
		return
	}
	lang := d.buf.Language()
	if lang == nil {
		return
	}
	// The language the wrap goes over: on a re-wrap — folding arriving
	// after semantic — lang is the copy made then, and baseLang the one
	// it copied.
	baseLang := lang
	if d.wrappedLang == lang {
		baseLang = d.baseLang
	}
	orig, parsed := baseLang.Tokenizer.(editor.HighlighterFunc)
	sem, fold, inlays := false, false, false
	if sc, ok := client.(semanticTokensClient); ok && sc.HasSemanticTokens() &&
		baseLang.Tokenizer != nil && !parsed {
		sem = true // the semantic layer needs a tokenizer to build on
	}
	// The fold layer goes on once ranges are in; until then the
	// language's own highlighter keeps the gutter's indentation guess.
	if fc, ok := client.(foldingRangeClient); ok && fc.HasFoldingRange() &&
		d.foldRanges != nil && baseLang.Tokenizer != nil {
		fold = true
	}
	if ic, ok := client.(inlayHintClient); ok && ic.HasInlayHints() &&
		baseLang.Tokenizer != nil {
		inlays = true
	}
	if !sem && !fold && !inlays || d.wrappedLang == lang && (!fold || d.wrappedFold) && (!inlays || d.wrappedInlays) {
		return // nothing to add, or already wrapped with all it gets
	}
	ctx, gen := a.wsCtx, a.gen
	wrapped := *baseLang
	wrapped.Tokenizer = editor.HighlighterFunc(func(text editor.Snapshot, invalidate func()) editor.Highlighter {
		var base editor.Highlighter
		if orig != nil {
			base = orig(text, invalidate)
		} else {
			base = editor.NewTokenHighlighter(baseLang.Tokenizer, text)
		}
		if sem {
			if h := d.semantic; h != nil && h.server == m && h.gen == gen && h.uri == d.uri && h.ctx == ctx {
				h.rebind(base, invalidate, text)
				base = h
			} else {
				h := &semanticHighlighter{
					base:       base,
					app:        a,
					doc:        d,
					server:     m,
					gen:        gen,
					uri:        d.uri,
					ctx:        ctx,
					invalidate: invalidate,
				}
				d.semantic = h
				base = h
				h.wake(text)
				if hook := semanticHighlighterHook; hook != nil {
					hook(h)
				}
			}
		}
		if fold {
			d.foldFolder = &foldFolder{base: base, doc: d}
			base = d.foldFolder
		}
		if inlays {
			for st, p := range d.inlayPanes {
				if p != nil && p.version != text.Version() {
					a.clearPaneInlayHints(d, st)
				}
			}
			base = trackInlayEdits(base, d)
		}
		return base
	})
	d.wrappedInlays = inlays
	d.baseLang, d.wrappedLang, d.wrappedFold = baseLang, &wrapped, fold
	d.buf.SetLanguage(&wrapped)
}

func (a *App) openServerDocuments(only *langserver.Server) {
	if a.wsCtx == nil || !a.workspaceTrusted() || (a.cfg != nil && !a.cfg.Modules.LSPEnabled()) {
		return
	}
	for _, d := range a.docs {
		if d.buf == nil {
			continue
		}
		m := a.serverFor(d.path)
		if m == nil || (only != nil && only != m) {
			continue
		}
		wsCtx, docURI := a.wsCtx, d.uri
		a.safeGo("app/lsp-open", func() {
			a.openLanguageDocument(m, wsCtx, d, docURI)
		})
	}
}
