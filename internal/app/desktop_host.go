package app

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"see/internal/cli"
	"see/internal/config"
	"see/internal/ipc"
	"see/internal/platform"
	"see/internal/safego"
	"see/internal/shellpath"
	"see/internal/workspace"
	"see/locales"
)

// welcomeWindow is the narrow interface desktopHost needs for the welcome
// window (implemented by *mygo.Window and test fakes).
type welcomeWindow interface {
	window
	Focus()
	SetTitle(string)
}

type destroyableWindow interface {
	Destroy()
}

// desktopHost coordinates desktop window lifecycle, menus, system-open
// events, second-instance/IPC routing, and graceful quit/teardown.
type desktopHost struct {
	app         *App
	cfg         *config.Config
	appName     string
	waitCoord   *WaitCoordinator
	crashRT     *crashRuntime
	trustHub    *trustHub
	wins        *windows
	primary     *projectWindow
	welcome     welcomeWindow
	projects    []*projectWindow
	active      *projectWindow
	newInstance bool
	goos        string

	ready          bool
	menuReady      bool
	quitting       bool
	quitApproved   bool
	mergeAvailable bool
	mergeKnown     bool
	forceNewWindow bool
	pendingOpen    []string

	// Adapter hooks for native window creation, menu application, and quit
	// orchestration, overridden in headless unit tests.
	createChildWindow func(p *projectWindow, path string) projectWindowHost
	applyMenu         func(current *projectWindow, canMerge bool)
	requestQuit       func()
	approveQuit       func(projects []*projectWindow, done func())
}

func newDesktopHost(a *App, cfg *config.Config, name string, waitCoord *WaitCoordinator, crashRT *crashRuntime, newInstance bool) *desktopHost {
	h := &desktopHost{
		app:         a,
		cfg:         cfg,
		appName:     name,
		waitCoord:   waitCoord,
		crashRT:     crashRT,
		trustHub:    newTrustHub(),
		wins:        &windows{a: a},
		newInstance: newInstance,
		goos:        runtime.GOOS,
	}
	h.createChildWindow = h.defaultCreateChildWindow
	h.applyMenu = h.defaultApplyMenu
	h.requestQuit = mygo.App.Quit
	h.approveQuit = approveProjectQuit

	a.editorPrefsChanged = h.refreshEditorPrefs
	a.vibrancyChanged = h.refreshVibrancy
	a.gitDiscoveryChanged = h.refreshGitDiscovery
	a.configReloaded = h.refreshConfigReload
	a.themeChanged = h.refreshTheme
	return h
}

func (h *desktopHost) refreshEditorPrefs() {
	applyEditorPrefsToProjects(h.projects)
}

func (h *desktopHost) refreshVibrancy() {
	applyVibrancyToProjects(h.projects, h.cfg)
}

func (h *desktopHost) refreshGitDiscovery() {
	for _, p := range h.projects {
		if p.win != nil && !p.win.IsDestroyed() {
			p.app.refreshGitDiscovery()
		}
	}
}

func (h *desktopHost) refreshConfigReload(diff configReloadDiff) {
	broadcastConfigReloadToProjects(h.projects, diff)
}

func (h *desktopHost) refreshTheme() {
	reloadThemeInProjects(h.projects)
}

func (h *desktopHost) refreshTrust() {
	h.trustHub.broadcast(nil)
}

func (h *desktopHost) refreshWakaTime() {
	h.app.post.Post(func() {
		// On the UI thread now, where projects can be read; every
		// project window redraws through its own scheduler.
		for _, p := range h.projects {
			p.app.post.Post(func() {})
		}
	})
}

func (h *desktopHost) refreshSettingsAfterShellPath() {
	for _, project := range h.projects {
		project.app.host.RefreshSettings()
	}
}

func (h *desktopHost) quit() {
	if h.requestQuit != nil {
		h.requestQuit()
	}
}

func (h *desktopHost) activate(p *projectWindow) {
	h.active = p
	if h.menuReady {
		h.setMenu()
	}
}

