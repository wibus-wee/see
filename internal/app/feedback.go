package app

import (
	"log/slog"
	"time"

	"github.com/egoist/mygo/ui"
)

// Feedback to the user follows attention semantics. A success and a
// failure are outcomes: they need nothing from the user, so they go to
// self-erasing toasts. A note is information that is neither: nothing
// was found, a server is not ready, a command does not apply — shown as
// a toast of its own kind so it does not wear the success's checkmark,
// which would say the thing it reports did not happen went well.
// Failures carry the recovery the call site offers, as Retry or Review,
// riding along as the toast's action. No feedback blocks the window or
// waits for a dismissal.
//
// Feedback is produced in business logic, often in post callbacks, but
// toasts are only callable while the view builds: flash, note and fail
// only record, and drainFeedback converts the events to toasts in the
// view pass, the pattern counterpartFeedback uses.
type feedbackState struct {
	events   []feedbackEvent
	windows  []*ui.Context
	onRecord func(feedbackEntry)
}

// feedbackKind is what an event reports: an outcome that went well, a
// neutral note, or a failure.
type feedbackKind uint8

const (
	feedbackSuccess feedbackKind = iota
	feedbackNote
	feedbackFailure
)

// feedbackEvent is one piece of feedback as reported: a success, a note,
// or a failure with the recovery the call site offers. id names the
// toast: events with the same id refresh one toast, so a repeated action
// does not stack, while two terminals saying the same thing stay apart.
type feedbackEvent struct {
	id     string
	msg    string
	kind   feedbackKind
	action *action
}

// feedbackEntry is one piece of feedback as reported, for feedbackState.onRecord.
type feedbackEntry struct {
	msg  string
	kind feedbackKind
}

// feedbackActionTime is how long a toast with an action shows, time
// enough for the user to reach the button.
const feedbackActionTime = 8 * time.Second

// flash records a success for the next frame's toasts. The text names the
// toast, so repeating it refreshes one toast.
func (a *App) flash(msg string) { a.flashKeyed(msg, msg) }

// flashKeyed records a success whose toast id differs from its text, as a
// terminal's: the same pane's repeated bell refreshes its toast, another
// pane's does not.
func (a *App) flashKeyed(id, msg string) {
	a.record(feedbackEvent{id: id, msg: msg, kind: feedbackSuccess})
}

// note records a neutral piece of information for the next frame's
// toasts: nothing was found, a server is not ready, a command does not
// apply. It is not a success, which would claim the thing it reports did
// not happen went well, and not a failure, which would ask for attention
// nothing needs.
func (a *App) note(msg string) {
	a.record(feedbackEvent{msg: msg, kind: feedbackNote})
}

// noteAction is note with an action the user runs from the toast, as
// View What's New on the post-update notice.
func (a *App) noteAction(msg string, act action) {
	a.record(feedbackEvent{msg: msg, kind: feedbackNote, action: &act})
}

// fail records a failure or warning for the next frame's toasts. The
// toast shows long enough to read; the failure does not stay until the
// user dismisses it, as nothing the window shows blocks the work.
func (a *App) fail(msg string) {
	a.record(feedbackEvent{msg: msg, kind: feedbackFailure})
}

// failAction is fail with the recovery the user runs from the toast, as
// Retry of a failed save.
func (a *App) failAction(msg string, recovery action) {
	a.record(feedbackEvent{msg: msg, kind: feedbackFailure, action: &recovery})
}

func (a *App) record(e feedbackEvent) {
	if e.kind == feedbackFailure {
		a.logs.Add(slog.LevelError, "ui", e.msg)
	}
	if e.id == "" {
		e.id = e.msg
	}
	a.feedback.events = append(a.feedback.events, e)
	if a.feedback.onRecord != nil {
		a.feedback.onRecord(feedbackEntry{msg: e.msg, kind: e.kind})
	}
	if c := a.feedbackWindow(); c != nil && len(a.feedback.events) == 1 {
		c.Post(func() { a.drainFeedback(c) })
	}
}

func (a *App) feedbackWindow() *ui.Context {
	for i := len(a.feedback.windows) - 1; i >= 0; i-- {
		c := a.feedback.windows[i]
		if c.WindowActive().Get() && !c.WindowHidden().Get() {
			return c
		}
	}
	return a.ctx
}

// drainFeedback moves the events recorded into toasts of c's window. AddToast dedups on the event's ID, so repeating an action
// refreshes one toast instead of stacking copies of it, while two
// terminals saying the same thing keep their own toasts.
func (a *App) drainFeedback(c *ui.Context) {
	f := &a.feedback
	for _, e := range f.events {
		t := ui.Toast{ID: e.id, Title: e.msg}
		switch e.kind {
		case feedbackSuccess:
			// The default look is the success's.
		case feedbackNote:
			t.Type = "info"
		case feedbackFailure:
			t.Type = "error"
		}
		if e.action != nil {
			t.Action = e.action.label
			t.OnAction = e.action.fn
			t.Timeout = feedbackActionTime
		}
		c.AddToast(t)
	}
	f.events = nil
}
