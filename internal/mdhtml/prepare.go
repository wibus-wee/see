package mdhtml

import (
	"bytes"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui/markdown/parser"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// regionKind is what a placeholder stands for.
type regionKind uint8

const (
	// regionFragment is an HTML-only container: its whole source is one
	// HTML fragment, rendered as usual.
	regionFragment regionKind = iota
	// regionMarkdown is a container whose content holds Markdown blocks:
	// the opening tag's alignment wraps a nested Markdown view.
	regionMarkdown
	// regionDetails is a details/summary section whose body holds Markdown
	// blocks, perhaps across blank lines.
	regionDetails
)

// region is what a placeholder in a prepared source stands for.
type region struct {
	kind    regionKind
	html    string // regionFragment: the fragment, opening and closing tags included
	summary string // regionDetails: the summary's inner HTML
	body    *Doc   // regionMarkdown and regionDetails: the prepared body
	align   style.Alignment
	open    bool // regionDetails: the open attribute
}

// openInfo is a top-level HTML block that is only an opening container tag.
type openInfo struct {
	tag      string
	block    int
	pos      int
	start    int
	align    style.Alignment
	summary  string
	openAttr bool
}

type pair struct {
	open  openInfo
	close int // top-level block index, or -1 when the source ends first
}

// Prepare scans src for block-level HTML containers whose tags span
// Markdown blocks (a div around pictures and links with blank lines
// between them, a details around Markdown) and prepares a source where
// each is one placeholder HTML block. The placeholders render through
// Doc's callbacks. Everything else is left as it was.
func (r *Renderer) Prepare(src string) *Doc {
	return r.prepare(src, 0, "")
}

func (r *Renderer) prepare(src string, depth int, scope string) *Doc {
	doc := &Doc{r: r, src: src, regions: map[string]*region{}, scope: scope}
	if !mayWrapMarkdownBlocks(src) {
		return doc
	}
	d := parser.New(parser.Default)
	d.Set(src)
	var blocks []int
	for i := range d.Children(0) {
		blocks = append(blocks, i)
	}
	if len(blocks) == 0 {
		return doc
	}
	pos := make(map[int]int, len(blocks))
	for k, i := range blocks {
		pos[i] = k
	}
	var stack []openInfo
	var pairs []pair
	for k, bi := range blocks {
		b := d.Block(bi)
		if b.Kind != parser.HTMLBlock {
			continue
		}
		lines := d.Lines(bi)
		if op, ok := htmlOpener(lines); ok {
			op.block, op.start, op.pos = bi, b.Start, k
			stack = append(stack, op)
			continue
		}
		if tag, ok := htmlCloser(lines); ok {
			if n := len(stack); n > 0 && stack[n-1].tag == tag {
				op := stack[n-1]
				stack = stack[:n-1]
				pairs = append(pairs, pair{open: op, close: bi})
			}
		}
	}
	for _, op := range stack {
		pairs = append(pairs, pair{open: op, close: -1})
	}
	if len(pairs) == 0 {
		return doc
	}
	// Keep only the outermost pairs: a nested pair is part of its parent's
	// source and is prepared again when the parent's body is prepared.
	slices.SortFunc(pairs, func(a, b pair) int {
		if c := a.open.start - b.open.start; c != 0 {
			return c
		}
		// An outer pair closes no earlier than an inner one.
		if a.close == -1 && b.close != -1 {
			return -1
		}
		if a.close != -1 && b.close == -1 {
			return 1
		}
		return b.close - a.close
	})
	var outer []pair
	maxEnd := -1
	for _, p := range pairs {
		if p.open.pos <= maxEnd {
			continue // starts inside the previous pair: nested
		}
		outer = append(outer, p)
		maxEnd = p.endPos(pos, len(blocks))
	}
	var out []byte
	last := 0
	for _, p := range outer {
		ob := d.Block(p.open.block)
		end := len(src)
		closeStart := len(src)
		if p.close != -1 {
			cb := d.Block(p.close)
			end = cb.End
			closeStart = cb.Start
		}
		id := strconv.Itoa(len(doc.regions))
		childScope := scope + "/" + id
		doc.regions[id] = r.regionFor(src, d, blocks, pos, p, ob.End, closeStart, end, depth, childScope)
		out = append(out, src[last:p.open.start]...)
		out = ensureBlankBefore(out)
		out = append(out, placeholder(id)...)
		out = append(out, "\n\n"...)
		last = end
	}
	out = append(out, src[last:]...)
	doc.src = string(out)
	return doc
}

// endPos returns the top-level position just past the region.
func (p pair) endPos(pos map[int]int, n int) int {
	if p.close == -1 {
		return n
	}
	if k, ok := pos[p.close]; ok {
		return k + 1
	}
	return n
}

// mayWrapMarkdownBlocks quickly reports whether src could hold a div or
// details opening tag at all, so that documents without such HTML skip
// the parser scan on every edit.
func mayWrapMarkdownBlocks(src string) bool {
	for i := 0; i < len(src); i++ {
		if src[i] != '<' {
			continue
		}
		rest := src[i+1:]
		if len(rest) >= 3 && strings.EqualFold(rest[:3], "div") {
			return true
		}
		if len(rest) >= 7 && strings.EqualFold(rest[:7], "details") {
			return true
		}
	}
	return false
}

func ensureBlankBefore(out []byte) []byte {
	if len(out) == 0 {
		return out
	}
	if out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	if len(out) < 2 || out[len(out)-2] != '\n' {
		out = append(out, '\n')
	}
	return out
}

func placeholder(id string) string {
	return "<div data-see-mdhtml=\"" + id + "\"></div>"
}

func parsePlaceholder(raw string) (string, bool) {
	z := html.NewTokenizer(strings.NewReader(strings.TrimSpace(raw)))
	var id string
	opened, closed := false, false
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return id, opened && closed && z.Err() == io.EOF && id != ""
		case html.TextToken:
			if strings.TrimSpace(string(z.Text())) != "" {
				return "", false
			}
		case html.CommentToken:
		case html.StartTagToken:
			if opened {
				return "", false
			}
			tok := z.Token()
			if tok.DataAtom != atom.Div || len(tok.Attr) != 1 || tok.Attr[0].Key != "data-see-mdhtml" {
				return "", false
			}
			id = tok.Attr[0].Val
			opened = true
		case html.SelfClosingTagToken:
			return "", false
		case html.EndTagToken:
			if !opened || closed || z.Token().DataAtom != atom.Div {
				return "", false
			}
			closed = true
		default:
			return "", false
		}
	}
}

