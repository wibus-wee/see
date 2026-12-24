package mdhtml

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"golang.org/x/net/html"
)

func (d *Doc) theme() *markdown.Theme {
	return markdown.DefaultTheme(ui.Untrack(ui.Current().Theme))
}

func (d *Doc) renderFragment(fragment string) {
	nodes, err := parseFrag(fragment)
	if err != nil {
		d.renderRaw(fragment)
		return
	}
	count := 0
	if err := checkBlocks(nodes, 1, &count); err != nil {
		d.renderRaw(fragment)
		return
	}
	if !hasContent(nodes) {
		return
	}
	d.renderBlocks(nodes, style.Start, true)
}

func (d *Doc) renderBlocks(nodes []*html.Node, align style.Alignment, share bool) {
	th := d.theme()
	col := ui.Column().Style(style.Width(style.Fill), style.Gap(th.FontSize*th.BlockSpacing))
	if align != style.Start {
		col.Style(style.Align(align))
	}
	col.Children(func() { d.blocksInto(nodes, align, share) })
}

func (d *Doc) blocksInto(nodes []*html.Node, align style.Alignment, share bool) {
	var run []*html.Node
	flush := func() {
		if len(run) == 0 {
			return
		}
		d.inlineRun(run, align, share)
		run = nil
	}
	for _, n := range nodes {
		switch n.Type {
		case html.CommentNode:
			continue
		case html.TextNode:
			run = append(run, n)
			continue
		case html.ElementNode:
			tag := strings.ToLower(n.Data)
			if isBlockTag(tag) || tag == "br" {
				flush()
				if tag == "br" {
					d.spacer()
				} else {
					d.blockInto(n, align, share)
				}
				continue
			}
			run = append(run, n)
		}
	}
	flush()
}

func (d *Doc) blockInto(n *html.Node, align style.Alignment, share bool) {
	switch strings.ToLower(n.Data) {
	case "div":
		d.divBlock(n, align, share)
	case "p":
		d.inlineRun(children(n), alignOf(n, align), share)
	case "picture", "img":
		spec, err := imageSpecOf(n)
		if err != nil {
			return
		}
		d.imageBlock(spec, align)
	case "table":
		d.tableBlock(n, align, share)
	case "details":
		d.detailsBlock(n, align, share)
	}
}

func (d *Doc) divBlock(n *html.Node, align style.Alignment, share bool) {
	if !hasContent(children(n)) {
		return
	}
	al := alignOf(n, align)
	th := d.theme()
	col := ui.Column().Style(style.Width(style.Fill), style.Gap(th.FontSize*th.BlockSpacing))
	if al != style.Start {
		col.Style(style.Align(al))
	}
	col.Children(func() { d.blocksInto(children(n), al, share) })
}

// inlineRun renders the inline nodes of a paragraph or a div's text:
// images alone as a row of images, line breaks as room, and the rest as
// a Markdown view of their translated source.
func (d *Doc) inlineRun(nodes []*html.Node, align style.Alignment, share bool) {
	if items, ok := imageItems(nodes); ok {
		d.imageRow(items, align)
		return
	}
	if onlyBreaks(nodes) {
		d.spacer()
		return
	}
	md, err := inlineMarkdown(nodes)
	if err != nil || strings.TrimSpace(md) == "" {
		return
	}
	d.paragraphView(md, align, share)
}

func (d *Doc) paragraphView(md string, align style.Alignment, share bool) {
	v := d.r.View(d.r.snippet(md), share)
	v.Style(style.Width(style.Fill))
	if align != style.Start {
		v.Style(style.TextAlign(align))
	}
}

func (d *Doc) spacer() {
	th := d.theme()
	ui.Box().Style(style.Width(style.Fill), style.Height(th.FontSize*th.LineHeight))
}

func (d *Doc) imageBlock(spec imageSpec, align style.Alignment) {
	col := ui.Column().Style(style.Width(style.Fill))
	if align != style.Start {
		col.Style(style.Align(align))
	}
	col.Children(func() { d.imageWidget(spec, "") })
}

func (d *Doc) imageRow(items []imageItem, align style.Alignment) {
	th := d.theme()
	row := ui.Row().Style(
		style.Width(style.Fill),
		style.Wrap(true),
		style.Gap(th.FontSize*0.4),
		style.Align(style.Center),
	)
	switch align {
	case style.Center:
		row.Style(style.Justify(style.Center))
	case style.End:
		row.Style(style.Justify(style.End))
	}
	row.Children(func() {
		for _, item := range items {
			d.imageWidget(item.spec, item.href)
		}
	})
}

