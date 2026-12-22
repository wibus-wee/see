package app

import (
	"see/internal/langserver"
	"see/internal/languages"
)

func (a *App) retryTypeScriptLSP() {
	if a.tsLSP != nil {
		a.invalidateHover()
		a.tsLSP.Retry()
		a.tsState, a.tsErr = a.tsLSP.Status()
		a.openServerDocuments(a.tsLSP)
	}
}

func (a *App) resetTypeScriptServer() {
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
				a.tsState, a.tsErr = s, err
				a.serverStateLog("tsrs", s, err)
			}
		})
	}, a.diagnosticsHandler(gen), a.serverLog("tsrs"))
	a.wireApplyEdit(a.tsLSP)
}
