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

// toolbar aligns the navigator controls with the sidebar and groups the
// document navigation and editor actions over the workspace.
func (a *App) toolbar(sidebarWidth float32, vibrant bool) {
	c := ui.Current()
	// TODO(mygo 1.0): c.TitleBar() returns a ui.Reader[ui.TitleBar] in 1.0: read it with Get in a binding to follow it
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
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	windowWidth, _ := c.Size()
	room := windowWidth - width - bar.Right - toolbarLeftPad - toolbarRightPad
	titleRoom, actionsRoom := a.toolbarProjectWidth(), float32(toolbarActionsRoom)
	var document *doc
	if a.root == "" {
		actionsRoom -= toolbarButtonWidth + toolbarGap
		if a.focus != nil {
			document = a.docs[tabPath(a.focus.active)]
			if document != nil {
				// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
				nameWidth, _ := c.MeasureText(0, ui.Span{Text: document.name, Style: style.Of(style.FontSize(12), style.FontWeight(700))})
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
	// TODO(mygo 1.0): .Height(max(bar.Height, toolbarHeight)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	row := ui.Row().Style(style.Width(style.Fill), style.Height(max(bar.Height, toolbarHeight)), style.Align(style.Stretch)).DragWindow()
	row.Children(func() {
		// TODO(mygo 1.0): .Width(width) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Padding(max(bar.Left, 8) + 12) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		sidebarHeader := ui.Row().Style(style.Width(width), style.NoShrink(true), style.Height(style.Fill), style.Padding(0, 0, 0, max(bar.Left, 8)+12), style.Align(style.Center))
		if a.root != "" && !a.sidebarOff {
			// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			sidebarHeader.Background(sidebarColor(vibrant)).BorderWidth(0, 1, 0, 0).BorderColor(colors().Separator)
		} else {
			// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			sidebarHeader.Background(colors().Toolbar).BorderWidth(0, 0, 1, 0).BorderColor(colors().Hairline)
		}
		sidebarHeader.Children(func() {
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			if a.root != "" && glassToolbarButton(icons.Sidebar, locales.MsgNavigator(), commandLabel("navigator.toggle"), !a.sidebarOff).Clicked() {
				a.sidebarOff = !a.sidebarOff
			}
		})
		// TODO(mygo 1.0): .Padding(bar.Right + toolbarRightPad) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(colors().Toolbar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .BorderColor(colors().Hairline) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Height(style.Fill), style.Padding(0, bar.Right+toolbarRightPad, 0, toolbarLeftPad), style.Gap(toolbarGap), style.Align(style.Center), style.Background(colors().Toolbar), style.BorderColor(colors().Hairline), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if directToggles {
				ui.Row().Key("history").Style(style.Height(32), style.Radius(16), style.Padding(0, 3), style.Align(style.Center), style.NoShrink(true)).Material(glass.Glass{}).Children(func() {
					back := iconButtonWithState(icons.Back, locales.MsgBack(), locales.MsgBack(), false, len(a.hist.Back) == 0, 13)
					back.OnClick(func() {
						a.goBack()
					})
					// TODO(mygo 1.0): .Background(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Style(style.Width(1), style.Height(16), style.Background(colors().Separator))
					fwd := iconButtonWithState(icons.Forward, locales.MsgForward(), locales.MsgForward(), false, len(a.hist.Forward) == 0, 13)
					fwd.OnClick(func() {
						a.goForward()
					})
				})
			}
			project := ui.Column().Key("project").Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Align(style.Start), style.Justify(style.Center))
			if centerQuick {
				// TODO(mygo 1.0): .MaxWidth is an attribute now: put s.MaxWidth(…) in the element's Style, given a signal or a function of the state
				project.MaxWidth(quickLeft - toolbarPairWidth - 2*toolbarGap)
			}
			project.Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if projectIcon {
					a.projectTitle(true)
				} else {
					if a.root != "" {
						ui.Row().Style(style.Width(style.Fill), style.Gap(4), style.Align(style.Center)).Children(func() {
							a.projectTitle(false)
							a.branchButton()
						})
					} else if document != nil {
						ui.Row().Key("document-title").Style(style.Width(style.Fill), style.Height(20), style.Gap(4), style.Align(style.Center), style.Overflow(style.ClipX)).
							Label(document.name).Tooltip(document.name).Children(func() {
							fileIcon(document.name, 16)
							ui.Text(document.name).Style(style.FontSize(12), style.FontWeight(style.Bold), style.SingleLine(true), style.MinWidth(0), style.Shrink(1)).TruncateMiddle()
						})
					}
					a.activityView()
				}
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if centerQuick {
				ui.Box().Style(style.Grow(1))
			} else {
				a.quickButton(quickLabel)
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if allActions {
				ui.Row().Key("splits").Style(style.Height(32), style.Radius(16), style.Padding(0, 3), style.Align(style.Center), style.NoShrink(true)).Material(glass.Glass{}).Children(func() {
					iconButton(icons.SplitH, commandLabel("editorGroup.splitRight"), commandLabel("editorGroup.addRight")+" ("+keyLabel("Cmd+", "D")+")", false).OnClick(func() {
						a.splitActive(sideRight)
					})
					iconButton(icons.SplitV, commandLabel("editorGroup.splitDown"), commandLabel("editorGroup.addBelow")+" ("+keyLabel("Cmd+Shift+", "D")+")", false).OnClick(func() {
						a.splitActive(sideBottom)
					})
				})
				if a.root != "" {
					logOn := a.focus != nil && a.focus.active == gitLogTab && a.focus.diffs[gitLogTab] != nil
					// TODO(mygo 1.0): glassToolbarButton no longer takes a context: give the key to the element it makes with .Key
					logButton := glassToolbarButton(icons.Git, locales.MsgShowLog(),
						locales.MsgShowTheLogInATab()+" ("+keyLabel("Cmd+Shift+", "L")+")", logOn).Disabled(a.git.root == "")
					logButton.OnClick(func() {
						a.openGitLog()
					})
				}
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if directToggles {
				// TODO(mygo 1.0): glassToolbarButton no longer takes a context: give the key to the element it makes with .Key
				glassToolbarButton(icons.Panel, locales.Terminal(), commandLabel("terminal.toggle")+" ("+keyLabel("Cmd+Shift+", "Y")+")", a.term.open).OnClick(func() {
					a.toggleTerminal()
				})
				// TODO(mygo 1.0): glassToolbarButton no longer takes a context: give the key to the element it makes with .Key
				inspectorButton := glassToolbarButton(icons.Inspector, inspectorText("inspectorPane"), inspectorText("inspectorShowTip"), a.inspectorOpen())
				// TODO(mygo 1.0): ui.DragOver is gone: use el.OnDragOver(func(v T, over bool) { … })
				ui.DragOver[*navigatorDrag](inspectorButton)
				// TODO(mygo 1.0): ui.Drop is gone: use el.OnDrop(func(v T, at ui.Point) { … })
				if drag, ok := ui.Drop[*navigatorDrag](inspectorButton); ok {
					a.queueNavigatorDrop(drag.navigator)
				}
				inspectorButton.OnClick(func() {
					a.toggleInspector()
				})
			}
			if !allActions {
				a.toolbarMore(directToggles, projectIcon)
			}
		})
		if centerQuick {
			// TODO(mygo 1.0): .Left(width + toolbarLeftPad + quickLeft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Top((max(bar.Height, toolbarHeight) - toolbarButtonWidth) / 2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			a.quickButton(true).Style(style.Position(style.Absolute), style.Left(width+toolbarLeftPad+quickLeft), style.Top((max(bar.Height, toolbarHeight)-toolbarButtonWidth)/2))
		}
	})
}

func (a *App) toolbarProjectWidth() float32 {
	c := ui.Current()
	if a.root == "" {
		return 0
	}
	// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
	title, _ := c.MeasureText(0, ui.Span{Text: a.workspaceTitle(), Style: style.FontWeight(700)})
	width := title + 5 + 4 + 9 // project button padding, gap and chevron
	if a.git.branch != "" {
		branch, _ := c.MeasureText(0, ui.Span{Text: a.git.branch, Style: style.FontSize(11)})
		width += 4 + branch + 6 + 11 + 8 + 8 // between-button gap, padding, icons and inner gaps
		if count := aheadBehind(a.git.ahead, a.git.behind); count != "" {
			counter, _ := c.MeasureText(0, ui.Span{Text: count, Style: style.FontSize(10)})
			width += 4 + counter
		}
	}
	return min(max(112, width+2), 200)
}

func (a *App) quickButton(showLabel bool) ui.Element {
	quick := ui.ButtonBase().Key("quick").Style(style.Width(toolbarButtonWidth), style.Height(toolbarButtonWidth), style.Radius(16), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).KeepFocus().
		Label(locales.MsgOpenQuickly()).Tooltip(locales.MsgOpenQuickly2() + keyLabel("Cmd+Shift+", "O") + ")").Material(glass.Glass{Interactive: true})
	if showLabel {
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
		quick.Width(toolbarQuickWidth).Padding(0, 12)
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

func (a *App) toolbarMore(directToggles, projectIcon bool) {
	label := toolbarMoreLabel()
	button := ui.ButtonBase().Key("more").Label(label).Tooltip(label).Style(style.Width(toolbarButtonWidth), style.Height(toolbarButtonWidth), style.Radius(16), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).KeepFocus().Material(glass.Glass{Interactive: true})
	button.Children(func() { symbolIcon(icons.Ellipsis, 16, colors().Text) })
	anchor := button.Bounds()
	if !directToggles {
		// TODO(mygo 1.0): ui.DragOver is gone: use el.OnDragOver(func(v T, over bool) { … })
		ui.DragOver[*navigatorDrag](button)
		// TODO(mygo 1.0): ui.Drop is gone: use el.OnDrop(func(v T, at ui.Point) { … })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if drag, ok := ui.Drop[*navigatorDrag](button); ok {
			a.queueNavigatorDrop(drag.navigator)
		}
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
				a.openBranchPicker(anchor)
			})
			m.Separator()
		}
		m.Item(commandLabel("editorGroup.splitRight")).OnClick(func() {
			a.splitActive(sideRight)
		})
		m.Item(commandLabel("editorGroup.splitDown")).OnClick(func() {
			a.splitActive(sideBottom)
		})
		// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
		if a.root != "" && m.Item(locales.MsgShowLog()).Disabled(a.git.root == "").Chosen() {
			a.openGitLog()
		}
		if !directToggles {
			m.Separator()
			m.Item(commandLabel("terminal.toggle")).Checked(a.term.open).OnClick(func() {
				a.toggleTerminal()
			})
			m.Item(inspectorText("inspectorPane")).Checked(a.inspectorOpen()).OnClick(func() {
				a.toggleInspector()
			})
		}
	}, ui.PopoverMenuButtonOptions{Panel: popoverMenuPanel})
}

