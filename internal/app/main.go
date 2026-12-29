// See is a native source code reader: a file tree, tabs, a code editor and
// Go to Definition through language servers, drawn natively by MyGo's ui,
// with no web view. Phones take the runMobile path.
package app

import (
	"fmt"
	"log"
	"os"
	"runtime"
	"runtime/debug"
	"see/internal/cli"
	"see/internal/config"
	"see/internal/datadir"
	"see/internal/ipc"
	"see/locales"
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"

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
	dh := newDesktopHost(a, cfg, name, waitCoord, crashRT, newInstance)
	mygo.App.OnOpenFile(dh.onOpenFile)
	mygo.App.OnBeforeQuit(dh.handleBeforeQuit)
	mygo.App.WhenReady(dh.onReady)
	mygo.App.OnWillQuit(dh.handleWillQuit)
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
		whatsNewMenuItem(a),
		{Label: "Copy Diagnostic Info", Click: func(*mygo.MenuItem, *mygo.Window) { a.copyDiagnosticSummary() }},
		mygo.Separator(),
		{Label: locales.MsgSettings(), Accelerator: a.menuAccelerator("app.settings"), Click: func(*mygo.MenuItem, *mygo.Window) { a.host.OpenSettings() }},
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

// whatsNewMenuItem opens the in-app release notes reader from the app
// menu, off the menu callback's thread when it carries a window.
func whatsNewMenuItem(a *App) *mygo.MenuItem {
	return &mygo.MenuItem{Label: "What's New…", Click: func(_ *mygo.MenuItem, w *mygo.Window) {
		if w != nil {
			w.Update(a.openWhatsNewFromMenu)
			return
		}
		a.openWhatsNewFromMenu()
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
