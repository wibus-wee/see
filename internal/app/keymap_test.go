package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/config"
	"see/locales"
)

func keymapCommand(t *testing.T, id string) command {
	t.Helper()
	cmd, ok := commandWithID(id)
	if !ok {
		t.Fatalf("missing command %q", id)
	}
	return cmd
}

func keymapHasBinding(bs []editor.Binding, mods ui.Modifiers, key ui.Key, cmd editor.Command) bool {
	for _, b := range bs {
		if b.Mods == mods && b.Key == key && b.ThenKey == 0 && b.Command == cmd {
			return true
		}
	}
	return false
}

func keymapHasChord(bs []editor.Binding, mods ui.Modifiers, key ui.Key, thenMods ui.Modifiers, thenKey ui.Key, cmd editor.Command) bool {
	for _, b := range bs {
		if b.Mods == mods && b.Key == key && b.ThenMods == thenMods && b.ThenKey == thenKey && b.Command == cmd {
			return true
		}
	}
	return false
}

func TestUnifiedCommandTableHasEditorActionsAndChosenDefaults(t *testing.T) {
	a := &App{cfg: &config.Config{}}
	if got := a.shortcutConflicts(); len(got) != 0 {
		t.Fatalf("See default keymap reports conflicts: %v", got)
	}
	if got := (&App{cfg: &config.Config{KeymapPreset: "vscode"}}).shortcutConflicts(); len(got) != 0 {
		t.Fatalf("VS Code preset reports conflicts: %v", got)
	}
	// The three existing conflicts keep the app's muscle memory in the See
	// default keymap, while the editor actions stay in the table.
	for _, tc := range []struct {
		id   string
		mods ui.Modifiers
		key  ui.Key
	}{
		{"editorGroup.addRight", ui.Cmd, ui.KeyD},
		{"git.showLog", ui.Cmd | ui.Shift, ui.KeyL},
		{"selection.expand", ui.Shift | ui.Alt, ui.KeyUp},
		{"selection.shrink", ui.Shift | ui.Alt, ui.KeyDown},
	} {
		b := a.resolvedShortcut(keymapCommand(t, tc.id))
		if !b.bound || b.mods != tc.mods || b.key != tc.key {
			t.Errorf("%s default = %+v, want %v+%v", tc.id, b, tc.mods, tc.key)
		}
	}
	for _, id := range []string{
		"selection.all", "selection.nextOccurrence", "selection.allOccurrences",
		"selection.previousOccurrence", "selection.selectLine", "selection.splitLines",
		"selection.addCursorAbove", "selection.addCursorBelow", "selection.undoChange", "selection.redoChange",
		"selection.collapse",
		"edit.deleteLine", "edit.moveLinesUp", "edit.moveLinesDown",
		"edit.duplicateLinesUp", "edit.duplicateLinesDown", "edit.joinLines",
		"edit.newlineAbove", "edit.newlineBelow", "edit.deleteToLineStart", "edit.deleteToLineEnd",
		"edit.indent", "edit.outdent", "edit.toggleComment",
		"find.next", "find.previous", "find.useSelection", "find.inSelection",
		"fold.fold", "fold.unfold", "fold.toggle", "fold.all", "fold.unfoldAll",
		"transform.upperCase", "transform.lowerCase",
	} {
		cmd := keymapCommand(t, id)
		if cmd.run == nil || commandLabel(id) == "" {
			t.Errorf("editor action %q is not a registered command", id)
		}
	}
	// Editor actions suppressed by an app command in the See default are
	// unbound until a preset gives their keys back.
	for _, id := range []string{"selection.nextOccurrence", "selection.allOccurrences", "edit.duplicateLinesUp", "selection.addCursorAbove"} {
		if b := a.resolvedShortcut(keymapCommand(t, id)); b.bound {
			t.Errorf("%s should be unbound in See default, got %+v", id, b)
		}
	}
	// Editor actions without an app conflict keep their editor defaults.
	for _, tc := range []struct {
		id   string
		mods ui.Modifiers
		key  ui.Key
	}{
		{"edit.toggleComment", ui.Cmd, ui.KeySlash},
		{"selection.all", ui.Cmd, ui.KeyA},
		{"find.next", ui.Cmd, ui.KeyG},
	} {
		b := a.resolvedShortcut(keymapCommand(t, tc.id))
		if runtime.GOOS != "darwin" && tc.id == "find.next" {
			if !b.bound || b.mods != 0 || b.key != ui.KeyF3 {
				t.Errorf("%s non-mac default = %+v, want F3", tc.id, b)
			}
			continue
		}
		if !b.bound || b.mods != tc.mods || b.key != tc.key {
			t.Errorf("%s default = %+v, want %v+%v", tc.id, b, tc.mods, tc.key)
		}
	}
}