func (h *desktopHost) refreshMenuAfterWindowMove() {
	if !h.menuReady {
		return
	}
	canMerge := canMergeProjectWindows(h.projects, h.active)
	if h.mergeKnown && h.mergeAvailable == canMerge {
		return
	}
	h.setMenu()
}

func (h *desktopHost) revealOpenFile(requester *App, path string) bool {
	path = workspace.DocPath("", "", path)
	for _, p := range h.projects {
		if p.app == requester || p.app.root != "" || standaloneDocForPath(p.app, path) == nil || (p.win != nil && p.win.IsDestroyed()) {
			continue
		}
		p.win.Show()
		p.win.Focus()
		h.activate(p)
		return true
	}
	return false
}

func (h *desktopHost) createProject(path string) {
	h.openProject(path)
}

func (h *desktopHost) openProject(path string) *projectWindow {
	h.app.showWelcome.Set(false)
	h.wins.sync()
	if path != "" && !h.forceNewWindow {
		if h.app.multiRootWorkspacesEnabled() && strings.EqualFold(filepath.Ext(path), ".code-workspace") {
			if identity, err := filepath.Abs(path); err == nil {
				for _, p := range h.projects {
					if p.app.workspaceID == filepath.Clean(identity) {
						p.win.Show()
						p.win.Focus()
						return p
					}
				}
			}
		} else if root, err := workspace.CanonicalRoot(path); err == nil {
			for _, p := range h.projects {
				if p.app.root == root {
					p.win.Show()
					p.win.Focus()
					return p
				}
			}
		}
	}
	child := newApp(h.cfg)
	child.waitCoord = h.waitCoord
	child.ipcServer = h.app.ipcServer
	child.ipcEndpoint = h.app.ipcEndpoint
	child.attachDefaultLogSink()
	child.wakaTime = h.app.wakaTime
	child.trustHub = h.trustHub
	child.trustChanged = h.app.trustChanged
	child.editorPrefsChanged = h.refreshEditorPrefs
	child.gitDiscoveryChanged = h.refreshGitDiscovery
	child.vibrancyChanged = h.refreshVibrancy
	child.configReloaded = h.refreshConfigReload
	child.themeChanged = h.refreshTheme
	child.ownsStandaloneSession = false
	child.version = h.app.version
	child.hasWelcome = true
	child.showWelcome.Set(path == "")

	p := &projectWindow{app: child}
	p.win = h.createChildWindow(p, path)
	h.projects = append(h.projects, p)
	h.trustHub.register(child, func(fn func()) { p.win.Update(fn) }, func() bool { return !p.win.IsDestroyed() })
	h.activate(p)
	if path != "" {
		child.openWorkspace(path)
	}
	p.win.Show()
	p.win.Focus()
	return p
}

func (h *desktopHost) defaultCreateChildWindow(p *projectWindow, path string) projectWindowHost {
	child := p.app
	width, height := config.DefaultWindowWidth, config.DefaultWindowHeight
	if path == "" {
		width, height = welcomeWidth, welcomeHeight
	}
	childWin := mygo.NewWindow(mygo.WindowOptions{
		Page:  mygo.PageOptions{DevTools: mygo.DevToolsDisabled},
		Title: h.appName, Width: width, Height: height, MinWidth: 480, MinHeight: 320,
		TitleBarStyle: mygo.TitleBarHidden, TitleBarHeight: toolbarHeight,
		TrafficLightPosition: &mygo.Point{X: 20, Y: (toolbarHeight - trafficLightSize) / 2},
		Vibrancy:             mygo.VibrancySidebar, Content: ui.View(child.view),
	})
	childWin.SetVibrancy(projectWindowVibrancy(h.cfg))
	configureProjectWindowTabs(childWin)
	child.post.set(platform.SchedulerFunc(func(fn func()) { childWin.Update(fn) }))
	host := newWindowHost(child, childWin)
	host.own, host.welcomeSized = true, path == ""
	if host.welcomeSized {
		childWin.SetResizable(false)
		childWin.SetMinimizable(false)
		childWin.SetMaximizable(false)
	}
	host.createProject = h.createProject
	host.revealOpenFile = func(path string) bool { return h.revealOpenFile(child, path) }
	host.setMenu = func() {
		if h.menuReady {
			h.setMenu()
		}
	}
	child.host = host
	childWin.OnResize(func() {
		childWin.Update(func() {
			if !childWin.IsMaximized() && !childWin.IsFullScreen() {
				width, height := childWin.Size()
				child.resizedWorkspace(width, height)
			}
		})
	})
	childWin.OnFocus(func() { h.activate(p); child.clearNotifyIncoming() })
	childWin.OnMove(h.refreshMenuAfterWindowMove)
	childWin.OnClose(func(e *mygo.CloseEvent) {
		if h.quitting {
			return
		}
		e.PreventDefault()
		childWin.Update(func() { h.closeChildWindow(p) })
	})
	return childWin
}

