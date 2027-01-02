package app

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/wakatime"
	"see/locales"
)

// ----- Panes -----

func (a *App) wakaTimePane() {
	s := &a.settings
	a.loadWakaDraft()
	draft := ui.NewSignal(s.wakaDraft)
	status, hint := a.wakaTimeStatus()
	statusText, hintText := ui.NewSignal(status), ui.NewSignal(hint)
	type outcome struct {
		revision   uint64
		validation int
		failure    wakatime.FailureKind
	}
	current := sampleSettings(func() (v outcome) {
		if a.wakaTime != nil {
			v.revision = a.wakaTime.revision
			v.validation = a.wakaTime.validationOutcome()
			if f := a.wakaTime.failure(); f != nil {
				v.failure = f.Kind
			}
		}
		return
	})
	refresh := func() {
		if a.loadWakaDraft() {
			draft.Set(s.wakaDraft)
		}
		status, hint := a.wakaTimeStatus()
		statusText.Set(status)
		hintText.Set(hint)
	}
	ui.Effect(func() {
		current.Get()
		refresh()
	})
	card(func() {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(2)).Children(func() {
			ui.Text(locales.WakaTimeKey())
			ui.Text(statusText).Style(style.FontSize(12), style.TextColor(mutedColor))
			ui.Text(hintText).Style(style.FontSize(12), style.TextColor(mutedColor))
		})
		ui.TextInput(draft).Password(true).Label(locales.WakaTimeKey()).Style(style.Width(160)).OnChange(func() {
			s.wakaDraft = draft.Get()
		})
		ui.Button(locales.MsgSave()).Key("save-wakatime").OnClick(func() {
			key := strings.TrimSpace(draft.Get())
			s.wakaSaveFailed = a.cfg.SetWakaTimeKey(key) != nil
			if !s.wakaSaveFailed {
				s.wakaDraft = key
				draft.Set(key)
				a.wakaTime.configure(key)
			}
			refresh()
		})
	})
}

func (a *App) loadWakaDraft() bool {
	s := &a.settings
	if !s.wakaLoaded || (a.wakaTime != nil && s.wakaRevision != a.wakaTime.revision) {
		if a.wakaTime != nil {
			s.wakaRevision = a.wakaTime.revision
		}
		s.wakaSaveFailed = false
		s.wakaDraft = a.cfg.WakaTimeKey()
		s.wakaLoaded = true
		s.wakaCLIMissing = !a.activityEnabled() && wakatime.CLIMissing()
		return true
	}
	return false
}

func (a *App) wakaTimeStatus() (string, string) {
	s := &a.settings
	status, hint := locales.WakaTimeDisabled(), locales.WakaTimeHint()
	if a.activityEnabled() {
		status, hint = locales.WakaTimeEnabled(), locales.WakaTimeEnabledHint()
	} else if s.wakaCLIMissing {
		status = locales.WakaTimeNotDownloaded()
	}
	switch {
	case s.wakaSaveFailed:
		hint = locales.WakaTimeSaveFailed()
	case a.wakaTime != nil && a.wakaTime.validationOutcome() == validationChecking:
		hint = locales.WakaTimeVerifying()
	case a.wakaTime != nil && a.wakaTime.validationOutcome() == validationDone+int(wakatime.InvalidKey):
		hint = locales.WakaTimeInvalidKey()
	case a.wakaTime != nil && a.wakaTime.validationOutcome() == validationDone+int(wakatime.NetworkFailure):
		hint = locales.WakaTimeNetworkFailed()
	case a.wakaTime != nil && a.wakaTime.validationOutcome() == validationDone+int(wakatime.ServerFailure):
		hint = locales.WakaTimeServerFailed()
	default:
		if f := a.wakaTime.failure(); f != nil {
			switch f.Kind {
			case wakatime.FailureAuth:
				hint = locales.WakaTimeInvalidKey()
			case wakatime.FailureInstall:
				hint = locales.WakaTimeInstallFailed()
			case wakatime.FailureNetwork:
				hint = locales.WakaTimeNetworkFailed()
			case wakatime.FailureServer:
				hint = locales.WakaTimeServerFailed()
			default:
				hint = locales.WakaTimeRetry()
			}
		}
	}
	return status, hint
}

