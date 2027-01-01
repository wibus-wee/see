package app

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/largedoc"
	"see/internal/search"
)

const (
	// InFileMaxWindowMatches caps resident in-memory matches for a single file.
	InFileMaxWindowMatches = 10_000
	// InFileInitialBudget bounds the initial synchronous slice after typing.
	InFileInitialBudget = 4 * time.Millisecond
	// InFileContinuationBudget bounds background/tick refill slices.
	InFileContinuationBudget = 8 * time.Millisecond
	// inFileCheckpointMatchStride records a sparse refill checkpoint every N matches.
	inFileCheckpointMatchStride = 2_000
)

// LineSource reads individual lines without linearizing the full document string.
type LineSource interface {
	LineCount() int
	Line(i int) string
	Version() uint64
}

// SnapshotLineSource adapts editor.Snapshot for bounded line-by-line search.
type SnapshotLineSource struct {
	Snap editor.Snapshot
}

func (s SnapshotLineSource) LineCount() int    { return s.Snap.LineCount() }
func (s SnapshotLineSource) Line(i int) string { return s.Snap.Line(i) }
func (s SnapshotLineSource) Version() uint64   { return s.Snap.Version() }

const largeDocLineBatch = 1024

type largeDocLineCache struct {
	mu    sync.Mutex
	start int
	lines []string
}

// LargeDocLineSource adapts *largedoc.Document for bounded viewport-line search.
type LargeDocLineSource struct {
	Doc   *largedoc.Document
	Ver   uint64
	ctx   context.Context
	cache *largeDocLineCache
}

// NewLargeDocLineSource creates a LargeDocLineSource with a bounded sequential
// read-ahead cache so scanning millions of lines avoids per-line disk reads.
func NewLargeDocLineSource(doc *largedoc.Document, ver uint64) LargeDocLineSource {
	return NewLargeDocLineSourceWithContext(context.Background(), doc, ver)
}

// NewLargeDocLineSourceWithContext creates a LargeDocLineSource whose Viewport
// reads honor ctx cancellation.
func NewLargeDocLineSourceWithContext(ctx context.Context, doc *largedoc.Document, ver uint64) LargeDocLineSource {
	if ctx == nil {
		ctx = context.Background()
	}
	return LargeDocLineSource{
		Doc:   doc,
		Ver:   ver,
		ctx:   ctx,
		cache: &largeDocLineCache{start: -1},
	}
}

func (s LargeDocLineSource) withContext(ctx context.Context) LineSource {
	if ctx == nil {
		ctx = context.Background()
	}
	s.ctx = ctx
	return s
}

func (s LargeDocLineSource) LineCount() int  { return int(s.Doc.LineCount()) }
func (s LargeDocLineSource) Version() uint64 { return s.Ver }
func (s LargeDocLineSource) Line(i int) string {
	if i < 0 || s.Doc == nil {
		return ""
	}
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return ""
	}
	if s.cache != nil {
		s.cache.mu.Lock()
		if s.cache.start >= 0 && i >= s.cache.start && i < s.cache.start+len(s.cache.lines) {
			line := s.cache.lines[i-s.cache.start]
			s.cache.mu.Unlock()
			return line
		}
		s.cache.mu.Unlock()
		lines, err := s.Doc.Viewport(ctx, int64(i), largeDocLineBatch)
		if err != nil || len(lines) == 0 {
			return ""
		}
		s.cache.mu.Lock()
		s.cache.start = i
		s.cache.lines = lines
		s.cache.mu.Unlock()
		return lines[0]
	}
	lines, err := s.Doc.Viewport(ctx, int64(i), 1)
	if err != nil || len(lines) == 0 {
		return ""
	}
	return lines[0]
}

// RefillCheckpoint anchors a global match index at its starting line so jumping
// anywhere in a multi-million match file only scans within a bounded slice.
type RefillCheckpoint struct {
	Line             int
	GlobalStartIndex int
}

// InFileMatch locates a single match within the current bounded match window.
type InFileMatch struct {
	GlobalIndex int
	Match       search.Match
}

type contextLineSource interface {
	withContext(ctx context.Context) LineSource
}

