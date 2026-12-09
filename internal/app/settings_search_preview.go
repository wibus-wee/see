package app

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/search"
	"see/locales"
)

func settingsSearchPreview() {
	c := ui.Current()
	panel := ui.Column().Key("open-quickly-preview").Style(s.Width(s.Fill), s.MinHeight(108), s.Align(s.Center), s.Justify(s.Center), s.Padding(20), s.Gap(6), s.Radius(12)).Draw(func(paint *ui.Painter, r ui.Rect) { drawSearchDunes(paint, r, paint.Theme().Dark) })
	query := ui.NewSignal("")
	ui.Effect(func() {
		c.Theme()
		panel.Repaint()
	})
	popoverColor := func() s.Color { return colors().Popover }
	popoverEdge := func() s.Color { return colors().PopoverEdge }
	panel.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.MaxWidth(360), s.Align(s.Center), s.Padding(8, 14), s.Gap(8), s.Radius(20), s.Background(popoverColor), s.BorderWidth(1), s.BorderColor(popoverEdge)).Children(func() {
			ui.Dynamic(func() { symbolIcon(icons.Search, 16, mutedColor()) })
			in := ui.TextInput(query).Placeholder(locales.SearchPreviewHint()).Style(s.Grow(1), s.MinWidth(0), s.Background(s.Transparent), s.BorderWidth(0)).Label(locales.MsgOpenQuickly())
			in.OnShortcut(0, ui.KeyEscape, func() { query.Set("") })
		})
		ui.Dynamic(func() {
			value := query.Get()
			if strings.TrimSpace(value) == "" {
				return
			}
			matches := search.Files([]string{"README.md", "app.go", "go.mod", "internal/app/settings.go", "internal/app/quickopen.go", "internal/search/files.go"}, value, 3)
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(360), s.Padding(8), s.Gap(4), s.Radius(10), s.Background(popoverColor)).Children(func() {
				if len(matches) == 0 {
					ui.Text(locales.MsgNoMatches()).Style(s.TextColor(mutedColor))
				}
				for _, m := range matches {
					ui.Row().Key(m.Path).Style(s.Align(s.Center), s.Gap(6)).Children(func() { fileIcon(m.Path, 14); highlightTextStyle(m.Path, m.Hits, 0, 12, textColor()) })
				}
			})
		})
	})
}

func drawSearchDunes(p *ui.Painter, r ui.Rect, dark bool) {
	sky, sand, ridge, shade := s.RGB(240, 221, 196), s.RGB(219, 194, 167), s.RGB(202, 170, 143), s.RGB(155, 134, 131)
	if dark {
		sky, sand, ridge, shade = s.RGB(92, 76, 68), s.RGB(112, 90, 76), s.RGB(85, 67, 63), s.RGB(56, 49, 56)
	}
	p.Clip(r, 12, func() {
		p.FillGradient(r, ui.LinearGradient{From: sky, To: sand, Angle: 115}, 0)
		dune := func(left, control, right float32, from, to s.Color) {
			var path ui.Path
			path.MoveTo(r.X, r.Y+r.H*left).QuadTo(r.X+r.W*0.55, r.Y+r.H*control, r.X+r.W, r.Y+r.H*right).LineTo(r.X+r.W, r.Y+r.H).LineTo(r.X, r.Y+r.H).Close()
			p.FillPathGradient(&path, ui.LinearGradient{From: from, To: to, Angle: 155})
		}
		dune(0.9, 0.22, -0.12, sand, ridge)
		dune(1.25, 0.84, 0.17, ridge, shade)
	})
}
