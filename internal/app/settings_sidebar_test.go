package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/config"
	"see/locales"
)

func TestDefaultSettingsWindowFitsCustomSidebarDensity(t *testing.T) {
	h := newHarness(t, t.TempDir())
	h.a.cfg.SidebarDensity = config.SidebarCustom
	h.a.cfg.SidebarFontSize = config.MaxSidebarFontSize
	h.a.cfg.SidebarRowHeight = config.MaxSidebarRowHeight
	h.a.settings.pane = "appearance"
	settings := ui.NewTester(h.a.settingsView, settingsWindowWidth, settingsWindowHeight)
	settings.Frame()

	for _, label := range []string{"Sidebar Density: Xcode", "Sidebar Density: VS Code", "Sidebar Density: Custom"} {
		card, ok := settings.AccessByRole(ui.RoleToggleButton, label)
		if !ok || card.Bounds.W < 200 {
			t.Errorf("%q should have at least 200 DIPs for its preview card, got %v", label, card.Bounds)
		}
	}
	for _, label := range []string{"Font Size", "Row Height"} {
		stepper, ok := settings.AccessByRole(ui.RoleStepper, label)
		if !ok || stepper.Offscreen || stepper.Bounds.H == 0 || stepper.Bounds.Y+stepper.Bounds.H >= settingsWindowHeight {
			t.Errorf("%q stepper should be fully visible without scrolling, got %v", label, stepper.Bounds)
		}
	}
}

func TestSidebarDensityPreviewShowsProjectTreeAtPresetSpacing(t *testing.T) {
	for _, metrics := range []config.SidebarMetrics{
		{FontSize: 13, RowHeight: 22},
		{FontSize: 13, RowHeight: 26},
		{FontSize: 15, RowHeight: 30},
	} {
		preview := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Fill)).Children(func() { sidebarDensityPreview(metrics) })
		}, 150, sidebarDensityPreviewHeight)
		preview.Frame()

		var last ui.Rect
		for i, name := range []string{"Project", "src", "main.go", "app.go", "docs", "tests", "README.md"} {
			row, ok := preview.Find(name)
			if !ok {
				t.Fatalf("missing preview row %q at %+v", name, metrics)
			}
			if i > 0 && row.Y-last.Y != float32(metrics.RowHeight) {
				t.Errorf("preview row %q pitch = %g, want %d", name, row.Y-last.Y, metrics.RowHeight)
			}
			last = row
		}
		root, _ := preview.Find("Project")
		src, _ := preview.Find("src")
		main, _ := preview.Find("main.go")
		if !(root.X < src.X && src.X < main.X) {
			t.Errorf("preview labels do not indent by depth: root %g, src %g, main.go %g", root.X, src.X, main.X)
		}
	}
}

func TestSidebarDensitySettingsResizeMountedTree(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"main.go": "package main", "README.md": "Read me"}))
	path := filepath.Join(t.TempDir(), "config.json")
	h.a.cfg = config.Load(path)
	h.tt.Frame()
	const settingsHeight = 600
	settings := ui.NewTester(h.a.sidebarDensitySettings, 580, settingsHeight)
	settings.Frame()

	check := func(preset, name string, height float32) {
		t.Helper()
		if got := config.Load(path).SidebarPreset(); got != preset {
			t.Errorf("persisted preset = %q, want %q", got, preset)
		}
		info, found := settings.AccessByRole(ui.RoleToggleButton, "Sidebar Density: "+name)
		if !found || !info.Checked {
			t.Errorf("%q preset not selected (%v)", name, info)
		}
		h.tt.Frame()
		assertWorkspaceTreeRowHeights(t, h, locales.Files(), 2)
		if got := h.a.sidebarRowHeight(); got != height {
			t.Errorf("effective height = %g, want %g", got, height)
		}
	}
	click := func(label string) {
		t.Helper()
		if err := settings.Click(label); err != nil {
			t.Fatal(err)
		}
		settings.Frame()
	}

	check(config.SidebarXcode, "Xcode", 26)
	if _, shown := settings.AccessByRole(ui.RoleStepper, "Row Height"); shown {
		t.Fatal("row height stepper visible for the Xcode preset")
	}
	click("Sidebar Density: VS Code")
	check(config.SidebarVSCode, "VS Code", 22)
	click("Sidebar Density: Custom")
	check(config.SidebarCustom, "Custom", 26)
	for _, label := range []string{"Font Size", "Row Height"} {
		stepper, shown := settings.AccessByRole(ui.RoleStepper, label)
		if !shown {
			t.Fatalf("missing %s stepper", label)
		}
		b := stepper.Bounds
		increment := ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/4}
		if increment.Y < 0 || increment.Y >= settingsHeight {
			t.Fatalf("%s stepper increment is outside the test viewport: %v", label, b)
		}
		settings.ClickAt(increment)
		settings.Frame()
	}
	check(config.SidebarCustom, "Custom", 27)
	if got := config.Load(path).SidebarMetrics(config.SidebarCustom); got != (config.SidebarMetrics{FontSize: 14, RowHeight: 27}) {
		t.Errorf("persisted custom metrics = %+v", got)
	}
}
