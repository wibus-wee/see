package app

import (
	"sync/atomic"

	"github.com/egoist/mygo/ui"
)

// The app's two windows, as Xcode's: the main window while a folder is
// open, and the welcome window, which shows at launch, over the main
// window when asked for (⇧⌘1), and again once the folder closes. Closing
// the welcome window leaves the app running in the background.

// window is what windows does with a window: *mygo.Window, or a fake in
// tests.
type window interface {
	Show()
	Hide()
	Update(fn func())
}

type windows struct {
	a                       *App
	main, welcome           window
	mainShown, welcomeShown bool
	welcomeUp               atomic.Bool // the welcome window shows, for other goroutines
}

// sync shows and hides the windows as the app's state says: run it after
// whatever may change the state, as each window's frame and the results
// of background work. from is the window that drew just now, or nil.
func (w *windows) sync() {
	a := w.a
	// A folder or an open file makes the main window, with or without the
	// welcome window over it; a folderless window keeps it for what it
	// still shows, as `see --diff` tabs and untitled documents.
	// Otherwise closing the welcome window leaves the app with no window
	// up, as Xcode does, rather than an empty one.
	wantMain := a.root != "" || len(a.docs) > 0 || a.hasTabs()
	wantWelcome := a.showWelcome.Get()
	// Show before hiding, so that the app always has a window up while it
	// switches from one to the other.
	if wantWelcome && !w.welcomeShown {
		w.welcome.Show()
	}
	if wantMain && !w.mainShown {
		w.main.Show()
	}
	if !wantMain && w.mainShown {
		w.main.Hide()
	}
	if !wantWelcome && w.welcomeShown {
		w.welcome.Hide()
	}
	w.mainShown, w.welcomeShown = wantMain, wantWelcome
	w.welcomeUp.Store(wantWelcome)

	// The other window draws what changed here, as a folder opened from
	// the welcome window, or the recent folders after one opens; only when
	// it changed, or the two would draw each other forever.
}

func (w *windows) hasMainContent() bool {
	return w.a.root != "" || len(w.a.docs) > 0 || w.a.hasTabs()
}

func (w *windows) closeWelcome(keepRunning bool) (quit bool) {
	w.a.showWelcome.Set(false)
	w.sync()
	return !w.hasMainContent() && !keepRunning
}

// closeMain is the main window's close button: it closes the folder (or
// standalone tabs in a folderless primary window) and goes back to the welcome
// window.
func (w *windows) closeMain() {
	if !w.hasMainContent() {
		w.sync()
		return
	}
	w.a.closeWindow(w.sync)
	w.sync()
}

// reopen brings a window back when the app is activated with none showing,
// as by a click on its Dock icon.
func (w *windows) reopen() {
	if w.a.root == "" {
		w.a.showWelcome.Set(true)
	} else {
		w.mainShown = false // shown again
	}
	w.sync()
}

// welcomeView is the welcome window's content.
func (a *App) welcomeView() {
	a.applyAppearance(ui.Current())
	a.feedbackView()
	a.welcomeShortcuts(false)
	a.welcomeWindow()
	a.whatsNewPanel()
}
