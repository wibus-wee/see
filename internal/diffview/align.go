package diffview

// ScrollKnot pairs corresponding Y coordinates in left and right diff panes so
// synchronized scrolling interpolates smoothly without inserting fake padding lines (`REQ-VIEW-020`).
type ScrollKnot struct {
	LeftY  float64
	RightY float64
}

// Ribbon describes the trapezoidal connector across the center gutter linking
// an old hunk vertical span to its corresponding new hunk vertical span.
type Ribbon struct {
	LeftStartY  float64
	LeftEndY    float64
	RightStartY float64
	RightEndY   float64
}

// BuildAlignment constructs strictly monotonic scroll knots and center-gutter
// ribbon descriptors from hunks without introducing synthetic blank lines.
func BuildAlignment(oldLines, newLines int, hunks []Hunk, lineHeight float64) ([]ScrollKnot, []Ribbon) {
	if lineHeight <= 0 {
		lineHeight = 20
	}
	knots := []ScrollKnot{{LeftY: 0, RightY: 0}}
	var ribbons []Ribbon

	for _, h := range hunks {
		ls := float64(h.OldStart) * lineHeight
		le := float64(h.OldEnd) * lineHeight
		rs := float64(h.NewStart) * lineHeight
		re := float64(h.NewEnd) * lineHeight

		if ls > knots[len(knots)-1].LeftY || rs > knots[len(knots)-1].RightY {
			knots = append(knots, ScrollKnot{LeftY: ls, RightY: rs})
		}
		if le > knots[len(knots)-1].LeftY || re > knots[len(knots)-1].RightY {
			knots = append(knots, ScrollKnot{LeftY: le, RightY: re})
		}
		ribbons = append(ribbons, Ribbon{
			LeftStartY:  ls,
			LeftEndY:    le,
			RightStartY: rs,
			RightEndY:   re,
		})
	}

	endLeft := float64(oldLines) * lineHeight
	endRight := float64(newLines) * lineHeight
	if endLeft > knots[len(knots)-1].LeftY || endRight > knots[len(knots)-1].RightY {
		knots = append(knots, ScrollKnot{LeftY: endLeft, RightY: endRight})
	}
	return knots, ribbons
}

// InterpolateRightY maps leftY to the piecewise-linear aligned rightY coordinate.
func InterpolateRightY(knots []ScrollKnot, leftY float64) float64 {
	if len(knots) == 0 {
		return leftY
	}
	if leftY <= knots[0].LeftY {
		return knots[0].RightY
	}
	for i := 1; i < len(knots); i++ {
		prev, cur := knots[i-1], knots[i]
		if leftY <= cur.LeftY {
			spanL := cur.LeftY - prev.LeftY
			if spanL <= 0 {
				return cur.RightY
			}
			t := (leftY - prev.LeftY) / spanL
			return prev.RightY + t*(cur.RightY-prev.RightY)
		}
	}
	last := knots[len(knots)-1]
	return last.RightY + (leftY - last.LeftY)
}