func (h *desktopHost) closeChildWindow(p *projectWindow) {
	if p == nil {
		return
	}
	child := p.app
	var closeProject func()
	closeProject = func() {
		if child.guardDirtyAll(closeProject) {
			return
		}
		child.closeWorkspace()
		h.waitCoord.ReleaseApp(child)
		child.closeLogs()
		h.trustHub.unregister(child)
		if child.removeRecentHook != nil {
			child.removeRecentHook()
			child.removeRecentHook = nil
		}
		h.projects = slices.DeleteFunc(h.projects, func(item *projectWindow) bool { return item == p })
		child.host.CloseSettings()
		if d, ok := p.win.(destroyableWindow); ok {
			d.Destroy()
		}
		if h.active == p {
			h.activate(h.primary)
		} else if h.menuReady {
			h.setMenu()
		}
		if len(h.projects) == 1 && h.app.root == "" {
			h.wins.reopen()
		}
	}
	closeProject()
}

func (h *desktopHost) closePrimaryWindow() {
	if len(h.projects) <= 1 {
		h.wins.closeMain()
		if h.menuReady {
			h.setMenu()
		}
		return
	}
	var closePrimary func()
	closePrimary = func() {
		if h.app.guardDirtyAll(closePrimary) {
			return
		}
		h.app.closeWorkspace()
		h.app.showWelcome.Set(false)
		h.wins.sync()
		if h.active == h.primary && len(h.projects) > 1 {
			h.activate(h.projects[1])
		} else if h.menuReady {
			h.setMenu()
		}
	}
	closePrimary()
}

func (h *desktopHost) closeWelcomeWindow() {
	if h.wins.closeWelcome(h.goos == "darwin" || len(h.projects) > 1) {
		h.quit()
	}
}

// onOpenFile handles files and folders opened with the application, as by a
// drop on its Dock icon: they wait for the windows to exist when the app starts
// with one, and open in the windows that fit them after.
func (h *desktopHost) onOpenFile(path string) {
	if !h.ready {
		h.pendingOpen = append(h.pendingOpen, path)
		return
	}
	h.primary.win.Update(func() { h.openPath(path) })
}

func (h *desktopHost) drainPendingOpen() {
	h.ready = true
	// What the app was launched with may have arrived before its
	// windows did.
	for _, path := range h.pendingOpen {
		h.openPath(path)
	}
	h.pendingOpen = nil
}

// openPath opens what the system hands the app, as a file or folder
// dropped on its Dock icon: in the window that has it open, else a
// folder in the first window while it has no folder, else a window
// of its own. A file opens as a file, not as its folder.
func (h *desktopHost) openPath(path string) {
	if p := projectHolding(h.projects, path); p != nil {
		p.app.revealCLIPath(path)
		h.wins.sync()
		p.win.Show()
		p.win.Focus()
		p.win.Update(func() {}) // draws the file
		return
	}
	if h.app.multiRootWorkspacesEnabled() && strings.EqualFold(filepath.Ext(path), ".code-workspace") {
		if h.app.root == "" {
			h.app.openWorkspace(path)
			h.wins.sync()
			h.primary.win.Focus()
		} else {
			h.openProject(path)
		}
		return
	}
	if fi, err := os.Stat(path); err == nil && fi.IsDir() {
		if h.app.root == "" {
			h.app.openWorkspace(path)
			h.wins.sync()
			h.primary.win.Focus()
			return
		}
		h.openProject(path)
		return
	}
	// A file, in the first window: folderless while it has no
	// folder, a tab of its own otherwise.
	h.app.showWelcome.Set(false)
	h.app.openFile(path, nil)
	h.wins.sync()
	h.primary.win.Show()
	h.primary.win.Focus()
	h.primary.win.Update(func() {})
}

