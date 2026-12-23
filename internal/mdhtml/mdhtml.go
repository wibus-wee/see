// Package mdhtml renders the limited raw HTML that Markdown documents put
// in HTML blocks as native MyGo UI, in the spirit of GitHub's README
// rendering: layout containers (div, p, table, details), pictures and
// images, links, line breaks and the inline formatting tags MyGo already
// reads in Markdown.
//
// The subset is deliberately small. An HTML block outside it renders as
// its source, as it did before, so nothing is silently dropped. No HTML is
// interpreted by a web view: the tree is parsed with x/net/html and every
// element becomes a native element.
package mdhtml

import (
	"container/list"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"golang.org/x/net/html"
)

// Renderer renders the HTML blocks of one Markdown view. It outlives the
// blocks' rebuilds so that images loaded once are kept across edits.
type Renderer struct {
	// View makes a nested Markdown view of doc in the element being made,
	// with ShareSelection set to share: true when the view is made inside
	// another view's block, once no edit is expected to replace its source;
	// false for a view made later, as a details panel opened by a click.
	View func(doc *Doc, share bool) ui.Element
	// Link follows dest when a link rendered from HTML is activated.
	Link func(dest string)
	// LoadImage loads the image at src, on a goroutine of its own. It has
	// the contract of markdown.Options.LoadImage.
	LoadImage func(src string) (ui.ImageSource, error)
	// MaxConcurrentImages caps concurrent image loads across HTML blocks.
	// Zero uses defaultMaxConcurrentImages.
	MaxConcurrentImages int
	// MaxCachedImages caps the number of retained image entries in the LRU.
	// Zero uses defaultMaxCachedImages.
	MaxCachedImages int
	// MaxCachedBytes caps estimated retained image bytes in the LRU.
	// Zero uses defaultMaxCachedBytes.
	MaxCachedBytes int64
	// FailedImageTTL caps how long failed image loads stay cached before
	// retrying. Zero uses defaultFailedImageTTL.
	FailedImageTTL time.Duration

	now func() time.Time

	mu          sync.Mutex
	gen         uint64
	images      map[string]*list.Element
	lru         *list.List
	cachedBytes int64
	queue       []queuedImageLoad
	active      int
	detailsOpen map[string]bool
}

func (r *Renderer) detailsOpenState(key string, initial bool) bool {
	if r == nil || key == "" {
		return initial
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if open, ok := r.detailsOpen[key]; ok {
		return open
	}
	return initial
}

func (r *Renderer) setDetailsOpen(key string, open bool) {
	if r == nil || key == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.detailsOpen == nil {
		r.detailsOpen = map[string]bool{}
	}
	r.detailsOpen[key] = open
}

// Doc is a Markdown source prepared for one view: its HTML blocks that
// wrap Markdown blocks are rewritten to placeholders, and the HTML blocks
// are rendered through the Doc's callbacks.
type Doc struct {
	r       *Renderer
	src     string
	regions map[string]*region
	scope   string
	// align is how a Markdown container aligns what it holds, for the
	// Markdown blocks rendered natively (image paragraphs); zero is Start.
	align       style.Alignment
	detailsSeen map[string]int
}

func (d *Doc) nextDetailsKey(scope, label string) string {
	if d.detailsSeen == nil {
		d.detailsSeen = map[string]int{}
	}
	base := d.scope + "\x00" + scope + "\x00" + label
	idx := d.detailsSeen[base]
	d.detailsSeen[base] = idx + 1
	return base + "#" + strconv.Itoa(idx)
}

// Source returns the Markdown source to give the view: the document's own,
// but for regions replaced by placeholders.
func (d *Doc) Source() string { return d.src }

func (r *Renderer) snippet(src string) *Doc { return &Doc{r: r, src: src} }

// Install gives o the callbacks that render this document's HTML blocks.
func (d *Doc) Install(o *markdown.Options) {
	o.HTML = d.renderHTML
	o.Block = d.block
}

func (d *Doc) renderHTML(html string) {
	if id, ok := parsePlaceholder(html); ok {
		if reg := d.regions[id]; reg != nil {
			d.renderRegion(reg)
			return
		}
	}
	d.renderFragment(html)
}

func (d *Doc) renderRegion(reg *region) {
	switch reg.kind {
	case regionFragment:
		d.renderFragment(reg.html)
	case regionMarkdown:
		d.renderMarkdownContainer(reg)
	case regionDetails:
		d.renderDetailsRegion(reg)
	}
}

func (d *Doc) renderMarkdownContainer(reg *region) {
	col := ui.Column().Style(style.Width(style.Fill))
	if reg.align != style.Start {
		col.Style(style.Align(reg.align))
	}
	col.Children(func() {
		v := d.r.View(reg.body, true)
		v.Style(style.Width(style.Fill))
		if reg.align != style.Start {
			v.Style(style.TextAlign(reg.align))
		}
	})
}

func (d *Doc) renderRaw(html string) {
	c := ui.Current()
	th := markdown.DefaultTheme(ui.Untrack(c.Theme))
	ui.Column().Style(style.Width(style.Fill)).Children(func() {
		ui.Text(strings.TrimRight(html, "\n")).Style(
			style.Font(th.CodeFont),
			style.FontSize(th.FontSize*th.CodeSize),
			style.TextColor(th.Muted),
		).Selectable()
	})
}

// block renders Markdown blocks that HTML serves better as native
// elements: a paragraph holding images alone, aligned as its container,
// and a Markdown paragraph that is a single img tag, which readers write
// in lists and elsewhere as HTML and which the view would otherwise show
// as text.
func (d *Doc) block(doc *parser.Document, i int) bool {
	b := doc.Block(i)
	if b.Kind != parser.Paragraph {
		return false
	}
	align := d.align
	if align == 0 {
		align = style.Start
	}
	if items, ok := markdownImageItems(doc, i); ok {
		d.imageRow(items, align)
		return true
	}
	raw := strings.TrimSpace(doc.Lines(i))
	if len(raw) < 4 || !strings.EqualFold(raw[:4], "<img") {
		return false
	}
	nodes, err := parseFrag(raw)
	if err != nil {
		return false
	}
	var img *html.Node
	for _, n := range nodes {
		switch n.Type {
		case html.CommentNode:
		case html.TextNode:
			if strings.TrimSpace(n.Data) != "" {
				return false
			}
		case html.ElementNode:
			if img != nil || !strings.EqualFold(n.Data, "img") {
				return false
			}
			img = n
		default:
			return false
		}
	}
	if img == nil {
		return false
	}
	spec, err := imageSpecOf(img)
	if err != nil {
		return false
	}
	d.imageBlock(spec, align)
	return true
}

// markdownImageItems reads a paragraph whose inlines are images alone,
// the shape a Markdown image paragraph has, which the view would show as
// a column of images without alignment.
func markdownImageItems(doc *parser.Document, i int) ([]imageItem, bool) {
	in := doc.Inlines(i)
	var items []imageItem
	for k := 0; k < len(in); k = in[k].Next {
		n := &in[k]
		switch n.Kind {
		case parser.Image:
			if n.Pending || n.Dest == "" {
				return nil, false
			}
			items = append(items, imageItem{spec: imageSpec{
				src:   n.Dest,
				alt:   parser.PlainText(in[k+1 : n.Next]),
				title: n.Title,
			}})
		case parser.SoftBreak, parser.LineBreak:
		case parser.Text:
			if strings.TrimSpace(n.Text) != "" {
				return nil, false
			}
		default:
			return nil, false
		}
	}
	return items, len(items) > 0
}
