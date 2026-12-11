package app

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"see/locales"
)

const updateBarHeight = 46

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
		Width:                560,
		Height:               480,
		DisableResize:        true,
		DisableMinimize:      true,
		DisableMaximize:      true,
		TitleBarStyle:        mygo.TitleBarHidden,
		TitleBarHeight:       updateBarHeight,
		TrafficLightPosition: &mygo.Point{X: 20, Y: (updateBarHeight - trafficLightSize) / 2},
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
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Height(func() float32 { return max(bar.Get().Height, updateBarHeight) }), style.NoShrink(true),
			style.Align(style.Center), style.Dynamic(func() style.Attr {
				return style.Padding(0, max(16, max(bar.Get().Left, bar.Get().Right)+8))
			})).DragWindow().Children(func() {
			ui.Text(func() string {
				_ = c.Locale()
				return updateText("updateWindowTitle")
			}).Style(style.Width(style.Fill), style.TextAlign(style.Center), style.FontSize(14), style.FontWeight(style.Semibold), style.SingleLine(true), style.Ellipsis("…"))
		})
		ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Padding(4, 16, 16, 16), style.Gap(10)).Children(func() {
			ui.Dynamic(func() {
				_ = c.Locale()
				u.updateSummary(u.stage.Get(), u.release.Get())
			})
			ui.Dynamic(func() {
				_ = c.Locale()
				if release := u.release.Get(); release != nil {
					u.updateChangelog(updateNoteAttribution.ReplaceAllString(localizedUpdateNotes(release.Notes, i18n.Locale()), "${1}${2}"))
				}
			})
			ui.Dynamic(func() {
				_ = c.Locale()
				u.updateOptions(u.stage.Get())
			})
		})
	})
}

func (u *updateWindow) updateSummary(stage updateStage, release *mygo.Update) {
	title, detail := u.updateStatus(stage, release)
	card(func() {
		ui.Image(appIcon()).Style(style.Width(48), style.Height(48), style.NoShrink(true)).Label(appName())
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(title).Style(style.FontSize(15), style.FontWeight(style.Semibold))
			if detail != "" {
				ui.Text(detail).Style(style.FontSize(12), style.TextColor(mutedColor), style.MaxHeight(60), style.Overflow(style.Clip)).Selectable()
			}
		})
		u.updatePrimaryAction(stage)
	})
}

func (u *updateWindow) updateStatus(stage updateStage, release *mygo.Update) (string, string) {
	switch stage {
	case updateChecking:
		return updateText("updateChecking"), ""
	case updateAvailable, updateDownloading, updateInstalling:
		detail := ""
		if u.app.version != "" {
			detail = locales.Catalog.Format(i18n.Locale(), "updateCurrentVersion", map[string]any{"version": u.app.version})
		}
		if release != nil {
			return appName() + " " + release.Version, detail
		}
		return appName(), detail
	case updateReady:
		return updateText("updateReady"), updateText("updateReadyHint")
	case updateCurrent:
		return updateText("updateCurrent"), updateText("updateCurrentHint")
	case updateUnavailable:
		return updateText("updateUnavailable"), updateText("updateUnavailableHint")
	case updateCheckFailed:
		return updateText("updateCheckFailed"), u.detail
	case updateInstallFailed:
		return updateText("updateInstallFailed"), u.detail
	}
	return "", ""
}

func (u *updateWindow) updateChangelog(notes string) {
	title := updateText("updateReleaseNotes")
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Radius(10),
		style.Background(settingsCardColor), style.Overflow(style.Clip)).Children(func() {
		ui.Row().Style(style.Padding(9, 14, 8, 14), style.NoShrink(true)).Children(func() {
			ui.Text(title).Style(style.FontWeight(style.Semibold))
		})
		settingsDivider()
		ui.ScrollView().Label(title).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(8, 14, 12, 14)).Children(func() {
				if notes == "" {
					ui.Text(updateText("updateNoReleaseNotes")).Style(style.TextColor(mutedColor))
					return
				}
				section := markdown.HeadingStyle{Size: 1, Weight: style.Semibold, Top: 0.8, Bottom: 0.28}
				options := &markdown.Options{WrapCode: true, Theme: &markdown.Theme{
					FontSize:     13,
					LineHeight:   1.42,
					BlockSpacing: 0.45,
					ItemSpacing:  0.12,
					ListIndent:   1.2,
					Headings:     [6]markdown.HeadingStyle{section, section, section, section, section, section},
				}}
				markdown.View(notes, options).Style(style.Width(style.Fill))
			})
		})
	})
}

func (u *updateWindow) updatePrimaryAction(stage updateStage) {
	switch stage {
	case updateAvailable:
		ui.PrimaryButton(updateText("updateInstall")).OnClick(func() { u.install(true) })
	case updateChecking, updateDownloading, updateInstalling:
		key := "updateChecking"
		if stage == updateDownloading {
			key = "updateDownloading"
		} else if stage == updateInstalling {
			key = "updateInstalling"
		}
		title := updateText(key)
		ui.Column().Style(style.Width(152), style.NoShrink(true), style.Gap(6)).Children(func() {
			if stage != updateChecking {
				ui.Text(func() string {
					percent := u.progress.Get()
					if stage == updateDownloading && percent >= 0 {
						return locales.Catalog.Format(i18n.Locale(), "updateDownloadPercent", map[string]any{"percent": percent})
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
	case updateReady:
		ui.PrimaryButton(updateText("updateRelaunch")).OnClick(u.relaunch)
	case updateCheckFailed:
		ui.PrimaryButton(updateText("updateRetry")).OnClick(func() { u.check(true) })
	case updateInstallFailed:
		ui.PrimaryButton(updateText("updateRetry")).OnClick(func() { u.install(true) })
	default:
		ui.PrimaryButton(updateText("updateClose")).OnClick(func() { u.window.Close() })
	}
}

func (u *updateWindow) updateOptions(stage updateStage) {
	switch stage {
	case updateAvailable, updateDownloading, updateInstalling:
		busy := stage != updateAvailable
		auto := ui.NewSignal(u.preferences.AutomaticDownloads)
		label := updateText("updateAutomaticDownloads")
		card(func() {
			labeled(label, "")
			settingsSwitch(auto, label).Disabled(busy).OnChange(func() {
				u.preferences.AutomaticDownloads = auto.Get()
				u.save()
			})
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Justify(style.End)).Children(func() {
			ui.Button(updateText("updateSkip")).Disabled(busy).OnClick(u.skip)
			ui.Button(updateText("updateLater")).Disabled(busy).OnClick(func() { u.window.Close() })
		})
	case updateReady, updateCheckFailed, updateInstallFailed:
		label := updateText("updateClose")
		if stage == updateReady {
			label = updateText("updateLater")
		}
		ui.Row().Style(style.Width(style.Fill), style.Justify(style.End)).Children(func() {
			ui.Button(label).OnClick(func() { u.window.Close() })
		})
	}
}
