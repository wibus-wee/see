package diffview

import (
	"slices"
	"sync"
)

// DefaultCombinedQueueCap limits queued background diff computations across large repos (`REQ-VIEW-030`).
const DefaultCombinedQueueCap = 64

// CombinedSection describes one collapsible file section in the Combined Uncommitted Changes view.
type CombinedSection struct {
	Path      string
	Expanded  bool
	Computed  bool
	Result    DiffResult
	EstHeight float64
}

// CombinedDiffQueue schedules section diffs with strict capacity bounds,
// always prioritizing expanded sections closest to the visible viewport (`REQ-VIEW-030`).
type CombinedDiffQueue struct {
	mu          sync.Mutex
	maxPending  int
	viewFirst   int
	viewLast    int
	sections    []CombinedSection
	inFlight    map[string]bool
	pendingKeys []string
}

// NewCombinedDiffQueue builds a viewport-prioritized diff scheduler.
func NewCombinedDiffQueue(maxPending int) *CombinedDiffQueue {
	if maxPending <= 0 {
		maxPending = DefaultCombinedQueueCap
	}
	return &CombinedDiffQueue{
		maxPending: maxPending,
		inFlight:   make(map[string]bool),
	}
}

// SetSections replaces tracked collapsible sections and re-seeds uncomputed expanded items.
func (q *CombinedDiffQueue) SetSections(sections []CombinedSection) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.sections = slices.Clone(sections)
	q.rebuildPendingLocked()
}

// SetViewport updates the visible section index window so off-screen items yield to visible ones.
func (q *CombinedDiffQueue) SetViewport(firstIdx, lastIdx int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.viewFirst, q.viewLast = firstIdx, lastIdx
	q.rebuildPendingLocked()
}

func (q *CombinedDiffQueue) rebuildPendingLocked() {
	type cand struct {
		path string
		dist int
		idx  int
	}
	var cands []cand
	for i, s := range q.sections {
		if !s.Expanded || s.Computed || q.inFlight[s.Path] {
			continue
		}
		dist := 0
		if i < q.viewFirst {
			dist = q.viewFirst - i
		} else if i > q.viewLast {
			dist = i - q.viewLast
		}
		cands = append(cands, cand{path: s.Path, dist: dist, idx: i})
	}
	slices.SortFunc(cands, func(a, b cand) int {
		if a.dist != b.dist {
			return a.dist - b.dist
		}
		return a.idx - b.idx
	})
	limit := min(len(cands), q.maxPending)
	q.pendingKeys = make([]string, limit)
	for i := 0; i < limit; i++ {
		q.pendingKeys[i] = cands[i].path
	}
}

// Next pops the highest-priority viewport-adjacent expanded section to compute.
func (q *CombinedDiffQueue) Next() (path string, ok bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pendingKeys) == 0 {
		return "", false
	}
	path = q.pendingKeys[0]
	q.pendingKeys = q.pendingKeys[1:]
	q.inFlight[path] = true
	return path, true
}

// Complete stores the computed result for path and frees its queue slot.
func (q *CombinedDiffQueue) Complete(path string, res DiffResult, realHeight float64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.inFlight, path)
	for i := range q.sections {
		if q.sections[i].Path == path {
			q.sections[i].Computed = true
			q.sections[i].Result = res
			if realHeight > 0 {
				q.sections[i].EstHeight = realHeight
			}
			break
		}
	}
	q.rebuildPendingLocked()
}

// AnchorPreservingScroll adjusts scrollY after section heights change (expand/collapse/load)
// so anchorIdx stays stationary at the exact same viewport-relative offset (`REQ-VIEW-030`).
func AnchorPreservingScroll(scrollY float64, anchorIdx int, prevHeights, nextHeights []float64) float64 {
	if anchorIdx <= 0 || len(prevHeights) == 0 || len(nextHeights) == 0 {
		return max(0, scrollY)
	}
	limit := min(anchorIdx, min(len(prevHeights), len(nextHeights)))
	var prevSum, nextSum float64
	for i := 0; i < limit; i++ {
		prevSum += prevHeights[i]
		nextSum += nextHeights[i]
	}
	return max(0, scrollY+(nextSum-prevSum))
}