// regionFor builds the region a pair stands for and prepares its body.
func (r *Renderer) regionFor(src string, d *parser.Document, blocks []int, pos map[int]int, p pair, openEnd, closeStart, end, depth int, scope string) *region {
	if depth >= maxDepth {
		return &region{kind: regionFragment, html: src[p.open.start:end]}
	}
	if p.open.tag == "details" {
		return &region{
			kind:    regionDetails,
			summary: p.open.summary,
			open:    p.open.openAttr,
			body:    r.prepare(src[openEnd:closeStart], depth+1, scope),
		}
	}
	// div: an HTML-only content is one fragment; content holding Markdown
	// blocks wraps a Markdown view under the div's alignment.
	allHTML := true
	lo := p.open.pos
	hi := len(blocks)
	if p.close != -1 {
		if k, ok := pos[p.close]; ok {
			hi = k
		}
	}
	for k := lo + 1; k < hi; k++ {
		if d.Block(blocks[k]).Kind != parser.HTMLBlock {
			allHTML = false
			break
		}
	}
	if allHTML {
		return &region{kind: regionFragment, html: src[p.open.start:end]}
	}
	body := r.prepare(src[openEnd:closeStart], depth+1, scope)
	body.align = p.open.align
	return &region{
		kind:  regionMarkdown,
		align: p.open.align,
		body:  body,
	}
}

// htmlOpener reports whether lines is only the opening tag of a container
// supported across Markdown blocks: a lone div open tag, or a details open
// tag with an optional summary and line breaks.
func htmlOpener(lines string) (openInfo, bool) {
	z := html.NewTokenizer(strings.NewReader(lines))
	var info openInfo
	sawStart, inSummary, sawSummary := false, false, false
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			if z.Err() != io.EOF || !sawStart {
				return info, false
			}
			break
		}
		switch tt {
		case html.TextToken:
			if strings.TrimSpace(string(z.Text())) != "" {
				if !inSummary {
					return info, false
				}
			}
		case html.CommentToken:
		case html.StartTagToken, html.SelfClosingTagToken:
			tok := z.Token()
			tag := strings.ToLower(tok.Data)
			if !sawStart {
				if tag != "div" && tag != "details" {
					return info, false
				}
				if tt == html.SelfClosingTagToken {
					return info, false
				}
				info.tag = tag
				info.align = style.Start
				if a, ok := attrOf(tok, "align"); ok {
					info.align = parseAlign(a, style.Start)
				}
				if tag == "details" {
					_, info.openAttr = attrOf(tok, "open")
				}
				sawStart = true
				continue
			}
			if info.tag == "div" {
				return info, false
			}
			if inSummary {
				continue
			}
			if tag == "br" {
				continue
			}
			if tag == "summary" && !sawSummary {
				sawSummary = true
				inSummary = true
				continue
			}
			return info, false
		case html.EndTagToken:
			tok := z.Token()
			tag := strings.ToLower(tok.Data)
			if tag == "summary" && inSummary {
				inSummary = false
				continue
			}
			if inSummary {
				continue
			}
			return info, false
		default:
			return info, false
		}
	}
	if !sawStart || inSummary {
		return info, false
	}
	if info.tag == "details" && sawSummary {
		// Serialize the summary's children for rendering its label.
		nodes, err := parseFrag(lines + "</details>")
		if err != nil {
			return info, false
		}
		det := firstElement(nodes)
		if det == nil || det.Data != "details" {
			return info, false
		}
		for c := det.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && c.Data == "summary" {
				var b bytes.Buffer
				for k := c.FirstChild; k != nil; k = k.NextSibling {
					if err := html.Render(&b, k); err != nil {
						return info, false
					}
				}
				info.summary = strings.TrimSpace(b.String())
			}
		}
	}
	return info, true
}

// htmlCloser reports whether lines is a single closing tag of a container.
func htmlCloser(lines string) (string, bool) {
	z := html.NewTokenizer(strings.NewReader(lines))
	tag := ""
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			return tag, z.Err() == io.EOF && tag != ""
		}
		switch tt {
		case html.TextToken:
			if strings.TrimSpace(string(z.Text())) != "" {
				return "", false
			}
		case html.CommentToken:
		case html.EndTagToken:
			if tag != "" {
				return "", false
			}
			tok := z.Token()
			tag = strings.ToLower(tok.Data)
			if tag != "div" && tag != "details" {
				return "", false
			}
		default:
			return "", false
		}
	}
}

func attrOf(tok html.Token, key string) (string, bool) {
	for _, a := range tok.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val, true
		}
	}
	return "", false
}

func parseAlign(v string, inherited style.Alignment) style.Alignment {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "center", "middle":
		return style.Center
	case "right", "end":
		return style.End
	case "left", "start":
		return style.Start
	}
	return inherited
}

func firstElement(nodes []*html.Node) *html.Node {
	for _, n := range nodes {
		if n.Type == html.ElementNode {
			return n
		}
	}
	return nil
}
