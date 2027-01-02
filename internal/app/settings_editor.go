package app

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/config"
	"see/locales"
)

func (a *App) initFontValues() {
	s := &a.settings
	if s.fontValuesSet {
		return
	}
	s.fontValuesSet = true
	s.termFontSize = a.cfg.TerminalFontSize()
	s.termWeight = float64(a.cfg.TermFontWeight)
	if s.termWeight < 100 || s.termWeight > 900 {
		s.termWeight = 400
	}
	s.termHeight = a.cfg.TermLineHeight
}

func softWrapLanguageNames() []string {
	names := []string{"Plain Text"}
	for _, language := range editor.Languages() {
		names = append(names, language.Name)
	}
	names = append(names, cmakeLanguage.Name)
	slices.Sort(names)
	return slices.Compact(names)
}

func documentLanguageName(buf *editor.Buffer) string {
	if buf == nil || buf.Language() == nil {
		return "Plain Text"
	}
	return buf.Language().Name
}

// languageWrapRow is a language's row of the soft wrap list: its name,
// then whether it wraps as the global setting says, always, or never.
func (a *App) languageWrapRow(language string) {
	mode := 0
	if wrap, ok := a.cfg.SoftWrapByLanguage[language]; ok {
		if wrap {
			mode = 1
		} else {
			mode = 2
		}
	}
	ui.Row().Style(style.Width(style.Fill), style.MinHeight(32), style.Padding(3, 14), style.Gap(12), style.Align(style.Center)).Children(func() {
		ui.Text(language).Style(style.Grow(1), style.Shrink(1), style.SingleLine(true), style.Ellipsis("\u2026"), style.MinWidth(0))
		selection := ui.NewSignal(mode)
		ui.Segmented(selection,
			locales.Catalog.Format(i18n.Locale(), "msgWrapDefault", nil),
			locales.Catalog.Format(i18n.Locale(), "msgWrapEnabled", nil),
			locales.Catalog.Format(i18n.Locale(), "msgWrapDisabled", nil),
		).Label(locales.MsgWrapLines() + ": " + language).OnChange(func() {
			mode := selection.Get()
			if mode == 0 {
				delete(a.cfg.SoftWrapByLanguage, language)
			} else {
				if a.cfg.SoftWrapByLanguage == nil {
					a.cfg.SoftWrapByLanguage = make(map[string]bool)
				}
				a.cfg.SoftWrapByLanguage[language] = mode == 1
			}
			a.applyEditorPrefsAll()
			a.settingsChanged()
		})
	})
}

