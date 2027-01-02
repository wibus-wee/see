package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/locales"
)

func (a *App) terminalPane() {
	s := &a.settings
	a.initFontValues()
	statusCard(icons.Terminal, style.RGB(0x2c, 0x2c, 0x2e), shellName(),
		"Terminals run your login shell in the open folder, with Ghostty's emulator.", nil)
	heading(locales.MsgExternalTerminal())
	selected := ui.NewSignal(externalTerminalName(a.cfg.ExternalTerminal))
	path := ui.NewSignal(a.cfg.ExternalTerminalPath)
	s.terminalPath = path
	ui.OnCleanup(func() {
		if s.terminalPath == path {
			s.terminalPath = nil
		}
	})
	ui.Column().Style(style.Width(style.Fill), style.Radius(10), style.Background(settingsCardColor), style.Padding(0, 14)).Children(func() {
		settingsRow(0, func() {
			labeled(locales.MsgTerminalApp(), locales.MsgOpenTheCurrentFolderWith()+a.commandKeyLabel("terminal.openExternal", keyLabel("Cmd+Shift+", "C"))+".")
			a.externalTerminalPicker(selected, path)
		})
		ui.Show(func() bool { return selected.Get() == "Custom App" }, func() {
			settingsDivider()
			settingsRow(1, func() {
				labeled(locales.MsgAppPath(), locales.MsgPathToATerminalApplicationThatCanOpen())
				ui.TextInput(path).Placeholder("/Applications/Terminal.app").
					OnSubmit(func() {
						a.host.LoadTerminalIcon(a.cfg.ExternalTerminalPath)
					}).Label(locales.MsgExternalTerminalAppPath()).Style(style.Width(200)).OnChange(func() {
					a.cfg.ExternalTerminalPath = path.Get()
					delete(a.settings.terminalIcons, "Custom App")
					a.settingsChanged()
					if strings.HasSuffix(strings.ToLower(a.cfg.ExternalTerminalPath), ".app") {
						a.host.LoadTerminalIcon(a.cfg.ExternalTerminalPath)
					}
				})

				ui.Button(locales.MsgChoose()).OnClick(func() {
					a.host.PickTerminalApp()
				})
			})
		})
	})
	heading(locales.Appearance())
	card(
		func() {
			labeled(locales.TerminalAppearance(), locales.TerminalAppearanceHint())
			appChoice := 0
			switch a.cfg.TermAppearance {
			case "light":
				appChoice = 1
			case "dark":
				appChoice = 2
			}
			appSig := ui.NewSignal(appChoice)
			ui.Segmented(appSig, locales.TerminalFollowWindow(), locales.Light(), locales.Dark()).Label(locales.TerminalAppearance()).OnChange(func() {
				a.cfg.TermAppearance = []string{"", "light", "dark"}[appSig.Get()]
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.TerminalMinContrast(), locales.TerminalMinContrastHint())
			contrast := ui.NewSignal(a.cfg.EffectiveTermMinContrast())
			ui.Text(func() string { return fmt.Sprintf("%.1f:1", contrast.Get()) }).Style(style.TextColor(mutedColor))
			ui.Stepper(contrast, 1.0, 21.0, 0.5).Label(locales.TerminalMinContrast()).OnChange(func() {
				a.cfg.TermMinContrast = contrast.Get()
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
	)
	heading(locales.MsgTypography())
	a.fontPreview(true)
	card(
		func() { a.fontPicker(true) },
		func() {
			labeled(locales.MsgFontSize(), locales.MsgTheTerminalFontSize())
			number := ui.NewSignal(s.termFontSize)
			ui.Text(func() string { return fmt.Sprintf("%g pt", number.Get()) }).Style(style.TextColor(mutedColor))
			ui.Stepper(number, 9, 28, 1).Label(locales.MsgTerminalFontSize()).OnChange(func() {
				s.termFontSize = number.Get()
				a.cfg.TermFontSize = s.termFontSize
				s.updateFontPreview()
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgFallbackFonts(), locales.MsgCommaSeparatedFamiliesUsedForMissingCharacters())
			input := ui.NewSignal(a.cfg.TermFontFallback)
			ui.TextInput(input).Placeholder(locales.MsgSystemFallback()).Label(locales.MsgFallbackFonts()).Style(style.Width(170)).OnChange(func() {
				a.cfg.TermFontFallback = input.Get()
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgFontWeight(), locales.MsgTheWeightOfRegularTerminalText())
			weight := &s.termWeight
			number := ui.NewSignal(*weight)
			ui.Text(func() string { return fmt.Sprintf("%g", number.Get()) }).Style(style.TextColor(mutedColor))
			ui.Stepper(number, 100, 900, 100).Label(locales.MsgTerminalFontWeight()).OnChange(func() {
				*weight = number.Get()
				a.cfg.TermFontWeight = int(*weight)
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgFontSmoothing(), locales.MsgDrawTerminalTextWithAThickerStrokeOn())
			on := ui.NewSignal(a.cfg.TermThicken)
			settingsSwitch(on, locales.MsgFontSmoothing()).OnChange(func() {
				a.cfg.TermThicken = on.Get()
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgLigatures(), locales.MsgCombineSupportedCharacterSequences())
			enabled := !a.cfg.TermNoLigatures
			on := ui.NewSignal(enabled)
			settingsSwitch(on, locales.MsgLigatures()).OnChange(func() {
				enabled = on.Get()
				a.cfg.TermNoLigatures = !enabled
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgFontFeatures(), locales.MsgCommaSeparatedOpenTypeFeatures())
			if a.settings.termFeaturesDraft == "" && len(a.cfg.TermFontFeatures) > 0 {
				a.settings.termFeaturesDraft = strings.Join(a.cfg.TermFontFeatures, ", ")
			}
			input := ui.NewSignal(a.settings.termFeaturesDraft)
			ui.TextInput(input).Label(locales.MsgTerminalFontFeatures()).Style(style.Width(170)).OnChange(func() {
				a.settings.termFeaturesDraft = input.Get()
				// parse comma-separated
				var feats []string
				for _, f := range strings.Split(a.settings.termFeaturesDraft, ",") {
					f = strings.TrimSpace(f)
					if f != "" {
						feats = append(feats, f)
					}
				}
				a.cfg.TermFontFeatures = feats
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgLineHeight(), locales.MsgExtraSpaceBetweenTerminalRows())
			height := &s.termHeight
			number := ui.NewSignal(*height)
			ui.Text(func() string { return fmt.Sprintf("%g %%", number.Get()) }).Style(style.TextColor(mutedColor))
			ui.Stepper(number, -20, 100, 5).Label(locales.MsgTerminalLineHeight()).OnChange(func() {
				*height = number.Get()
				a.cfg.TermLineHeight = *height
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
	)
	heading(locales.MsgBehavior())
	card(
		func() {
			labeled(locales.MsgCopyOnSelect(), locales.MsgSelectingTextCopiesItToTheClipboardAs())
			on := ui.NewSignal(a.cfg.TermCopyOnSelect)
			settingsSwitch(on, locales.MsgCopyOnSelect()).OnChange(func() {
				a.cfg.TermCopyOnSelect = on.Get()
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgCursor(), locales.MsgTheShapeOfTheTerminalCursor())
			cursor := 0
			switch a.cfg.TermCursor {
			case "bar":
				cursor = 1
			case "underline":
				cursor = 2
			}
			selection := ui.NewSignal(cursor)
			ui.Segmented(selection, locales.MsgBlock(), locales.MsgBar(), locales.MsgUnderline()).Label(locales.MsgCursor()).OnChange(func() {
				cursor = selection.Get()
				a.cfg.TermCursor = []string{"block", "bar", "underline"}[cursor]
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgCursorBlink(), locales.MsgLetTheCursorBlink())
			enabled := !a.cfg.TermCursorNoBlink
			on := ui.NewSignal(enabled)
			settingsSwitch(on, locales.MsgCursorBlink()).OnChange(func() {
				enabled = on.Get()
				a.cfg.TermCursorNoBlink = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgOptionAsAlt(), locales.MsgMakeOptionTheAltMetaKeyOnMacOS())
			on := ui.NewSignal(a.cfg.TermOptionAsAlt)
			settingsSwitch(on, locales.MsgOptionAsAlt()).OnChange(func() {
				a.cfg.TermOptionAsAlt = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgRightClick(), locales.MsgWhatASecondaryClickDoes())
			rc := 0
			switch a.cfg.TermRightClick {
			case "paste":
				rc = 1
			case "copyOrPaste":
				rc = 2
			}
			selection := ui.NewSignal(rc)
			ui.Segmented(selection, locales.MsgMenu(), locales.MsgPaste(), locales.MsgCopyPaste()).Label(locales.MsgRightClick()).OnChange(func() {
				rc = selection.Get()
				a.cfg.TermRightClick = []string{"menu", "paste", "copyOrPaste"}[rc]
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgClipboardRead(), locales.MsgWhetherProgramsMayReadTheClipboard())
			cb := 0
			switch a.cfg.TermClipboard {
			case "allow":
				cb = 1
			case "deny":
				cb = 2
			}
			selection := ui.NewSignal(cb)
			ui.Segmented(selection, locales.MsgAsk(), locales.MsgAllow(), locales.MsgDeny()).Label(locales.MsgClipboard()).OnChange(func() {
				cb = selection.Get()
				a.cfg.TermClipboard = []string{"ask", "allow", "deny"}[cb]
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgDimUnfocused(), locales.MsgFadeTerminalsThatDoNotHaveTheFocus())
			on := ui.NewSignal(a.cfg.TermDimUnfocused)
			settingsSwitch(on, locales.MsgDimUnfocused()).OnChange(func() {
				a.cfg.TermDimUnfocused = on.Get()
				a.settingsChanged()
			})
		},
	)
	heading(locales.MsgScrolling())
	card(
		func() {
			labeled(locales.MsgWheelScroll(), locales.MsgRowsAMouseWheelNotchScrolls())
			if s.termWheelRows == 0 {
				s.termWheelRows = a.cfg.TermScrollDiscrete
				if s.termWheelRows == 0 {
					s.termWheelRows = 3
				}
			}
			number := ui.NewSignal(s.termWheelRows)
			ui.Text(func() string { return fmt.Sprintf("%g", number.Get()) }).Style(style.TextColor(mutedColor))
			ui.Stepper(number, 1, 10, 1).Label(locales.MsgWheelScroll()).OnChange(func() {
				s.termWheelRows = number.Get()
				a.cfg.TermScrollDiscrete = s.termWheelRows
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgTrackpadScroll(), locales.MsgMultiplierForTrackpadScrolling())
			if s.termTrackpadScale == 0 {
				s.termTrackpadScale = a.cfg.TermScrollPrecision
				if s.termTrackpadScale == 0 {
					s.termTrackpadScale = 1
				}
			}
			number := ui.NewSignal(s.termTrackpadScale)
			ui.Text(func() string { return fmt.Sprintf("%g", number.Get()) }).Style(style.TextColor(mutedColor))
			ui.Stepper(number, 0.25, 3, 0.25).Label(locales.MsgTrackpadScroll()).OnChange(func() {
				s.termTrackpadScale = number.Get()
				a.cfg.TermScrollPrecision = s.termTrackpadScale
				a.settingsChanged()
			})
		},
	)
	heading(locales.MsgShell())
	card(
		func() {
			labeled(locales.MsgShell(), locales.MsgTheShellTerminalsRun())
			input := ui.NewSignal(a.cfg.TermShell)
			ui.TextInput(input).Placeholder(locales.MsgLoginShell()).Label(locales.MsgTerminalShell()).Style(style.Width(200)).OnChange(func() {
				a.cfg.TermShell = input.Get()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgScrollback(), locales.MsgMegabytesOfOutputKeptAboveTheScreen())
			v := float64(a.cfg.TermScrollback)
			if v == 0 {
				v = 4
			}
			number := ui.NewSignal(v)
			ui.Text(func() string { return fmt.Sprintf("%d MB", int(number.Get())) }).Style(style.TextColor(mutedColor))
			ui.Stepper(number, 0, 64, 1).Label(locales.MsgScrollback()).OnChange(func() {
				v = number.Get()
				a.cfg.TermScrollback = int(v)
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgEnvironment(), locales.MsgExtraEnvironmentVariablesKEYValue())
			env := ui.NewSignalFunc(slices.Clone(a.cfg.TermEnv), slices.Equal)
			ui.Dynamic(func() {
				for i, kv := range env.Get() {
					idx := i
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text(kv).Style(style.FontSize(12), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
						ui.Button(locales.Remove()).Label(locales.MsgRemove() + kv).OnClick(func() {
							a.cfg.TermEnv = slices.Delete(slices.Clone(a.cfg.TermEnv), idx, idx+1)
							env.Set(a.cfg.TermEnv)
							a.settingsChanged()
						})
					})
				}
			})
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				draft := ui.NewSignal(s.envDraft)
				ui.TextInput(draft).Placeholder("KEY=value").Label(locales.MsgEnvironmentVariable()).Style(style.Width(200)).OnChange(func() {
					s.envDraft = draft.Get()
				})
				ui.Button(locales.MsgAdd()).OnClick(func() {
					if kv := strings.TrimSpace(a.settings.envDraft); strings.Contains(kv, "=") {
						a.cfg.TermEnv = append(slices.Clone(a.cfg.TermEnv), kv)
						env.Set(a.cfg.TermEnv)
						s.envDraft = ""
						draft.Set("")
						a.settingsChanged()
					}
				})
			})
		},
	)
}

func (a *App) externalTerminalPicker(selected, path *ui.Signal[string]) {
	sel := ui.SelectBase(selected)
	type iconState struct {
		count  int
		custom *ui.Bitmap
	}
	iconsReady := sampleSettings(func() iconState {
		icons := a.settings.terminalIcons
		return iconState{len(icons), icons["Custom App"]}
	})
	label := func(name string) {
		iconsReady.Get()
		if icon := a.settings.terminalIcons[name]; icon != nil {
			ui.Image(icon).Style(style.Width(18), style.Height(18), style.NoShrink(true))
		} else {
			symbolIcon(icons.Terminal, 18, colors().Muted).Style(style.NoShrink(true))
		}
		ui.Text(func() string {
			if name == "Custom App" && path.Get() != "" {
				return strings.TrimSuffix(filepath.Base(path.Get()), ".app")
			}
			return name
		}).Style(style.SingleLine(true), style.Ellipsis("…"))
	}
	sel.Trigger.Label(locales.MsgExternalTerminalApp()).Style(style.Gap(8), style.Padding(6, 10), style.Radius(8), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Align(style.Center)).Children(func() {
		ui.Dynamic(func() { label(selected.Get()) })
		symbolIcon(icons.Chevron, 10, colors().Muted)
	})
	sel.Trigger.OnChange(func() {
		a.cfg.ExternalTerminal = selected.Get()
		a.settingsChanged()
	})
	sel.Popup(func(panel ui.Element) {
		panel.Style(style.Padding(4), style.Radius(10), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Shadow(style.BoxShadow{Y: 8, Blur: 24, Color: style.RGBA(0, 0, 0, 0.15)})).Material(popoverGlass())
		for _, name := range externalTerminalNames {
			item := sel.Item(name).Style(style.Gap(8), style.Padding(6, 10), style.Radius(6), style.Align(style.Center), style.Focused(style.Background(style.Palette.Accent), style.TextColor(style.Palette.AccentText)))
			item.Children(func() { ui.Dynamic(func() { label(name) }) })
		}
	})
}
