package app

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"see/locales"
)

func updateText(key string) string {
	return locales.Catalog.Format(i18n.Locale(), key, nil)
}

func (u *updateWindow) open() {
	if u.window != nil {
		u.window.Focus()
		return
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:                updateText("updateWindowTitle"),
		Width:                720,
		Height:               530,
		MinWidth:             690,
		MinHeight:            440,
		TitleBarStyle:        mygo.TitleBarHidden,
		TitleBarHeight:       settingsBarHeight,
		TrafficLightPosition: &mygo.Point{X: 20, Y: (settingsBarHeight - trafficLightSize) / 2},
		Vibrancy:             mygo.VibrancySidebar,
		Content:              ui.View(u.view),
	})
	u.window = win
	win.OnClose(func(e *mygo.CloseEvent) {
		if u.installing() {
			e.PreventDefault()
		}
	})
	win.OnClosed(func() {
		u.window = nil
		u.manual = false
		if u.cancelCheck != nil {
			u.cancelCheck()
			u.cancelCheck = nil
		}
		u.schedule(false)
	})
}

func (u *updateWindow) view() {
	c := ui.Current()
	u.app.applyAppearance(c)
	c.Root().Style(style.Background(func() style.Color {
		if c.Vibrancy().Get() {
			return style.Transparent
		}
		return colors().Settings
	}))
	ui.Shortcut(ui.Cmd, ui.KeyW, func() { u.window.Close() })
	bar := c.TitleBar()
	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch)).Children(func() {
		ui.Column().Style(style.Width(164), style.NoShrink(true), style.Gap(12), style.Dynamic(func() style.Attr {
			return style.Padding(max(bar.Get().Height, settingsBarHeight)+8, 14, 14, 14)
		})).DragWindow().Children(func() {
			ui.Column().Style(style.Padding(0, 5), style.Gap(8)).Children(func() {
				ui.Image(appIcon()).Style(style.Width(56), style.Height(56)).Label(appName())
				ui.Text(appName()).Style(style.FontSize(15), style.FontWeight(style.Bold))
			})
			ui.Dynamic(func() {
				_ = c.Locale()
				if u.app.version != "" {
					u.versionCard("updateCurrentVersion", u.app.version, false)
				}
				if release := u.release.Get(); release != nil {
					u.versionCard("updateNewVersion", release.Version, true)
				}
			})
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.BorderColor(hairlineColor), style.BorderWidth(0, 0, 0, 1)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Height(func() float32 { return max(bar.Get().Height, settingsBarHeight) }), style.Align(style.Center),
				style.Dynamic(func() style.Attr { return style.Padding(0, max(16, bar.Get().Right+8), 0, 16) })).DragWindow().Children(func() {
				ui.Text(func() string {
					_ = c.Locale()
					return updateText("updateWindowTitle")
				}).Style(style.FontSize(16), style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"))
			})
			ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Padding(7, 16, 16, 16), style.Gap(12)).Children(func() {
				ui.Dynamic(func() {
					_ = c.Locale()
					u.updateHeadline(u.stage.Get())
				})
				ui.Dynamic(func() {
					locale := c.Locale()
					if release := u.release.Get(); release != nil {
						u.updateChangelog(localizedUpdateNotes(release.Notes, locale))
					} else {
						ui.Box().Style(style.Grow(1))
					}
				})
				ui.Dynamic(func() {
					_ = c.Locale()
					u.updateActions(c)
				})
			})
		})
	})
}

