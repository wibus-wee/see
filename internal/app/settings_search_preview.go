package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"see/internal/search"
	"see/locales"
)

func settingsSearchPreview(c *ui.Context) {
	p := colors(c)
	dark := c.Theme().Dark
	panel := ui.Column(c.Key("open-quickly-preview")).FillWidth().MinHeight(108).Center().Padding(20).Gap(6).Radius(12).Draw(func(paint *ui.Painter, r ui.Rect) { drawSearchDunes(paint, r, dark) })
	query := ui.Local(panel, "query", func() string { return "" })
	panel.Children(func() {
		ui.Row(c).FillWidth().MaxWidth(360).AlignItems(ui.Center).Padding(8, 14).Gap(8).Radius(20).Background(p.Popover).Border(1, p.PopoverEdge).Children(func() {
			symbolIcon(c, icons.Search, 16, p.Muted)
			in := ui.TextInput(c, query).Grow(1).MinWidth(0).Label(locales.MsgOpenQuickly()).Placeholder(locales.SearchPreviewHint()).Background(ui.Transparent).BorderWidth(0)
			if in.Shortcut(0, ui.KeyEscape) {
				*query = ""
			}
		})
		if strings.TrimSpace(*query) == "" {
			return
		}
		matches := search.Files([]string{"README.md", "app.go", "go.mod", "internal/app/settings.go", "internal/app/quickopen.go", "internal/search/files.go"}, *query, 3)
		ui.Column(c).FillWidth().MaxWidth(360).Padding(8).Gap(4).Radius(10).Background(p.Popover).Children(func() {
			if len(matches) == 0 {
				ui.Text(c, locales.MsgNoMatches()).TextColor(p.Muted)
			}
			for _, m := range matches {
				ui.Row(c.Key(m.Path)).AlignItems(ui.Center).Gap(6).Children(func() { fileIcon(c, m.Path, 14); highlightTextStyle(c, m.Path, m.Hits, 0, 12, p.Text) })
			}
		})
	})
}

func drawSearchDunes(p *ui.Painter, r ui.Rect, dark bool) {
	sky, sand, ridge, shade := ui.RGB(240, 221, 196), ui.RGB(219, 194, 167), ui.RGB(202, 170, 143), ui.RGB(155, 134, 131)
	if dark {
		sky, sand, ridge, shade = ui.RGB(92, 76, 68), ui.RGB(112, 90, 76), ui.RGB(85, 67, 63), ui.RGB(56, 49, 56)
	}
	p.Clip(r, 12, func() {
		p.FillGradient(r, ui.LinearGradient{From: sky, To: sand, Angle: 115}, 0)
		dune := func(left, control, right float32, from, to ui.Color) {
			var path ui.Path
			path.MoveTo(r.X, r.Y+r.H*left).QuadTo(r.X+r.W*0.55, r.Y+r.H*control, r.X+r.W, r.Y+r.H*right).LineTo(r.X+r.W, r.Y+r.H).LineTo(r.X, r.Y+r.H).Close()
			p.FillPathGradient(&path, ui.LinearGradient{From: from, To: to, Angle: 155})
		}
		dune(0.9, 0.22, -0.12, sand, ridge)
		dune(1.25, 0.84, 0.17, ridge, shade)
	})
}
