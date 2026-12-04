package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"

	"see/internal/theme"
	"see/locales"
)

// toastFade is how long a toast takes to fade in, and to fade out with
// its last moments.
const toastFade = 200 * time.Millisecond

// toastMaxWidth is how wide a toast grows at most, in a window wide
// enough for it; a narrower window, as the font popover, keeps it inside
// its own edges.
const toastMaxWidth = 440

// feedbackView is how every window shows what the app reports: it drains
// the events recorded since the last frame into toasts, and builds them
// as the app's own. A window calls it once, in place of the theme's
// toasts: one that drained without it would show the theme's look, and
// one that built without draining would show nothing at all.
func (a *App) feedbackView(c *ui.Context) {
	a.drainFeedback(c)
	a.toastViewport(c)
}

// toastViewport builds the window's toasts in place of the theme's
// opaque look, as pills of the app's glass: the material samples what a
// toast covers, as the toolbar and the popovers do, so a toast reads as
// floating over the editor rather than as a block laid on it.
func (a *App) toastViewport(c *ui.Context) {
	w, _ := c.Size()
	ui.ToastViewportBase(c, func(viewport ui.Element, toasts []ui.Toast) {
		viewport.Bottom(24).AlignItems(ui.Center).Gap(8)
		for _, t := range toasts {
			a.toast(c, t, min(toastMaxWidth, w-32))
		}
	})
}

// toastLook is how a toast of t's kind reads: the badge it carries, and
// the rim it takes. Every toast carries a badge, so a success reads as an
// outcome rather than as a bare line of text, and a failure tells itself
// apart from a success at a glance, and not by color alone. The rim stays
// the popover's for both: an outcome's color belongs to the badge, and a
// colored pill edge would read as a warning banner rather than as the
// quiet mark macOS 27 puts on one.
func toastLook(t ui.Toast, pal *theme.Palette) (rim ui.Color, badge toastBadge) {
	if t.Type == "error" {
		return pal.PopoverEdge, badgeError
	}
	return pal.PopoverEdge, badgeSuccess
}

// toastBadge is the mark at a toast's leading edge.
type toastBadge int

const (
	badgeSuccess toastBadge = iota
	badgeError
)

// toastBadgeSize is how big the badge draws, in the pill's points.
const toastBadgeSize = 16

// toastBadgePath is the badge's shape: a disc with its glyph cut out of
// it, which EvenOdd reads as a hole rather than as more disc.
func toastBadgePath(r ui.Rect, badge toastBadge) *ui.Path {
	d := min(r.W, r.H)
	path := &ui.Path{}
	path.Circle(r.X+r.W/2, r.Y+r.H/2, d/2)
	at := func(x, y float32) [2]float32 {
		return [2]float32{r.X + x*d, r.Y + y*d}
	}
	switch badge {
	case badgeError:
		thickPolyline(path, [][2]float32{at(0.5, 0.26), at(0.5, 0.55)}, 0.15*d)
		path.Circle(r.X+0.5*d, r.Y+0.72*d, 0.085*d)
	default:
		thickPolyline(path, [][2]float32{at(0.3, 0.52), at(0.44, 0.66), at(0.71, 0.35)}, 0.16*d)
	}
	return path.FillRule(ui.EvenOdd)
}

// drawToastBadge paints the badge: a disc in the toast's color with its
// glyph cut out of it, so the glass of the pill shows through the mark
// rather than a second color being laid over it. The cut-out is what makes
// it read as one piece with the pill, as macOS 27's status marks do, and
// what keeps the glyph legible over whatever the toast floats on.
func drawToastBadge(p *ui.Painter, r ui.Rect, badge toastBadge, pal *theme.Palette) {
	disc := pal.Text
	if badge == badgeError {
		disc = pal.Err
	}
	p.FillPath(toastBadgePath(r, badge), disc)
}

// thickPolyline appends the outline of a polyline w points wide to path,
// its joins mitered, as a stroke would draw it.
func thickPolyline(path *ui.Path, pts [][2]float32, w float32) {
	if len(pts) < 2 {
		return
	}
	left := offsetPolyline(pts, w/2)
	right := offsetPolyline(pts, -w/2)
	path.MoveTo(left[0][0], left[0][1])
	for _, pt := range left[1:] {
		path.LineTo(pt[0], pt[1])
	}
	for i := len(right) - 1; i >= 0; i-- {
		path.LineTo(right[i][0], right[i][1])
	}
	path.Close()
}

