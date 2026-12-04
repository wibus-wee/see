package app

import (
	"path/filepath"
	"strings"

	"see/internal/wakatime"
)

// All project windows share one integration. Settings changes and activity are
// delivered on the UI thread; the tracker owns its asynchronous CLI work.
type wakaTimeIntegration struct {
	revision      uint64
	editorVersion string
	tracker       interface {
		Record(path string, review, write bool)
		Close()
		Err() error
	}
}

func (w *wakaTimeIntegration) configure(key string) {
	if w == nil {
		return
	}
	w.revision++
	if w.tracker != nil {
		w.tracker.Close()
		w.tracker = nil
	}
	if key = strings.TrimSpace(key); key != "" {
		w.tracker = wakatime.New(key, w.editorVersion)
	}
}

func (a *App) recordWakaTime(path string, review, write bool) {
	if a.wakaTime == nil || a.wakaTime.tracker == nil || !filepath.IsAbs(path) || !a.workspaceTrusted() || !a.withinWorkspace(path) {
		return
	}
	a.wakaTime.tracker.Record(path, review, write)
}

func (w *wakaTimeIntegration) err() error {
	if w == nil || w.tracker == nil {
		return nil
	}
	return w.tracker.Err()
}
