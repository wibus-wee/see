// See is a native source code reader: a file tree, tabs, a code editor and
// Go to Definition through language servers, drawn natively by MyGo's ui,
// with no web view. Phones take the runMobile path.
package app

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"see/internal/cli"
	"see/internal/config"
	"see/internal/datadir"
	"see/internal/ipc"
	"see/internal/safego"
	"see/locales"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/ui"

	"see/internal/platform"
	"see/internal/shellpath"
	"see/internal/uiguard"
	"see/internal/workspace"
)

const gtkUsePortalEnv = "GTK_USE_PORTAL"

func setGTKUsePortalDefault(portalAvailable func() bool) error {
	if _, ok := os.LookupEnv(gtkUsePortalEnv); ok {
		return nil
	}
	if !portalAvailable() {
		return nil
	}
	return os.Setenv(gtkUsePortalEnv, "1")
}

func Main() {
	if args, command := cli.Invocation(os.Args[0], os.Args[1:]); command {
		if err := cli.Run(args, os.Stderr); err != nil {
			fmt.Fprintln(os.Stderr, "see:", err)
			os.Exit(1)
		}
		return
	}
	crashRT, restoreCrashHandler := initCrashLogging("")
	defer restoreCrashHandler()
	defer func() {
		if r := recover(); r != nil {
			handleMainPanic(crashRT, r, debug.Stack())
			os.Exit(1)
		}
	}()
	name := appName()
	mygo.App.SetName(name)
	earlyReq, hasEarlyReq := cli.OpenRequest(os.Args[1:], "")
	newInstance := (hasEarlyReq && earlyReq.NewInstance) || slices.Contains(os.Args[1:], "--new-instance") || slices.Contains(os.Args[1:], "-n")
	// One See at a time, as Xcode: `see` and a second launch hand their
	// folder to the app that runs, which opens it (OnSecondInstance). iOS
	// runs one instance of an app itself.
	if !platform.Mobile && !newInstance && !mygo.App.RequestSingleInstanceLock() {
		return
	}
	if runtime.GOOS == "linux" {
		if err := setGTKUsePortalDefault(gtkPortalFileChooserAvailable); err != nil {
			log.Printf("see: set %s: %v", gtkUsePortalEnv, err)
		}
	}
	if !platform.Mobile {
		shellpath.Start()
		mygo.Use(updater.Plugin)
	}
	cfg := config.Load(config.Path())
	mygo.App.SetLocale(cfg.Language)
	applyIconThemes(cfg)
	a := newApp(cfg)
	waitCoord := NewWaitCoordinator(nil)
	a.waitCoord = waitCoord
	a.attachDefaultLogSink()
	crashRT.setUINotifier(a.notifyWorkerPanic)
	if r, err := datadir.Resolve(); err == nil && r.Portable {
		if hostDir, err := datadir.HostUserConfigDir(); err == nil && datadir.HasHostConfigToImport(r, hostDir) {
			a.portableImportAvailable = true
			a.portableHostConfigDir = hostDir
		}
	}
	if note := configDiagnosticsNote(cfg); note != "" {
		// The configuration degraded: tell the user what was reset rather
		// than silently starting over, and keep it in the log where the
		// welcome screen's note cannot reach.
		for _, diag := range cfg.Diagnostics() {
			log.Printf("see: settings: %s", diag.Error())
		}
		a.welcomeNote.Set(note)
	}
	a.hasWelcome = true
	// Light, dark, or the system's, from the start, on either shell.
	mygo.Theme.SetSource(themeSource(cfg.Appearance))
	if platform.Mobile {
		a.runMobile()
		return
	}
	var (
		win, welcome   *mygo.Window
		wins           = &windows{a: a}
		quitting       bool
		quitApproved   bool
		projects       []*projectWindow
		active         *projectWindow
		varSetMenu     func()
		mergeAvailable bool
		mergeKnown     bool
		createProject  func(string)
		openProject    func(string) *projectWindow
		forceNewWindow bool // openProject skips reusing a window for its folder
		revealOpenFile func(*App, string) bool
		openFromSystem func(string)
		pendingOpen    []string
	)
	refreshEditorPrefs := func() { applyEditorPrefsToProjects(projects) }
	a.editorPrefsChanged = refreshEditorPrefs
	refreshVibrancy := func() { applyVibrancyToProjects(projects, cfg) }
	a.vibrancyChanged = refreshVibrancy
	refreshGitDiscovery := func() {
		for _, p := range projects {
			if p.win != nil && !p.win.IsDestroyed() {
				p.app.refreshGitDiscovery()
			}
		}
	}
	a.gitDiscoveryChanged = refreshGitDiscovery
	refreshConfigReload := func(diff configReloadDiff) { broadcastConfigReloadToProjects(projects, diff) }
	a.configReloaded = refreshConfigReload
	refreshTheme := func() { reloadThemeInProjects(projects) }
	a.themeChanged = refreshTheme
	// Files and folders opened with the application, as by a drop on its
	// Dock icon: they wait for the windows to exist when the app starts
	// with one, and open in the windows that fit them after.
	mygo.App.OnOpenFile(func(path string) {
		if openFromSystem == nil {
			pendingOpen = append(pendingOpen, path)
			return
		}
		openFromSystem(path)
	})
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if !quitApproved {
			for _, project := range projects {
				if project.app.hasUnsaved() {
					e.PreventDefault()
					approveProjectQuit(append([]*projectWindow(nil), projects...), func() { quitApproved = true; mygo.App.Quit() })
					return
				}
			}
		}
		quitApproved = false
		quitting = true
	})
	mygo.App.WhenReady(func() {
		a.version = mygo.App.Version()
		crashRT.setVersion(a.version)
		a.wakaTime = &wakaTimeIntegration{editorVersion: a.version}
		// A validation finishing off the UI thread redraws the windows so
		// the settings pane shows the answer it waited for. The integration's
		// goroutine cannot touch projects directly, so it hands the redraw to
		// the main window's scheduler first; a post redraws its window, and
		// the settings pane reads the integration when it rebuilds.
		a.wakaTime.notify = func() {
			a.post.Post(func() {
				// On the UI thread now, where projects can be read; every
				// project window redraws through its own scheduler.
				for _, p := range projects {
					p.app.post.Post(func() {})
				}
			})
		}
		a.wakaTime.configure(cfg.WakaTimeKey())
		win = mygo.NewWindow(mygo.WindowOptions{
			Page:      mygo.PageOptions{DevTools: mygo.DevToolsDisabled},
			Title:     name,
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
			Content:  ui.View(func() { a.view(); ui.Effect(wins.sync) }),
		})
		win.SetVibrancy(projectWindowVibrancy(cfg))
		configureProjectWindowTabs(win)
		// The welcome window, as Xcode's: of its own, of one size, its
		// buttons over its left side.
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
				ui.Effect(wins.sync)
			}),
		})
		wins.main, wins.welcome = win, welcome
		primary := &projectWindow{app: a, win: win}
		projects = append(projects, primary)
		active = primary
		hub := newTrustHub()
		hub.register(a, func(fn func()) { win.Update(fn) }, func() bool { return !win.IsDestroyed() })
		a.trustHub = hub
		a.trustChanged = func() {
			hub.broadcast(nil)
		}
		activate := func(p *projectWindow) {
			active = p
			if varSetMenu != nil {
				varSetMenu()
			}
		}
		refreshMenuAfterWindowMove := func() {
			if varSetMenu == nil {
				return
			}
			canMerge := canMergeProjectWindows(projects, active)
			if mergeKnown && mergeAvailable == canMerge {
				return
			}
			varSetMenu()
		}
		revealOpenFile = func(requester *App, path string) bool {
			path = workspace.DocPath("", "", path)
			for _, p := range projects {
				if p.app == requester || p.app.root != "" || standaloneDocForPath(p.app, path) == nil || (p.win != nil && p.win.IsDestroyed()) {
					continue
				}
				p.win.Show()
				p.win.Focus()
				activate(p)
				return true
			}
			return false
		}
		win.OnFocus(func() { activate(primary); a.clearNotifyIncoming() })
		win.OnMove(refreshMenuAfterWindowMove)
		welcome.OnFocus(func() { activate(primary); a.clearNotifyIncoming() })
		createProject = func(path string) { openProject(path) }
		openProject = func(path string) *projectWindow {
			a.showWelcome.Set(false)
			wins.sync()
			if path != "" && !forceNewWindow {
				if a.multiRootWorkspacesEnabled() && strings.EqualFold(filepath.Ext(path), ".code-workspace") {
					if identity, err := filepath.Abs(path); err == nil {
						for _, p := range projects {
							if p.app.workspaceID == filepath.Clean(identity) {
								p.win.Show()
								p.win.Focus()
								return p
							}
						}
					}
				} else if root, err := workspace.CanonicalRoot(path); err == nil {
					for _, p := range projects {
						if p.app.root == root {
							p.win.Show()
							p.win.Focus()
							return p
						}
					}
				}
			}
			child := newApp(cfg)
			child.waitCoord = waitCoord
			child.ipcServer = a.ipcServer
			child.ipcEndpoint = a.ipcEndpoint
			child.attachDefaultLogSink()
			child.wakaTime = a.wakaTime
			child.trustHub = hub
			child.trustChanged = a.trustChanged
			child.editorPrefsChanged = refreshEditorPrefs
			child.gitDiscoveryChanged = refreshGitDiscovery
			child.vibrancyChanged = refreshVibrancy
			child.configReloaded = refreshConfigReload
			child.themeChanged = refreshTheme
			child.ownsStandaloneSession = false
			child.version = a.version
			child.hasWelcome = true
			child.showWelcome.Set(path == "")
			width, height := config.DefaultWindowWidth, config.DefaultWindowHeight
			if path == "" {
				width, height = welcomeWidth, welcomeHeight
			}
			var childWin *mygo.Window
			childWin = mygo.NewWindow(mygo.WindowOptions{
				Page:  mygo.PageOptions{DevTools: mygo.DevToolsDisabled},
				Title: name, Width: width, Height: height, MinWidth: 480, MinHeight: 320,
				TitleBarStyle: mygo.TitleBarHidden, TitleBarHeight: toolbarHeight,
				TrafficLightPosition: &mygo.Point{X: 20, Y: (toolbarHeight - trafficLightSize) / 2},
				Vibrancy:             mygo.VibrancySidebar, Content: ui.View(child.view),
			})
			childWin.SetVibrancy(projectWindowVibrancy(cfg))
			configureProjectWindowTabs(childWin)
			p := &projectWindow{app: child, win: childWin}
			projects = append(projects, p)
			hub.register(child, func(fn func()) { childWin.Update(fn) }, func() bool { return !childWin.IsDestroyed() })
			child.post.set(platform.SchedulerFunc(func(fn func()) { childWin.Update(fn) }))
			host := newWindowHost(child, childWin)
			host.own, host.welcomeSized = true, path == ""
			if host.welcomeSized {
				childWin.SetResizable(false)
				childWin.SetMinimizable(false)
				childWin.SetMaximizable(false)
			}
			host.createProject = createProject
			host.revealOpenFile = func(path string) bool { return revealOpenFile(child, path) }
			host.setMenu = func() {
				if varSetMenu != nil {
					varSetMenu()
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
			childWin.OnFocus(func() { activate(p); child.clearNotifyIncoming() })
			childWin.OnMove(refreshMenuAfterWindowMove)
			childWin.OnClose(func(e *mygo.CloseEvent) {
				if quitting {
					return
				}
				e.PreventDefault()
				childWin.Update(func() {
					var closeProject func()
					closeProject = func() {
						if child.guardDirtyAll(closeProject) {
							return
						}
						child.closeWorkspace()
						waitCoord.ReleaseApp(child)
						child.closeLogs()
						hub.unregister(child)
						projects = slices.DeleteFunc(projects, func(item *projectWindow) bool { return item == p })
						child.host.CloseSettings()
						childWin.Destroy()
						if active == p {
							activate(primary)
						} else if varSetMenu != nil {
							varSetMenu()
						}
						if len(projects) == 1 && a.root == "" {
							wins.reopen()
						}
					}
					closeProject()
				})
			})
			activate(p)
			if path != "" {
				child.openWorkspace(path)
			}
			childWin.Show()
			childWin.Focus()
			return p
		}
		host := newWindowHost(a, win)
		host.wins, host.welcome = wins, welcome
		host.createProject = createProject
		host.revealOpenFile = func(path string) bool { return revealOpenFile(a, path) }
		a.host = host

		// openPath opens what the system hands the app, as a file or folder
		// dropped on its Dock icon: in the window that has it open, else a
		// folder in the first window while it has no folder, else a window
		// of its own. A file opens as a file, not as its folder.
		openPath := func(path string) {
			if p := projectHolding(projects, path); p != nil {
				p.app.revealCLIPath(path)
				wins.sync()
				p.win.Show()
				p.win.Focus()
				p.win.Update(func() {}) // draws the file
				return
			}
			if a.multiRootWorkspacesEnabled() && strings.EqualFold(filepath.Ext(path), ".code-workspace") {
				if a.root == "" {
					a.openWorkspace(path)
					wins.sync()
					win.Focus()
				} else {
					openProject(path)
				}
				return
			}
			if fi, err := os.Stat(path); err == nil && fi.IsDir() {
				if a.root == "" {
					a.openWorkspace(path)
					wins.sync()
					win.Focus()
					return
				}
				openProject(path)
				return
			}
			// A file, in the first window: folderless while it has no
			// folder, a tab of its own otherwise.
			a.showWelcome.Set(false)
			a.openFile(path, nil)
			wins.sync()
			win.Show()
			win.Focus()
			win.Update(func() {})
		}
		openFromSystem = func(path string) { win.Update(func() { openPath(path) }) }
		// What the app was launched with may have arrived before its
		// windows did.
		for _, path := range pendingOpen {
			openPath(path)
		}
		pendingOpen = nil

		a.post.set(platform.SchedulerFunc(func(fn func()) { win.Update(func() { fn(); wins.sync() }) }))
		if ready := shellpath.Ready(); ready != nil {
			safego.Go("app/main/Main", func() {
				<-ready
				win.Update(func() {
					for _, project := range projects {
						project.app.host.RefreshSettings()
					}
				})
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
			if !quitting {
				e.PreventDefault()
				win.Update(func() {
					if len(projects) <= 1 {
						wins.closeMain()
						if varSetMenu != nil {
							varSetMenu()
						}
						return
					}
					var closePrimary func()
					closePrimary = func() {
						if a.guardDirtyAll(closePrimary) {
							return
						}
						a.closeWorkspace()
						a.showWelcome.Set(false)
						wins.sync()
						if active == primary && len(projects) > 1 {
							activate(projects[1])
						} else if varSetMenu != nil {
							varSetMenu()
						}
					}
					closePrimary()
				})
			}
		})
		welcome.OnClose(func(e *mygo.CloseEvent) {
			if !quitting {
				e.PreventDefault()
				win.Update(func() {
					if wins.closeWelcome(runtime.GOOS == "darwin" || len(projects) > 1) {
						mygo.App.Quit()
					}
				})
			}
		})
		// `see` while See runs: the path goes to the window that has it
		// open, else to the first window while it has no folder, else to
		// a window of its own.
		mygo.App.OnSecondInstance(func(args []string, wd string) {
			req, ok := cli.OpenRequest(args, wd)
			if !ok {
				win.Update(wins.reopen)
				return
			}
			win.Update(func() {
				switch {
				case req.Diff[0] != "", req.Stdin, req.Merge[0] != "", len(req.Targets) > 1, req.AddFolder:
					// Diffs, merges, stdin, folder additions, or multi-targets
					p := primary
					if req.NewWindow || (!req.AddFolder && req.Diff[0] == "" && !req.Stdin && req.Merge[0] == "" && a.root != "") {
						p = openProject("")
					}
					p.app.revealRequest(req)
					wins.sync()
					p.win.Show()
					p.win.Focus()
					p.win.Update(func() {})
					return
				}
				path := req.Path
				if a.multiRootWorkspacesEnabled() && strings.EqualFold(filepath.Ext(path), ".code-workspace") {
					forceNewWindow = req.NewWindow
					p := openProject(path)
					forceNewWindow = false
					wins.sync()
					p.win.Show()
					p.win.Focus()
					return
				}
				if p := projectHolding(projects, path); p != nil && !req.NewWindow {
					p.app.revealCLIPath(path)
					wins.sync()
					p.win.Show()
					p.win.Focus()
					p.win.Update(func() {}) // draws the file
					return
				}
				if a.root == "" && !req.NewWindow {
					a.openCLIPath(path)
					wins.sync()
					win.Focus()
					return
				}
				dir, file := cli.Split(path)
				forceNewWindow = req.NewWindow
				p := openProject(dir)
				forceNewWindow = false
				if file != "" {
					p.app.revealCLIPath(file)
					p.win.Update(func() {})
				}
			})
		})
		mygo.App.OnActivate(func(visible bool) {
			if !visible {
				win.Update(wins.reopen)
			}
		})
		// The menu bar, built again as the recent folders and the
		// appearance change, since its items show them.
		setMenu := func() {
			current := active
			if current == nil {
				current = primary
			}
			canMerge := canMergeProjectWindows(projects, active)
			mergeAvailable, mergeKnown = canMerge, true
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
				}...)}, projectWindowMenu(runtime.GOOS, canMerge, func() {
					mergeProjectWindows(projects, active)
					if varSetMenu != nil {
						varSetMenu()
					}
				}),
			}))
			mygo.App.Dock.SetMenu(mygo.NewMenu(dockRecentItems(cfg.Recent, func(path string) {
				win.Update(func() {
					if _, err := workspace.CanonicalRoot(path); err != nil {
						a.openWorkspace(path)
						a.showWelcome.Set(true)
						wins.sync()
						welcome.Focus()
						return
					}
					openPath(path)
				})
			})))
		}
		varSetMenu = setMenu
		mygo.App.OnLocaleChanged(func(string) {
			setMenu()
			welcome.SetTitle(locales.MsgWelcomeToSee())
			for _, project := range projects {
				project.app.quick.ranked = "\x00"
			}
		})
		cfg.SetRecentHook(setMenu)
		host.setMenu = setMenu
		setMenu()
		a.startConfigWatch()
		a.startThemeWatch()
		ipcHandler := func(sessionID string, payload ipc.OpenPayload) error {
			ipcReq := cli.FromIPCPayload(payload, "")
			win.Update(func() {
				routeIPCRequest(ipcRouteContext{
					projects:  projects,
					primary:   primary,
					active:    active,
					waitCoord: waitCoord,
					openProject: func(path string, forceNew bool) *projectWindow {
						forceNewWindow = forceNew
						p := openProject(path)
						forceNewWindow = false
						return p
					},
					syncWins: wins.sync,
				}, sessionID, ipcReq)
			})
			return nil
		}
		if newInstance && os.Getenv(ipc.EnvEndpoint) == "" {
			a.startIsolatedIPCServer(ipcHandler)
		} else {
			a.startIPCServer(ipcHandler)
		}
		// A folder on the command line, else the welcome window, or the
		// last folder when the user asked for it at launch.
		a.showWelcome.Set(true) // until a folder opens
		defer wins.sync()
		req, fromCLI := cli.OpenRequest(os.Args[1:], "")
		switch {
		case fromCLI && req.Wait && req.IsEmpty():
			// Cold-start --wait bootstrap: keep the window quiet until the CLI
			// delivers its OpenPayload over the IPC endpoint.
			a.showWelcome.Set(false)
		case fromCLI && (req.Diff[0] != "" || req.Stdin || req.Merge[0] != "" || len(req.Targets) > 0 || req.AddFolder):
			a.openRequest(req)
		case fromCLI:
			a.openCLIPath(req.Path)
		case cfg.LastWorkspace != "" && cfg.ReopenLast:
			if _, err := os.Stat(cfg.LastWorkspace); err != nil {
				a.welcomeNote.Set("The last folder, " + cfg.LastWorkspace + ", is no longer there.")
				a.restoreSession()
				if len(a.docs) != 0 {
					a.showWelcome.Set(false)
				}
			} else {
				a.openWorkspace(cfg.LastWorkspace)
			}
		default:
			a.restoreSession()
			if len(a.docs) != 0 {
				a.showWelcome.Set(false)
			}
		}
		a.runStartupReleaseLifecycle()
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		a.wakaTime.configure("")
		waitCoord.CompleteAll(0)
		saveProjectsOnQuit(projects)
		for _, p := range projects {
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
		if srv := a.ipcServer; srv != nil {
			srv.WaitFlushed(500 * time.Millisecond)
			_ = srv.Close()
		}
		for _, p := range projects {
			p.app.ipcServer = nil
		}
	})
	if uiguard.EnabledFromEnv() {
		unregUI := uiguard.RegisterUIThread()
		defer unregUI()
	}
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// projectHolding is the open window whose folder holds path, the
// innermost when folders nest.
func projectHolding(projects []*projectWindow, path string) *projectWindow {
	path = workspace.DocPath("", "", path)
	for _, p := range projects {
		if p.win != nil && p.win.IsDestroyed() {
			continue
		}
		if p.app.docs[path] != nil || (p.app.root == "" && standaloneDocForPath(p.app, path) != nil) {
			return p
		}
	}
	var best *projectWindow
	var bestRoot string
	for _, p := range projects {
		root := p.app.workspaceRootForPath(path)
		if root == "" || (p.win != nil && p.win.IsDestroyed()) {
			continue
		}
		if best == nil || len(root) > len(bestRoot) {
			best = p
			bestRoot = root
		}
	}
	return best
}