func (a *App) editorPane() {
	s := &a.settings
	a.initFontValues()
	s.lineNumbers = a.cfg.LineNumbers
	heading(locales.EditorDisplay())
	card(
		func() {
			labeled(locales.MsgLineNumbers(), locales.MsgRelativeNumbersCountFromTheCaretSLine())
			selection := ui.NewSignal(s.lineNumbers)
			ui.Segmented(selection, locales.MsgOn(), locales.MsgRelative(), locales.MsgOff()).Label(locales.MsgLineNumbers()).OnChange(func() {
				s.lineNumbers = selection.Get()
				a.cfg.LineNumbers = s.lineNumbers
				a.applyEditorPrefsAll()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgWrapLines(), locales.MsgLongLinesWrapAtTheEditorSWidth())
			on := ui.NewSignal(a.cfg.SoftWrap)
			settingsSwitch(on, locales.MsgWrapLines()).OnChange(func() {
				a.cfg.SoftWrap = on.Get()
				a.applyEditorPrefsAll()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.ShowInvisibles(), locales.ShowInvisiblesDescription())
			on := ui.NewSignal(a.cfg.ShowInvisibles)
			settingsSwitch(on, locales.ShowInvisibles()).OnChange(func() {
				a.cfg.ShowInvisibles = on.Get()
				a.applyEditorPrefsAll()
				a.settingsChanged()
			})
		},
		a.editorIndentSettingsRow,
		func() {
			labeled(locales.PageGuide(), locales.PageGuideDescription())
			draft := ui.NewSignal(strconv.Itoa(a.cfg.PageGuideColumn()))
			on := ui.NewSignal(a.cfg.EditorShowPageGuide)
			field := ui.TextInput(draft).Label(locales.PageGuideColumn()).Style(style.Width(64)).
				Disabled(func() bool { return !on.Get() })
			apply := func(n int) {
				n = max(1, min(n, config.MaxPageGuideColumn))
				draft.Set(strconv.Itoa(n))
				if a.cfg.EditorPageGuide != n {
					a.cfg.EditorPageGuide = n
					a.applyEditorPrefsAcrossWindows()
					a.settingsChanged()
				}
			}
			field.OnChange(func() {
				if n, err := strconv.Atoi(strings.TrimSpace(draft.Get())); err == nil && n >= 1 && n <= config.MaxPageGuideColumn {
					if a.cfg.EditorPageGuide != n {
						a.cfg.EditorPageGuide = n
						a.applyEditorPrefsAcrossWindows()
						a.settingsChanged()
					}
				}
			}).OnShortcut(0, ui.KeyUp, func() { apply(a.cfg.PageGuideColumn() + 1) }).
				OnShortcut(0, ui.KeyDown, func() { apply(a.cfg.PageGuideColumn() - 1) }).
				OnFocus(func(focused bool) {
					if !focused {
						draft.Set(strconv.Itoa(a.cfg.PageGuideColumn()))
					}
				})
			settingsSwitch(on, locales.ShowPageGuide()).OnChange(func() {
				a.cfg.EditorShowPageGuide = on.Get()
				a.applyEditorPrefsAcrossWindows()
				a.settingsChanged()
			})
		},
	)
	heading(locales.Catalog.Format(i18n.Locale(), "msgWrapLinesByLanguage", nil))
	ui.Text(locales.Catalog.Format(i18n.Locale(), "msgLanguageSoftWrapDescription", nil)).Style(style.FontSize(12), style.TextColor(mutedColor), style.Padding(0, 4, 0, 4))
	languages := softWrapLanguageNames()
	list := ui.Column().Style(style.Width(style.Fill), style.MaxHeight(280), style.Radius(10), style.Background(settingsCardColor))
	list.Children(func() {
		s.softWrapList = ui.List(languages, func(language string) string { return language }, func(language string, _ ui.ListRow) {
			a.languageWrapRow(language)
		}).Style(style.Grow(1), style.Width(style.Fill)).Label(locales.Catalog.Format(i18n.Locale(), "msgWrapLinesByLanguage", nil))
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
	a.fontPreview(false)
	card(
		func() { a.fontPicker(false) },
		func() {
			labeled(locales.MsgFontSize(), locales.MsgTheEditorSFontSize())
			number := ui.NewSignal(a.cfg.EditorFontSize())
			if s.fontRevision != nil {
				ui.Watch(func() float64 {
					s.readFontRevision()
					return a.cfg.EditorFontSize()
				}, func(size, _ float64) { number.Set(size) })
			}
			ui.Text(func() string { return fmt.Sprintf("%g pt", number.Get()) }).Style(style.TextColor(mutedColor))
			ui.Stepper(number, 9, 28, 1).Label(locales.MsgFontSize()).OnChange(func() {
				a.setEditorFontSize(number.Get())
			})
		},
		func() {
			labeled(locales.MsgFontWeight(), locales.MsgTheWeightOfRegularEditorText())
			weight := float64(a.cfg.EditorFontWeight)
			if weight == 0 {
				weight = 400
			}
			number := ui.NewSignal(weight)
			ui.Text(func() string { return fmt.Sprintf("%g", number.Get()) }).Style(style.TextColor(mutedColor))
			ui.Stepper(number, 100, 900, 100).Label(locales.MsgEditorFontWeight()).OnChange(func() {
				weight = number.Get()
				a.cfg.EditorFontWeight = int(weight)
				a.applyEditorPrefsAll()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgLineHeight(), locales.MsgExtraSpaceBetweenEditorRows())
			height := a.cfg.EditorLineHeight
			if height == 0 {
				height = 1.5
			}
			number := ui.NewSignal(height)
			ui.Text(func() string { return fmt.Sprintf("%g", number.Get()) }).Style(style.TextColor(mutedColor))
			ui.Stepper(number, 1, 3, 0.1).Label(locales.MsgEditorLineHeight()).OnChange(func() {
				height = number.Get()
				a.cfg.EditorLineHeight = height
				a.applyEditorPrefsAcrossWindows()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgLigatures(), locales.MsgCombineSupportedCharacterSequences())
			enabled := !a.cfg.EditorNoLigatures
			on := ui.NewSignal(enabled)
			settingsSwitch(on, locales.MsgLigatures()).OnChange(func() {
				enabled = on.Get()
				a.cfg.EditorNoLigatures = !enabled
				a.applyEditorPrefsAll()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgFontSmoothing(), locales.MsgDrawEditorTextWithAThickerStrokeOn())
			on := ui.NewSignal(a.cfg.EditorThicken)
			settingsSwitch(on, locales.MsgFontSmoothing()).OnChange(func() {
				a.cfg.EditorThicken = on.Get()
				a.applyEditorPrefsAll()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgFontFeatures(), locales.MsgCommaSeparatedOpenTypeFeatures())
			if a.settings.editorFeaturesDraft == "" && len(a.cfg.EditorFontFeatures) > 0 {
				a.settings.editorFeaturesDraft = strings.Join(a.cfg.EditorFontFeatures, ", ")
			}
			input := ui.NewSignal(a.settings.editorFeaturesDraft)
			ui.TextInput(input).Label(locales.MsgEditorFontFeatures()).Style(style.Width(170)).OnChange(func() {
				a.settings.editorFeaturesDraft = input.Get()
				var feats []string
				for _, f := range strings.Split(a.settings.editorFeaturesDraft, ",") {
					f = strings.TrimSpace(f)
					if f != "" {
						feats = append(feats, f)
					}
				}
				a.cfg.EditorFontFeatures = feats
				a.applyEditorPrefsAll()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgParameterHelp(), locales.MsgParameterHelpDescription())
			mode := a.cfg.ParameterHelp
			if mode == "" {
				mode = "trigger"
			}
			i := map[string]int{"always": 0, "trigger": 1, "off": 2}[mode]
			selection := ui.NewSignal(i)
			ui.Segmented(selection, locales.MsgAlways(), locales.MsgOnTrigger(), locales.MsgOff()).Label(locales.MsgParameterHelp()).OnChange(func() {
				i = selection.Get()
				a.cfg.ParameterHelp = []string{"always", "trigger", "off"}[i]
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.FoldImportsOnOpen(), locales.FoldImportsOnOpenDescription())
			on := ui.NewSignal(a.cfg.EditorFoldImports)
			settingsSwitch(on, locales.FoldImportsOnOpen()).OnChange(func() {
				a.cfg.EditorFoldImports = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.RenderDocComments(), locales.RenderDocCommentsDescription())
			enabled := !a.cfg.HideDocComments
			on := ui.NewSignal(enabled)
			settingsSwitch(on, locales.RenderDocComments()).OnChange(func() {
				enabled = on.Get()
				a.cfg.HideDocComments = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.HighlightSymbolOccurrences(), locales.HighlightSymbolOccurrencesDescription())
			enabled := !a.cfg.HideSymbolHighlights
			on := ui.NewSignal(enabled)
			settingsSwitch(on, locales.HighlightSymbolOccurrences()).OnChange(func() {
				enabled = on.Get()
				a.cfg.HideSymbolHighlights = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.ShowMinimap(), locales.MinimapDescription())
			enabled := !a.cfg.HideMinimap
			on := ui.NewSignal(enabled)
			settingsSwitch(on, locales.ShowMinimap()).OnChange(func() {
				enabled = on.Get()
				a.cfg.HideMinimap = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.ReadingPositionPin(), locales.ReadingPositionPinDescription())
			enabled := !a.cfg.HideReadingPin
			on := ui.NewSignal(enabled)
			settingsSwitch(on, locales.ReadingPositionPin()).OnChange(func() {
				enabled = on.Get()
				a.cfg.HideReadingPin = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(logText("showInlineBlame"), logText("inlineBlameDescription"))
			enabled := !a.cfg.HideInlineBlame
			on := ui.NewSignal(enabled)
			settingsSwitch(on, logText("showInlineBlame")).OnChange(func() {
				enabled = on.Get()
				a.cfg.HideInlineBlame = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(logText("showTypeHints"), logText("typeHintsDescription"))
			enabled := !a.cfg.HideTypeHints
			on := ui.NewSignal(enabled)
			settingsSwitch(on, logText("showTypeHints")).OnChange(func() {
				enabled = on.Get()
				a.cfg.HideTypeHints = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(logText("showInlineDiagnostics"), logText("inlineDiagnosticsDescription"))
			enabled := !a.cfg.HideInlineDiagnostics
			on := ui.NewSignal(enabled)
			settingsSwitch(on, logText("showInlineDiagnostics")).OnChange(func() {
				enabled = on.Get()
				a.cfg.HideInlineDiagnostics = !enabled
				a.settingsChanged()
			})
		},
	)
}

// settingHint keeps explanatory text within reach without expanding every switch row.
func settingHint(label, detail string) {
	ui.Row().Style(style.Grow(1), style.Shrink(1), style.Gap(4), style.Align(style.Center)).Children(func() {
		ui.Text(label).Style(style.Shrink(1))
		info := ui.ButtonBase().Style(style.Width(22), style.Height(22), style.Align(style.Center), style.Justify(style.Center)).Label(label + ": " + detail).Tooltip(detail)
		open := ui.NewSignal(false)
		info.OnClick(func() { open.Set(!open.Get()) }).Children(func() {
			symbolIcon(icons.Info, 14, colors().Muted)
		})
		ui.Popover(info, open, func(panel ui.Element) {
			panel.Children(func() { ui.Text(detail).Style(style.MaxWidth(240), style.Padding(8, 10)) })
		})
	})
}
