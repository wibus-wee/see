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
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"golang.org/x/net/html"

	"see/internal/preview"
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
		markdown.View("!["+alt+"](<"+src+">)", o).Style(s.Width(s.Fill))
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

func (a *App) markdownView(g *group, d *doc, st *editor.State) {
	options := markdownOptions(filepath.Dir(d.path))
	var mdView *markdown.ViewElement
	options.OnLink = func(dest string) {
		if mdView != nil {
			a.openMarkdownLink(d, mdView.ScrollToAnchor, dest)
		} else {
			a.followDocLink(d, dest)
		}
	}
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
				mdView = markdown.View(d.markdownText, options)
				mdView.Style(s.Width(s.Fill), s.MaxWidth(850))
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
