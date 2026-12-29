package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/assets"
	"see/locales"
)

func (a *App) aboutPane() {
	ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0)).Children(func() {
		ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(0, 16, 96, 16), style.Gap(10)).Children(func() {
				a.aboutPaneBody()
			})
		})
		aboutSignatureFooter()
	})
}

func (a *App) aboutPaneBody() {
	ui.Column().Style(style.Width(style.Fill), style.Padding(24, 0), style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.Image(appIcon()).Style(style.Width(96), style.Height(96))
		ui.Text(appName()).Style(style.FontSize(20), style.FontWeight(style.Bold))
		ui.Text(a.versionLabel()).Style(style.TextColor(mutedColor))
		ui.Text(locales.MsgFastFocusedReadingOfSourceCodeDrawnNatively()).Style(style.FontSize(12), style.TextColor(mutedColor))
	})
	if a.root != "" {
		card(func() { labeled(locales.MsgFolderOpen(), tildePath(a.root)) })
	}
}

func aboutSignatureFooter() {
	ui.Column().Style(
		style.Position(style.Absolute),
		style.Left(0),
		style.Right(0),
		style.Bottom(22),
		style.Gap(12),
		style.Align(style.Center),
	).PassThrough(true).Children(func() {
		ui.Box().
			Label("wibus").
			Role(ui.RoleImage).
			Style(style.Width(74), style.Height(23), style.NoShrink(true)).
			Draw(func(p *ui.Painter, r ui.Rect) {
				p.Icon(assets.WibusSignature, r, colors().Muted)
			})
		ui.Text(locales.AboutAttribution()).Style(style.FontSize(10.5), style.TextColor(mutedColor), style.TextAlign(style.Center))
	})
}
