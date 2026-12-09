package app

import (
	"see/locales"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) fontPreview(terminal bool) {
	family, size := a.cfg.FontFamily, a.cfg.EditorFontSize()
	if terminal {
		family, size = a.cfg.TermFontFamily, a.cfg.TerminalFontSize()
	}
	if family == "" {
		family = "monospace"
	}
	// TODO(mygo 1.0): .Background(colors().SettingsCard) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Width(style.Fill), style.Padding(12, 14), style.Gap(2), style.Radius(10), style.Background(colors().SettingsCard), style.BorderWidth(1), style.BorderColor(colors().Separator)).Children(func() {
		if terminal {
			// TODO(mygo 1.0): .Font(family) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Font(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .FontSize(float32(size)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("~/project $ go test ./...").Style(style.Font(family), style.FontSize(float32(size)), style.SingleLine(true))
			// TODO(mygo 1.0): .Font(family) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Font(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .FontSize(float32(size)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("ok    example/project    0.24s").Style(style.Font(family), style.FontSize(float32(size)), style.TextColor(colors().Muted), style.SingleLine(true))
		} else {
			// TODO(mygo 1.0): .Font(family) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Font(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .FontSize(float32(size)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("func main() {").Style(style.Font(family), style.FontSize(float32(size)), style.SingleLine(true))
			// TODO(mygo 1.0): .Font(family) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Font(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .FontSize(float32(size)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("    fmt.Println(\"Hello, world!\")").Style(style.Font(family), style.FontSize(float32(size)), style.TextColor(colors().Muted), style.SingleLine(true))
			// TODO(mygo 1.0): .Font(family) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Font(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .FontSize(float32(size)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("}").Style(style.Font(family), style.FontSize(float32(size)), style.SingleLine(true))
		}
	})
}

func (a *App) fontPicker(terminal bool) {
	s := &a.settings
	family := a.cfg.FontFamily
	if terminal {
		family = a.cfg.TermFontFamily
	}
	label := family
	if label == "" {
		label = "System Monospace"
	}
	labeled(locales.MsgFontFamily(), locales.MsgChooseAFontForCodeAndText())
	// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(label).Style(style.TextColor(colors().Muted), style.SingleLine(true), style.Shrink(1))
	// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
	button := ui.Button(locales.MsgChoose()).Label(locales.MsgChooseFont()).Bind(&s.fontButton)
	button.OnClick(func() {
		a.host.OpenFontPopover(s.fontButton.Bounds(), terminal)
	})
}

func (a *App) fontPopover(terminal bool) {
	c := ui.Current()
	a.applyAppearance()
	c.SetTheme(a.theme)
	s := &a.settings
	// The popover is a window of its own: a setting that fails to save
	// while it is up reports here, as it would in the settings window.
	a.feedbackView()
	// TODO(mygo 1.0): c.Vibrancy() returns a ui.Reader[bool] in 1.0: read it with Get in a binding to follow it
	if c.Vibrancy() {
		c.Root().Style(style.Background(style.Transparent))
	} else {
		// TODO(mygo 1.0): .Background(colors().Popover) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		c.Root().Style(style.Background(colors().Popover))
	}
	// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
	services := c.Services()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if s.fontFamilies == nil && s.fontLoading == nil {
		s.fontLoading = make(chan []ui.FontFamily, 1)
		ch := s.fontLoading
		go func() { ch <- ui.FontFamilies(); services.Invalidate() }()
	}
	if s.fontLoading != nil {
		select {
		case families := <-s.fontLoading:
			s.fontFamilies = families
			s.fontLoading = nil
		default:
		}
	}
	family := a.cfg.FontFamily
	if terminal {
		family = a.cfg.TermFontFamily
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(8), style.Gap(6)).Children(func() {
		// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep s.fontQuery in a *ui.Signal and pass it
		ui.SearchField(&s.fontQuery).Placeholder(locales.MsgSearchFonts2()).Label(locales.MsgSearchFonts()).Style(style.Width(style.Fill)).AutoFocus()
		// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep s.fontFilter in a *ui.Signal and pass it
		ui.Segmented(&s.fontFilter, locales.MsgMonospaced(), locales.MsgAllFonts()).Label(locales.MsgFontFilter()).Style(style.Width(style.Fill))
		ui.ScrollView().Style(style.Width(style.Fill), style.Grow(1)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(1)).Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if s.fontLoading != nil {
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.MsgLoadingFonts()).Style(style.TextColor(colors().Muted), style.Padding(8))
					return
				}
				query := strings.ToLower(strings.TrimSpace(s.fontQuery))
				count := 0
				if query == "" {
					a.fontOption("", "System Monospace", family == "", terminal)
					count++
				}
				for _, f := range s.fontFamilies {
					if s.fontFilter == 0 && !f.Monospaced || !strings.Contains(strings.ToLower(f.Name), query) {
						continue
					}
					a.fontOption(f.Name, f.Name, family == f.Name, terminal)
					count++
				}
				if count == 0 {
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.MsgNoFontsFound()).Style(style.TextColor(colors().Muted), style.Padding(8))
				}
			})
		})
	})
}

func (a *App) fontOption(family, label string, selected, terminal bool) {
	row := ui.ButtonBase().Key("font:"+family).Label(label).Style(style.Width(style.Fill), style.Padding(7, 10), style.Radius(8))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if selected {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(style.Palette.Accent)
	} else if row.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(colors().Pill)
	}
	row.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
			col := colors().Text
			if selected {
				col = style.RGB(255, 255, 255)
			}
			// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
		a.settingsChanged()
		a.host.CloseFontPopover()
	})
}
