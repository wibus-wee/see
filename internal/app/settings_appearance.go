package app

import (
	"path/filepath"
	"runtime"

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

// nativeProductIcons and nativeFileIcons are the icon themes drawing now,
// shared by every window so a settings change repaints the icons reading them.
var nativeProductIcons = ui.NewSignal(false)
var nativeFileIcons = ui.NewSignal(false)

func applyIconThemesForPlatform(cfg *config.Config, platform string) {
	nativeProductIcons.Set(selectedIconTheme(availableIconThemes(productIconThemes, platform), cfg.ProductIconTheme).native)
	nativeFileIcons.Set(selectedIconTheme(availableIconThemes(fileIconThemes, platform), cfg.FileIconTheme).native)
}

func refreshIconThemes(cfg *config.Config, platform string) {
	applyIconThemesForPlatform(cfg, platform)
}

func appearanceSettingsText(key string) string {
	return locales.Catalog.Format(i18n.Locale(), key, nil)
}

func appearanceSearchTerms(platform string) []string {
	terms := []string{locales.System(), locales.Light(), locales.Dark(), "color theme light mode dark mode"}
	for _, key := range []string{"sidebarDensity", "sidebarDensityXcode", "sidebarDensityVSCode", "sidebarDensityCustom", "sidebarDensityFontSize", "sidebarDensityRowHeight"} {
		terms = append(terms, appearanceSettingsText(key))
	}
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
	appearance := ui.NewSignal(a.cfg.Appearance)
	card(func() {
		labeled(locales.Appearance(), locales.MsgFollowsTheSystemOrStaysLightOrDark())
		ui.Row().Style(style.Gap(6)).Label(locales.Appearance()).Children(func() {
			for _, choice := range []struct{ value, label string }{{"", locales.System()}, {"light", locales.Light()}, {"dark", locales.Dark()}} {
				ui.RadioBase(appearance, choice.value).Key(choice.value).Label(choice.label).OnChange(func() {
					if a.cfg.Appearance != choice.value {
						a.chooseAppearance(choice.value)
						a.post.Post(func() {})
					}
				}).Children(func() {
					ui.Column().Style(style.Gap(3), style.Align(style.Center)).Children(func() {
						appearanceThumbnail(choice.value, func() bool { return appearance.Get() == choice.value })
						ui.Text(choice.label).Style(style.FontSize(11))
					})
				})
			}
		})
	})
	a.iconThemeSettings(platform)
	a.sidebarDensitySettings()
	a.colorThemeSettings()
}

func (a *App) colorThemeSettings() {
	rev := ui.NewSignal(0)
	card(
		func() {
			labeled(locales.ColorTheme(), locales.ColorThemeHint())
			ui.Dynamic(func() {
				rev.Get()
				if a.themeRev != nil {
					a.themeRev.Get()
				}
				themes := a.availableCustomThemes()
				ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
					ui.Button(locales.ColorThemeBuiltin()).OnClick(func() {
						a.selectCustomTheme("")
						rev.Set(rev.Peek() + 1)
					})
					for _, th := range themes {
						th := th
						ui.Button(th.Raw.Name).OnClick(func() {
							a.selectCustomTheme(th.ID)
							rev.Set(rev.Peek() + 1)
						})
					}
				})
			})
		},
		func() {
			ui.Row().Style(style.Gap(8)).Children(func() {
				ui.Button(locales.ColorThemeFork()).OnClick(func() {
					dark := a.theme != nil && a.theme.Dark
					dst, err := theme.ForkThemeDraft(dark, "Custom Theme", a.themesDir())
					if err != nil {
						a.fail(err.Error())
						return
					}
					a.openFile(dst, nil)
					a.host.FocusWorkspace()
				})
				ui.Button(locales.ColorThemeImport()).OnClick(func() {
					pick := a.host.PickFile
					a.safeGo("app/settings_appearance/colorThemeSettings", func() {
						p, err := pick()
						a.post.Post(func() {
							if err != nil || p == "" {
								return
							}
							ct, err := theme.ImportThirdPartyTheme(p, filepath.Dir(p))
							if err != nil {
								a.fail(err.Error())
								return
							}
							a.previewTheme = ct
							bumpGitView(a.themeRev)
							rev.Set(rev.Peek() + 1)
						})
					})
				})
			})
		},
		func() {
			ui.Show(func() bool {
				rev.Get()
				return a.previewTheme != nil
			}, func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text(func() string {
						if a.previewTheme == nil {
							return ""
						}
						return locales.ColorThemePreviewBanner(a.previewTheme.Raw.Name)
					}).Style(style.FontSize(12), style.TextColor(mutedColor))
					ui.Button(locales.ColorThemeApplyPreview()).OnClick(func() {
						if a.previewTheme == nil {
							return
						}
						if _, err := theme.SaveTheme(a.themesDir(), a.previewTheme); err != nil {
							a.fail(err.Error())
							return
						}
						id := a.previewTheme.ID
						a.previewTheme = nil
						a.selectCustomTheme(id)
						rev.Set(rev.Peek() + 1)
					})
					ui.Button(locales.Cancel()).OnClick(func() {
						a.previewTheme = nil
						bumpGitView(a.themeRev)
						rev.Set(rev.Peek() + 1)
					})
				})
			})
		},
	)
}

