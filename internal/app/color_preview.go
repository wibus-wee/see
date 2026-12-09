package app

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/colorliteral"
	"see/internal/workspace"
	"see/locales"
)

const maxColorPreviewLiterals = 4096

type colorLiteralCache struct {
	version  uint64
	parsed   bool
	literals []colorliteral.Literal
}

type colorPreviewState struct {
	path    string
	start   int
	version uint64
	literal colorliteral.Literal
	open    bool
	seen    bool
}

func (g *group) dismissColorPreview() {
	if g.colorPreview != nil {
		g.colorPreview.open = false
		g.colorPreview = nil
	}
}

func (d *doc) colorLiterals() []colorliteral.Literal {
	if d.buf == nil || d.plain || d.lossy || d.buf.Len() > workspace.PlainLimit {
		return nil
	}
	version := d.buf.Version()
	if d.colorCache.parsed && d.colorCache.version == version {
		return d.colorCache.literals
	}
	d.colorCache = colorLiteralCache{
		version:  version,
		parsed:   true,
		literals: colorliteral.ParseLimit(d.buf.String(), maxColorPreviewLiterals),
	}
	return d.colorCache.literals
}

func (a *App) colorReplacements(g *group, d *doc, st *editor.State) []editor.Replacement {
	literals := d.colorLiterals()
	if len(literals) == 0 {
		return nil
	}
	fontSize := st.Font.Size
	if fontSize <= 0 {
		fontSize = 13
	}
	const dotSize, gap = float32(10), float32(4)
	replacements := make([]editor.Replacement, 0, len(literals))
	for _, literal := range literals {
		literal := literal
		glyph := literal.Raw[:1]
		glyphWidth := fontSize * 0.6
		replacements = append(replacements, editor.Replacement{
			Start:       literal.Start,
			End:         literal.Start + 1,
			Width:       dotSize + gap + glyphWidth,
			Interactive: true,
			Content: func(e ui.Element, r editor.Replacement) {
				var dot ui.Element
				e.Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(gap), s.Align(s.Center)).Children(func() {
						label := fmt.Sprintf(locales.ColorPreviewButton(), literal.Raw)
						key := struct {
							group  int
							path   string
							offset int
						}{g.id, d.path, r.Start}
						// TODO(mygo 1.0): .Background(colorliteralColor(literal.Color)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						dot = ui.ButtonBase().Key(key).Style(s.Width(dotSize), s.Height(dotSize), s.Radius(dotSize/2), s.NoShrink(true), s.Cursor(s.CursorPointer), s.Background(colorliteralColor(literal.Color)), s.BorderWidth(1), s.BorderColor(s.Palette.
							TextMuted)).KeepFocus().
							Label(label).Tooltip(label)
						// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
						// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
						if dot.Hovered() || dot.Pressed() {
							// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
							// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
							dot.BorderWidth(2).BorderColor(s.Palette.Accent)
						}
						dot.OnClick(func() {
							a.observeFocusedGroup(g)
							g.colorPreview = &colorPreviewState{
								path:    d.path,
								start:   r.Start,
								version: d.buf.Version(),
								literal: literal,
								open:    true,
							}
						})
						// TODO(mygo 1.0): .Font(st.Font.Family) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Font(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .FontSize(fontSize) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): HandleInput is gone: use OnPointer, OnPointerMove, OnKey, OnScroll and OnTouch
						ui.Text(glyph).Style(s.Font(st.Font.Family), s.FontSize(fontSize), s.TextColor(s.Palette.Text)).
							HandleInput(func(ev ui.InputEvent) bool {
								if ev.Kind != ui.InputPointerDown || ev.Button != 0 {
									return false
								}
								offset := r.Start
								if ev.X >= glyphWidth/2 {
									offset = r.End
								}
								st.SetSelections(editor.Selection{Anchor: offset, Head: offset})
								return true
							})
					})
				})
				preview := g.colorPreview
				if preview == nil || !preview.open || preview.path != d.path || preview.start != r.Start || preview.version != d.buf.Version() {
					return
				}
				preview.seen = true
				// TODO(mygo 1.0): ui.Popover takes a signal in 1.0, not a pointer: keep preview.open in a *ui.Signal and pass it
				popover := ui.Popover(dot, &preview.open, func() {
					colorPreviewPanel(preview)
				})
				if popover.Dismissed() {
					g.dismissColorPreview()
				}
			},
		})
	}
	return replacements
}

func colorPreviewPanel(preview *colorPreviewState) {
	label := fmt.Sprintf(locales.ColorPreviewButton(), preview.literal.Raw)
	ui.Box().Key("color-preview-canvas").Style(s.Width(120), s.Height(40), s.Radius(4), s.Overflow(s.Clip)).
		Role(ui.RoleGroup).Label(label).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Key("color-preview-light").Style(s.Grow(1), s.Height(s.Fill), s.Background(s.RGB(255, 255, 255))).Role(ui.RoleGroup).Label(locales.ColorPreviewLight())
			ui.Box().Key("color-preview-dark").Style(s.Grow(1), s.Height(s.Fill), s.Background(s.RGB(24, 24, 27))).Role(ui.RoleGroup).Label(locales.ColorPreviewDark())
		})
		// TODO(mygo 1.0): .Background(colorliteralColor(preview.literal.Color)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Key("color-preview-band").Style(s.Position(s.Absolute), s.Left(6), s.Right(6), s.Top(10), s.Height(20), s.Radius(3), s.Background(colorliteralColor(preview.literal.Color)))
	})
}

func colorliteralColor(color colorliteral.Color) s.Color {
	return s.RGBA(color.R, color.G, color.B, float32(color.A)/255)
}
