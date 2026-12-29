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
	if nativeProductIcons.Peek() || nativeFileIcons.Peek() {
		t.Fatal("missing preferences should use See product icons and Pierre file icons")
	}
	tt := ui.NewTester(func() { h.a.appearancePaneForPlatform("darwin") }, 600, 250)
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
	if !nativeProductIcons.Peek() || nativeFileIcons.Peek() {
		t.Fatal("switching the product theme did not apply independently")
	}
	checkPreview("See", false)
	checkPreview("Pierre", true)
	xcode, foundXcode := tt.Find("Xcode")
	pierre, foundPierre := tt.Find("Pierre")
	if !foundXcode || !foundPierre {
		t.Fatal("the icon theme choices are not visible")
	}
	tt.ClickAt(ui.Point{X: xcode.X + xcode.W/2, Y: pierre.Y + pierre.H/2})
	if !nativeProductIcons.Peek() || !nativeFileIcons.Peek() {
		t.Fatal("switching the file theme did not apply")
	}
	checkPreview("Pierre", false)
	if err := tt.Click("See"); err != nil {
		t.Fatal(err)
	}
	if nativeProductIcons.Peek() || !nativeFileIcons.Peek() {
		t.Fatal("switching back to See changed the file theme")
	}
	checkPreview("See", true)
	cfg := config.Load(path)
	if cfg.ProductIconTheme != "see" || cfg.FileIconTheme != "xcode" {
		t.Fatalf("reloaded icon themes = %q and %q, want see and xcode", cfg.ProductIconTheme, cfg.FileIconTheme)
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
			nativeProductIcons.Set(true)
			nativeFileIcons.Set(true)
			applyIconThemesForPlatform(h.a.cfg, platform)
			if nativeProductIcons.Peek() != wantThemes || nativeFileIcons.Peek() != wantThemes {
				t.Fatalf("Xcode enabled for product=%v, file=%v, want %v", nativeProductIcons.Peek(), nativeFileIcons.Peek(), wantThemes)
			}
			tt := ui.NewTester(func() { h.a.appearancePaneForPlatform(platform) }, 600, 250)
			for _, key := range []string{"productIconTheme", "fileIconTheme"} {
				for _, label := range []string{appearanceSettingsText(key), appearanceSettingsText(key + "Hint")} {
					if _, found := tt.Find(label); found != wantThemes {
						t.Errorf("found %q = %v, want %v", label, found, wantThemes)
					}
				}
			}
			if _, found := tt.AccessByRole(ui.RoleToggleButton, "Xcode"); found != wantThemes {
				t.Errorf("Xcode icon theme available = %v, want %v", found, wantThemes)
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

func TestAboutPaneShowsSignatureAndAttribution(t *testing.T) {
	root := t.TempDir()
	h := newHarness(t, root)

	tt := ui.NewTester(h.a.aboutPane, 560, 720)
	if _, ok := tt.Find(locales.AboutAttribution()); !ok {
		t.Fatalf("about pane missing attribution %q", locales.AboutAttribution())
	}
	sig, ok := tt.AccessByRole(ui.RoleImage, "wibus")
	if !ok || sig.Bounds.W <= 0 || sig.Bounds.H <= 0 {
		t.Fatalf("about pane wibus signature missing or zero-sized: found=%v bounds=%+v", ok, sig.Bounds)
	}
	if bottom := sig.Bounds.Y + sig.Bounds.H; bottom < 640 || bottom > 720 {
		t.Fatalf("about pane wibus signature bottom = %.1f, want pinned near 720px viewport bottom", bottom)
	}
}
