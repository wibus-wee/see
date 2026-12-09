package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The palette's colors as bindings: an attribute given one follows the
// appearance as it changes.
func textColor() s.Color      { return colors().Text }
func mutedColor() s.Color     { return colors().Muted }
func dimColor() s.Color       { return colors().Dim }
func errColor() s.Color       { return colors().Err }
func pillColor() s.Color      { return colors().Pill }
func separatorColor() s.Color { return colors().Separator }
func hairlineColor() s.Color  { return colors().Hairline }
func toolbarColor() s.Color   { return colors().Toolbar }

// hoverBackground fills an element with color while the pointer is over it.
func hoverBackground(color func() s.Color) s.Attr {
	return s.Dynamic(func() s.Attr { return s.Hover(s.Background(color())) })
}

// pressBackground fills an element with color while the pointer is over
// or presses it, as a borderless button.
func pressBackground(color func() s.Color) s.Attr {
	return s.Dynamic(func() s.Attr {
		c := color()
		return s.Of(s.Hover(s.Background(c)), s.Pressed(s.Background(c)))
	})
}

// boolOf reads any of the values a state takes as a function.
func boolOf[V ui.BoolValue](v V) func() bool {
	switch v := any(v).(type) {
	case bool:
		return func() bool { return v }
	case func() bool:
		return v
	case ui.Reader[bool]:
		return v.Get
	}
	return func() bool { return false }
}

// copyText puts text on the clipboard of the app's window.
func (a *App) copyText(text string) { a.ctx.Clipboard().SetText(text) }
