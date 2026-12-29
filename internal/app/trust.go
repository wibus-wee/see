package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/langserver"
)

func (a *App) trustSignal() *ui.Signal[uint64] {
	if a.trustRev == nil {
		a.trustRev = ui.NewSignal(uint64(0))
	}
	return a.trustRev
}

func (a *App) bumpTrustUI() {
	sig := a.trustSignal()
	sig.Set(sig.Peek() + 1)
}

func (a *App) setTrustAsk(ask bool) {
	a.trustAsk = ask
	a.syncTrustBanner()
	a.bumpTrustUI()
}

// trustLifecycle owns a window's workspace trust transitions, reactive trust
// generation and banner signals, and readiness-gated deferred LSP waits.
type trustLifecycle struct {
	generation    *ui.Signal[uint64]
	bannerVisible *ui.Signal[bool]
	knownTrusted  bool
	waitSeq       uint64
	waitCancel    context.CancelFunc
}

type trustHubEntry struct {
	app    *App
	update func(func())
	alive  func() bool
}

// trustHub broadcasts workspace trust grants and revocations across every open
// project window so sibling windows stay synchronized on banner state and
// language server activation.
type trustHub struct {
	mu      sync.Mutex
	entries []*trustHubEntry
}

func newTrustHub() *trustHub {
	return &trustHub{}
}

func (h *trustHub) register(a *App, update func(func()), alive func() bool) {
	if h == nil || a == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, entry := range h.entries {
		if entry.app == a {
			entry.update = update
			entry.alive = alive
			return
		}
	}
	h.entries = append(h.entries, &trustHubEntry{app: a, update: update, alive: alive})
}

func (h *trustHub) unregister(a *App) {
	if h == nil || a == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.entries = slices.DeleteFunc(h.entries, func(entry *trustHubEntry) bool { return entry.app == a })
}

func (h *trustHub) broadcast(origin *App) {
	if h == nil {
		return
	}
	h.mu.Lock()
	snapshot := slices.Clone(h.entries)
	h.mu.Unlock()
	for _, entry := range snapshot {
		if entry.app == nil || entry.app == origin {
			continue
		}
		if entry.alive != nil && !entry.alive() {
			continue
		}
		target := entry.app
		if entry.update != nil {
			entry.update(func() {
				if entry.alive != nil && !entry.alive() {
					return
				}
				target.syncTrustState()
			})
		} else {
			target.syncTrustState()
		}
	}
}

func (a *App) trustGenSignal() *ui.Signal[uint64] {
	if a.trustState.generation == nil {
		a.trustState.generation = ui.NewSignal(uint64(0))
	}
	return a.trustState.generation
}

func (a *App) trustGeneration() uint64 {
	return a.trustGenSignal().Peek()
}

func (a *App) bumpTrustGeneration() {
	sig := a.trustGenSignal()
	sig.Set(sig.Peek() + 1)
}

func (a *App) trustBannerSignal() *ui.Signal[bool] {
	if a.trustState.bannerVisible == nil {
		a.trustState.bannerVisible = ui.NewSignal(false)
	}
	return a.trustState.bannerVisible
}

func (a *App) trustBannerShown() bool {
	return a.trustAsk && !a.workspaceTrusted()
}

func (a *App) syncTrustBanner() {
	sig := a.trustBannerSignal()
	want := a.trustBannerShown()
	if sig.Peek() != want {
		sig.Set(want)
		a.bumpTrustUI()
	}
}

func (a *App) cancelTrustWait() {
	a.trustState.waitSeq++
	if a.trustState.waitCancel != nil {
		a.trustState.waitCancel()
		a.trustState.waitCancel = nil
	}
}

func (a *App) resetTrustStateForWorkspace() {
	a.cancelTrustWait()
	a.trustAsk, a.afterTrust = false, nil
	a.trustDismissed = false
	a.trustState.knownTrusted = a.workspaceTrusted()
	a.syncMarkdownPreviewTrust()
	a.syncTrustBanner()
	a.bumpTrustUI()
}

