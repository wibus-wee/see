package app

import (
	"testing"

	"see/locales"
)

// The app's toast look is its own, in place of the theme's: each toast
// carries a close button, which ends it early, where the theme's look
// leaves Escape and the toast's time.
func TestToastCloseButtonDismissesIt(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	h.a.flash("an event")
	h.tt.Frame()
	if !h.tt.HasText("an event") {
		t.Fatalf("the toast does not show: %q", h.tt.Texts())
	}
	if err := h.tt.Click(locales.Close()); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if h.tt.HasText("an event") {
		t.Fatalf("the close button did not dismiss the toast: %q", h.tt.Texts())
	}
}