// handleSecondInstance handles `see` while See runs: the path goes to the
// window that has it open, else to the first window while it has no folder,
// else to a window of its own.
func (h *desktopHost) handleSecondInstance(args []string, wd string) {
	req, ok := cli.OpenRequest(args, wd)
	if !ok {
		h.primary.win.Update(h.wins.reopen)
		return
	}
	h.primary.win.Update(func() {
		h.routeSecondInstance(req)
	})
}

func (h *desktopHost) routeSecondInstance(req cli.Request) {
	switch {
	case req.Diff[0] != "", req.Stdin, req.Merge[0] != "", len(req.Targets) > 1, req.AddFolder:
		// Diffs, merges, stdin, folder additions, or multi-targets
		p := h.primary
		if req.NewWindow || (!req.AddFolder && req.Diff[0] == "" && !req.Stdin && req.Merge[0] == "" && h.app.root != "") {
			p = h.openProject("")
		}
		p.app.revealRequest(req)
		h.wins.sync()
		p.win.Show()
		p.win.Focus()
		p.win.Update(func() {})
		return
	}
	path := req.Path
	if h.app.multiRootWorkspacesEnabled() && strings.EqualFold(filepath.Ext(path), ".code-workspace") {
		h.forceNewWindow = req.NewWindow
		p := h.openProject(path)
		h.forceNewWindow = false
		h.wins.sync()
		p.win.Show()
		p.win.Focus()
		return
	}
	if p := projectHolding(h.projects, path); p != nil && !req.NewWindow {
		p.app.revealCLIPath(path)
		h.wins.sync()
		p.win.Show()
		p.win.Focus()
		p.win.Update(func() {}) // draws the file
		return
	}
	if h.app.root == "" && !req.NewWindow {
		h.app.openCLIPath(path)
		h.wins.sync()
		h.primary.win.Focus()
		return
	}
	dir, file := cli.Split(path)
	h.forceNewWindow = req.NewWindow
	p := h.openProject(dir)
	h.forceNewWindow = false
	if file != "" {
		p.app.revealCLIPath(file)
		p.win.Update(func() {})
	}
}

func (h *desktopHost) handleIPCOpen(sessionID string, payload ipc.OpenPayload) error {
	ipcReq := cli.FromIPCPayload(payload, "")
	h.primary.win.Update(func() {
		routeIPCRequest(ipcRouteContext{
			projects:  h.projects,
			primary:   h.primary,
			active:    h.active,
			waitCoord: h.waitCoord,
			openProject: func(path string, forceNew bool) *projectWindow {
				h.forceNewWindow = forceNew
				p := h.openProject(path)
				h.forceNewWindow = false
				return p
			},
			syncWins: h.wins.sync,
		}, sessionID, ipcReq)
	})
	return nil
}

func (h *desktopHost) openInitialSession(args []string) {
	// A folder on the command line, else the welcome window, or the
	// last folder when the user asked for it at launch.
	h.app.showWelcome.Set(true) // until a folder opens
	defer h.wins.sync()
	req, fromCLI := cli.OpenRequest(args, "")
	switch {
	case fromCLI && req.Wait && req.IsEmpty():
		// Cold-start --wait bootstrap: keep the window quiet until the CLI
		// delivers its OpenPayload over the IPC endpoint.
		h.app.showWelcome.Set(false)
	case fromCLI && (req.Diff[0] != "" || req.Stdin || req.Merge[0] != "" || len(req.Targets) > 0 || req.AddFolder):
		h.app.openRequest(req)
	case fromCLI:
		h.app.openCLIPath(req.Path)
	case h.cfg.LastWorkspace != "" && h.cfg.ReopenLast:
		if _, err := os.Stat(h.cfg.LastWorkspace); err != nil {
			h.app.welcomeNote.Set("The last folder, " + h.cfg.LastWorkspace + ", is no longer there.")
			h.app.restoreSession()
			if len(h.app.docs) != 0 {
				h.app.showWelcome.Set(false)
			}
		} else {
			h.app.openWorkspace(h.cfg.LastWorkspace)
		}
	default:
		h.app.restoreSession()
		if len(h.app.docs) != 0 {
			h.app.showWelcome.Set(false)
		}
	}
}

