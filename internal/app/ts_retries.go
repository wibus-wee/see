package app

import (
	"see/internal/langserver"
	"see/internal/languages"
)

func (a *App) retryTypeScriptLSP() {
	a.retryServer(a.tsLSP, "tsrs")
}

func (a *App) resetTypeScriptServer() {
	defer a.bumpActivity()
	a.tsEpoch++
	a.tsState, a.tsErr = langserver.Off, nil
	a.tsLSP = nil
	if a.root == "" {
		return
	}
	gen, epoch := a.gen, a.tsEpoch
	a.tsLSP = languages.NewTypeScriptServer(a.root, lspWorkspaceFolders(a.workspaceFolders), languages.StartTypeScript(a.serverLog("tsrs")), func(s langserver.State, err error) {
		a.post.Post(func() {
			if a.gen == gen && a.tsEpoch == epoch {
				a.onServerState(a.tsLSP, "tsrs", s, err, true)
			}
		})
	}, a.diagnosticsHandler(gen), a.serverLog("tsrs"))
	a.serverEpochSignal(a.tsLSP)
	a.wireApplyEdit(a.tsLSP)
}
