package app

import (
	"math"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/firede/limu"
	limulayout "github.com/firede/limu/layout"
	"github.com/firede/limu/limumygo"
	"github.com/firede/limu/scene"
	"github.com/firede/limu/style"

	"see/internal/config"
	"see/locales"
)

const (
	mermaidMinZoom = 0.1
	mermaidMaxZoom = 8
)

type mermaidRender struct {
	version   uint64
	loaded    bool
	seq       uint64
	rendering bool
	scene     *scene.Scene
	err       error

	zoom      float64
	panX      float32
	panY      float32
	dragging  bool
	dragMoved bool
	pressX    float32
	pressY    float32
	pressPanX float32
	pressPanY float32
}

func isMermaid(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mmd", ".mermaid":
		return true
	}
	return false
}

func (a *App) hasRenderedPreview(path string) bool {
	return isMarkdown(path) || (isMermaid(path) && a.cfg.BetaEnabled(config.BetaMermaidPreview))
}

func limuColor(c ui.Color) style.Color {
	return style.Color{R: c.R, G: c.G, B: c.B, A: c.A}
}

func mermaidLook(c *ui.Context) style.Look {
	p := colors(c)
	th := style.Default()
	th.Bg = limuColor(p.Editor)
	th.Fg = limuColor(p.Text)
	th.Muted = limuColor(p.Muted)
	th.Line = limuColor(p.Text)
	th.Surface = limuColor(p.Card)
	th.SurfaceAlt = limuColor(p.SelectedRow)
	th.Border = limuColor(p.Separator)
	th.Accent = limuColor(c.Theme().Accent)
	th.Critical = limuColor(p.Err)
	return style.Look{Theme: th}
}

func (m *mermaidRender) zoomScale() float64 {
	if m.zoom <= 0 {
		return 1
	}
	return m.zoom
}

func mermaidContentSize(sc *scene.Scene, zoom float64) (float32, float32) {
	return float32(sc.Width * zoom), float32(sc.Height * zoom)
}

func mermaidLayout(sc *scene.Scene, m *mermaidRender, viewportW, viewportH float32) (x, y, w, h float32) {
	zoom := m.zoomScale()
	w, h = mermaidContentSize(sc, zoom)
	return (viewportW-w)/2 + m.panX, (viewportH-h)/2 + m.panY, w, h
}

func clampFloat(v, lo, hi float32) float32 {
	return max(lo, min(v, hi))
}

func (m *mermaidRender) clampPan(sc *scene.Scene, viewportW, viewportH float32) {
	if sc == nil || viewportW <= 0 || viewportH <= 0 {
		return
	}
	_, _, w, h := mermaidLayout(sc, m, viewportW, viewportH)
	xLimit := float32(math.Abs(float64(viewportW-w))) / 2
	yLimit := float32(math.Abs(float64(viewportH-h))) / 2
	m.panX = clampFloat(m.panX, -xLimit, xLimit)
	m.panY = clampFloat(m.panY, -yLimit, yLimit)
}

func (m *mermaidRender) zoomAt(sc *scene.Scene, viewportW, viewportH, x, y float32, factor float64) {
	if sc == nil || viewportW <= 0 || viewportH <= 0 || factor <= 0 {
		return
	}
	oldZoom := m.zoomScale()
	oldX, oldY, _, _ := mermaidLayout(sc, m, viewportW, viewportH)
	sceneX := float64(x-oldX) / oldZoom
	sceneY := float64(y-oldY) / oldZoom
	newZoom := clampFloat(float32(oldZoom*factor), mermaidMinZoom, mermaidMaxZoom)
	m.zoom = float64(newZoom)
	newW, newH := mermaidContentSize(sc, m.zoom)
	m.panX = x - float32(sceneX*m.zoom) - (viewportW-newW)/2
	m.panY = y - float32(sceneY*m.zoom) - (viewportH-newH)/2
	m.clampPan(sc, viewportW, viewportH)
}

func (m *mermaidRender) panBy(sc *scene.Scene, viewportW, viewportH, dx, dy float32) {
	m.panX += dx
	m.panY += dy
	m.clampPan(sc, viewportW, viewportH)
}

func (m *mermaidRender) resetView() {
	m.zoom, m.panX, m.panY = 1, 0, 0
}

func mermaidWheelZoom(dy float32, precise bool) float64 {
	if !precise {
		if dy < 0 {
			return 1.25
		}
		if dy > 0 {
			return 0.8
		}
		return 1
	}
	return min(2, max(0.5, math.Exp(float64(-dy)*0.01)))
}

