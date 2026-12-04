package app

// The settings sidebar's selection pill rides the row the pane is chosen
// in, with the Match identity sidebarPillIdent carrying it from row to row
// so that choosing another pane moves it rather than drawing a second one.
// These tests exercise the behavior around it: the rows keep their
// selection, clicks, keys and filtering while the pill builds and leaves,
// and the pane changes without motion when the desktop asks for less of it.
// What moves and where is the Transition's, which MyGo's own tests cover.
//
// They start on Editor rather than General: the General pane asks the
// system whether the app opens at login, which waits on the app's loop,
// and the harness has no loop to answer, as TestInteractiveElementsHaveNames
// notes.

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"see/locales"
)

// sidebarTester runs the settings view of a new harness with the Editor
// pane shown: its rows are all in the sidebar, and its content builds
// without asking the system about login items.
func sidebarTester(t *testing.T) (*harness, *ui.Tester) {
	t.Helper()
	h := newHarness(t, t.TempDir())
	h.a.settings.pane = "editor"
	tt := ui.NewTester(h.a.settingsView, 900, 680)
	tt.Frame()
	return h, tt
}

func TestSidebarSelectionSurvivesThePillMoving(t *testing.T) {
	h, tt := sidebarTester(t)
	if h.a.settings.sectionPane() != "editor" {
		t.Fatalf("the tester opens on %q, not editor", h.a.settings.pane)
	}
	if row, ok := tt.AccessByRole(ui.RoleRow, locales.Editor()); !ok || !row.Selected {
		t.Fatalf("the Editor row reads selected %v, %v", row.Selected, ok)
	}
	if row, ok := tt.AccessByRole(ui.RoleRow, locales.General()); !ok || row.Selected {
		t.Fatalf("the General row reads selected %v, %v before it is chosen", row.Selected, ok)
	}

	// Choosing another pane while the pill crosses frames keeps the rows
	// clickable and the selection truthful: a fast walk of panes, as the
	// keys do, interleaves builds with the pill's comings and goings.
	h.a.settingsGo("terminal")
	tt.Frame()
	tt.Advance(10 * time.Millisecond)
	tt.Frame()
	h.a.settingsGo("notifications")
	tt.Frame()
	tt.Advance(10 * time.Millisecond)
	tt.Frame()
	if row, ok := tt.AccessByRole(ui.RoleRow, locales.Notifications()); !ok || !row.Selected {
		t.Errorf("mid-flight, the Notifications row reads selected %v, %v", row.Selected, ok)
	}
	if row, ok := tt.AccessByRole(ui.RoleRow, locales.Terminal()); ok && row.Selected {
		t.Error("mid-flight, the Terminal row still reads selected")
	}
	tt.Advance(2 * time.Second)
	tt.Frame()
	if err := tt.Click(locales.Editor()); err != nil {
		t.Fatalf("clicking Editor after the pill moved: %v", err)
	}
	tt.Frame()
	if h.a.settings.sectionPane() != "editor" {
		t.Fatalf("the click chose %q, not editor", h.a.settings.pane)
	}
}

// sidebarPixel is the red channel at the right edge of the row of the pane
// named title: away from icons and text, it reads only the row's tint. The
// sidebar is light 238 and the selection pill lowers it to about 221.
func sidebarPixel(t *testing.T, tt *ui.Tester, title string) uint8 {
	t.Helper()
	r, ok := tt.Find(title)
	if !ok {
		t.Fatalf("no text %q in the settings sidebar", title)
	}
	return tt.Image().RGBAAt(180, int(r.Y+r.H/2)).R
}

func TestSidebarPillMovesRatherThanAppearing(t *testing.T) {
	h, tt := sidebarTester(t)
	editorY, ok := tt.Find(locales.Editor())
	if !ok || sidebarPixel(t, tt, locales.Editor()) > 230 {
		t.Fatalf("the chosen Editor row starts without its tint: %v, %v", editorY, ok)
	}
	terminalBefore := sidebarPixel(t, tt, locales.Terminal())
	if terminalBefore < 232 {
		t.Fatalf("the Terminal row is tinted %v before it is chosen", terminalBefore)
	}
	h.a.settingsGo("terminal")
	tt.Frame()
	tt.Advance(40 * time.Millisecond)
	tt.Frame()
	// Mid-flight, some of the pill is still on the row it left: an
	// appearing-in-place tint would leave none there.
	if got := sidebarPixel(t, tt, locales.Editor()); got > 235 {
		t.Errorf("40 ms into the change, the row the pill left reads %v, as light as the sidebar: the pill appeared in place rather than moving", got)
	}
	tt.Advance(2 * time.Second)
	tt.Frame()
	if got := sidebarPixel(t, tt, locales.Terminal()); got > 230 {
		t.Errorf("once settled, the Terminal row reads %v, without the selection's tint", got)
	}
	if got := sidebarPixel(t, tt, locales.Editor()); got < 232 {
		t.Errorf("once settled, the row the pill left still reads %v", got)
	}
}

func TestSidebarKeysAndFilterWithThePill(t *testing.T) {
	h, tt := sidebarTester(t)
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if h.a.settings.sectionPane() != "intelligence" {
		t.Fatalf("Down went to %q, not intelligence", h.a.settings.pane)
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if h.a.settings.sectionPane() != "editor" {
		t.Fatalf("Up went back to %q, not editor", h.a.settings.pane)
	}
	// A filter that hides the chosen row takes the pill out of the build
	// with it; unfiltering brings both back, and none of it crashes or
	// leaves the rows untruthful.
	h.a.settings.query = "terminal"
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if row, ok := tt.AccessByRole(ui.RoleRow, locales.Editor()); ok && row.Bounds.X < 204 {
		t.Error("the filter on terminal still shows Editor in the sidebar")
	}
	if row, ok := tt.AccessByRole(ui.RoleRow, locales.Terminal()); !ok || row.Selected {
		t.Errorf("the filtered Terminal row reads selected %v, %v", row.Selected, ok)
	}
	h.a.settings.query = ""
	tt.Frame()
	if row, ok := tt.AccessByRole(ui.RoleRow, locales.Editor()); !ok || row.Bounds.X >= 204 {
		t.Error("clearing the filter hides Editor in the sidebar")
	}
}

func TestSidebarPillGoesAtOnceWithReducedMotion(t *testing.T) {
	h := newHarness(t, t.TempDir())
	h.a.settings.pane = "editor"
	tt := ui.NewTesterWith(h.a.settingsView, 900, 680, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	h.a.settingsGo("terminal")
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if row, ok := tt.AccessByRole(ui.RoleRow, locales.Terminal()); !ok || !row.Selected {
		t.Errorf("with reduced motion, the Terminal row reads selected %v, %v", row.Selected, ok)
	}
	if row, ok := tt.AccessByRole(ui.RoleRow, locales.Editor()); ok && row.Selected {
		t.Error("with reduced motion, the Editor row still reads selected")
	}
	// Less motion does not forbid a fade: what may remain of the pill
	// fading in place is still the selection's tint, but never moves onto
	// the rows between the two.
	if got := sidebarPixel(t, tt, locales.Search()); got < 232 {
		t.Errorf("with reduced motion, the row between the two reads %v: the pill moved through it", got)
	}
}
