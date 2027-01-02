package app

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"see/internal/theme"
	"see/internal/updater"
	"see/locales"
)

// whatsNewReleasesURL is where the What's New view sends a build that
// ships no local changelog section to read.
const whatsNewReleasesURL = "https://github.com/wibus-wee/see/releases"

// whatsNewNotes is the sanitized release notes this build can show: the
// upgrade slice prepared at startup when there is one, otherwise the
// changelog section of the running version (a canary build reads its base
// release's section). Empty means no local notes are available.
func (a *App) whatsNewNotes() string {
	if notes := strings.TrimSpace(a.release.whatsNewNotes); notes != "" {
		return notes
	}
	notes := updater.SanitizeReleaseNotes(updater.SliceChangelog(loadLocalChangelog(), "", a.version))
	if notes != "" {
		a.release.whatsNewNotes = notes
	}
	return notes
}

// whatsNewVisible is the What's New overlay's visibility, shared by the
// app menu and the post-update notice so both open the same view.
func (a *App) whatsNewVisible() *ui.Signal[bool] {
	if a.release.whatsNewOpen == nil {
		a.release.whatsNewOpen = ui.NewSignal(false)
	}
	return a.release.whatsNewOpen
}

// showWhatsNew opens the readable What's New overlay for this build,
// loading the local changelog section when startup did not prepare one.
func (a *App) showWhatsNew() {
	a.whatsNewNotes()
	a.whatsNewVisible().Set(true)
}

// closeWhatsNew closes the What's New overlay.
func (a *App) closeWhatsNew() {
	a.whatsNewVisible().Set(false)
}

// openWhatsNewFromMenu opens What's New from the app menu or a toast
// action.
func (a *App) openWhatsNewFromMenu() {
	a.showWhatsNew()
}

// whatsNewPanel mounts the What's New overlay while its signal is set.
func (a *App) whatsNewPanel() {
	ui.Show(a.whatsNewVisible().Get, a.whatsNewOverlay)
}

func (a *App) whatsNewVersion() string {
	if v := strings.TrimSpace(a.version); v != "" {
		return v
	}
	return "dev"
}

func (a *App) whatsNewSubtitle() string {
	if notice := strings.TrimSpace(a.release.whatsNewNotice); notice != "" {
		return notice
	}
	return locales.MsgVersion() + a.whatsNewVersion()
}

func whatsNewMarkdownOptions() *markdown.Options {
	p := colors()
	var headings [6]markdown.HeadingStyle
	headings[0] = markdown.HeadingStyle{Size: 1.4, Weight: 700, Color: p.Text, Top: 1.6, Bottom: 0.6, Rule: true}
	headings[1] = markdown.HeadingStyle{Size: 1.28, Weight: 700, Color: p.Text, Top: 1.75, Bottom: 0.6, Rule: true}
	headings[2] = markdown.HeadingStyle{Size: 0.92, Weight: 600, Color: p.Muted, Top: 1.0, Bottom: 0.35}
	return &markdown.Options{
		WrapCode: true,
		Theme: &markdown.Theme{
			FontSize:          13,
			LineHeight:        1.56,
			Text:              p.Text,
			Muted:             p.Muted,
			CodeBackground:    p.Pill,
			CodeSize:          0.88,
			InlineCodePadding: 0.24,
			BlockSpacing:      0.65,
			ItemSpacing:       0.5,
			ListIndent:        1.4,
			Headings:          headings,
			Rule:              p.Hairline,
			CodeBlockBorder:   p.Hairline,
			TableBorder:       p.Hairline,
		},
	}
}

