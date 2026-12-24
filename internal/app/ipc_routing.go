package app

import (
	"path/filepath"
	"strings"

	"see/internal/cli"
)

type ipcRouteContext struct {
	projects    []*projectWindow
	primary     *projectWindow
	active      *projectWindow
	waitCoord   *WaitCoordinator
	openProject func(path string, forceNew bool) *projectWindow
	syncWins    func()
}

func (c ipcRouteContext) activeWindow() *projectWindow {
	if c.active != nil && (c.active.win == nil || !c.active.win.IsDestroyed()) {
		return c.active
	}
	return c.primary
}

// routeIPCRequest dispatches an incoming CLI IPC request to the appropriate
// project window, attaches any resulting wait handles to waitCoord, and
// brings the target window forward.
func routeIPCRequest(ctx ipcRouteContext, sessionID string, ipcReq cli.Request) *projectWindow {
	target := ctx.activeWindow()
	register := func(handles []waitHandleID) {
		if ctx.waitCoord != nil {
			ctx.waitCoord.RegisterSession(sessionID, handles)
		}
	}

	switch {
	case ipcReq.Diff[0] != "", ipcReq.Stdin, ipcReq.Merge[0] != "":
		if ipcReq.NewWindow {
			target = ctx.openProject("", true)
		}
		handles := target.app.revealRequest(ipcReq)
		register(handles)

	case ipcReq.AddFolder:
		handles := target.app.revealRequest(ipcReq)
		register(handles)

	case len(ipcReq.Targets) > 1:
		if ipcReq.NewWindow {
			target = ctx.openProject("", true)
		}
		handles := target.app.openRequest(ipcReq)
		register(handles)

	default:
		path := ipcReq.Path
		if path == "" && len(ipcReq.Targets) == 1 {
			path = ipcReq.Targets[0].Path
		}
		switch {
		case path == "":
			if ipcReq.NewWindow {
				target = ctx.openProject("", true)
			}
			register(nil)

		case ctx.primary.app.multiRootWorkspacesEnabled() && strings.EqualFold(filepath.Ext(path), ".code-workspace"):
			if !ipcReq.NewWindow && ctx.primary.app.root == "" && len(ctx.primary.app.docs) == 0 && !ctx.primary.app.hasTabs() {
				target = ctx.primary
				handles := target.app.openRequest(ipcReq)
				register(handles)
			} else {
				target = ctx.openProject(path, ipcReq.NewWindow)
				register([]waitHandleID{target.app.trackWaitWorkspace()})
			}

		case !ipcReq.NewWindow:
			if existing := projectHolding(ctx.projects, path); existing != nil {
				target = existing
				handles := target.app.revealRequest(ipcReq)
				register(handles)
			} else if ctx.primary.app.root == "" {
				target = ctx.primary
				handles := target.app.openRequest(ipcReq)
				register(handles)
			} else {
				dir, _ := cli.Split(path)
				target = ctx.openProject(dir, false)
				handles := target.app.revealRequest(ipcReq)
				register(handles)
			}

		default:
			dir, _ := cli.Split(path)
			target = ctx.openProject(dir, true)
			handles := target.app.revealRequest(ipcReq)
			register(handles)
		}
	}

	if ctx.syncWins != nil {
		ctx.syncWins()
	}
	if target != nil && target.win != nil {
		target.win.Show()
		target.win.Focus()
		target.win.Update(func() {})
	}
	return target
}
