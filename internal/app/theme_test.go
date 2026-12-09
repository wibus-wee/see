package app

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/locales"
)

func TestMountedWorkspaceFollowsAppearance(t *testing.T) {
	h := newHarness(t, gitRepo(t, map[string]string{"a.txt": "file contents\n"}))
	h.tt.SetDark(false)
	h.tt.Resize(1440, 800)
	h.open("a.txt")
	h.readGit()
	h.a.navigator.Set(navGit)
	h.a.setInspectorTab("file")
	h.a.setInspectorOpen(true)
	h.tt.Frame()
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
	inspector := bounds(inspectorText("inspectorIdentity"))
	for _, dark := range []bool{false, true, false} {
		h.tt.SetDark(dark)
		h.tt.Frame()
		img := h.tt.Image()
		for name, pt := range map[string]ui.Point{
			"minimap":    {X: minimap.X + minimap.W/2, Y: minimap.Y + minimap.H/2},
			"status bar": {X: minimap.X - 85, Y: minimap.Y + minimap.H + 12},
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
}