// setMenu rebuilds the menu bar as the recent folders and the appearance
// change, since its items show them.
func (h *desktopHost) setMenu() {
	current := h.active
	if current == nil {
		current = h.primary
	}
	canMerge := canMergeProjectWindows(h.projects, h.active)
	h.mergeAvailable, h.mergeKnown = canMerge, true
	if h.applyMenu != nil {
		h.applyMenu(current, canMerge)
	}
}

func (h *desktopHost) defaultApplyMenu(current *projectWindow, canMerge bool) {
	currentApp, currentWin := current.app, current.win
	mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
		appMenu(currentApp), currentApp.fileMenu(currentWin.Update), {Role: mygo.RoleEditMenu},
		{Label: commandLabel("selection.menu"), Submenu: currentApp.selectionMenu(currentWin.Update)},
		{Label: commandLabel("transform.menu"), Submenu: currentApp.transformMenu(currentWin.Update)},
		{Label: locales.Editor(), Submenu: []*mygo.MenuItem{{Label: quickHelpText("navigate"), Submenu: []*mygo.MenuItem{{
			Label: commandLabel("help.quick"), Accelerator: "Alt+CmdOrCtrl+K",
			Click: func(*mygo.MenuItem, *mygo.Window) { currentWin.Update(currentApp.showQuickHelpAtCaret) },
		}}}, {Label: commandLabel("change.discard"), Disabled: !currentApp.canDiscardChange(),
			Click: func(*mygo.MenuItem, *mygo.Window) { currentWin.Update(currentApp.discardChange) },
		}, mygo.Separator(), {
			Label: commandLabel("editor.showInvisibles"), Type: mygo.MenuItemCheckbox, Checked: currentApp.cfg.ShowInvisibles,
			Click: func(*mygo.MenuItem, *mygo.Window) { currentWin.Update(currentApp.toggleInvisibles) },
		}}},
		{Label: locales.View(), Submenu: append(append([]*mygo.MenuItem{
			{Label: locales.CommandPalette(), Click: func(*mygo.MenuItem, *mygo.Window) { currentWin.Update(currentApp.openPalette) }},
			{Label: locales.EditorFontSize(), Submenu: currentApp.editorFontSizeMenu(currentWin.Update)},
		}, currentApp.navigationMenuItems(currentWin.Update)...), []*mygo.MenuItem{
			{Label: locales.Appearance(), Submenu: appearanceMenu(currentApp)},
			{Label: commandLabel("editor.toggleReaderMode"), Click: func(*mygo.MenuItem, *mygo.Window) {
				currentWin.Update(func() { currentApp.cfg.HideDocComments = !currentApp.cfg.HideDocComments; currentApp.settingsChanged() })
			}},
			{Label: locales.Folding(), Submenu: currentApp.foldingMenu(currentWin.Update)},
		}...)}, projectWindowMenu(h.goos, canMerge, func() {
			mergeProjectWindows(h.projects, h.active)
			if h.menuReady {
				h.setMenu()
			}
		}),
	}))
	mygo.App.Dock.SetMenu(mygo.NewMenu(dockRecentItems(h.cfg.Recent, func(path string) {
		h.primary.win.Update(func() {
			if _, err := workspace.CanonicalRoot(path); err != nil {
				h.app.openWorkspace(path)
				h.app.showWelcome.Set(true)
				h.wins.sync()
				if h.welcome != nil {
					h.welcome.Focus()
				}
				return
			}
			h.openPath(path)
		})
	})))
}

