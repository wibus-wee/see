package mdhtml

import (
	"fmt"
	"strings"

	"golang.org/x/net/html"
)

// inlineMarkdown translates inline HTML to Markdown for a nested view:
// whitespace is collapsed as HTML collapses it, text is escaped, links
// become Markdown links, formatting tags stay as the inline HTML MyGo
// reads, and images are refused (the caller renders them natively).
func inlineMarkdown(nodes []*html.Node) (string, error) {
	w := &mdWriter{}
	if err := w.writeInline(nodes, 0); err != nil {
		return "", err
	}
	return strings.TrimRight(w.b.String(), " "), nil
}

// mdWriter builds the Markdown of inline HTML. Whitespace runs, including
// the indentation and newlines between tags, collapse to one space as an
// HTML browser shows them; a run at the start or at the end is dropped.
type mdWriter struct {
	b         strings.Builder
	lastSpace bool
}

func writeInlineText(nodes []*html.Node, depth int) (string, bool, error) {
	sub := &mdWriter{}
	if err := sub.writeInline(nodes, depth); err != nil {
		return "", false, err
	}
	text := sub.b.String()
	trailing := strings.HasSuffix(text, " ")
	return strings.TrimRight(text, " "), trailing, nil
}

func (w *mdWriter) writeText(s string) {
	for _, r := range s {
		if isHTMLSpace(r) {
			if w.b.Len() > 0 && !w.lastSpace {
				w.b.WriteByte(' ')
				w.lastSpace = true
			}
			continue
		}
		w.lastSpace = false
		switch r {
		case '\\', '*', '_', '[', ']', '<', '>', '`', '~', '&', '|':
			w.b.WriteByte('\\')
		}
		w.b.WriteRune(r)
	}
}

func isHTMLSpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\r', '\f':
		return true
	}
	return false
}

func (w *mdWriter) writeInline(nodes []*html.Node, depth int) error {
	if depth > maxDepth {
		return fmt.Errorf("%w: inline nesting deeper than %d", errUnsupported, maxDepth)
	}
	for _, n := range nodes {
		switch n.Type {
		case html.CommentNode:
			continue
		case html.TextNode:
			w.writeText(n.Data)
			continue
		case html.ElementNode:
		default:
			return fmt.Errorf("%w: inline node", errUnsupported)
		}
		tag := strings.ToLower(n.Data)
		switch {
		case tag == "br":
			w.b.WriteString("<br>")
		case tag == "span":
			if err := w.writeInline(children(n), depth+1); err != nil {
				return err
			}
		case isInlineFormatting(tag):
			sub := &mdWriter{}
			if err := sub.writeInline(children(n), depth+1); err != nil {
				return err
			}
			inner := sub.b.String()
			trailing := strings.HasSuffix(inner, " ")
			w.b.WriteByte('<')
			w.b.WriteString(tag)
			w.b.WriteByte('>')
			w.b.WriteString(strings.TrimRight(inner, " "))
			w.b.WriteString("</" + tag + ">")
			if trailing {
				w.b.WriteByte(' ')
			}
			w.lastSpace = trailing
		case tag == "a":
			href, _ := attr(n, "href")
			text, trailing, err := writeInlineText(children(n), depth+1)
			if err != nil {
				return err
			}
			if strings.TrimSpace(href) == "" {
				w.b.WriteString(text)
				if trailing {
					w.b.WriteByte(' ')
				}
				w.lastSpace = trailing
				continue
			}
			dest, err := mdDest(href)
			if err != nil {
				return err
			}
			w.b.WriteByte('[')
			w.b.WriteString(text)
			w.b.WriteString("](")
			w.b.WriteString(dest)
			if title, ok := attr(n, "title"); ok && title != "" {
				w.b.WriteString(" \"")
				w.b.WriteString(strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(title))
				w.b.WriteByte('"')
			}
			w.b.WriteByte(')')
			if trailing {
				w.b.WriteByte(' ')
			}
			w.lastSpace = trailing
		default:
			return fmt.Errorf("%w: inline %s", errUnsupported, n.Data)
		}
	}
	return nil
}

// mdDest writes a link destination in the angle form, keeping the
// characters Markdown or URL parsing would change out of it.
func mdDest(dest string) (string, error) {
	if strings.ContainsAny(dest, "\n\r\x00") {
		return "", fmt.Errorf("%w: line break in destination", errUnsupported)
	}
	r := strings.NewReplacer(
		"\\", "\\\\",
		"<", "%3C",
		">", "%3E",
		" ", "%20",
		"&", "&amp;",
	)
	return "<" + r.Replace(dest) + ">", nil
}

// plainText returns the text content of nodes, for a summary label.
func plainText(nodes []*html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			b.WriteString(n.Data)
		case html.ElementNode:
			if strings.ToLower(n.Data) == "br" {
				b.WriteByte(' ')
				return
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
	}
	for _, n := range nodes {
		walk(n)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}
