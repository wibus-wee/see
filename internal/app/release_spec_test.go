package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"see/internal/config"
	"see/internal/datadir"
	"see/internal/logs"
	"see/internal/updater"
	"see/locales"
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

type stubDroppedSink struct {
	dropped uint64
}

func (s stubDroppedSink) Write(logs.Entry) {}
func (s stubDroppedSink) Close() error     { return nil }
func (s stubDroppedSink) Dropped() uint64  { return s.dropped }

func TestCopyDiagnosticSummaryNilCtxAndContext(t *testing.T) {
	base := t.TempDir()
	r := datadir.Root{
		Portable: true,
		Base:     base,
		Config:   filepath.Join(base, "config"),
		Cache:    filepath.Join(base, "cache"),
	}
	t.Cleanup(datadir.SetForTest(&r))

	cw := updater.NewCrashLogWriter(r.Cache, 5, 4096)
	crashPath, err := cw.Write(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC), "panic: diagnostic-test")
	if err != nil {
		t.Fatalf("CrashLogWriter.Write: %v", err)
	}

	var fb []feedbackEntry
	prevFB := feedbackLog
	feedbackLog = &fb
	t.Cleanup(func() { feedbackLog = prevFB })

	a := newApp(config.Load(""))
	a.version = "0.5.0"
	a.logs.SetSink(stubDroppedSink{dropped: 9})

	summary := a.copyDiagnosticSummary()
	if len(fb) == 0 || fb[len(fb)-1].kind != feedbackFailure || fb[len(fb)-1].msg != locales.MsgClipboardUnavailable() {
		t.Fatalf("expected clipboard unavailable failure notice when a.ctx == nil, got %+v", fb)
	}
	for _, want := range []string{
		"See Version: 0.5.0",
		"Logs Directory: " + r.LogsDir(),
		"Latest Crash Report: " + crashPath,
		"Dropped Log Entries: 9",
	} {
		if !strings.Contains(summary, want) {
			t.Fatalf("diagnostic summary missing %q:\n%s", want, summary)
		}
	}
	if !strings.Contains(summary, "(") {
		t.Fatalf("expected OSVersion parenthetical in diagnostic summary:\n%s", summary)
	}
}

func TestReleaseLifecycleLogsStateSaveFailure(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocker, []byte("file blocks directory creation"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Load(filepath.Join(blocker, "config.json"))
	cfg.State().LastVersion = "0.3.10"

	a := newApp(cfg)
	t.Cleanup(a.closeLogs)
	a.version = "0.4.3"

	if !a.checkPostUpdateLifecycle("# Changelog\n## 0.4.3\n- Fix\n") {
		t.Fatal("expected upgrade notice despite state save failure")
	}
	entries := a.logs.Snapshot()
	found := false
	for _, entry := range entries {
		if strings.Contains(entry.Message, "saving state version:") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected log entry containing %q, got %+v", "saving state version:", entries)
	}
}
