package app

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/formatter"
	"see/internal/lsp"
	"see/internal/proc"
	"see/locales"
)

func (a *App) ensureFormatterCache() *formatter.ProbeCache {
	if a.formatterCache == nil {
		a.formatterCache = formatter.NewProbeCache()
	}
	return a.formatterCache
}

// formatClient is a language client that answers the formatting
// requests, whole document and a range of it.
type formatClient interface {
	HasDocumentFormatting() bool
	HasDocumentRangeFormatting() bool
	DocumentFormatting(ctx context.Context, uri string, opts lsp.FormattingOptions) ([]lsp.TextEdit, error)
	DocumentRangeFormatting(ctx context.Context, uri string, r lsp.Range, opts lsp.FormattingOptions) ([]lsp.TextEdit, error)
}

// formatEnabled reports what kind of formatting the file's server
// answers, for the commands and the context menu items: the document's
// only, or a range's too.
func (a *App) formatEnabled(path string) (document, rng bool) {
	m := a.serverFor(path)
	var lspDoc, lspRng, haveClient bool
	if m != nil {
		if c := m.Current(); c != nil {
			haveClient = true
			if f, ok := c.(formatClient); ok {
				lspDoc, lspRng = f.HasDocumentFormatting(), f.HasDocumentRangeFormatting()
			}
		}
	}
	if lspDoc || lspRng {
		return lspDoc, lspRng
	}
	tool, err := a.ensureFormatterCache().Resolve(a.workspaceFolderPaths(), path)
	if err == nil {
		// If a connected LSP server explicitly reported no formatting capability
		// and there is no project formatter marker opting in, respect the server.
		if haveClient && tool.MarkerPath == "" {
			return false, false
		}
		return true, tool.Preset.SupportsRange
	}
	return false, false
}

// hasSelection reports whether the editor holds selected text, as
// Format Selection needs.
func hasSelection(st *editor.State) bool {
	for _, s := range st.Selections() {
		if s.Anchor != s.Head {
			return true
		}
	}
	return false
}

// formatDocument formats the focused editor's whole document.
func (a *App) formatDocument() {
	st := a.activeEditor()
	if st == nil {
		return
	}
	d := a.docs[a.activePath()]
	if d == nil {
		return
	}
	a.formatAt(a.focus, d, st, false)
}

// formatSelection formats the lines the focused editor's selection
// covers, enabled only when the server answers rangeFormatting.
func (a *App) formatSelection() {
	st := a.activeEditor()
	if st == nil {
		return
	}
	d := a.docs[a.activePath()]
	if d == nil {
		return
	}
	a.formatAt(a.focus, d, st, true)
}