func mermaidItemAt(sc *scene.Scene, m *mermaidRender, viewportW, viewportH, x, y float32) *scene.Item {
	if sc == nil {
		return nil
	}
	ox, oy, _, _ := mermaidLayout(sc, m, viewportW, viewportH)
	zoom := m.zoomScale()
	pt := scene.Point{X: float64(x-ox) / zoom, Y: float64(y-oy) / zoom}
	return limumygo.ItemAt(sc, pt, limumygo.Slop/zoom)
}

func (a *App) revertMermaidPreviews() {
	for _, g := range a.groups() {
		for i := 0; i < len(g.order); i++ {
			key := g.order[i]
			wasActive := g.active == key
			if !isMarkdownTab(key) || !isMermaid(tabPath(key)) {
				continue
			}
			path := tabPath(key)
			replace := !slices.Contains(g.order[:i], path) && !slices.Contains(g.order[i+1:], path)
			if replace {
				g.order[i] = path
			} else {
				g.order = slices.Delete(g.order, i, i+1)
				i--
			}
			migrate := func(tabs []string) []string {
				if replace {
					for i, tab := range tabs {
						if tab == key {
							tabs[i] = path
						}
					}
					return tabs
				}
				return slices.DeleteFunc(tabs, func(tab string) bool { return tab == key })
			}
			g.mru = migrate(g.mru)
			g.cycle = migrate(g.cycle)
			if wasActive {
				g.active = path
				if !g.cycleActive {
					g.mru = slices.DeleteFunc(g.mru, func(tab string) bool { return tab == path })
					g.mru = append(g.mru, path)
				}
			}
			if g.preview == key {
				g.preview = ""
				if replace {
					g.preview = path
				}
			}
			delete(g.markdownPreview, path)
			if a.focusPreview == key {
				a.focusPreview = ""
			}
		}
	}
	a.saveConfigSoon()
}

func (a *App) renderMermaid(d *doc, version uint64) {
	m := &d.mermaid
	m.version = version
	m.loaded = true
	m.seq++
	seq := m.seq
	m.rendering = true
	m.scene, m.err = nil, nil
	source := d.buf.String()
	go func() {
		sc, err := limu.Layout(source, &limulayout.Options{Measurer: limumygo.DefaultFonts})
		a.post.Post(func() {
			if a.docs[d.path] != d || m.seq != seq {
				return
			}
			m.rendering = false
			m.scene, m.err = sc, err
		})
	}()
}

func (a *App) mermaidViewportInput(d *doc, sc *scene.Scene, viewportW, viewportH float32, ev ui.InputEvent) bool {
	m := &d.mermaid
	switch ev.Kind {
	case ui.InputZoom:
		m.zoomAt(sc, viewportW, viewportH, ev.X, ev.Y, float64(ev.Scale))
		return true
	case ui.InputScroll:
		a.activityScroll(d.path, false, ev)
		if ev.Mods&ui.Ctrl != 0 {
			m.zoomAt(sc, viewportW, viewportH, ev.X, ev.Y, mermaidWheelZoom(ev.DY, ev.Precise))
		} else {
			m.panBy(sc, viewportW, viewportH, -ev.DX, -ev.DY)
		}
		return true
	case ui.InputPointerDown:
		if ev.Button != 0 {
			return false
		}
		if ev.Clicks == 2 {
			m.dragging = false
			if m.zoomScale() != 1 || m.panX != 0 || m.panY != 0 {
				m.resetView()
			} else {
				m.zoomAt(sc, viewportW, viewportH, ev.X, ev.Y, 2)
			}
			return true
		}
		m.dragging, m.dragMoved = true, false
		m.pressX, m.pressY = ev.X, ev.Y
		m.pressPanX, m.pressPanY = m.panX, m.panY
		return true
	case ui.InputPointerMove:
		if !m.dragging {
			return false
		}
		dx, dy := ev.X-m.pressX, ev.Y-m.pressY
		if math.Abs(float64(dx))+math.Abs(float64(dy)) <= 3 {
			return true
		}
		m.dragMoved = true
		m.panX, m.panY = m.pressPanX+dx, m.pressPanY+dy
		m.clampPan(sc, viewportW, viewportH)
		return true
	case ui.InputPointerUp:
		if !m.dragging {
			return false
		}
		m.dragging = false
		if !m.dragMoved && !ev.Canceled {
			if item := mermaidItemAt(sc, m, viewportW, viewportH, ev.X, ev.Y); item != nil && item.Link != "" {
				a.followDocLink(d, item.Link)
			}
		}
		return true
	case ui.InputKeyDown:
		if ev.Mods&(ui.Cmd|ui.Ctrl|ui.Alt) != 0 {
			return false
		}
		cx, cy := viewportW/2, viewportH/2
		step := float32(48)
		if ev.Mods&ui.Shift != 0 {
			step = 160
		}
		switch ev.Key {
		case ui.KeyEqual:
			m.zoomAt(sc, viewportW, viewportH, cx, cy, 1.25)
		case ui.KeyMinus:
			m.zoomAt(sc, viewportW, viewportH, cx, cy, 0.8)
		case ui.Key0:
			m.resetView()
		case ui.KeyLeft:
			m.panBy(sc, viewportW, viewportH, step, 0)
		case ui.KeyRight:
			m.panBy(sc, viewportW, viewportH, -step, 0)
		case ui.KeyUp:
			m.panBy(sc, viewportW, viewportH, 0, step)
		case ui.KeyDown:
			m.panBy(sc, viewportW, viewportH, 0, -step)
		default:
			return false
		}
		return true
	}
	return false
}

