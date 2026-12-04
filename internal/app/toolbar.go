package app

import (
	"path/filepath"
	"runtime"
	"see/internal/languages"
	"see/internal/remote"
	"see/locales"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"

	"see/internal/langserver"
)

// toolbarHeight leaves room for the glass controls and window buttons.
const toolbarHeight = 48

// toolbar aligns the navigator controls with the sidebar and groups the
// document navigation and editor actions over the workspace.
func (a *App) toolbar(c *ui.Context, sidebarProgress float32, vibrant bool) {
	bar := c.TitleBar()
	// A folderless window has no sidebar: its header leaves only room for
	// the window buttons, without the toggle.
	headerWidth := float32(44)
	if a.root == "" {
		headerWidth = 12
	}
	closedWidth := max(bar.Left, 8) + headerWidth
	// Split places its one-point divider after the sidebar; include it in
	// the header so both divider lines share the same x position.
	width := closedWidth + (max(closedWidth, a.visibleSidebarWidth()+1)-closedWidth)*sidebarProgress
	windowWidth, _ := c.Size()
	const quickWidth = 132
	center := (width + windowWidth - bar.Right) / 2
	projectWidth := center - quickWidth/2 - width - 82
	centerQuick := projectWidth >= 60 && center+quickWidth/2+120+bar.Right <= windowWidth
	// The sidebar runs up to the window's top edge, as macOS 27's: the
	// toolbar's hairline is under the content alone, and the sidebar's
	// header joins the navigator bar below it without a line.
	row := ui.Row(c).FillWidth().Height(max(bar.Height, toolbarHeight)).
		AlignItems(ui.Stretch).DragWindow()
	row.Children(func() {
		sidebarHeader := ui.Row(c).Width(width).MinWidth(max(bar.Left, 8)+headerWidth).Shrink(1).FillHeight().Padding(0, 0, 0, max(bar.Left, 8)+12).
			AlignItems(ui.Center)
		if a.root != "" && !a.sidebarOff {
			sidebarHeader.Background(sidebarColor(c, vibrant)).BorderWidth(0, 1, 0, 0).BorderColor(colors(c).Separator)
		} else {
			sidebarHeader.Background(colors(c).Toolbar).BorderWidth(0, 0, 1, 0).BorderColor(colors(c).Hairline)
		}
		sidebarHeader.Children(func() {
			if a.root != "" && glassToolbarButton(c, icSidebar, locales.MsgNavigator(), commandLabel("navigator.toggle"), !a.sidebarOff).Clicked() {
				a.sidebarOff = !a.sidebarOff
			}
		})
		ui.Row(c).Grow(1).Shrink(1).FillHeight().Padding(0, bar.Right+8, 0, 6).Gap(6).AlignItems(ui.Center).Background(colors(c).Toolbar).
			BorderWidth(0, 0, 1, 0).BorderColor(colors(c).Hairline).Children(func() {
			ui.Row(c).Height(32).Radius(16).Padding(0, 3).AlignItems(ui.Center).Material(glass.Glass{}).Children(func() {
				back := iconButtonWithState(c, icBack, locales.MsgBack(), locales.MsgBack(), false, len(a.hist.Back) == 0, 13)
				if back.Clicked() {
					a.goBack()
				}
				ui.Box(c).Size(1, 16).Background(colors(c).Separator)
				fwd := iconButtonWithState(c, icForward, locales.MsgForward(), locales.MsgForward(), false, len(a.hist.Forward) == 0, 13)
				if fwd.Clicked() {
					a.goForward()
				}
			})
			project := ui.Column(c).Shrink(1).Gap(0).AlignItems(ui.Start).Justify(ui.Center)
			if centerQuick {
				project.MaxWidth(projectWidth)
			}
			project.Children(func() {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(1).Children(func() {
					a.projectTitle(c)
					a.remoteBadge(c)
					a.branchButton(c)
				})
				a.activityView(c)
			})
			ui.Box(c).Grow(1)
			if !centerQuick {
				a.quickButton(c, false, 0, 0)
			}
			ui.Box(c).Grow(1)
			ui.Row(c).Height(32).Radius(16).Padding(0, 3).AlignItems(ui.Center).Material(glass.Glass{}).Children(func() {
				if iconButton(c, icSplitH, commandLabel("editorGroup.splitRight"), commandLabel("editorGroup.addRight")+" ("+keyLabel("Cmd+", "D")+")", false).Clicked() {
					a.splitActive(sideRight)
				}
				if iconButton(c, icSplitV, commandLabel("editorGroup.splitDown"), commandLabel("editorGroup.addBelow")+" ("+keyLabel("Cmd+Shift+", "D")+")", false).Clicked() {
					a.splitActive(sideBottom)
				}
			})
			logOn := a.focus != nil && a.focus.active == gitLogTab && a.focus.diffs[gitLogTab] != nil
			logButton := glassToolbarButton(c, icGit, locales.MsgShowLog(),
				locales.MsgShowTheLogInATab()+" ("+keyLabel("Cmd+Shift+", "L")+")", logOn).Disabled(a.git.root == "")
			if logButton.Clicked() {
				a.openGitLog()
			}
			if glassToolbarButton(c, icPanel, locales.Terminal(), commandLabel("terminal.toggle")+" ("+keyLabel("Cmd+Shift+", "Y")+")", a.term.open).Clicked() {
				a.toggleTerminal()
			}
			inspectorButton := glassToolbarButton(c, icInspector, inspectorText("inspectorPane"), inspectorText("inspectorShowTip"), a.inspectorOpen())
			ui.DragOver[*navigatorDrag](inspectorButton)
			if drag, ok := ui.Drop[*navigatorDrag](inspectorButton); ok {
				a.moveNavigatorRight(drag.navigator)
			}
			if inspectorButton.Clicked() {
				a.toggleInspector()
			}
		})
		if centerQuick {
			a.quickButton(c, true, center-quickWidth/2, (max(bar.Height, toolbarHeight)-32)/2)
		}
	})
}