func TestShortcutConflictDetection(t *testing.T) {
	a := &App{cfg: &config.Config{}}
	for _, tc := range []struct {
		target, want, not string
		mods              ui.Modifiers
		key               ui.Key
	}{
		{"font.bigger", "used by Save", "", ui.Cmd, ui.KeyS},
		{"file.save", "used by Add Editor on Right", "", ui.Cmd, ui.KeyD},
		{"file.save", "used by editor: Undo", "", ui.Cmd, ui.KeyZ},
		{"file.save", "used by editor chords", "", ui.Cmd, ui.KeyK},
		{"file.save", "used by Open Quickly", "", ui.Cmd, ui.KeyP},
		{"file.openQuickly", "", "used by", ui.Cmd, ui.KeyP},
		{"selection.expand", "", "used by", ui.Shift | ui.Alt, ui.KeyUp},
	} {
		got := a.shortcutConflict(tc.target, tc.mods, tc.key)
		if tc.want == "" && got != "" {
			t.Errorf("%s %v+%v: unexpected conflict %q", tc.target, tc.mods, tc.key, got)
		}
		if tc.want != "" && !strings.Contains(got, tc.want) {
			t.Errorf("%s %v+%v: conflict = %q, want %q", tc.target, tc.mods, tc.key, got, tc.want)
		}
	}
	if runtime.GOOS == "darwin" {
		if got := a.shortcutConflict("file.save", ui.Cmd, ui.KeyQ); !strings.Contains(got, "reserved by Quit") {
			t.Errorf("Cmd+Q conflict = %q", got)
		}
	} else if got := a.shortcutConflict("file.save", ui.Alt, ui.KeyTab); !strings.Contains(got, "reserved by App Switcher") {
		t.Errorf("Alt+Tab conflict = %q", got)
	}
	// In VS Code preset the same keys explain their new owners.
	vs := &App{cfg: &config.Config{KeymapPreset: "vscode"}}
	if got := vs.shortcutConflict("file.save", ui.Cmd, ui.KeyD); !strings.Contains(got, "used by Select Next Occurrence") {
		t.Errorf("vscode Cmd+D conflict = %q", got)
	}
	if got := vs.shortcutConflict("selection.nextOccurrence", ui.Cmd, ui.KeyD); got != "" {
		t.Errorf("vscode Select Next Occurrence Cmd+D should be free, got %q", got)
	}
	if got := vs.shortcutConflict("file.save", ui.Shift|ui.Alt, ui.KeyUp); !strings.Contains(got, "used by Duplicate Lines Up") {
		t.Errorf("vscode Alt+Shift+Up conflict = %q", got)
	}
	// A conflict loaded from a hand-edited config is reported.
	broken := &App{cfg: &config.Config{Shortcuts: map[string]string{"file.new": "Cmd+S"}}}
	conflicts := broken.shortcutConflicts()
	if len(conflicts) == 0 || !strings.Contains(strings.Join(conflicts, "|"), "Save") {
		t.Fatalf("loaded conflict not reported: %q", conflicts)
	}
}

