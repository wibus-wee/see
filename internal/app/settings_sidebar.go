package app

import (
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/config"
	"see/locales"
)

const sidebarDensityPreviewHeight = 7*30 + 6

func sidebarDensityText(key string, values map[string]any) string {
	return locales.Catalog.Format(i18n.Locale(), "sidebarDensity"+key, values)
}

func (a *App) sidebarDensitySettings() {
	title := sidebarDensityText("", nil)
	card(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(12), style.Padding(6, 0)).Children(func() {
			labeled(title, sidebarDensityText("Hint", nil))
			ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Label(title).FocusGroup(ui.Horizontal).Children(func() {
				for _, choice := range []struct{ id, key string }{
					{config.SidebarXcode, "Xcode"},
					{config.SidebarVSCode, "VSCode"},
					{config.SidebarCustom, "Custom"},
				} {
					a.sidebarDensityCard(choice.id, sidebarDensityText(choice.key, nil))
				}
			})
			ui.Show(func() bool { return a.sidebarPreset() == config.SidebarCustom }, func() {
				custom := a.cfg.SidebarMetrics(config.SidebarCustom)
				settingsDivider()
				a.sidebarMetricControl("FontSize", custom.FontSize, config.MinSidebarFontSize, config.MaxSidebarFontSize, &a.cfg.SidebarFontSize)
				a.sidebarMetricControl("RowHeight", custom.RowHeight, config.MinSidebarRowHeight, config.MaxSidebarRowHeight, &a.cfg.SidebarRowHeight)
			})
		})
	})
}

func (a *App) sidebarDensityCard(preset, label string) {
	selected := func() bool { return a.sidebarPreset() == preset }
	metrics := func() config.SidebarMetrics {
		sidebarDensityRevision.Get()
		return a.cfg.SidebarMetrics(preset)
	}
	button := ui.ButtonBase().Key(preset).Role(ui.RoleToggleButton).
		Label(sidebarDensityText("Choice", map[string]any{"preset": label})).Checked(selected).
		Style(style.Width(0), style.Grow(1), style.MinWidth(0), style.Radius(8), style.Padding(7), style.BorderWidth(1),
			style.BorderColor(func() style.Color {
				if selected() {
					return style.Palette.Accent
				}
				return separatorColor()
			})).
		OnClick(func() {
			if !selected() {
				a.cfg.SidebarDensity = preset
				a.updateSidebarDensity()
			}
		})
	button.Style(hoverBackground(pillColor))
	button.Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(5)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(sidebarDensityPreviewHeight), style.Padding(3), style.Radius(5),
				style.Background(func() style.Color { return colors().Sidebar }), style.Overflow(style.Clip)).Children(func() {
				ui.Dynamic(func() { sidebarDensityPreview(metrics()) })
			})
			ui.Text(label).Style(style.FontSize(12), style.FontWeight(600), style.SingleLine(true))
			ui.Text(func() string {
				m := metrics()
				return sidebarDensityText("Metrics", map[string]any{"font": m.FontSize, "height": m.RowHeight})
			}).Style(style.FontSize(10), style.TextColor(mutedColor), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(style.Fill))
		})
	})
}

func sidebarDensityPreview(m config.SidebarMetrics) {
	size := sidebarIconSize(m)
	for _, item := range [...]struct {
		name      string
		depth     int
		dir, open bool
		selected  bool
	}{
		{name: "Project", dir: true, open: true},
		{name: "src", depth: 1, dir: true, open: true},
		{name: "main.go", depth: 2, selected: true},
		{name: "app.go", depth: 2},
		{name: "docs", depth: 1, dir: true},
		{name: "tests", depth: 1, dir: true},
		{name: "README.md", depth: 1},
	} {
		row := ui.Row().Key(item.name).Style(style.Width(style.Fill), style.Height(float32(m.RowHeight)), style.NoShrink(true), style.Gap(4),
			style.Align(style.Center), style.Radius(4), style.Padding(0, 4, 0, treeInset(4, item.depth)))
		if item.selected {
			row.Style(style.Background(func() style.Color { return colors().SelectedRow }))
		}
		row.Children(func() {
			if item.dir {
				treeChevron(item.open)
			} else {
				treeArrowSpace()
			}
			treeLabel(treeLabelOptions{
				Name: item.name, Dir: item.dir, Open: item.open, IconSize: size, FontSize: float32(m.FontSize),
			})
		})
	}
}

func (a *App) sidebarMetricControl(key string, initial, lo, hi int, target *int) {
	label := sidebarDensityText(key, nil)
	value := ui.NewSignal(float64(initial))
	ui.Row().Key(key).Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
		ui.Text(label).Style(style.Grow(1), style.FontSize(12))
		ui.Text(func() string {
			return sidebarDensityText("Points", map[string]any{"value": int(value.Get())})
		}).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(mutedColor))
		ui.Stepper(value, float64(lo), float64(hi), 1).Label(label).OnChange(func() {
			*target = int(value.Get())
			a.updateSidebarDensity()
		})
	})
}