// formatAt asks the document's server to format, of the whole document
// or of the lines the selection covers, and applies the edits it
// returns through the buffer, the same path a code action's edits take:
// the undo history folds them into one step and the server hears the
// change.
func (a *App) formatAt(g *group, d *doc, st *editor.State, selection bool) {
	if d.buf == nil {
		return
	}
	a.observeFocusedGroup(g)
	m := a.serverFor(d.path)
	var c interface{ Encoding() string }
	var lspSupports bool
	if m != nil {
		if cur := m.Current(); cur != nil {
			c = cur
			if f, ok := cur.(formatClient); ok {
				lspSupports = (!selection && f.HasDocumentFormatting()) || (selection && f.HasDocumentRangeFormatting())
			}
		}
	}
	roots := a.workspaceFolderPaths()
	tool, extErr := a.ensureFormatterCache().Resolve(roots, d.path)
	if errors.Is(extErr, proc.ErrUntrustedExecutable) {
		a.fail("Denied: executables inside this workspace are never run.")
		return
	}
	useExternal := extErr == nil && (!lspSupports || tool.MarkerPath != "") && (!selection || tool.Preset.SupportsRange)
	if useExternal {
		if !a.workspaceTrusted() {
			if m != nil && tool.MarkerPath == "" {
				a.requestTrustForLSP(g, d, st, func() { a.formatAt(g, d, st, selection) })
			} else {
				a.requestTrust(func() { a.formatAt(g, d, st, selection) })
			}
			return
		}
		a.formatWithExternal(d, st, selection, tool, roots)
		return
	}
	if m == nil {
		a.note(locales.MsgNoLanguageServerIsConfiguredForThisFile())
		return
	}
	if !a.workspaceTrusted() {
		a.requestTrustForLSP(g, d, st, func() { a.formatAt(g, d, st, selection) })
		return
	}
	if c == nil {
		a.note(locales.MsgCodeActionUnavailable())
		return
	}
	f, ok := c.(formatClient)
	if !ok || selection && !f.HasDocumentRangeFormatting() || !selection && !f.HasDocumentFormatting() {
		a.note(locales.FormattingUnsupported())
		return
	}
	a.cancelNav()
	snap := d.buf.Snapshot()
	opts := formattingOptionsOf(st, d)
	var rng lsp.Range
	if selection {
		rng = selectionRange(snap, st, c.Encoding())
	}
	version := d.buf.Version()
	seq, gen := a.navSeq, a.gen
	ctx, cancel := context.WithTimeout(a.wsCtx, 20*time.Second)
	a.navCancel = cancel
	a.finding = true
	a.findingLabel = locales.FormattingFinding()
	a.safeGo("app/formatting/formatAt", func() {
		defer cancel()
		if err := m.Sync(ctx, m.Current(), d.uri, snap); err != nil {
			a.post.Post(func() {
				if a.gen == gen && a.navSeq == seq {
					a.finding = false
					a.lspFailure(err)
				}
			})
			return
		}
		var edits []lsp.TextEdit
		var err error
		if selection {
			edits, err = f.DocumentRangeFormatting(ctx, d.uri, rng, opts)
		} else {
			edits, err = f.DocumentFormatting(ctx, d.uri, opts)
		}
		a.post.Post(func() {
			if a.gen != gen || a.navSeq != seq || a.docs[d.path] != d || d.buf.Version() != version {
				return
			}
			a.finding = false
			a.navCancel = nil
			if err != nil {
				a.lspFailure(err)
				return
			}
			if len(edits) == 0 {
				return // the document is already formatted
			}
			bufEdits := lsp.ApplyTextEdits(d.buf.Snapshot(), edits, c.Encoding())
			if len(bufEdits) == 0 {
				return
			}
			d.buf.EditRemote(bufEdits...)
			if m := a.serverFor(d.path); m != nil {
				m.Changed(d.uri, d.buf.Snapshot())
			}
			a.flash(locales.FormattingApplied())
		})
	})
}

func (a *App) formatWithExternal(d *doc, st *editor.State, selection bool, tool formatter.ResolvedTool, roots []string) {
	a.cancelNav()
	snap := d.buf.Snapshot()
	version := snap.Version()
	seq, gen := a.navSeq, a.gen
	var byteRange *[2]int
	if selection && st != nil {
		lo, hi := -1, -1
		for _, sel := range st.Selections() {
			s0, s1 := min(sel.Anchor, sel.Head), max(sel.Anchor, sel.Head)
			if lo < 0 || s0 < lo {
				lo = s0
			}
			if s1 > hi {
				hi = s1
			}
		}
		if lo >= 0 && hi > lo {
			byteRange = &[2]int{lo, hi}
		}
	}
	isLarge := snap.Len() > formatter.LargeStreamThreshold && !selection && tool.Preset.SupportsStream
	var text string
	if !isLarge {
		text = snap.String()
	}
	ctx, cancel := context.WithTimeout(a.wsCtx, formatter.ManualTimeout)
	a.navCancel = cancel
	a.finding = true
	a.findingLabel = locales.FormattingFinding()
	a.safeGo("app/formatting/formatWithExternal", func() {
		defer cancel()
		var edits []formatter.ByteEdit
		var err error
		if isLarge {
			var tmpOut string
			var cleanup func()
			tmpOut, cleanup, err = formatter.FormatLargeFileStream(ctx, tool, d.path, func(w io.Writer) error {
				_, werr := snap.WriteTo(w)
				return werr
			}, formatter.RunOptions{DenyRoots: roots})
			if err == nil {
				defer cleanup()
				if formattedBytes, rerr := os.ReadFile(tmpOut); rerr == nil && int64(len(formattedBytes)) <= formatter.DefaultMaxFormatBytes {
					edits = formatter.ComputeMinimalLineEdits(snap.String(), string(formattedBytes))
				}
			}
		} else {
			edits, _, err = formatter.FormatText(ctx, tool, d.path, text, formatter.RunOptions{
				ByteRange: byteRange,
				DenyRoots: roots,
			})
		}
		a.post.Post(func() {
			if a.gen != gen || a.navSeq != seq || a.docs[d.path] != d || d.buf == nil || d.buf.Version() != version {
				return
			}
			a.finding = false
			a.findingLabel = ""
			a.navCancel = nil
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					a.fail(err.Error())
				}
				return
			}
			if applyMinimalFormatterEdits(d, edits) {
				if m := a.serverFor(d.path); m != nil {
					m.Changed(d.uri, d.buf.Snapshot())
				}
				a.flash(locales.FormattingApplied())
			}
		})
	})
}

