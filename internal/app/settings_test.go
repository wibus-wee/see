package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/internal/config"
	"see/locales"
)

func TestIconThemeSettingsApplyAndPersistIndependently(t *testing.T) {
	h := newHarness(t, t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	h.a.cfg = config.Load(path)
	oldProduct, oldFile := icons.SystemSymbols, xcodeFileIcons
	t.Cleanup(func() { icons.SystemSymbols, xcodeFileIcons = oldProduct, oldFile })
	applyIconThemes(h.a.cfg)
	if icons.SystemSymbols || xcodeFileIcons {
		t.Fatal("missing preferences should use See product icons and Pierre file icons")
	}
	tt := ui.NewTester(h.a.appearancePane, 600, 250)
	checkPreview := func(label string, selected bool) {
		t.Helper()
		if preview, ok := tt.AccessByRole(ui.RoleToggleButton, label); !ok || preview.Checked != selected {
			t.Errorf("%s preview: found %v, selected %v, want selected %v", label, ok, preview.Checked, selected)
		}
	}
	checkPreview("See", true)
	checkPreview("Pierre", true)
	if err := tt.Click("Xcode"); err != nil {
		t.Fatal(err)
	}
	if !icons.SystemSymbols || xcodeFileIcons {
		t.Fatal("switching the product theme did not apply independently")
	}
	checkPreview("See", false)
	checkPreview("Pierre", true)
	xcode, foundXcode := tt.Find("Xcode")
	pierre, foundPierre := tt.Find("Pierre")
	if !foundXcode || !foundPierre {
		t.Fatal("the icon theme choices are not visible")
	}
	tt.ClickAt(xcode.X+xcode.W/2, pierre.Y+pierre.H/2)
	if !icons.SystemSymbols || !xcodeFileIcons {
		t.Fatal("switching the file theme did not apply")
	}
	checkPreview("Pierre", false)
	if err := tt.Click("See"); err != nil {
		t.Fatal(err)
	}
	if icons.SystemSymbols || !xcodeFileIcons {
		t.Fatal("switching back to See changed the file theme")
	}
	checkPreview("See", true)
	cfg := config.Load(path)
	if cfg.ProductIconTheme != "see" || cfg.FileIconTheme != "xcode" {
		t.Fatalf("reloaded icon themes = %q and %q, want see and xcode", cfg.ProductIconTheme, cfg.FileIconTheme)
	}
}

func TestSourceControlAutoFetchSwitchPersistsBothChoices(t *testing.T) {
	h := newHarness(t, t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	h.a.cfg = config.Load(path)
	tt := ui.NewTester(h.a.sourceControlPane, 600, 250)
	for _, want := range []bool{false, true} {
		toggle, ok := tt.AccessByRole(ui.RoleSwitch, locales.AutoFetchGitRepositories())
		if !ok || toggle.Bounds.W <= 0 || toggle.Bounds.H <= 0 {
			t.Fatal("the Git auto-fetch switch is not visible")
		}
		b := toggle.Bounds
		tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
		if got := config.Load(path).GitAutoFetchEnabled(); got != want {
			t.Fatalf("reloaded Git auto-fetch = %v, want %v", got, want)
		}
	}
}

func TestVibrancySettingChangedAppliesAndPersists(t *testing.T) {
	h := newHarness(t, t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	h.a.cfg = config.Load(path)
	applied := 0
	h.a.vibrancyChanged = func() { applied++ }

	h.a.cfg.SetBetaEnabled(config.BetaSidebarVibrancy, true)
	h.a.vibrancySettingChanged()
	if applied != 1 {
		t.Fatalf("vibrancy applied %d times, want 1", applied)
	}
	if !config.Load(path).BetaEnabled(config.BetaSidebarVibrancy) {
		t.Fatal("sidebar vibrancy beta state was not persisted")
	}
}