// requestTrust opens the window-level trust banner and queues an optional
// non-LSP continuation to run immediately once the user grants trust.
func (a *App) requestTrust(after func()) {
	a.trustAsk = true
	a.afterTrust = after
	a.syncTrustBanner()
	a.bumpTrustUI()
}

// requestTrustForLSP opens the window-level trust banner and queues a
// readiness-gated LSP continuation. Once trust is granted, the coordinator
// waits asynchronously for the document's language server via m.Get(ctx) and
// aborts silently if the buffer, active tab, workspace, or trust state changes
// before the server becomes ready.
func (a *App) requestTrustForLSP(g *group, d *doc, st *editor.State, run func()) {
	if d == nil || d.buf == nil {
		a.requestTrust(nil)
		return
	}
	path := d.path
	version := d.buf.Version()
	gen := a.gen
	a.requestTrust(func() {
		a.dispatchDeferredLSP(g, d, st, path, version, gen, run)
	})
}

func (a *App) dismissTrust() {
	a.cancelTrustWait()
	a.trustAsk, a.afterTrust = false, nil
	a.trustDismissed = true
	a.syncTrustBanner()
	a.bumpTrustUI()
}

func (a *App) deferredLSPValid(g *group, d *doc, st *editor.State, path string, version uint64, gen int) bool {
	if a.wsCtx == nil || a.gen != gen || !a.workspaceTrusted() {
		return false
	}
	if d == nil || d.buf == nil || a.docs[path] != d || d.buf.Version() != version {
		return false
	}
	if g == nil || a.focus != g || g.active != path || g.eds[path] != st {
		return false
	}
	return true
}

func (a *App) dispatchDeferredLSP(g *group, d *doc, st *editor.State, path string, version uint64, gen int, run func()) {
	if run == nil || !a.deferredLSPValid(g, d, st, path, version, gen) {
		return
	}
	m := a.serverFor(path)
	if m == nil {
		return
	}
	if m.Current() != nil {
		run()
		return
	}
	a.cancelTrustWait()
	waitSeq := a.trustState.waitSeq
	trustGen := a.trustGeneration()
	ctx, cancel := context.WithTimeout(a.wsCtx, 20*time.Second)
	a.trustState.waitCancel = cancel
	a.safeGo("app/trust/wait-server", func() {
		defer cancel()
		client, err := m.Get(ctx)
		canceled := ctx.Err() != nil
		a.post.Post(func() {
			if a.trustState.waitSeq == waitSeq {
				a.trustState.waitCancel = nil
			}
			if a.trustState.waitSeq != waitSeq || a.trustGeneration() != trustGen || canceled {
				return
			}
			if !a.deferredLSPValid(g, d, st, path, version, gen) {
				return
			}
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					a.lspFailure(err)
				}
				return
			}
			if client == nil || m.Current() == nil {
				return
			}
			run()
		})
	})
}

func (a *App) notifyTrustChanged() {
	if a.trustHub != nil {
		a.trustHub.broadcast(a)
	} else if a.trustChanged != nil {
		a.trustChanged()
	}
}

// trust records that the user trusts the workspace to run language servers in,
// hot-activates language features in this window, and broadcasts the change to
// sibling windows.
func (a *App) trust() {
	if len(a.workspaceFolders) == 0 {
		a.cfg.Trust(a.root)
	} else {
		for _, folder := range a.workspaceFolders {
			a.cfg.Trust(folder.Path)
		}
	}
	a.saveConfig()
	a.applyTrustGranted(true)
	a.notifyTrustChanged()
}

func (a *App) applyTrustGranted(runContinuation bool) {
	a.trustState.knownTrusted = true
	a.trustAsk = false
	a.trustDismissed = false
	a.syncMarkdownPreviewTrust()
	a.bumpTrustGeneration()
	a.syncTrustBanner()
	a.bumpTrustUI()
	if a.lsp == nil {
		a.initLanguageServers()
	}
	a.openServerDocuments(nil)
	if a.navigator.Get() == navProblems {
		a.startProjectDiagnostics()
	}
	a.problems.refreshView()
	if !mobileUI && watchFiles != nil && (a.cfg == nil || a.cfg.Modules.GitEnabled()) {
		a.startGitAutoFetch()
		a.refreshGit()
	}
	if prProactiveFetch() && a.prNavEnabled() {
		a.refreshPullRequestsIfStale(false)
	} else {
		a.bumpPRNav()
	}
	a.refreshOutline()
	a.resetInspectorForTrustChange()
	if a.rightSidebarOpen() {
		a.followInspector()
	}
	a.syncOpenTabFeaturesOnTrust()
	if runContinuation {
		if fn := a.afterTrust; fn != nil {
			a.afterTrust = nil
			fn()
		}
	} else {
		a.afterTrust = nil
	}
}

