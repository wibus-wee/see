package app

import (
	"encoding/json"
	"os"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"
)

// A shortcut is stored in Config.Shortcuts and in the keymap presets as
// "Cmd+Shift+P": Cmd is the platform's primary modifier (Command on
// macOS, Control elsewhere), Ctrl is Control, and the key is a letter, a
// digit, a function key, a punctuation mark, or a name such as Up or
// Space. parseShortcutSpec accepts the spellings users and VS Code write
// too, such as "cmd+alt+down" or "Super+K".

// shortcutBinding is a resolved shortcut: bound is false when a command
// has none.
type shortcutBinding struct {
	mods  ui.Modifiers
	key   ui.Key
	bound bool
}

func (b shortcutBinding) isZero() bool { return !b.bound || b.key == 0 }

// parseShortcutSpec reads a shortcut spec for the platform the app runs
// on.
func parseShortcutSpec(spec string) (ui.Modifiers, ui.Key, string, string, bool) {
	return parseShortcutSpecForGoos(spec, runtime.GOOS)
}

// parseShortcutSpecForGoos reads spec, resolving Cmd as goos's primary
// modifier: Super on darwin, Control elsewhere. modsLabel is the label
// form effectiveShortcutModifiers turns back into modifiers, keyLabel
// the key as the UI shows it.
func parseShortcutSpecForGoos(spec, goos string) (mods ui.Modifiers, key ui.Key, modsLabel, keyLabel string, ok bool) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return 0, 0, "", "", false
	}
	parts := splitShortcutSpec(spec)
	if len(parts) == 0 {
		return 0, 0, "", "", false
	}
	for _, raw := range parts[:len(parts)-1] {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "cmd", "command", "cmdorctrl", "commandorcontrol":
			if goos == "darwin" {
				mods |= ui.Super
			} else {
				mods |= ui.Ctrl
			}
		case "super", "meta", "win":
			mods |= ui.Super
		case "ctrl", "control":
			mods |= ui.Ctrl
		case "alt", "option", "opt", "altgr":
			mods |= ui.Alt
		case "shift":
			mods |= ui.Shift
		default:
			return 0, 0, "", "", false
		}
	}
	rawKey := strings.TrimSpace(parts[len(parts)-1])
	k, kl, found := parseUIKey(rawKey)
	if !found {
		return 0, 0, "", "", false
	}
	return mods, k, modifiersLabel(mods, goos), kl, true
}

// splitShortcutSpec splits "Cmd+Shift+P" on the plus signs between
// modifiers, keeping a final "+" key.
func splitShortcutSpec(spec string) []string {
	if strings.HasSuffix(spec, "++") {
		parts := strings.Split(spec, "+")
		return append(parts[:len(parts)-2], "+")
	}
	return strings.Split(spec, "+")
}

// modifiersLabel writes mods in the label form commands in the table
// use, so effectiveShortcutModifiers reads it back the same way.
func modifiersLabel(mods ui.Modifiers, goos string) string {
	var b strings.Builder
	if goos == "darwin" {
		if mods&ui.Super != 0 {
			b.WriteString("Cmd+")
		}
		if mods&ui.Ctrl != 0 {
			b.WriteString("Ctrl+")
		}
	} else if mods&ui.Ctrl != 0 {
		b.WriteString("Cmd+")
	}
	if mods&ui.Alt != 0 {
		b.WriteString("Alt+")
	}
	if mods&ui.Shift != 0 {
		b.WriteString("Shift+")
	}
	return b.String()
}

