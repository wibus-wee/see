package app

import (
	"fmt"
	"runtime"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// fixedShortcut is a window key the view registers itself rather than
// through the command table, still readable here so a recorded shortcut
// does not quietly collide with it.
type fixedShortcut struct {
	mods      ui.Modifiers
	key       ui.Key
	label     string
	commandID string
}

func fixedShortcuts() []fixedShortcut {
	return fixedShortcutsForGoos(runtime.GOOS)
}

func fixedShortcutsForGoos(goos string) []fixedShortcut {
	if goos != runtime.GOOS {
		// The fixed keys are built from ui's platform modifiers; tests
		// can still ask about another goos for conflict labels, using
		// the primary modifier resolved there.
		return fixedShortcutsWithMods(goos, func(cmd bool) ui.Modifiers {
			if cmd {
				if goos == "darwin" {
					return ui.Super
				}
				return ui.Ctrl
			}
			return ui.Ctrl
		})
	}
	return fixedShortcutsWithMods(goos, func(cmd bool) ui.Modifiers {
		if cmd {
			return ui.Cmd
		}
		return ui.Ctrl
	})
}

func fixedShortcutsWithMods(goos string, mods func(cmd bool) ui.Modifiers) []fixedShortcut {
	cmd := mods(true)
	ctrl := mods(false)
	alt := ui.Alt
	sh := ui.Shift
	var out []fixedShortcut
	seen := map[[2]int]bool{}
	add := func(m ui.Modifiers, key ui.Key, label, id string) {
		if key == 0 {
			return
		}
		k := bindingKey(m, key)
		if seen[k] {
			return
		}
		seen[k] = true
		if id != "" {
			label = commandLabel(id)
		}
		out = append(out, fixedShortcut{mods: m, key: key, label: label, commandID: id})
	}
	add(cmd|sh, ui.KeyEqual, "", "font.bigger")
	add(cmd|sh, ui.Key1, "Show Welcome", "")
	add(cmd, ui.KeyP, "", "file.openQuickly")
	add(cmd, ui.Key0, "", "navigator.toggle")
	add(ctrl, ui.KeyBackquote, "", "terminal.toggle")
	add(cmd, ui.KeyBackslash, "", "editorGroup.splitRight")
	add(cmd|sh, ui.KeyBackslash, "", "editorGroup.splitDown")
	if goos == "darwin" {
		add(ctrl|cmd, ui.KeyLeft, "", "nav.back")
		add(ctrl|cmd, ui.KeyRight, "", "nav.forward")
		if m, k, ok := windowCloseShortcut("darwin"); ok {
			add(m, k, "Close Window", "")
		}
		add(cmd|sh, ui.KeyBracketRight, "", "tab.next")
		add(cmd|sh, ui.KeyBracketLeft, "", "tab.previous")
		add(cmd|ctrl, ui.KeyW, "Close Folder", "")
	} else {
		add(ctrl|cmd, ui.KeyLeft, "", "nav.back")
		add(ctrl|cmd, ui.KeyRight, "", "nav.forward")
		add(alt, ui.KeyLeft, "", "nav.back")
		add(alt, ui.KeyRight, "", "nav.forward")
		add(ctrl, ui.KeyPageDown, "", "tab.previous")
		add(ctrl, ui.KeyPageUp, "", "tab.next")
		add(ctrl|sh, ui.KeyW, "Close Folder", "")
	}
	return out
}

// systemShortcutLabel names a key the operating system owns, or "".
func systemShortcutLabel(mods ui.Modifiers, key ui.Key) string {
	if runtime.GOOS == "darwin" {
		cmd := ui.Cmd
		switch {
		case mods == cmd && key == ui.KeyQ:
			return "Quit"
		case mods == cmd && key == ui.KeyH:
			return "Hide"
		case mods == cmd && key == ui.KeyM:
			return "Minimize"
		case mods == cmd && key == ui.KeySpace:
			return "Spotlight"
		case mods == cmd && key == ui.KeyTab, mods == cmd|ui.Shift && key == ui.KeyTab:
			return "App Switcher"
		case mods == cmd|ui.Alt && key == ui.KeyEscape:
			return "Force Quit"
		case mods == cmd|ui.Ctrl && key == ui.KeyQ:
			return "Lock Screen"
		case mods == cmd|ui.Shift && (key == ui.Key3 || key == ui.Key4 || key == ui.Key5):
			return "Screenshot"
		}
		return ""
	}
	switch {
	case mods == ui.Alt && key == ui.KeyTab, mods == ui.Alt|ui.Shift && key == ui.KeyTab:
		return "App Switcher"
	case mods == ui.Alt && key == ui.KeyF4:
		return "Close Window"
	case mods == ui.Ctrl|ui.Alt && key == ui.KeyDelete:
		return "System Interrupt"
	}
	return ""
}

// shortcutConflict reports why assigning mods+key to targetID is not
// available, "" when it is: another command, a fixed window key, a
// system key, or a MyGo editor binding.
func (a *App) shortcutConflict(targetID string, mods ui.Modifiers, key ui.Key) string {
	if key == 0 {
		return ""
	}
	var target command
	haveTarget := false
	for _, cmd := range commands() {
		if cmd.id == targetID {
			target = cmd
			haveTarget = true
			continue
		}
		b := a.resolvedShortcut(cmd)
		if b.bound && b.mods == mods && b.key == key {
			return "used by " + commandLabel(cmd.id)
		}
	}
	for _, f := range fixedShortcuts() {
		if f.mods != mods || f.key != key {
			continue
		}
		if f.commandID != "" && f.commandID == targetID {
			continue
		}
		return "used by " + f.label
	}
	if label := systemShortcutLabel(mods, key); label != "" {
		return "reserved by " + label
	}
	ownDefault := haveTarget && target.shortcutKey == key && target.shortcutMods == mods
	for _, db := range editorDefaultBindings() {
		if db.ThenKey != 0 {
			if db.Mods != mods || db.Key != key || ownDefault {
				continue
			}
			if id, ok := editorActionIDFor(db.Command); ok && chordDisabledByKeymap(id, a.keymapPreset(), a.shortcutOverrides()) {
				continue // the editor binding is masked when a command takes over the chord
			}
			return "used by editor chords"
		}
		if db.Mods != mods || db.Key != key || ownDefault {
			continue
		}
		if id, ok := editorActionIDFor(db.Command); ok {
			if id == targetID {
				continue
			}
			if other, ok := commandWithID(id); ok {
				b := a.resolvedShortcut(other)
				if b.bound && b.mods == mods && b.key == key {
					return "used by " + commandLabel(id)
				}
			}
			// A listed editor action's default is masked whenever its
			// resolved key differs, so the key is free for another command.
			continue
		}
		return "used by editor: " + humanizeEditorCommand(db.Command)
	}
	return ""
}

func humanizeEditorCommand(cmd editor.Command) string {
	s := cmd.String()
	var b strings.Builder
	capNext := true
	for i, r := range s {
		if r == '_' || r == '-' {
			capNext = true
			continue
		}
		if unicode.IsUpper(r) && i > 0 {
			b.WriteByte(' ')
		}
		if capNext {
			r = unicode.ToUpper(r)
			capNext = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// shortcutConflicts lists conflicts in the current keymap, for the
// settings pane. The recorder refuses new conflicts; this catches ones
// loaded from a hand-edited config or a broken preset.
func (a *App) shortcutConflicts() []string {
	seen := map[[2]int]string{}
	seenMsg := map[string]bool{}
	var out []string
	add := func(msg string) {
		if seenMsg[msg] {
			return
		}
		seenMsg[msg] = true
		out = append(out, msg)
	}
	for _, cmd := range commands() {
		b := a.resolvedShortcut(cmd)
		if !b.bound || b.key == 0 {
			continue
		}
		k := bindingKey(b.mods, b.key)
		if other, ok := seen[k]; ok {
			add(fmt.Sprintf("%s and %s both use %s", other, commandLabel(cmd.id), shortcutDisplay(b.mods, b.key)))
		} else {
			seen[k] = commandLabel(cmd.id)
		}
		if a.commandHasOverride(cmd.id, false) {
			if why := a.shortcutConflict(cmd.id, b.mods, b.key); why != "" && !strings.Contains(why, "used by "+commandLabel(cmd.id)) {
				add(fmt.Sprintf("%s: %s", commandLabel(cmd.id), why))
			}
		}
	}
	return out
}
