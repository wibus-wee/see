package app

import (
	"math"
	"math/rand"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/internal/git"
	"see/internal/testutil/randhist"
)

// TestGraphRowSegmentsAreContinuous is a property test of the drawing
// geometry rather than the painter: every line that leaves the top of a
// row starts on a lane that was waiting above it, and every line that
// leaves the bottom lands on a lane that waits below it. A stray arc from
// an empty lane breaks this, even when the lane data itself is sound.
func TestGraphRowSegmentsAreContinuous(t *testing.T) {
	r := ui.Rect{X: 0, Y: 0, W: 240, H: logRowHeight}
	const laneLimit = 16
	laneOf := func(x float32) int {
		return int(math.Round(float64(x-graphPad) / float64(graphLane)))
	}
	topEnd := r.Y
	bottomEnd := r.Y + r.H
	mid := r.Y + r.H/2

	for seed := int64(0); seed < 120; seed++ {
		rng := rand.New(rand.NewSource(seed))
		commits := make([]git.Commit, 12)
		for i, nd := range randhist.Make(rng, len(commits)) {
			commits[i] = git.Commit{Hash: nd.Hash, Parents: nd.Parents}
		}
		git.Graph(commits, nil)
		for i := range commits {
			cm := commits[i]
			top, bottom := map[int]bool{}, map[int]bool{}
			for _, s := range graphRowSegments(r, cm, laneLimit) {
				if s.y0 != topEnd && s.y0 != mid {
					t.Fatalf("seed %d row %d: segment starts off the row edges: %+v", seed, i, s)
				}
				if s.y1 != mid && s.y1 != bottomEnd {
					t.Fatalf("seed %d row %d: segment ends off the row edges: %+v", seed, i, s)
				}
				if s.y0 == topEnd {
					top[laneOf(s.x0)] = true
				}
				if s.y1 == bottomEnd {
					bottom[laneOf(s.x1)] = true
				}
			}
			for lane, h := range cm.Before {
				if h != "" && !top[lane] {
					t.Fatalf("seed %d row %d %s: lane %d waits above but no line starts there", seed, i, cm.Hash, lane)
				}
			}
			for lane, h := range cm.After {
				if h != "" && !bottom[lane] {
					t.Fatalf("seed %d row %d %s: lane %d waits below but no line ends there", seed, i, cm.Hash, lane)
				}
			}
			for lane := range top {
				if lane >= len(cm.Before) || cm.Before[lane] == "" {
					t.Fatalf("seed %d row %d %s: line starts on empty lane %d: %q", seed, i, cm.Hash, lane, cm.Before)
				}
			}
			for lane := range bottom {
				if lane >= len(cm.After) || cm.After[lane] == "" {
					t.Fatalf("seed %d row %d %s: line ends on empty lane %d: %q", seed, i, cm.Hash, lane, cm.After)
				}
			}
		}
	}
}

// TestGraphRowSegmentsMergedTipHasNoStrayArc is the screenshot's row: the
// base commit, whose only incoming line is in lane 0. It must draw just
// that line to its dot, with nothing starting from lane 1.
func TestGraphRowSegmentsMergedTipHasNoStrayArc(t *testing.T) {
	r := ui.Rect{X: 0, Y: 0, W: 240, H: logRowHeight}
	base := git.Commit{Hash: "base", Lane: 0, Before: []string{"base"}, After: nil}
	segs := graphRowSegments(r, base, 8)
	if len(segs) != 1 {
		t.Fatalf("base row drew %d segments: %+v", len(segs), segs)
	}
	s := segs[0]
	if s.x0 != graphX(0) || s.y0 != r.Y || s.x1 != graphX(0) || s.y1 != r.Y+r.H/2 {
		t.Fatalf("base row drew %+v, want lane 0 from top to dot", s)
	}
}
