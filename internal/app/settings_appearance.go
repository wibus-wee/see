package app

import (
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"see/internal/config"
	"see/internal/theme"
	"see/locales"
)

type iconThemeChoice struct {
	id       string
	label    string
	platform string
	native   bool
	preview  func(*ui.Context, bool, bool)
}

var productIconThemes = []iconThemeChoice{
	{id: "see", label: "See", preview: productIconThumbnail},
	{id: "xcode", label: "Xcode", platform: "darwin", native: true, preview: productIconThumbnail},
}

var fileIconThemes = []iconThemeChoice{
	{id: "pierre", label: "Pierre", preview: fileIconThumbnail},
	{id: "xcode", label: "Xcode", platform: "darwin", native: true, preview: fileIconThumbnail},
}

func availableIconThemes(themes []iconThemeChoice, platform string) []iconThemeChoice {
	var available []iconThemeChoice
	for _, choice := range themes {
		if choice.platform == "" || choice.platform == platform {
			available = append(available, choice)
		}
	}
	return available
}

func selectedIconTheme(available []iconThemeChoice, id string) iconThemeChoice {
	for _, choice := range available {
		if choice.id == id {
			return choice
		}
	}
	return available[0]
}

func applyIconThemes(cfg *config.Config) {
	applyIconThemesForPlatform(cfg, runtime.GOOS)
}

func applyIconThemesForPlatform(cfg *config.Config, platform string) {
	icons.SystemSymbols = selectedIconTheme(availableIconThemes(productIconThemes, platform), cfg.ProductIconTheme).native
	xcodeFileIcons = selectedIconTheme(availableIconThemes(fileIconThemes, platform), cfg.FileIconTheme).native
}

func refreshIconThemes(cfg *config.Config, platform string) {
	applyIconThemesForPlatform(cfg, platform)
	for _, w := range mygo.Windows() {
		w.Invalidate()
	}
}

func appearanceSettingsText(key string) string {
	return locales.Catalog.Format(i18n.Locale(), key, nil)
}

func appearanceSearchTerms(platform string) []string {
	terms := []string{locales.System(), locales.Light(), locales.Dark(), "color theme light mode dark mode"}
	for _, group := range []struct {
		key    string
		themes []iconThemeChoice
	}{{"productIconTheme", productIconThemes}, {"fileIconTheme", fileIconThemes}} {
		available := availableIconThemes(group.themes, platform)
		if len(available) < 2 {
			continue
		}
		terms = append(terms, appearanceSettingsText(group.key))
		for _, choice := range available {
			terms = append(terms, choice.label)
			if choice.native {
				terms = append(terms, "sf symbols")
			}
		}
	}
	return terms
}

func (a *App) appearancePane(c *ui.Context) {
	a.appearancePaneForPlatform(c, runtime.GOOS)
}

func (a *App) appearancePaneForPlatform(c *ui.Context, platform string) {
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
	a.iconThemeSettings(c, platform)
}

func (a *App) iconThemeSettings(c *ui.Context, platform string) {
	var rows []func()
	addRow := func(key string, selected *string, themes []iconThemeChoice) {
		available := availableIconThemes(themes, platform)
		if len(available) < 2 {
			return
		}
		rows = append(rows, func() {
			active := selectedIconTheme(available, *selected)
			label := appearanceSettingsText(key)
			labeled(c, label, appearanceSettingsText(key+"Hint"))
			ui.Row(c).Gap(6).Label(label).FocusGroup(ui.Horizontal).Children(func() {
				for _, choice := range available {
					on := choice.id == active.id
					ui.ButtonBase(c.Key(choice.id)).Role(ui.RoleToggleButton).Label(choice.label).Checked(on).Shrink(0).
						OnClick(func() {
							if !on {
								*selected = choice.id
								a.saveConfig()
								refreshIconThemes(a.cfg, platform)
							}
						}).Children(func() {
						ui.Column(c).Gap(3).AlignItems(ui.Center).Children(func() {
							choice.preview(c, choice.native, on)
							ui.Text(c, choice.label).FontSize(11)
						})
					})
				}
			})
		})
	}
	addRow("productIconTheme", &a.cfg.ProductIconTheme, productIconThemes)
	addRow("fileIconTheme", &a.cfg.FileIconTheme, fileIconThemes)
	if len(rows) > 0 {
		card(c, rows...)
	}
}

func productIconThumbnail(c *ui.Context, native, selected bool) {
	pal := colors(c)
	themeThumbnail(c, pal.Editor, selected).Children(func() {
		ui.Row(c).FillWidth().Height(20).Gap(5).Center().Radius(3).Background(pal.Toolbar).Children(func() {
			for _, icon := range []*ui.SVG{icons.Folder, icons.SearchSolid, icons.NavGit} {
				symbolIconForTheme(c, icon, 12, pal.Text, native)
			}
		})
		ui.Box(c).FillWidth().Height(1).Background(pal.Separator)
	})
}

func fileIconThumbnail(c *ui.Context, native, selected bool) {
	pal := colors(c)
	themeThumbnail(c, pal.Sidebar, selected).Children(func() {
		for i, icon := range []string{fileIconTheme.folderOpen, fileIconTheme.fileIconOf("main.go"), fileIconTheme.fileIconOf("README.md")} {
			inset, width, tint := float32(9), float32(23-i*3), pal.Muted
			if i == 0 {
				inset, tint = 2, pal.Folder
			}
			ui.Row(c).FillWidth().Height(10).Padding(0, 0, 0, inset).Gap(4).AlignItems(ui.Center).Children(func() {
				fileGlyph(c, icon, 10, tint, native)
				ui.Box(c).Width(width).Height(2).Radius(1).Background(pal.Dim.Alpha(0.55))
			})
		}
	})
}

func themeThumbnail(c *ui.Context, background ui.Color, selected bool) ui.Element {
	edge := colors(c).Separator
	if selected {
		edge = c.Theme().Accent
	}
	return ui.Column(c).Width(66).Height(40).Radius(6).Padding(4).Background(background).Border(2, edge)
}

func appearanceThumbnail(c *ui.Context, value string, selected bool) {
	left, right := &theme.Light, &theme.Dark
	switch value {
	case "light":
		right = left
	case "dark":
		left = right
	}
	themeThumbnail(c, left.TabBar, selected).Children(func() {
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
