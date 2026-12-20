package app

import (
	"slices"

	"github.com/egoist/mygo/ui"
	"see/internal/langserver"
)

func (a *App) trustSignal() *ui.Signal[uint64] {
	if a.trustRev == nil {
		a.trustRev = ui.NewSignal(uint64(0))
	}
	return a.trustRev
}

func (a *App) notifyTrustChanged() {
	sig := a.trustSignal()
	sig.Set(sig.Peek() + 1)
}

func (a *App) setTrustAsk(ask bool) {
	a.trustAsk = ask
	a.notifyTrustChanged()
}

func (a *App) requestTrust(after func()) {
	a.trustAsk = true
	a.afterTrust = after
	a.notifyTrustChanged()
}

func (a *App) dismissTrust() {
	a.trustAsk, a.afterTrust = false, nil
	a.trustDismissed = true
	a.notifyTrustChanged()
}

func (a *App) resetTrust() {
	a.trustAsk, a.afterTrust = false, nil
	a.trustDismissed = false
	a.notifyTrustChanged()
}

func (a *App) removeTrust(path string) {
	a.cfg.Trusted = slices.DeleteFunc(a.cfg.Trusted, func(t string) bool { return t == path })
	a.settingsChanged()
	if a.trustChanged != nil {
		a.trustChanged()
	} else {
		a.enforceTrust()
	}
}

func (a *App) enforceTrust() {
	if a.root == "" || a.workspaceTrusted() {
		return
	}
	a.stopGitAutoFetch()
	a.stopLanguageServers()
	a.initLanguageServers()
	a.cancelNav()
	a.invalidateHover()
	a.afterTrust = nil
	a.trustDismissed = false
	a.setTrustAsk(true)
	for _, d := range a.docs {
		d.diagnostics = nil
		d.notifyDiagnostics()
		for _, g := range a.groups() {
			if st := g.eds[d.path]; st != nil && d.buf != nil {
				st.SetDiagnostics(d.buf.Version(), nil)
			}
		}
	}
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
	a.lspState, a.lspErr = langserver.Off, nil
	a.tsState, a.tsErr = langserver.Off, nil
	a.swiftState, a.swiftErr = langserver.Off, nil
	a.clangState, a.clangErr = langserver.Off, nil
	a.cmakeState, a.cmakeErr = langserver.Off, nil
	a.customLSPs, a.customLSPSpecs, a.customCovers, a.customStates = nil, nil, nil, nil
}
