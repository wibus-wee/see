package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/internal/config"
	"see/locales"
)

func clickAccess(t *testing.T, tt *ui.Tester, access ui.AccessInfo) {
	t.Helper()
	tt.ClickAt(ui.Point{X: access.Bounds.X + access.Bounds.W/2, Y: access.Bounds.Y + access.Bounds.H/2})
	tt.Frame()
}

func TestAppearancePaneControlsVibrancySettings(t *testing.T) {
	h := newHarness(t, t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	h.a.cfg = config.Load(path)
	applied := 0
	h.a.vibrancyChanged = func() { applied++ }
	settings := ui.NewTester(func() { h.a.appearancePaneForPlatform("darwin") }, 900, 680)
	settings.Frame()

	if !settings.HasText(locales.SidebarVibrancy()) || !settings.HasText(locales.SidebarVibrancyDescription()) || !settings.HasText(locales.VibrancyMaterial()) {
		t.Fatalf("appearance pane missing vibrancy copy: %v", settings.AccessAll())
	}

	control, ok := settings.AccessByRole(ui.RoleSwitch, locales.SidebarVibrancy())
	if !ok {
		t.Fatalf("no sidebar vibrancy switch: %v", settings.AccessAll())
	}
	clickAccess(t, settings, control)
	if applied == 0 {
		t.Fatal("vibrancy change was not applied")
	}
	if !h.a.cfg.SidebarVibrancy {
		t.Fatalf("vibrancy switch did not enable: %+v", h.a.cfg)
	}

	glass, ok := settings.AccessByRole(ui.RoleRadio, locales.VibrancyMaterialGlass())
	if !ok {
		t.Fatalf("no glass material choice: %v", settings.AccessAll())
	}
	clickAccess(t, settings, glass)
	if got := h.a.cfg.VibrancyMaterial; got != "glass" {
		t.Fatalf("material = %q, want glass", got)
	}

	loaded := config.Load(path)
	if !loaded.SidebarVibrancy || loaded.VibrancyMaterial != "glass" {
		t.Fatalf("vibrancy settings did not persist: %+v", loaded)
	}
}

func TestBetaSettingsPaneControlsTerminalPanelFeature(t *testing.T) {
	h := newHarness(t, t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	h.a.cfg = config.Load(path)
	h.a.settings.pane = "beta"
	settings := ui.NewTester(h.a.settingsView, 900, 680)
	settings.Frame()

	if !settings.HasText(locales.BetaTerminalPanel()) || !settings.HasText(locales.BetaTerminalPanelDescription()) {
		t.Fatalf("beta pane missing terminal panel copy: %v", settings.AccessAll())
	}
	if settings.HasText(locales.SidebarVibrancy()) || settings.HasText(locales.VibrancyMaterial()) {
		t.Fatal("beta pane should not list the stable vibrancy settings")
	}
	control, ok := settings.AccessByRole(ui.RoleSwitch, locales.BetaTerminalPanel())
	if !ok {
		t.Fatalf("no terminal panel switch: %v", settings.AccessAll())
	}
	clickAccess(t, settings, control)
	if !h.a.cfg.BetaEnabled(config.BetaTerminalPanel) {
		t.Fatalf("terminal panel beta did not opt in: %+v", h.a.cfg.Beta)
	}
	if loaded := config.Load(path); !loaded.BetaEnabled(config.BetaTerminalPanel) {
		t.Fatalf("terminal panel beta did not persist: %+v", loaded.Beta)
	}
}
