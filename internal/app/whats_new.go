package app

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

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

// whatsNewOverlay is the in-app reader for the release notes: the same
// sanitized Markdown the changelog holds, scrolled in a panel that closes
// on Escape, its close button or a click outside it. A build without local
// notes says so and offers the releases page instead of showing nothing.
func (a *App) whatsNewOverlay() {
	c := ui.Current()
	notes := a.whatsNewNotes()
	close := a.closeWhatsNew
	ui.Overlay(func() {
		near, far := s.RGBA(0, 0, 0, 0.10), s.RGBA(0, 0, 0, 0.24)
		if ui.Untrack(c.Theme).Dark {
			near, far = s.RGBA(0, 0, 0, 0.32), s.RGBA(0, 0, 0, 0.52)
		}
		backdrop := ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Align(s.Center), s.Justify(s.Center), s.Background(s.RGBA(0, 0, 0, 0.18)))
		backdrop.OnClick(close)
		backdrop.Children(func() {
			panel := ui.Column().Focusable().Role(ui.RoleDialog).Label(locales.WhatsNewTitle()).
				Style(s.Width(720), s.MaxWidth(s.Percent(92)), s.MaxHeight(s.Percent(84)), s.Radius(12), s.Padding(0), s.BorderWidth(1), s.BorderColor(func() s.Color { return colors().PopoverEdge }),
					s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: near}, s.BoxShadow{X: 0, Y: 18, Blur: 44, Spread: 0, Color: far})).
				Material(popoverGlass())
			panel.OnClick(func() {}) // clicks on the panel stay on it
			panel.OnShortcut(0, ui.KeyEscape, close)
			panel.Children(func() {
				ui.Row().Style(s.Padding(13, 16, 11, 16), s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(locales.WhatsNewTitle()).Style(s.FontSize(15), s.FontWeight(600), s.TextColor(func() s.Color { return colors().Text }), s.SingleLine(true))
						ui.Text(locales.MsgVersion()+a.whatsNewVersion()).Style(s.FontSize(12), s.TextColor(func() s.Color { return colors().Muted }), s.SingleLine(true))
					})
					closeBtn := ui.ButtonBase().Key("whats-new-close").Label(locales.Close()).Tooltip(locales.Close()).
						Style(s.Width(26), s.Height(26), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).KeepFocus()
					closeBtn.Children(func() {
						symbolIcon(icons.Close, 12, colors().Text)
					})
					closeBtn.OnClick(close)
				})
				ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(func() s.Color { return separatorColor() }))
				ui.Show(func() bool { return notes == "" }, func() {
					ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Padding(32, 24), s.Gap(12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						ui.Text(locales.WhatsNewUnavailable()).Style(s.FontSize(13), s.TextColor(func() s.Color { return colors().Muted }), s.TextAlign(s.Center))
						ui.Button(locales.WhatsNewOpenReleases()).OnClick(func() {
							a.closeWhatsNew()
							c.OpenURL(whatsNewReleasesURL)
						})
					})
				}, func() {
					scroll := ui.ScrollView().Key("whats-new").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Focusable().AutoFocus()
					scroll.OnShortcut(0, ui.KeyEscape, close)
					scroll.Children(func() {
						ui.Column().Style(s.Padding(16, 20), s.Width(s.Fill)).Children(func() {
							markdown.View(notes, &markdown.Options{}).Style(s.Width(s.Fill))
						})
					})
				})
			})
		})
	})
}
