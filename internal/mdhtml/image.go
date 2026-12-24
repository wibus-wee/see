package mdhtml

import (
	"container/list"
	"time"

	"github.com/egoist/mygo/ui"

	"see/internal/safego"
)

const (
	defaultMaxConcurrentImages = 4
	defaultMaxCachedImages     = 64
	defaultMaxCachedBytes      = 64 << 20 // 64 MiB
	defaultFailedImageTTL      = 5 * time.Second
)

// imageEntry is an image of the renderer loading or loaded, and the views
// showing it, which follow it as it loads.
type imageEntry struct {
	key       string
	src       ui.ImageSource
	bytes     int64
	done      bool
	started   bool
	expiresAt time.Time
	gen       uint64
	next      int
	views     map[int]func(ui.ImageSource)
}

type queuedImageLoad struct {
	src   string
	entry *imageEntry
	gen   uint64
	load  func(string) (ui.ImageSource, error)
}

func (r *Renderer) maxConcurrentImages() int {
	if r.MaxConcurrentImages > 0 {
		return r.MaxConcurrentImages
	}
	return defaultMaxConcurrentImages
}

func (r *Renderer) maxCachedImages() int {
	if r.MaxCachedImages > 0 {
		return r.MaxCachedImages
	}
	return defaultMaxCachedImages
}

func (r *Renderer) maxCachedBytes() int64 {
	if r.MaxCachedBytes > 0 {
		return r.MaxCachedBytes
	}
	return defaultMaxCachedBytes
}

func (r *Renderer) failedImageTTL() time.Duration {
	if r.FailedImageTTL > 0 {
		return r.FailedImageTTL
	}
	return defaultFailedImageTTL
}

func (r *Renderer) nowTime() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

func estimateImageSourceBytes(src ui.ImageSource) int64 {
	switch s := src.(type) {
	case *ui.Bitmap:
		w, h := s.Size()
		if w > 0 && h > 0 {
			return int64(w) * int64(h) * 4
		}
		return 1024
	case *ui.SVG:
		return 4096
	default:
		return 256
	}
}

// Clear drops all cached image entries and queued loads so future renders
// reload from LoadImage and retained image references can be reclaimed.
func (r *Renderer) Clear() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gen++
	r.images = nil
	r.lru = nil
	r.cachedBytes = 0
	r.queue = nil
}

// ClearFailed removes cached nil/failed image entries (such as remote images
// blocked while a workspace was untrusted) while keeping loaded entries intact.
func (r *Renderer) ClearFailed() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lru == nil {
		return
	}
	for elem := r.lru.Back(); elem != nil; {
		prev := elem.Prev()
		e := elem.Value.(*imageEntry)
		if e.done && e.src == nil {
			r.lru.Remove(elem)
			delete(r.images, e.key)
			r.cachedBytes -= e.bytes
		}
		elem = prev
	}
	if r.cachedBytes < 0 {
		r.cachedBytes = 0
	}
}

// image returns a signal of the image at src, nil until it loaded,
// loading it the first time through a bounded worker pool and sharing it
// with every view of it.
func (r *Renderer) image(src string) ui.Reader[ui.ImageSource] {
	if src == "" || r.LoadImage == nil {
		return ui.NewSignal[ui.ImageSource](nil)
	}
	c := ui.Current()
	r.mu.Lock()
	if r.images == nil {
		r.images = map[string]*list.Element{}
		r.lru = list.New()
	}
	var e *imageEntry
	if elem := r.images[src]; elem != nil {
		cand := elem.Value.(*imageEntry)
		if cand.done && cand.src == nil && !cand.expiresAt.IsZero() && !r.nowTime().Before(cand.expiresAt) {
			r.lru.Remove(elem)
			delete(r.images, src)
			r.cachedBytes -= cand.bytes
			if r.cachedBytes < 0 {
				r.cachedBytes = 0
			}
		} else {
			r.lru.MoveToFront(elem)
			e = cand
		}
	}
	if e == nil {
		e = &imageEntry{
			key:   src,
			gen:   r.gen,
			views: map[int]func(ui.ImageSource){},
		}
		elem := r.lru.PushFront(e)
		r.images[src] = elem
	}
	done, loaded := e.done, e.src
	out := ui.NewSignal[ui.ImageSource](loaded)
	var id int
	alive := true
	if !done {
		e.next++
		id = e.next
		if e.views == nil {
			e.views = map[int]func(ui.ImageSource){}
		}
		e.views[id] = func(s ui.ImageSource) {
			c.Post(func() {
				if alive {
					out.Set(s)
				}
			})
		}
	}
	spawnWorker := false
	if !done && !e.started {
		e.started = true
		r.queue = append(r.queue, queuedImageLoad{
			src:   src,
			entry: e,
			gen:   e.gen,
			load:  r.LoadImage,
		})
		if r.active < r.maxConcurrentImages() {
			r.active++
			spawnWorker = true
		}
	}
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
	if spawnWorker {
		safego.Go("mdhtml/image", r.runImageWorker)
	}
	return out
}

func (r *Renderer) runImageWorker() {
	for {
		r.mu.Lock()
		if len(r.queue) == 0 {
			r.active--
			r.mu.Unlock()
			return
		}
		job := r.queue[0]
		r.queue[0] = queuedImageLoad{}
		r.queue = r.queue[1:]
		if len(r.queue) == 0 {
			r.queue = nil
		}
		stale := job.gen != r.gen || job.load == nil
		r.mu.Unlock()
		if stale {
			continue
		}

		v, err := job.load(job.src)
		sz := estimateImageSourceBytes(v)
		var expiresAt time.Time
		if err != nil || v == nil {
			expiresAt = r.nowTime().Add(r.failedImageTTL())
		}

		r.mu.Lock()
		e := job.entry
		e.src = v
		e.expiresAt = expiresAt
		e.done = true
		if job.gen == r.gen && r.images != nil {
			if elem := r.images[job.src]; elem != nil && elem.Value == e {
				e.bytes = sz
				r.cachedBytes += sz
				r.evictLocked()
			}
		}
		views := make([]func(ui.ImageSource), 0, len(e.views))
		for _, fn := range e.views {
			views = append(views, fn)
		}
		e.views = nil
		r.mu.Unlock()

		for _, fn := range views {
			fn(v)
		}
	}
}

func (r *Renderer) evictLocked() {
	maxEntries := r.maxCachedImages()
	maxBytes := r.maxCachedBytes()
	for r.lru != nil && (r.lru.Len() > maxEntries || r.cachedBytes > maxBytes) {
		var victim *list.Element
		for elem := r.lru.Back(); elem != nil; elem = elem.Prev() {
			e := elem.Value.(*imageEntry)
			if e.done {
				victim = elem
				break
			}
		}
		if victim == nil {
			break
		}
		e := victim.Value.(*imageEntry)
		r.lru.Remove(victim)
		delete(r.images, e.key)
		r.cachedBytes -= e.bytes
		if r.cachedBytes < 0 {
			r.cachedBytes = 0
		}
	}
}
