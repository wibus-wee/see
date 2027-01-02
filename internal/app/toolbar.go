package app

import (
	"path/filepath"
	"runtime"
	"see/locales"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/langserver"
)

// toolbarHeight leaves room for the glass controls and window buttons.
const toolbarHeight = 48

const (
	toolbarButtonWidth = 32
	toolbarPairWidth   = 63
	toolbarGap         = 6
	toolbarLeftPad     = 6
	toolbarRightPad    = 8
	toolbarQuickWidth  = 132
	toolbarActionsRoom = toolbarPairWidth + 3*(toolbarButtonWidth+toolbarGap)
	toolbarMinRoom     = 3*toolbarButtonWidth + 2*toolbarGap
)

func toolbarMoreLabel() string {
	return locales.Catalog.Format(i18n.Locale(), "toolbarMoreActions", nil)
}

// toolbarLayout is what the toolbar has room for. It changes at widths
// alone, so the toolbar is built again only as it crosses one.
type toolbarLayout struct {
	folder        bool // the window has a folder open
	allActions    bool // the split and log buttons show, else the more menu holds them
	directToggles bool // the terminal and inspector toggles show
	projectIcon   bool // the project shows as an icon, without its name and branch
	quickLabel    bool // Open Quickly shows its label
	centerQuick   bool // Open Quickly stands in the middle of the window
}

// toolbar aligns the navigator controls with the sidebar and groups the
// document navigation and editor actions over the workspace.
func (a *App) toolbar(sidebarWidth func() float32, vibrant ui.Reader[bool]) {
	c := ui.Current()
	bar, size := c.TitleBar(), c.Size()
	folder := func() bool { return a.workspace.Get() != "" }
	header := func() float32 {
		// A folderless window has no sidebar: its header leaves only room
		// for the window buttons, without the toggle.
		w := float32(44)
		if !folder() {
			w = 12
		}
		// The line after the sidebar is in the header, so both lines
		// share the same x.
		return max(max(bar.Get().Left, 8)+w, sidebarWidth()+1)
	}
	room := func() float32 {
		return size.Get().Width - header() - bar.Get().Right - toolbarLeftPad - toolbarRightPad
	}
	quickLeft := func() float32 { return (room() - toolbarQuickWidth) / 2 }
	layout := func() toolbarLayout {
		room := room()
		titleRoom, actionsRoom := a.toolbarProjectWidth(), float32(toolbarActionsRoom)
		if !folder() {
			actionsRoom -= toolbarButtonWidth + toolbarGap
			if d := a.toolbarDocument(); d != nil {
				nameWidth := ui.ShapeText(d.name, style.Of(style.FontSize(12), style.FontWeight(700)), 0).Width
				titleRoom = min(nameWidth+16+4, 200)
			}
		}
		quickLeft := (room - toolbarQuickWidth) / 2
		return toolbarLayout{
			folder:        folder(),
			allActions:    room >= toolbarPairWidth+titleRoom+toolbarButtonWidth+actionsRoom+3*toolbarGap,
			directToggles: room >= toolbarPairWidth+titleRoom+4*toolbarButtonWidth+5*toolbarGap,
			projectIcon:   folder() && room < titleRoom+2*toolbarButtonWidth+2*toolbarGap,
			quickLabel:    room >= toolbarPairWidth+titleRoom+toolbarQuickWidth+actionsRoom+3*toolbarGap,
			centerQuick:   quickLeft >= max(actionsRoom+toolbarGap, toolbarPairWidth+titleRoom+2*toolbarGap),
		}
	}
	height := func() float32 { return max(bar.Get().Height, toolbarHeight) }
	// The sidebar runs up to the window's top edge, as macOS 27's: the
	// toolbar's hairline is under the content alone, and the sidebar's
	// header joins the navigator bar below it without a line.
	ui.Row().Style(style.Width(style.Fill), style.Height(height), style.Align(style.Stretch)).DragWindow().Children(func() {
		sidebarShown := func() bool { return folder() && !a.sidebarOff.Get() }
		ui.Row().Style(style.Width(header), style.NoShrink(true), style.Height(style.Fill), style.Align(style.Center), style.Dynamic(func() style.Attr {
			pad := style.Padding(0, 0, 0, max(bar.Get().Left, 8)+12)
			palette := colors()
			if sidebarShown() {
				return style.Of(pad, style.Background(sidebarBackground(palette.Sidebar, vibrant.Get())), style.BorderWidth(0, 1, 0, 0), style.BorderColor(palette.Separator))
			}
			return style.Of(pad, style.Background(palette.Toolbar), style.BorderWidth(0, 0, 1, 0), style.BorderColor(palette.Hairline))
		})).Children(func() {
			ui.Show(folder, func() {
				glassToolbarButton(icons.Sidebar, locales.MsgNavigator(), commandLabel("navigator.toggle"), func() bool { return !a.sidebarOff.Get() }).OnClick(func() {
					a.sidebarOff.Set(!a.sidebarOff.Peek())
				})
			})
		})
		ui.Row().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Height(style.Fill), style.Gap(toolbarGap), style.Align(style.Center), style.Background(colors().Toolbar), style.BorderColor(colors().Hairline), style.BorderWidth(0, 0, 1, 0), style.Dynamic(func() style.Attr {
			return style.Padding(0, bar.Get().Right+toolbarRightPad, 0, toolbarLeftPad)
		})).Children(func() {
			ui.DynamicOn(layout, func(l toolbarLayout) { a.toolbarItems(l, quickLeft) })
		})
		ui.Show(func() bool { return layout().centerQuick }, func() {
			a.quickButton(true).Style(style.Position(style.Absolute),
				style.Left(func() float32 { return header() + toolbarLeftPad + quickLeft() }),
				style.Top(func() float32 { return (height() - toolbarButtonWidth) / 2 }))
		})
	})
}