// projectTitle is the toolbar's project name, as Peek's: a click opens a
// native menu of the recent folders, with the one open checked, so the
// window's title is also the way between projects.
func (a *App) projectTitle(iconOnly bool) {
	titlePath := a.workspaceID
	if titlePath == "" {
		titlePath = a.root
	}
	// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
	b := ui.ButtonBase().Label(locales.MsgSwitchProject()).Tooltip(tildePath(titlePath)).
		Style(style.Padding(0, 5, 0, 0), style.Radius(6), style.Shrink(1)).Bind(&a.titleButton)
	if iconOnly {
		// TODO(mygo 1.0): .Shrink is an attribute now: put s.Shrink(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Center is an attribute now: put s.Align(s.Center), s.Justify(s.Center) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Size is an attribute now: put s.Width(…), s.Height(…) in the element's Style, given a signal or a function of the state
		b.Size(toolbarButtonWidth, toolbarButtonWidth).Padding(0).Center().Radius(16).Shrink(0).
			Material(glass.Glass{Interactive: true})
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	if b.Hovered() || b.Pressed() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(colors().Pill)
	}
	if runtime.GOOS == "linux" {
		b.PopoverMenuButton(a.projectPopoverMenu, ui.PopoverMenuButtonOptions{Open: &a.titleOpen, Panel: popoverMenuPanel})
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
			ui.Text(a.workspaceTitle()).Style(style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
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
	m.Item(locales.MsgOpenFolder()).Shortcut(ui.Cmd, ui.KeyO).OnClick(func() {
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
func (a *App) modeSwitch() {
	c := ui.Current()
	t := c.Theme()
	const pad, inset = 12, 2
	var widest float32
	for _, label := range []string{locales.Files(), locales.Find()} {
		// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
		w, _ := c.MeasureText(0, ui.Span{Text: label, Style: style.FontSize(t.FontSize)})
		widest = max(widest, w)
	}
	track, chosen := style.Palette.Text.Alpha(0.06), style.Palette.Background
	if t.Dark {
		track, chosen = style.Palette.Text.Alpha(0.10), style.Palette.Text.Alpha(0.24)
	}
	// TODO(mygo 1.0): ui.SegmentedBase takes a signal in 1.0, not a pointer: keep a.navigator in a *ui.Signal and pass it
	parts := ui.SegmentedBase(&a.navigator)
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .AlignItems is an attribute now: put s.Align(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
	parts.Group.Height(24).AlignItems(style.Stretch).Padding(inset).Gap(inset).Radius(7).Background(track)
	if c.Preferences().HighContrast {
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		parts.Group.Border(1, style.Palette.Border)
	}
	parts.Group.Children(func() {
		for i, label := range []string{locales.Files(), locales.Find()} {
			// TODO(mygo 1.0): .Segment() takes no index in 1.0: the first call makes segment 0, the next segment 1, so call it in their order (it was i)
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
			s := parts.Segment().Width(widest + 2*pad).Radius(5).TextColor(style.Palette.Text)
			if i == a.navigator {
				s.Background(chosen).Shadow(0, 1, 2, 0, style.RGBA(0, 0, 0, 0.15))
			}
			s.Children(func() { ui.Text(label).Style(style.FontSize(t.FontSize), style.SingleLine(true)) })
		}
	})
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	if parts.Group.Changed() {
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

func (a *App) activityView() {
	state, serverErr, name, retry := a.activeServer()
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
		case state == langserver.Failed, a.watchErr != nil:
			dot = colors().Err
		case state == langserver.Degraded:
			dot = style.RGB(0xff, 0x95, 0x00)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if dot != colors().Muted {
			// TODO(mygo 1.0): .Background(dot) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(dot), style.NoShrink(true))
		}
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case a.finding:
			ui.Spinner().Style(style.FontSize(11))
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(a.findingLabel).Style(style.FontSize(12), style.TextColor(colors().Muted), style.SingleLine(true), style.Ellipsis("…"))
		case a.task != nil && a.task.status == "taskRunning":
			ui.Spinner().Style(style.FontSize(11))
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("go "+strings.Join(a.task.kind.Args(), " ")).Style(style.FontSize(12), style.TextColor(colors().Muted), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
			stop := ui.ButtonBase().Label(taskMessage("tasksStop")).Tooltip(commandLabel("tasks.stop")).Style(style.Padding(0, 2), style.Radius(4))
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if stop.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				stop.Background(colors().Pill)
			}
			stop.Children(func() { symbolIcon(icons.Stop, 10, colors().Muted) })
			stop.OnClick(func() {
				a.stopGoTask()
			})
		case state == langserver.Failed:
			msg := name + " unavailable"
			if serverErr != nil {
				msg = name + ": " + shortErr(serverErr)
			}
			// TODO(mygo 1.0): .TextColor(colors().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(msg).Style(style.FontSize(12), style.TextColor(colors().Err), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
			ui.Button(locales.Retry()).Label(locales.MsgRetry()+name).Style(style.Padding(0, 6), style.FontSize(11)).OnClick(func() {
				retry()
			})
		case a.find.running:
			ui.Spinner().Style(style.FontSize(11))
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.Searching()).Style(style.FontSize(12), style.TextColor(colors().Muted))
			if a.find.cancel != nil {
				stop := ui.ButtonBase().Label(taskMessage("tasksStop")).Tooltip(locales.MsgCancelSearch()).Style(style.Padding(0, 2), style.Radius(4))
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if stop.Hovered() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					stop.Background(colors().Pill)
				}
				stop.Children(func() { symbolIcon(icons.Stop, 10, colors().Muted) })
				stop.OnClick(func() {
					a.find.cancel()
				})
			}
		case state == langserver.Starting:
			ui.Spinner().Style(style.FontSize(11))
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.MsgStarting()+name+"…").Style(style.FontSize(12), style.TextColor(colors().Muted))
		case a.watchErr != nil:
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.MsgNotWatchingForChanges()).Style(style.FontSize(12), style.TextColor(colors().Muted)).Tooltip(a.watchErr.Error())
		case state == langserver.Degraded:
			ui.Text(locales.MsgDegraded()+name).Style(style.FontSize(12), style.TextColor(style.RGB(0xff, 0x95, 0x00))).Tooltip(locales.MsgDegradedExplanation())
		}
	})
}