func (h *desktopHost) onLocaleChanged(string) {
	h.setMenu()
	if h.welcome != nil {
		h.welcome.SetTitle(locales.MsgWelcomeToSee())
	}
	for _, project := range h.projects {
		project.app.quick.ranked = "\x00"
	}
}

func (h *desktopHost) handleBeforeQuit(e *mygo.QuitEvent) {
	if !h.quitApproved {
		for _, project := range h.projects {
			if project.app.hasUnsaved() {
				e.PreventDefault()
				h.approveQuit(append([]*projectWindow(nil), h.projects...), func() {
					h.quitApproved = true
					h.quit()
				})
				return
			}
		}
	}
	h.quitApproved = false
	h.quitting = true
}

func (h *desktopHost) handleWillQuit(*mygo.QuitEvent) {
	if h.app.wakaTime != nil {
		h.app.wakaTime.configure("")
	}
	h.waitCoord.CompleteAll(0)
	saveProjectsOnQuit(h.projects)
	for _, p := range h.projects {
		p.app.stopGitAutoFetch()
		if p.app.configWatchCancel != nil {
			p.app.configWatchCancel()
		}
		if p.app.themeWatchCancel != nil {
			p.app.themeWatchCancel()
		}
		if p.app.wsCancel != nil {
			p.app.wsCancel()
		}
		p.app.taskCoordinator.stopAndWait(2 * time.Second)
		p.app.closeTerminals()
		if p.app.lsp != nil {
			p.app.lsp.StopWait(2 * time.Second)
		}
		if p.app.cmakeLSP != nil {
			p.app.cmakeLSP.StopWait(2 * time.Second)
		}
		if p.app.clangLSP != nil {
			p.app.clangLSP.StopWait(2 * time.Second)
		}
		if p.app.swiftLSP != nil {
			p.app.swiftLSP.StopWait(2 * time.Second)
		}
		if p.app.tsLSP != nil {
			p.app.tsLSP.StopWait(2 * time.Second)
		}
		for _, m := range p.app.customLSPs {
			if m != nil {
				m.StopWait(2 * time.Second)
			}
		}
		p.app.closeLogs()
	}
	if srv := h.app.ipcServer; srv != nil {
		srv.WaitFlushed(500 * time.Millisecond)
		_ = srv.Close()
	}
	for _, p := range h.projects {
		p.app.ipcServer = nil
	}
}