func (a *App) quickButton(c *ui.Context, centered bool, x, y float32) {
	quick := ui.ButtonBase(c).Height(32).Padding(0, 12).Radius(16).Shrink(1).KeepFocus().
		Label(locales.MsgOpenQuickly()).Tooltip(locales.MsgOpenQuickly2() + keyLabel("Cmd+Shift+", "O") + ")").Material(glass.Glass{Interactive: true})
	if centered {
		quick.Absolute().Left(x).Top(y).Width(132).Center()
	}
	quick.Children(func() {
		ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
			symbolIcon(c, icSearch, 15, colors(c).Text)
			ui.Text(c, locales.MsgOpenQuickly()).FontSize(12).SingleLine().Shrink(1)
		})
	})
	if quick.Clicked() {
		a.openQuickly()
	}
}

// projectTitle is the toolbar's project name, as Peek's: a click opens a
// native menu of the recent folders, with the one open checked, so the
// window's title is also the way between projects.
func (a *App) projectTitle(c *ui.Context) {
	titlePath := a.workspaceID
	if titlePath == "" {
		titlePath = a.root
	}
	b := ui.ButtonBase(c).Label(locales.MsgSwitchProject()).Tooltip(tildePath(titlePath)).
		Padding(0, 5, 0, 0).Radius(6).Shrink(1).Bind(&a.titleButton)
	if b.Hovered() || b.Pressed() {
		b.Background(colors(c).Pill)
	}
	if runtime.GOOS == "linux" {
		b.PopoverMenuButton(a.projectPopoverMenu, ui.PopoverMenuButtonOptions{Open: &a.titleOpen, Panel: popoverMenuPanel})
	} else {
		b.OnClick(func() {
			r := a.titleButton.Bounds(c)
			a.projectMenu(int(r.X), int(r.Y+r.H+4))
		})
	}
	b.Children(func() {
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Text(c, a.workspaceTitle()).Bold().SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
			symbolIcon(c, icChevron, 9, colors(c).Dim).Shrink(0)
		})
	})
}

func (a *App) remoteBadge(c *ui.Context) {
	if a.remote == nil {
		return
	}
	dotColor := a.theme.Accent
	tipKey := "remoteConnectedTip"
	switch a.remote.status {
	case remoteConnecting:
		dotColor = colors(c).Muted
		tipKey = "remoteConnecting"
	case remoteDisconnected:
		dotColor = colors(c).Err
		tipKey = "remoteDisconnectedTip"
	}
	tip := locales.Catalog.Format(i18n.Locale(), tipKey, map[string]any{
		"host": a.remote.target.Authority(),
	})
	badge := ui.ButtonBase(c).Height(20).Padding(0, 6).Radius(5).Shrink(0).
		Background(colors(c).Pill).Label("SSH " + a.remote.target.Authority()).Tooltip(tip)
	badge.OnClick(func() {
		if a.remote != nil && a.remote.status == remoteDisconnected {
			a.reconnectRemote()
			return
		}
		a.openRemoteDialog()
	})
	badge.Children(func() {
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(dotColor).Shrink(0)
			ui.Text(c, "SSH").FontSize(10).Bold().TextColor(colors(c).Muted).SingleLine()
		})
	})
}

func (a *App) projectPopoverMenu(m *ui.Menu) {
	for _, p := range a.cfg.Recent {
		p := p
		if m.Item(projectLabel(a.cfg.Recent, p)).ID(p).Radio(sameWorkspaceEntry(p, a.workspaceID)).Tooltip(p).Chosen() {
			a.openRecent(p)
		}
	}
	if len(a.cfg.Recent) > 0 {
		m.Separator()
	}
	if m.Item(locales.MsgOpenFolder()).Shortcut(ui.Cmd, ui.KeyO).Chosen() {
		a.openFolderDialog()
	}
	if m.Item(a.remoteText("remoteOpenMenu")).Chosen() {
		a.openRemoteDialog()
	}
}

