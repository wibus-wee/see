package app

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

const maxMarkdownImageBytes = 20 << 20

var markdownHTTPClient = &http.Client{Timeout: 15 * time.Second}

// markdownImageLoader loads the images of Markdown previews: files under
// the document's directory, or remote http(s) images, bounded in size.
// It keeps what it loaded so that the main view, HTML blocks rendered in
// nested views, and edits that rebuild them share one fetch and decode.
type markdownImageLoader struct {
	dir string

	mu    sync.Mutex
	loads map[string]*markdownImageLoad
}

type markdownImageLoad struct {
	done chan struct{}
	src  ui.ImageSource
	err  error
}

func newMarkdownImageLoader(dir string) *markdownImageLoader {
	return &markdownImageLoader{dir: dir, loads: map[string]*markdownImageLoad{}}
}

// Load loads the image at src. Concurrent callers for the same src wait
// for the one load; an error or a missing image is remembered, as
// markdown.Options remembers the result of LoadImage.
func (l *markdownImageLoader) Load(src string) (ui.ImageSource, error) {
	l.mu.Lock()
	if e := l.loads[src]; e != nil {
		l.mu.Unlock()
		<-e.done
		return e.src, e.err
	}
	e := &markdownImageLoad{done: make(chan struct{})}
	l.loads[src] = e
	l.mu.Unlock()
	defer close(e.done)

	e.src, e.err = loadMarkdownImage(l.dir, src)
	return e.src, e.err
}

// loadMarkdownImage reads one image: a path relative to dir, or an
// http(s) URL. SVG becomes a vector image and bitmaps a bitmap.
func loadMarkdownImage(dir, src string) (ui.ImageSource, error) {
	u, err := url.Parse(src)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		decoded, err := url.PathUnescape(src)
		if err != nil {
			return nil, err
		}
		return markdown.FileImages(dir)(decoded)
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
