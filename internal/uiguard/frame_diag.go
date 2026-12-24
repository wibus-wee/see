package uiguard

import (
	"fmt"
	"io"
	"os"
	"slices"
	"sync"
	"time"
)

const (
	defaultFrameWindow  = 1024
	frameBudget16ms     = 16 * time.Millisecond
	frameBudget33ms     = 33 * time.Millisecond
	defaultEmitInterval = 5 * time.Second
)

// FrameStats summarizes bounded opt-in UI frame timing samples.
type FrameStats struct {
	Enabled  bool
	Count    uint64
	Over16ms uint64
	Over33ms uint64
	P50      time.Duration
	P95      time.Duration
	P99      time.Duration
	Max      time.Duration
}

// FrameDiag records frame timing histograms strictly when enabled (SEE_FRAME_DIAG=1).
// When disabled, every method is an immediate no-op with zero allocations or goroutines.
type FrameDiag struct {
	enabled      bool
	mu           sync.Mutex
	samples      []time.Duration
	next         int
	full         bool
	count        uint64
	over16ms     uint64
	over33ms     uint64
	maxDur       time.Duration
	out          io.Writer
	emitInterval time.Duration
	lastEmit     time.Time
}

// NewFrameDiag creates an opt-in frame diagnostic recorder.
func NewFrameDiag(enabled bool) *FrameDiag {
	if !enabled {
		return &FrameDiag{enabled: false}
	}
	return &FrameDiag{
		enabled:      true,
		samples:      make([]time.Duration, defaultFrameWindow),
		emitInterval: defaultEmitInterval,
	}
}

// NewFrameDiagWithWriter creates an opt-in frame diagnostic recorder emitting periodic
// summaries synchronously when enabled.
func NewFrameDiagWithWriter(enabled bool, w io.Writer, interval time.Duration) *FrameDiag {
	d := NewFrameDiag(enabled)
	if d.enabled {
		d.out = w
		if interval > 0 {
			d.emitInterval = interval
		}
	}
	return d
}

// NewFrameDiagFromEnv enables FrameDiag only when SEE_FRAME_DIAG=1, emitting periodic
// summaries to stderr synchronously with zero background goroutines.
func NewFrameDiagFromEnv() *FrameDiag {
	return NewFrameDiagWithWriter(os.Getenv("SEE_FRAME_DIAG") == "1", os.Stderr, defaultEmitInterval)
}

// Enabled reports whether diagnostic sampling is active.
func (d *FrameDiag) Enabled() bool {
	return d != nil && d.enabled
}

// BeginFrame returns the current timestamp when enabled, or zero when disabled.
func (d *FrameDiag) BeginFrame() time.Time {
	if d == nil || !d.enabled {
		return time.Time{}
	}
	return time.Now()
}

// EndFrame records the elapsed frame duration since start when enabled and emits a
// periodic summary line if configured and due.
func (d *FrameDiag) EndFrame(start time.Time) {
	if d == nil || !d.enabled || start.IsZero() {
		return
	}
	now := time.Now()
	d.Record(now.Sub(start))
	if d.out != nil {
		d.EmitSummaryIfDue(d.out, now)
	}
}

// Record stores one frame duration sample when enabled.
func (d *FrameDiag) Record(dur time.Duration) {
	if d == nil || !d.enabled || dur < 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.count++
	if dur > frameBudget16ms {
		d.over16ms++
	}
	if dur > frameBudget33ms {
		d.over33ms++
	}
	if dur > d.maxDur {
		d.maxDur = dur
	}
	if len(d.samples) > 0 {
		d.samples[d.next] = dur
		d.next++
		if d.next >= len(d.samples) {
			d.next = 0
			d.full = true
		}
	}
}

// EmitSummaryIfDue emits a one-line summary to w when at least emitInterval has elapsed
// since the prior emission (or on first due call once samples exist).
func (d *FrameDiag) EmitSummaryIfDue(w io.Writer, now time.Time) bool {
	if d == nil || !d.enabled || w == nil {
		return false
	}
	d.mu.Lock()
	if d.count == 0 {
		d.mu.Unlock()
		return false
	}
	interval := d.emitInterval
	if interval <= 0 {
		interval = defaultEmitInterval
	}
	if !d.lastEmit.IsZero() && now.Sub(d.lastEmit) < interval {
		d.mu.Unlock()
		return false
	}
	d.lastEmit = now
	win := d.copySamplesLocked()
	stats := FrameStats{
		Enabled:  true,
		Count:    d.count,
		Over16ms: d.over16ms,
		Over33ms: d.over33ms,
		Max:      d.maxDur,
	}
	d.mu.Unlock()
	populatePercentiles(&stats, win)
	_, _ = fmt.Fprintf(w, "see-frame-diag: frames=%d over16ms=%d over33ms=%d p50=%s p95=%s p99=%s max=%s\n",
		stats.Count, stats.Over16ms, stats.Over33ms, stats.P50, stats.P95, stats.P99, stats.Max)
	return true
}

// Snapshot computes quantile statistics over the buffered window of frame samples.
func (d *FrameDiag) Snapshot() FrameStats {
	if d == nil || !d.enabled {
		return FrameStats{}
	}
	d.mu.Lock()
	win := d.copySamplesLocked()
	stats := FrameStats{
		Enabled:  true,
		Count:    d.count,
		Over16ms: d.over16ms,
		Over33ms: d.over33ms,
		Max:      d.maxDur,
	}
	d.mu.Unlock()
	populatePercentiles(&stats, win)
	return stats
}

func (d *FrameDiag) copySamplesLocked() []time.Duration {
	n := d.next
	if d.full {
		n = len(d.samples)
	}
	win := make([]time.Duration, n)
	copy(win, d.samples[:n])
	return win
}

func populatePercentiles(stats *FrameStats, win []time.Duration) {
	if len(win) == 0 {
		return
	}
	slices.Sort(win)
	stats.P50 = percentile(win, 50)
	stats.P95 = percentile(win, 95)
	stats.P99 = percentile(win, 99)
}

func percentile(sorted []time.Duration, p int) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	idx := (len(sorted) - 1) * p / 100
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}
