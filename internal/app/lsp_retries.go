package app

func (a *App) retryClangd() {
	a.retryServer(a.clangLSP, "clangd")
}

func (a *App) retrySwiftLSP() {
	a.retryServer(a.swiftLSP, "sourcekit-lsp")
}

func (a *App) retryCMake() {
	a.retryServer(a.cmakeLSP, "cmake-language-server")
}