func themeSource(s string) mygo.ThemeSource {
	switch s {
	case "light":
		return mygo.ThemeLight
	case "dark":
		return mygo.ThemeDark
	}
	return mygo.ThemeSystem
}

// appearanceMenu chooses the app's appearance: the system's, light or
// dark, as the settings of Xcode and Finder do.
func appearanceMenu(a *App) []*mygo.MenuItem {
	var items []*mygo.MenuItem
	for _, o := range []struct{ label, value string }{{locales.System(), ""}, {locales.Light(), "light"}, {locales.Dark(), "dark"}} {
		items = append(items, &mygo.MenuItem{
			Label:   o.label,
			Type:    mygo.MenuItemRadio,
			Checked: a.cfg.Appearance == o.value,
			Click:   func(*mygo.MenuItem, *mygo.Window) { a.chooseAppearance(o.value) },
		})
	}
	return items
}

// appMenu is the app's menu, with Settings… as macOS apps have it.
func appMenu(a *App) *mygo.MenuItem {
	return &mygo.MenuItem{Label: appName(), Submenu: []*mygo.MenuItem{
		{Role: mygo.RoleAbout},
		updater.MenuItem(),
		{Label: "What's New…", Click: func(*mygo.MenuItem, *mygo.Window) { a.openWhatsNewFromMenu() }},
		{Label: "Copy Diagnostic Info", Click: func(*mygo.MenuItem, *mygo.Window) { a.copyDiagnosticSummary() }},
		mygo.Separator(),
		{Label: locales.MsgSettings(), Accelerator: "CmdOrCtrl+,", Click: func(*mygo.MenuItem, *mygo.Window) { a.host.OpenSettings() }},
		mygo.Separator(),
		{Role: mygo.RoleServices},
		mygo.Separator(),
		{Role: mygo.RoleHide},
		{Role: mygo.RoleHideOthers},
		{Role: mygo.RoleUnhide},
		mygo.Separator(),
		{Role: mygo.RoleQuit},
	}}
}