func (a *App) syncOpenTabFeaturesOnTrust() {
	for _, g := range a.groups() {
		for path, st := range g.eds {
			if st == nil {
				continue
			}
			if d := a.docs[path]; d != nil {
				a.syncDocumentLinks(d, st)
				a.syncFoldingRanges(d, st)
			}
		}
	}
}

// syncTrustState reconciles a window with the shared config's trust entries
// after another window grants or revokes trust.
func (a *App) syncTrustState() {
	if a.root == "" {
		return
	}
	if a.workspaceTrusted() {
		if !a.trustState.knownTrusted || a.trustAsk {
			a.applyTrustGranted(false)
		}
		return
	}
	a.enforceTrust()
}

func (a *App) removeTrust(path string) {
	a.cfg.RevokeTrust(path)
	a.settingsChanged()
	if a.trustHub != nil {
		a.enforceTrust()
		a.trustHub.broadcast(a)
	} else if a.trustChanged != nil {
		a.trustChanged()
	} else {
		a.enforceTrust()
	}
}

func (a *App) enforceTrust() {
	if a.root == "" || a.workspaceTrusted() {
		return
	}
	a.trustState.knownTrusted = false
	a.cancelTrustWait()
	a.stopGitAutoFetch()
	a.clearGitHubClient()
	a.cancelAllPRReviewTabs()
	a.taskCoordinator.resetForBoundary(a.taskList)
	a.stopLanguageServers()
	a.initLanguageServers()
	a.cancelNav()
	a.invalidateHover()
	a.afterTrust = nil
	a.trustDismissed = false
	a.trustAsk = true
	a.problems.started = false
	a.problems.starting = 0
	a.problems.disk = nil
	a.problems.refreshView()
	for _, d := range a.docs {
		d.diagnostics = nil
		d.diagnosticServer = nil
		d.diagnosticClient = nil
		d.notifyDiagnostics()
		a.clearFoldingRanges(d)
		a.clearInlayHints(d)
		if d.linkSeq > 0 {
			a.clearDocumentLinks(d)
		}
		for _, g := range a.groups() {
			if st := g.eds[d.path]; st != nil && d.buf != nil {
				st.SetDiagnostics(d.buf.Version(), nil)
			}
		}
	}
	a.syncMarkdownPreviewTrust()
	a.bumpTrustGeneration()
	a.resetInspectorForTrustChange()
	a.refreshOutline()
	a.syncTrustBanner()
	a.bumpTrustUI()
}

func (a *App) stopLanguageServers() {
	a.serverEpoch++
	a.tsEpoch++
	for _, m := range []*langserver.Server{a.lsp, a.tsLSP, a.clangLSP, a.swiftLSP, a.cmakeLSP} {
		if m != nil {
			m.Stop()
		}
	}
	for _, m := range a.customLSPs {
		m.Stop()
	}
	a.lsp, a.tsLSP, a.clangLSP, a.swiftLSP, a.cmakeLSP = nil, nil, nil, nil, nil
	a.serverEpochs = nil
	a.lspState, a.lspErr = langserver.Off, nil
	a.tsState, a.tsErr = langserver.Off, nil
	a.swiftState, a.swiftErr = langserver.Off, nil
	a.clangState, a.clangErr = langserver.Off, nil
	a.cmakeState, a.cmakeErr = langserver.Off, nil
	a.customLSPs, a.customLSPSpecs, a.customCovers, a.customStates = nil, nil, nil, nil
	a.bumpActivity()
}
