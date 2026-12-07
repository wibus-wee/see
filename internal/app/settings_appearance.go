package app

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"see/internal/config"
	"see/internal/theme"
	"see/locales"
)

func applyIconThemes(cfg *config.Config) {
	icons.SystemSymbols = cfg.ProductIconTheme == "xcode"
	xcodeFileIcons = cfg.FileIconTheme == "xcode"
}

func refreshIconThemes(cfg *config.Config) {
	applyIconThemes(cfg)
	for _, w := range mygo.Windows() {
		w.Invalidate()
	}
}

func appearanceSettingsText(key string) string {
	return locales.Catalog.Format(i18n.Locale(), key, nil)
}

func (a *App) appearancePane(c *ui.Context) {
	s := &a.settings
	switch a.cfg.Appearance {
	case "light":
		s.appearance = 1
	case "dark":
		s.appearance = 2
	default:
		s.appearance = 0
	}
	card(c, func() {
		labeled(c, locales.Appearance(), locales.MsgFollowsTheSystemOrStaysLightOrDark())
		ui.Row(c).Gap(6).Label(locales.Appearance()).Children(func() {
			for i, choice := range []struct{ value, label string }{{"", locales.System()}, {"light", locales.Light()}, {"dark", locales.Dark()}} {
				ui.RadioBase(c.Key(choice.value), &s.appearance, i).Label(choice.label).OnClick(func() {
					if a.cfg.Appearance != choice.value {
						a.chooseAppearance(choice.value)
						a.post.Post(func() {})
					}
				}).Children(func() {
					ui.Column(c).Gap(3).AlignItems(ui.Center).Children(func() {
						appearanceThumbnail(c, choice.value, s.appearance == i)
						ui.Text(c, choice.label).FontSize(11)
					})
				})
			}
		})
	})
	a.iconThemeSettings(c)
}

func (a *App) iconThemeSettings(c *ui.Context) {
	row := func(label, detail string, selected *string, defaultValue, defaultLabel string) func() {
		return func() {
			labeled(c, label, detail)
			ui.Row(c).Gap(10).Label(label).FocusGroup(ui.Horizontal).Children(func() {
				if *selected == "" {
					defaultValue = ""
				}
				changed := func() {
					a.saveConfig()
					refreshIconThemes(a.cfg)
				}
				ui.Radio(c.Key(defaultLabel), selected, defaultValue, defaultLabel).OnChange(changed)
				ui.Radio(c.Key("xcode"), selected, "xcode", "Xcode").OnChange(changed)
			})
		}
	}
	card(c,
		row(appearanceSettingsText("productIconTheme"), appearanceSettingsText("productIconThemeHint"), &a.cfg.ProductIconTheme, "see", "See"),
		row(appearanceSettingsText("fileIconTheme"), appearanceSettingsText("fileIconThemeHint"), &a.cfg.FileIconTheme, "pierre", "Pierre"),
	)
}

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
