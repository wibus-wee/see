package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"see/internal/workspace"
)

func (a *App) activityEnabled() bool { return a.wakaTime != nil && a.wakaTime.tracker != nil }

// ObserveInput sees keyboard and pointer presses, but MyGo routes wheel input
// separately through HandleInput. Never consume it: the enclosing scroll view
// still needs the event.
func (a *App) activityRegion(el ui.Element, path string, review bool) ui.Element {
	if !a.activityEnabled() || path == "" {
		return el
	}
	return el.ObserveInput(func(ev ui.InputEvent) { a.fileActivityInput(path, review, ev) }).
		OnScroll(func(ev ui.ScrollEvent) bool {
			a.activityScroll(path, review, ev)
			return false
		})
}

// activityScroll counts a scroll the user made, not its momentum, as
// activity on path.
func (a *App) activityScroll(path string, review bool, ev ui.ScrollEvent) {
	if a.activityEnabled() && path != "" && (ev.DX != 0 || ev.DY != 0) && !ev.Momentum {
		a.recordWakaTime(path, review, false)
	}
}

func (a *App) fileActivityInput(path string, review bool, ev ui.InputEvent) {
	switch ev.Kind {
	case ui.InputPointerDown, ui.InputKeyDown, ui.InputText, ui.InputCommand:
		a.recordWakaTime(path, review, false)
	}
}

// A read started by navigation may finish after a different tab has won.
// Consume its intent only once; watcher reloads never create one.
func (a *App) recordSourceOpen(d *doc) {
	if !a.activityEnabled() || d == nil {
		return
	}
	if d.loading && d.buf == nil {
		d.activityOnLoad = true
		return
	}
	if d.kind == workspace.Text && d.image == nil && !d.video && d.buf != nil && !d.untitled && d.err == nil && a.focus != nil && tabPath(a.focus.active) == d.path {
		a.recordWakaTime(d.path, false, false)
	}
}

func (a *App) reviewActivityPath(v *pullRequestReview, rel string) string {
	if !a.activityEnabled() || v.review == nil || v.root != a.git.root || a.git.head == "" || a.git.head != v.review.HeadSHA {
		return ""
	}
	p, _ := gitFilePath(v.root, rel)
	return p
}

// diffActivity counts the input and the scrolls of a diff view as review
// activity on path.
func (a *App) diffActivity(view ui.Element, path string) {
	a.activityRegion(view, path, true)
}

// Snapshot before editor dispatch and inspect after it. Rebuilds, background
// reloads and idle pointer motion alone never arm a measurement.
type editorActivity struct {
	pending, dragging bool
	selection         editor.Selection
	version           uint64
	y                 float64
}

func (p *editorActivity) before(st *editor.State, ev ui.InputEvent) {
	switch ev.Kind {
	case ui.InputKeyDown, ui.InputText, ui.InputCommand, ui.InputCompose:
	case ui.InputPointerDown:
		// A press arms the measurement until its release, so a drag
		// extending the selection counts.
		p.dragging = ev.Button == 0
	case ui.InputPointerUp:
		p.dragging = false
	default:
		return
	}
	if !p.pending {
		p.pending, p.selection, p.version, p.y = true, st.Selection(), st.Buffer.Version(), st.ScrollY()
	}
}
func (p *editorActivity) changed(st *editor.State) bool {
	if !p.pending {
		return false
	}
	p.pending = false
	return p.selection != st.Selection() || p.version != st.Buffer.Version() || p.y != st.ScrollY()
}

func (a *App) recordActiveTab(g *group) {
	if !a.activityEnabled() || g == nil {
		return
	}
	if isDiffTab(g.active) {
		if v := g.diffs[g.active]; v != nil && v.state != nil {
			a.recordWakaTime(a.tabFile(g, g.active), true, false)
		}
	} else {
		a.recordSourceOpen(a.docs[tabPath(g.active)])
	}
}
