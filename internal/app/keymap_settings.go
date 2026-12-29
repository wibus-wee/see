package app

import (
	"errors"
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/locales"
)

// shortcutsPane is the Shortcuts settings pane: a keymap preset, a VS
// Code keybindings.json import, and every command of the unified table
// with a recorder that writes an override to Config.Shortcuts.
func (a *App) shortcutsPane() {
	presets := []string{"default", "vscode", "xcode", "sublime"}
	curPreset := 0
	for i, p := range presets {
		if strings.EqualFold(a.cfg.KeymapPreset, p) {
			curPreset = i
			break
		}
	}
	presetSig := ui.NewSignal(curPreset)
	rev := ui.NewSignal(0)
	bump := func() { rev.Set(rev.Peek() + 1) }

	card(
		func() {
			labeled(locales.KeymapPreset(), locales.KeymapPresetHint())
			ui.Segmented(presetSig, "See Default", "VS Code", "Xcode", "Sublime").Label(locales.KeymapPreset()).OnChange(func() {
				a.cfg.KeymapPreset = presets[presetSig.Get()]
				a.setKeymapChanged()
				bump()
			})
		},
		func() {
			labeled("VS Code Keymap", "Import keybindings from a keybindings.json file")
			ui.Button("Import Keymap…").OnClick(func() {
				pick := a.host.PickFile
				a.safeGo("app/settings/shortcutsPane", func() {
					p, err := pick()
					a.post.Post(func() {
						if err != nil || p == "" {
							return
						}
						n, err := a.ImportVSCodeKeymap(p)
						if err != nil {
							a.fail(err.Error())
							return
						}
						a.flash(fmt.Sprintf("Imported %d shortcuts", n))
						bump()
					})
				})
			})
		},
		func() {
			labeled("Custom Shortcuts", "Record a new key, clear it, or reset it to the preset default")
			ui.Button("Reset All").Disabled(len(a.cfg.Shortcuts) == 0).OnClick(func() {
				a.resetAllShortcuts()
				bump()
			})
		},
	)

	ui.Dynamic(func() {
		rev.Get()
		if conflicts := a.shortcutConflicts(); len(conflicts) > 0 {
			rows := make([]func(), 0, len(conflicts))
			for _, conflict := range conflicts {
				conflict := conflict
				rows = append(rows, func() {
					ui.Text(conflict).Style(style.TextColor(errColor()), style.FontSize(12))
				})
			}
			heading("Shortcut Conflicts")
			card(rows...)
		}
		cmds := commands()
		rows := make([]func(), 0, len(cmds))
		for _, cmd := range cmds {
			cmd := cmd
			rows = append(rows, func() { a.shortcutSettingRow(cmd, bump) })
		}
		card(rows...)
	})
}

func (a *App) shortcutSettingRow(cmd command, bump func()) {
	id := cmd.id
	label := commandLabel(id)
	value := ui.NewSignal(a.resolvedShortcut(cmd))
	modified := a.commandHasOverride(id, false)
	_, isEditor := editorActionDefByID(id)
	detail := ""
	switch {
	case modified:
		if def := a.commandDefaultDisplay(cmd); def != "" {
			detail = "Default: " + def
		} else {
			detail = "No default"
		}
	case isEditor:
		detail = "Editor action"
	}
	placeholder := func() string {
		if !modified && commandChordSpec(id) != "" {
			return commandChordDisplayForGoos(id, runtime.GOOS)
		}
		return "Unassigned"
	}
	labeled(label, detail)
	a.shortcutRecorderField("Shortcut for "+label, value, placeholder,
		func(cand shortcutBinding) error {
			if why := a.shortcutConflict(id, cand.mods, cand.key); why != "" {
				return errors.New(why)
			}
			return nil
		},
		func(cand shortcutBinding) {
			a.setCommandShortcut(id, cand)
			bump()
		},
	)
	if value.Peek().bound {
		ui.Button("Clear").Label("Clear shortcut for " + label).Style(shortcutRowButtonStyle()).OnClick(func() {
			a.setCommandShortcut(id, shortcutBinding{})
			bump()
		})
	}
	if modified {
		ui.Button("Reset").Label("Reset shortcut for " + label).Style(shortcutRowButtonStyle()).OnClick(func() {
			a.resetCommandShortcut(id)
			bump()
		})
	}
}

