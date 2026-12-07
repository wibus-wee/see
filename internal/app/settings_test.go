package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/internal/config"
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
	tt := ui.NewTester(h.a.iconThemeSettings, 600, 200)
	if err := tt.Click("Xcode"); err != nil {
		t.Fatal(err)
	}
	if !icons.SystemSymbols || xcodeFileIcons {
		t.Fatal("switching the product theme did not apply independently")
	}
	xcode, foundXcode := tt.Find("Xcode")
	pierre, foundPierre := tt.Find("Pierre")
	if !foundXcode || !foundPierre {
		t.Fatal("the icon theme choices are not visible")
	}
	tt.ClickAt(xcode.X+xcode.W/2, pierre.Y+pierre.H/2)
	if !icons.SystemSymbols || !xcodeFileIcons {
		t.Fatal("switching the file theme did not apply")
	}
	if err := tt.Click("See"); err != nil {
		t.Fatal(err)
	}
	if icons.SystemSymbols || !xcodeFileIcons {
		t.Fatal("switching back to See changed the file theme")
	}
	cfg := config.Load(path)
	if cfg.ProductIconTheme != "see" || cfg.FileIconTheme != "xcode" {
		t.Fatalf("reloaded icon themes = %q and %q, want see and xcode", cfg.ProductIconTheme, cfg.FileIconTheme)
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