// whatsNewOverlay is the in-app reader for the release notes: the same
// sanitized Markdown the changelog holds, scrolled on an opaque sheet that
// closes on Escape, its close button or a click outside it. A build without
// local notes says so and offers the releases page instead of showing nothing.
func (a *App) whatsNewOverlay() {
	c := ui.Current()
	p := colors()
	notes := a.whatsNewNotes()
	close := a.closeWhatsNew

	backdropColor := s.LightDark(s.RGBA(0, 0, 0, 0.24), s.RGBA(0, 0, 0, 0.48))
	bodyBg := s.LightDark(theme.Light.Popover, theme.Dark.TabBar)
	chromeBg := s.LightDark(theme.Light.WelcomeLeft, theme.Dark.Sidebar)
	edgeColor := s.LightDark(s.RGBA(0, 0, 0, 0.12), s.RGBA(0xff, 0xff, 0xff, 0.12))
	sheetShadow := func() s.Attr {
		near, far := s.RGBA(0, 0, 0, 0.08), s.RGBA(0, 0, 0, 0.22)
		if c.Theme().Dark {
			near, far = s.RGBA(0, 0, 0, 0.34), s.RGBA(0, 0, 0, 0.58)
		}
		return s.Shadow(
			s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: near},
			s.BoxShadow{X: 0, Y: 24, Blur: 56, Color: far},
		)
	}

	ui.Overlay(func() {
		backdrop := ui.Column().Key("whats-new-backdrop").Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
			s.Align(s.Center), s.Justify(s.Center), s.Padding(24),
			s.Background(backdropColor),
		).Modal()
		backdrop.OverlayShortcut(0, ui.KeyEscape, close)
		backdrop.OnClick(close)
		backdrop.Children(func() {
			panel := ui.Column().Key("whats-new-dialog").Focusable().Role(ui.RoleDialog).Label(locales.WhatsNewTitle()).
				Style(
					s.Width(680), s.MaxWidth(s.Percent(100)), s.MaxHeight(s.Percent(86)),
					s.Radius(12), s.Padding(0), s.Overflow(s.Clip),
					s.Background(bodyBg), s.BorderWidth(1), s.BorderColor(edgeColor), s.Dynamic(sheetShadow),
				)
			panel.OnClick(func() {}) // clicks on the panel stay on it
			panel.OnShortcut(0, ui.KeyEscape, close)
			panel.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Padding(16, 20), s.Gap(12), s.Align(s.Center), s.Background(chromeBg)).Children(func() {
					ui.Image(appIcon()).Style(s.Width(36), s.Height(36), s.NoShrink(true))
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(locales.WhatsNewTitle()).Style(s.FontSize(15), s.FontWeight(600), s.TextColor(p.Text), s.SingleLine(true))
						ui.Text(a.whatsNewSubtitle()).Style(s.FontSize(12), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"))
					})
					closeBtn := ui.ButtonBase().Key("whats-new-close").Label(locales.Close()).Tooltip(locales.Close()).
						Style(s.Width(28), s.Height(28), s.Radius(6), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), pressBackground(pillColor)).KeepFocus()
					closeBtn.Children(func() {
						symbolIcon(icons.Close, 13, p.Muted)
					})
					closeBtn.OnClick(close)
				})
				ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(p.Hairline))
				ui.Show(func() bool { return notes == "" }, func() {
					ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Padding(40, 24), s.Gap(12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						ui.Text(locales.WhatsNewUnavailable()).Style(s.FontSize(13), s.TextColor(p.Muted), s.TextAlign(s.Center))
						ui.Button(locales.WhatsNewOpenReleases()).AutoFocus().OnClick(func() {
							a.closeWhatsNew()
							c.OpenURL(whatsNewReleasesURL)
						})
					})
				}, func() {
					scroll := ui.ScrollView().Key("whats-new").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Focusable().AutoFocus()
					scroll.OnShortcut(0, ui.KeyEscape, close)
					scroll.Children(func() {
						ui.Column().Style(s.Padding(20, 24, 24, 24), s.Width(s.Fill)).Children(func() {
							markdown.View(notes, whatsNewMarkdownOptions()).Style(s.Width(s.Fill))
						})
					})
					ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(p.Hairline))
					ui.Row().Style(s.Width(s.Fill), s.Padding(10, 20), s.Align(s.Center), s.Justify(s.End), s.Background(chromeBg)).Children(func() {
						releasesBtn := ui.ButtonBase().Key("whats-new-releases").Label(locales.WhatsNewOpenReleases()).Tooltip(whatsNewReleasesURL).
							Style(s.Padding(6, 8, 6, 10), s.Gap(6), s.Radius(6), s.Align(s.Center), s.Cursor(s.CursorPointer), pressBackground(pillColor)).KeepFocus()
						releasesBtn.Children(func() {
							ui.Text(locales.WhatsNewOpenReleases()).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(p.Muted), s.SingleLine(true))
							symbolIcon(icons.External, 12, p.Muted)
						})
						releasesBtn.OnClick(func() {
							c.OpenURL(whatsNewReleasesURL)
						})
					})
				})
			})
		})
	})
}
