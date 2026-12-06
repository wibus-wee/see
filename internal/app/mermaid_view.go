package app

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/firede/limu"
	limulayout "github.com/firede/limu/layout"
	"github.com/firede/limu/limumygo"
	"github.com/firede/limu/scene"
	"github.com/firede/limu/style"

	"see/locales"
)

type mermaidRender struct {
	version   uint64
	loaded    bool
	seq       uint64
	rendering bool
	scene     *scene.Scene
	err       error
}

func isMermaid(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mmd", ".mermaid":
		return true
	}
	return false
}

func hasRenderedPreview(path string) bool {
	return isMarkdown(path) || isMermaid(path)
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
			scroll := ui.ScrollBoth(c.Key(d.path)).Grow(1).FillWidth()
			a.activityRegion(scroll, d.path, false).Children(func() {
				ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(20).Children(func() {
					w := limumygo.View(c, m.scene, &limumygo.Options{Look: mermaidLook(c), Fonts: limumygo.DefaultFonts})
					if item := w.Clicked(); item != nil && item.Link != "" {
						a.followDocLink(d, item.Link)
					}
				})
			})
		}
	})
}