// toolbarDocument is the document a folderless window's toolbar names.
func (a *App) toolbarDocument() *doc {
	a.layoutRevisionSignal().Get()
	if a.workspace.Get() != "" || a.focus == nil {
		return nil
	}
	a.focus.revisionSignal().Get()
	return a.docs[tabPath(a.focus.active)]
}

// toolbarItems are the toolbar's controls after the sidebar's header, as
// many as l has room for.
func (a *App) toolbarItems(l toolbarLayout, quickLeft func() float32) {
	if l.directToggles {
		ui.Row().Key("history").Style(style.Height(32), style.Radius(16), style.Padding(0, 3), style.Align(style.Center), style.NoShrink(true)).Material(glass.Glass{}).Children(func() {
			iconButtonWithState(icons.Back, locales.MsgBack(), locales.MsgBack(), false, func() bool { return len(a.hist.Back) == 0 }, 13).OnClick(func() {
				a.goBack()
			})
			ui.Box().Style(style.Width(1), style.Height(16), style.Background(separatorColor))
			iconButtonWithState(icons.Forward, locales.MsgForward(), locales.MsgForward(), false, func() bool { return len(a.hist.Forward) == 0 }, 13).OnClick(func() {
				a.goForward()
			})
		})
	}
	project := ui.Column().Key("project").Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Align(style.Start), style.Justify(style.Center))
	if l.centerQuick {
		project.Style(style.MaxWidth(func() float32 { return quickLeft() - toolbarPairWidth - 2*toolbarGap }))
	}
	project.Children(func() {
		if l.projectIcon {
			a.projectTitle(true)
			return
		}
		if l.folder {
			ui.Row().Style(style.Width(style.Fill), style.Gap(4), style.Align(style.Center)).Children(func() {
				a.projectTitle(false)
				ui.DynamicOn(a.gitViewRevision().Get, func(uint64) { a.branchButton() })
			})
		} else {
			ui.Dynamic(func() {
				document := a.toolbarDocument()
				if document == nil {
					return
				}
				ui.Row().Key("document-title").Style(style.Width(style.Fill), style.Height(20), style.Gap(4), style.Align(style.Center), style.Overflow(style.ClipX)).
					Label(document.name).Tooltip(document.name).Children(func() {
					fileIcon(document.name, 16)
					ui.Text(document.name).Style(style.FontSize(12), style.FontWeight(style.Bold), style.SingleLine(true), style.MinWidth(0), style.Shrink(1)).TruncateMiddle()
				})
			})
		}
		ui.DynamicOn(a.toolbarActivityState, func(toolbarActivityState) { a.activityView() })
	})
	if l.centerQuick {
		ui.Box().Style(style.Grow(1))
	} else {
		a.quickButton(l.quickLabel)
	}
	if l.allActions {
		ui.Row().Key("splits").Style(style.Height(32), style.Radius(16), style.Padding(0, 3), style.Align(style.Center), style.NoShrink(true)).Material(glass.Glass{}).Children(func() {
			iconButton(icons.SplitH, commandLabel("editorGroup.splitRight"), a.commandTooltip("editorGroup.addRight", commandLabel("editorGroup.addRight")), false).OnClick(func() {
				a.splitActive(sideRight)
			})
			iconButton(icons.SplitV, commandLabel("editorGroup.splitDown"), a.commandTooltip("editorGroup.addBelow", commandLabel("editorGroup.addBelow")), false).OnClick(func() {
				a.splitActive(sideBottom)
			})
		})
		if l.folder && (a.cfg == nil || a.cfg.Modules.GitEnabled()) {
			logOn := func() bool {
				a.layoutRevisionSignal().Get()
				if a.focus == nil {
					return false
				}
				a.focus.revisionSignal().Get()
				return a.focus.active == gitLogTab && a.focus.diffs[gitLogTab] != nil
			}
			glassToolbarButton(icons.Git, locales.MsgShowLog(), a.commandTooltip("git.showLog", locales.MsgShowTheLogInATab()), logOn).
				Disabled(func() bool { a.gitViewRevision().Get(); return a.git.root == "" }).OnClick(func() {
				a.openGitLog()
			})
		}
	}
	if l.directToggles {
		if a.cfg == nil || a.cfg.Modules.TerminalEnabled() {
			glassToolbarButton(icons.Panel, locales.Terminal(), a.commandTooltip("terminal.toggle", commandLabel("terminal.toggle")), func() bool { return a.term.open }).OnClick(func() {
				a.toggleTerminal()
			})
		}
		a.takesNavigatorDrop(glassToolbarButton(icons.RightSidebar, rightSidebarText("rightSidebarPane"), rightSidebarText("rightSidebarShowTip"), a.reactiveRightSidebarShown)).OnClick(func() {
			a.toggleRightSidebar()
		})
	}
	if !l.allActions {
		a.toolbarMore(l.directToggles, l.projectIcon)
	}
}

