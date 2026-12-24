package app

import (
	"sync"

	"see/internal/platform"
)

// poster routes work to the UI thread through a Scheduler that may be
// swapped after the app starts: main binds it to a window once the window
// exists, and tests redirect it to watch posts. Callbacks posted before a
// scheduler is bound are buffered and flushed onto the scheduler once set,
// so UI callbacks never execute directly on background goroutines.
type poster struct {
	mu      sync.Mutex
	s       platform.Scheduler
	pending []func()
}

func newPoster(s platform.Scheduler) *poster {
	p := &poster{}
	p.set(s)
	return p
}

// Post hands fn to the current scheduler, or buffers it until one is bound.
func (p *poster) Post(fn func()) {
	if p == nil || fn == nil {
		return
	}
	p.mu.Lock()
	s := p.s
	if s == nil {
		p.pending = append(p.pending, fn)
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	s.Post(fn)
}

func (p *poster) set(s platform.Scheduler) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.s = s
	var pending []func()
	if s != nil && len(p.pending) > 0 {
		pending = p.pending
		p.pending = nil
	}
	p.mu.Unlock()
	for _, fn := range pending {
		s.Post(fn)
	}
}

// load returns the current scheduler, or nil when none was ever set.
func (p *poster) load() platform.Scheduler {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	s := p.s
	p.mu.Unlock()
	return s
}
