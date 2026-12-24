package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/langserver"
)

// serverEpochSignal returns the monotonic lifecycle epoch signal for m,
// creating it lazily when m is non-nil.
func (a *App) serverEpochSignal(m *langserver.Server) *ui.Signal[uint64] {
	if m == nil {
		return nil
	}
	if a.serverEpochs == nil {
		a.serverEpochs = map[*langserver.Server]*ui.Signal[uint64]{}
	}
	sig := a.serverEpochs[m]
	if sig == nil {
		sig = ui.NewSignal(uint64(0))
		a.serverEpochs[m] = sig
	}
	return sig
}

// serverEpochValue reads m's lifecycle epoch reactively inside a ui.Effect or ui.Watch.
func (a *App) serverEpochValue(m *langserver.Server) uint64 {
	if sig := a.serverEpochSignal(m); sig != nil {
		return sig.Get()
	}
	return 0
}

// serverEpochPeek reads m's lifecycle epoch without creating a reactive subscription.
func (a *App) serverEpochPeek(m *langserver.Server) uint64 {
	if m == nil || a.serverEpochs == nil {
		return 0
	}
	if sig := a.serverEpochs[m]; sig != nil {
		return sig.Peek()
	}
	return 0
}

// bumpServerEpoch increments m's lifecycle epoch signal so all reactive
// annotation effects invalidate cached versions and trigger fresh requests.
func (a *App) bumpServerEpoch(m *langserver.Server) {
	if sig := a.serverEpochSignal(m); sig != nil {
		sig.Set(sig.Peek() + 1)
	}
}

// onServerState is the shared UI-thread coordinator for every language server
// state transition and manual retry.
func (a *App) onServerState(m *langserver.Server, name string, s langserver.State, err error, logState bool) {
	if m == nil {
		return
	}
	switch m {
	case a.lsp:
		a.lspState, a.lspErr = s, err
	case a.tsLSP:
		a.tsState, a.tsErr = s, err
	case a.clangLSP:
		a.clangState, a.clangErr = s, err
	case a.swiftLSP:
		a.swiftState, a.swiftErr = s, err
	case a.cmakeLSP:
		a.cmakeState, a.cmakeErr = s, err
	default:
		idx := a.customIndex(m)
		if idx < 0 {
			return
		}
		if a.customStates == nil {
			a.customStates = map[int]struct {
				state langserver.State
				err   error
			}{}
		}
		a.customStates[idx] = struct {
			state langserver.State
			err   error
		}{s, err}
	}
	if logState {
		a.serverStateLog(name, s, err)
	}
	a.bumpActivity()
	switch s {
	case langserver.Failed:
		a.invalidateHover()
		a.clearServerDiagnostics(m)
	case langserver.Ready:
		if a.hover.cancel == nil && a.quickHelp.request == nil {
			a.invalidateHover()
		} else {
			a.hover.cache = nil
		}
		a.bumpServerEpoch(m)
		a.refreshServerAnnotations(m)
	}
}

// retryServer routes manual retry actions through the shared coordinator.
func (a *App) retryServer(m *langserver.Server, name string) {
	if m == nil {
		return
	}
	a.invalidateHover()
	m.Retry()
	s, err := m.Status()
	a.onServerState(m, name, s, err, false)
	a.bumpServerEpoch(m)
	a.openServerDocuments(m)
}

// clearServerDiagnostics clears open-buffer diagnostics for all documents owned
// by m and refreshes the Problems navigator.
func (a *App) clearServerDiagnostics(m *langserver.Server) {
	for _, d := range a.docs {
		if d == nil {
			continue
		}
		if a.serverFor(d.path) != m && a.diagnosticsServerFor(d.path) != m && d.diagnosticServer != m {
			continue
		}
		d.diagnostics = nil
		d.diagnosticVersion = 0
		d.diagnosticServer = nil
		d.diagnosticClient = nil
		d.notifyDiagnostics()
		bumpGitView(d.blameRevision)
		if d.buf != nil {
			ver := d.buf.Version()
			for _, g := range a.groups() {
				if st := g.eds[d.path]; st != nil {
					st.SetDiagnostics(ver, nil)
				}
			}
		}
	}
	a.problems.refreshView()
}

// refreshServerAnnotations triggers fresh semantic tokens, folding ranges,
// document links, and inlay hints for all open documents owned by m after m
// reaches Ready.
func (a *App) refreshServerAnnotations(m *langserver.Server) {
	if m == nil || !a.workspaceTrusted() || a.wsCtx == nil {
		return
	}
	client := m.Current()
	for _, d := range a.docs {
		if d == nil || d.buf == nil || d.plain || d.lossy || a.serverFor(d.path) != m {
			continue
		}
		if client != nil {
			a.upgradeLanguage(d, m, client)
		}
		if d.semantic != nil {
			d.semantic.refresh(d.buf.Snapshot())
		}
		var firstEd *editor.State
		for _, g := range a.groups() {
			if ed := g.eds[d.path]; ed != nil {
				if firstEd == nil {
					firstEd = ed
				}
				if g.active == d.path && !g.hexPreview[d.path] && !g.markdownPreview[d.path] {
					a.syncInlayHints(d, ed)
				}
			}
		}
		if firstEd != nil {
			a.syncFoldingRanges(d, firstEd)
			a.syncDocumentLinks(d, firstEd)
		}
	}
}

// clearDocAnnotations cancels and clears all LSP annotation lanes for d.
func (a *App) clearDocAnnotations(d *doc) {
	if d == nil {
		return
	}
	a.clearDocumentLinks(d)
	a.clearFoldingRanges(d)
	a.clearInlayHints(d)
}