// projectMenu opens the recent folders at x, y in the window, as Xcode's
// Open Recent: the folder open is checked, and folders with the same name
// show their parent's too.
func (a *App) projectMenu(x, y int) {
	var items []*mygo.MenuItem
	for _, p := range a.cfg.Recent {
		p := p
		items = append(items, &mygo.MenuItem{
			Label:   projectLabel(a.cfg.Recent, p),
			ToolTip: p,
			Type:    mygo.MenuItemCheckbox,
			Checked: sameWorkspaceEntry(p, a.workspaceID),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				a.post.Post(func() { a.openRecent(p) })
			},
		})
	}
	if len(items) > 0 {
		items = append(items, mygo.Separator())
	}
	items = append(items, &mygo.MenuItem{
		Label:       locales.MsgOpenFolder(),
		Accelerator: "CmdOrCtrl+O",
		Click: func(*mygo.MenuItem, *mygo.Window) {
			a.post.Post(a.openFolderDialog)
		},
	}, &mygo.MenuItem{
		Label: a.remoteText("remoteOpenMenu"),
		Click: func(*mygo.MenuItem, *mygo.Window) {
			a.post.Post(a.openRemoteDialog)
		},
	})
	a.host.PopupMenu(x, y, items)
}

// projectLabel names a recent folder by its last part, and its parent's
// too where another recent folder has the same name, as Peek does.
func projectLabel(recent []string, p string) string {
	if remote.IsRemoteURI(p) {
		return recentWorkspaceMenuLabel(p)
	}
	name := filepath.Base(p)
	for _, r := range recent {
		if r != p && !remote.IsRemoteURI(r) && filepath.Base(r) == name {
			return name + " — " + tildePath(filepath.Dir(p))
		}
	}
	return name
}

// modeSwitch is the segmented control in the middle of the toolbar, as
// Xcode's and Peek's: a track, and the chosen side raised from it. It
// switches the navigator, and shows the sidebar as it does.
func (a *App) modeSwitch(c *ui.Context) {
	t := c.Theme()
	const pad, inset = 12, 2
	var widest float32
	for _, label := range []string{locales.Files(), locales.Find()} {
		w, _ := c.MeasureText(0, ui.Span{Text: label, Size: t.FontSize})
		widest = max(widest, w)
	}
	track, chosen := t.Text.Alpha(0.06), t.Background
	if t.Dark {
		track, chosen = t.Text.Alpha(0.10), t.Text.Alpha(0.24)
	}
	parts := ui.SegmentedBase(c, &a.navigator, 2)
	parts.Track.Height(24).AlignItems(ui.Stretch).Padding(inset).Gap(inset).Radius(7).Background(track)
	if c.Preferences().HighContrast {
		parts.Track.Border(1, t.Border)
	}
	parts.Track.Children(func() {
		for i, label := range []string{locales.Files(), locales.Find()} {
			s := parts.Segment(i).Width(widest + 2*pad).Radius(5).TextColor(t.Text)
			if i == a.navigator {
				s.Background(chosen).Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.15))
			}
			s.Children(func() { ui.Text(c, label).FontSize(t.FontSize).SingleLine() })
		}
	})
	if parts.Track.Changed() {
		a.sidebarOff = false
	}
}

// activeServer is the language server of the focused file: its state, the
// error it failed with, its name, and how to retry it.
// serverStatus shows the active file's language server once it is ready,
// in the editor's status bar beside the line's commit. The toolbar keeps
// only what is happening or what went wrong; being ready is a state to
// look up, not activity.
func (a *App) serverStatus(c *ui.Context) {
	state, _, name, _ := a.activeServer()
	if state != langserver.Ready {
		return
	}
	ui.Box(c).Size(6, 1)
	ui.Text(c, locales.MsgReady2()+name).FontSize(11).TextColor(colors(c).Muted).SingleLine()
}

func (a *App) activeServer() (state langserver.State, serverErr error, name string, retry func()) {
	state, serverErr, name, retry = a.lspState, a.lspErr, "gopls", a.retryLSP
	if a.focus == nil {
		return
	}
	path := a.activePath()
	switch {
	case languages.TypeScriptLanguage(path) != "":
		state, serverErr, name, retry = a.tsState, a.tsErr, "tsrs", a.retryTypeScriptLSP
	case languages.ClangLanguage(path) != "":
		state, serverErr, name, retry = a.clangState, a.clangErr, "clangd", a.retryClangd
	case languages.CMakeLanguage(path) != "":
		state, serverErr, name, retry = a.cmakeState, a.cmakeErr, "cmake-language-server", a.retryCMake
	}
	if m := a.customServerFor(path); m != nil {
		idx := a.customIndex(m)
		if st, ok := a.customStates[idx]; ok {
			state, serverErr, name = st.state, st.err, a.customLSPSpecs[idx].Name
		}
		if idx >= 0 {
			retry = func() { a.retryCustomLSP(idx) }
		}
	}
	return
}

