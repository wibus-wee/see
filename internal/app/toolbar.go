package app

import (
	"path/filepath"
	"runtime"
	"see/internal/languages"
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

// toolbar aligns the navigator controls with the sidebar and groups the
// document navigation and editor actions over the workspace.
func (a *App) toolbar(c *ui.Context, sidebarWidth float32, vibrant bool) {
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
	width := max(closedWidth, sidebarWidth+1)
	windowWidth, _ := c.Size()
	room := windowWidth - width - bar.Right - toolbarLeftPad - toolbarRightPad
	titleRoom, actionsRoom := a.toolbarProjectWidth(c), float32(toolbarActionsRoom)
	var document *doc
	if a.root == "" {
		actionsRoom -= toolbarButtonWidth + toolbarGap
		if a.focus != nil {
			document = a.docs[tabPath(a.focus.active)]
			if document != nil {
				nameWidth, _ := c.MeasureText(0, ui.Span{Text: document.name, Size: 12, Weight: 700})
				titleRoom = min(nameWidth+16+4, 200)
			}
		}
	}
	allActions := room >= toolbarPairWidth+titleRoom+toolbarButtonWidth+actionsRoom+3*toolbarGap
	directToggles := room >= toolbarPairWidth+titleRoom+4*toolbarButtonWidth+5*toolbarGap
	projectIcon := a.root != "" && room < titleRoom+2*toolbarButtonWidth+2*toolbarGap
	quickLabel := room >= toolbarPairWidth+titleRoom+toolbarQuickWidth+actionsRoom+3*toolbarGap
	quickLeft := (room - toolbarQuickWidth) / 2
	centerQuick := quickLeft >= max(actionsRoom+toolbarGap, toolbarPairWidth+titleRoom+2*toolbarGap)
	// The sidebar runs up to the window's top edge, as macOS 27's: the
	// toolbar's hairline is under the content alone, and the sidebar's
	// header joins the navigator bar below it without a line.
	row := ui.Row(c).FillWidth().Height(max(bar.Height, toolbarHeight)).
		AlignItems(ui.Stretch).DragWindow()
	row.Children(func() {
		sidebarHeader := ui.Row(c).Width(width).Shrink(0).FillHeight().Padding(0, 0, 0, max(bar.Left, 8)+12).
			AlignItems(ui.Center)
		if a.root != "" && !a.sidebarOff {
			sidebarHeader.Background(sidebarColor(c, vibrant)).BorderWidth(0, 1, 0, 0).BorderColor(colors(c).Separator)
		} else {
			sidebarHeader.Background(colors(c).Toolbar).BorderWidth(0, 0, 1, 0).BorderColor(colors(c).Hairline)
		}
		sidebarHeader.Children(func() {
			if a.root != "" && glassToolbarButton(c, icons.Sidebar, locales.MsgNavigator(), commandLabel("navigator.toggle"), !a.sidebarOff).Clicked() {
				a.sidebarOff = !a.sidebarOff
			}
		})
		ui.Row(c).Grow(1).Basis(0).MinWidth(0).FillHeight().Padding(0, bar.Right+toolbarRightPad, 0, toolbarLeftPad).Gap(toolbarGap).AlignItems(ui.Center).Background(colors(c).Toolbar).
			BorderWidth(0, 0, 1, 0).BorderColor(colors(c).Hairline).Children(func() {
			if directToggles {
				ui.Row(c.Key("history")).Height(32).Radius(16).Padding(0, 3).AlignItems(ui.Center).Shrink(0).Material(glass.Glass{}).Children(func() {
					back := iconButtonWithState(c, icons.Back, locales.MsgBack(), locales.MsgBack(), false, len(a.hist.Back) == 0, 13)
					if back.Clicked() {
						a.goBack()
					}
					ui.Box(c).Size(1, 16).Background(colors(c).Separator)
					fwd := iconButtonWithState(c, icons.Forward, locales.MsgForward(), locales.MsgForward(), false, len(a.hist.Forward) == 0, 13)
					if fwd.Clicked() {
						a.goForward()
					}
				})
			}
			project := ui.Column(c.Key("project")).Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Start).Justify(ui.Center)
			if centerQuick {
				project.MaxWidth(quickLeft - toolbarPairWidth - 2*toolbarGap)
			}
			project.Children(func() {
				if projectIcon {
					a.projectTitle(c, true)
				} else {
					if a.root != "" {
						ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
							a.projectTitle(c, false)
							a.branchButton(c)
						})
					} else if document != nil {
						ui.Row(c.Key("document-title")).FillWidth().Height(20).Gap(4).AlignItems(ui.Center).ClipX().
							Label(document.name).Tooltip(document.name).Children(func() {
							fileIcon(c, document.name, 16)
							ui.Text(c, document.name).FontSize(12).Bold().SingleLine().TruncateMiddle().MinWidth(0).Shrink(1)
						})
					}
					a.activityView(c)
				}
			})
			if centerQuick {
				ui.Box(c).Grow(1)
			} else {
				a.quickButton(c, quickLabel)
			}
			if allActions {
				ui.Row(c.Key("splits")).Height(32).Radius(16).Padding(0, 3).AlignItems(ui.Center).Shrink(0).Material(glass.Glass{}).Children(func() {
					if iconButton(c, icons.SplitH, commandLabel("editorGroup.splitRight"), commandLabel("editorGroup.addRight")+" ("+keyLabel("Cmd+", "D")+")", false).Clicked() {
						a.splitActive(sideRight)
					}
					if iconButton(c, icons.SplitV, commandLabel("editorGroup.splitDown"), commandLabel("editorGroup.addBelow")+" ("+keyLabel("Cmd+Shift+", "D")+")", false).Clicked() {
						a.splitActive(sideBottom)
					}
				})
				if a.root != "" {
					logOn := a.focus != nil && a.focus.active == gitLogTab && a.focus.diffs[gitLogTab] != nil
					logButton := glassToolbarButton(c.Key("log"), icons.Git, locales.MsgShowLog(),
						locales.MsgShowTheLogInATab()+" ("+keyLabel("Cmd+Shift+", "L")+")", logOn).Disabled(a.git.root == "")
					if logButton.Clicked() {
						a.openGitLog()
					}
				}
			}
			if directToggles {
				if glassToolbarButton(c.Key("terminal"), icons.Panel, locales.Terminal(), commandLabel("terminal.toggle")+" ("+keyLabel("Cmd+Shift+", "Y")+")", a.term.open).Clicked() {
					a.toggleTerminal()
				}
				inspectorButton := glassToolbarButton(c.Key("inspector"), icons.Inspector, inspectorText("inspectorPane"), inspectorText("inspectorShowTip"), a.inspectorOpen())
				ui.DragOver[*navigatorDrag](inspectorButton)
				if drag, ok := ui.Drop[*navigatorDrag](inspectorButton); ok {
					a.queueNavigatorDrop(drag.navigator)
				}
				if inspectorButton.Clicked() {
					a.toggleInspector()
				}
			}
			if !allActions {
				a.toolbarMore(c, directToggles, projectIcon)
			}
		})
		if centerQuick {
			a.quickButton(c, true).Absolute().Left(width + toolbarLeftPad + quickLeft).Top((max(bar.Height, toolbarHeight) - toolbarButtonWidth) / 2)
		}
	})
}