// parseUIKey reads a key name or mark as specs write it.
func parseUIKey(s string) (ui.Key, string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, "", false
	}
	upper := strings.ToUpper(s)
	if len(upper) == 1 {
		c := upper[0]
		if c >= 'A' && c <= 'Z' {
			return ui.KeyA + ui.Key(c-'A'), upper, true
		}
		if c >= '0' && c <= '9' {
			return ui.Key0 + ui.Key(c-'0'), upper, true
		}
	}
	if len(upper) >= 2 && upper[0] == 'F' {
		if n, ok := parseSmallInt(upper[1:]); ok && n >= 1 && n <= 12 {
			return ui.KeyF1 + ui.Key(n-1), "F" + upper[1:], true
		}
	}
	switch strings.ToLower(s) {
	case "`", "backquote", "grave":
		return ui.KeyBackquote, "`", true
	case "-", "minus":
		return ui.KeyMinus, "-", true
	case "=", "equal":
		return ui.KeyEqual, "=", true
	case ",", "comma":
		return ui.KeyComma, ",", true
	case ".", "period", "dot":
		return ui.KeyPeriod, ".", true
	case "/", "slash":
		return ui.KeySlash, "/", true
	case ";", "semicolon":
		return ui.KeySemicolon, ";", true
	case "'", "quote", "apostrophe":
		return ui.KeyQuote, "'", true
	case "[", "bracketleft", "leftbracket":
		return ui.KeyBracketLeft, "[", true
	case "]", "bracketright", "rightbracket":
		return ui.KeyBracketRight, "]", true
	case "\\", "backslash":
		return ui.KeyBackslash, "\\", true
	case "up", "↑", "arrowup":
		return ui.KeyUp, "↑", true
	case "down", "↓", "arrowdown":
		return ui.KeyDown, "↓", true
	case "left", "←", "arrowleft":
		return ui.KeyLeft, "←", true
	case "right", "→", "arrowright":
		return ui.KeyRight, "→", true
	case "enter", "return", "↩":
		return ui.KeyEnter, keyDisplayName(ui.KeyEnter), true
	case "space":
		return ui.KeySpace, "Space", true
	case "tab":
		return ui.KeyTab, "Tab", true
	case "backspace":
		return ui.KeyBackspace, "Backspace", true
	case "delete", "del":
		return ui.KeyDelete, "Delete", true
	case "insert", "ins":
		return ui.KeyInsert, "Insert", true
	case "escape", "esc":
		return ui.KeyEscape, "Escape", true
	case "home":
		return ui.KeyHome, "Home", true
	case "end":
		return ui.KeyEnd, "End", true
	case "pageup":
		return ui.KeyPageUp, "PageUp", true
	case "pagedown":
		return ui.KeyPageDown, "PageDown", true
	}
	return 0, "", false
}

func parseSmallInt(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int(r-'0')
	}
	return n, true
}

