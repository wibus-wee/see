package app

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"golang.org/x/net/html"
)

const maxMarkdownImageBytes = 20 << 20

var markdownHTTPClient = &http.Client{Timeout: 15 * time.Second}

func markdownImages(dir string) func(string) (ui.ImageSource, error) {
	local := markdown.FileImages(dir)
	return func(src string) (ui.ImageSource, error) {
		u, err := url.Parse(src)
		if err != nil {
			return nil, err
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			decoded, err := url.PathUnescape(src)
			if err != nil {
				return nil, err
			}
			return local(decoded)
		}
		resp, err := markdownHTTPClient.Get(src)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("image request: %s", resp.Status)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxMarkdownImageBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxMarkdownImageBytes {
			return nil, fmt.Errorf("image exceeds %d bytes", maxMarkdownImageBytes)
		}
		if strings.EqualFold(filepath.Ext(u.Path), ".svg") || strings.HasPrefix(strings.TrimSpace(string(data)), "<svg") || strings.Contains(resp.Header.Get("Content-Type"), "image/svg+xml") {
			return ui.ParseSVG(data)
		}
		return ui.DecodeBitmap(data)
	}
}

// standaloneHTMLImage accepts a single img tag without treating arbitrary HTML as UI.
func standaloneHTMLImage(source string) (src, alt string, ok bool) {
	z := html.NewTokenizer(strings.NewReader(source))
	found := false
	for {
		switch z.Next() {
		case html.ErrorToken:
			return src, alt, found && z.Err() == io.EOF && src != ""
		case html.TextToken:
			if strings.TrimSpace(string(z.Text())) != "" {
				return "", "", false
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			tag := z.Token()
			if found || tag.Data != "img" {
				return "", "", false
			}
			found = true
			for _, attr := range tag.Attr {
				switch attr.Key {
				case "src":
					src = attr.Val
				case "alt":
					alt = attr.Val
				}
			}
		default:
			return "", "", false
		}
	}
}

func markdownOptions(dir string) *markdown.Options {
	o := &markdown.Options{LoadImage: markdownImages(dir)}
	o.Block = func(d *parser.Document, i int) bool {
		kind := d.Block(i).Kind
		if kind != parser.HTMLBlock && kind != parser.Paragraph {
			return false
		}
		src, alt, ok := standaloneHTMLImage(d.Lines(i))
		if !ok {
			return false
		}
		// Angle destinations keep parentheses and spaces from changing the syntax.
		src = strings.NewReplacer("\\", "%5C", "<", "%3C", ">", "%3E", " ", "%20", "\n", "%0A").Replace(src)
		alt = strings.NewReplacer("\\", "\\\\", "[", "\\[", "]", "\\]").Replace(alt)
		markdown.View("!["+alt+"](<"+src+">)", o).FillWidth()
		return true
	}
	return o
}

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

// openMarkdownLink answers a click on a link in d's preview. As every
// link reaches OnLink once it is set, #a-heading must be answered here
// too: the view scrolls to o.Anchor itself in the same pass OnLink
// returned from, which AnchorVersion asks again for a heading already
// there. Everything else opens as a document link's target does.
func (a *App) openMarkdownLink(d *doc, o *markdown.Options, dest string) {
	if fragment, ok := strings.CutPrefix(dest, "#"); ok && fileLinkAnchor(fragment).pos == nil {
		o.Anchor = dest
		o.AnchorVersion++
		return
	}
	a.followDocLink(d, dest)
}

func (a *App) markdownView(g *group, d *doc) {
	if d.markdownOptions == nil {
		d.markdownOptions = markdownOptions(filepath.Dir(d.path))
	}
	// OnLink is wired here, not in markdownOptions, as it needs the app
	// and the document; it runs inside the build pass, as an OnClick.
	d.markdownOptions.OnLink = func(dest string) {
		a.openMarkdownLink(d, d.markdownOptions, dest)
	}
	if v := d.buf.Version(); !d.markdownCached || v != d.markdownVersion {
		d.markdownText, d.markdownVersion, d.markdownCached = d.buf.String(), v, true
	}
	scroll := ui.ScrollView().Key(d.path).Style(s.Grow(1), s.Width(s.Fill)).Focusable()
	if a.focusGroupTarget == g || (a.focusPreview == g.active && a.focus == g) {
		// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
		scroll.Focus()
		a.focusPreview = ""
	}
	if a.focusGroupTarget == nil && scroll.FocusWithin() && a.focus != g {
		a.observeFocusedGroup(g)
	}
	a.activityRegion(scroll, d.path, false).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(32, 40, 64, 40)).Children(func() {
			markdown.View(d.markdownText, d.markdownOptions).FillWidth().MaxWidth(850)
		})
	})
}
