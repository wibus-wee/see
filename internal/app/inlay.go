package app

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/langserver"
	"see/internal/lsp"
)

// inlayHintClient is a language client that answers inlay hint requests.
type inlayHintClient interface {
	HasInlayHints() bool
	InlayHints(ctx context.Context, uri string, r lsp.Range) ([]lsp.InlayHint, error)
}

// inlaySettle is how long scrolling or editing must stop before hints refresh.
const inlaySettle = 100 * time.Millisecond

// paneInlayState holds one editor pane's inlay hint request tracking, retry
// state, and cached hint slices for a document.
type paneInlayState struct {
	languageInlays  []editor.Inlay
	parameterInlays []editor.Inlay
	version         uint64 // version of the cached hint offsets
	key             inlayKey
	seq             int
	timer           *time.Timer
	cancel          context.CancelFunc
	retry           lspRetryState
}

func (d *doc) paneInlays(st *editor.State) *paneInlayState {
	if d == nil || st == nil || d.inlayPanes == nil {
		return nil
	}
	return d.inlayPanes[st]
}

func (d *doc) ensurePaneInlays(st *editor.State) *paneInlayState {
	if d == nil || st == nil {
		return nil
	}
	if d.inlayPanes == nil {
		d.inlayPanes = map[*editor.State]*paneInlayState{}
	}
	p := d.inlayPanes[st]
	if p == nil {
		p = &paneInlayState{key: inlayKey{first: -1}}
		if d.buf != nil {
			p.version = d.buf.Version()
		}
		d.inlayPanes[st] = p
	}
	return p
}

// syncInlayHints refreshes the visible range of st after scrolling or editing settles.
// Cached hints follow edits through the highlighter until a fresh reply arrives.
func (a *App) syncInlayHints(d *doc, st *editor.State) {
	if st != nil {
		// Synchronize the highlighter before inspecting or replaying cached offsets.
		st.CursorPos()
	}
	p := d.paneInlays(st)
	if d.buf != nil && p != nil && p.key.first >= 0 && p.version != d.buf.Version() {
		a.clearPaneInlayHints(d, st)
		p = nil
	}
	m := a.serverFor(d.path)
	served := m != nil && a.workspaceTrusted()
	if !served || d.buf == nil || d.lossy || d.plain || a.wsCtx == nil {
		// Clear only panes that LSP requests filled: key.first >= 0 marks them,
		// and nothing unserved reaches here having asked for hints.
		for paneSt, pane := range d.inlayPanes {
			if pane != nil && pane.key.first >= 0 {
				a.clearPaneInlayHints(d, paneSt)
			}
		}
		return
	}
	if st == nil {
		return
	}
	version := d.buf.Version()
	epoch := a.serverEpochPeek(m)
	first, last := st.VisibleLines()
	if last < first {
		last = first
	}
	first = max(first, 0)
	last = min(last, d.buf.LineCount()-1)
	key := inlayKey{first: first, last: last, version: version, epoch: epoch}
	p = d.ensurePaneInlays(st)
	if key == p.key {
		return // covered: fetched, fetching, or already tried for this view and text
	}
	p.retry.reset()
	p.seq++
	if p.timer != nil {
		p.timer.Stop()
	}
	if p.cancel != nil {
		p.cancel()
	}
	p.key = key
	seq, gen := p.seq, a.gen
	ctx, cancel := context.WithCancel(a.wsCtx)
	p.cancel = cancel
	snap, docURI := d.buf.Snapshot(), d.uri
	p.timer = time.AfterFunc(inlaySettle, func() {
		a.post.Post(func() {
			if ctx.Err() != nil || a.gen != gen || a.docs[d.path] != d || d.paneInlays(st) != p || p.seq != seq || d.buf == nil || d.buf.Version() != version {
				return
			}
			a.safeGo("app/inlay-hints", func() {
				a.fetchInlayHints(ctx, d, st, p, m, snap, docURI, first, last, epoch, seq, gen)
			})
		})
	})
}

// fetchInlayHints requests the hints and posts them, all guards still
// holding: same workspace generation, document, pane, request and text.
func (a *App) fetchInlayHints(ctx context.Context, d *doc, st *editor.State, p *paneInlayState, m *langserver.Server, snap editor.Snapshot, docURI string, first, last int, epoch uint64, seq, gen int) {
	defer func() {
		a.post.Post(func() {
			if a.docs[d.path] == d && d.paneInlays(st) == p && p.seq == seq {
				p.cancel = nil
			}
		})
	}()
	c, err := m.Get(ctx)
	if err != nil {
		a.logLSPWorkerError(m, "inlay-hints", err)
		if shouldRetryLSPAnnotation(ctx, err) {
			a.scheduleInlayRetry(d, st, p, m, snap, docURI, first, last, epoch, seq, gen)
		}
		return
	}
	hintsClient, ok := c.(inlayHintClient)
	if !ok || !hintsClient.HasInlayHints() {
		return
	}
	if err := m.Sync(ctx, c, docURI, snap); err != nil {
		a.logLSPWorkerError(m, "inlay-hints", err)
		if shouldRetryLSPAnnotation(ctx, err) {
			a.scheduleInlayRetry(d, st, p, m, snap, docURI, first, last, epoch, seq, gen)
		}
		return
	}
	enc := c.Encoding()
	r := lsp.Range{
		Start: lsp.Position{Line: first, Character: 0},
		End:   lsp.Position{Line: last, Character: lsp.ColumnToLSP(snap.Line(last), len(snap.Line(last)), enc)},
	}
	hints, err := hintsClient.InlayHints(ctx, docURI, r)
	if err != nil {
		a.logLSPWorkerError(m, "inlay-hints", err)
		if shouldRetryLSPAnnotation(ctx, err) {
			a.scheduleInlayRetry(d, st, p, m, snap, docURI, first, last, epoch, seq, gen)
		}
		return // a failed hint is invisible, not an error the reader asked for
	}
	a.post.Post(func() {
		if a.gen != gen || a.docs[d.path] != d || d.paneInlays(st) != p || p.seq != seq || d.buf == nil || d.buf.Version() != snap.Version() {
			return
		}
		if !a.workspaceTrusted() {
			return
		}
		p.retry.reset()
		a.upgradeLanguage(d, m, c)
		p.languageInlays, p.parameterInlays = toInlayLanes(hints, snap, enc)
		p.version = snap.Version()
		bumpGitView(d.blameRevision)
	})
}

