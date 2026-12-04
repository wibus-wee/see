package app

import (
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

// toastLook is how a toast of t's kind reads: the rim it takes, and
// whether it carries the warning glyph. A failure tells itself apart
// from a success at a glance, and not by color alone.
func toastLook(t ui.Toast, pal *theme.Palette) (rim ui.Color, warn bool) {
	if t.Type == "error" {
		return pal.Err, true
	}
	return pal.PopoverEdge, false
}

// toast builds one toast as ToastViewportBase's look: a glass pill of
// the title, and the description under it when it has one, which the
// close button ends early. Escape does too, while the keyboard focus is
// in the toast.
func (a *App) toast(c *ui.Context, t ui.Toast, maxWidth float32) {
	p := ui.ToastBase(c, t)
	pal := colors(c)
	rim, warn := toastLook(t, pal)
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
		if warn {
			symbolIcon(c, icProblems, 12, pal.Err)
		}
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
