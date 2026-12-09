package app

import (
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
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

// feedbackView is how every window shows what the app reports: it shows
// the events recorded before the window had a view as toasts, and builds
// them as the app's own, in place of the theme's toasts.
func (a *App) feedbackView() {
	c := ui.Current()
	a.feedback.windows = append(a.feedback.windows, c)
	ui.OnCleanup(func() {
		a.feedback.windows = slices.DeleteFunc(a.feedback.windows, func(other *ui.Context) bool { return other == c })
	})
	a.drainFeedback(c)
	a.toastViewport()
}

// toastViewport builds the window's toasts in place of the theme's
// opaque look, as pills of the app's glass: the material samples what a
// toast covers, as the toolbar and the popovers do, so a toast reads as
// floating over the editor rather than as a block laid on it.
func (a *App) toastViewport() {
	size := ui.Current().Size()
	maxWidth := func() float32 { return min(toastMaxWidth, size.Get().Width-32) }
	ui.ToastViewportBase(func(viewport ui.Element) {
		viewport.Style(s.Position(s.Absolute), s.Bottom(24), s.Left(0), s.Right(0), s.Align(s.Center), s.Gap(8))
	}, func(t ui.ToastParts) {
		a.toast(t, maxWidth)
	})
}

// toastBadgeOf is the badge a toast of t's kind wears.
func toastBadgeOf(t ui.Toast) toastBadge {
	switch t.Type {
	case "error":
		return badgeError
	case "info":
		return badgeNote
	}
	return badgeSuccess
}

// toastRim is the pill's rim whatever the toast reports: the color of a
// failure belongs to its badge, and a colored pill edge reads as a warning
// banner rather than as the quiet mark macOS 27 puts on a toast.
func toastRim(pal *theme.Palette) s.Color { return pal.PopoverEdge }

// toastBadge is the mark at a toast's leading edge: what an outcome did,
// or that a note reports neither.
type toastBadge int

const (
	badgeSuccess toastBadge = iota
	badgeNote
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
	case badgeNote:
		// A lowercase i: a dot over a stem, the mark that reports
		// something without judging it either way. The gap between them
		// has to hold at the badge's smallest, or the pair reads as one
		// thick bar.
		path.Circle(r.X+0.5*d, r.Y+0.27*d, 0.07*d)
		thickPolyline(path, [][2]float32{at(0.5, 0.47), at(0.5, 0.74)}, 0.14*d)
	default:
		thickPolyline(path, [][2]float32{at(0.3, 0.52), at(0.44, 0.66), at(0.71, 0.35)}, 0.16*d)
	}
	return path.FillRule(ui.EvenOdd)
}

// drawToastBadge paints the badge: a disc in the toast's color with its
// glyph cut out of it, so the glass of the pill shows through the mark
// rather than a second color being laid over it. The cut-out is what makes
// it read as one piece with the pill, as macOS 27's status marks do, and
// what keeps the glyph legible over whatever the toast floats on. A note's
// disc is muted, so it neither claims a success nor asks for a failure's
// attention.
func drawToastBadge(p *ui.Painter, r ui.Rect, badge toastBadge, pal *theme.Palette) {
	disc := pal.Text
	switch badge {
	case badgeError:
		disc = pal.Err
	case badgeNote:
		disc = pal.Muted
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

// toastPillLook styles a toast's pill: the app's glass, the popover's rim
// and the shadow, so a live toast and the Dev pane's previews read the
// same. e is the pill's root, a toast's root or a plain box.
func toastPillLook[W s.LengthValue](e ui.Element, pal *theme.Palette, maxWidth W) ui.Element {
	return e.Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Padding(8, 13), s.Radius(17),
		s.MaxWidth(maxWidth), s.BorderWidth(1), s.BorderColor(toastRim(pal)),
		s.Shadow(s.BoxShadow{Y: 10, Blur: 30, Color: s.RGBA(0, 0, 0, 0.35)})).Material(glass.Glass{})
}

// toastHead builds a toast's leading parts: the badge, then the title, and
// the description under it when it has one.
func toastHead(pal *theme.Palette, badge toastBadge, title, description string) {
	ui.Box().Style(s.Width(toastBadgeSize), s.Height(toastBadgeSize), s.NoShrink(true)).
		Draw(func(p *ui.Painter, r ui.Rect) { drawToastBadge(p, r, badge, pal) })
	if description == "" {
		ui.Text(title).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(pal.Text), s.Shrink(1))
		return
	}
	ui.Column().Style(s.Gap(2), s.Shrink(1)).Children(func() {
		ui.Text(title).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(pal.Text))
		ui.Text(description).Style(s.FontSize(11), s.TextColor(pal.Muted))
	})
}

// toastActionLook styles a toast's action: its button on a live toast, a
// plain box in the Dev pane's previews.
func toastActionLook(e ui.Element, accent s.Color) ui.Element {
	return e.Style(s.Padding(3, 8), s.Radius(9), s.NoShrink(true), s.FontSize(12), s.FontWeight(600), s.TextColor(accent))
}

// toastCloseLook styles a toast's close mark, as its button on a live
// toast or a plain box in the Dev pane's previews.
func toastCloseLook(e ui.Element, pal *theme.Palette) ui.Element {
	return e.Style(s.Width(20), s.Height(20), s.Radius(10), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Background(pal.Pill))
}

// toastFadeAttr fades a toast in as it shows and out as it closes.
var toastFadeAttr = s.Of(ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: toastFade, NonMotion: true}, Opacity: true}),
	s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)))

// toast builds one toast as ToastViewportBase's look: a glass pill of
// the title, and the description under it when it has one, which the
// close button ends early. Escape does too, while the keyboard focus is
// in the toast.
func (a *App) toast(t ui.ToastParts, maxWidth func() float32) {
	pal := colors()
	badge := toastBadgeOf(t.Toast)
	toastPillLook(t.Root, pal, maxWidth).Style(toastFadeAttr).Children(func() {
		toastHead(pal, badge, t.Title, t.Description)
		if t.Action != "" {
			toastActionLook(t.ActionButton().Label(t.Action), s.Palette.Accent).Style(hoverBackground(pillColor)).
				Children(func() { ui.Text(t.Action) })
		}
		toastCloseLook(t.CloseButton().Label(locales.Close()), pal).Style(hoverBackground(func() s.Color { return colors().SelectedRow })).
			Children(func() { symbolIcon(icons.Close, 9, pal.Muted) })
	})
}