// activityView is the pill in the middle of the toolbar, as Xcode's: what
// the app is doing, and what went wrong. A server that is ready says so in
// the editor's status bar instead: being ready is a state to look up, not
// activity.
// activityPending reports whether the toolbar's activity pill has
// something to say: work in progress, or a state that went wrong. Ready,
// and a server that is off, say nothing here.
func (a *App) activityPending(state langserver.State) bool {
	switch {
	case a.finding, a.task != nil && a.task.status == "taskRunning", a.find.running:
		return true
	case state == langserver.Failed, state == langserver.Starting, state == langserver.Degraded:
		return true
	case a.watchErr != nil:
		return true
	}
	return false
}

func (a *App) activityView(c *ui.Context) {
	state, serverErr, name, retry := a.activeServer()
	// Nothing to report, nothing to build: an empty pill would still take
	// its height, pushing the title above the toolbar's middle.
	if !a.activityPending(state) {
		return
	}
	pill := ui.Row(c).Height(16).MaxWidth(260).Shrink(1).Gap(5).AlignItems(ui.Center)
	pill.Children(func() {
		// The dot tells the state at a glance, as Peek's toolbar does: the
		// accent while work goes on, red when it went wrong. Errors a
		// operation produced are the error banner's, not the pill's: the
		// pill holds states alone, so no event can mask them.
		dot := colors(c).Muted
		switch {
		case a.finding, a.find.running, state == langserver.Starting:
			dot = c.Theme().Accent
		case state == langserver.Failed, a.watchErr != nil:
			dot = colors(c).Err
		case state == langserver.Degraded:
			dot = ui.RGB(0xff, 0x95, 0x00)
		}
		if dot != colors(c).Muted {
			ui.Box(c).Size(6, 6).Radius(3).Background(dot).Shrink(0)
		}
		switch {
		case a.finding:
			ui.Spinner(c).FontSize(11)
			ui.Text(c, a.findingLabel).FontSize(12).TextColor(colors(c).Muted).SingleLine().Ellipsis("…")
		case a.task != nil && a.task.status == "taskRunning":
			ui.Spinner(c).FontSize(11)
			ui.Text(c, "go "+strings.Join(a.task.kind.Args(), " ")).FontSize(12).TextColor(colors(c).Muted).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			stop := ui.ButtonBase(c).Label(taskMessage("tasksStop")).Tooltip(commandLabel("tasks.stop")).Padding(0, 2).Radius(4)
			if stop.Hovered() {
				stop.Background(colors(c).Pill)
			}
			stop.Children(func() { symbolIcon(c, icStop, 10, colors(c).Muted) })
			if stop.Clicked() {
				a.stopGoTask()
			}
		case state == langserver.Failed:
			msg := name + " unavailable"
			if serverErr != nil {
				msg = name + ": " + shortErr(serverErr)
			}
			ui.Text(c, msg).FontSize(12).TextColor(colors(c).Err).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
			if ui.Button(c, locales.Retry()).Label(locales.MsgRetry()+name).Padding(0, 6).FontSize(11).Clicked() {
				retry()
			}
		case a.find.running:
			ui.Spinner(c).FontSize(11)
			ui.Text(c, locales.Searching()).FontSize(12).TextColor(colors(c).Muted)
			if a.find.cancel != nil {
				stop := ui.ButtonBase(c).Label(taskMessage("tasksStop")).Tooltip(locales.MsgCancelSearch()).Padding(0, 2).Radius(4)
				if stop.Hovered() {
					stop.Background(colors(c).Pill)
				}
				stop.Children(func() { symbolIcon(c, icStop, 10, colors(c).Muted) })
				if stop.Clicked() {
					a.find.cancel()
				}
			}
		case state == langserver.Starting:
			ui.Spinner(c).FontSize(11)
			ui.Text(c, locales.MsgStarting()+name+"…").FontSize(12).TextColor(colors(c).Muted)
		case a.watchErr != nil:
			ui.Text(c, locales.MsgNotWatchingForChanges()).FontSize(12).TextColor(colors(c).Muted).Tooltip(a.watchErr.Error())
		case state == langserver.Degraded:
			ui.Text(c, locales.MsgDegraded()+name).FontSize(12).TextColor(ui.RGB(0xff, 0x95, 0x00)).Tooltip(locales.MsgDegradedExplanation())
		}
	})
}