func TestVSCodePresetRestoresEditorKeys(t *testing.T) {
	a := &App{cfg: &config.Config{KeymapPreset: "vscode"}}
	for _, tc := range []struct {
		id   string
		mods ui.Modifiers
		key  ui.Key
	}{
		{"selection.nextOccurrence", ui.Cmd, ui.KeyD},
		{"selection.allOccurrences", ui.Cmd | ui.Shift, ui.KeyL},
		{"edit.duplicateLinesUp", ui.Shift | ui.Alt, ui.KeyUp},
		{"edit.duplicateLinesDown", ui.Shift | ui.Alt, ui.KeyDown},
		{"selection.addCursorAbove", ui.Cmd | ui.Alt, ui.KeyUp},
		{"selection.addCursorBelow", ui.Cmd | ui.Alt, ui.KeyDown},
		{"edit.moveLinesUp", ui.Alt, ui.KeyUp},
		{"edit.moveLinesDown", ui.Alt, ui.KeyDown},
	} {
		b := a.resolvedShortcut(keymapCommand(t, tc.id))
		if !b.bound || b.mods != tc.mods || b.key != tc.key {
			t.Errorf("vscode %s = %+v, want %v+%v", tc.id, b, tc.mods, tc.key)
		}
	}
	for _, id := range []string{"editorGroup.addRight", "git.showLog", "selection.expand", "selection.shrink", "review.previousFile", "review.nextFile"} {
		if b := a.resolvedShortcut(keymapCommand(t, id)); b.bound {
			t.Errorf("vscode %s should be unbound, got %+v", id, b)
		}
	}
	// The editor bindings leave MyGo's editor defaults in charge of the
	// returned keys instead of masking them as app keys.
	bs := editorBindingsFor("vscode", nil)
	if keymapHasBinding(bs, ui.Cmd, ui.KeyD, editor.NoCommand) {
		t.Error("vscode Cmd+D is still masked from the editor")
	}
	if keymapHasBinding(bs, ui.Shift|ui.Alt, ui.KeyUp, editor.NoCommand) {
		t.Error("vscode Alt+Shift+Up is still masked from the editor")
	}
	// In See default the same keys are the app's.
	bs = editorBindingsFor("", nil)
	if !keymapHasBinding(bs, ui.Cmd, ui.KeyD, editor.NoCommand) {
		t.Error("See default Cmd+D is not masked from the editor")
	}
	if !keymapHasBinding(bs, ui.Cmd|ui.Shift, ui.KeyL, editor.NoCommand) {
		t.Error("See default Cmd+Shift+L is not masked from the editor")
	}
	if !keymapHasBinding(bs, ui.Shift|ui.Alt, ui.KeyUp, editor.NoCommand) {
		t.Error("See default Alt+Shift+Up is not masked from the editor")
	}
}

func TestKeymapEditClearResetPersistAndReload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := config.Load(path)
	root := writeTree(t, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	cfg.Trust(root)
	h := newHarnessWithConfig(t, root, cfg)
	cmd := keymapCommand(t, "edit.indent")
	newMods, newKey := ui.Cmd|ui.Alt, ui.KeyY
	if why := h.a.shortcutConflict(cmd.id, newMods, newKey); why != "" {
		t.Fatalf("chosen test shortcut conflicts: %s", why)
	}

	h.a.setCommandShortcut(cmd.id, shortcutBinding{mods: newMods, key: newKey, bound: true})
	if got := h.a.cfg.Shortcuts[cmd.id]; got != shortcutSpecFromKey(newMods, newKey) {
		t.Fatalf("saved spec = %q, want %q", got, shortcutSpecFromKey(newMods, newKey))
	}
	if b := h.a.resolvedShortcut(cmd); !b.bound || b.mods != newMods || b.key != newKey {
		t.Fatalf("resolved after edit = %+v", b)
	}
	if got := h.a.commandShortcutDisplay(cmd); got != shortcutDisplay(newMods, newKey) {
		t.Fatalf("display after edit = %q", got)
	}
	// Live editors get the new binding and its old default masked.
	d := h.open("main.go")
	st := h.a.activeEditor()
	h.tt.Frame()
	if !keymapHasBinding(st.Bindings, newMods, newKey, editor.Indent) {
		t.Fatalf("editor bindings lack the new Indent binding: %+v", st.Bindings)
	}
	if !keymapHasBinding(st.Bindings, ui.Cmd, ui.KeyBracketRight, editor.NoCommand) {
		t.Fatalf("old Indent default is not masked: %+v", st.Bindings)
	}
	h.tt.Key(newMods, newKey)
	if !strings.Contains(d.buf.String(), "\tpackage main") {
		t.Fatalf("rebound Indent did not indent the line: %q", d.buf.String())
	}

	// The config on disk has the override, and a fresh app resolves it.
	reloaded := config.Load(path)
	if got := reloaded.Shortcuts[cmd.id]; got != shortcutSpecFromKey(newMods, newKey) {
		t.Fatalf("reloaded shortcuts = %v", reloaded.Shortcuts)
	}
	h2 := newHarnessWithConfig(t, root, reloaded)
	if b := h2.a.resolvedShortcut(cmd); !b.bound || b.mods != newMods || b.key != newKey {
		t.Fatalf("reloaded resolved shortcut = %+v", b)
	}

	// Clearing stores an explicit unbind and frees the old default.
	h.a.setCommandShortcut(cmd.id, shortcutBinding{})
	if got := h.a.cfg.Shortcuts[cmd.id]; got != "" {
		t.Fatalf("cleared override stored %q, want empty", got)
	}
	if b := h.a.resolvedShortcut(cmd); b.bound {
		t.Fatalf("cleared command still bound: %+v", b)
	}
	if got := h.a.commandShortcutDisplay(cmd); got != "" {
		t.Fatalf("cleared command display = %q", got)
	}
	bs := h.a.editorBindings()
	if !keymapHasBinding(bs, ui.Cmd, ui.KeyBracketRight, editor.NoCommand) {
		t.Fatalf("cleared Indent default is not masked: %+v", bs)
	}

	// Resetting drops the override so the default comes back.
	h.a.resetCommandShortcut(cmd.id)
	if _, ok := h.a.cfg.Shortcuts[cmd.id]; ok {
		t.Fatalf("reset left override %q", h.a.cfg.Shortcuts[cmd.id])
	}
	if b := h.a.resolvedShortcut(cmd); !b.bound || b.mods != ui.Cmd || b.key != ui.KeyBracketRight {
		t.Fatalf("reset resolved shortcut = %+v", b)
	}
	if got := config.Load(path).Shortcuts[cmd.id]; got != "" {
		t.Fatalf("reset did not persist: %q", got)
	}
}

