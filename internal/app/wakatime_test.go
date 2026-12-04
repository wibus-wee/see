package app

import (
	"path/filepath"
	"see/internal/config"
	"testing"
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