func (u *updateWindow) versionCard(label, version string, next bool) {
	ui.Column().Style(style.Width(style.Fill), style.Radius(8), style.Padding(8, 10), style.Gap(2),
		style.Background(func() style.Color {
			if next {
				return colors().SelectedRow
			}
			return settingsCardColor()
		})).Children(func() {
		ui.Text(updateText(label)).Style(style.FontSize(11), style.TextColor(mutedColor))
		ui.Text(version).Style(style.FontSize(13), style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"))
	})
}

func (u *updateWindow) updateHeadline(stage updateStage) {
	var title, detail string
	switch stage {
	case updateChecking:
		title = "updateChecking"
	case updateAvailable, updateDownloading, updateInstalling:
		title = "updateAvailable"
	case updateReady:
		title, detail = "updateReady", "updateReadyHint"
	case updateCurrent:
		title, detail = "updateCurrent", "updateCurrentHint"
	case updateUnavailable:
		title, detail = "updateUnavailable", "updateUnavailableHint"
	case updateCheckFailed:
		title = "updateCheckFailed"
	case updateInstallFailed:
		title = "updateInstallFailed"
	}
	ui.Column().Style(style.Gap(4)).Children(func() {
		ui.Text(updateText(title)).Style(style.FontSize(22), style.FontWeight(style.Bold))
		if detail != "" {
			ui.Text(updateText(detail)).Style(style.FontSize(13), style.TextColor(mutedColor))
		} else if stage == updateCheckFailed || stage == updateInstallFailed {
			ui.Text(u.detail).Style(style.FontSize(12), style.TextColor(mutedColor), style.MaxHeight(60), style.Overflow(style.Clip)).Selectable()
		}
	})
}

func (u *updateWindow) updateChangelog(notes string) {
	title := updateText("updateReleaseNotes")
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Gap(5)).Children(func() {
		heading(title)
		ui.ScrollView().Label(title).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Radius(10),
			style.Background(settingsCardColor)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(12, 14)).Children(func() {
				if notes == "" {
					ui.Text(updateText("updateNoReleaseNotes")).Style(style.TextColor(mutedColor))
					return
				}
				markdown.View(notes, popoverProseOptions(nil)).Style(style.Width(style.Fill))
			})
		})
	})
}

func (u *updateWindow) updateActions(c *ui.Context) {
	closeWindow := func() { u.window.Close() }
	switch stage := u.stage.Get(); stage {
	case updateAvailable:
		auto := ui.NewSignal(u.preferences.AutomaticDownloads)
		label := updateText("updateAutomaticDownloads")
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			settingsSwitch(auto, label).OnChange(func() {
				u.preferences.AutomaticDownloads = auto.Get()
				u.save()
			})
			ui.Text(label).Style(style.FontSize(12), style.TextColor(mutedColor))
		})
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Button(updateText("updateSkip")).OnClick(u.skip)
			ui.Box().Style(style.Grow(1))
			ui.Button(updateText("updateLater")).OnClick(closeWindow)
			ui.PrimaryButton(updateText("updateInstall")).OnClick(func() { u.install(true) })
		})
	case updateChecking, updateDownloading, updateInstalling:
		key := "updateChecking"
		if stage == updateDownloading {
			key = "updateDownloading"
		} else if stage == updateInstalling {
			key = "updateInstalling"
		}
		title := updateText(key)
		ui.Column().Style(style.Gap(8)).Children(func() {
			if stage != updateChecking {
				ui.Text(func() string {
					percent := u.progress.Get()
					if stage == updateDownloading && percent >= 0 {
						return locales.Catalog.Format(c.Locale(), "updateDownloadPercent", map[string]any{"percent": percent})
					}
					return title
				}).Style(style.FontSize(12), style.TextColor(mutedColor))
			}
			ui.ProgressBar(func() float64 {
				if percent := u.progress.Get(); stage == updateDownloading && percent >= 0 {
					return float64(percent) / 100
				}
				return -1
			}).Style(style.Width(style.Fill)).Label(title)
		})
	default:
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Justify(style.End)).Children(func() {
			switch stage {
			case updateReady:
				ui.Button(updateText("updateLater")).OnClick(closeWindow)
				ui.PrimaryButton(updateText("updateRelaunch")).OnClick(u.relaunch)
			case updateCheckFailed, updateInstallFailed:
				ui.Button(updateText("updateClose")).OnClick(closeWindow)
				ui.PrimaryButton(updateText("updateRetry")).OnClick(func() {
					if stage == updateCheckFailed {
						u.check(true)
					} else {
						u.install(true)
					}
				})
			default:
				ui.PrimaryButton(updateText("updateClose")).OnClick(closeWindow)
			}
		})
	}
}
