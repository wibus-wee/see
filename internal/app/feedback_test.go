package app

import (
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"see/locales"
)

// The feedback layer shows reported outcomes as toasts that erase
// themselves: successes and failures alike, neither masking the other, and
// a failure with a recovery carries it as the toast's action. The tests
// drive feedback directly plus saveDoc, the failure flow with a recovery.

// A note is neither a success nor a failure, and its toast says so: an
// outcome that found nothing must not wear the success's checkmark, which
// would report that finding nothing went well.
func TestNoteDrainsToANoteToast(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	h.a.note("no definition found")
	h.tt.Frame()
	if !h.tt.HasText("no definition found") {
		t.Fatalf("the note does not show: %q", h.tt.Texts())
	}
	if kind, ok := h.feedbackKind("no definition found"); !ok || kind != feedbackNote {
		t.Fatalf("the note was recorded as kind %v, %v", kind, ok)
	}
}

func TestSuccessFeedbackDrainsToAToast(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	want := "settings saved"
	h.a.flash(want)
	if !h.hasFeedback(want) {
		t.Fatalf("the success reported nothing: %v", h.feedbackTexts())
	}
	// The event is recorded until the view pass, which drains it into a
	// toast: before a frame nothing shows, after it the toast does.
	if h.tt.HasText(want) {
		t.Fatal("the toast showed before the view pass drained it")
	}
	h.tt.Frame()
	if len(h.a.feedback.events) != 0 {
		t.Fatal("the view pass did not drain the events")
	}
	if !h.tt.HasText(want) {
		t.Fatalf("the toast does not show: %q", h.tt.Texts())
	}
	// And it erases itself: a few seconds on, it is gone.
	h.tt.Advance(5 * time.Second)
	if h.tt.HasText(want) {
		t.Fatal("the toast did not erase itself")
	}
}

func TestSaveSuccessDoesNotToast(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	d := h.open("a.txt")
	d.buf.Set("changed\n")

	if !h.a.saveDoc(d, false) {
		t.Fatal("save refused")
	}
	if len(h.a.feedback.events) != 0 {
		t.Fatalf("the save reported feedback: %+v", h.a.feedback.events)
	}
}

func TestErrorAndSuccessToastsCoexist(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"}))
	d := h.open("a.txt")
	d.buf.Set("changed\n")
	if err := os.Chmod(d.path, 0400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(d.path, 0600) })
	if h.a.saveDoc(d, false) {
		t.Fatal("saved a read-only file")
	}
	errmsg, isErr := h.feedbackError()
	if !isErr {
		t.Fatalf("the failed save reported no error: %v", h.feedbackTexts())
	}
	h.tt.Frame()
	if !h.tt.HasText(errmsg) {
		t.Fatalf("the error toast does not show: %q", h.tt.Texts())
	}

	// A success after it neither overwrites nor erases it: each outcome has
	// its own toast.
	h.a.flash("settings saved")
	h.tt.Frame()
	if !h.tt.HasText(errmsg) {
		t.Fatalf("a success overwrote the error: %q", h.tt.Texts())
	}
	if !h.tt.HasText("settings saved") {
		t.Fatal("the success did not toast")
	}
}

func TestErrorToastErasesItself(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	h.a.fail("first error")
	h.a.fail("second error")
	h.tt.Frame()
	if !h.tt.HasText("first error") || !h.tt.HasText("second error") {
		t.Fatalf("the errors do not show: %q", h.tt.Texts())
	}

	// An error is a toast: its time runs out like a success's.
	h.tt.Advance(5 * time.Second)
	h.tt.Frame()
	if h.tt.HasText("first error") || h.tt.HasText("second error") {
		t.Fatalf("time did not dismiss the errors: %q", h.tt.Texts())
	}
	if len(h.a.feedback.events) != 0 {
		t.Fatalf("events left: %+v", h.a.feedback.events)
	}
}

