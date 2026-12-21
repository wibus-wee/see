package mdhtml

import (
	"errors"
	"fmt"
	"strings"

	"golang.org/x/net/html"
)

// Limits on one HTML block, so that hostile nesting or node counts fall
// back to showing its source instead of stalling the preview.
const (
	maxNodes = 10000
	maxDepth = 64
)

var errUnsupported = errors.New("unsupported html")

func checkBlocks(nodes []*html.Node, depth int, count *int) error {
	if depth > maxDepth {
		return fmt.Errorf("%w: nesting deeper than %d", errUnsupported, maxDepth)
	}
	var run []*html.Node
	flush := func() error {
		if len(run) == 0 {
			return nil
		}
		err := checkInlineRun(run, depth, count)
		run = nil
		return err
	}
	for _, n := range nodes {
		*count = *count + 1
		if *count > maxNodes {
			return fmt.Errorf("%w: more than %d nodes", errUnsupported, maxNodes)
		}
		switch n.Type {
		case html.CommentNode:
			continue
		case html.TextNode:
			run = append(run, n)
			continue
		case html.ElementNode:
		default:
			return fmt.Errorf("%w: unexpected node type %v", errUnsupported, n.Type)
		}
		tag := strings.ToLower(n.Data)
		if isBlockTag(tag) {
			if err := flush(); err != nil {
				return err
			}
			if err := checkBlock(n, depth, count); err != nil {
				return err
			}
			continue
		}
		if tag == "br" {
			run = append(run, n)
			continue
		}
		run = append(run, n)
	}
	return flush()
}

func checkBlock(n *html.Node, depth int, count *int) error {
	switch strings.ToLower(n.Data) {
	case "div":
		return checkBlocks(children(n), depth+1, count)
	case "p":
		return checkInlineRun(children(n), depth+1, count)
	case "picture", "img":
		if _, err := imageSpecOf(n); err != nil {
			return err
		}
		return nil
	case "table":
		return checkTable(n, depth+1, count)
	case "details":
		return checkDetails(n, depth+1, count)
	case "summary":
		return fmt.Errorf("%w: summary outside details", errUnsupported)
	default:
		return fmt.Errorf("%w: block %s", errUnsupported, n.Data)
	}
}

func checkTable(n *html.Node, depth int, count *int) error {
	for _, c := range children(n) {
		if c.Type == html.TextNode {
			if strings.TrimSpace(c.Data) != "" {
				return fmt.Errorf("%w: text in table", errUnsupported)
			}
			continue
		}
		if c.Type == html.CommentNode {
			continue
		}
		if c.Type != html.ElementNode {
			return fmt.Errorf("%w: unexpected table child", errUnsupported)
		}
		switch strings.ToLower(c.Data) {
		case "tbody", "thead", "tfoot":
			if err := checkTable(c, depth+1, count); err != nil {
				return err
			}
		case "tr":
			if err := checkRow(c, depth+1, count); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%w: %s in table", errUnsupported, c.Data)
		}
	}
	return nil
}

func checkRow(tr *html.Node, depth int, count *int) error {
	for _, c := range children(tr) {
		if c.Type == html.TextNode {
			if strings.TrimSpace(c.Data) != "" {
				return fmt.Errorf("%w: text in table row", errUnsupported)
			}
			continue
		}
		if c.Type == html.CommentNode {
			continue
		}
		if c.Type != html.ElementNode || (strings.ToLower(c.Data) != "td" && strings.ToLower(c.Data) != "th") {
			return fmt.Errorf("%w: cell expected in table row", errUnsupported)
		}
		if err := checkBlocks(children(c), depth+1, count); err != nil {
			return err
		}
	}
	return nil
}

func checkDetails(n *html.Node, depth int, count *int) error {
	summary := 0
	for _, c := range children(n) {
		if c.Type == html.CommentNode {
			continue
		}
		if c.Type == html.TextNode {
			if strings.TrimSpace(c.Data) != "" {
				if err := checkBlocks([]*html.Node{c}, depth+1, count); err != nil {
					return err
				}
			}
			continue
		}
		if c.Type != html.ElementNode {
			return fmt.Errorf("%w: unexpected details child", errUnsupported)
		}
		if strings.ToLower(c.Data) == "summary" {
			summary++
			if summary > 1 {
				return fmt.Errorf("%w: more than one summary", errUnsupported)
			}
			for _, sc := range children(c) {
				if err := checkInline(sc, depth+2, count); err != nil {
					return err
				}
			}
			continue
		}
		if err := checkBlocks([]*html.Node{c}, depth+1, count); err != nil {
			return err
		}
	}
	return nil
}

// checkInlineRun validates a run of inline nodes at block level: either
// images (each perhaps a link around one image), or text and inline
// formatting, which can be translated to Markdown.
func checkInlineRun(nodes []*html.Node, depth int, count *int) error {
	if depth > maxDepth {
		return fmt.Errorf("%w: nesting deeper than %d", errUnsupported, maxDepth)
	}
	if _, ok := imageItems(nodes); ok {
		return nil
	}
	for _, n := range nodes {
		if err := checkInline(n, depth+1, count); err != nil {
			return err
		}
	}
	if _, err := inlineMarkdown(nodes); err != nil {
		return err
	}
	return nil
}

func checkInline(n *html.Node, depth int, count *int) error {
	if depth > maxDepth {
		return fmt.Errorf("%w: nesting deeper than %d", errUnsupported, maxDepth)
	}
	switch n.Type {
	case html.CommentNode:
		return nil
	case html.TextNode:
		return nil
	case html.ElementNode:
	default:
		return fmt.Errorf("%w: unexpected inline node", errUnsupported)
	}
	*count = *count + 1
	if *count > maxNodes {
		return fmt.Errorf("%w: more than %d nodes", errUnsupported, maxNodes)
	}
	tag := strings.ToLower(n.Data)
	switch {
	case tag == "br":
		return nil
	case tag == "span" || isInlineFormatting(tag):
		for _, c := range children(n) {
			if err := checkInline(c, depth+1, count); err != nil {
				return err
			}
		}
		return nil
	case tag == "a":
		for _, c := range children(n) {
			if err := checkInline(c, depth+1, count); err != nil {
				return err
			}
		}
		return nil
	case tag == "img" || tag == "picture":
		return fmt.Errorf("%w: image in text", errUnsupported)
	}
	return fmt.Errorf("%w: inline %s", errUnsupported, n.Data)
}