// imageWidget renders one image, following the window's appearance when
// the picture has a dark source. An explicit width becomes the box's
// width, capped by the room available; an href wraps the image as a link.
func (d *Doc) imageWidget(spec imageSpec, href string) {
	ui.Dynamic(func() {
		dark := ui.Current().Theme().Dark
		src := spec.source(dark)
		box := ui.Column()
		switch spec.width.kind {
		case widthPx:
			box.Style(style.Width(spec.width.val), style.MaxWidth(style.Percent(100)))
		case widthPercent:
			box.Style(style.Width(style.Percent(spec.width.val)), style.MaxWidth(style.Percent(100)))
		}
		if href != "" {
			box.Style(style.Cursor(style.CursorPointer), style.Radius(d.theme().FontSize*0.3))
			box.Focusable().Role(ui.RoleLink).Label(imageLabel(spec))
			box.OnClick(func() {
				if d.r.Link != nil {
					d.r.Link(href)
				}
			})
		}
		box.Children(func() {
			d.imageBody(spec, src)
		})
	})
}

func imageLabel(spec imageSpec) string {
	if strings.TrimSpace(spec.alt) != "" {
		return spec.alt
	}
	return "image"
}

func (d *Doc) imageBody(spec imageSpec, src string) {
	sig := d.r.image(src)
	ui.Dynamic(func() {
		loaded := sig.Get()
		if loaded == nil {
			th := d.theme()
			label := imageLabel(spec)
			ui.Row().Style(
				style.Padding(th.FontSize*0.5, th.FontSize*0.75),
				style.Radius(th.FontSize*0.3),
				style.Background(th.CodeBackground),
			).Role(ui.RoleImage).Label(spec.alt).Children(func() {
				ui.Text(label).Style(style.TextColor(th.Muted), style.FontSize(th.FontSize*0.875))
			})
			return
		}
		shown := func() ui.ImageSource { return sig.Peek() }
		img := ui.Image(shown).Fit(ui.Contain)
		th := d.theme()
		attrs := []style.Attr{
			style.MaxWidth(style.Percent(100)),
			style.Radius(th.FontSize * 0.3),
			style.Dynamic(func() style.Attr {
				if w, h := imageSize(shown()); w > 0 && h > 0 {
					return style.Of(style.Height(style.Auto), style.AspectRatio(w/h))
				}
				return style.Of()
			}),
		}
		if spec.width.kind != widthNone {
			attrs = append(attrs, style.Width(style.Percent(100)))
		}
		img.Style(attrs...).Label(spec.alt)
		if spec.title != "" {
			img.Tooltip(spec.title)
		}
	})
}

func imageSize(src ui.ImageSource) (w, h float32) {
	switch s := src.(type) {
	case *ui.Bitmap:
		iw, ih := s.Size()
		return float32(iw), float32(ih)
	case *ui.SVG:
		return s.Size()
	}
	return 0, 0
}

func (d *Doc) tableBlock(n *html.Node, align style.Alignment, share bool) {
	rows := tableRows(n)
	if len(rows) == 0 {
		return
	}
	th := d.theme()
	ui.Column().Style(style.Width(style.Fill), style.Gap(th.FontSize*th.BlockSpacing)).Children(func() {
		for _, tr := range rows {
			cells := rowCells(tr)
			if len(cells) == 0 {
				continue
			}
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Start), style.Gap(th.FontSize*0.75)).Children(func() {
				for _, cell := range cells {
					d.tableCell(cell, align, share)
				}
			})
		}
	})
}

func (d *Doc) tableCell(cell *html.Node, align style.Alignment, share bool) {
	th := d.theme()
	cellAlign := alignOf(cell, align)
	col := ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(th.FontSize*th.ItemSpacing))
	if w, ok := attr(cell, "width"); ok {
		ww := parseWidth(w)
		switch ww.kind {
		case widthPercent:
			col.Style(style.Grow(ww.val))
		case widthPx:
			col.Style(style.Width(ww.val), style.Grow(0), style.NoShrink(true))
		}
	}
	if va, ok := attr(cell, "valign"); ok {
		switch strings.ToLower(strings.TrimSpace(va)) {
		case "middle":
			col.Style(style.AlignSelf(style.Center))
		case "bottom":
			col.Style(style.AlignSelf(style.End))
		default:
			col.Style(style.AlignSelf(style.Start))
		}
	}
	if cellAlign != style.Start {
		col.Style(style.Align(cellAlign))
	}
	col.Children(func() { d.blocksInto(children(cell), cellAlign, share) })
}

func tableRows(n *html.Node) []*html.Node {
	var rows []*html.Node
	var walk func(*html.Node)
	walk = func(p *html.Node) {
		for c := p.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != html.ElementNode {
				continue
			}
			switch strings.ToLower(c.Data) {
			case "tr":
				rows = append(rows, c)
			case "tbody", "thead", "tfoot":
				walk(c)
			}
		}
	}
	walk(n)
	return rows
}

