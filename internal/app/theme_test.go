package app

import (
	"image/color"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/internal/theme"
	"see/locales"
)

func TestMountedWorkspaceFollowsAppearance(t *testing.T) {
	h := newHarness(t, gitRepo(t, map[string]string{"a.txt": "file contents\n"}))
	h.tt.SetDark(false)
	h.tt.Resize(1440, 800)
	h.a.setTrustAsk(true)
	h.open("a.txt")
	h.readGit()
	h.a.navigator.Set(navGit)
	h.a.setRightSidebarTab("file")
	h.a.setRightSidebarOpen(true)
	h.tt.Frame()
	h.a.settings.pane = "appearance"
	settings := ui.NewTester(h.a.settingsView, 1000, 760)
	t.Cleanup(func() {
		if settings != nil {
			settings.Close()
		}
	})
	h.host.appearance = func(appearance string) {
		base := ui.LightTheme()
		if appearance == "dark" {
			base = ui.DarkTheme()
		}
		next, _ := theme.New(base, 1)
		h.a.ctx.SetTheme(next)
	}
	bounds := func(label string) ui.Rect {
		t.Helper()
		r, ok := h.tt.Find(label)
		if !ok || r.W <= 0 || r.H <= 0 {
			t.Fatalf("%q not visible: %+v", label, r)
		}
		return r
	}
	minimap := bounds(locales.MinimapLabel())
	git := bounds(locales.MsgChanges())
	inspector := bounds(rightSidebarText("inspectorIdentity"))
	trust := bounds(h.a.trustBannerLead())
	for i, dark := range []bool{false, true, false} {
		label := locales.Light()
		wantAppearance := "light"
		if dark {
			label = locales.Dark()
			wantAppearance = "dark"
		}
		if err := settings.Click(label); err != nil {
			t.Fatal(err)
		}
		settings.SetDark(dark)
		if h.a.cfg.Appearance != wantAppearance {
			t.Fatalf("selected %s, config kept %q", label, h.a.cfg.Appearance)
		}
		if i == 2 {
			settings.Close()
			settings = nil
		}
		h.tt.Frame()
		img := h.tt.Image()
		for name, pt := range map[string]ui.Point{
			"minimap": {X: minimap.X + minimap.W/2, Y: minimap.Y + minimap.H/2},
			// Sample the status bar's left margin: its right side holds
			// the language, indentation and caret items, whose widths
			// vary with the platform's fonts.
			"status bar":           {X: trust.X - 32, Y: minimap.Y + minimap.H + 12},
			"toolbar":              {X: minimap.X - 85, Y: 5},
			"Git background":       {X: git.X - 8, Y: git.Y + git.H/2},
			"Inspector background": {X: inspector.X - 5, Y: inspector.Y + inspector.H/2},
			"trust banner":         {X: trust.X - 5, Y: trust.Y + trust.H/2},
		} {
			got := img.RGBAAt(int(pt.X), int(pt.Y))
			if (got.R < 100) != dark {
				t.Errorf("%s painted %v with dark=%v", name, got, dark)
			}
		}
		for name, r := range map[string]ui.Rect{"Git": git, "Inspector": inspector} {
			var ink color.RGBA
			for y := int(r.Y); y < int(r.Y+r.H); y++ {
				for x := int(r.X + 10); x < int(min(r.X+85, r.X+r.W)); x++ {
					p := img.RGBAAt(x, y)
					if dark && p.R > ink.R || !dark && (ink.A == 0 || p.R < ink.R) {
						ink = p
					}
				}
			}
			if dark && ink.R < 110 || !dark && ink.R > 160 {
				t.Errorf("%s heading ink %v with dark=%v", name, ink, dark)
			}
		}
	}
	for _, at := range h.tt.Untracked() {
		if strings.Contains(at, "/internal/theme/theme.go:") {
			t.Errorf("untracked palette read: %s", at)
		}
	}
}