func (a *App) scheduleInlayRetry(d *doc, st *editor.State, p *paneInlayState, m *langserver.Server, snap editor.Snapshot, docURI string, first, last int, epoch uint64, seq, gen int) {
	a.post.Post(func() {
		if a.gen != gen || a.docs[d.path] != d || d.paneInlays(st) != p || p.seq != seq ||
			d.buf == nil || d.buf.Version() != snap.Version() || a.serverEpochPeek(m) != epoch ||
			!a.workspaceTrusted() || a.wsCtx == nil {
			return
		}
		p.retry.schedule(a.post, func() {
			if a.gen != gen || a.docs[d.path] != d || d.paneInlays(st) != p || p.seq != seq ||
				d.buf == nil || d.buf.Version() != snap.Version() || a.serverEpochPeek(m) != epoch ||
				!a.workspaceTrusted() || a.wsCtx == nil {
				return
			}
			p.seq++
			nextSeq := p.seq
			ctx, cancel := context.WithCancel(a.wsCtx)
			p.cancel = cancel
			a.safeGo("app/inlay-hints", func() {
				a.fetchInlayHints(ctx, d, st, p, m, snap, docURI, first, last, epoch, nextSeq, gen)
			})
		})
	})
}

// inlayKey is what a request covers; a settled frame for it is not asked again.
type inlayKey struct {
	first, last int
	version     uint64
	epoch       uint64
}

// toInlayLanes separates parameter hints from type and unknown hints.
func toInlayLanes(hints []lsp.InlayHint, snap editor.Snapshot, enc string) (language, parameters []editor.Inlay) {
	for _, h := range hints {
		line := h.Position.Line
		if line < 0 || line >= snap.LineCount() {
			continue
		}
		text := strings.TrimRight(h.Label, "\n")
		if text == "" {
			continue
		}
		if h.PaddingLeft {
			text = " " + text
		}
		if h.PaddingRight {
			text += " "
		}
		inlay := editor.Inlay{
			Offset: snap.LineStart(line) + lsp.ColumnFromLSP(snap.Line(line), h.Position.Character, enc),
			Text:   text,
		}
		if h.Kind == 2 {
			parameters = append(parameters, inlay)
		} else {
			language = append(language, inlay)
		}
	}
	return language, parameters
}

func (a *App) toggleTypeHints() {
	a.cfg.HideTypeHints = !a.cfg.HideTypeHints
	a.settingsChanged()
}

// clearPaneInlayHints drops one pane's cached hints, timers, and in-flight
// requests for d.
func (a *App) clearPaneInlayHints(d *doc, st *editor.State) {
	if d == nil || st == nil || d.inlayPanes == nil {
		return
	}
	p := d.inlayPanes[st]
	if p == nil {
		return
	}
	p.seq++
	p.retry.reset()
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.languageInlays, p.parameterInlays = nil, nil
	p.key = inlayKey{first: -1}
	delete(d.inlayPanes, st)
}

// pruneInactivePaneInlays cleans up per-pane inlay timers, contexts, and
// cached hints for any pane that is no longer actively displaying its document.
func (a *App) pruneInactivePaneInlays() {
	active := map[*editor.State]struct{}{}
	for _, g := range a.groups() {
		if g.active == "" || isDiffTab(g.active) || isMarkdownTab(g.active) || g.hexPreview[g.active] || g.markdownPreview[g.active] {
			continue
		}
		if st := g.eds[g.active]; st != nil {
			active[st] = struct{}{}
		}
	}
	for _, d := range a.docs {
		if d == nil || len(d.inlayPanes) == 0 {
			continue
		}
		for st := range d.inlayPanes {
			if _, ok := active[st]; !ok {
				a.clearPaneInlayHints(d, st)
			}
		}
	}
}

// clearInlayHints drops all panes' hints and whatever was fetching more for d.
func (a *App) clearInlayHints(d *doc) {
	if d == nil {
		return
	}
	for st := range d.inlayPanes {
		a.clearPaneInlayHints(d, st)
	}
}
