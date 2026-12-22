package app

func (a *App) retryClangd() {
	if a.clangLSP != nil {
		a.invalidateHover()
		a.clangLSP.Retry()
		a.clangState, a.clangErr = a.clangLSP.Status()
		a.openServerDocuments(a.clangLSP)
	}
}
func (a *App) retrySwiftLSP() {
	if a.swiftLSP != nil {
		a.invalidateHover()
		a.swiftLSP.Retry()
		a.swiftState, a.swiftErr = a.swiftLSP.Status()
		a.openServerDocuments(a.swiftLSP)
	}
}

func (a *App) retryCMake() {
	if a.cmakeLSP != nil {
		a.invalidateHover()
		a.cmakeLSP.Retry()
		a.cmakeState, a.cmakeErr = a.cmakeLSP.Status()
		a.openServerDocuments(a.cmakeLSP)
	}
}