// keyDisplayName is how the UI shows a key.
func keyDisplayName(k ui.Key) string {
	switch {
	case k >= ui.KeyA && k <= ui.KeyZ:
		return string(rune('A' + k - ui.KeyA))
	case k >= ui.Key0 && k <= ui.Key9:
		return string(rune('0' + k - ui.Key0))
	case k >= ui.KeyF1 && k <= ui.KeyF12:
		return "F" + itoa(int(k-ui.KeyF1)+1)
	}
	switch k {
	case ui.KeyEnter:
		return "Return"
	case ui.KeyEscape:
		return "Escape"
	case ui.KeyBackspace:
		return "Backspace"
	case ui.KeyTab:
		return "Tab"
	case ui.KeySpace:
		return "Space"
	case ui.KeyDelete:
		return "Delete"
	case ui.KeyInsert:
		return "Insert"
	case ui.KeyHome:
		return "Home"
	case ui.KeyEnd:
		return "End"
	case ui.KeyPageUp:
		return "PageUp"
	case ui.KeyPageDown:
		return "PageDown"
	case ui.KeyUp:
		return "↑"
	case ui.KeyDown:
		return "↓"
	case ui.KeyLeft:
		return "←"
	case ui.KeyRight:
		return "→"
	case ui.KeyMinus:
		return "-"
	case ui.KeyEqual:
		return "="
	case ui.KeyComma:
		return ","
	case ui.KeyPeriod:
		return "."
	case ui.KeySlash:
		return "/"
	case ui.KeySemicolon:
		return ";"
	case ui.KeyQuote:
		return "'"
	case ui.KeyBracketLeft:
		return "["
	case ui.KeyBracketRight:
		return "]"
	case ui.KeyBackslash:
		return "\\"
	case ui.KeyBackquote:
		return "`"
	}
	return ""
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// shortcutSpecFromKey writes a shortcut as config and presets store it.
func shortcutSpecFromKey(mods ui.Modifiers, key ui.Key) string {
	keyName := keySpecName(key)
	if keyName == "" {
		return ""
	}
	var parts []string
	if runtime.GOOS == "darwin" {
		if mods&ui.Cmd != 0 {
			parts = append(parts, "Cmd")
		}
		if mods&ui.Ctrl != 0 {
			parts = append(parts, "Ctrl")
		}
	} else {
		if mods&ui.Cmd != 0 {
			parts = append(parts, "Cmd")
		}
		if mods&ui.Super != 0 {
			parts = append(parts, "Super")
		}
	}
	if mods&ui.Alt != 0 {
		parts = append(parts, "Alt")
	}
	if mods&ui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	parts = append(parts, keyName)
	return strings.Join(parts, "+")
}

// keySpecName is a key's name in specs: ASCII and unambiguous for the
// parser, such as Up, Backspace or [.
func keySpecName(k ui.Key) string {
	switch {
	case k >= ui.KeyA && k <= ui.KeyZ:
		return string(rune('A' + k - ui.KeyA))
	case k >= ui.Key0 && k <= ui.Key9:
		return string(rune('0' + k - ui.Key0))
	case k >= ui.KeyF1 && k <= ui.KeyF12:
		return "F" + itoa(int(k-ui.KeyF1)+1)
	}
	switch k {
	case ui.KeyUp:
		return "Up"
	case ui.KeyDown:
		return "Down"
	case ui.KeyLeft:
		return "Left"
	case ui.KeyRight:
		return "Right"
	case ui.KeyEnter:
		return "Enter"
	case ui.KeySpace:
		return "Space"
	case ui.KeyTab:
		return "Tab"
	case ui.KeyBackspace:
		return "Backspace"
	case ui.KeyDelete:
		return "Delete"
	case ui.KeyInsert:
		return "Insert"
	case ui.KeyEscape:
		return "Escape"
	case ui.KeyHome:
		return "Home"
	case ui.KeyEnd:
		return "End"
	case ui.KeyPageUp:
		return "PageUp"
	case ui.KeyPageDown:
		return "PageDown"
	case ui.KeyMinus:
		return "-"
	case ui.KeyEqual:
		return "="
	case ui.KeyComma:
		return ","
	case ui.KeyPeriod:
		return "."
	case ui.KeySlash:
		return "/"
	case ui.KeySemicolon:
		return ";"
	case ui.KeyQuote:
		return "'"
	case ui.KeyBracketLeft:
		return "["
	case ui.KeyBracketRight:
		return "]"
	case ui.KeyBackslash:
		return "\\"
	case ui.KeyBackquote:
		return "`"
	}
	return ""
}

// shortcutDisplay writes a shortcut as the UI shows it: ⌥⌘K on macOS,
// Ctrl+Alt+K elsewhere.
func shortcutDisplay(mods ui.Modifiers, key ui.Key) string {
	return shortcutDisplayForGoos(mods, key, runtime.GOOS)
}

func shortcutDisplayForGoos(mods ui.Modifiers, key ui.Key, goos string) string {
	name := keyDisplayName(key)
	if name == "" {
		return ""
	}
	if goos == "darwin" {
		var b strings.Builder
		if mods&ui.Ctrl != 0 {
			b.WriteString("⌃")
		}
		if mods&ui.Alt != 0 {
			b.WriteString("⌥")
		}
		if mods&ui.Shift != 0 {
			b.WriteString("⇧")
		}
		if mods&ui.Cmd != 0 {
			b.WriteString("⌘")
		}
		b.WriteString(name)
		return b.String()
	}
	var b strings.Builder
	if mods&ui.Cmd != 0 {
		b.WriteString("Ctrl+")
	}
	if mods&ui.Super != 0 {
		b.WriteString("Super+")
	}
	if mods&ui.Alt != 0 {
		b.WriteString("Alt+")
	}
	if mods&ui.Shift != 0 {
		b.WriteString("Shift+")
	}
	b.WriteString(name)
	return b.String()
}

// keymapPresetOverrides returns command shortcut overrides (commandID ->
// shortcut spec, "" to unbind a default) for non-default presets.
func keymapPresetOverrides(preset string) map[string]string {
	return keymapPresetOverridesFor(preset, runtime.GOOS)
}

func keymapPresetOverridesFor(preset, goos string) map[string]string {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "vscode":
		m := map[string]string{
			"file.openQuickly":         "Cmd+P",
			"workbench.commandPalette": "Cmd+Shift+P",
			"terminal.toggle":          "Ctrl+`",
			"navigator.toggle":         "Cmd+B",
			// VS Code's editor keys keep their meanings: Select Next
			// Match, Select All Occurrences, Copy Line Up/Down, Move
			// Line Up/Down and Add Cursor Above/Below. The See commands
			// that owned those chords give them up under this preset.
			"selection.nextOccurrence": "Cmd+D",
			"selection.allOccurrences": "Cmd+Shift+L",
			"editorGroup.addRight":     "",
			"git.showLog":              "",
			"selection.expand":         "",
			"selection.shrink":         "",
			"edit.duplicateLinesUp":    "Alt+Shift+Up",
			"edit.duplicateLinesDown":  "Alt+Shift+Down",
			"selection.addCursorAbove": "Alt+Cmd+Up",
			"selection.addCursorBelow": "Alt+Cmd+Down",
			"review.previousFile":      "",
			"review.nextFile":          "",
			"edit.moveLinesUp":         "Alt+Up",
			"edit.moveLinesDown":       "Alt+Down",
			"method.previous":          "",
			"method.next":              "",
		}
		if goos == "darwin" {
			m["selection.previousOccurrence"] = "Ctrl+Cmd+D"
		}
		return m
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

// resolveCommandShortcut resolves cmd's active shortcut: user override,
// then preset (including an explicit "" unbind), then the command's own
// default.
func resolveCommandShortcut(cmd command, preset string, overrides map[string]string, goos string) shortcutBinding {
	if spec, ok := overrides[cmd.id]; ok {
		if strings.TrimSpace(spec) == "" {
			return shortcutBinding{}
		}
		if mods, key, _, _, valid := parseShortcutSpecForGoos(spec, goos); valid {
			return shortcutBinding{mods: mods, key: key, bound: true}
		}
	}
	if presetMap := keymapPresetOverridesFor(preset, goos); presetMap != nil {
		if spec, ok := presetMap[cmd.id]; ok {
			if strings.TrimSpace(spec) == "" {
				return shortcutBinding{}
			}
			if mods, key, _, _, valid := parseShortcutSpecForGoos(spec, goos); valid {
				return shortcutBinding{mods: mods, key: key, bound: true}
			}
		}
	}
	if cmd.shortcutKey != 0 {
		return shortcutBinding{mods: cmd.shortcutMods, key: cmd.shortcutKey, bound: true}
	}
	return shortcutBinding{}
}

func (a *App) keymapPreset() string {
	if a == nil || a.cfg == nil {
		return ""
	}
	return a.cfg.KeymapPreset
}

func (a *App) shortcutOverrides() map[string]string {
	if a == nil || a.cfg == nil {
		return nil
	}
	return a.cfg.Shortcuts
}

func (a *App) resolvedShortcut(cmd command) shortcutBinding {
	return resolveCommandShortcut(cmd, a.keymapPreset(), a.shortcutOverrides(), runtime.GOOS)
}

// commandShortcut resolves the active shortcut for cmd after applying
// preset defaults and user overrides from Config.Shortcuts. The two
// strings are labels for callers that still render a shortcut as text.
func (a *App) commandShortcut(cmd command) (modsLabel, keyLabel string, mods ui.Modifiers, key ui.Key) {
	b := a.resolvedShortcut(cmd)
	if !b.bound || b.key == 0 {
		return "", "", 0, 0
	}
	return modifiersLabel(b.mods, runtime.GOOS), keyDisplayName(b.key), b.mods, b.key
}

// commandShortcutDisplay is the shortcut the UI shows for cmd: its
// resolved key, else a chord default such as fold's Cmd+K Cmd+L, unless
// the user explicitly unbound it.
func (a *App) commandShortcutDisplay(cmd command) string {
	if b := a.resolvedShortcut(cmd); b.bound && b.key != 0 {
		return shortcutDisplay(b.mods, b.key)
	}
	if commandChordSpec(cmd.id) != "" && !a.commandHasOverride(cmd.id, true) {
		return commandChordDisplayForGoos(cmd.id, runtime.GOOS)
	}
	return ""
}

// commandDefaultDisplay is the shortcut cmd has with no user override:
// the active preset's, else its table default or chord.
func (a *App) commandDefaultDisplay(cmd command) string {
	if b := resolveCommandShortcut(cmd, a.keymapPreset(), nil, runtime.GOOS); b.bound && b.key != 0 {
		return shortcutDisplay(b.mods, b.key)
	}
	if commandChordSpec(cmd.id) != "" && !a.commandHasOverride(cmd.id, true) {
		return commandChordDisplayForGoos(cmd.id, runtime.GOOS)
	}
	return ""
}

// commandHasOverride reports whether Config.Shortcuts overrides cmd,
// including an explicit unbind; includePreset also counts a preset's
// own entry.
func (a *App) commandHasOverride(id string, includePreset bool) bool {
	if a != nil && a.cfg != nil {
		if _, ok := a.cfg.Shortcuts[id]; ok {
			return true
		}
		if includePreset {
			if m := keymapPresetOverridesFor(a.cfg.KeymapPreset, runtime.GOOS); m != nil {
				if _, ok := m[id]; ok {
					return true
				}
			}
		}
	}
	return false
}

func commandWithID(id string) (command, bool) {
	for _, cmd := range commands() {
		if cmd.id == id {
			return cmd, true
		}
	}
	return command{}, false
}

// commandShortcutBinding returns cmd's resolved shortcut for menus and
// context menus that draw a key beside an item.
func (a *App) commandShortcutBinding(id string) (ui.Modifiers, ui.Key, bool) {
	cmd, ok := commandWithID(id)
	if !ok {
		return 0, 0, false
	}
	b := a.resolvedShortcut(cmd)
	if b.bound && b.key != 0 {
		return b.mods, b.key, true
	}
	return 0, 0, false
}

// commandDisplayByID is the displayed shortcut of a command id, "" when
// unbound.
func (a *App) commandDisplayByID(id string) string {
	cmd, ok := commandWithID(id)
	if !ok {
		return ""
	}
	return a.commandShortcutDisplay(cmd)
}

// commandKeyLabel is command id's live shortcut for a sentence or
// tooltip, falling back to fallback when unbound.
func (a *App) commandKeyLabel(id, fallback string) string {
	if d := a.commandDisplayByID(id); d != "" {
		return d
	}
	return fallback
}

// commandTooltip appends command id's live shortcut to base in
// parentheses, or returns base when the command is unbound.
func (a *App) commandTooltip(id, base string) string {
	if d := a.commandDisplayByID(id); d != "" {
		return base + " (" + d + ")"
	}
	return base
}

// applyCommandShortcut shows cmd's resolved shortcut on a context menu
// item, if it has one.
func (a *App) applyCommandShortcut(item *ui.MenuItem, id string) *ui.MenuItem {
	if mods, key, ok := a.commandShortcutBinding(id); ok {
		item.Shortcut(mods, key)
	}
	return item
}

// menuAccelerator writes cmd's resolved shortcut as a mygo menu
// accelerator, "" when it is unbound.
func (a *App) menuAccelerator(id string) string {
	mods, key, ok := a.commandShortcutBinding(id)
	if !ok {
		return ""
	}
	return ui.KeyShortcut{Mods: mods, Key: key}.Accelerator()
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
		"workbench.action.quickOpen":                "file.openQuickly",
		"workbench.action.showCommands":             "workbench.commandPalette",
		"workbench.action.toggleSidebarVisibility":  "navigator.toggle",
		"workbench.action.terminal.toggleTerminal":  "terminal.toggle",
		"workbench.action.findInFiles":              "search.workspace",
		"editor.action.addSelectionToNextFindMatch": "selection.nextOccurrence",
		"editor.action.selectHighlights":            "selection.allOccurrences",
		"editor.action.copyLinesUpAction":           "edit.duplicateLinesUp",
		"editor.action.copyLinesDownAction":         "edit.duplicateLinesDown",
		"editor.action.moveLinesUpAction":           "edit.moveLinesUp",
		"editor.action.moveLinesDownAction":         "edit.moveLinesDown",
		"editor.action.commentLine":                 "edit.toggleComment",
		"editor.action.insertCursorAbove":           "selection.addCursorAbove",
		"editor.action.insertCursorBelow":           "selection.addCursorBelow",
		"editor.action.deleteLines":                 "edit.deleteLine",
		"editor.action.joinLines":                   "edit.joinLines",
	}
	count := 0
	for _, e := range entries {
		target, ok := cmdMap[e.Command]
		if !ok || strings.TrimSpace(e.Key) == "" {
			continue
		}
		spec := strings.TrimSpace(e.Key)
		mods, key, _, _, valid := parseShortcutSpec(spec)
		if !valid || key == 0 {
			continue
		}
		if canonical := shortcutSpecFromKey(mods, key); canonical != "" {
			spec = canonical
		}
		a.cfg.Shortcuts[target] = spec
		count++
	}
	if count > 0 {
		a.setKeymapChanged()
	}
	return count, nil
}
