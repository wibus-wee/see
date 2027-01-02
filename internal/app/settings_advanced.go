package app

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/config"
	"see/locales"
)

func betaFeatureTitle(id string) string {
	if id == config.BetaMultiRootWorkspaces {
		return locales.BetaMultiRootWorkspaces()
	}
	if id == config.BetaTerminalPanel {
		return locales.BetaTerminalPanel()
	}
	return id
}

func betaFeatureDescription(id string) string {
	if id == config.BetaMultiRootWorkspaces {
		return locales.BetaMultiRootWorkspacesDescription()
	}
	if id == config.BetaTerminalPanel {
		return locales.BetaTerminalPanelDescription()
	}
	return ""
}

func (a *App) betaSettingChanged(feature string) {
	if feature == config.BetaMultiRootWorkspaces {
		a.filter.refreshView()
	}
	a.settingsChanged()
}

func (a *App) betaDraft(feature, key, value string) *string {
	id := feature + "\x00" + key
	if a.settings.betaDrafts == nil {
		a.settings.betaDrafts = map[string]*string{}
	}
	if draft := a.settings.betaDrafts[id]; draft != nil {
		return draft
	}
	draft := new(string)
	*draft = value
	a.settings.betaDrafts[id] = draft
	return draft
}

func (a *App) betaSettingControl(feature string, setting config.BetaSettingInfo) {
	label := setting.Key
	labeled(label, "")
	switch setting.Kind {
	case config.BetaBoolSetting:
		value := a.cfg.BetaBool(feature, setting.Key)
		on := ui.NewSignal(value)
		settingsSwitch(on, label).OnChange(func() {
			value = on.Get()
			if a.cfg.SetBetaSetting(feature, setting.Key, value) {
				a.betaSettingChanged(feature)
			}
		})
	case config.BetaChoiceSetting:
		choice := a.cfg.BetaString(feature, setting.Key)
		index := slices.Index(setting.Choices, choice)
		if index < 0 {
			index = 0
		}
		labels := slices.Clone(setting.Choices)
		selection := ui.NewSignal(index)
		ui.Segmented(selection, labels...).Label(label).OnChange(func() {
			index = selection.Get()
			if a.cfg.SetBetaSetting(feature, setting.Key, setting.Choices[index]) {
				a.betaSettingChanged(feature)
			}
		})
	case config.BetaStringSetting:
		draft := a.betaDraft(feature, setting.Key, a.cfg.BetaString(feature, setting.Key))
		input := ui.NewSignal(*draft)
		ui.TextInput(input).Label(label).Style(style.Width(170)).OnChange(func() {
			*draft = input.Get()
			if a.cfg.SetBetaSetting(feature, setting.Key, *draft) {
				a.betaSettingChanged(feature)
			}
		})
	case config.BetaNumberSetting:
		draft := a.betaDraft(feature, setting.Key, strconv.FormatFloat(a.cfg.BetaNumber(feature, setting.Key), 'f', -1, 64))
		input := ui.NewSignal(*draft)
		ui.TextInput(input).Label(label).Style(style.Width(110)).OnChange(func() {
			*draft = input.Get()
			if value, err := strconv.ParseFloat(strings.TrimSpace(*draft), 64); err == nil && a.cfg.SetBetaSetting(feature, setting.Key, value) {
				a.betaSettingChanged(feature)
			}
		})
	case config.BetaIntSetting:
		draft := a.betaDraft(feature, setting.Key, strconv.Itoa(a.cfg.BetaInt(feature, setting.Key)))
		input := ui.NewSignal(*draft)
		ui.TextInput(input).Label(label).Style(style.Width(110)).OnChange(func() {
			*draft = input.Get()
			if value, err := strconv.Atoi(strings.TrimSpace(*draft)); err == nil && a.cfg.SetBetaSetting(feature, setting.Key, value) {
				a.betaSettingChanged(feature)
			}
		})
	}
}

