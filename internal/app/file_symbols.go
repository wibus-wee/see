package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"see/internal/lsp"
	"see/internal/search"
	"see/internal/staticnav"
	"see/locales"
)

func (a *App) filterFileSymbols() {
	q := &a.quick
	query := strings.ToLower(strings.TrimSpace(q.query[1:]))
	if _, symbol, ok := splitQuickFileSymbol(q.query); ok {
		query = strings.ToLower(strings.TrimSpace(symbol))
	}
	q.symbols = nil
	for _, symbol := range q.fileSymbols {
		if strings.Contains(strings.ToLower(symbol.name), query) {
			q.symbols = append(q.symbols, symbol)
		}
	}
	q.results = make([]search.Scored, len(q.symbols))
}

func (a *App) searchFileSymbols() {
	q := &a.quick
	d := a.docs[q.filePath]
	var bufPath = q.filePath
	var docBuf = interface{}(nil)
	_ = docBuf
	if (d == nil || d.buf == nil) && q.filePath == a.activePath() {
		if _, navDoc, navPath, navBuf, _, ok := a.activeNavContext(); ok && navBuf != nil {
			d = navDoc
			bufPath = navPath
			snap := navBuf.Snapshot()
			if staticnav.SupportsLanguage(bufPath) {
				syms := staticnav.ExtractSymbols(bufPath, snapshotLines(snap))
				var symbols []quickSymbol
				for _, sym := range syms {
					symbols = append(symbols, quickSymbol{name: sym.Name, enc: "utf-8", target: target{path: bufPath, pos: sym.Position}})
				}
				q.symbolCancel, q.symbolLoading, q.symbolErr = nil, false, nil
				q.fileLoaded, q.fileSymbols = true, symbols
				a.filterFileSymbols()
				q.refreshView()
				return
			}
		}
	}
	m := a.serverFor(q.filePath)
	if d == nil || d.buf == nil {
		q.symbolErr = errors.New(locales.MsgNoLanguageServerIsConfiguredForThisFile())
		return
	}
	if m == nil || !a.workspaceTrusted() {
		if staticnav.SupportsLanguage(q.filePath) {
			snap := d.buf.Snapshot()
			syms := staticnav.ExtractSymbols(q.filePath, snapshotLines(snap))
			var symbols []quickSymbol
			for _, sym := range syms {
				symbols = append(symbols, quickSymbol{name: sym.Name, enc: "utf-8", target: target{path: q.filePath, pos: sym.Position}})
			}
			q.symbolCancel, q.symbolLoading, q.symbolErr = nil, false, nil
			q.fileLoaded, q.fileSymbols = true, symbols
			a.filterFileSymbols()
			q.refreshView()
			return
		}
		q.symbolErr = errors.New(locales.MsgNoLanguageServerIsConfiguredForThisFile())
		return
	}
	snap, docURI, path := d.buf.Snapshot(), d.uri, d.path
	ctx, cancel := context.WithTimeout(a.wsCtx, 20*time.Second)
	q.symbolCancel, q.symbolLoading = cancel, true
	gen, request, query := a.gen, q.gen, q.query
	_, _, targeted := splitQuickFileSymbol(query)
	unsupported := locales.Catalog.Format(i18n.Locale(), "fileSymbolsUnsupported", nil)
	a.safeGo("app/file_symbols/searchFileSymbols", func() {
		defer cancel()
		var clientStarted bool
		client, err := m.Get(ctx)
		var symbols []quickSymbol
		if err == nil {
			clientStarted = true
			err = m.Sync(ctx, client, docURI, snap)
		}
		rpcErr := false
		if err == nil {
			if provider, ok := client.(interface {
				DocumentSymbols(context.Context, string) ([]lsp.DocumentSymbol, error)
			}); ok {
				var result []lsp.DocumentSymbol
				result, err = provider.DocumentSymbols(ctx, docURI)
				if err != nil {
					rpcErr = true
				}
				for _, symbol := range result {
					symbols = append(symbols, quickSymbol{name: symbol.Name, enc: client.Encoding(), target: target{path: path, pos: symbol.Position}})
				}
			} else {
				err = errors.New(unsupported)
			}
		}
		a.post.Post(func() {
			if a.gen != gen || q.gen != request || !q.open.Peek() || q.query != query || q.filePath != path || !targeted && a.activePath() != path || a.docs[path] != d || d.buf.Version() != snap.Version() || a.serverFor(path) != m {
				return
			}
			if (!clientStarted || !rpcErr) && (err != nil || len(symbols) == 0) && !errors.Is(err, context.Canceled) && staticnav.SupportsLanguage(path) {
				staticSyms := staticnav.ExtractSymbols(path, snapshotLines(snap))
				if len(staticSyms) > 0 || err != nil {
					symbols = nil
					for _, sym := range staticSyms {
						symbols = append(symbols, quickSymbol{name: sym.Name, enc: "utf-8", target: target{path: path, pos: sym.Position}})
					}
					err = nil
				}
			}
			q.symbolCancel, q.symbolLoading, q.symbolErr = nil, false, err
			q.fileLoaded, q.fileSymbols = err == nil, symbols
			a.filterFileSymbols()
			q.refreshView()
		})
	})
}