func TestSaveErrorToastOffersRetry(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	d := h.open("a.txt")
	d.buf.Set("changed\n")
	if err := os.Chmod(d.path, 0400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(d.path, 0600) })
	if h.a.saveDoc(d, false) {
		t.Fatal("saved a read-only file")
	}
	errmsg, isErr := h.feedbackError()
	if !isErr {
		t.Fatalf("the failed save reported no error: %v", h.feedbackTexts())
	}
	latest := h.a.feedback.events[0]
	if latest.action == nil || latest.action.label != locales.Retry() {
		t.Fatalf("the save failure carries no Retry: %+v", latest)
	}
	h.tt.Frame()
	if !h.tt.HasText(errmsg) || !h.tt.HasText(locales.Retry()) {
		t.Fatalf("the error toast does not offer Retry: %q", h.tt.Texts())
	}

	// Retry while the file is still read-only: the failure reports anew,
	// one toast still, refreshed not stacked.
	if err := h.tt.Click(locales.Retry()); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if n := len(h.a.feedback.events); n != 0 {
		t.Fatalf("the retried failure left events undrained: %d", n)
	}
	if !h.tt.HasText(errmsg) {
		t.Fatalf("the retried failure does not show: %q", h.tt.Texts())
	}

	// The file writable again, the toast's Retry saves it without reporting
	// a success, and the failure's toast closes.
	if err := os.Chmod(d.path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.Click(locales.Retry()); err != nil {
		t.Fatal(err)
	}
	if len(h.a.feedback.events) != 0 {
		t.Fatalf("the retried save reported feedback: %+v", h.a.feedback.events)
	}
	h.tt.Frame()
	if h.tt.HasText(errmsg) {
		t.Fatalf("the resolved failure still shows: %q", h.tt.Texts())
	}
	on, err := os.ReadFile(d.path)
	if err != nil || string(on) != "changed\n" {
		t.Fatalf("the retry did not save: %q err=%v", on, err)
	}
	if d.buf.Modified() {
		t.Fatal("the retried save left the document dirty")
	}
}

func TestHiddenConflictReportsAReviewToast(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"}))
	d := h.open("a.txt")
	d.buf.Set("changed\n")
	writeFile(t, h.a.root, "a.txt", "external\n")

	// The file shows: its editor banner already carries the conflict, so
	// no toast repeats it.
	if h.a.saveDoc(d, false) {
		t.Fatal("saved over the change on disk")
	}
	if _, isErr := h.feedbackError(); isErr {
		t.Fatalf("the conflict double-reported: %v", h.feedbackTexts())
	}

	// Another file active, the conflicted one hidden behind a tab: the
	// user cannot see its banner, so a toast reports it with a Review
	// that goes to the file.
	h.open("b.txt")
	if h.a.saveDoc(d, false) {
		t.Fatal("saved over the change on disk")
	}
	errmsg, isErr := h.feedbackError()
	if !isErr {
		t.Fatalf("the hidden conflict did not report: %v", h.feedbackTexts())
	}
	h.tt.Frame()
	if !h.tt.HasText(errmsg) || !h.tt.HasText(locales.Review()) {
		t.Fatalf("the conflict toast does not offer Review: %q", h.tt.Texts())
	}
	if err := h.tt.Click(locales.Review()); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if h.a.activePath() != d.path {
		t.Fatalf("Review did not go to the conflicted file: %q", h.a.activePath())
	}

	// Overwriting saves it without reporting a success, and the failure's
	// toast is gone.
	if !h.a.saveDoc(d, true) {
		t.Fatal("overwrite refused")
	}
	if len(h.a.feedback.events) != 0 {
		t.Fatalf("the overwrite reported feedback: %+v", h.a.feedback.events)
	}
	h.tt.Frame()
	if h.tt.HasText(errmsg) {
		t.Fatalf("the resolved conflict still shows: %q", h.tt.Texts())
	}
}

func TestSettingsWindowShowsFeedbackItsActionsProduce(t *testing.T) {
	h := newHarness(t, t.TempDir())
	h.a.settings.pane = "beta"
	settings := ui.NewTester(h.a.settingsView, 900, 680)
	settings.Frame()

	// A failure from an action in this window must show here: the window
	// it belongs to is the one up front, not the workspace behind it.
	h.a.fail("settings error")
	settings.Frame()
	if !settings.HasText("settings error") {
		t.Fatalf("the settings window does not show its error: %v", settings.Texts())
	}

	// Its successes drain into toasts here too, not into a workspace
	// window the user is not looking at.
	h.a.flash("settings saved")
	settings.Frame()
	if !settings.HasText("settings saved") {
		t.Fatalf("the settings window does not show its toast: %v", settings.Texts())
	}
	if len(h.a.feedback.events) != 0 {
		t.Fatalf("the settings view did not drain the events: %+v", h.a.feedback)
	}
}

func TestEventsDoNotLeakAcrossWorkspaces(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	h.a.flash("an event")
	h.a.fail("an error")
	other := writeTree(t, map[string]string{"b.txt": "b\n"})
	h.a.openWorkspace(other)
	if len(h.a.feedback.events) != 0 {
		t.Fatalf("feedback crossed the workspace switch: %+v", h.a.feedback)
	}
}
