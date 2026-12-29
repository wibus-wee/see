package app

import (
	"runtime/debug"
	"time"

	"github.com/egoist/mygo/ui"
)

const hiddenReclaimDelay = 20 * time.Second

func (a *App) watchWindowHiddenMemoryReclaim(c *ui.Context) {
	if c == nil {
		return
	}
	gen := a.gen
	var timer *time.Timer
	ui.Watch(func() bool { return c.WindowHidden().Get() }, func(hidden, _ bool) {
		if timer != nil {
			timer.Stop()
			timer = nil
		}
		if !hidden {
			return
		}
		timer = time.AfterFunc(hiddenReclaimDelay, func() {
			a.post.Post(func() {
				if a.gen == gen && a.ctx != nil && a.ctx.WindowHidden().Peek() {
					a.reclaimIdleMemory(true)
				}
			})
		})
	})
}

// reclaimIdleMemory releases rebuildable caches (hex page buffers, cached
// rendered markdown strings, windowed syntax states, and decoded image pixel
// backing) when windows are hidden or idle, and returns free spans to the OS.
func (a *App) reclaimIdleMemory(force bool) (evictedPages, releasedBitmaps int) {
	activePaths := map[string]bool{}
	for _, g := range a.groups() {
		if g.active != "" {
			activePaths[tabPath(g.active)] = true
		}
	}
	for _, d := range a.docs {
		if d == nil {
			continue
		}
		if !force && activePaths[d.path] {
			continue
		}
		if d.hex != nil && len(d.hex.pages) > 0 {
			evictedPages += len(d.hex.pages)
			d.hex.pages = map[int64]*hexPage{}
			bumpGitView(d.hex.revision)
		}
		if d.markdownCached {
			d.markdownCached = false
			d.markdownText = ""
		}
		releasedBitmaps += d.releaseMarkdownImages()
		if d.syntaxEng != nil {
			d.syntaxEng.ClearWindows()
		}
		if d.image != nil {
			d.image.ReleasePixels()
			releasedBitmaps++
		}
	}
	a.reclaimGitHubCaches()
	if evictedPages > 0 || releasedBitmaps > 0 || force {
		debug.FreeOSMemory()
	}
	return evictedPages, releasedBitmaps
}