func TestShortcutSettingsRecorderEditsAndRefusesConflicts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := config.Load(path)
	h := newHarnessWithConfig(t, "", cfg)
	cmd := keymapCommand(t, "edit.indent")
	rev := ui.NewSignal(0)
	bump := func() { rev.Set(rev.Peek() + 1) }
	tt := ui.NewTester(func() {
		ui.Dynamic(func() {
			rev.Get()
			card(func() { h.a.shortcutSettingRow(cmd, bump) })
		})
	}, 620, 80)
	tt.Frame()

	if err := tt.Click("Shortcut for " + commandLabel(cmd.id)); err != nil {
		t.Fatal(err)
	}
	// A conflict is shown in the field and nothing is stored.
	tt.Key(ui.Cmd, ui.KeyD)
	tt.Frame()
	if got := cfg.Shortcuts[cmd.id]; got != "" {
		t.Fatalf("conflicting key stored %q", got)
	}
	if texts := strings.Join(tt.Texts(), " "); !strings.Contains(texts, "used by Add Editor on Right") {
		t.Fatalf("conflict not shown: %q", texts)
	}
	// Escape cancels recording.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// A free key is recorded and saved.
	if err := tt.Click("Shortcut for " + commandLabel(cmd.id)); err != nil {
		t.Fatal(err)
	}
	newMods, newKey := ui.Cmd|ui.Alt, ui.KeyY
	tt.Key(newMods, newKey)
	tt.Frame()
	if got := cfg.Shortcuts[cmd.id]; got != shortcutSpecFromKey(newMods, newKey) {
		t.Fatalf("recorded spec = %q", got)
	}
	if got := config.Load(path).Shortcuts[cmd.id]; got != shortcutSpecFromKey(newMods, newKey) {
		t.Fatalf("recorded spec not saved: %q", got)
	}
	// The rebuilt row shows the new key and offers Reset and Clear.
	if !tt.HasText(shortcutDisplay(newMods, newKey)) {
		t.Fatalf("field does not show the recorded key: %q", tt.Texts())
	}
	if err := tt.Click("Clear shortcut for " + commandLabel(cmd.id)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got, ok := cfg.Shortcuts[cmd.id]; !ok || got != "" {
		t.Fatalf("Clear stored %q, %v; want explicit unbind", got, ok)
	}
	if !tt.HasText("Unassigned") {
		t.Fatalf("cleared field does not show Unassigned: %q", tt.Texts())
	}
	if err := tt.Click("Reset shortcut for " + commandLabel(cmd.id)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := cfg.Shortcuts[cmd.id]; ok {
		t.Fatalf("Reset left %q", cfg.Shortcuts[cmd.id])
	}
	if !tt.HasText(shortcutDisplay(ui.Cmd, ui.KeyBracketRight)) {
		t.Fatalf("reset field does not show default key: %q", tt.Texts())
	}
}

func TestKeymapPaletteSettingsAndMenusReadLiveShortcuts(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"main.go": "package main\n", "a.txt": "a\n"}))
	h.open("main.go")
	cmd := keymapCommand(t, "edit.indent")
	newMods, newKey := ui.Cmd|ui.Alt, ui.KeyY
	if why := h.a.shortcutConflict(cmd.id, newMods, newKey); why != "" {
		t.Fatalf("test shortcut conflicts: %s", why)
	}
	h.a.setCommandShortcut(cmd.id, shortcutBinding{mods: newMods, key: newKey, bound: true})
	wantDisplay := shortcutDisplay(newMods, newKey)

	// Palette shows the resolved shortcut.
	h.a.openPalette()
	h.a.quick.query = ">" + cmd.id
	h.a.quick.input.Set(">" + cmd.id)
	h.a.quick.ranked = "\x00"
	h.a.rankQuick()
	h.tt.Frame()
	if !h.tt.HasText(wantDisplay) {
		t.Fatalf("palette does not show %q for %s: %q", wantDisplay, cmd.id, h.tt.Texts())
	}
	h.a.closeQuickOpen()
	h.tt.Frame()

	// The settings row shows the same shortcut.
	tt := ui.NewTester(func() { card(func() { h.a.shortcutSettingRow(cmd, func() {}) }) }, 620, 80)
	tt.Frame()
	if !tt.HasText(wantDisplay) {
		t.Fatalf("settings row does not show %q: %q", wantDisplay, tt.Texts())
	}

	// An existing menu path follows the live key: the font size menu's
	// accelerator is rebuilt from the command table.
	fontMods, fontKey := ui.Cmd|ui.Alt, ui.Key9
	if why := h.a.shortcutConflict("font.bigger", fontMods, fontKey); why != "" {
		t.Fatalf("font shortcut conflicts: %s", why)
	}
	h.a.setCommandShortcut("font.bigger", shortcutBinding{mods: fontMods, key: fontKey, bound: true})
	var fontItemAccel string
	for _, item := range h.a.editorFontSizeMenu(func(func()) {}) {
		if item.Label == commandLabel("font.bigger") {
			fontItemAccel = item.Accelerator
		}
	}
	if want := (ui.KeyShortcut{Mods: fontMods, Key: fontKey}).Accelerator(); fontItemAccel != want {
		t.Fatalf("font menu accelerator = %q, want %q", fontItemAccel, want)
	}

	// Project tree context menu items read the resolved command key too.
	treeMods, treeKey := ui.Cmd|ui.Alt, ui.Key8
	if why := h.a.shortcutConflict("files.copyPath", treeMods, treeKey); why != "" {
		t.Fatalf("copy path shortcut conflicts: %s", why)
	}
	h.a.setCommandShortcut("files.copyPath", shortcutBinding{mods: treeMods, key: treeKey, bound: true})
	h.tt.Frame()
	if err := h.tt.RightClick("a.txt"); err != nil {
		t.Fatalf("right click a.txt: %v", err)
	}
	h.tt.Frame()
	if acc, ok := menuAccelerator(h, locales.MsgCopyPath()); !ok {
		t.Fatal("copy path item missing from tree menu")
	} else if want := (ui.KeyShortcut{Mods: treeMods, Key: treeKey}).Accelerator(); acc != want {
		t.Fatalf("copy path menu accelerator = %q, want %q", acc, want)
	}
	// Clear the menus before cleanup.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
}

