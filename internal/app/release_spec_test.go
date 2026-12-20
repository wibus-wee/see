package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"see/internal/config"
	"see/internal/updater"
)

func TestReleaseLifecyclePostUpdateSlicingAndPersistence(t *testing.T) {
	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "config.json")
	cfg := config.Load(cfgPath)
	st := cfg.State()
	st.LastVersion = "0.3.10"
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}

	a := newApp(cfg)
	a.version = "0.4.3"

	changelog := `# Changelog
## Unreleased
- Draft item

## 0.4.3
- Improved previews <script>alert(1)</script>

## 0.4.2
- Better modal keys ![](https://evil.tracker/pixel.png)

## 0.3.10
- Older version
`
	if !a.checkPostUpdateLifecycle(changelog) {
		t.Fatal("expected upgrade notice when version advanced from 0.3.10 to 0.4.3")
	}
	if !strings.Contains(a.release.whatsNewNotice, "0.4.3") || !strings.Contains(a.release.whatsNewNotice, "0.3.10") {
		t.Fatalf("unexpected upgrade notice: %q", a.release.whatsNewNotice)
	}
	if !strings.Contains(a.release.whatsNewNotes, "## 0.4.3") || !strings.Contains(a.release.whatsNewNotes, "## 0.4.2") {
		t.Fatalf("expected combined intermediate changelog notes, got %q", a.release.whatsNewNotes)
	}
	if strings.Contains(a.release.whatsNewNotes, "## 0.3.10") || strings.Contains(a.release.whatsNewNotes, "<script") || strings.Contains(a.release.whatsNewNotes, "pixel.png") {
		t.Fatalf("notes included old version or unsafe HTML/tracking elements: %q", a.release.whatsNewNotes)
	}

	// Re-loading state.json verifies LastVersion advanced to 0.4.3.
	reloaded, err := config.LoadState(config.StatePath(cfgPath))
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.LastVersion != "0.4.3" {
		t.Fatalf("persisted LastVersion = %q want 0.4.3", reloaded.LastVersion)
	}
	if a.checkPostUpdateLifecycle(changelog) {
		t.Fatal("same-version relaunch must not repeat upgrade notice")
	}
}

func TestLoadLocalChangelogUsesBundledCopy(t *testing.T) {
	prev := bundledChangelog
	t.Cleanup(func() { bundledChangelog = prev })
	SetBundledChangelog("# Changelog\n## 0.4.5\n- Embedded note\n")
	got := loadLocalChangelog()
	if !strings.Contains(got, "Embedded note") {
		t.Fatalf("loadLocalChangelog did not fall back to bundled changelog: %q", got)
	}
}

func TestReleaseLifecycleChannelGuidanceDiagnosticsAndRelocation(t *testing.T) {
	a := newApp(config.Load(""))
	a.version = "0.4.3"

	ch, msg := a.channelUpdateGuidance("0.4.4", updater.ChannelContext{
		OS:         "darwin",
		Executable: "/opt/homebrew/Caskroom/see/0.4.3/See.app/Contents/MacOS/See",
	})
	if ch != updater.ChannelHomebrew || !strings.Contains(msg, "brew upgrade --cask see") {
		t.Fatalf("homebrew guidance mismatch: ch=%s msg=%q", ch, msg)
	}

	summary := a.diagnosticSummary(updater.ChannelContext{
		OS:         "darwin",
		Executable: "/opt/homebrew/Caskroom/see/0.4.3/See.app/Contents/MacOS/See",
	})
	for _, want := range []string{"See Version: 0.4.3", "Install Channel: homebrew", "Display Server:"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("diagnostic summary missing %q: %q", want, summary)
		}
	}

	reloc := a.checkBundleRelocation("/Volumes/See 0.4.3/See.app/Contents/MacOS/See", true, false)
	if !reloc.CanOfferRelocation() || filepath.ToSlash(reloc.TargetPath) != "/Applications/See.app" {
		t.Fatalf("expected relocation guidance from DMG volume, got %+v", reloc)
	}

	_ = os.Getenv("HOME") // keep os import clean if extended later
}
