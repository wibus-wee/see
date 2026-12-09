package app

import (
	"math"
	"path/filepath"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	jumpBarSeparator = 13 // 9 DIP chevron and two 2 DIP gaps
	jumpBarCapsule   = 26.0
	jumpBarHitSize   = 22.0
)

type jumpBarSlot struct {
	start, end int
	width      float32
	overflow   bool
}

type jumpBarMeasure struct {
	natural, minimum, chrome float32
}

func jumpBarTextWidth(text string, italic bool) float32 {
	c := ui.Current()
	// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
	w, _ := c.MeasureText(0, ui.Span{Text: text, Style: style.Of(style.FontSize(12), style.Italic(italic))})
	return float32(math.Ceil(float64(w)))
}

func jumpBarSegmentMeasure(s jumpSegment, modified, preview bool) jumpBarMeasure {
	width := func(label string) float32 { return jumpBarTextWidth(label, s.id.kind == jumpFile && preview) }
	natural := width(s.name)
	chrome := float32(6) // horizontal button padding
	if s.hasIcon() {
		chrome += 17
	}
	if s.id.kind == jumpFile && modified {
		chrome += 13
	}
	var minimum float32
	if s.id.kind == jumpFile || s.id.kind == jumpCurrent {
		minimum = min(natural, 56)
		if s.id.kind == jumpFile {
			ext := filepath.Ext(s.name)
			minimum = min(natural, max(minimum, width("…"+ext)))
		}
	} else {
		runes := []rune(s.name)
		minimum = min(natural, width(string(runes[:min(2, len(runes))])+"…"))
	}
	return jumpBarMeasure{max(jumpBarHitSize, natural+chrome), max(jumpBarHitSize, minimum+chrome), chrome}
}

func jumpBarInlineLayout(width float32, segments []jumpSegment, modified, preview bool) []jumpBarSlot {
	if len(segments) == 0 || width < jumpBarHitSize {
		return nil
	}
	measures := make([]jumpBarMeasure, len(segments))
	hidden := make([]bool, len(segments))
	first, nearest := 0, -1
	for i, s := range segments {
		measures[i] = jumpBarSegmentMeasure(s, modified, preview)
		if s.id.kind == jumpDir {
			nearest = i
		}
	}
	build := func() ([]jumpBarSlot, float32) {
		var slots []jumpBarSlot
		var used float32
		for i := first; i < len(segments); {
			slot := jumpBarSlot{start: i, end: i + 1, width: measures[i].minimum, overflow: hidden[i]}
			if slot.overflow {
				slot.width = jumpBarCapsule
				for slot.end < len(segments) && hidden[slot.end] {
					slot.end++
				}
			}
			if len(slots) != 0 {
				used += jumpBarSeparator
			}
			used += slot.width
			i = slot.end
			slots = append(slots, slot)
		}
		return slots, used
	}
	var natural float32
	for i, measure := range measures {
		natural += measure.natural
		if i > 0 {
			natural += jumpBarSeparator
		}
	}
	if natural > width && segments[0].optionalRoot {
		first++
	}
	slots, used := build()
	for i, s := range segments {
		if used <= width {
			break
		}
		if s.id.kind == jumpAncestor || s.id.kind == jumpDir && i != nearest {
			hidden[i] = true
			slots, used = build()
		}
	}
	if used > width && nearest >= 0 {
		hidden[nearest] = true
		slots, used = build()
	}
	if used > width {
		for i, s := range segments {
			if s.id.kind == jumpFile || s.id.kind == jumpCurrent {
				floor := max(jumpBarHitSize, measures[i].chrome)
				measures[i].minimum -= min(used-width, measures[i].minimum-floor)
				slots, used = build()
			}
			if used <= width {
				break
			}
		}
	}
	if used > width {
		return []jumpBarSlot{{start: first, end: len(segments), width: min(width, jumpBarCapsule), overflow: true}}
	}

	// Give the destinations first claim on extra label width, then use a
	// shared label cap so short ancestors fit before long ancestors grow.
	spare := width - used
	for _, destination := range []bool{true, false} {
		eligible := func(s jumpBarSlot) bool {
			kind := segments[s.start].id.kind
			return !s.overflow && (kind == jumpFile || kind == jumpCurrent) == destination
		}
		extra := func(s jumpBarSlot, cap float32) float32 {
			m := measures[s.start]
			return max(0, min(m.natural, cap+m.chrome)-s.width)
		}
		lo, hi := float32(0), width
		for i := 0; i < 16; i++ {
			mid := (lo + hi) / 2
			var needed float32
			for _, s := range slots {
				if eligible(s) {
					needed += extra(s, mid)
				}
			}
			if needed <= spare {
				lo = mid
			} else {
				hi = mid
			}
		}
		for i, s := range slots {
			if eligible(s) {
				add := extra(s, lo)
				slots[i].width += add
				spare -= add
			}
		}
	}
	return slots
}
