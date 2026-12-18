package app

import (
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/locales"
)

const onboardingTotalSteps = 4

// onboardingView renders the embedded first-run setup flow inside an empty
// resizable main window with immediate live preview and keyboard navigation.
func (a *App) onboardingView() {
	if a.onboardingStep == nil {
		a.onboardingStep = ui.NewSignal(0)
	}
	step := a.onboardingStep
	ui.Shortcut(0, ui.KeyEscape, a.skipOnboarding)
	ui.Shortcut(0, ui.KeyRight, func() {
		if step.Peek() < onboardingTotalSteps-1 {
			step.Set(step.Peek() + 1)
		}
	})
	ui.Shortcut(0, ui.KeyLeft, func() {
		if step.Peek() > 0 {
			step.Set(step.Peek() - 1)
		}
	})

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(func() s.Color { return colors().Editor }), s.Padding(42, 48), s.Gap(20), s.Align(s.Center)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(640), s.Grow(1), s.Gap(18)).Children(func() {
			ui.Row().Style(s.Gap(14), s.Align(s.Center)).Children(func() {
				ui.Image(appIcon()).Style(s.Width(48), s.Height(48))
				ui.Column().Style(s.Gap(2)).Children(func() {
					ui.Text(locales.OnboardingTitle()).Style(s.FontSize(22), s.FontWeight(s.Bold), s.TextColor(textColor))
					ui.Text(locales.OnboardingSubtitle()).Style(s.FontSize(13), s.TextColor(mutedColor))
				})
			})

			// Step indicator bar (clickable + live locale labels).
			stepTitles := []string{
				locales.OnboardingStepLanguage(),
				locales.OnboardingStepAppearance(),
				locales.OnboardingStepModules(),
				locales.OnboardingStepKeymap(),
			}
			ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				for idx, title := range stepTitles {
					idx, title := idx, title
					active := func() bool { return step.Get() == idx }
					btn := ui.ButtonBase().Key("onb-step-"+title).Label(title).OnClick(func() { step.Set(idx) }).
						Style(s.Padding(6, 12), s.Radius(8), s.Dynamic(func() s.Attr {
							if active() {
								return s.Of(s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText))
							}
							return s.Of(s.Background(colors().Pill), s.TextColor(colors().Muted))
						}))
					btn.Children(func() {
						ui.Text(title).Style(s.FontSize(12), s.FontWeight(500))
					})
				}
			})

			// Step content card.
			ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.Padding(18), s.Radius(12), s.Background(colors().SettingsCard), s.BorderWidth(1), s.BorderColor(hairlineColor)).Children(func() {
				ui.DynamicOn(step.Get, func(cur int) {
					switch cur {
					case 0:
						a.onboardingLanguageStep()
					case 1:
						a.onboardingAppearanceStep()
					case 2:
						a.onboardingModulesStep()
					default:
						a.onboardingKeymapStep()
					}
				})
			})

			// Navigation footer.
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Button(locales.OnboardingSkipDefaults()).OnClick(a.skipOnboarding)
				ui.Box().Style(s.Grow(1))
				ui.Show(func() bool { return step.Get() > 0 }, func() {
					ui.Button(locales.OnboardingBack()).OnClick(func() {
						step.Set(max(0, step.Peek()-1))
					})
				})
				ui.Show(func() bool { return step.Get() < onboardingTotalSteps-1 }, func() {
					ui.Button(locales.OnboardingNext()).OnClick(func() {
						step.Set(min(onboardingTotalSteps-1, step.Peek()+1))
					})
				}, func() {
					ui.Button(locales.OnboardingFinish()).OnClick(a.finishOnboarding)
				})
			})
		})
	})
}

func (a *App) onboardingLanguageStep() {
	choice := 0
	switch a.cfg.Language {
	case "en":
		choice = 1
	case "zh-Hans":
		choice = 2
	}
	sel := ui.NewSignal(choice)
	ui.Column().Style(s.Gap(12), s.Width(s.Fill)).Children(func() {
		labeled(locales.Language(), locales.LanguageDescription())
		ui.Segmented(sel, locales.System(), "English", "简体中文").Label(locales.Language()).OnChange(func() {
			idx := sel.Get()
			a.cfg.Language = []string{"", "en", "zh-Hans"}[idx]
			a.settings.languageChoice = idx
			a.settings.languageChoiceSet = true
			mygo.App.SetLocale(a.cfg.Language)
			a.settingsChanged()
		})
	})
}