func shortcutRowButtonStyle() style.Attr {
	return style.Of(style.Height(26), style.Padding(0, 8), style.Radius(6), style.Background(pillColor()), style.NoShrink(true))
}

// shortcutRecorderField is the settings field that records a shortcut:
// a click focuses it and starts recording, the next key with a modifier
// other than Shift (or a function key) is validated and stored, Escape
// cancels, Backspace or Delete clears it to unbound. It draws every key
// MyGo's ui.ShortcutText leaves out too, such as brackets and arrows.
func (a *App) shortcutRecorderField(label string, value *ui.Signal[shortcutBinding], placeholder func() string, validate func(shortcutBinding) error, onChange func(shortcutBinding)) ui.Element {
	recording := ui.NewSignal(false)
	message := ui.NewSignal("")
	shown := func() string {
		if recording.Get() {
			if m := message.Get(); m != "" {
				return m
			}
			return "Press shortcut…"
		}
		if v := value.Get(); v.bound && v.key != 0 {
			return shortcutDisplay(v.mods, v.key)
		}
		return placeholder()
	}
	var field ui.Element
	start := func() {
		message.Set("")
		recording.Set(true)
		field.Focus()
	}
	stop := func() {
		recording.Set(false)
		message.Set("")
	}
	field = ui.ButtonBase().
		Label(label).
		Role(ui.RoleButton).
		KeepFocus().
		Tooltip("Click, then press a shortcut; Backspace clears, Escape cancels").
		Style(style.Width(150), style.Height(28), style.Radius(6), style.Background(pillColor()), style.Align(style.Center), style.Justify(style.Center), style.Padding(0, 8), style.NoShrink(true)).
		OnClick(start).
		OnFocus(func(in bool) {
			if !in {
				stop()
			}
		}).
		OnKey(func(ev ui.KeyEvent) bool {
			if !recording.Peek() {
				return false
			}
			if ev.Key == ui.KeyUnknown {
				return true
			}
			if ev.Key == ui.KeyTab && ev.Mods&^ui.Shift == 0 {
				stop()
				return false
			}
			if ev.Key == ui.KeyEscape && ev.Mods == 0 {
				stop()
				return true
			}
			if (ev.Key == ui.KeyBackspace || ev.Key == ui.KeyDelete) && ev.Mods == 0 {
				cand := shortcutBinding{}
				value.Set(cand)
				stop()
				onChange(cand)
				return true
			}
			mods := ev.Mods & (ui.Cmd | ui.Ctrl | ui.Alt | ui.Shift)
			cand := shortcutBinding{mods: mods, key: ev.Key, bound: true}
			if !recordableShortcut(cand) {
				return true
			}
			if cand == value.Peek() {
				stop()
				return true
			}
			if validate != nil {
				if err := validate(cand); err != nil {
					message.Set(err.Error())
					return true
				}
			}
			value.Set(cand)
			stop()
			if onChange != nil {
				onChange(cand)
			}
			return true
		})
	field.Children(func() {
		ui.Text(shown).Style(
			style.FontSize(12),
			style.TextColor(func() style.Color {
				if recording.Get() && message.Get() != "" {
					return errColor()
				}
				if recording.Get() || !value.Get().bound {
					return mutedColor()
				}
				return colors().Text
			}),
			style.SingleLine(true),
			style.Ellipsis("…"),
		)
	})
	return field
}

// recordableShortcut reports whether a recorded key can be a shortcut:
// a function key, or any other key with a modifier besides Shift, which
// alone types a character.
func recordableShortcut(b shortcutBinding) bool {
	if !b.bound || b.key == 0 || keyDisplayName(b.key) == "" {
		return false
	}
	if b.key >= ui.KeyF1 && b.key <= ui.KeyF12 {
		return true
	}
	return b.mods&^ui.Shift != 0
}