func (a *App) toolbarProjectWidth(c *ui.Context) float32 {
	if a.root == "" {
		return 0
	}
	title, _ := c.MeasureText(0, ui.Span{Text: a.workspaceTitle(), Weight: 700})
	width := title + 5 + 4 + 9 // project button padding, gap and chevron
	if a.git.branch != "" {
		branch, _ := c.MeasureText(0, ui.Span{Text: a.git.branch, Size: 11})
		width += 4 + branch + 6 + 11 + 8 + 8 // between-button gap, padding, icons and inner gaps
		if count := aheadBehind(a.git.ahead, a.git.behind); count != "" {
			counter, _ := c.MeasureText(0, ui.Span{Text: count, Size: 10})
			width += 4 + counter
		}
	}
	return min(max(112, width+2), 200)
}

func (a *App) quickButton(c *ui.Context, showLabel bool) ui.Element {
	quick := ui.ButtonBase(c.Key("quick")).Size(toolbarButtonWidth, toolbarButtonWidth).Radius(16).Shrink(0).KeepFocus().Center().
		Label(locales.MsgOpenQuickly()).Tooltip(locales.MsgOpenQuickly2() + keyLabel("Cmd+Shift+", "O") + ")").Material(glass.Glass{Interactive: true})
	if showLabel {
		quick.Width(toolbarQuickWidth).Padding(0, 12)
	}
	quick.Children(func() {
		ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
			symbolIcon(c, icons.SearchSolid, 15, colors(c).Text)
			if showLabel {
				ui.Text(c, locales.MsgOpenQuickly()).FontSize(12).SingleLine().Shrink(1)
			}
		})
	})
	if quick.Clicked() {
		a.openQuickly()
	}
	return quick
}