// formatOnSave runs external formatting synchronously within the short 3-second
// save budget (`REQ-RUN-050`). Failures are surfaced via a non-blocking notice and
// NEVER prevent saveDoc from saving the document (`REQ-RUN-100`).
func (a *App) formatOnSave(d *doc) {
	if a.cfg == nil || !a.cfg.FormatOnSave || d == nil || d.buf == nil || d.untitled || !a.workspaceTrusted() {
		return
	}
	if d.buf.Len() > formatter.LargeStreamThreshold {
		return
	}
	roots := a.workspaceFolderPaths()
	tool, err := a.ensureFormatterCache().Resolve(roots, d.path)
	if err != nil {
		if errors.Is(err, proc.ErrUntrustedExecutable) {
			a.note("Format on save skipped: workspace formatter executables are never executed.")
		}
		return
	}
	snap := d.buf.Snapshot()
	text := snap.String()
	ctx := context.Background()
	if a.wsCtx != nil {
		ctx = a.wsCtx
	}
	edits, _, err := formatter.FormatText(ctx, tool, d.path, text, formatter.RunOptions{
		OnSave:    true,
		DenyRoots: roots,
	})
	if err != nil {
		a.note("Format on save skipped (" + tool.Preset.ID + "): " + err.Error())
		return
	}
	if d.buf.Version() == snap.Version() {
		if applyMinimalFormatterEdits(d, edits) {
			if m := a.serverFor(d.path); m != nil {
				m.Changed(d.uri, d.buf.Snapshot())
			}
		}
	}
}

func applyMinimalFormatterEdits(d *doc, edits []formatter.ByteEdit) bool {
	if d == nil || d.buf == nil || len(edits) == 0 {
		return false
	}
	bufEdits := make([]editor.Edit, len(edits))
	for i, e := range edits {
		bufEdits[i] = editor.Edit{Start: e.Start, End: e.End, Text: e.Text}
	}
	d.buf.Edit(bufEdits...)
	return true
}

// selectionRange is the LSP range of the lines the editor's selections
// cover, first to last. Range formatting always works on whole lines:
// a selection of part of a line asks for that line's format.
func selectionRange(snap editor.Snapshot, st *editor.State, enc string) lsp.Range {
	start, end := -1, -1
	for _, s := range st.Selections() {
		lo, hi := s.Anchor, s.Head
		if lo > hi {
			lo, hi = hi, lo
		}
		if start < 0 || lo < start {
			start = lo
		}
		if hi > end {
			end = hi
		}
	}
	if start < 0 {
		return lsp.Range{}
	}
	sp, ep := snap.Pos(start), snap.Pos(end)
	return lsp.Range{
		Start: lsp.Position{Line: sp.Line, Character: 0},
		End:   lsp.Position{Line: ep.Line, Character: lsp.ColumnToLSP(snap.Line(ep.Line), len(snap.Line(ep.Line)), enc)},
	}
}

// formattingOptionsOf is the indentation the formatting request
// carries: the editor's tab size, and whether its indenting inserts
// spaces. With no user preference these are the document language's, as
// the editor computes them.
func formattingOptionsOf(st *editor.State, d *doc) lsp.FormattingOptions {
	opts := lsp.FormattingOptions{TabSize: 4, InsertSpaces: true}
	if lang := d.buf.Language(); lang != nil {
		if lang.TabSize > 0 {
			opts.TabSize = lang.TabSize
		}
		opts.InsertSpaces = !lang.HardTabs
	}
	if st.TabSize > 0 {
		opts.TabSize = st.TabSize
	}
	switch st.Indent {
	case editor.IndentTabs:
		opts.InsertSpaces = false
	case editor.IndentSpaces:
		opts.InsertSpaces = true
	}
	return opts
}
