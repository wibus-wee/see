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
	openSig *ui.Signal[bool]
	seen    bool
}

func (g *group) dismissColorPreview() {
	if g.colorPreview != nil {
		g.colorPreview.open = false
		if g.colorPreview.openSig != nil {
			g.colorPreview.openSig.Set(false)
		}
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
						dot = ui.ButtonBase().Key(key).Style(
							s.Width(dotSize), s.Height(dotSize), s.Radius(dotSize/2), s.NoShrink(true), s.Cursor(s.CursorPointer),
							s.Background(colorliteralColor(literal.Color)), s.BorderWidth(1), s.BorderColor(s.Palette.TextMuted),
							s.Hover(s.BorderWidth(2), s.BorderColor(s.Palette.Accent)),
							s.Pressed(s.BorderWidth(2), s.BorderColor(s.Palette.Accent)),
						).KeepFocus().Label(label).Tooltip(label)
						dot.OnClick(func() {
							a.observeFocusedGroup(g)
							g.colorPreview = &colorPreviewState{
								path:    d.path,
								start:   r.Start,
								version: d.buf.Version(),
								literal: literal,
								open:    true,
								openSig: ui.NewSignal(true),
							}
						})
						ui.Text(glyph).Style(s.Font(st.Font.Family), s.FontSize(fontSize), s.TextColor(s.Palette.Text)).
							OnPointer(func(ev ui.PointerEvent) {
								if ev.Kind != ui.PointerPress || ev.Button != 0 {
									return
								}
								offset := r.Start
								if ev.X >= glyphWidth/2 {
									offset = r.End
								}
								st.SetSelections(editor.Selection{Anchor: offset, Head: offset})
							})
					})
				})
				preview := g.colorPreview
				if preview == nil || !preview.open || preview.path != d.path || preview.start != r.Start || preview.version != d.buf.Version() {
					return
				}
				preview.seen = true
				if preview.openSig == nil {
					preview.openSig = ui.NewSignal(preview.open)
				} else if preview.openSig.Peek() != preview.open {
					preview.openSig.Set(preview.open)
				}
				ui.Popover(dot, preview.openSig, func(_ ui.Element) {
					colorPreviewPanel(preview)
				})
				ui.Effect(func() {
					if !preview.openSig.Get() && g.colorPreview == preview {
						g.dismissColorPreview()
					}
				})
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