func (a *App) onboardingAppearanceStep() {
	appSig := ui.NewSignal(a.cfg.Appearance)
	ui.Column().Style(s.Gap(14), s.Width(s.Fill)).Children(func() {
		labeled(locales.Appearance(), locales.MsgFollowsTheSystemOrStaysLightOrDark())
		ui.Row().Style(s.Gap(8)).Children(func() {
			for _, opt := range []struct{ val, label string }{{"", locales.System()}, {"light", locales.Light()}, {"dark", locales.Dark()}} {
				opt := opt
				ui.RadioBase(appSig, opt.val).Key("onb-" + opt.val).Label(opt.label).OnChange(func() {
					a.chooseAppearance(opt.val)
					a.post.Post(func() {})
				}).Children(func() {
					ui.Column().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
						appearanceThumbnail(opt.val, func() bool { return appSig.Get() == opt.val })
						ui.Text(opt.label).Style(s.FontSize(12))
					})
				})
			}
		})
		themes := a.availableCustomThemes()
		if len(themes) > 0 {
			labeled(locales.ColorTheme(), locales.ColorThemeHint())
			ui.Row().Style(s.Gap(6)).Children(func() {
				ui.Button(locales.ColorThemeBuiltin()).OnClick(func() {
					a.selectCustomTheme("")
				})
				for _, th := range themes {
					th := th
					ui.Button(th.Raw.Name).OnClick(func() {
						a.selectCustomTheme(th.ID)
					})
				}
			})
		}
	})
}

func (a *App) onboardingModulesStep() {
	ui.Column().Style(s.Gap(10), s.Width(s.Fill)).Children(func() {
		a.moduleSwitchRow(locales.ModuleGit(), locales.ModuleGitHint(), "git", a.cfg.Modules.GitEnabled())()
		a.moduleSwitchRow(locales.ModuleTerminal(), locales.ModuleTerminalHint(), "terminal", a.cfg.Modules.TerminalEnabled())()
		a.moduleSwitchRow(locales.ModuleRemote(), locales.ModuleRemoteHint(), "remote", a.cfg.Modules.RemoteEnabled())()
		a.moduleSwitchRow(locales.ModuleLSP(), locales.ModuleLSPHint(), "lsp", a.cfg.Modules.LSPEnabled())()
		a.moduleSwitchRow(locales.ModuleExtensions(), locales.ModuleExtensionsHint(), "extensions", a.cfg.Modules.ExtensionsEnabled())()
	})
}

func (a *App) onboardingKeymapStep() {
	presets := []string{"default", "vscode", "xcode", "sublime"}
	cur := 0
	for i, p := range presets {
		if strings.EqualFold(a.cfg.KeymapPreset, p) {
			cur = i
			break
		}
	}
	sel := ui.NewSignal(cur)
	ui.Column().Style(s.Gap(12), s.Width(s.Fill)).Children(func() {
		labeled(locales.KeymapPreset(), locales.KeymapPresetHint())
		ui.Segmented(sel, "See Default", "VS Code", "Xcode", "Sublime").Label(locales.KeymapPreset()).OnChange(func() {
			a.cfg.KeymapPreset = presets[sel.Get()]
			a.settingsChanged()
			a.host.RefreshMenu()
		})
	})
}

func (a *App) finishOnboarding() {
	a.cfg.State().OnboardingDone = true
	a.showOnboarding.Set(false)
	a.showWelcome.Set(true)
	a.saveConfig()
	a.post.Post(func() {})
}

func (a *App) skipOnboarding() {
	applyLightweightDefaults(a.cfg)
	a.applyModuleToggles()
	a.cfg.State().OnboardingDone = true
	a.showOnboarding.Set(false)
	a.showWelcome.Set(true)
	a.saveConfig()
	a.post.Post(func() {})
}

func (a *App) selectCustomTheme(id string) {
	a.cfg.ColorTheme = id
	a.previewTheme = nil
	a.reloadActiveTheme()
	a.settingsChanged()
}
