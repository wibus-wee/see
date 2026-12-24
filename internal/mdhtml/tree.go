package mdhtml

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func parseFrag(frag string) ([]*html.Node, error) {
	ctx := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	return html.ParseFragment(strings.NewReader(frag), ctx)
}

func attr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val, true
		}
	}
	return "", false
}

func hasAttr(n *html.Node, key string) bool {
	_, ok := attr(n, key)
	return ok
}

// isBlockTag reports whether tag lays its siblings out as blocks in the
// subset, rather than flowing in a line of text.
func isBlockTag(tag string) bool {
	switch tag {
	case "div", "p", "picture", "img", "table", "tbody", "thead", "tfoot", "tr", "td", "th", "details":
		return true
	}
	return false
}

func isInlineFormatting(tag string) bool {
	switch tag {
	case "strong", "b", "em", "i", "u", "ins", "s", "del", "strike", "code", "kbd", "samp", "mark", "sub", "sup", "small":
		return true
	}
	return false
}

// checkBlocks validates the nodes that make blocks, recursively: the same
// grouping the renderer does, so that an unsupported shape is refused

// imageItem is one image of a run of images, with the destination of
// the link around it, if any.
type imageItem struct {
	spec imageSpec
	href string
}

// imageItems reports whether a run holds only images and the whitespace
// between them, each an img, a picture, or a link around one: the shape
// GitHub README badges have. It validates each image as it reads it.
func imageItems(nodes []*html.Node) ([]imageItem, bool) {
	var items []imageItem
	for _, n := range nodes {
		switch n.Type {
		case html.CommentNode:
			continue
		case html.TextNode:
			if strings.TrimSpace(n.Data) != "" {
				return nil, false
			}
		case html.ElementNode:
			tag := strings.ToLower(n.Data)
			if tag == "img" || tag == "picture" {
				spec, err := imageSpecOf(n)
				if err != nil {
					return nil, false
				}
				items = append(items, imageItem{spec: spec})
				continue
			}
			if tag == "a" {
				var inner *html.Node
				ok := true
				for _, c := range children(n) {
					switch c.Type {
					case html.CommentNode:
					case html.TextNode:
						if strings.TrimSpace(c.Data) != "" {
							ok = false
						}
					case html.ElementNode:
						t := strings.ToLower(c.Data)
						if inner != nil || (t != "img" && t != "picture") {
							ok = false
						} else {
							inner = c
						}
					default:
						ok = false
					}
				}
				if ok && inner != nil {
					spec, err := imageSpecOf(inner)
					if err != nil {
						return nil, false
					}
					href, _ := attr(n, "href")
					items = append(items, imageItem{spec: spec, href: href})
					continue
				}
			}
			return nil, false
		default:
			return nil, false
		}
	}
	return items, len(items) > 0
}

// imageSpec is one image of the subset: its sources, its description and
// the width its img asks for.
type imageSpec struct {
	src, dark, light string
	alt, title       string
	width            imageWidth
}

type widthKind uint8

const (
	widthNone widthKind = iota
	widthPx
	widthPercent
)

type imageWidth struct {
	kind widthKind
	val  float32
}

func parseWidth(v string) imageWidth {
	v = strings.TrimSpace(strings.ToLower(v))
	if v == "" {
		return imageWidth{}
	}
	if s, ok := strings.CutSuffix(v, "%"); ok {
		if f, err := strconv.ParseFloat(strings.TrimSpace(s), 32); err == nil && f > 0 && f <= 100 {
			return imageWidth{kind: widthPercent, val: float32(f)}
		}
		return imageWidth{}
	}
	v = strings.TrimSuffix(v, "px")
	if f, err := strconv.ParseFloat(strings.TrimSpace(v), 32); err == nil && f > 0 {
		return imageWidth{kind: widthPx, val: float32(f)}
	}
	return imageWidth{}
}

// imageSpecOf reads an img or a picture element, refusing a picture
// without its img fallback or with children it does not know.
func imageSpecOf(n *html.Node) (imageSpec, error) {
	tag := strings.ToLower(n.Data)
	if tag == "img" {
		src, _ := attr(n, "src")
		if strings.TrimSpace(src) == "" {
			return imageSpec{}, fmt.Errorf("%w: img without src", errUnsupported)
		}
		spec := imageSpec{src: src}
		spec.alt, _ = attr(n, "alt")
		spec.title, _ = attr(n, "title")
		if w, ok := attr(n, "width"); ok {
			spec.width = parseWidth(w)
		}
		return spec, nil
	}
	if tag != "picture" {
		return imageSpec{}, fmt.Errorf("%w: not an image", errUnsupported)
	}
	var spec imageSpec
	var fallback *html.Node
	for _, c := range children(n) {
		switch c.Type {
		case html.CommentNode:
			continue
		case html.TextNode:
			if strings.TrimSpace(c.Data) != "" {
				return imageSpec{}, fmt.Errorf("%w: text in picture", errUnsupported)
			}
		case html.ElementNode:
			switch strings.ToLower(c.Data) {
			case "source":
				srcset, _ := attr(c, "srcset")
				u := firstSrcsetURL(srcset)
				if u == "" {
					continue
				}
				media, _ := attr(c, "media")
				media = strings.ToLower(media)
				if strings.Contains(media, "prefers-color-scheme") {
					if strings.Contains(media, "dark") {
						spec.dark = u
					} else if strings.Contains(media, "light") {
						spec.light = u
					}
				}
			case "img":
				if fallback != nil {
					return imageSpec{}, fmt.Errorf("%w: two img in picture", errUnsupported)
				}
				fallback = c
			default:
				return imageSpec{}, fmt.Errorf("%w: %s in picture", errUnsupported, c.Data)
			}
		default:
			return imageSpec{}, fmt.Errorf("%w: unexpected picture child", errUnsupported)
		}
	}
	if fallback == nil {
		return imageSpec{}, fmt.Errorf("%w: picture without img", errUnsupported)
	}
	img, err := imageSpecOf(fallback)
	if err != nil {
		return imageSpec{}, err
	}
	img.dark, img.light = spec.dark, spec.light
	if img.src == "" {
		img.src = img.light
	}
	if img.src == "" && img.dark == "" {
		return imageSpec{}, fmt.Errorf("%w: picture without source", errUnsupported)
	}
	return img, nil
}

func firstSrcsetURL(srcset string) string {
	for _, f := range strings.Fields(srcset) {
		if f == "" {
			continue
		}
		if i := strings.IndexByte(f, ','); i >= 0 {
			f = f[:i]
		}
		if f != "" {
			return f
		}
	}
	if i := strings.IndexByte(srcset, ','); i >= 0 {
		return strings.TrimSpace(srcset[:i])
	}
	return strings.TrimSpace(srcset)
}

// source picks the image for a light or dark window: the picture's
// matching source when it has one, else its img fallback.
func (s imageSpec) source(dark bool) string {
	if dark && s.dark != "" {
		return s.dark
	}
	if !dark && s.light != "" {
		return s.light
	}
	return s.src
}

func alignOf(n *html.Node, inherited style.Alignment) style.Alignment {
	if n == nil {
		return inherited
	}
	a, ok := attr(n, "align")
	if !ok {
		return inherited
	}
	return parseAlign(a, inherited)
}

func children(n *html.Node) []*html.Node {
	if n == nil {
		return nil
	}
	var out []*html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		out = append(out, c)
	}
	return out
}
