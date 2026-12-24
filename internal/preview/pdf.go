package preview

import (
	"math"
	"slices"
	"sync"
)

// PDFPageTask represents one page render item in priority order.
type PDFPageTask struct {
	Page        int
	IsThumbnail bool
}

// PDFPageQueue prioritizes the current visible page strictly ahead of neighbor
// thumbnails during background PDF rendering (`REQ-VIEW-080`).
type PDFPageQueue struct {
	mu          sync.Mutex
	totalPages  int
	currentPage int
	rendered    map[int]bool
}

// NewPDFPageQueue constructs a visible-page-first scheduler for a PDF of totalPages.
func NewPDFPageQueue(totalPages int) *PDFPageQueue {
	return &PDFPageQueue{
		totalPages: max(0, totalPages),
		rendered:   make(map[int]bool),
	}
}

// SetCurrentPage updates the visible viewport page (0-based).
func (q *PDFPageQueue) SetCurrentPage(page int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.totalPages > 0 {
		q.currentPage = min(max(page, 0), q.totalPages-1)
	}
}

// MarkRendered marks page as cached.
func (q *PDFPageQueue) MarkRendered(page int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.rendered[page] = true
}

// Next returns the highest-priority unrendered page task, always picking the
// visible current page before thumbnails.
func (q *PDFPageQueue) Next() (PDFPageTask, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.totalPages == 0 {
		return PDFPageTask{}, false
	}
	if !q.rendered[q.currentPage] {
		q.rendered[q.currentPage] = true
		return PDFPageTask{Page: q.currentPage, IsThumbnail: false}, true
	}
	type cand struct{ page, dist int }
	var cands []cand
	for p := 0; p < q.totalPages; p++ {
		if !q.rendered[p] {
			d := p - q.currentPage
			if d < 0 {
				d = -d
			}
			cands = append(cands, cand{p, d})
		}
	}
	if len(cands) == 0 {
		return PDFPageTask{}, false
	}
	slices.SortFunc(cands, func(a, b cand) int {
		if a.dist != b.dist {
			return a.dist - b.dist
		}
		return a.page - b.page
	})
	chosen := cands[0].page
	q.rendered[chosen] = true
	return PDFPageTask{Page: chosen, IsThumbnail: true}, true
}

// RemapColorDarkHSL performs hue-preserving lightness remapping for light-page
// documents viewed in dark mode (`REQ-VIEW-080`). Lightness maps linearly from
// [0..1] onto [fgL..bgL] (inverting paper white -> dark bgL and ink black -> fgL)
// while keeping the original chroma hue H intact so colored charts keep meaning.
func RemapColorDarkHSL(r, g, b uint8, bgL, fgL float64) (uint8, uint8, uint8) {
	h, s, l := rgbToHSL(r, g, b)
	// Map original lightness l (0=ink, 1=paper) onto dark palette [fgL..bgL].
	newL := fgL*(1-l) + bgL*l
	newL = math.Min(math.Max(newL, 0), 1)
	return hslToRGB(h, s, newL)
}

func rgbToHSL(r, g, b uint8) (h, s, l float64) {
	rf, gf, bf := float64(r)/255, float64(g)/255, float64(b)/255
	mx := math.Max(rf, math.Max(gf, bf))
	mn := math.Min(rf, math.Min(gf, bf))
	l = (mx + mn) / 2
	if mx == mn {
		return 0, 0, l
	}
	d := mx - mn
	if l > 0.5 {
		s = d / (2 - mx - mn)
	} else {
		s = d / (mx + mn)
	}
	switch mx {
	case rf:
		h = (gf - bf) / d
		if gf < bf {
			h += 6
		}
	case gf:
		h = (bf-rf)/d + 2
	case bf:
		h = (rf-gf)/d + 4
	}
	h /= 6
	return h, s, l
}

func hslToRGB(h, s, l float64) (uint8, uint8, uint8) {
	if s == 0 {
		v := clampU8(l * 255)
		return v, v, v
	}
	var q float64
	if l < 0.5 {
		q = l * (1 + s)
	} else {
		q = l + s - l*s
	}
	p := 2*l - q
	hue2rgb := func(t float64) float64 {
		if t < 0 {
			t += 1
		}
		if t > 1 {
			t -= 1
		}
		switch {
		case t < 1.0/6:
			return p + (q-p)*6*t
		case t < 0.5:
			return q
		case t < 2.0/3:
			return p + (q-p)*(2.0/3-t)*6
		default:
			return p
		}
	}
	return clampU8(hue2rgb(h+1.0/3) * 255), clampU8(hue2rgb(h) * 255), clampU8(hue2rgb(h-1.0/3) * 255)
}

func clampU8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}
