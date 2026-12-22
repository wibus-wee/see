package app

func (a *App) openProject(path string) {
	if a.root != "" && a.host.OpenProjectWindow(path) {
		return
	}
	a.openWorkspace(path)
}
