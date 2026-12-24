package app

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/egoist/mygo/ui"
)

// keymapPresetOverrides returns command shortcut overrides (commandID -> "mods+key"
// strings such as "Cmd+Shift+F") for non-default presets.
func keymapPresetOverrides(preset string) map[string]string {
	switch preset {
	case "vscode":
		return map[string]string{
			"file.openQuickly":         "Cmd+P",
			"workbench.commandPalette": "Cmd+Shift+P",
			"terminal.toggle":          "Ctrl+`",
			"navigator.toggle":         "Cmd+B",
		}
	case "xcode":
		return map[string]string{
			"file.openQuickly":         "Cmd+Shift+O",
			"workbench.commandPalette": "Cmd+Shift+P",
			"navigator.toggle":         "Cmd+0",
			"terminal.toggle":          "Cmd+Shift+Y",
		}
	case "sublime":
		return map[string]string{
			"file.openQuickly":         "Cmd+P",
			"workbench.commandPalette": "Cmd+Shift+P",
			"navigator.toggle":         "Cmd+K",
			"symbols.file":             "Cmd+R",
		}
	default:
		return nil
	}
}

// commandShortcut resolves the active shortcut for cmd after applying preset
// defaults and user overrides from Config.Shortcuts.
func (a *App) commandShortcut(cmd command) (modsLabel, keyLabel string, mods ui.Modifiers, key ui.Key) {
	if a != nil && a.cfg != nil {
		if spec := strings.TrimSpace(a.cfg.Shortcuts[cmd.id]); spec != "" {
			if pm, pk, ml, kl, ok := parseShortcutSpec(spec); ok {
				return ml, kl, pm, pk
			}
		}
		if presetMap := keymapPresetOverrides(a.cfg.KeymapPreset); presetMap != nil {
			if spec := presetMap[cmd.id]; spec != "" {
				if pm, pk, ml, kl, ok := parseShortcutSpec(spec); ok {
					return ml, kl, pm, pk
				}
			}
		}
	}
	return cmd.mods, cmd.key, cmd.shortcutMods, cmd.shortcutKey
}

func parseShortcutSpec(spec string) (mods ui.Modifiers, key ui.Key, modsLabel, keyLabel string, ok bool) {
	parts := strings.Split(spec, "+")
	if len(parts) == 0 {
		return 0, 0, "", "", false
	}
	var labelParts []string
	for i := 0; i < len(parts)-1; i++ {
		p := strings.TrimSpace(parts[i])
		switch strings.ToLower(p) {
		case "cmd", "meta", "super":
			mods |= ui.Cmd
			labelParts = append(labelParts, "Cmd+")
		case "ctrl", "control":
			mods |= ui.Ctrl
			labelParts = append(labelParts, "Ctrl+")
		case "shift":
			mods |= ui.Shift
			labelParts = append(labelParts, "Shift+")
		case "alt", "option", "opt":
			mods |= ui.Alt
			labelParts = append(labelParts, "Alt+")
		}
	}
	rawKey := strings.TrimSpace(parts[len(parts)-1])
	k, kl, found := parseUIKey(rawKey)
	if !found {
		return 0, 0, "", "", false
	}
	return mods, k, strings.Join(labelParts, ""), kl, true
}

func parseUIKey(s string) (ui.Key, string, bool) {
	upper := strings.ToUpper(strings.TrimSpace(s))
	if len(upper) == 1 && upper[0] >= 'A' && upper[0] <= 'Z' {
		return ui.KeyA + ui.Key(upper[0]-'A'), upper, true
	}
	if len(upper) == 1 && upper[0] >= '0' && upper[0] <= '9' {
		return ui.Key0 + ui.Key(upper[0]-'0'), upper, true
	}
	switch upper {
	case "`", "BACKQUOTE":
		return ui.KeyBackquote, "`", true
	case "-", "MINUS":
		return ui.KeyMinus, "-", true
	case "=", "EQUAL":
		return ui.KeyEqual, "=", true
	case "ENTER", "RETURN":
		return ui.KeyEnter, "Return", true
	case "SPACE":
		return ui.KeySpace, "Space", true
	case "TAB":
		return ui.KeyTab, "Tab", true
	case "F2":
		return ui.KeyF2, "F2", true
	case "F6":
		return ui.KeyF6, "F6", true
	case "F8":
		return ui.KeyF8, "F8", true
	case "F12":
		return ui.KeyF12, "F12", true
	}
	return 0, "", false
}

// ImportVSCodeKeymap imports supported command shortcuts read-only from a
// VS Code keybindings.json file into Config.Shortcuts.
func (a *App) ImportVSCodeKeymap(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	var entries []struct {
		Key     string `json:"key"`
		Command string `json:"command"`
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return 0, err
	}
	if a.cfg.Shortcuts == nil {
		a.cfg.Shortcuts = map[string]string{}
	}
	cmdMap := map[string]string{
		"workbench.action.quickOpen":               "file.openQuickly",
		"workbench.action.showCommands":            "workbench.commandPalette",
		"workbench.action.toggleSidebarVisibility": "navigator.toggle",
		"workbench.action.terminal.toggleTerminal": "terminal.toggle",
		"workbench.action.findInFiles":             "search.workspace",
	}
	count := 0
	for _, e := range entries {
		if target, ok := cmdMap[e.Command]; ok && strings.TrimSpace(e.Key) != "" {
			if _, _, _, _, valid := parseShortcutSpec(e.Key); valid {
				a.cfg.Shortcuts[target] = e.Key
				count++
			}
		}
	}
	if count > 0 {
		a.settingsChanged()
	}
	return count, nil
}