func TestVSCodePresetSelectNextVsSplitEndToEnd(t *testing.T) {
	root := writeTree(t, map[string]string{"main.go": "foo foo foo\n"})

	// VS Code preset: Cmd+D selects the next occurrence in the editor.
	vsCfg := &config.Config{ConfirmClose: true, KeymapPreset: "vscode"}
	vsCfg.Trust(root)
	h := newHarnessWithConfig(t, root, vsCfg)
	h.open("main.go")
	st := h.a.activeEditor()
	st.GoTo(editor.Pos{Line: 0, Col: 0})
	h.tt.Frame()
	h.tt.Key(ui.Cmd, ui.KeyD)
	h.tt.Frame()
	h.tt.Key(ui.Cmd, ui.KeyD)
	h.tt.Frame()
	if len(st.Selections()) < 2 {
		t.Fatalf("vscode Cmd+D selected %d occurrences, want at least 2 (selections %+v)", len(st.Selections()), st.Selections())
	}
	if got := len(h.a.groups()); got != 1 {
		t.Fatalf("vscode Cmd+D split the editor into %d groups", got)
	}

	// See default: Cmd+D splits the editor, as it always has.
	defCfg := &config.Config{ConfirmClose: true}
	defCfg.Trust(root)
	h2 := newHarnessWithConfig(t, root, defCfg)
	h2.open("main.go")
	st2 := h2.a.activeEditor()
	st2.GoTo(editor.Pos{Line: 0, Col: 0})
	h2.tt.Frame()
	h2.tt.Key(ui.Cmd, ui.KeyD)
	h2.tt.Frame()
	if got := len(h2.a.groups()); got != 2 {
		t.Fatalf("See default Cmd+D left %d groups, want 2", got)
	}
}

