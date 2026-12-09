package app

import (
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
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
	preview  func(bool, bool)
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
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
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

func (a *App) appearancePane() {
	a.appearancePaneForPlatform(runtime.GOOS)
}

func (a *App) appearancePaneForPlatform(platform string) {
	s := &a.settings
	switch a.cfg.Appearance {
	case "light":
		s.appearance = 1
	case "dark":
		s.appearance = 2
	default:
		s.appearance = 0
	}
	card(func() {
		labeled(locales.Appearance(), locales.MsgFollowsTheSystemOrStaysLightOrDark())
		ui.Row().Style(style.Gap(6)).Label(locales.Appearance()).Children(func() {
			for i, choice := range []struct{ value, label string }{{"", locales.System()}, {"light", locales.Light()}, {"dark", locales.Dark()}} {
				// TODO(mygo 1.0): ui.RadioBase takes a signal in 1.0, not a pointer: keep s.appearance in a *ui.Signal and pass it
				ui.RadioBase(&s.appearance, i).Key(choice.value).Label(choice.label).OnClick(func() {
					if a.cfg.Appearance != choice.value {
						a.chooseAppearance(choice.value)
						a.post.Post(func() {})
					}
				}).Children(func() {
					ui.Column().Style(style.Gap(3), style.Align(style.Center)).Children(func() {
						appearanceThumbnail(choice.value, s.appearance == i)
						ui.Text(choice.label).Style(style.FontSize(11))
					})
				})
			}
		})
	})
	a.iconThemeSettings(platform)
}

func (a *App) iconThemeSettings(platform string) {
	var rows []func()
	addRow := func(key string, selected *string, themes []iconThemeChoice) {
		available := availableIconThemes(themes, platform)
		if len(available) < 2 {
			return
		}
		rows = append(rows, func() {
			active := selectedIconTheme(available, *selected)
			label := appearanceSettingsText(key)
			labeled(label, appearanceSettingsText(key+"Hint"))
			ui.Row().Style(style.Gap(6)).Label(label).FocusGroup(ui.Horizontal).Children(func() {
				for _, choice := range available {
					on := choice.id == active.id
					ui.ButtonBase().Key(choice.id).Role(ui.RoleToggleButton).Label(choice.label).Checked(on).Style(style.NoShrink(true)).
						OnClick(func() {
							if !on {
								*selected = choice.id
								a.saveConfig()
								refreshIconThemes(a.cfg, platform)
							}
						}).Children(func() {
						ui.Column().Style(style.Gap(3), style.Align(style.Center)).Children(func() {
							choice.preview(choice.native, on)
							ui.Text(choice.label).Style(style.FontSize(11))
						})
					})
				}
			})
		})
	}
	addRow("productIconTheme", &a.cfg.ProductIconTheme, productIconThemes)
	addRow("fileIconTheme", &a.cfg.FileIconTheme, fileIconThemes)
	if len(rows) > 0 {
		card(rows...)
	}
}

func productIconThumbnail(native, selected bool) {
	pal := colors()
	themeThumbnail(pal.Editor, selected).Children(func() {
		// TODO(mygo 1.0): .Background(pal.Toolbar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Width(style.Fill), style.Height(20), style.Gap(5), style.Align(style.Center), style.Justify(style.Center), style.Radius(3), style.Background(pal.Toolbar)).Children(func() {
			for _, icon := range []*ui.SVG{icons.Folder, icons.SearchSolid, icons.NavGit} {
				symbolIconForTheme(icon, 12, pal.Text, native)
			}
		})
		// TODO(mygo 1.0): .Background(pal.Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(pal.Separator))
	})
}

func fileIconThumbnail(native, selected bool) {
	pal := colors()
	themeThumbnail(pal.Sidebar, selected).Children(func() {
		for i, icon := range []string{fileIconTheme.folderOpen, fileIconTheme.fileIconOf("main.go"), fileIconTheme.fileIconOf("README.md")} {
			inset, width, tint := float32(9), float32(23-i*3), pal.Muted
			if i == 0 {
				inset, tint = 2, pal.Folder
			}
			ui.Row().Style(style.Width(style.Fill), style.Height(10), style.Padding(0, 0, 0, inset), style.Gap(4), style.Align(style.Center)).Children(func() {
				fileGlyph(icon, 10, tint, native)
				// TODO(mygo 1.0): .Width(width) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(pal.Dim.Alpha(0.55)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(style.Width(width), style.Height(2), style.Radius(1), style.Background(pal.Dim.Alpha(0.55)))
			})
		}
	})
}

func themeThumbnail(background style.Color, selected bool) ui.Element {
	edge := colors().Separator
	if selected {
		edge = style.Palette.Accent
	}
	// TODO(mygo 1.0): .Border(edge) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	return ui.Column().Style(style.Width(66), style.Height(40), style.Radius(6), style.Padding(4), style.Background(background), style.BorderWidth(2), style.BorderColor(edge))
}

func appearanceThumbnail(value string, selected bool) {
	left, right := &theme.Light, &theme.Dark
	switch value {
	case "light":
		right = left
	case "dark":
		left = right
	}
	themeThumbnail(left.TabBar, selected).Children(func() {
		ui.Row().Style(style.Gap(2), style.Height(7), style.Align(style.Center)).Children(func() {
			for _, col := range []style.Color{style.RGB(246, 99, 88), style.RGB(249, 192, 69), style.RGB(72, 192, 85)} {
				// TODO(mygo 1.0): .Background(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(style.Width(3), style.Height(3), style.Radius(2), style.Background(col))
			}
		})
		ui.Row().Style(style.Width(style.Fill), style.Grow(1)).Children(func() {
			// TODO(mygo 1.0): .Background(left.Sidebar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(12), style.Height(style.Fill), style.Background(left.Sidebar))
			// TODO(mygo 1.0): .Background(right.Editor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(style.Grow(1), style.Height(style.Fill), style.Background(right.Editor), style.Padding(3), style.Gap(2)).Children(func() {
				// TODO(mygo 1.0): .Background(right.Dim) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(style.Width(18), style.Height(2), style.Background(right.Dim))
				// TODO(mygo 1.0): .Background(right.Dim) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(style.Width(12), style.Height(2), style.Background(right.Dim))
			})
		})
	})
}