func (a *App) mermaidDiagram(c *ui.Context, g *group, d *doc, sc *scene.Scene) {
	m := &d.mermaid
	host := a.activityRegion(ui.Box(c).Grow(1).FillWidth().MinHeight(0), d.path, false)
	host.Children(func() {
		viewport := ui.Box(c.Key(d.path)).Grow(1).FillWidth().Clip().Focusable().FocusRing(false).Role(ui.RoleImage).Label(locales.MsgMermaidPreview())
		if sc.Title != "" {
			viewport.Label(sc.Title)
		}
		if sc.Desc != "" {
			viewport.Description(sc.Desc)
		}
		if a.focusGroupTarget == g || (a.focusPreview == g.active && a.focus == g) {
			viewport.Focus()
			a.focusPreview = ""
		}
		bounds := viewport.Bounds()
		vw, vh := bounds.W, bounds.H
		viewport.HandleInput(func(ev ui.InputEvent) bool {
			return a.mermaidViewportInput(d, sc, vw, vh, ev)
		})
		viewport.Cursor(ui.CursorGrab)
		if x, y, over := viewport.PointerPosition(); over {
			if item := mermaidItemAt(sc, m, vw, vh, x, y); item != nil {
				if item.Link != "" {
					viewport.Cursor(ui.CursorPointer)
				}
				if item.Tooltip != "" {
					viewport.Tooltip(item.Tooltip)
				}
			}
		}
		if m.dragging {
			viewport.Cursor(ui.CursorGrabbing)
		}
		look := mermaidLook(c)
		background := colors(c).Editor
		viewport.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, background, 0)
			p.Clip(r, 0, func() {
				ox, oy, _, _ := mermaidLayout(sc, m, r.W, r.H)
				limumygo.Paint(p, sc, r.X+ox, r.Y+oy, &limumygo.Options{
					Look:  look,
					Fonts: limumygo.DefaultFonts,
					Scale: m.zoomScale(),
				})
			})
		})
	})
}

func (a *App) mermaidView(c *ui.Context, g *group, d *doc) {
	version := d.buf.Version()
	m := &d.mermaid
	if !m.loaded || m.version != version {
		a.renderMermaid(d, version)
	}
	preview := ui.Column(c).Grow(1).FillWidth().Focusable().FocusRing(false).Label(locales.MsgMermaidPreview())
	if a.focusGroupTarget == g {
		preview.Focus()
	}
	if a.focusGroupTarget == nil && preview.FocusWithin() && a.focus != g {
		a.observeFocusedGroup(g)
	}
	preview.Children(func() {
		switch {
		case m.rendering:
			ui.Row(c).Grow(1).FillWidth().Center().Gap(8).Children(func() {
				ui.Spinner(c)
				ui.Text(c, locales.MsgRenderingMermaid()).TextColor(colors(c).Muted)
			})
		case m.err != nil:
			ui.Column(c).Grow(1).FillWidth().Center().Gap(8).Padding(24).Children(func() {
				ui.Text(c, locales.MsgCouldNotRenderMermaid()).FontSize(16).Bold()
				ui.Text(c, m.err.Error()).TextColor(colors(c).Muted).MaxWidth(620).TextAlign(ui.Center)
			})
		case m.scene != nil:
			a.mermaidDiagram(c, g, d, m.scene)
		}
	})
}