// takesNavigatorDrop makes el a place to drop a navigator's segment on,
// which moves the navigator to the right sidebar.
func (a *App) takesNavigatorDrop(el ui.Element) ui.Element {
	return el.OnDragOver(func(*navigatorDrag, bool) {}).OnDrop(func(drag *navigatorDrag, _ ui.Point) {
		a.queueNavigatorDrop(drag)
	})
}

func (a *App) toolbarProjectWidth() float32 {
	if a.workspace.Get() == "" {
		return 0
	}
	measure := func(text string, attrs style.Attr) float32 { return ui.ShapeText(text, attrs, 0).Width }
	width := measure(a.workspaceTitle(), style.FontWeight(700)) + 5 + 4 + 9 // project button padding, gap and chevron
	if a.git.branch != "" {
		width += 4 + measure(a.git.branch, style.FontSize(11)) + 6 + 11 + 8 + 8 // between-button gap, padding, icons and inner gaps
		if count := aheadBehind(a.git.ahead, a.git.behind); count != "" {
			width += 4 + measure(count, style.FontSize(10))
		}
	}
	return min(max(112, width+2), 200)
}

func (a *App) quickButton(showLabel bool) ui.Element {
	quick := ui.ButtonBase().Key("quick").Style(style.Width(toolbarButtonWidth), style.Height(toolbarButtonWidth), style.Radius(16), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).KeepFocus().
		Label(locales.MsgOpenQuickly()).Tooltip(a.commandTooltip("file.openQuickly", locales.MsgOpenQuickly())).Material(glass.Glass{Interactive: true})
	if showLabel {
		quick.Style(style.Width(toolbarQuickWidth), style.Padding(0, 12))
	}
	quick.Children(func() {
		ui.Row().Style(style.Gap(7), style.Align(style.Center)).Children(func() {
			symbolIcon(icons.SearchSolid, 15, colors().Text)
			if showLabel {
				ui.Text(locales.MsgOpenQuickly()).Style(style.FontSize(12), style.SingleLine(true), style.Shrink(1))
			}
		})
	})
	quick.OnClick(func() {
		a.openQuickly()
	})
	return quick
}

