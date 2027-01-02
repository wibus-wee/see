package app

import (
	"fmt"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"see/internal/mdhtml"
	"see/internal/preview"
)

func isMarkdown(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".md" || ext == ".markdown" || ext == ".mdown" || ext == ".mkd"
}

// markdownDocument reports whether d is a Markdown document: by its file
// name, or by the language the editor holds. A name without a Markdown
// suffix — an untitled draft, or a file the content detection or the
// language menu marked Markdown — previews the same way a .md file does.
func markdownDocument(d *doc) bool {
	if d == nil {
		return false
	}
	if isMarkdown(d.path) {
		return true
	}
	lang := documentLanguage(d)
	return lang != nil && strings.EqualFold(lang.Name, "Markdown")
}

func (a *App) openMarkdownTab(g *group) {
	if g == nil {
		return
	}
	path := tabPath(g.active)
	if !markdownDocument(a.docs[path]) {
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
	images      *markdownImageLoader
	onLink      func(string)
	options     *markdown.Options
	renderer    *mdhtml.Renderer
	view        *markdown.ViewElement
	anchorBlock func(*parser.Document, string) int
}

func markdownLinkHandler(fn func(string)) func(string) bool {
	if fn == nil {
		return nil
	}
	return func(url string) bool {
		fn(url)
		return true
	}
}

func (a *App) newMarkdownPreview(d *doc) *markdownPreview {
	docDir := filepath.Dir(d.path)
	rootDir := a.workspaceRootForPath(d.path)
	if rootDir == "" {
		rootDir = docDir
	}
	images := newMarkdownImageLoaderWithConfig(markdownImageLoaderConfig{
		docDir:      docDir,
		rootDir:     rootDir,
		allowRemote: a.workspaceTrusted(),
		httpClient:  a.markdownImageClient,
	})
	p := &markdownPreview{images: images}
	p.onLink = func(dest string) {
		if p.view != nil {
			a.openMarkdownLink(d, p.view.ScrollToAnchor, dest)
		} else {
			a.followDocLink(d, dest)
		}
	}
	p.renderer = &mdhtml.Renderer{Link: p.onLink, LoadImage: images.Load}
	p.renderer.View = func(doc *mdhtml.Doc, share bool) ui.Element {
		o := &markdown.Options{
			LoadImage:      images.Load,
			OnLink:         markdownLinkHandler(p.onLink),
			ShareSelection: share,
		}
		doc.Install(o)
		return markdown.View(doc.Source(), o).Element
	}
	p.resetOptions()
	return p
}

func (p *markdownPreview) resetOptions() {
	if p == nil || p.images == nil {
		return
	}
	p.options = &markdown.Options{LoadImage: p.images.Load, OnLink: markdownLinkHandler(p.onLink), AnchorBlock: p.anchorBlock}
}

// setAnchorBlock lets a side-by-side preview resolve its source-map anchors.
func (p *markdownPreview) setAnchorBlock(fn func(*parser.Document, string) int) {
	if p == nil {
		return
	}
	p.anchorBlock = fn
	if p.options == nil {
		p.resetOptions()
		return
	}
	p.options.AnchorBlock = fn
}

func (p *markdownPreview) syncTrust(trusted bool) int {
	if p == nil {
		return 0
	}
	released := p.images.SetAllowRemote(trusted)
	if p.renderer != nil {
		if trusted {
			p.renderer.ClearFailed()
		} else {
			p.renderer.Clear()
		}
	}
	p.resetOptions()
	return released
}

func (p *markdownPreview) clearImageCaches() int {
	if p == nil {
		return 0
	}
	released := p.images.Clear()
	if p.renderer != nil {
		p.renderer.Clear()
	}
	p.resetOptions()
	return released
}

func (p *markdownPreview) updateBaseDirs(docDir, rootDir string) int {
	if p == nil {
		return 0
	}
	released := p.images.SetDirs(docDir, rootDir)
	if p.renderer != nil {
		p.renderer.Clear()
	}
	p.resetOptions()
	return released
}

func (a *App) updateMarkdownPreviewPaths(d *doc) int {
	if d == nil {
		return 0
	}
	docDir := filepath.Dir(d.path)
	rootDir := a.workspaceRootForPath(d.path)
	if rootDir == "" {
		rootDir = docDir
	}
	released := 0
	for _, p := range d.markdownPreviews {
		released += p.updateBaseDirs(docDir, rootDir)
	}
	return released
}

func (d *doc) addMarkdownPreview(p *markdownPreview) {
	if d == nil || p == nil {
		return
	}
	d.markdownPreviews = append(d.markdownPreviews, p)
}

func (d *doc) removeMarkdownPreview(p *markdownPreview) {
	if d == nil || p == nil {
		return
	}
	for i, existing := range d.markdownPreviews {
		if existing == p {
			d.markdownPreviews = append(d.markdownPreviews[:i], d.markdownPreviews[i+1:]...)
			return
		}
	}
}

func (d *doc) releaseMarkdownImages() int {
	if d == nil {
		return 0
	}
	released := 0
	for _, p := range d.markdownPreviews {
		released += p.clearImageCaches()
	}
	return released
}

func (a *App) syncMarkdownPreviewTrust() {
	trusted := a.workspaceTrusted()
	for _, d := range a.docs {
		if d == nil {
			continue
		}
		for _, p := range d.markdownPreviews {
			p.syncTrust(trusted)
		}
	}
}

// make prepares raw, installs the HTML block callbacks and builds the
// view for it.
func (p *markdownPreview) make(raw string) *markdown.ViewElement {
	doc := p.renderer.Prepare(raw)
	doc.Install(p.options)
	p.view = markdown.View(doc.Source(), p.options)
	return p.view
}

// updateMarkdownLivePreview reparses the buffer when its version changes,
// keeping the last valid rendered frame alongside a non-blocking error banner
// when the current text is over budget or malformed (`REQ-VIEW-070`).
func (d *doc) updateMarkdownLivePreview() {
	if d == nil || d.buf == nil {
		return
	}
	if d.livePreview == nil {
		d.livePreview = &preview.LivePreviewState{}
	}
	if v := d.buf.Version(); !d.markdownCached || v != d.markdownVersion {
		d.markdownVersion, d.markdownCached = v, true
		if d.buf.Len() > maxMarkdownPreviewBytes {
			d.livePreview.Update(v, func() (any, error) {
				return nil, fmt.Errorf("%w: markdown exceeds %d bytes", preview.ErrBudgetExceeded, maxMarkdownPreviewBytes)
			})
		} else {
			raw := d.buf.String()
			d.livePreview.Update(v, func() (any, error) {
				if err := preview.CheckMarkdown([]byte(raw), preview.DefaultBudgets()); err != nil {
					return nil, err
				}
				return raw, nil
			})
		}
		if valid, ok := d.livePreview.LastValidFrame.(string); ok {
			d.markdownText = valid
		}
	}
}

func (a *App) markdownView(g *group, d *doc, st *editor.State) {
	md := a.newMarkdownPreview(d)
	d.addMarkdownPreview(md)
	ui.OnCleanup(func() {
		d.removeMarkdownPreview(md)
		md.clearImageCaches()
	})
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
			a.trustGenSignal().Get()
			d.updateMarkdownLivePreview()
			if d.livePreview.ErrorBanner != "" && d.livePreview.LastValidFrame == nil {
				a.message("Preview budget exceeded", d.livePreview.ErrorBanner, "", nil)
				return
			}
			ui.Column().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				if d.livePreview.ErrorBanner != "" {
					a.banner(colors().WarnBg, "Preview budget exceeded: "+d.livePreview.ErrorBanner, nil)
				}
				ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(32, 40, 64, 40)).Children(func() {
					md.make(d.markdownText).Style(s.Width(s.Fill), s.MaxWidth(850))
				})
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