// offsetPolyline returns pts pushed h points along their left normal, each
// interior join mitered where the two segments' offsets meet.
func offsetPolyline(pts [][2]float32, h float32) [][2]float32 {
	norms := make([][2]float32, len(pts)-1)
	for i := range norms {
		dx := pts[i+1][0] - pts[i][0]
		dy := pts[i+1][1] - pts[i][1]
		l := float32(math.Hypot(float64(dx), float64(dy)))
		if l == 0 {
			l = 1
		}
		norms[i] = [2]float32{-dy / l, dx / l}
	}
	out := make([][2]float32, len(pts))
	out[0] = [2]float32{pts[0][0] + norms[0][0]*h, pts[0][1] + norms[0][1]*h}
	last := len(pts) - 1
	out[last] = [2]float32{pts[last][0] + norms[last-1][0]*h, pts[last][1] + norms[last-1][1]*h}
	for i := 1; i < last; i++ {
		n0, n1 := norms[i-1], norms[i]
		mx, my := n0[0]+n1[0], n0[1]+n1[1]
		if l := float32(math.Hypot(float64(mx), float64(my))); l > 0 {
			mx, my = mx/l, my/l
		} else {
			mx, my = n1[0], n1[1]
		}
		// The miter reaches h along the offset normal, so it stands h/d
		// along the bisector, d being how much the bisector leans on it.
		d := max(mx*n1[0]+my*n1[1], 0.25)
		out[i] = [2]float32{pts[i][0] + mx*h/d, pts[i][1] + my*h/d}
	}
	return out
}

// toast builds one toast as ToastViewportBase's look: a glass pill of
// the title, and the description under it when it has one, which the
// close button ends early. Escape does too, while the keyboard focus is
// in the toast.
func (a *App) toast(c *ui.Context, t ui.Toast, maxWidth float32) {
	p := ui.ToastBase(c, t)
	pal := colors(c)
	rim, badge := toastLook(t, pal)
	pill := p.Root.Row().AlignItems(ui.Center).Gap(8).Padding(8, 13).Radius(17).
		MaxWidth(maxWidth).Material(glass.Glass{}).Border(1, rim).
		Shadow(0, 10, 30, 0, ui.RGBA(0, 0, 0, 0.35))
	// It fades in, and out with the last moments of a toast that closes
	// itself; one whose time the pointer stopped keeps its opacity.
	opacity := pill.AnimateTo("fade", 1, ui.Animation{Duration: toastFade, NonMotion: true})
	if left := p.Left(); left > 0 {
		switch {
		case left < toastFade:
			opacity = min(opacity, float32(left)/float32(toastFade))
			c.AnimationFrame()
		default:
			// The theme's look asks for the frame in which the fade out
			// starts; without it, the fade would begin at its halfway point.
			c.After(left - toastFade)
		}
	}
	pill.Opacity(opacity)
	pill.Children(func() {
		ui.Box(c).Size(toastBadgeSize, toastBadgeSize).Shrink(0).
			Draw(func(p *ui.Painter, r ui.Rect) { drawToastBadge(p, r, badge, pal) })
		if t.Description == "" {
			ui.Text(c, t.Title).FontSize(12).FontWeight(500).TextColor(pal.Text).Shrink(1)
		} else {
			ui.Column(c).Gap(2).Shrink(1).Children(func() {
				ui.Text(c, t.Title).FontSize(12).FontWeight(600).TextColor(pal.Text)
				ui.Text(c, t.Description).FontSize(11).TextColor(pal.Muted)
			})
		}
		if t.Action != "" {
			b := p.ActionButton().Label(t.Action).Padding(3, 8).Radius(9).Shrink(0).
				FontSize(12).FontWeight(600).TextColor(c.Theme().Accent)
			if b.Hovered() {
				b.Background(pal.Pill)
			}
			b.Children(func() { ui.Text(c, t.Action) })
		}
		close := p.CloseButton().Label(locales.Close()).Size(20, 20).Radius(10).Shrink(0).Center().Background(pal.Pill)
		if close.Hovered() {
			close.Background(pal.SelectedRow)
		}
		close.Children(func() { symbolIcon(c, icClose, 9, pal.Muted) })
	})
}
