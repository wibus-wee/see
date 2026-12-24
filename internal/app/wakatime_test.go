package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"see/internal/config"
	"see/internal/wakatime"
)

type capturedActivity struct {
	path          string
	review, write bool
}
type wakaTimeSpy struct {
	events  []capturedActivity
	closed  bool
	failure *wakatime.Failure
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

func (s *wakaTimeSpy) Failure() *wakatime.Failure { return s.failure }

func TestWakaTimePaneHintFollowsValidationAndFailure(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(k, home)
	}
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	h := newHarness(t, t.TempDir())
	a := h.a
	shared := &wakaTimeIntegration{}
	a.wakaTime = shared
	a.settings.pane = "wakatime"
	spy := new(wakaTimeSpy)
	shared.tracker = spy
	view := ui.NewTester(a.settingsView, 900, 680)
	view.Frame()

	setValidation := func(state int) {
		shared.mu.Lock()
		shared.validation = validationState{keyHash: "k", state: state}
		shared.mu.Unlock()
	}
	// The API's answer about the key wins over the tracker's guesswork.
	spy.failure = &wakatime.Failure{Kind: wakatime.FailureNetwork}
	setValidation(validationDone + int(wakatime.InvalidKey))
	view.Advance(150 * time.Millisecond)
	if !view.HasText("WakaTime 拒绝了这个 API 密钥") {
		t.Fatal("validation auth failure not shown")
	}
	setValidation(validationDone + int(wakatime.NetworkFailure))
	view.Advance(150 * time.Millisecond)
	if !view.HasText("无法连接 WakaTime") {
		t.Fatal("validation network failure not shown")
	}
	setValidation(validationChecking)
	view.Advance(150 * time.Millisecond)
	if !view.HasText("正在向 WakaTime 验证密钥") {
		t.Fatal("pending validation not shown")
	}
	// Without a validation verdict the tracker's failure kinds decide.
	setValidation(validationUnknown)
	view.Advance(150 * time.Millisecond)
	if !view.HasText("无法连接 WakaTime") {
		t.Fatal("tracker network failure not shown")
	}
	spy.failure = &wakatime.Failure{Kind: wakatime.FailureInstall}
	view.Advance(150 * time.Millisecond)
	if !view.HasText("无法从 GitHub 下载 WakaTime CLI") {
		t.Fatal("install failure not shown")
	}
	spy.failure = &wakatime.Failure{Kind: wakatime.FailureServer}
	view.Advance(150 * time.Millisecond)
	if !view.HasText("WakaTime 服务端无法访问或出错") {
		t.Fatal("server failure not shown")
	}
	spy.failure = nil
	view.Advance(150 * time.Millisecond)
	if view.HasText("时间统计失败") || view.HasText("无法连接 WakaTime") {
		t.Fatal("stale failure hint after recovery")
	}
}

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
	view.Advance(150 * time.Millisecond)
	if !view.HasText("已启用") || view.HasText("未启用 · 尚未下载 CLI") {
		t.Fatal("status did not follow another window enabling the integration")
	}
}
