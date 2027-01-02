package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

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
	a := newApp(config.Load(""))
	a.feedback.onRecord = func(e feedbackEntry) { fb = append(fb, e) }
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

func TestWhatsNewMenuShowsSanitizedReleaseNotes(t *testing.T) {
	prev := bundledChangelog
	t.Cleanup(func() { bundledChangelog = prev })
	SetBundledChangelog("# Changelog\n\n## 0.4.6\n\n### Added\n\n- Render HTML previews in Markdown\n- Strip <script>alert(1)</script> and <img src=\"https://evil.example/pixel.png\">\n\n## 0.4.5\n\n- Older release notes\n")

	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	h.a.version = "0.4.6-canary.151"

	item := whatsNewMenuItem(h.a)
	if item == nil || item.Click == nil {
		t.Fatal("app menu has no What's New… item")
	}
	item.Click(nil, nil)
	h.tt.Frame()

	if !h.tt.HasText(locales.WhatsNewTitle()) {
		t.Fatalf("What's New overlay did not show its title: %q", h.tt.Texts())
	}
	for _, want := range []string{"0.4.6-canary.151", "Render HTML previews in Markdown", "0.4.6"} {
		if !h.tt.HasText(want) {
			t.Fatalf("What's New overlay missing %q: %q", want, h.tt.Texts())
		}
	}
	for _, bad := range []string{"alert(1)", "evil.example", "Older release notes"} {
		if h.tt.HasText(bad) {
			t.Fatalf("What's New overlay showed %q: %q", bad, h.tt.Texts())
		}
	}
	if got := h.a.release.whatsNewNotes; strings.Contains(got, "<script") || strings.Contains(got, "evil.example") {
		t.Fatalf("notes were not sanitized: %q", got)
	}
	for _, msg := range h.feedbackTexts() {
		if strings.Contains(msg, "chars") || strings.Contains(msg, "release notes ready") {
			t.Fatalf("What's New reported a debug toast: %q", msg)
		}
	}
}

func TestWhatsNewMenuWithoutNotesShowsReleasesLink(t *testing.T) {
	prev := bundledChangelog
	t.Cleanup(func() { bundledChangelog = prev })
	SetBundledChangelog("# Changelog\n\n## Unreleased\n")

	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	h.a.version = "0.4.6-canary.151"

	h.a.openWhatsNewFromMenu()
	h.tt.Frame()

	if !h.tt.HasText(locales.WhatsNewUnavailable()) {
		t.Fatalf("empty What's New overlay missing guidance: %q", h.tt.Texts())
	}
	if _, ok := h.tt.Find(locales.WhatsNewOpenReleases()); !ok {
		t.Fatalf("empty What's New overlay missing releases action: %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.tt.HasText(locales.WhatsNewUnavailable()) {
		t.Fatalf("Escape did not close empty What's New overlay: %q", h.tt.Texts())
	}
}

func TestWhatsNewOverlayCloses(t *testing.T) {
	prev := bundledChangelog
	t.Cleanup(func() { bundledChangelog = prev })
	SetBundledChangelog("# Changelog\n\n## 0.4.6\n\n- Render HTML previews in Markdown\n")

	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	h.a.version = "0.4.6-canary.151"

	h.a.openWhatsNewFromMenu()
	h.tt.Frame()
	if !h.tt.HasText(locales.WhatsNewTitle()) {
		t.Fatalf("What's New overlay did not open: %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.tt.HasText(locales.WhatsNewTitle()) {
		t.Fatalf("Escape did not close What's New: %q", h.tt.Texts())
	}

	h.a.openWhatsNewFromMenu()
	h.tt.Frame()
	if err := h.tt.Click(locales.Close()); err != nil {
		t.Fatalf("close button missing: %v", err)
	}
	h.tt.Frame()
	if h.tt.HasText(locales.WhatsNewTitle()) {
		t.Fatalf("close button did not close What's New: %q", h.tt.Texts())
	}

	h.a.openWhatsNewFromMenu()
	h.tt.Frame()
	clickAtWith(h.tt, 0, ui.Point{X: 4, Y: 4})
	h.tt.Frame()
	if h.tt.HasText(locales.WhatsNewTitle()) {
		t.Fatalf("backdrop click did not close What's New: %q", h.tt.Texts())
	}
}

func TestPostUpdateNoticeOpensWhatsNew(t *testing.T) {
	prev := bundledChangelog
	t.Cleanup(func() { bundledChangelog = prev })
	SetBundledChangelog("# Changelog\n\n## 0.4.6\n\n- Render HTML previews in Markdown\n\n## 0.4.5\n\n- Older release notes\n")

	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	h.a.version = "0.4.6"
	h.a.cfg.State().LastVersion = "0.4.5"
	if !h.a.checkPostUpdateLifecycle(bundledChangelog) {
		t.Fatal("expected upgrade notice")
	}
	h.tt.Frame()

	notice := locales.WhatsNewNotice("0.4.6", "0.4.5")
	if !h.tt.HasText(notice) {
		t.Fatalf("upgrade notice toast did not show: %q", h.tt.Texts())
	}
	if err := h.tt.Click(locales.WhatsNewOpen()); err != nil {
		t.Fatalf("upgrade notice has no view action: %v", err)
	}
	h.tt.Frame()
	if !h.tt.HasText(locales.WhatsNewTitle()) || !h.tt.HasText("Render HTML previews in Markdown") {
		t.Fatalf("upgrade notice action did not open What's New: %q", h.tt.Texts())
	}
	if _, ok := h.tt.Find(locales.WhatsNewOpenReleases()); !ok {
		t.Fatalf("What's New reader missing releases footer action: %q", h.tt.Texts())
	}
}
