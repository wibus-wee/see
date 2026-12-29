package app

import (
	"fmt"
	"runtime"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// editorActionDef is one editor action the command palette and the
// shortcut settings expose. The defaults are the See default keymap:
// where MyGo's editor has a key for the action it is kept, and where an
// app command owns the chord the editor action is unbound until a preset
// such as VS Code gives the key back to it.
type editorActionDef struct {
	id       string
	name     string
	command  editor.Command
	run      func(*App)
	darwin   string
	other    string
	writable bool
}

var editorActionDefs = []editorActionDef{
	{id: "selection.all", name: "Select All", command: editor.SelectAll, darwin: "Cmd+A", other: "Cmd+A"},
	{id: "selection.collapse", name: "Collapse to Single Cursor", run: func(a *App) { a.collapseMultiCursorSelection() }},
	{id: "selection.nextOccurrence", name: "Select Next Occurrence", command: editor.SelectNext},
	{id: "selection.previousOccurrence", name: "Select Previous Occurrence", command: editor.SelectPrevious, darwin: "Ctrl+Cmd+D"},
	{id: "selection.allOccurrences", name: "Select All Occurrences in File", command: editor.SelectAllMatches},
	{id: "selection.addCursorAbove", name: "Add Cursor Above", command: editor.AddCursorAbove},
	{id: "selection.addCursorBelow", name: "Add Cursor Below", command: editor.AddCursorBelow},
	{id: "selection.selectLine", name: "Select Line", command: editor.SelectLine, darwin: "Cmd+L", other: "Cmd+L"},
	{id: "selection.splitLines", name: "Split Selection into Lines", command: editor.SplitSelectionIntoLines},
	{id: "selection.undoChange", name: "Undo Selection Change", command: editor.UndoSelection, darwin: "Cmd+U", other: "Cmd+U"},
	{id: "selection.redoChange", name: "Redo Selection Change", command: editor.RedoSelection, darwin: "Cmd+Shift+U", other: "Cmd+Shift+U"},
	{id: "edit.deleteLine", name: "Delete Line", command: editor.DeleteLine, darwin: "Cmd+Shift+K", other: "Cmd+Shift+K", writable: true},
	{id: "edit.moveLinesUp", name: "Move Lines Up", command: editor.MoveLinesUp, darwin: "Alt+Up"},
	{id: "edit.moveLinesDown", name: "Move Lines Down", command: editor.MoveLinesDown, darwin: "Alt+Down"},
	{id: "edit.duplicateLinesUp", name: "Duplicate Lines Up", command: editor.DuplicateLinesUp, writable: true},
	{id: "edit.duplicateLinesDown", name: "Duplicate Lines Down", command: editor.DuplicateLinesDown, writable: true},
	{id: "edit.joinLines", name: "Join Lines", command: editor.JoinLines, darwin: "Ctrl+J", other: "Ctrl+J", writable: true},
	{id: "edit.newlineAbove", name: "Insert Line Above", command: editor.NewlineAbove, darwin: "Cmd+Shift+Enter", other: "Cmd+Shift+Enter", writable: true},
	{id: "edit.newlineBelow", name: "Insert Line Below", command: editor.NewlineBelow, darwin: "Cmd+Enter", other: "Cmd+Enter", writable: true},
	{id: "edit.deleteToLineStart", name: "Delete to Line Start", command: editor.DeleteToLineStart, darwin: "Cmd+Backspace", other: "Cmd+Shift+Backspace", writable: true},
	{id: "edit.deleteToLineEnd", name: "Delete to Line End", command: editor.DeleteToLineEnd, darwin: "Cmd+Delete", other: "Cmd+Shift+Delete", writable: true},
	{id: "edit.indent", name: "Indent", command: editor.Indent, darwin: "Cmd+]", other: "Cmd+]", writable: true},
	{id: "edit.outdent", name: "Outdent", command: editor.Outdent, darwin: "Cmd+[", other: "Cmd+[", writable: true},
	{id: "edit.toggleComment", name: "Toggle Comment", command: editor.ToggleComment, darwin: "Cmd+/", other: "Cmd+/", writable: true},
	{id: "find.next", name: "Find Next", command: editor.FindNext, darwin: "Cmd+G", other: "F3"},
	{id: "find.previous", name: "Find Previous", command: editor.FindPrevious, darwin: "Cmd+Shift+G", other: "Shift+F3"},
	{id: "find.useSelection", name: "Use Selection for Find", command: editor.UseSelectionForFind, darwin: "Cmd+E", other: "Cmd+E"},
	{id: "find.inSelection", name: "Find in Selection", command: editor.FindInSelection, darwin: "Alt+Cmd+L", other: "Alt+Cmd+L"},
	{id: "fold.fold", name: "Fold", command: editor.Fold, darwin: "Alt+Cmd+[", other: "Cmd+Shift+["},
	{id: "fold.unfold", name: "Unfold", command: editor.Unfold, darwin: "Alt+Cmd+]", other: "Cmd+Shift+]"},
	{id: "fold.toggle", name: "Toggle Fold", command: editor.ToggleFold},
	{id: "fold.recursive", name: "Fold Recursively", command: editor.FoldRecursive},
	{id: "fold.unfoldRecursive", name: "Unfold Recursively", command: editor.UnfoldRecursive},
	{id: "fold.all", name: "Fold All", command: editor.FoldAll},
	{id: "fold.unfoldAll", name: "Unfold All", command: editor.UnfoldAll},
	{id: "fold.imports", name: "Fold Imports", run: func(a *App) {
		if st := a.activeEditor(); st != nil {
			st.FoldImports()
		}
	}},
	{id: "fold.level1", name: "Fold Level 1", command: editor.FoldLevel1},
	{id: "fold.level2", name: "Fold Level 2", command: editor.FoldLevel2},
	{id: "fold.level3", name: "Fold Level 3", command: editor.FoldLevel3},
	{id: "fold.level4", name: "Fold Level 4", command: editor.FoldLevel4},
	{id: "fold.level5", name: "Fold Level 5", command: editor.FoldLevel5},
	{id: "transform.upperCase", name: "Upper Case", command: editor.Uppercase, writable: true},
	{id: "transform.lowerCase", name: "Lower Case", command: editor.Lowercase, writable: true},
	{id: "transform.titleCase", name: "Title Case", command: editor.TitleCase, writable: true},
	{id: "transform.snakeCase", name: "Snake Case", command: editor.SnakeCase, writable: true},
	{id: "transform.kebabCase", name: "Kebab Case", command: editor.KebabCase, writable: true},
	{id: "transform.camelCase", name: "Camel Case", command: editor.CamelCase, writable: true},
	{id: "transform.pascalCase", name: "Pascal Case", command: editor.PascalCase, writable: true},
	{id: "transform.sortLines", name: "Sort Lines", command: editor.SortLines, writable: true},
	{id: "transform.reverseLines", name: "Reverse Lines", command: editor.ReverseLines, writable: true},
	{id: "transform.uniqueLines", name: "Unique Lines", command: editor.UniqueLines, writable: true},
	{id: "transform.joinLines", name: "Join Lines", command: editor.JoinLines, writable: true},
	{id: "transform.trimTrailingWhitespace", name: "Trim Trailing Whitespace", command: editor.TrimTrailingWhitespace, writable: true},
}

var (
	editorActionOnce        sync.Once
	editorActionByID        map[string]editorActionDef
	editorActionIDByCommand map[editor.Command]string
	editorDefaultsOnce      sync.Once
	editorDefaultByCommand  map[editor.Command][]editor.Binding
	editorDefaultList       []editor.Binding
)

func initEditorActionMaps() {
	editorActionOnce.Do(func() {
		editorActionByID = make(map[string]editorActionDef, len(editorActionDefs))
		editorActionIDByCommand = make(map[editor.Command]string, len(editorActionDefs))
		for _, def := range editorActionDefs {
			editorActionByID[def.id] = def
			if def.command != editor.NoCommand {
				editorActionIDByCommand[def.command] = def.id
			}
		}
	})
}

func editorActionDefByID(id string) (editorActionDef, bool) {
	initEditorActionMaps()
	def, ok := editorActionByID[id]
	return def, ok
}

func editorActionIDFor(cmd editor.Command) (string, bool) {
	initEditorActionMaps()
	id, ok := editorActionIDByCommand[cmd]
	return id, ok
}

func isEditorActionCommand(id string) bool {
	initEditorActionMaps()
	_, ok := editorActionByID[id]
	return ok
}

func editorDefaultBindings() []editor.Binding {
	editorDefaultsOnce.Do(func() {
		editorDefaultList = editor.DefaultBindings()
		editorDefaultByCommand = map[editor.Command][]editor.Binding{}
		for _, b := range editorDefaultList {
			editorDefaultByCommand[b.Command] = append(editorDefaultByCommand[b.Command], b)
		}
	})
	return editorDefaultList
}

func editorDefaultBindingsFor(cmd editor.Command) []editor.Binding {
	editorDefaultBindings()
	return editorDefaultByCommand[cmd]
}

// editorActionCommandsFor builds the editor action commands of goos.
func editorActionCommandsFor(goos string) []command {
	out := make([]command, 0, len(editorActionDefs))
	for _, def := range editorActionDefs {
		spec := def.other
		if goos == "darwin" {
			spec = def.darwin
		}
		var mods ui.Modifiers
		var key ui.Key
		var modsLabel, keyLabel string
		if spec != "" {
			var ok bool
			mods, key, modsLabel, keyLabel, ok = parseShortcutSpecForGoos(spec, goos)
			if !ok {
				panic(fmt.Sprintf("editor action %q has invalid shortcut spec %q", def.id, spec))
			}
		}
		run := def.run
		if run == nil {
			ed := def.command
			run = func(a *App) {
				if st := a.activeEditor(); st != nil {
					st.Run(ed)
				}
			}
		}
		out = append(out, command{
			id:           def.id,
			name:         def.name,
			mods:         modsLabel,
			key:          keyLabel,
			shortcutMods: mods,
			shortcutKey:  key,
			run:          run,
		})
	}
	return out
}

// commandChordSpec is the chord a command has by default, as MyGo's
// editor binds it, or "" when it has none.
func commandChordSpec(id string) string {
	switch id {
	case "fold.toggle":
		return "Cmd+K Cmd+L"
	case "fold.recursive":
		return "Cmd+K Cmd+["
	case "fold.unfoldRecursive":
		return "Cmd+K Cmd+]"
	case "fold.all":
		return "Cmd+K Cmd+0"
	case "fold.unfoldAll":
		return "Cmd+K Cmd+J"
	}
	if suffix, ok := strings.CutPrefix(id, "fold.level"); ok && len(suffix) == 1 && suffix[0] >= '1' && suffix[0] <= '5' {
		return "Cmd+K Cmd+" + suffix
	}
	return ""
}

func parseChordSpecForGoos(spec, goos string) (first, second shortcutBinding, ok bool) {
	parts := strings.Fields(spec)
	if len(parts) != 2 {
		return shortcutBinding{}, shortcutBinding{}, false
	}
	m1, k1, _, _, ok1 := parseShortcutSpecForGoos(parts[0], goos)
	m2, k2, _, _, ok2 := parseShortcutSpecForGoos(parts[1], goos)
	if !ok1 || !ok2 {
		return shortcutBinding{}, shortcutBinding{}, false
	}
	return shortcutBinding{mods: m1, key: k1, bound: true}, shortcutBinding{mods: m2, key: k2, bound: true}, true
}

func commandChordDisplayForGoos(id, goos string) string {
	first, second, ok := parseChordSpecForGoos(commandChordSpec(id), goos)
	if !ok {
		return ""
	}
	return shortcutDisplayForGoos(first.mods, first.key, goos) + " " + shortcutDisplayForGoos(second.mods, second.key, goos)
}

type bindingOwnerKind int

const (
	ownerFixed bindingOwnerKind = iota
	ownerApp
	ownerEditor
)

type bindingOwner struct {
	kind bindingOwnerKind
	id   string
	ed   editor.Command
}

func bindingKey(mods ui.Modifiers, key ui.Key) [2]int {
	return [2]int{int(mods), int(key)}
}

// editorBindings returns the bindings MyGo's editors receive with the
// See default keymap, for tests and callers without an App.
func editorBindings() []editor.Binding {
	return editorBindingsFor("", nil)
}

func (a *App) editorBindings() []editor.Binding {
	if a == nil || a.cfg == nil {
		return editorBindings()
	}
	return editorBindingsFor(a.cfg.KeymapPreset, a.cfg.Shortcuts)
}

// editorBindingsFor turns the unified command keymap into the bindings a
// MyGo editor takes: app shortcuts and fixed window keys are masked so
// they reach the window, and editor actions are bound to their resolved
// keys while their MyGo defaults are masked when they moved or were
// cleared.
func editorBindingsFor(preset string, overrides map[string]string) []editor.Binding {
	goos := runtime.GOOS
	owners := map[[2]int]bindingOwner{}
	for _, f := range fixedShortcutsForGoos(goos) {
		if f.key == 0 {
			continue
		}
		k := bindingKey(f.mods, f.key)
		if _, ok := owners[k]; !ok {
			owners[k] = bindingOwner{kind: ownerFixed, id: f.commandID}
		}
	}
	cmds := commands()
	for _, cmd := range cmds {
		b := resolveCommandShortcut(cmd, preset, overrides, goos)
		if !b.bound || b.key == 0 {
			continue
		}
		k := bindingKey(b.mods, b.key)
		if _, ok := owners[k]; ok {
			continue
		}
		if def, ok := editorActionDefByID(cmd.id); ok && def.command != editor.NoCommand {
			owners[k] = bindingOwner{kind: ownerEditor, id: cmd.id, ed: def.command}
		} else {
			owners[k] = bindingOwner{kind: ownerApp, id: cmd.id}
		}
	}

	var bs []editor.Binding
	seen := map[[2]int]bool{}
	addMask := func(mods ui.Modifiers, key ui.Key) {
		k := bindingKey(mods, key)
		if seen[k] {
			return
		}
		seen[k] = true
		bs = append(bs, editor.Binding{Mods: mods, Key: key, Command: editor.NoCommand})
	}
	addBinding := func(mods ui.Modifiers, key ui.Key, cmd editor.Command) {
		k := bindingKey(mods, key)
		if seen[k] {
			return
		}
		seen[k] = true
		bs = append(bs, editor.Binding{Mods: mods, Key: key, Command: cmd})
	}
	seenChord := map[[4]int]bool{}
	addChordMask := func(b editor.Binding) {
		k := [4]int{int(b.Mods), int(b.Key), int(b.ThenMods), int(b.ThenKey)}
		if seenChord[k] {
			return
		}
		seenChord[k] = true
		bs = append(bs, editor.Binding{Mods: b.Mods, Key: b.Key, ThenMods: b.ThenMods, ThenKey: b.ThenKey, Command: editor.NoCommand})
	}

	for _, cmd := range cmds {
		b := resolveCommandShortcut(cmd, preset, overrides, goos)
		if b.bound && b.key != 0 {
			if o, ok := owners[bindingKey(b.mods, b.key)]; ok && o.id == cmd.id && (o.kind == ownerApp || o.kind == ownerEditor) {
				if o.kind == ownerEditor {
					if !matchesEditorDefault(o.ed, b.mods, b.key) {
						addBinding(b.mods, b.key, o.ed)
					}
				} else {
					addMask(b.mods, b.key)
				}
			}
		}
		def, ok := editorActionDefByID(cmd.id)
		if !ok || def.command == editor.NoCommand {
			continue
		}
		for _, db := range editorDefaultBindingsFor(def.command) {
			if db.ThenKey != 0 {
				if chordDisabledByKeymap(def.id, preset, overrides) {
					addChordMask(db)
				}
				continue
			}
			if b.bound && b.mods == db.Mods && b.key == db.Key {
				continue
			}
			if _, owned := owners[bindingKey(db.Mods, db.Key)]; owned {
				continue
			}
			addMask(db.Mods, db.Key)
		}
	}
	for _, f := range fixedShortcutsForGoos(goos) {
		if f.key == 0 {
			continue
		}
		if o, ok := owners[bindingKey(f.mods, f.key)]; ok && o.kind == ownerFixed {
			addMask(f.mods, f.key)
		}
	}
	return bs
}

func matchesEditorDefault(cmd editor.Command, mods ui.Modifiers, key ui.Key) bool {
	for _, b := range editorDefaultBindingsFor(cmd) {
		if b.ThenKey == 0 && b.Mods == mods && b.Key == key {
			return true
		}
	}
	return false
}

func chordDisabledByKeymap(id, preset string, overrides map[string]string) bool {
	if _, ok := overrides[id]; ok {
		return true
	}
	if m := keymapPresetOverridesFor(preset, runtime.GOOS); m != nil {
		if _, ok := m[id]; ok {
			return true
		}
	}
	return false
}

func (a *App) keymapRevisionSignal() *ui.Signal[int] {
	if a.keymapRev == nil {
		a.keymapRev = ui.NewSignal(0)
	}
	return a.keymapRev
}

// setKeymapChanged applies a keymap edit to config, live editors, window
// shortcuts and menus.
func (a *App) setKeymapChanged() {
	a.settingsChanged()
	a.applyEditorPrefsAll()
	if a.keymapRev != nil {
		a.keymapRev.Set(a.keymapRev.Peek() + 1)
	}
	if a.host != nil {
		a.host.RefreshMenu()
	}
}

// setCommandShortcut records a user shortcut override; an unbound value
// records an explicit unbind ("" in Config.Shortcuts).
func (a *App) setCommandShortcut(id string, b shortcutBinding) {
	if a == nil || a.cfg == nil {
		return
	}
	if a.cfg.Shortcuts == nil {
		a.cfg.Shortcuts = map[string]string{}
	}
	if b.bound && b.key != 0 {
		spec := shortcutSpecFromKey(b.mods, b.key)
		if spec == "" {
			return
		}
		a.cfg.Shortcuts[id] = spec
	} else {
		a.cfg.Shortcuts[id] = ""
	}
	a.setKeymapChanged()
}

// resetCommandShortcut removes the user override so the preset or table
// default applies again.
func (a *App) resetCommandShortcut(id string) {
	if a == nil || a.cfg == nil || a.cfg.Shortcuts == nil {
		return
	}
	if _, ok := a.cfg.Shortcuts[id]; !ok {
		return
	}
	delete(a.cfg.Shortcuts, id)
	a.setKeymapChanged()
}

// resetAllShortcuts removes every user shortcut override.
func (a *App) resetAllShortcuts() {
	if a == nil || a.cfg == nil || len(a.cfg.Shortcuts) == 0 {
		return
	}
	a.cfg.Shortcuts = nil
	a.setKeymapChanged()
}
