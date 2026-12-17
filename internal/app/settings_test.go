package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/internal/config"
	"see/internal/workspace"
	"see/locales"
)

type settingsTestHost struct {
	*fakeHost
	workspaceFocused bool
}

func (h *settingsTestHost) FocusWorkspace() { h.workspaceFocused = true }

func TestAdvancedSettingsOpenConfigInEditor(t *testing.T) {
	for _, tc := range []struct {
		name     string
		existing bool
	}{
		{name: "from workspace", existing: true},
		{name: "from welcome with no config yet"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "custom-data", "config.json")
			const contents = `{"hiddenNames":"test-setting"}`
			var root string
			if tc.existing {
				root = t.TempDir()
				if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			h := newHarness(t, root)
			h.a.cfg = config.Load(path)
			h.a.showWelcome.Set(root == "")
			host := &settingsTestHost{fakeHost: h.host}
			h.a.host = host
			t.Cleanup(func() {
				if h.a.saveTimer != nil {
					h.a.saveTimer.Stop()
				}
			})

			tt := ui.NewTester(h.a.advancedPane, 760, 250)
			if _, ok := tt.Find(filepath.Dir(path)); !ok {
				t.Fatalf("advanced settings did not display data folder %q", filepath.Dir(path))
			}
			for range 2 {
				if err := tt.Click(locales.MsgOpen()); err != nil {
					t.Fatal(err)
				}
				if h.a.showWelcome.Get() || !host.workspaceFocused || h.a.root != root {
					t.Fatal("Open did not bring the editor forward in the same workspace")
				}
				if got := h.a.focus.order; len(got) != 1 || got[0] != h.a.focus.active {
					t.Fatalf("expected one active config tab, got %v (active %q)", got, h.a.focus.active)
				}
				d := h.a.docs[h.a.focus.active]
				if d == nil || d.path != workspace.DiskSpelling(path) {
					t.Fatalf("active tab is %q, want %q", h.a.focus.active, path)
				}
				h.settle(func() bool { return !d.loading })
				if d.buf == nil || d.err != nil {
					t.Fatalf("config did not load as an editor buffer: %v", d.err)
				}
				if tc.existing && d.buf.Line(0) != contents {
					t.Fatalf("config opened with %q, want %q", d.buf.Line(0), contents)
				}
			}
			if !h.tt.HasText("config.json") {
				t.Fatal("the single-file jump bar did not show the config filename")
			}
			if _, shown := h.tt.AccessNamed(locales.MsgSwitchProject()); shown != (root != "") {
				t.Fatalf("project control shown = %v, want %v", shown, root != "")
			}
		})
	}
}