// toolbarMore is the menu of the actions the toolbar has no room for.
func (a *App) toolbarMore(directToggles, projectIcon bool) {
	label := toolbarMoreLabel()
	button := ui.ButtonBase().Key("more").Label(label).Tooltip(label).Style(style.Width(toolbarButtonWidth), style.Height(toolbarButtonWidth), style.Radius(16), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).KeepFocus().Material(glass.Glass{Interactive: true})
	button.Children(func() { symbolIcon(icons.Ellipsis, 16, colors().Text) })
	if !directToggles {
		a.takesNavigatorDrop(button)
	}
	button.PopoverMenuButton(func(m *ui.Menu) {
		if !directToggles {
			m.Item(locales.MsgBack()).Disabled(len(a.hist.Back) == 0).OnClick(func() {
				a.goBack()
			})
			m.Item(locales.MsgForward()).Disabled(len(a.hist.Forward) == 0).OnClick(func() {
				a.goForward()
			})
			m.Separator()
		}
		if projectIcon && a.git.branch != "" {
			m.Item(locales.MsgSwitchBranch()).OnClick(func() {
				a.openBranchPicker(button.Bounds())
			})
			m.Separator()
		}
		m.Item(commandLabel("editorGroup.splitRight")).OnClick(func() {
			a.splitActive(sideRight)
		})
		m.Item(commandLabel("editorGroup.splitDown")).OnClick(func() {
			a.splitActive(sideBottom)
		})
		if a.root != "" && (a.cfg == nil || a.cfg.Modules.GitEnabled()) {
			m.Item(locales.MsgShowLog()).Disabled(a.git.root == "").OnClick(func() {
				a.openGitLog()
			})
		}
		if !directToggles {
			m.Separator()
			if a.cfg == nil || a.cfg.Modules.TerminalEnabled() {
				m.Item(commandLabel("terminal.toggle")).Checked(a.term.open).OnClick(func() {
					a.toggleTerminal()
				})
			}
			m.Item(rightSidebarText("rightSidebarPane")).Checked(a.rightSidebarShown()).OnClick(func() {
				a.toggleRightSidebar()
			})
		}
	}, ui.PopoverMenuButtonOptions{Panel: popoverMenuPanel()})
}

// projectTitle is the toolbar's project name, as Peek's: a click opens a
// native menu of the recent folders, with the one open checked, so the
// window's title is also the way between projects.
func (a *App) projectTitle(iconOnly bool) {
	b := ui.ButtonBase().Label(locales.MsgSwitchProject()).
		Tooltip(func() string {
			if a.workspace.Get() == "" {
				return ""
			}
			if a.workspaceID != "" {
				return tildePath(a.workspaceID)
			}
			return tildePath(a.root)
		}).
		Style(style.Padding(0, 5, 0, 0), style.Radius(6), style.Shrink(1), pressBackground(pillColor)).Ref(&a.titleButton)
	if iconOnly {
		b.Style(style.Width(toolbarButtonWidth), style.Height(toolbarButtonWidth), style.Padding(0), style.Align(style.Center), style.Justify(style.Center), style.Radius(16), style.Shrink(0)).
			Material(glass.Glass{Interactive: true})
	}
	if runtime.GOOS == "linux" {
		b.PopoverMenuButton(a.projectPopoverMenu, ui.PopoverMenuButtonOptions{Open: a.titleOpen, Panel: popoverMenuPanel()})
	} else {
		b.OnClick(func() {
			r := a.titleButton.Bounds()
			a.projectMenu(int(r.X), int(r.Y+r.H+4))
		})
	}
	b.Children(func() {
		if iconOnly {
			symbolIcon(icons.Folder, 16, colors().Text)
			return
		}
		ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
			ui.Text(func() string { a.workspace.Get(); return a.workspaceTitle() }).Style(style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
			symbolIcon(icons.Chevron, 9, colors().Dim).Style(style.NoShrink(true))
		})
	})
}

func (a *App) projectPopoverMenu(m *ui.Menu) {
	for _, p := range a.cfg.Recent {
		p := p
		m.Item(projectLabel(a.cfg.Recent, p)).ID(p).Radio(p == a.workspaceID).Tooltip(p).OnClick(func() {
			a.openRecent(p)
		})
	}
	if len(a.cfg.Recent) > 0 {
		m.Separator()
	}
	a.applyCommandShortcut(m.Item(locales.MsgOpenFolder()), "folder.open").OnClick(func() {
		a.openFolderDialog()
	})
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
			Checked: p == a.workspaceID,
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
		Accelerator: a.menuAccelerator("folder.open"),
		Click: func(*mygo.MenuItem, *mygo.Window) {
			a.post.Post(a.openFolderDialog)
		},
	})
	a.host.PopupMenu(x, y, items)
}

