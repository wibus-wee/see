package app

import (
	"see/locales"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) fontPreview(terminal bool) {
	family := func() string {
		family := a.settingsFontFamily(terminal)
		if family == "" {
			return "monospace"
		}
		return family
	}
	size := func() float32 {
		a.settings.readFontRevision()
		if terminal {
			return float32(a.cfg.TerminalFontSize())
		}
		return float32(a.cfg.EditorFontSize())
	}
	ui.Column().Style(style.Width(style.Fill), style.Padding(12, 14), style.Gap(2), style.Radius(10), style.Background(settingsCardColor), style.BorderWidth(1), style.BorderColor(separatorColor)).Children(func() {
		if terminal {
			ui.Text("~/project $ go test ./...").Style(style.Font(family), style.FontSize(size), style.SingleLine(true))
			ui.Text("ok    example/project    0.24s").Style(style.Font(family), style.FontSize(size), style.TextColor(mutedColor), style.SingleLine(true))
		} else {
			ui.Text("func main() {").Style(style.Font(family), style.FontSize(size), style.SingleLine(true))
			ui.Text("    fmt.Println(\"Hello, world!\")").Style(style.Font(family), style.FontSize(size), style.TextColor(mutedColor), style.SingleLine(true))
			ui.Text("}").Style(style.Font(family), style.FontSize(size), style.SingleLine(true))
		}
	})
}

func (s *settingsState) readFontRevision() {
	if s.fontRevision != nil {
		s.fontRevision.Get()
	}
}

func (s *settingsState) updateFontPreview() {
	if s.fontRevision != nil {
		s.fontRevision.Update(func(revision uint64) uint64 { return revision + 1 })
	}
}

func (a *App) settingsFontFamily(terminal bool) string {
	a.settings.readFontRevision()
	if terminal {
		return a.cfg.TermFontFamily
	}
	return a.cfg.FontFamily
}

func (a *App) fontPicker(terminal bool) {
	labeled(locales.MsgFontFamily(), locales.MsgChooseAFontForCodeAndText())
	ui.Text(func() string {
		if family := a.settingsFontFamily(terminal); family != "" {
			return family
		}
		return "System Monospace"
	}).Style(style.TextColor(mutedColor), style.SingleLine(true), style.Shrink(1))
	button := ui.Button(locales.MsgChoose()).Label(locales.MsgChooseFont())
	button.OnClick(func() {
		a.host.OpenFontPopover(button.Bounds(), terminal)
	})
}

func (a *App) fontPopover(terminal bool) {
	c := ui.Current()
	a.applyAppearance(c)
	s := &a.settings
	// The popover is a window of its own: a setting that fails to save
	// while it is up reports here, as it would in the settings window.
	a.feedbackView()
	c.Root().Style(style.Background(func() style.Color {
		if c.Vibrancy().Get() {
			return style.Transparent
		}
		return colors().Popover
	}))
	families := ui.NewSignalFunc(s.fontFamilies, nil)
	loading := ui.NewSignal(s.fontFamilies == nil)
	if s.fontFamilies == nil {
		a.safeGo("app/font_settings/fontPopover", func() {
			list := ui.FontFamilies()
			c.Post(func() {
				s.fontFamilies = list
				families.Set(list)
				loading.Set(false)
			})
		})
	}
	query := ui.NewSignal(s.fontQuery)
	filter := ui.NewSignal(s.fontFilter)
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(8), style.Gap(6)).Children(func() {
		ui.SearchField(query).Placeholder(locales.MsgSearchFonts2()).Label(locales.MsgSearchFonts()).Style(style.Width(style.Fill)).AutoFocus()
		ui.Segmented(filter, locales.MsgMonospaced(), locales.MsgAllFonts()).Label(locales.MsgFontFilter()).Style(style.Width(style.Fill)).
			OnChange(func() { s.fontFilter = filter.Get() })
		ui.ScrollView().Style(style.Width(style.Fill), style.Grow(1)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(1)).Children(func() {
				ui.Dynamic(func() {
					if loading.Get() {
						ui.Text(locales.MsgLoadingFonts()).Style(style.TextColor(mutedColor), style.Padding(8))
						return
					}
					query := strings.ToLower(strings.TrimSpace(query.Get()))
					family := a.settingsFontFamily(terminal)
					count := 0
					if query == "" {
						a.fontOption("", "System Monospace", family == "", terminal)
						count++
					}
					monospaced := filter.Get() == 0
					for _, f := range families.Get() {
						if monospaced && !f.Monospaced || !strings.Contains(strings.ToLower(f.Name), query) {
							continue
						}
						a.fontOption(f.Name, f.Name, family == f.Name, terminal)
						count++
					}
					if count == 0 {
						ui.Text(locales.MsgNoFontsFound()).Style(style.TextColor(mutedColor), style.Padding(8))
					}
				})
			})
		})
	})
}

func (a *App) fontOption(family, label string, selected, terminal bool) {
	row := ui.ButtonBase().Key("font:"+family).Label(label).Style(style.Width(style.Fill), style.Padding(7, 10), style.Radius(8))
	if selected {
		row.Style(style.Background(style.Palette.Accent))
	} else {
		row.Style(hoverBackground(pillColor))
	}
	row.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
			col := colors().Text
			if selected {
				col = style.RGB(255, 255, 255)
			}
			ui.Text(label).Style(style.Grow(1), style.SingleLine(true), style.TextColor(col))
			if selected {
				symbolIcon(icons.Check, 12, col)
			}
		})
	})
	row.OnClick(func() {
		if terminal {
			a.cfg.TermFontFamily = family
			a.applyTerminalPrefs()
		} else {
			a.cfg.FontFamily = family
			a.applyEditorPrefsAll()
		}
		a.settings.fontOpen = false
		a.settings.updateFontPreview()
		a.settingsChanged()
		a.host.CloseFontPopover()
	})
}
