package app

import (
	"path/filepath"
	"see/internal/config"
	"see/locales"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"see/internal/safego"
)

// windowHost is the desktop around a project window: the window, its
// dialogs and menus, the system's trash and clipboard, and through main
// the app's other windows.
type windowHost struct {
	app *App
	win *mygo.Window
	// own is set for a project window of its own, which takes the
	// welcome window's size while it has no folder. The first window
	// leaves that to the welcome window of its own, which wins tells
	// when it shows over it.
	own          bool
	welcomeSized bool
	wins         *windows
	welcome      *mygo.Window
	// revealOpenFile brings forward another window that already has a file.
	revealOpenFile func(path string) bool
	// createProject opens a project window; setMenu builds the menu bar.
	createProject func(path string)
	setMenu       func()
	*settingsWindow
}

func newWindowHost(a *App, win *mygo.Window) *windowHost {
	return &windowHost{app: a, win: win, settingsWindow: &settingsWindow{a: a}}
}

func (h *windowHost) SetTitle(title string) {
	h.win.SetTitle(title)
	if !h.own {
		return
	}
	if want := h.app.root == "" && len(h.app.docs) == 0; want != h.welcomeSized {
		h.welcomeSized = want
		if want {
			h.win.SetSize(welcomeWidth, welcomeHeight)
			h.win.SetResizable(false)
			h.win.SetMinimizable(false)
			h.win.SetMaximizable(false)
		} else {
			h.win.SetResizable(true)
			h.win.SetMinimizable(true)
			h.win.SetMaximizable(true)
			h.win.SetSize(config.DefaultWindowWidth, config.DefaultWindowHeight)
		}
		h.win.Center()
	}
}

// Focused reports whether a window of this app has the keyboard: the
// project window, or the welcome window the primary app shows over it.
// Another project window's focus must not turn this app's notification
// into a toast the user cannot see.
func (h *windowHost) Focused() bool {
	if h.win != nil && h.win.IsFocused() {
		return true
	}
	// The welcome window draws the primary app's state, feedback included.
	return h.welcome != nil && h.welcome.IsFocused()
}

func (h *windowHost) FocusWorkspace() {
	if h.wins != nil {
		h.wins.sync()
	}
	h.win.Focus()
	h.win.Update(func() {})
}

func (h *windowHost) SetWorkspaceSize(width, height int) {
	if h.own {
		h.welcomeSized = false
		h.win.SetResizable(true)
		h.win.SetMinimizable(true)
		h.win.SetMaximizable(true)
	}
	setWorkspaceWindowSize(h.win, width, height)
}

type workspaceWindow interface {
	IsMaximized() bool
	Unmaximize()
	SetSize(width, height int)
	Center()
}

func setWorkspaceWindowSize(w workspaceWindow, width, height int) {
	// Windows keeps a hidden window zoomed when a normal size is applied to
	// it, leaving its client area at the maximized geometry after it shows.
	if w.IsMaximized() {
		w.Unmaximize()
	}
	w.SetSize(width, height)
	w.Center()
}

// popupMenu opens a native menu: PopupAt waits for the menu to close, so
// it runs off the UI thread, and its choices come back through post.
func (h *windowHost) PopupMenu(x, y int, items []*mygo.MenuItem) {
	menu := mygo.NewMenu(items)
	h.app.safeGo("app/popup-menu", func() {
		menu.PopupAt(h.win, x, y)
	})
}

// dialogParent is the window in front, which dialogs go over.
func (h *windowHost) dialogParent() *mygo.Window {
	if h.wins != nil && h.welcome != nil && h.wins.welcomeUp.Load() {
		return h.welcome
	}
	return h.win
}

func (h *windowHost) PickFolder() (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: h.dialogParent(), Title: locales.MsgOpenFolder2(), Directory: true})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

func (h *windowHost) PickFile() (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: h.dialogParent(), Title: locales.MsgOpenFile2()})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

func (h *windowHost) PickNewFile(root, name string) (string, error) {
	return mygo.Dialog.Save(newFileSaveOptions(h.win, root, name))
}

func newFileSaveOptions(parent *mygo.Window, root, name string) mygo.SaveDialogOptions {
	return mygo.SaveDialogOptions{
		Parent: parent, Title: locales.MsgSave(), DefaultPath: filepath.Join(root, name), ButtonLabel: locales.MsgSave(),
	}
}

func (h *windowHost) ConfirmDirty(message string) (int, error) {
	result, err := mygo.Dialog.Message(mygo.MessageOptions{
		Parent: h.win, Type: mygo.MessageWarning, Title: locales.MsgUnsavedChanges(),
		Message: message, Detail: locales.MsgDoYouWantToSaveYourChanges(),
		Buttons: []string{"Save", "Discard Changes", "Cancel"}, CancelButton: 2,
	})
	return result.Button, err
}

func (h *windowHost) PreviewItem(path string) error   { return mygo.Shell.PreviewItem(path) }
func (h *windowHost) TrashItem(path string) error     { return mygo.Shell.TrashItem(path) }
func (h *windowHost) CopyFiles(paths ...string) error { return mygo.Clipboard.WriteFiles(paths...) }
func (h *windowHost) CopyImage(png []byte) error      { return mygo.Clipboard.WriteImage(png) }
func (h *windowHost) SetAppearance(appearance string) { mygo.Theme.SetSource(themeSource(appearance)) }

func (h *windowHost) RevealOpenFile(path string) bool {
	return h.revealOpenFile != nil && h.revealOpenFile(path)
}

