package mdhtml

import (
	"github.com/egoist/mygo/ui"

	"see/internal/safego"
)

// imageEntry is an image of the renderer loading or loaded, and the views
// showing it, which follow it as it loads.
type imageEntry struct {
	src     ui.ImageSource
	done    bool
	started bool
	next    int
	views   map[int]func(ui.ImageSource)
}

// image returns a signal of the image at src, nil until it loaded,
// loading it the first time and sharing it with every view of it.
func (r *Renderer) image(src string) ui.Reader[ui.ImageSource] {
	if src == "" || r.LoadImage == nil {
		return ui.NewSignal[ui.ImageSource](nil)
	}
	c := ui.Current()
	r.mu.Lock()
	if r.images == nil {
		r.images = map[string]*imageEntry{}
	}
	e := r.images[src]
	if e == nil {
		e = &imageEntry{views: map[int]func(ui.ImageSource){}}
		r.images[src] = e
	}
	done, loaded := e.done, e.src
	out := ui.NewSignal[ui.ImageSource](loaded)
	start := !done && !e.started
	if start {
		e.started = true
	}
	var id int
	alive := true
	if !done {
		e.next++
		id = e.next
		e.views[id] = func(s ui.ImageSource) {
			c.Post(func() {
				if alive {
					out.Set(s)
				}
			})
		}
	}
	load := r.LoadImage
	r.mu.Unlock()
	if done {
		return out
	}
	ui.OnCleanup(func() {
		alive = false
		r.mu.Lock()
		delete(e.views, id)
		r.mu.Unlock()
	})
	if start {
		safego.Go("mdhtml/image", func() {
			v, _ := load(src)
			r.mu.Lock()
			e.src, e.done = v, true
			views := make([]func(ui.ImageSource), 0, len(e.views))
			for _, fn := range e.views {
				views = append(views, fn)
			}
			r.mu.Unlock()
			for _, fn := range views {
				fn(v)
			}
		})
	}
	return out
}
