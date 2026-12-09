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
	observe := func(ev ui.InputEvent) { a.fileActivityInput(path, review, ev) }
	// TODO(mygo 1.0): HandleInput is gone: use OnPointer, OnPointerMove, OnKey, OnScroll and OnTouch
	return el.ObserveInput(observe).HandleInput(func(ev ui.InputEvent) bool {
		a.activityScroll(path, review, ev)
		return false
	})
}

func (a *App) activityScroll(path string, review bool, ev ui.InputEvent) {
	// TODO(mygo 1.0): this ui.InputKind is gone: use OnPointer (ui.PointerEvent), OnPointerMove, OnKey (ui.KeyEvent), OnScroll, OnPinch and OnTouch
	if a.activityEnabled() && path != "" && ev.Kind == ui.InputScroll {
		a.fileActivityInput(path, review, ev)
	}
}

func (a *App) fileActivityInput(path string, review bool, ev ui.InputEvent) {
	// TODO(mygo 1.0): this ui.InputKind is gone: use OnPointer (ui.PointerEvent), OnPointerMove, OnKey (ui.KeyEvent), OnScroll, OnPinch and OnTouch
	switch ev.Kind {
	case ui.InputPointerDown, ui.InputKeyDown, ui.InputText, ui.InputCommand:
	case ui.InputScroll:
		if ev.DX == 0 && ev.DY == 0 || ev.Momentum {
			return
		}
	default:
		return
	}
	a.recordWakaTime(path, review, false)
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

func (a *App) diffActivity(view ui.Element, state *editor.DiffState, path string) {
	if !a.activityEnabled() || path == "" {
		return
	}
	view.ObserveInput(func(ev ui.InputEvent) { a.fileActivityInput(path, true, ev) })
	// DiffView's inner editor consumes wheel events before outer handlers.
	// Compare the same viewer's position while the pointer is over it.
	y := state.ScrollY()
	type position struct {
		state                  *editor.DiffState
		y, viewport            float64
		oldVersion, newVersion uint64
		old, new               *editor.Buffer
		width                  float32
		comparing              bool
	}
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	previous := ui.Local(view, "diff-activity", func() position { return position{} })
	next := position{state, y, state.ViewportHeight(), state.Old.Version(), state.New.Version(), state.Old, state.New, view.Bounds().W, state.Comparing()}
	moved := previous.y != y
	previous.y = y
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if moved && *previous == next && !next.comparing && view.Hovered() {
		a.recordWakaTime(path, true, false)
	}
	*previous = next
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
	// TODO(mygo 1.0): this ui.InputKind is gone: use OnPointer (ui.PointerEvent), OnPointerMove, OnKey (ui.KeyEvent), OnScroll, OnPinch and OnTouch
	switch ev.Kind {
	case ui.InputKeyDown, ui.InputText, ui.InputCommand, ui.InputCompose, ui.InputScroll:
	case ui.InputPointerDown:
		p.dragging = ev.Button == 0
	case ui.InputPointerUp:
		p.dragging = false
	case ui.InputPointerMove:
		// A drag extends the selection between the press and its release.
		if !p.dragging {
			return
		}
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
