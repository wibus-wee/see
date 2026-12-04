package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/internal/theme"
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

// Every window shows what the app reports as the app's own toasts: the
// close button belongs to that look alone, so a window that drained its
// events into the theme's toasts would leave one it cannot dismiss.
func TestEveryWindowShowsTheAppsToasts(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	// A pane whose rows ask the platform nothing, as the settings
	// feedback test does: the general pane's start-at-login switch waits
	// on the app's loop, which a headless window has none of.
	h.a.settings.pane = "beta"
	for _, w := range []struct {
		name   string
		view   func(*ui.Context)
		width  int
		height int
	}{
		{"main", h.a.view, harnessWidth, harnessHeight},
		{"welcome", h.a.welcomeView, welcomeWidth, welcomeHeight},
		{"settings", h.a.settingsView, 900, 680},
		{"font popover", func(c *ui.Context) { h.a.fontPopover(c, false) }, 300, 390},
	} {
		t.Run(w.name, func(t *testing.T) {
			tt := ui.NewTester(w.view, w.width, w.height)
			tt.Frame()
			h.a.flash("an event")
			tt.Frame()
			if !tt.HasText("an event") {
				t.Fatalf("the toast does not show: %q", tt.Texts())
			}
			if err := tt.Click(locales.Close()); err != nil {
				t.Fatalf("the toast carries no close button: %v", err)
			}
			tt.Frame()
			if tt.HasText("an event") {
				t.Fatalf("the close button did not dismiss the toast: %q", tt.Texts())
			}
		})
	}
}

// A failure tells itself apart from a success at a glance, and not by
// color alone: its badge carries the warning mark in the error color,
// where a success's carries a checkmark. Every toast carries a badge, so
// a success reads as an outcome rather than as a bare line of text.
func TestFailureToastReadsAsOne(t *testing.T) {
	for _, pal := range []*theme.Palette{&theme.Dark, &theme.Light} {
		if badge := toastBadgeOf(ui.Toast{Type: "error"}, pal); badge != badgeError {
			t.Fatalf("a failure does not read as one: badge=%v", badge)
		}
		if badge := toastBadgeOf(ui.Toast{Title: "Saved"}, pal); badge != badgeSuccess {
			t.Fatalf("a success does not read as one: badge=%v", badge)
		}
	}
}

// The pill keeps the popover's rim whatever the outcome: the color of a
// failure belongs to its badge, and a colored pill edge reads as a warning
// banner rather than as the quiet mark a toast is.
func TestToastPillKeepsANeutralRim(t *testing.T) {
	for _, pal := range []*theme.Palette{&theme.Dark, &theme.Light} {
		if rim := toastRim(pal); rim != pal.PopoverEdge {
			t.Fatalf("the pill's rim is not the popover's: %v", rim)
		}
	}
}

// The badge is cut out of a disc, not laid over it: the glyph is a hole
// the pill's own glass shows through, so it must not be covered and the
// disc around it must be.
func TestToastBadgeCutsItsGlyphOut(t *testing.T) {
	const size = float32(toastBadgeSize)
	r := ui.Rect{X: 0, Y: 0, W: size, H: size}
	for _, badge := range []toastBadge{badgeSuccess, badgeError} {
		path := toastBadgePath(r, badge)
		// A point inside the glyph, and one in the disc away from it: both
		// marks run through the middle of the disc.
		if path.Contains(size/2, size/2) {
			t.Fatalf("badge %d: the glyph's middle is filled, not cut out", badge)
		}
		if !path.Contains(1, size/2) {
			t.Fatalf("badge %d: the disc is not filled", badge)
		}
	}
}

// A toast fits the window it shows in: the font popover is narrower
// than a toast grows at its widest.
func TestToastFitsANarrowWindow(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	tt := ui.NewTester(func(c *ui.Context) { h.a.fontPopover(c, false) }, 300, 390)
	tt.Frame()
	msg := strings.Repeat("a long message ", 20)
	h.a.flash(msg)
	tt.Frame()
	r, ok := tt.Find(msg)
	if !ok {
		t.Fatalf("the toast does not show: %q", tt.Texts())
	}
	if r.X < 0 || r.X+r.W > 300 {
		t.Fatalf("the toast runs past the window's edges: %+v", r)
	}
}