func rowCells(tr *html.Node) []*html.Node {
	var cells []*html.Node
	for c := tr.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && (strings.EqualFold(c.Data, "td") || strings.EqualFold(c.Data, "th")) {
			cells = append(cells, c)
		}
	}
	return cells
}

func (d *Doc) renderDetailsRegion(reg *region) {
	var label string
	if reg.summary != "" {
		if nodes, err := parseFrag(reg.summary); err == nil {
			label = plainText(nodes)
		}
	}
	d.detailsCommon("region", label, reg.open, func(panel ui.Element, share bool) {
		// Built inside the outer view when open from the start; made
		// later by the click when closed, outside the outer view's making.
		v := d.r.View(reg.body, share)
		v.Style(style.Width(style.Fill))
	})
}

func (d *Doc) detailsBlock(n *html.Node, align style.Alignment, share bool) {
	var summary *html.Node
	var body []*html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch c.Type {
		case html.CommentNode:
			continue
		case html.TextNode:
			if strings.TrimSpace(c.Data) == "" {
				continue
			}
		case html.ElementNode:
			if strings.EqualFold(c.Data, "summary") && summary == nil {
				summary = c
				continue
			}
		}
		body = append(body, c)
	}
	var label string
	if summary != nil {
		label = plainText(children(summary))
	}
	open := hasAttr(n, "open")
	d.detailsCommon("block", label, open, func(panel ui.Element, panelShare bool) {
		if hasContent(body) {
			d.blocksInto(body, align, share && panelShare)
		}
	})
}

func (d *Doc) detailsCommon(kind, label string, initiallyOpen bool, body func(panel ui.Element, share bool)) {
	if label == "" {
		label = "Details"
	}
	key := d.nextDetailsKey(kind, label)
	initial := initiallyOpen
	if d.r != nil {
		initial = d.r.detailsOpenState(key, initiallyOpen)
	}
	open := ui.NewSignal(initial)
	if d.r != nil {
		ui.Watch(open.Get, func(next, _ bool) {
			d.r.setDetailsOpen(key, next)
		})
	}
	inMount := true
	defer func() { inMount = false }()
	parts := ui.CollapsibleBase(open)
	parts.Trigger.Style(
		style.Direction(style.Horizontal),
		style.Align(style.Center),
		style.Gap(4),
		style.Padding(4, 8, 4, 2),
		style.Radius(6),
		style.AlignSelf(style.Start),
		style.NoShrink(true),
		style.Hover(style.Background(style.Palette.SurfaceHover)),
	).Label(label).Children(func() {
		disclosureArrow(open)
		ui.Text(label)
	})
	parts.Panel(func(panel ui.Element) {
		th := d.theme()
		panel.Style(style.Padding(4, 0, 4, 22), style.Gap(th.FontSize*th.BlockSpacing))
		body(panel, inMount && initial)
	})
}

func disclosureArrow(open *ui.Signal[bool]) {
	ui.Dynamic(func() {
		opened := open.Get()
		ui.Box().Style(style.Width(16), style.Height(16), style.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
			cx, cy := r.X+r.W/2, r.Y+r.H/2
			path := &ui.Path{}
			if opened {
				path.MoveTo(cx-4, cy-2).LineTo(cx, cy+3).LineTo(cx+4, cy-2)
			} else {
				path.MoveTo(cx-2, cy-4).LineTo(cx+3, cy).LineTo(cx-2, cy+4)
			}
			p.StrokePath(path, 1.5, style.Palette.TextMuted)
		})
	})
}

// hasContent reports whether nodes show anything, so that an empty
// container does not leave a gap.
func hasContent(nodes []*html.Node) bool {
	for _, n := range nodes {
		switch n.Type {
		case html.CommentNode:
			continue
		case html.TextNode:
			if strings.TrimSpace(n.Data) != "" {
				return true
			}
		case html.ElementNode:
			tag := strings.ToLower(n.Data)
			switch tag {
			case "br", "img", "picture", "table", "details":
				return true
			case "div", "p":
				if hasContent(children(n)) {
					return true
				}
			default:
				return true
			}
		}
	}
	return false
}

// onlyBreaks reports whether a run holds line breaks and whitespace alone.
func onlyBreaks(nodes []*html.Node) bool {
	br := false
	for _, n := range nodes {
		switch n.Type {
		case html.CommentNode:
		case html.TextNode:
			if strings.TrimSpace(n.Data) != "" {
				return false
			}
		case html.ElementNode:
			if !strings.EqualFold(n.Data, "br") {
				return false
			}
			br = true
		default:
			return false
		}
	}
	return br
}