func (a *App) selectCustomTheme(id string) {
	a.cfg.ColorTheme = id
	a.previewTheme = nil
	a.reloadActiveTheme()
	a.settingsChanged()
}

func (a *App) iconThemeSettings(platform string) {
	var rows []func()
	addRow := func(key string, selected *string, themes []iconThemeChoice) {
		available := availableIconThemes(themes, platform)
		if len(available) < 2 {
			return
		}
		rows = append(rows, func() {
			active := ui.NewSignal(selectedIconTheme(available, *selected).id)
			label := appearanceSettingsText(key)
			labeled(label, appearanceSettingsText(key+"Hint"))
			ui.Row().Style(style.Gap(6)).Label(label).FocusGroup(ui.Horizontal).Children(func() {
				for _, choice := range available {
					on := func() bool { return choice.id == active.Get() }
					ui.ButtonBase().Key(choice.id).Role(ui.RoleToggleButton).Label(choice.label).Checked(on).Style(style.NoShrink(true)).
						OnClick(func() {
							if !on() {
								*selected = choice.id
								active.Set(choice.id)
								a.saveConfig()
								refreshIconThemes(a.cfg, platform)
							}
						}).Children(func() {
						ui.Column().Style(style.Gap(3), style.Align(style.Center)).Children(func() {
							ui.Dynamic(func() { choice.preview(choice.native, on()) })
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
	themeThumbnail(pal.Editor, func() bool { return selected }).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Height(20), style.Gap(5), style.Align(style.Center), style.Justify(style.Center), style.Radius(3), style.Background(pal.Toolbar)).Children(func() {
			for _, icon := range []*ui.SVG{icons.Folder, icons.SearchSolid, icons.NavGit} {
				symbolIconForTheme(icon, 12, pal.Text, native)
			}
		})
		ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(pal.Separator))
	})
}

func fileIconThumbnail(native, selected bool) {
	pal := colors()
	themeThumbnail(pal.Sidebar, func() bool { return selected }).Children(func() {
		for i, icon := range []string{fileIconTheme.folderOpen, fileIconTheme.fileIconOf("main.go"), fileIconTheme.fileIconOf("README.md")} {
			inset, width, tint := float32(9), float32(23-i*3), pal.Muted
			if i == 0 {
				inset, tint = 2, pal.Folder
			}
			ui.Row().Style(style.Width(style.Fill), style.Height(10), style.Padding(0, 0, 0, inset), style.Gap(4), style.Align(style.Center)).Children(func() {
				fileGlyphForTheme(icon, 10, tint, native)
				ui.Box().Style(style.Width(width), style.Height(2), style.Radius(1), style.Background(pal.Dim.Alpha(0.55)))
			})
		}
	})
}

func themeThumbnail(background style.Color, selected func() bool) ui.Element {
	return ui.Column().Style(style.Width(66), style.Height(40), style.Radius(6), style.Padding(4), style.Background(background), style.BorderWidth(2), style.BorderColor(func() style.Color {
		if selected() {
			return style.Palette.Accent
		}
		return separatorColor()
	}))
}

func appearanceThumbnail(value string, selected func() bool) {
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
				ui.Box().Style(style.Width(3), style.Height(3), style.Radius(2), style.Background(col))
			}
		})
		ui.Row().Style(style.Width(style.Fill), style.Grow(1)).Children(func() {
			ui.Box().Style(style.Width(12), style.Height(style.Fill), style.Background(left.Sidebar))
			ui.Column().Style(style.Grow(1), style.Height(style.Fill), style.Background(right.Editor), style.Padding(3), style.Gap(2)).Children(func() {
				ui.Box().Style(style.Width(18), style.Height(2), style.Background(right.Dim))
				ui.Box().Style(style.Width(12), style.Height(2), style.Background(right.Dim))
			})
		})
	})
}
