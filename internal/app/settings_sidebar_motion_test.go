package app

// The settings sidebar's rows: they keep their selection, clicks, keys and
// filtering as the window's transitions play, and reduced motion leaves
// the selection truthful. What the row's tint does as it changes is the
// Transition's, which MyGo's own tests cover.
//
// The tests start on Editor rather than General: the General pane asks the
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

func TestSidebarSelectionSurvivesPaneTransitions(t *testing.T) {
	h, tt := sidebarTester(t)
	if row, ok := tt.AccessByRole(ui.RoleRow, locales.Editor()); !ok || !row.Selected {
		t.Fatalf("the Editor row reads selected %v, %v", row.Selected, ok)
	}
	if row, ok := tt.AccessByRole(ui.RoleRow, locales.General()); !ok || row.Selected {
		t.Fatalf("the General row reads selected %v, %v before it is chosen", row.Selected, ok)
	}

	// A fast walk of panes, as the keys do, interleaves builds with the
	// pane transition's frames: the rows stay clickable and truthful.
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
		t.Fatalf("clicking Editor after the pane moved: %v", err)
	}
	tt.Frame()
	if h.a.settings.sectionPane() != "editor" {
		t.Fatalf("the click chose %q, not editor", h.a.settings.pane)
	}
}

func TestSidebarKeysAndFilterDuringTransitions(t *testing.T) {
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
	if err := tt.Click(locales.MsgSearchSettings()); err != nil {
		t.Fatal(err)
	}
	tt.Type("terminal")
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if row, ok := tt.AccessByRole(ui.RoleRow, locales.Editor()); ok && row.Bounds.X < 204 {
		t.Error("the filter on terminal still shows Editor in the sidebar")
	}
	if row, ok := tt.AccessByRole(ui.RoleRow, locales.Terminal()); !ok || row.Selected {
		t.Errorf("the filtered Terminal row reads selected %v, %v", row.Selected, ok)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if row, ok := tt.AccessByRole(ui.RoleRow, locales.Editor()); !ok || row.Bounds.X >= 204 {
		t.Error("clearing the filter hides Editor in the sidebar")
	}
}

func TestSidebarReducedMotionKeepsSelectionTruthful(t *testing.T) {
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
}