// projectLabel names a recent folder by its last part, and its parent's
// too where another recent folder has the same name, as Peek does.
func projectLabel(recent []string, p string) string {
	name := filepath.Base(p)
	for _, r := range recent {
		if r != p && filepath.Base(r) == name {
			return name + " — " + tildePath(filepath.Dir(p))
		}
	}
	return name
}

// activeServer is the language server of the focused file: its state, the
// error it failed with, its name, and how to retry it.
func (a *App) activeServer() (state langserver.State, serverErr error, name string, retry func()) {
	if a.focus == nil {
		return langserver.Off, nil, "", nil
	}
	path := a.activePath()
	if path == "" {
		return langserver.Off, nil, "", nil
	}
	m := a.serverFor(path)
	if m == nil {
		return langserver.Off, nil, "", nil
	}
	switch m {
	case a.lsp:
		return a.lspState, a.lspErr, "gopls", a.retryLSP
	case a.tsLSP:
		return a.tsState, a.tsErr, "tsrs", a.retryTypeScriptLSP
	case a.clangLSP:
		return a.clangState, a.clangErr, "clangd", a.retryClangd
	case a.swiftLSP:
		return a.swiftState, a.swiftErr, "sourcekit-lsp", a.retrySwiftLSP
	case a.cmakeLSP:
		return a.cmakeState, a.cmakeErr, "cmake-language-server", a.retryCMake
	}
	if idx := a.customIndex(m); idx >= 0 {
		st := a.customStates[idx]
		return st.state, st.err, a.customLSPSpecs[idx].Name, func() { a.retryCustomLSP(idx) }
	}
	return langserver.Off, nil, "", nil
}

// activityView is the pill in the middle of the toolbar, as Xcode's: what
// the app is doing, and what went wrong. A server that is ready says so in
// the editor's status bar instead: being ready is a state to look up, not
// activity.
// activityPending reports whether the toolbar's activity pill has
// something to say: work in progress, or a state that went wrong. Ready,
// and a server that is off, say nothing here.
func (a *App) activityPending(state langserver.State) bool {
	ws := a.watchers.summary()
	switch {
	case a.finding, a.taskCoordinator.isRunning(), a.find.running:
		return true
	case state == langserver.Failed, state == langserver.Starting, state == langserver.Degraded:
		return true
	case ws.hasEntries && (ws.status == watchFailed || ws.status == watchHintsOnly):
		return true
	}
	return false
}

type toolbarActivityState struct {
	server        langserver.State
	name          string
	serverError   string
	finding       bool
	findLabel     string
	searching     bool
	watchStatus   watchStatus
	watchHasEntry bool
	watchLabel    string
	watchTooltip  string
	task          *taskRun
	taskRunning   bool
}

func (a *App) activitySignal() *ui.Signal[uint64] {
	if a.activityRev == nil {
		a.activityRev = ui.NewSignal(uint64(0))
	}
	return a.activityRev
}

func (a *App) bumpActivity() {
	if a.activityRev != nil {
		a.activityRev.Set(a.activityRev.Peek() + 1)
	}
}

func (a *App) setFinding(active bool, label string) {
	if a.finding == active && a.findingLabel == label {
		return
	}
	a.finding = active
	a.findingLabel = label
	a.bumpActivity()
}

func (a *App) toolbarActivityState() toolbarActivityState {
	a.workspace.Get()
	a.focusSignal().Get()
	a.layoutRevisionSignal().Get()
	if a.focus != nil {
		a.focus.revisionSignal().Get()
	}
	a.activitySignal().Get()
	a.watchers.revisionSignal().Get()
	a.taskCoordinator.rev().Get()
	if a.find.revision != nil {
		a.find.revision.Get()
	}
	state, err, name, _ := a.activeServer()
	ws := a.watchers.summary()
	run := a.taskCoordinator.current()
	result := toolbarActivityState{
		server: state, name: name, finding: a.finding, findLabel: a.findingLabel, searching: a.find.running,
		watchStatus: ws.status, watchHasEntry: ws.hasEntries, watchLabel: ws.toolbarLabel(), watchTooltip: ws.toolbarTooltip(),
		task: run, taskRunning: a.taskCoordinator.isRunning(),
	}
	if err != nil {
		result.serverError = shortErr(err)
	}
	return result
}