// InFileFinder performs time-sliced, memory-bounded in-file searches with
// sparse refill checkpoints for navigation across millions of matches.
type InFileFinder struct {
	mu          sync.Mutex
	ctx         context.Context
	cancel      context.CancelFunc
	src         LineSource
	version     uint64
	opts        search.Options
	matcher     *search.Matcher
	seq         atomic.Uint64
	nextLine    int
	totalLines  int
	totalFound  int
	windowStart int
	matches     []InFileMatch
	checkpoints []RefillCheckpoint
	cursor      int // global match index currently selected, -1 if none
	done        bool
	cappedHit   bool
	now         func() time.Time // nil uses time.Now; tests inject a clock
}

func (f *InFileFinder) timeNow() time.Time {
	if f.now != nil {
		return f.now()
	}
	return time.Now()
}

// NewInFileFinder starts a bounded search session against src.
func NewInFileFinder(src LineSource, opts search.Options) (*InFileFinder, error) {
	return NewInFileFinderWithContext(context.Background(), src, opts)
}

// NewInFileFinderWithContext starts a bounded search session against src bound
// to a cancellable context derived from parentCtx.
func NewInFileFinderWithContext(parentCtx context.Context, src LineSource, opts search.Options) (*InFileFinder, error) {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(parentCtx)
	if src == nil {
		cancel()
		return &InFileFinder{ctx: ctx, cancel: cancel, done: true, cursor: -1}, nil
	}
	var m *search.Matcher
	var err error
	if opts.Query != "" {
		m, err = search.CompileMatcher(opts)
		if err != nil {
			cancel()
			return nil, err
		}
	}
	if cs, ok := src.(contextLineSource); ok {
		src = cs.withContext(ctx)
	}
	f := &InFileFinder{
		ctx:        ctx,
		cancel:     cancel,
		src:        src,
		version:    src.Version(),
		opts:       opts,
		matcher:    m,
		totalLines: src.LineCount(),
		cursor:     -1,
		done:       opts.Query == "" || ctx.Err() != nil,
	}
	return f, nil
}

// Cancel aborts ongoing incremental work cleanly, cancels any in-flight line
// source context, and waits for any active Step/JumpTo call to finish.
func (f *InFileFinder) Cancel() {
	if f == nil {
		return
	}
	f.seq.Add(1)
	if f.cancel != nil {
		f.cancel()
	}
	f.mu.Lock()
	f.done = true
	f.mu.Unlock()
}

// IsStale reports whether the backing source changed since search start.
func (f *InFileFinder) IsStale() bool {
	return f.src != nil && f.src.Version() != f.version
}

// Window returns the currently buffered bounded match window.
func (f *InFileFinder) Window() []InFileMatch {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]InFileMatch(nil), f.matches...)
}

// WindowStart returns the global index of Window()[0].
func (f *InFileFinder) WindowStart() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.windowStart
}

// TotalFound returns the total matches discovered so far.
func (f *InFileFinder) TotalFound() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.totalFound
}

// Checkpoints returns sparse refill checkpoints collected during scanning.
func (f *InFileFinder) Checkpoints() []RefillCheckpoint {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]RefillCheckpoint(nil), f.checkpoints...)
}

// Done reports whether scanning reached the end of the source.
func (f *InFileFinder) Done() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.done
}

// Current returns the currently selected match in window, if available.
func (f *InFileFinder) Current() (InFileMatch, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	idx := f.cursor - f.windowStart
	if idx < 0 || idx >= len(f.matches) {
		return InFileMatch{}, false
	}
	return f.matches[idx], true
}

// Step advances scanning for at most budget (or single line minimum when budget > 0),
// keeping len(Window()) <= InFileMaxWindowMatches.
func (f *InFileFinder) Step(budget time.Duration) (added int, finished bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stepLocked(budget)
}

func (f *InFileFinder) canceled() bool {
	return f.ctx != nil && f.ctx.Err() != nil
}

func (f *InFileFinder) stepLocked(budget time.Duration) (added int, finished bool) {
	if f.done || f.matcher == nil || f.IsStale() || f.canceled() {
		f.done = true
		return 0, true
	}
	if budget <= 0 {
		budget = InFileContinuationBudget
	}
	seq := f.seq.Load()
	deadline := f.timeNow().Add(budget)
	for f.nextLine < f.totalLines {
		if f.seq.Load() != seq || f.IsStale() || f.canceled() {
			f.done = true
			return added, true
		}
		line := f.src.Line(f.nextLine)
		found, capped := f.matcher.SearchLine(f.nextLine, line, -1)
		if capped {
			f.cappedHit = true
		}
		for _, m := range found {
			if f.totalFound%inFileCheckpointMatchStride == 0 {
				if len(f.checkpoints) == 0 || f.checkpoints[len(f.checkpoints)-1].Line != f.nextLine {
					f.checkpoints = append(f.checkpoints, RefillCheckpoint{
						Line:             f.nextLine,
						GlobalStartIndex: f.totalFound,
					})
				}
			}
			item := InFileMatch{GlobalIndex: f.totalFound, Match: m}
			f.totalFound++
			added++
			if len(f.matches) < InFileMaxWindowMatches {
				f.matches = append(f.matches, item)
				if f.cursor < 0 {
					f.cursor = item.GlobalIndex
				}
			}
		}
		f.nextLine++
		if f.timeNow().After(deadline) {
			break
		}
	}
	if f.nextLine >= f.totalLines {
		f.done = true
	}
	return added, f.done
}