// trafficLightSize is the height of macOS's window buttons, which the
// title bars center them by.
const trafficLightSize = 14

// settingsBarHeight is the settings window's title bar, as tall as
// System Settings'.
const settingsBarHeight = 52

const ipcUnavailableNotice = "Single-instance CLI handoff is unavailable."

var (
	ipcEffectiveEndpoint = ipc.EffectiveEndpoint
	ipcIsolatedEndpoint  = ipc.IsolatedEndpoint
	ipcListen            = ipc.Listen
)

func (a *App) startIPCServer(handler ipc.Handler) {
	ep, err := ipcEffectiveEndpoint()
	if err != nil {
		a.reportIPCError("endpoint", err)
		return
	}
	a.startIPCServerAt(ep, handler)
}

func (a *App) startIsolatedIPCServer(handler ipc.Handler) {
	ep, err := ipcIsolatedEndpoint()
	if err != nil {
		a.reportIPCError("endpoint", err)
		return
	}
	a.startIPCServerAt(ep, handler)
}

func (a *App) startIPCServerAt(ep string, handler ipc.Handler) {
	if ep == "" {
		return
	}
	srv, err := ipcListen(ep, handler, ipc.WithErrorHandler(func(err error) {
		a.post.Post(func() {
			a.reportIPCError("accept", err)
		})
	}))
	if err != nil {
		a.reportIPCError("listen", err)
		return
	}
	a.ipcServer = srv
	a.ipcEndpoint = srv.Endpoint()
	if a.waitCoord != nil {
		a.waitCoord.SetServer(srv)
	}
}

func (a *App) reportIPCError(stage string, err error) {
	a.logf("ipc %s: %v", stage, err)
	a.note(ipcUnavailableNotice)
}