func (a *App) toolbarMore(c *ui.Context, directToggles, projectIcon bool) {
	label := toolbarMoreLabel()
	button := ui.ButtonBase(c.Key("more")).Label(label).Tooltip(label).Size(toolbarButtonWidth, toolbarButtonWidth).
		Radius(16).Center().Shrink(0).KeepFocus().Material(glass.Glass{Interactive: true})
	button.Children(func() { symbolIcon(c, icons.Ellipsis, 16, colors(c).Text) })
	anchor := button.Bounds()
	if !directToggles {
		ui.DragOver[*navigatorDrag](button)
		if drag, ok := ui.Drop[*navigatorDrag](button); ok {
			a.queueNavigatorDrop(drag.navigator)
		}
	}
	button.PopoverMenuButton(func(m *ui.Menu) {
		if !directToggles {
			if m.Item(locales.MsgBack()).Disabled(len(a.hist.Back) == 0).Chosen() {
				a.goBack()
			}
			if m.Item(locales.MsgForward()).Disabled(len(a.hist.Forward) == 0).Chosen() {
				a.goForward()
			}
			m.Separator()
		}
		if projectIcon && a.git.branch != "" {
			if m.Item(locales.MsgSwitchBranch()).Chosen() {
				a.openBranchPicker(anchor)
			}
			m.Separator()
		}
		if m.Item(commandLabel("editorGroup.splitRight")).Chosen() {
			a.splitActive(sideRight)
		}
		if m.Item(commandLabel("editorGroup.splitDown")).Chosen() {
			a.splitActive(sideBottom)
		}
		if a.root != "" && m.Item(locales.MsgShowLog()).Disabled(a.git.root == "").Chosen() {
			a.openGitLog()
		}
		if !directToggles {
			m.Separator()
			if m.Item(commandLabel("terminal.toggle")).Checked(a.term.open).Chosen() {
				a.toggleTerminal()
			}
			if m.Item(inspectorText("inspectorPane")).Checked(a.inspectorOpen()).Chosen() {
				a.toggleInspector()
			}
		}
	}, ui.PopoverMenuButtonOptions{Panel: popoverMenuPanel})
}

// projectTitle is the toolbar's project name, as Peek's: a click opens a
// native menu of the recent folders, with the one open checked, so the
// window's title is also the way between projects.
func (a *App) projectTitle(c *ui.Context, iconOnly bool) {
	titlePath := a.workspaceID
	if titlePath == "" {
		titlePath = a.root
	}
	b := ui.ButtonBase(c).Label(locales.MsgSwitchProject()).Tooltip(tildePath(titlePath)).
		Padding(0, 5, 0, 0).Radius(6).Shrink(1).Bind(&a.titleButton)
	if iconOnly {
		b.Size(toolbarButtonWidth, toolbarButtonWidth).Padding(0).Center().Radius(16).Shrink(0).
			Material(glass.Glass{Interactive: true})
	}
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
		if iconOnly {
			symbolIcon(c, icons.Folder, 16, colors(c).Text)
			return
		}
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Text(c, a.workspaceTitle()).Bold().SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
			symbolIcon(c, icons.Chevron, 9, colors(c).Dim).Shrink(0)
		})
	})
}

func (a *App) projectPopoverMenu(m *ui.Menu) {
	for _, p := range a.cfg.Recent {
		p := p
		if m.Item(projectLabel(a.cfg.Recent, p)).ID(p).Radio(p == a.workspaceID).Tooltip(p).Chosen() {
			a.openRecent(p)
		}
	}
	if len(a.cfg.Recent) > 0 {
		m.Separator()
	}
	if m.Item(locales.MsgOpenFolder()).Shortcut(ui.Cmd, ui.KeyO).Chosen() {
		a.openFolderDialog()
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
		Accelerator: "CmdOrCtrl+O",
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
	case languages.SwiftLanguage(path) != "":
		state, serverErr, name, retry = a.swiftState, a.swiftErr, "sourcekit-lsp", a.retrySwiftLSP
	case languages.CMakeLanguage(path) != "":
		state, serverErr, name, retry = a.cmakeState, a.cmakeErr, "cmake-language-server", a.retryCMake
	}
	if m := a.customServerFor(path); m != nil {
		idx := a.customIndex(m)
		st := a.customStates[idx]
		state, serverErr, name = st.state, st.err, a.customLSPSpecs[idx].Name
		retry = func() { a.retryCustomLSP(idx) }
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
			stop.Children(func() { symbolIcon(c, icons.Stop, 10, colors(c).Muted) })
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
				stop.Children(func() { symbolIcon(c, icons.Stop, 10, colors(c).Muted) })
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