func (a *App) activityView() {
	state, serverErr, name, retry := a.activeServer()
	ws := a.watchers.summary()
	watchFailedNow := ws.hasEntries && ws.status == watchFailed
	watchHintsNow := ws.hasEntries && ws.status == watchHintsOnly
	// Nothing to report, nothing to build: an empty pill would still take
	// its height, pushing the title above the toolbar's middle.
	if !a.activityPending(state) {
		return
	}
	pill := ui.Row().Style(style.Height(16), style.MaxWidth(260), style.Shrink(1), style.Gap(5), style.Align(style.Center))
	pill.Children(func() {
		// The dot tells the state at a glance, as Peek's toolbar does: the
		// accent while work goes on, red when it went wrong. Errors a
		// operation produced are the error banner's, not the pill's: the
		// pill holds states alone, so no event can mask them.
		dot := colors().Muted
		switch {
		case a.finding, a.find.running, state == langserver.Starting:
			dot = style.Palette.Accent
		case state == langserver.Failed, watchFailedNow:
			dot = colors().Err
		case state == langserver.Degraded, watchHintsNow:
			dot = style.RGB(0xff, 0x95, 0x00)
		}
		if dot != colors().Muted {
			ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(dot), style.NoShrink(true))
		}
		switch {
		case a.finding:
			ui.Spinner().Style(style.FontSize(11))
			ui.Text(a.findingLabel).Style(style.FontSize(12), style.TextColor(colors().Muted), style.SingleLine(true), style.Ellipsis("…"))
		case a.taskCoordinator.isRunning():
			run := a.taskCoordinator.current()
			ui.Spinner().Style(style.FontSize(11))
			ui.Text(run.displayTitle()).Style(style.FontSize(12), style.TextColor(colors().Muted), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
			stop := ui.ButtonBase().Label(taskMessage("tasksStop")).Tooltip(commandLabel("tasks.stop")).Style(style.Padding(0, 2), style.Radius(4), hoverBackground(pillColor))
			stop.Children(func() { symbolIcon(icons.Stop, 10, colors().Muted) })
			stop.OnClick(func() {
				a.stopGoTask()
			})
		case state == langserver.Failed:
			msg := name + " unavailable"
			if serverErr != nil {
				msg = name + ": " + shortErr(serverErr)
			}
			ui.Text(msg).Style(style.FontSize(12), style.TextColor(colors().Err), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
			ui.Button(locales.Retry()).Label(locales.MsgRetry()+name).Style(style.Padding(0, 6), style.FontSize(11)).OnClick(func() {
				retry()
			})
		case a.find.running:
			ui.Spinner().Style(style.FontSize(11))
			ui.Text(locales.Searching()).Style(style.FontSize(12), style.TextColor(colors().Muted))
			if a.find.cancel != nil {
				stop := ui.ButtonBase().Label(taskMessage("tasksStop")).Tooltip(locales.MsgCancelSearch()).Style(style.Padding(0, 2), style.Radius(4), hoverBackground(pillColor))
				stop.Children(func() { symbolIcon(icons.Stop, 10, colors().Muted) })
				stop.OnClick(func() {
					a.find.cancel()
				})
			}
		case state == langserver.Starting:
			ui.Spinner().Style(style.FontSize(11))
			ui.Text(locales.MsgStarting()+name+"…").Style(style.FontSize(12), style.TextColor(colors().Muted))
		case watchFailedNow:
			ui.Text(ws.toolbarLabel()).Style(style.FontSize(12), style.TextColor(colors().Err), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).Tooltip(ws.toolbarTooltip())
			ui.Button(locales.Retry()).Label(locales.MsgWatchRetryLabel()).Style(style.Padding(0, 6), style.FontSize(11)).OnClick(func() {
				a.retryFailedWatchers()
			})
		case watchHintsNow:
			ui.Text(ws.toolbarLabel()).Style(style.FontSize(12), style.TextColor(style.RGB(0xff, 0x95, 0x00)), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).Tooltip(ws.toolbarTooltip())
		case state == langserver.Degraded:
			ui.Text(locales.MsgDegraded()+name).Style(style.FontSize(12), style.TextColor(style.RGB(0xff, 0x95, 0x00)), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).Tooltip(locales.MsgDegradedExplanation())
			if retry != nil {
				ui.Button(locales.Retry()).Label(locales.MsgRetry()+name).Style(style.Padding(0, 6), style.FontSize(11)).OnClick(func() {
					retry()
				})
			}
		}
	})
}