func (a *App) generalPane() {
	s := &a.settings
	card(
		func() {
			if !s.languageChoiceSet {
				switch a.cfg.Language {
				case "en":
					s.languageChoice = 1
				case "zh-Hans":
					s.languageChoice = 2
				default:
					s.languageChoice = 0
				}
				s.languageChoiceSet = true
			}
			labeled(locales.Language(), locales.LanguageDescription())
			selection := ui.NewSignal(s.languageChoice)
			ui.Segmented(selection, locales.System(), "English", "简体中文").Label(locales.Language()).OnChange(func() {
				s.languageChoice = selection.Get()
				a.cfg.Language = []string{"", "en", "zh-Hans"}[s.languageChoice]
				mygo.App.SetLocale(a.cfg.Language)
				a.settingsChanged()
			})
		},
		func() {
			settingHint(locales.MsgReopenTheLastFolderAtLaunch(), locales.MsgOtherwiseTheWelcomeWindowShowsWithTheFolders())
			on := ui.NewSignal(a.cfg.ReopenLast)
			settingsSwitch(on, locales.MsgReopenTheLastFolderAtLaunch()).OnChange(func() {
				a.cfg.ReopenLast = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			settingHint(locales.MsgAskBeforeClosingUnsavedFiles(), locales.MsgSeeAsksBeforeClosingATabOrWindow())
			on := ui.NewSignal(a.cfg.ConfirmClose)
			settingsSwitch(on, locales.MsgAskBeforeClosing()).OnChange(func() {
				a.cfg.ConfirmClose = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgHiddenNames(), locales.MsgHideMatchingFilesAndFoldersInTheProject())
			input := ui.NewSignal(a.cfg.HiddenNames)
			ui.TextInput(input).Placeholder(".DS_Store").Label(locales.MsgHiddenNames()).Style(style.Width(200)).OnChange(func() {
				a.cfg.HiddenNames = input.Get()
				a.filter.forQuery = ""
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgFileNesting(), locales.MsgFileNestingHint())
			nesting := 0
			switch a.cfg.FileNesting {
			case "full":
				nesting = 1
			case "off":
				nesting = 2
			}
			selection := ui.NewSignal(nesting)
			ui.Segmented(selection, locales.MsgNestRelated(), locales.MsgNestFull(), locales.MsgOff()).Label(locales.MsgFileNesting()).OnChange(func() {
				nesting = selection.Get()
				a.cfg.FileNesting = []string{"related", "full", "off"}[nesting]
				a.nestingSettingChanged()
			})
		},
		func() {
			settingHint(locales.MsgExpandNestedFiles(), locales.MsgExpandNestedFilesHint())
			expanded := a.cfg.FileNestingExpanded()
			on := ui.NewSignal(expanded)
			settingsSwitch(on, locales.MsgExpandNestedFiles()).OnChange(func() {
				expanded = on.Get()
				a.cfg.SetFileNestingExpand(expanded)
				a.nestingSettingChanged()
			})
		},
	)
	heading(locales.MsgShellCommand())
	a.shellCommandCard()
	heading(locales.MsgRecentFolders())
	recent := ui.NewSignal(len(a.cfg.Recent))
	card(func() {
		ui.Dynamic(func() { labeled(locales.MsgDRecentFolderS(recent.Get()), locales.MsgShownOnTheWelcomeWindow()) })
		ui.Button(locales.MsgClearRecents()).Disabled(func() bool { return recent.Get() == 0 }).OnClick(func() {
			a.cfg.ClearRecent()
			recent.Set(len(a.cfg.Recent))
			a.settingsChanged()
		})
	})
	heading(locales.MsgStartup())
	card(
		func() {
			labeled(locales.MsgOpenAtLogin(), locales.MsgStartSeeWhenYouLogIn())
			open := s.openAtLogin()
			on := ui.NewSignal(open)
			settingsSwitch(on, locales.MsgOpenAtLogin()).OnChange(func() {
				open = on.Get()
				if err := mygo.App.SetOpenAtLogin(open); err != nil {
					// Put the switch back where the system still is, and say
					// why the change did not take.
					s.loginKnown = false
					on.Set(s.openAtLogin())
					a.fail(locales.MsgCouldNotChangeStartAtLogin() + err.Error())
				} else {
					s.loginKnown, s.loginOpen = true, open
					a.settingsChanged()
				}
			})
		},
	)
	heading(locales.MsgUpdates())
	card(
		func() {
			labeled(locales.MsgAutomaticChecks(), locales.MsgCheckForNewVersionsInTheBackground())
			auto := updater.AutomaticChecks()
			on := ui.NewSignal(auto)
			settingsSwitch(on, locales.MsgAutomaticChecks()).OnChange(func() {
				auto = on.Get()
				updater.SetAutomaticChecks(auto)
				a.settingsChanged()
			})
		},
	)
}

func sourceControlSettingsTitle() string {
	return locales.Catalog.Format(i18n.Locale(), "settingsSourceControl", nil)
}

func (a *App) sourceControlPane() {
	card(
		func() {
			settingHint(locales.MsgGitStatusInTheNavigator(), locales.MsgShowEachFileSStatusAndLineCounts())
			on := ui.NewSignal(a.cfg.GitStatus)
			settingsSwitch(on, locales.MsgGitStatus()).OnChange(func() {
				a.cfg.GitStatus = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			settingHint(locales.AutoDiscoverGitRepositories(), locales.AutoDiscoverGitRepositoriesDescription())
			on := ui.NewSignal(a.cfg.GitAutoDiscover)
			settingsSwitch(on, locales.AutoDiscoverGitRepositories()).OnChange(func() {
				a.cfg.GitAutoDiscover = on.Get()
				a.gitAutoDiscoverSettingChanged()
			})
		},
		func() {
			settingHint(locales.AutoFetchGitRepositories(), locales.AutoFetchGitRepositoriesDescription())
			on := ui.NewSignal(a.cfg.GitAutoFetchEnabled())
			settingsSwitch(on, locales.AutoFetchGitRepositories()).OnChange(func() {
				a.cfg.SetGitAutoFetch(on.Get())
				if on.Get() {
					a.startGitAutoFetch()
				} else {
					a.stopGitAutoFetch()
				}
				a.settingsChanged()
			})
		},
	)
	card(
		func() {
			labeled(locales.MsgDiffLayout(), locales.MsgShowDiffsInlineOrSideBySide())
			layout := 0
			switch a.diffLayoutMode() {
			case "unified":
				layout = 1
			case "split":
				layout = 2
			}
			selection := ui.NewSignal(layout)
			ui.Segmented(selection, locales.MsgAuto(), locales.MsgUnified(), locales.MsgSplit()).Label(locales.MsgDiffLayout()).OnChange(func() {
				layout = selection.Get()
				a.cfg.DiffLayout = []string{"auto", "unified", "split"}[layout]
				a.cfg.DiffUnified = a.cfg.DiffLayout == "unified"
				a.applyEditorPrefsAll()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgShowUnchangedDiffLines(), locales.MsgShowUnchangedDiffLinesDescription())
			on := ui.NewSignal(a.cfg.DiffShowUnchanged)
			settingsSwitch(on, locales.MsgShowUnchangedDiffLines()).OnChange(func() {
				a.cfg.DiffShowUnchanged = on.Get()
				a.applyEditorPrefsAcrossWindows()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgDiffConnectors(), locales.MsgDiffConnectorsDescription())
			on := ui.NewSignal(!a.cfg.DiffNoConnectors)
			settingsSwitch(on, locales.MsgDiffConnectors()).OnChange(func() {
				a.cfg.DiffNoConnectors = !on.Get()
				a.applyEditorPrefsAcrossWindows()
				a.settingsChanged()
			})
		},
	)
}

// shellCommandCard is the install and uninstall of the see command, its
// outcome inline in the card besides the feedback the window carries.
// Its own method, not a line of generalPane, so tests can build it
// without the panes that need the running application.
func (a *App) shellCommandCard() {
	s := &a.settings
	message := ui.NewSignal(s.shellCommandMessage)
	card(func() {
		ui.Dynamic(func() {
			detail := message.Get()
			if detail == "" {
				detail = "Install see in ~/.local/bin to open files and folders from a terminal. Add ~/.local/bin to your PATH if needed."
			}
			labeled(locales.MsgSeeCommand(), detail)
		})
		ui.Button(locales.Install()).Key("install-see").Label(locales.MsgInstallSeeCommand()).OnClick(func() {
			s.shellCommandMessage = a.installSee()
			message.Set(s.shellCommandMessage)
		})
		ui.Button(locales.MsgUninstall()).Key("uninstall-see").Label(locales.MsgUninstallSeeCommand()).OnClick(func() {
			s.shellCommandMessage = a.uninstallSee()
			message.Set(s.shellCommandMessage)
		})
	})
}

func (a *App) notificationsPane() {
	card(
		func() {
			settingHint(locales.MsgNotifyWhenWaiting(), locales.MsgNotifyWhenATerminalOrAgentNeedsYou())
			on := ui.NewSignal(a.cfg.NotifyWaiting)
			settingsSwitch(on, locales.MsgNotifyWaiting()).OnChange(func() {
				a.cfg.NotifyWaiting = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			settingHint(locales.MsgNotifyWhenDone(), locales.MsgNotifyWhenATaskFinishes())
			on := ui.NewSignal(a.cfg.NotifyDone)
			settingsSwitch(on, locales.MsgNotifyDone()).OnChange(func() {
				a.cfg.NotifyDone = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			settingHint(locales.MsgNotifyOnFailure(), locales.MsgNotifyWhenSomethingFails())
			on := ui.NewSignal(a.cfg.NotifyFailed)
			settingsSwitch(on, locales.MsgNotifyFailed()).OnChange(func() {
				a.cfg.NotifyFailed = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			settingHint(locales.MsgPlaySound(), locales.MsgPlayASoundWithNotifications())
			on := ui.NewSignal(a.cfg.NotifySound)
			settingsSwitch(on, locales.MsgPlaySound()).OnChange(func() {
				a.cfg.NotifySound = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			settingHint(locales.MsgDockBadge(), locales.MsgShowABadgeOnTheAppIcon())
			on := ui.NewSignal(a.cfg.DockBadge)
			settingsSwitch(on, locales.MsgDockBadge()).OnChange(func() {
				a.cfg.DockBadge = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			settingHint(locales.MsgDockBounce(), locales.MsgBounceTheAppIconWhenNotifying())
			on := ui.NewSignal(a.cfg.BounceDock)
			settingsSwitch(on, locales.MsgDockBounce()).OnChange(func() {
				a.cfg.BounceDock = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			settingHint(locales.MsgTestNotification(), locales.MsgSendATestNotification())
			ui.Button(locales.MsgTest()).OnClick(func() {
				n := mygo.NewNotification(mygo.NotificationOptions{Title: appName(), Body: "Test notification", Silent: !a.cfg.NotifySound})
				a.safeGo("app/settings/notificationsPane", func() { _ = n.Show() })
			})
		},
	)
}
