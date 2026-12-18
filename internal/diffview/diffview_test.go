package diffview

import (
	"fmt"
	"strings"
	"testing"
)

func TestMyersDegradationBudgetAndWhitespaceAndWordHighlightCutoffs(t *testing.T) {
	// 1. Huge scrambled diff must degrade deterministically to unique-anchor mode without hanging.
	n := 3000
	oldLines := make([]string, n)
	newLines := make([]string, n)
	for i := 0; i < n; i++ {
		if i%500 == 0 {
			shared := fmt.Sprintf("anchor_%d", i)
			oldLines[i] = shared
			newLines[i] = shared
		} else {
			oldLines[i] = fmt.Sprintf("old_%d", i)
			newLines[i] = fmt.Sprintf("new_%d", n-i)
		}
	}
	res := Compute(oldLines, newLines, Options{MaxSteps: 128, MaxEdits: 128})
	if !res.Degraded {
		t.Fatal("expected large scrambled diff to hit step budget and set Degraded=true")
	}
	if len(res.Hunks) == 0 {
		t.Fatal("expected non-empty anchor-degraded hunks")
	}

	// 2. IgnoreWhitespace suppresses whitespace-only diffs.
	ws := Compute([]string{"func  a() {"}, []string{"func a()  {"}, Options{IgnoreWhitespace: true})
	if len(ws.Hunks) != 0 {
		t.Fatalf("expected IgnoreWhitespace to yield 0 hunks, got %+v", ws.Hunks)
	}

	// 3. Word highlighting shuts off gracefully when hunk exceeds line/byte budget.
	bigBlockOld := make([]string, 20)
	bigBlockNew := make([]string, 20)
	for i := range bigBlockOld {
		bigBlockOld[i] = strings.Repeat("a", 20)
		bigBlockNew[i] = strings.Repeat("b", 20)
	}
	hRes := Compute(bigBlockOld, bigBlockNew, Options{InlineLineBudget: 4, InlineByteBudget: 128})
	if len(hRes.Hunks) != 1 || hRes.Hunks[0].WordHighlighted {
		t.Fatalf("expected WordHighlighted=false when hunk exceeds inline budget, got %+v", hRes.Hunks)
	}
}

func TestScrollKnotsAndCombinedQueueViewportAndFoldStability(t *testing.T) {
	oldLines := []string{"a", "b", "c", "d", "e"}
	newLines := []string{"a", "x1", "x2", "x3", "c", "d", "e"}
	res := Compute(oldLines, newLines, Options{})
	knots, ribbons := BuildAlignment(len(oldLines), len(newLines), res.Hunks, 20)
	if len(ribbons) != 1 {
		t.Fatalf("expected 1 ribbon, got %d", len(ribbons))
	}
	for i := 1; i < len(knots); i++ {
		if knots[i].LeftY < knots[i-1].LeftY || knots[i].RightY < knots[i-1].RightY {
			t.Fatalf("non-monotonic scroll knots: %+v", knots)
		}
	}
	if got := InterpolateRightY(knots, 40); got != 80 {
		t.Fatalf("InterpolateRightY(40) = %v, want 80", got)
	}

	// Viewport priority + bounded capacity.
	sections := make([]CombinedSection, 30)
	for i := range sections {
		sections[i] = CombinedSection{Path: fmt.Sprintf("f%02d.go", i), Expanded: true, EstHeight: 100}
	}
	q := NewCombinedDiffQueue(8)
	q.SetViewport(15, 17)
	q.SetSections(sections)

	var gotOrder []string
	for {
		p, ok := q.Next()
		if !ok {
			break
		}
		gotOrder = append(gotOrder, p)
	}
	if len(gotOrder) != 8 {
		t.Fatalf("expected capped queue len 8, got %d", len(gotOrder))
	}
	if gotOrder[0] != "f15.go" || gotOrder[1] != "f16.go" || gotOrder[2] != "f17.go" {
		t.Fatalf("expected visible viewport sections prioritized first, got %v", gotOrder)
	}

	// Anchor stability when collapsing section 2 above anchor 10.
	prevH := []float64{100, 100, 300, 100, 100, 100}
	nextH := []float64{100, 100, 30, 100, 100, 100}
	adjusted := AnchorPreservingScroll(500, 4, prevH, nextH)
	if adjusted != 230 {
		t.Fatalf("expected AnchorPreservingScroll 500 -> 230, got %v", adjusted)
	}
}
