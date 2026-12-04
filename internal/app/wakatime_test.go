package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"see/internal/config"
)

type capturedActivity struct {
	path          string
	review, write bool
}
type wakaTimeSpy struct {
	events []capturedActivity
	closed bool
}

func (s *wakaTimeSpy) Record(p string, r, w bool) {
	s.events = append(s.events, capturedActivity{p, r, w})
}
func (s *wakaTimeSpy) Close() { s.closed = true }

func TestWakaTimeTrustAndDisableAcrossWindows(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "read.go")
	other := filepath.Join(t.TempDir(), "private.go")
	spy := new(wakaTimeSpy)
	shared := &wakaTimeIntegration{tracker: spy}
	cfg := new(config.Config)
	first := &App{cfg: cfg, root: root, wakaTime: shared}
	second := &App{cfg: cfg, root: root, wakaTime: shared}
	first.recordWakaTime(file, false, false)
	cfg.Trust(root)
	first.recordWakaTime(other, false, false)
	first.recordWakaTime(file, true, false)
	second.wakaTime.configure("  ")
	first.recordWakaTime(file, false, true)
	if !spy.closed || len(spy.events) != 1 || spy.events[0] != (capturedActivity{file, true, false}) || shared.tracker != nil {
		t.Fatalf("disable/trust: closed=%t events=%v", spy.closed, spy.events)
	}
}

func (s *wakaTimeSpy) Err() error { return nil }

func TestWakaTimeStatusFollowsSavedSettingNotDraft(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(k, home)
	}
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	h := newHarness(t, t.TempDir())
	a := h.a
	a.wakaTime = &wakaTimeIntegration{}
	a.settings.pane = "wakatime"
	view := ui.NewTester(a.settingsView, 900, 680)
	view.Frame()
	a.settings.wakaDraft = "unsaved"
	view.Frame()
	if !view.HasText("未启用 · 尚未下载 CLI") {
		t.Fatal("an unsaved draft should still show the inactive, not downloaded state")
	}
	a.wakaTime.tracker = new(wakaTimeSpy)
	a.wakaTime.revision++
	view.Frame()
	if !view.HasText("已启用") || view.HasText("未启用 · 尚未下载 CLI") {
		t.Fatal("status did not follow another window enabling the integration")
	}
}
