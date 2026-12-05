package app

import (
	"github.com/egoist/mygo/ui"

	"see/internal/theme"
)

func appearanceThumbnail(c *ui.Context, value string, selected bool) {
	left, right := &theme.Light, &theme.Dark
	switch value {
	case "light":
		right = left
	case "dark":
		left = right
	}
	edge := theme.Of(c).Separator
	if selected {
		edge = c.Theme().Accent
	}
	ui.Column(c).Width(66).Height(40).Radius(6).Padding(4).Background(left.TabBar).Border(2, edge).Children(func() {
		ui.Row(c).Gap(2).Height(7).AlignItems(ui.Center).Children(func() {
			for _, col := range []ui.Color{ui.RGB(246, 99, 88), ui.RGB(249, 192, 69), ui.RGB(72, 192, 85)} {
				ui.Box(c).Width(3).Height(3).Radius(2).Background(col)
			}
		})
		ui.Row(c).FillWidth().Grow(1).Children(func() {
			ui.Box(c).Width(12).FillHeight().Background(left.Sidebar)
			ui.Column(c).Grow(1).FillHeight().Background(right.Editor).Padding(3).Gap(2).Children(func() {
				ui.Box(c).Width(18).Height(2).Background(right.Dim)
				ui.Box(c).Width(12).Height(2).Background(right.Dim)
			})
		})
	})
}
