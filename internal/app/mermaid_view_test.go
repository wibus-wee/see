package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/firede/limu/scene"

	"see/internal/config"
	"see/locales"
)

func enableMermaidPreview(h *harness) {
	h.a.cfg.SetBetaEnabled(config.BetaMermaidPreview, true)
}

func TestMermaidPreviewRequiresBetaFeature(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"flow.mmd": "flowchart LR\n  A[Input] --> B[Output]\n",
	}))
	d := h.open("flow.mmd")
	if h.a.commandEnabled("markdown.preview") {
		t.Fatal("mermaid preview command enabled without beta feature")
	}
	h.a.openMarkdownTab(h.a.focus)
	if got := h.a.focus.active; got != d.path {
		t.Fatalf("preview opened without beta feature: %q", got)
	}
	enableMermaidPreview(h)
	if !h.a.commandEnabled("markdown.preview") {
		t.Fatal("mermaid preview command disabled with beta feature")
	}
	h.a.openMarkdownTab(h.a.focus)
	if got := h.a.focus.active; got != markdownTab(d.path) {
		t.Fatalf("preview did not open with beta feature: %q", got)
	}
}

func TestMermaidPreviewRendersNativeScene(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"flow.mmd": "flowchart LR\n  A[Input] --> B[Output]\n",
	}))
	enableMermaidPreview(h)
	d := h.open("flow.mmd")
	if got := d.buf.Language(); got == nil || got.Name != "Mermaid" {
		t.Fatalf("language: %v", got)
	}
	h.a.openMarkdownTab(h.a.focus)
	h.tt.Frame()
	h.settleFrames(func() bool { return d.mermaid.scene != nil || d.mermaid.err != nil })
	h.tt.Frame()
	if d.mermaid.err != nil {
		t.Fatal(d.mermaid.err)
	}
	if d.mermaid.scene == nil || len(d.mermaid.scene.Items) == 0 {
		t.Fatalf("scene: %#v", d.mermaid.scene)
	}
	if got := h.a.focus.active; got != markdownTab(d.path) {
		t.Fatalf("active tab: %q", got)
	}
}

func TestMermaidPreviewKeyboardFocusOnOpen(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"flow.mmd": "flowchart LR\n  A[Input] --> B[Output]\n",
	}))
	enableMermaidPreview(h)
	d := h.open("flow.mmd")
	jumpShortcut(t, "Open Preview").run(h.a)
	h.settleFrames(func() bool { return d.mermaid.scene != nil || d.mermaid.err != nil })
	if d.mermaid.err != nil {
		t.Fatal(d.mermaid.err)
	}
	h.tt.Key(0, ui.KeyEqual)
	h.tt.Frame()
	if got := d.mermaid.zoomScale(); got <= 1 {
		t.Fatalf("keyboard zoom immediately after opening preview: %v", got)
	}
}

func TestMermaidPreviewReportsSyntaxError(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"bad.mmd": "flowchart LR\n  A[broken\n"}))
	enableMermaidPreview(h)
	d := h.open("bad.mmd")
	h.a.openMarkdownTab(h.a.focus)
	h.tt.Frame()
	h.settleFrames(func() bool { return d.mermaid.scene != nil || d.mermaid.err != nil })
	if d.mermaid.err == nil {
		t.Fatal("expected syntax error")
	}
}

func TestMermaidViewLayoutCentersAndZoomsAtPoint(t *testing.T) {
	sc := &scene.Scene{Width: 200, Height: 100}
	m := &mermaidRender{}
	x, y, w, h := mermaidLayout(sc, m, 800, 600)
	if x != 300 || y != 250 || w != 200 || h != 100 {
		t.Fatalf("centered layout: %v,%v %vx%v", x, y, w, h)
	}
	m.zoomAt(sc, 800, 600, 500, 300, 2)
	if m.zoomScale() != 2 {
		t.Fatalf("zoom: %v", m.zoomScale())
	}
	ox, oy, _, _ := mermaidLayout(sc, m, 800, 600)
	sceneX, sceneY := float32(200), float32(50)
	if got := ox + sceneX*float32(m.zoomScale()); got != 500 {
		t.Fatalf("zoom anchor x: got %v want 500 (origin %v pan %v)", got, ox, m.panX)
	}
	if got := oy + sceneY*float32(m.zoomScale()); got != 300 {
		t.Fatalf("zoom anchor y: got %v want 300", got)
	}
}

func TestMermaidViewPanClampsToContentEdges(t *testing.T) {
	sc := &scene.Scene{Width: 200, Height: 100}
	m := &mermaidRender{}
	m.panBy(sc, 800, 600, 1000, -1000)
	if m.panX != 300 || m.panY != -250 {
		t.Fatalf("small content clamp: %v,%v", m.panX, m.panY)
	}
	m.resetView()
	sc.Width = 1000
	m.panBy(sc, 800, 600, 1000, 0)
	if m.panX != 100 {
		t.Fatalf("large content clamp: %v", m.panX)
	}
}

