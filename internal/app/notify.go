package app

import (
	"strconv"
	"strings"

	"see/internal/safego"
	"see/locales"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
)

// Desktop notifications, the Settings → Notifications switches wired up:
// a terminal asking for attention, a task that finished, and a fetch that
// found incoming commits. A task and a fetch stay quiet while this app's
// window has the keyboard; a terminal turns its bell into a toast there,
// since an agent's finish would otherwise be lost.

// notifyFocused reports whether this app's window has the keyboard. It is
// the host's Focused in the app; tests set the focus they want.
var notifyFocused = func(a *App) bool { return a.host.Focused() }

// notifySend shows a notification; it is mygo.NewNotification + Show in
// the app, so tests see what would reach the desktop. Show runs off the
// UI thread: on macOS the first notification waits for the user's
// authorization answer.
var notifySend = func(title, body string, silent bool) {
	safego.Go("app/notify", func() {
		_ = mygo.NewNotification(mygo.NotificationOptions{Title: title, Body: body, Silent: silent}).Show()
	})
}

// notifyBeep plays the system alert sound, mygo.Shell.Beep's in the app:
// an agent finishing rings even while the window has the keyboard, where
// there is no notification to carry a sound.
var notifyBeep = func() { mygo.Shell.Beep() }

// notifyDockBadge and notifyDockBounce are the Dock icon's attention
// requests, mygo.App.Dock's in the app; tests record them.
var (
	notifyDockBadge  = func(text string) { mygo.App.Dock.SetBadge(text) }
	notifyDockBounce = func() { mygo.App.Dock.Bounce(false) }
)

// notify shows a notification, and bounces the Dock icon when the user
// asked for it, while the window is unfocused.
func (a *App) notify(title, body string) {
	if notifyFocused(a) {
		return
	}
	a.sendNotification(title, body, !a.cfg.NotifySound)
}

// sendNotification shows a notification and bounces the Dock icon when
// the user asked for it. The caller has already decided the window lacks
// the keyboard: reading the focus again here could leave the notification
// with no output at all when it changes in between.
func (a *App) sendNotification(title, body string, silent bool) {
	notifySend(title, body, silent)
	if a.cfg.BounceDock {
		notifyDockBounce()
	}
}

// notifyTaskDone reports a finished build or test, the NotifyDone and
// NotifyFailed switches picking which results reach the desktop.
func (a *App) notifyTaskDone(run *taskRun) {
	if run.status == "taskCancelled" {
		return
	}
	if run.status == "taskFailed" && !a.cfg.NotifyFailed ||
		run.status == "taskSucceeded" && !a.cfg.NotifyDone {
		return
	}
	body := "go " + strings.Join(run.kind.Args(), " ") + " — " + taskMessage(run.status)
	a.notify(appName(), body)
}

// notifyTerminal reports a terminal's bell or notification escape: a
// window with the keyboard gets an in-app toast, and an unfocused one a
// desktop notification under NotifyWaiting. An agent that finishes while
// the user reads elsewhere in the window must still say so; the switch
// keeps the system quiet, not the app.
func (a *App) notifyTerminal(title, body string) {
	a.notifyTerminalFrom("", title, body, isAgentTitle(title))
}

// notifyPaneTerminal is notifyTerminal for one pane: its toast carries
// the pane's identity, so two panes saying the same thing stay apart
// while the same pane's repeated bell refreshes one toast. The title the
// pane reported and the event's own both name an agent, since a program
// that sets no title still sends its escape's.
func (a *App) notifyPaneTerminal(p *termPane, title, body string) {
	a.notifyTerminalFrom("terminal:"+strconv.Itoa(p.id), title, body, isAgentTitle(p.title) || isAgentTitle(title))
}

// notifyTerminalFrom does the work; an empty id names the toast by its
// text, as flash does. The switches govern desktop notifications alone: a
// window with the keyboard keeps its toast even with them off, since an
// agent finishing must not be silent to a user who kept the system quiet.
// An agent's completion rings either way: the user asked to hear the work
// they handed off finish, so it bypasses both switches.
func (a *App) notifyTerminalFrom(id, title, body string, agent bool) {
	// One focus read decides the branch: notify re-reads it and can return
	// when the window gains the keyboard in between, dropping the event.
	focused := notifyFocused(a)
	if !focused && !agent && !a.cfg.NotifyWaiting {
		return
	}
	if title == "" {
		title = appName()
	}
	if body == "" {
		body = notifyMessage("notifyTerminalBell", nil)
	}
	if focused {
		a.flashKeyed(id, title+" — "+body)
		if agent {
			notifyBeep()
		}
		return
	}
	// An agent's completion rings under either switch, a terminal's only
	// when the user asked for notification sounds.
	a.sendNotification(title, body, !agent && !a.cfg.NotifySound)
}

// notifyIncoming announces commits a background fetch discovered: a
// badge and a bounce of the Dock icon as their switches say, while the
// window is unfocused. notifiedBehind is the count already told, so
// fetches finding nothing new stay quiet; the window's focus, or the
// count coming back down, resets it.
func (a *App) notifyIncoming(behind int) {
	if behind <= a.git.notifiedBehind {
		return
	}
	a.git.notifiedBehind = behind
	if notifyFocused(a) {
		return
	}
	if a.cfg.DockBadge {
		notifyDockBadge("●")
	}
	if a.cfg.BounceDock {
		notifyDockBounce()
	}
}

// clearNotifyIncoming drops the badge incoming commits left once the
// window has the user's attention, and lets a later fetch tell again.
func (a *App) clearNotifyIncoming() {
	a.git.notifiedBehind = 0
	notifyDockBadge("")
}

func notifyMessage(key string, args map[string]any) string {
	return locales.Catalog.Format(i18n.Locale(), key, args)
}