func (a *App) betaPane() {
	features := config.ActiveBetaFeatures()
	ui.Text(locales.BetaFeaturesDescription()).Style(style.FontSize(12), style.TextColor(mutedColor), style.Padding(14, 4, 2, 4))
	for _, feature := range features {
		heading(betaFeatureTitle(feature.ID))
		on := ui.NewSignal(a.cfg.BetaEnabled(feature.ID))
		ui.Column().Style(style.Width(style.Fill), style.Radius(10), style.Background(settingsCardColor), style.Padding(0, 14)).Children(func() {
			settingsRow(0, func() {
				labeled(betaFeatureTitle(feature.ID), betaFeatureDescription(feature.ID))
				settingsSwitch(on, betaFeatureTitle(feature.ID)).OnChange(func() {
					if a.cfg.SetBetaEnabled(feature.ID, on.Get()) {
						a.betaSettingChanged(feature.ID)
					}
				})
			})
			ui.Show(on, func() {
				for i, setting := range feature.Settings {
					settingsDivider()
					settingsRow(i+1, func() { a.betaSettingControl(feature.ID, setting) })
				}
			})
		})
	}
}

func (a *App) openSettingsConfig(path string) {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		configSaveMu.Lock()
		err := a.cfg.Save()
		configSaveMu.Unlock()
		if err != nil {
			a.fail(locales.MsgCouldNotSaveSettings() + err.Error())
			return
		}
	}
	if d := a.openFile(path, nil); d != nil {
		a.showWelcome.Set(false)
		a.host.FocusWorkspace()
	}
}

func (a *App) advancedPane() {
	path := a.cfg.Path()
	if a.portableImportAvailable {
		card(func() {
			labeled(locales.SettingsPortableImportTitle(), locales.SettingsPortableImportHint())
			ui.Button(locales.SettingsPortableImportBtn()).OnClick(func() {
				a.importPortableHostConfig()
			})
		})
	}
	card(
		func() { a.devSettingRow() },
		func() {
			labeled(locales.MsgConfigFile(), locales.MsgOpenSeeSConfigurationFile())
			ui.Button(locales.MsgOpen()).Disabled(path == "").OnClick(func() {
				a.openSettingsConfig(path)
			})
			ui.Text(path).Style(style.TextColor(mutedColor), style.FontSize(12))
		},
		func() {
			labeled(locales.SettingsExportConfig(), locales.SettingsExportImportHint())
			ui.Row().Style(style.Gap(8)).Children(func() {
				ui.Button(locales.SettingsExportConfig()).OnClick(func() {
					pickNew := a.host.PickNewFile
					dir := ""
					if path != "" {
						dir = filepath.Dir(path)
					}
					a.safeGo("app/settings/advancedPane", func() {
						dst, err := pickNew(dir, "see-settings.json")
						a.post.Post(func() {
							if err != nil || dst == "" {
								return
							}
							a.exportConfigTo(dst)
						})
					})
				})
				ui.Button(locales.SettingsImportConfig()).OnClick(func() {
					pick := a.host.PickFile
					a.safeGo("app/settings/advancedPane", func() {
						src, err := pick()
						a.post.Post(func() {
							if err != nil || src == "" {
								return
							}
							a.importConfigFrom(src)
						})
					})
				})
			})
		},
		func() {
			labeled(locales.MsgDataFolder(), "")
			if path != "" {
				ui.Text(filepath.Dir(path)).Style(style.TextColor(mutedColor), style.FontSize(12))
			}
		},
		func() {
			labeled(locales.MsgResetSettings(), locales.MsgResetAllSettingsToTheirDefaults())
			ui.Button(locales.MsgReset()).OnClick(func() {
				if err := a.cfg.SetWakaTimeKey(""); err != nil {
					a.fail(locales.WakaTimeSaveFailed())
					return
				}
				a.wakaTime.configure("")
				a.settings.wakaLoaded = false
				prevModules := a.cfg.Modules
				a.cfg.ResetPreferences()
				mygo.App.SetLocale("")
				a.settings.languageChoice = 0
				a.settings.betaDrafts = nil
				a.settings.fontValuesSet = false
				a.settings.languageChoiceSet = false
				a.settings.termWheelRows, a.settings.termTrackpadScale = 0, 0
				a.settings.termFeaturesDraft, a.settings.editorFeaturesDraft = "", ""
				a.applyTerminalPrefs()
				a.applyModuleTogglesDiff(prevModules)
				refreshIconThemes(a.cfg, runtime.GOOS)
				refreshSidebarDensity()
				a.applyEditorPrefsAcrossWindows()
				a.vibrancySettingChanged()
				a.saveConfig()
			})
		},
	)
}
