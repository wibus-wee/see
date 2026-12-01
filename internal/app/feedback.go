package app

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// Feedback to the user follows attention semantics. Success and pure
// information are events: they need nothing from the user, so they go to
// self-erasing toasts. Failures and warnings are events too, shown as
// toasts of their own kind so their look differs, with the recovery the
// call site offers, as Retry or Review, riding along as the toast's
// action. No feedback blocks the window or waits for a dismissal.
//
// Feedback is produced in business logic, often in post callbacks, but
// toasts are only callable while the view builds: flash and fail only
// record, and drainFeedback converts the events to toasts in the view
// pass, the pattern counterpartFeedback uses.
type feedbackState struct {
	events []feedbackEvent
}

// feedbackEvent is one piece of feedback as reported: a success or
// information event, or a failure with the recovery the call site offers.
type feedbackEvent struct {
	msg    string
	err    bool
	action *action
}

// feedbackEntry is one piece of feedback as reported, for feedbackLog.
type feedbackEntry struct {
	msg string
	err bool
}

// feedbackLog records everything flash and fail report, for tests: the
// events drain away into toasts, after which nothing observes what the
// user saw. Production leaves it nil.
var feedbackLog *[]feedbackEntry

// feedbackActionTime is how long a failure with a recovery action shows,
// time enough for the user to reach the button.
const feedbackActionTime = 8 * time.Second

// flash records a success or information event for the next frame's
// toasts.
func (a *App) flash(msg string) {
	a.record(feedbackEvent{msg: msg})
}

// fail records a failure or warning for the next frame's toasts. The
// toast shows long enough to read; the failure does not stay until the
// user dismisses it, as nothing the window shows blocks the work.
func (a *App) fail(msg string) {
	a.record(feedbackEvent{msg: msg, err: true})
}

// failAction is fail with the recovery the user runs from the toast, as
// Retry of a failed save.
func (a *App) failAction(msg string, recovery action) {
	a.record(feedbackEvent{msg: msg, err: true, action: &recovery})
}

func (a *App) record(e feedbackEvent) {
	a.feedback.events = append(a.feedback.events, e)
	if feedbackLog != nil {
		*feedbackLog = append(*feedbackLog, feedbackEntry{msg: e.msg, err: e.err})
	}
}

// drainFeedback moves the events recorded since the last frame into
// toasts. c.Toast and AddToast dedup on the message as the toast's ID, so
// repeating an action refreshes one toast instead of stacking copies of
// it.
func (a *App) drainFeedback(c *ui.Context) {
	f := &a.feedback
	for _, e := range f.events {
		if !e.err {
			c.Toast(e.msg)
			continue
		}
		t := ui.Toast{ID: e.msg, Title: e.msg, Type: "error"}
		if e.action != nil {
			t.Action = e.action.label
			t.OnAction = e.action.fn
			t.Timeout = feedbackActionTime
		}
		c.AddToast(t)
	}
	f.events = nil
}
