package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"see/locales"
)

func TestSettingsNavigationDirectionFollowsSidebarOrderAndHistory(t *testing.T) {
	a := &App{}
	if got := a.settingsDirectionFor("general", "notifications", false); got != settingsEnterForward {
		t.Errorf("down the sidebar enters %v, want forward", got)
	}
	if got := a.settingsDirectionFor("terminal", "editor", false); got != settingsEnterBackward {
		t.Errorf("up the sidebar enters %v, want backward", got)
	}
	if got := a.settingsDirectionFor("general", "notifications", true); got != settingsEnterBackward {
		t.Errorf("going back enters %v, want backward", got)
	}
	if got := a.settingsDirectionFor("search", "search/scope", false); got != settingsEnterForward {
		t.Errorf("a detail enters %v, want forward", got)
	}
}

func TestSettingsPaneEntersFromTheDirectionItMoves(t *testing.T) {
	h, tt := sidebarTester(t)
	title := func() (ui.Rect, bool) { return tt.Find(locales.EditorDisplay()) }
	before, ok := title()
	if !ok {
		t.Fatalf("the editor pane shows no %q heading", locales.EditorDisplay())
	}

	h.a.settingsGo("intelligence")
	tt.Frame()
	entered, ok := tt.Find(locales.LanguageServers())
	if !ok {
		t.Fatalf("the intelligence pane shows no %q heading", locales.LanguageServers())
	}
	if dx := entered.X - before.X; dx < 15 || dx > 33 {
		t.Fatalf("going down the sidebar, the pane starts %v right of its place, not 24 right", dx)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	rest, _ := tt.Find(locales.LanguageServers())
	if rest.X-before.X > 1 {
		t.Fatalf("once settled, the pane is still %v right of its place", rest.X-before.X)
	}

	h.a.settingsGo("editor")
	tt.Frame()
	back, _ := title()
	if dx := back.X - before.X; dx > -15 || dx < -33 {
		t.Fatalf("going back up the sidebar, the pane starts %v from its place, not 24 left", dx)
	}
}