// ScanToCompletion finishes scanning (used by tests or synchronous jumps).
func (f *InFileFinder) ScanToCompletion(maxDuration time.Duration) {
	deadline := f.timeNow().Add(maxDuration)
	for !f.Done() && f.timeNow().Before(deadline) {
		f.Step(InFileContinuationBudget)
	}
}

// JumpTo positions the bounded match window so globalIdx is loaded inside
// Window() using sparse checkpoints, refilling at most InFileMaxWindowMatches
// entries without scanning from line 0.
func (f *InFileFinder) JumpTo(globalIdx int) (InFileMatch, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.jumpToLocked(globalIdx)
}

func (f *InFileFinder) jumpToLocked(globalIdx int) (InFileMatch, bool) {
	if f.matcher == nil || f.src == nil || f.IsStale() || f.canceled() {
		return InFileMatch{}, false
	}
	for !f.done && globalIdx >= f.totalFound {
		f.stepLocked(InFileContinuationBudget)
	}
	if globalIdx < 0 || globalIdx >= f.totalFound || f.canceled() {
		return InFileMatch{}, false
	}
	if globalIdx >= f.windowStart && globalIdx < f.windowStart+len(f.matches) {
		f.cursor = globalIdx
		return f.matches[globalIdx-f.windowStart], true
	}
	cp := RefillCheckpoint{Line: 0, GlobalStartIndex: 0}
	for _, c := range f.checkpoints {
		if c.GlobalStartIndex <= globalIdx {
			cp = c
		} else {
			break
		}
	}
	winStart := max(cp.GlobalStartIndex, globalIdx-InFileMaxWindowMatches/2)
	var win []InFileMatch
	gIdx := cp.GlobalStartIndex
	for lineIdx := cp.Line; lineIdx < f.totalLines && len(win) < InFileMaxWindowMatches; lineIdx++ {
		if f.canceled() {
			return InFileMatch{}, false
		}
		found, _ := f.matcher.SearchLine(lineIdx, f.src.Line(lineIdx), -1)
		for _, m := range found {
			if gIdx >= winStart {
				win = append(win, InFileMatch{GlobalIndex: gIdx, Match: m})
				if len(win) >= InFileMaxWindowMatches {
					break
				}
			}
			gIdx++
		}
	}
	if len(win) == 0 || globalIdx < win[0].GlobalIndex || globalIdx >= win[0].GlobalIndex+len(win) {
		return InFileMatch{}, false
	}
	f.matches = win
	f.windowStart = win[0].GlobalIndex
	f.cursor = globalIdx
	return f.matches[globalIdx-f.windowStart], true
}

// Next moves to the next match globally (wrapping around once finished).
func (f *InFileFinder) Next() (InFileMatch, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.totalFound == 0 {
		f.stepLocked(InFileInitialBudget)
	}
	if f.totalFound == 0 {
		return InFileMatch{}, false
	}
	target := f.cursor + 1
	if target >= f.totalFound {
		if !f.done {
			f.stepLocked(InFileContinuationBudget)
		}
		if target >= f.totalFound {
			target = 0
		}
	}
	return f.jumpToLocked(target)
}

// Prev moves to the previous match globally.
func (f *InFileFinder) Prev() (InFileMatch, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.totalFound == 0 {
		return InFileMatch{}, false
	}
	target := f.cursor - 1
	if target < 0 {
		if !f.done {
			deadline := f.timeNow().Add(500 * time.Millisecond)
			for !f.done && f.timeNow().Before(deadline) {
				f.stepLocked(InFileContinuationBudget)
			}
		}
		target = f.totalFound - 1
	}
	return f.jumpToLocked(target)
}