func TestAppCommandRebindAppliesLive(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"main.go": "package main\n"}))
	h.tt.Frame()
	before := h.a.sidebarOff.Peek()
	newMods, newKey := ui.Cmd|ui.Alt, ui.Key8
	if why := h.a.shortcutConflict("navigator.toggle", newMods, newKey); why != "" {
		t.Fatalf("test shortcut conflicts: %s", why)
	}
	h.a.setCommandShortcut("navigator.toggle", shortcutBinding{mods: newMods, key: newKey, bound: true})
	h.tt.Frame()
	// The old key no longer runs the command.
	h.tt.Key(ui.Cmd, ui.KeyB)
	h.tt.Frame()
	if got := h.a.sidebarOff.Peek(); got != before {
		t.Fatalf("old Sidebar key still toggled the sidebar: %v", got)
	}
	// The new key does, in the live window.
	h.tt.Key(newMods, newKey)
	h.tt.Frame()
	if got := h.a.sidebarOff.Peek(); got == before {
		t.Fatalf("rebound Sidebar key did not toggle the sidebar: %v", got)
	}
}

func TestImportVSCodeKeymapMapsEditorActions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "keybindings.json")
	raw := `[
  {"key": "cmd+d", "command": "editor.action.addSelectionToNextFindMatch"},
  {"key": "cmd+shift+l", "command": "editor.action.selectHighlights"},
  {"key": "alt+shift+down", "command": "editor.action.copyLinesDownAction"},
  {"key": "cmd+/", "command": "editor.action.commentLine"},
  {"key": "cmd+alt+up", "command": "editor.action.insertCursorAbove"}
]`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "")
	n, err := h.a.ImportVSCodeKeymap(path)
	if err != nil {
		t.Fatal(err)
	}
	if n != 5 {
		t.Fatalf("imported %d shortcuts, want 5", n)
	}
	for id, want := range map[string]shortcutBinding{
		"selection.nextOccurrence": {mods: ui.Cmd, key: ui.KeyD, bound: true},
		"selection.allOccurrences": {mods: ui.Cmd | ui.Shift, key: ui.KeyL, bound: true},
		"edit.duplicateLinesDown":  {mods: ui.Alt | ui.Shift, key: ui.KeyDown, bound: true},
		"edit.toggleComment":       {mods: ui.Cmd, key: ui.KeySlash, bound: true},
		"selection.addCursorAbove": {mods: ui.Cmd | ui.Alt, key: ui.KeyUp, bound: true},
	} {
		if got := h.a.resolvedShortcut(keymapCommand(t, id)); got != want {
			t.Errorf("imported %s = %+v, want %+v", id, got, want)
		}
	}
}
