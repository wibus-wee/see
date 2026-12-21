package app

import (
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"see/internal/mdhtml"
	"see/internal/preview"
)

func isMarkdown(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".md" || ext == ".markdown" || ext == ".mdown" || ext == ".mkd"
}

func (a *App) openMarkdownTab(g *group) {
	if g == nil {
		return
	}
	path := tabPath(g.active)
	if !isMarkdown(path) || a.docs[path] == nil {
		return
	}
	key := markdownTab(path)
	if !g.has(key) {
		at := len(g.order)
		for i, tab := range g.order {
			if tab == g.active {
				at = i + 1
				break
			}
		}
		g.addTab(key, at)
	}
	a.activateIn(g, key)
	a.focusPreview = key
	a.recordSourceOpen(a.docs[path])
	a.showLoaded(g, a.docs[path])
}

const maxMarkdownPreviewBytes = 8 << 20

func (d *doc) bufVersionSignal() *ui.Signal[uint64] {
	if d.bufVersion == nil {
		var initial uint64
		if d.buf != nil {
			initial = d.buf.Version()
		}
		d.bufVersion = ui.NewSignal(initial)
	}
	return d.bufVersion
}

func (d *doc) notifyBufVersion(v uint64) {
	if d == nil {
		return
	}
	sig := d.bufVersionSignal()
	if sig.Peek() != v {
		sig.Set(v)
	}
}

// markdownPreview wires one document's Markdown preview: the main view
// and the nested views its HTML blocks make share one image loader and
// one link handler, so both follow the same files and appearance.
type markdownPreview struct {
	options  *markdown.Options
	renderer *mdhtml.Renderer
	view     *markdown.ViewElement
}

func (a *App) newMarkdownPreview(d *doc) *markdownPreview {
	images := newMarkdownImageLoader(filepath.Dir(d.path))
	p := &markdownPreview{}
	onLink := func(dest string) {
		if p.view != nil {
			a.openMarkdownLink(d, p.view.ScrollToAnchor, dest)
		} else {
			a.followDocLink(d, dest)
		}
	}
	p.renderer = &mdhtml.Renderer{Link: onLink, LoadImage: images.Load}
	p.renderer.View = func(doc *mdhtml.Doc, share bool) ui.Element {
		o := &markdown.Options{
			LoadImage:      images.Load,
			OnLink:         onLink,
			ShareSelection: share,
		}
		doc.Install(o)
		return markdown.View(doc.Source(), o).Element
	}
	p.options = &markdown.Options{LoadImage: images.Load, OnLink: onLink}
	return p
}

// make prepares raw, installs the HTML block callbacks and builds the
// view for it.
func (p *markdownPreview) make(raw string) *markdown.ViewElement {
	doc := p.renderer.Prepare(raw)
	doc.Install(p.options)
	p.view = markdown.View(doc.Source(), p.options)
	return p.view
}

func (a *App) markdownView(g *group, d *doc, st *editor.State) {
	md := a.newMarkdownPreview(d)
	if d.livePreview == nil {
		d.livePreview = &preview.LivePreviewState{}
	}
	scroll := ui.ScrollView().Key(d.path).Style(s.Grow(1), s.Width(s.Fill)).Focusable()
	if a.focusGroupTarget == g || (a.focusPreview == g.active && a.focus == g) {
		scroll.AutoFocus()
		a.focusPreview = ""
	}
	scroll.OnFocus(func(focused bool) {
		if focused && a.focusGroupTarget == nil {
			a.observeFocusedGroup(g)
		}
	})
	a.activityRegion(scroll, d.path, false).Children(func() {
		ui.Dynamic(func() {
			if st != nil {
				st.Version()
			}
			d.bufVersionSignal().Get()
			if d.buf != nil {
				if v := d.buf.Version(); (!d.markdownCached || v != d.markdownVersion) && d.buf.Len() <= maxMarkdownPreviewBytes {
					raw := d.buf.String()
					d.markdownVersion, d.markdownCached = v, true
					d.livePreview.Update(v, func() (any, error) {
						if err := preview.CheckMarkdown([]byte(raw), preview.DefaultBudgets()); err != nil {
							return nil, err
						}
						return raw, nil
					})
					if valid, ok := d.livePreview.LastValidFrame.(string); ok {
						d.markdownText = valid
					}
				}
			}
			if d.livePreview.ErrorBanner != "" && d.livePreview.LastValidFrame == nil {
				a.message("Preview budget exceeded", d.livePreview.ErrorBanner, "", nil)
				return
			}
			ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(32, 40, 64, 40)).Children(func() {
				md.make(d.markdownText).Style(s.Width(s.Fill), s.MaxWidth(850))
			})
		})
	})
}

func (a *App) openMarkdownLink(d *doc, scroll func(string) bool, dest string) {
	if fragment, ok := strings.CutPrefix(dest, "#"); ok && fileLinkAnchor(fragment).pos == nil {
		scroll(fragment)
		return
	}
	a.followDocLink(d, dest)
}