func (h *desktopHost) onReady() {
	a := h.app
	a.version = mygo.App.Version()
	h.crashRT.setVersion(a.version)
	a.wakaTime = &wakaTimeIntegration{editorVersion: a.version}
	// A validation finishing off the UI thread redraws the windows so
	// the settings pane shows the answer it waited for. The integration's
	// goroutine cannot touch projects directly, so it hands the redraw to
	// the main window's scheduler first; a post redraws its window, and
	// the settings pane reads the integration when it rebuilds.
	a.wakaTime.notify = h.refreshWakaTime
	a.wakaTime.configure(h.cfg.WakaTimeKey())

	win := mygo.NewWindow(mygo.WindowOptions{
		Page:      mygo.PageOptions{DevTools: mygo.DevToolsDisabled},
		Title:     h.appName,
		Width:     config.DefaultWindowWidth,
		Height:    config.DefaultWindowHeight,
		MinWidth:  480,
		MinHeight: 320,
		// The toolbar shares a line with the window controls, and the
		// navigator can show the desktop's material through it, as
		// Xcode's: macOS's sidebar material, Mica on Windows 11, and
		// a plain background on Linux, which has none. A compact bar:
		// macOS's inset style would add a toolbar 52 points high, so
		// the controls are placed in the middle of ours instead.
		TitleBarStyle:        mygo.TitleBarHidden,
		TitleBarHeight:       toolbarHeight,
		TrafficLightPosition: &mygo.Point{X: 20, Y: (toolbarHeight - trafficLightSize) / 2},
		// On Windows a material can change only in a window created with
		// one; the configured material is applied before the window shows.
		Vibrancy: mygo.VibrancySidebar,
		Hidden:   true, // until a folder opens (windows.sync)
		Content:  ui.View(func() { a.view(); ui.Effect(h.wins.sync) }),
	})
	win.SetVibrancy(projectWindowVibrancy(h.cfg))
	configureProjectWindowTabs(win)

	// The welcome window, as Xcode's: of its own, of one size, its
	// buttons over its left side.
	var welcome *mygo.Window
	welcome = mygo.NewWindow(mygo.WindowOptions{
		Title:           locales.MsgWelcomeToSee(),
		Width:           welcomeWidth,
		Height:          welcomeHeight,
		DisableResize:   true,
		DisableMinimize: true,
		DisableMaximize: true,
		TitleBarStyle:   mygo.TitleBarHiddenInset,
		Hidden:          true,
		Content: ui.View(func() {
			ui.Shortcut(ui.Cmd, ui.KeyW, func() {
				welcome.Close() // as its close button
			})
			a.welcomeView()
			ui.Effect(h.wins.sync)
		}),
	})

	h.wins.main, h.wins.welcome = win, welcome
	h.welcome = welcome
	primary := &projectWindow{app: a, win: win}
	h.primary = primary
	h.projects = append(h.projects, primary)
	h.active = primary

	h.trustHub.register(a, func(fn func()) { win.Update(fn) }, func() bool { return !win.IsDestroyed() })
	a.trustHub = h.trustHub
	a.trustChanged = h.refreshTrust

	win.OnFocus(func() { h.activate(primary); a.clearNotifyIncoming() })
	win.OnMove(h.refreshMenuAfterWindowMove)
	welcome.OnFocus(func() { h.activate(primary); a.clearNotifyIncoming() })

	host := newWindowHost(a, win)
	host.wins, host.welcome = h.wins, welcome
	host.createProject = h.createProject
	host.revealOpenFile = func(path string) bool { return h.revealOpenFile(a, path) }
	a.host = host

	h.drainPendingOpen()

	a.post.set(platform.SchedulerFunc(func(fn func()) { win.Update(func() { fn(); h.wins.sync() }) }))
	if ready := shellpath.Ready(); ready != nil {
		safego.Go("app/main/Main", func() {
			<-ready
			win.Update(h.refreshSettingsAfterShellPath)
		})
	}
	win.OnResize(func() {
		win.Update(func() {
			if !win.IsMaximized() && !win.IsFullScreen() {
				width, height := win.Size()
				a.resizedWorkspace(width, height)
			}
		})
	})
	// Closing either window hides it, unless the app is quitting: the
	// main window's closes the folder and goes back to the welcome
	// window, and the welcome window's leaves the app running, as
	// Xcode does, on macOS; elsewhere, with no Dock to come back
	// from, the app quits with no folder open.
	win.OnClose(func(e *mygo.CloseEvent) {
		if !h.quitting {
			e.PreventDefault()
			win.Update(h.closePrimaryWindow)
		}
	})
	welcome.OnClose(func(e *mygo.CloseEvent) {
		if !h.quitting {
			e.PreventDefault()
			win.Update(h.closeWelcomeWindow)
		}
	})
	mygo.App.OnSecondInstance(h.handleSecondInstance)
	mygo.App.OnActivate(func(visible bool) {
		if !visible {
			win.Update(h.wins.reopen)
		}
	})

	h.menuReady = true
	mygo.App.OnLocaleChanged(h.onLocaleChanged)
	h.cfg.SetRecentHook(h.setMenu)
	host.setMenu = h.setMenu
	h.setMenu()

	a.startConfigWatch()
	a.startThemeWatch()
	if h.newInstance && os.Getenv(ipc.EnvEndpoint) == "" {
		a.startIsolatedIPCServer(h.handleIPCOpen)
	} else {
		a.startIPCServer(h.handleIPCOpen)
	}

	defer h.wins.sync()
	h.openInitialSession(os.Args[1:])
	a.runStartupReleaseLifecycle()
}