func (h *windowHost) OpenProjectWindow(path string) bool {
	if h.createProject == nil {
		return false
	}
	h.createProject(path)
	return true
}

func (h *windowHost) CloseWindow() { h.win.Close() }

func (h *windowHost) RefreshMenu() {
	if h.setMenu != nil {
		h.setMenu()
	}
}

const (
	settingsWindowWidth  = 960
	settingsWindowHeight = 720
)

// settingsWindow is an app's settings window, one at a time, its sidebar
// over the desktop's material, as macOS's System Settings, and the font
// popover over it.
type settingsWindow struct {
	a              *App
	w, fontPopover *mygo.Window
}

func (s *settingsWindow) shown() bool { return s.w != nil && !s.w.IsDestroyed() }

func (s *settingsWindow) RefreshSettings() {
	if s.shown() {
		s.w.Update(func() {})
	}
}

func (s *settingsWindow) OpenSettings() {
	if s.shown() {
		s.w.Focus()
		return
	}
	a := s.a
	a.settings = settingsState{}
	s.w = mygo.NewWindow(mygo.WindowOptions{
		Title:                locales.Settings(),
		Width:                settingsWindowWidth,
		Height:               settingsWindowHeight,
		MinWidth:             620,
		MinHeight:            400,
		TitleBarStyle:        mygo.TitleBarHidden,
		TitleBarHeight:       settingsBarHeight,
		TrafficLightPosition: &mygo.Point{X: 20, Y: (settingsBarHeight - trafficLightSize) / 2},
		Vibrancy:             mygo.VibrancySidebar,
		Content:              ui.View(a.settingsView),
	})
	current := s.w
	safego.Go("app/window_host/OpenSettings", func() {
		apps, err := mygo.Shell.InstalledApps()
		if err != nil {
			return
		}
		for _, app := range apps {
			for name, id := range externalTerminalIDs {
				if app.ID != id {
					continue
				}
				data, err := mygo.Shell.FileIcon(app.Path, 36)
				if err != nil {
					continue
				}
				current.Update(func() {
					if s.w != current || current.IsDestroyed() {
						return
					}
					if icon, err := ui.DecodeBitmap(data); err == nil {
						if a.settings.terminalIcons == nil {
							a.settings.terminalIcons = make(map[string]*ui.Bitmap)
						}
						a.settings.terminalIcons[name] = icon
					}
				})
			}
		}
	})
	if p := a.cfg.ExternalTerminalPath; p != "" {
		s.LoadTerminalIcon(p)
	}
}

func (s *settingsWindow) CloseSettings() {
	if s.shown() {
		s.w.Close()
	}
}

func (s *settingsWindow) LoadTerminalIcon(path string) {
	if !s.shown() {
		return
	}
	a, current := s.a, s.w
	safego.Go("app/window_host/LoadTerminalIcon", func() {
		data, err := mygo.Shell.FileIcon(path, 36)
		current.Update(func() {
			if s.w != current || current.IsDestroyed() || a.cfg.ExternalTerminalPath != path {
				return
			}
			if a.settings.terminalIcons == nil {
				a.settings.terminalIcons = make(map[string]*ui.Bitmap)
			}
			delete(a.settings.terminalIcons, "Custom App")
			if err == nil {
				if icon, err := ui.DecodeBitmap(data); err == nil {
					a.settings.terminalIcons["Custom App"] = icon
				}
			}
		})
	})
}

func (s *settingsWindow) PickTerminalApp() {
	if !s.shown() {
		return
	}
	a, current := s.a, s.w
	safego.Go("app/window_host/PickTerminalApp", func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: current, Title: locales.MsgChooseTerminalApp(), DefaultPath: "/Applications", Filters: []mygo.FileFilter{{Name: "Applications", Extensions: []string{"app"}}}})
		current.Update(func() {
			if s.w != current || current.IsDestroyed() {
				return
			}
			if err != nil {
				a.fail(locales.MsgCouldNotChooseTerminalApp() + err.Error())
				a.post.Post(func() {})
				return
			}
			if len(paths) == 0 {
				return
			}
			a.cfg.ExternalTerminalPath = paths[0]
			a.settingsChanged()
			s.LoadTerminalIcon(paths[0])
		})
	})
}

func (s *settingsWindow) OpenFontPopover(anchor ui.Rect, terminal bool) {
	if !s.shown() {
		return
	}
	if s.fontPopover != nil && !s.fontPopover.IsDestroyed() {
		s.fontPopover.Close()
		return
	}
	a := s.a
	a.settings.fontQuery = ""
	a.settings.fontOpen = true
	s.fontPopover = mygo.NewFlyout(mygo.FlyoutOptions{
		Parent: s.w, Anchor: mygo.Rectangle{X: int(anchor.X), Y: int(anchor.Y), Width: int(anchor.W), Height: int(anchor.H)},
		Placement: mygo.PlacementRightStart, Gap: 6, Width: 300, Height: 390,
		Focusable: true, Popover: true, Shadow: true, CornerRadius: 14,
		Content: ui.View(func() { a.fontPopover(terminal) }),
	})
	current := s.fontPopover
	current.OnClosed(func() {
		if s.fontPopover == current {
			s.fontPopover = nil
			a.settings.fontOpen = false
		}
		s.RefreshSettings()
	})
}

func (s *settingsWindow) CloseFontPopover() {
	if s.fontPopover != nil && !s.fontPopover.IsDestroyed() {
		s.fontPopover.Close()
	}
}