func TestMermaidPreviewZoomPanKeyboardInput(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"flow.mmd": "flowchart LR\n  A[Input] --> B[Output]\n",
	}))
	enableMermaidPreview(h)
	d := h.open("flow.mmd")
	h.a.openMarkdownTab(h.a.focus)
	h.settleFrames(func() bool { return d.mermaid.scene != nil || d.mermaid.err != nil })
	if d.mermaid.err != nil {
		t.Fatal(d.mermaid.err)
	}
	h.tt.Frame()
	view, ok := h.tt.AccessByRole(ui.RoleImage, locales.MsgMermaidPreview())
	if !ok || view.Bounds.W == 0 {
		t.Fatalf("preview viewport: %#v", view)
	}
	cx, cy := view.Bounds.X+view.Bounds.W/2, view.Bounds.Y+view.Bounds.H/2

	h.tt.Pinch(cx, cy, 1.5)
	h.tt.Frame()
	if got := d.mermaid.zoomScale(); got <= 1 {
		t.Fatalf("pinch zoom: %v", got)
	}
	beforeX, beforeY := d.mermaid.panX, d.mermaid.panY
	h.tt.Scroll(cx, cy, 20, 40)
	h.tt.Frame()
	if d.mermaid.panX == beforeX && d.mermaid.panY == beforeY {
		t.Fatalf("touchpad scroll did not pan: %v,%v", d.mermaid.panX, d.mermaid.panY)
	}

	h.tt.ClickAt(cx, cy)
	h.tt.Frame()
	zoomBeforeKey := d.mermaid.zoomScale()
	h.tt.Key(0, ui.KeyEqual)
	h.tt.Frame()
	if got := d.mermaid.zoomScale(); got <= zoomBeforeKey {
		t.Fatalf("keyboard zoom-in did not reach focused viewport: %v before %v focused=%v", got, zoomBeforeKey, view.Focused)
	}
	h.tt.Key(0, ui.Key0)
	h.tt.Frame()
	if d.mermaid.zoomScale() != 1 || d.mermaid.panX != 0 || d.mermaid.panY != 0 {
		t.Fatalf("reset: zoom %v pan %v,%v", d.mermaid.zoomScale(), d.mermaid.panX, d.mermaid.panY)
	}

	h.tt.Advance(time.Second)
	h.tt.Press(cx, cy)
	h.tt.Move(cx+40, cy+25)
	h.tt.Release(cx+40, cy+25)
	h.tt.Frame()
	if d.mermaid.panX == 0 && d.mermaid.panY == 0 {
		t.Fatal("mouse drag did not pan")
	}
	d.mermaid.resetView()
	h.tt.Advance(time.Second)
	h.tt.ClickAt(cx, cy)
	h.tt.ClickAt(cx, cy)
	h.tt.Frame()
	if got := d.mermaid.zoomScale(); got <= 1 {
		t.Fatalf("double-click zoom: %v", got)
	}
}

func TestMermaidViewportInputMouseWheelAndScrollDirections(t *testing.T) {
	sc := &scene.Scene{Width: 200, Height: 100}
	d := &doc{}
	m := &d.mermaid
	if !(&App{}).mermaidViewportInput(d, sc, 800, 600, ui.InputEvent{Kind: ui.InputScroll, X: 400, Y: 300, DY: -100, Mods: ui.Ctrl}) {
		t.Fatal("ctrl wheel was not handled")
	}
	if got := m.zoomScale(); got <= 1 {
		t.Fatalf("ctrl wheel up zoom: %v", got)
	}
	if !(&App{}).mermaidViewportInput(d, sc, 800, 600, ui.InputEvent{Kind: ui.InputScroll, DX: 20, DY: 40, Precise: true}) {
		t.Fatal("touchpad scroll was not handled")
	}
	if m.panX >= 0 || m.panY >= 0 {
		t.Fatalf("touchpad pan direction: %v,%v", m.panX, m.panY)
	}
}

func TestMermaidPreviewDisablingBetaRestoresSource(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"flow.mmd": "flowchart LR\n  A[Input] --> B[Output]\n",
	}))
	enableMermaidPreview(h)
	d := h.open("flow.mmd")
	g := h.a.focus
	h.a.openMarkdownTab(g)
	preview := markdownTab(d.path)
	if !g.has(preview) {
		t.Fatal("preview did not open")
	}
	h.a.cfg.SetBetaEnabled(config.BetaMermaidPreview, false)
	h.a.betaSettingChanged(config.BetaMermaidPreview)
	if g.has(preview) || !g.has(d.path) || g.active != d.path {
		t.Fatalf("duplicate source not restored: order=%v active=%q", g.order, g.active)
	}

	enableMermaidPreview(h)
	h.a.openMarkdownTab(g)
	h.a.closeTab(g, d.path)
	if !g.has(preview) || g.has(d.path) {
		t.Fatalf("preview-only setup: order=%v", g.order)
	}
	h.a.cfg.SetBetaEnabled(config.BetaMermaidPreview, false)
	h.a.betaSettingChanged(config.BetaMermaidPreview)
	if g.has(preview) || !g.has(d.path) || g.active != d.path {
		t.Fatalf("preview-only tab not converted: order=%v active=%q", g.order, g.active)
	}
}