func TestIconThemeSettingsApplyAndPersistIndependently(t *testing.T) {
	h := newHarness(t, t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	h.a.cfg = config.Load(path)
	preserveIconThemeSignals(t)
	applyIconThemesForPlatform(h.a.cfg, "darwin")
	if productIconTheme.Peek() != "see" || nativeFileIcons.Peek() {
		t.Fatal("missing preferences should use See product icons and Pierre file icons")
	}
	tt := ui.NewTester(func() { h.a.appearancePaneForPlatform("darwin") }, 600, 360)
	checkPreview := func(label string, selected bool) {
		t.Helper()
		if preview, ok := tt.AccessByRole(ui.RoleToggleButton, label); !ok || preview.Checked != selected {
			t.Errorf("%s preview: found %v, selected %v, want selected %v", label, ok, preview.Checked, selected)
		}
	}
	checkPreview("See", true)
	checkPreview("Pierre", true)
	checkPreview("Kubai Icons", false)
	if err := tt.Click("Xcode"); err != nil {
		t.Fatal(err)
	}
	if productIconTheme.Peek() != "xcode" || nativeFileIcons.Peek() {
		t.Fatal("switching the product theme did not apply independently")
	}
	checkPreview("See", false)
	checkPreview("Pierre", true)
	var fileXcode ui.Rect
	for _, preview := range tt.AccessAll() {
		if preview.Role == ui.RoleToggleButton && preview.Name == "Xcode" && !preview.Checked {
			fileXcode = preview.Bounds
			break
		}
	}
	if fileXcode.W == 0 {
		t.Fatal("the Xcode file icon theme choice is not visible")
	}
	tt.ClickAt(ui.Point{X: fileXcode.X + fileXcode.W/2, Y: fileXcode.Y + fileXcode.H/2})
	if productIconTheme.Peek() != "xcode" || !nativeFileIcons.Peek() {
		t.Fatal("switching the file theme did not apply")
	}
	checkPreview("Pierre", false)
	if err := tt.Click("See"); err != nil {
		t.Fatal(err)
	}
	if productIconTheme.Peek() != "see" || !nativeFileIcons.Peek() {
		t.Fatal("switching back to See changed the file theme")
	}
	checkPreview("See", true)
	cfg := config.Load(path)
	if cfg.ProductIconTheme != "see" || cfg.FileIconTheme != "xcode" {
		t.Fatalf("reloaded icon themes = %q and %q, want see and xcode", cfg.ProductIconTheme, cfg.FileIconTheme)
	}
	if err := tt.Click("Kubai Icons"); err != nil {
		t.Fatal(err)
	}
	checkPreview("See", false)
	checkPreview("Kubai Icons", true)
	if productIconTheme.Peek() != "kubai" || !nativeFileIcons.Peek() {
		t.Fatal("switching to Kubai Icons changed the file theme or did not apply")
	}
	cfg = config.Load(path)
	if cfg.ProductIconTheme != "kubai" || cfg.FileIconTheme != "xcode" {
		t.Fatalf("reloaded icon themes = %q and %q, want kubai and xcode", cfg.ProductIconTheme, cfg.FileIconTheme)
	}
}

func TestIconThemeSettingsHideUnavailableThemesWithoutRewritingConfig(t *testing.T) {
	h := newHarness(t, t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	const stored = `{"productIconTheme":"xcode","fileIconTheme":"xcode"}`
	if err := os.WriteFile(path, []byte(stored), 0o600); err != nil {
		t.Fatal(err)
	}
	h.a.cfg = config.Load(path)
	preserveIconThemeSignals(t)
	for _, platform := range []string{"darwin", "linux", "windows"} {
		t.Run(platform, func(t *testing.T) {
			wantThemes := platform == "darwin"
			productIconTheme.Set("xcode")
			nativeFileIcons.Set(true)
			applyIconThemesForPlatform(h.a.cfg, platform)
			if (productIconTheme.Peek() == "xcode") != wantThemes || nativeFileIcons.Peek() != wantThemes {
				t.Fatalf("product=%q, Xcode file icons=%v, want Xcode on both: %v", productIconTheme.Peek(), nativeFileIcons.Peek(), wantThemes)
			}
			tt := ui.NewTester(func() { h.a.appearancePaneForPlatform(platform) }, 600, 250)
			for _, key := range []string{"productIconTheme", "fileIconTheme"} {
				for _, label := range []string{appearanceSettingsText(key), appearanceSettingsText(key + "Hint")} {
					wantRow := key == "productIconTheme" || wantThemes
					if _, found := tt.Find(label); found != wantRow {
						t.Errorf("found %q = %v, want %v", label, found, wantRow)
					}
				}
			}
			if _, found := tt.AccessByRole(ui.RoleToggleButton, "Xcode"); found != wantThemes {
				t.Errorf("Xcode icon theme available = %v, want %v", found, wantThemes)
			}
			if _, found := tt.AccessByRole(ui.RoleToggleButton, "Kubai Icons"); !found {
				t.Error("Kubai Icons should be available")
			}
			if _, found := tt.Find(locales.Dark()); !found {
				t.Error("color appearance controls should remain visible")
			}
			if h.a.cfg.ProductIconTheme != "xcode" || h.a.cfg.FileIconTheme != "xcode" {
				t.Fatal("applying unavailable themes changed the in-memory config")
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != stored {
				t.Fatalf("config was not preserved: read error=%v, contents=%q", err, data)
			}
		})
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
		tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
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
