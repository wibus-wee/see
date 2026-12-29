package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui/editor"
	"see/locales"
)

func TestSelectionAndTransformMenuRoutes(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"main.go": "package main\n\nfunc main() {\n\tprintln(\"hello world\")\n}\n"}))
	h.open("main.go")
	update := func(fn func()) { fn() }

	selection := h.a.selectionMenu(update)
	if got, want := editorMenuLabels(selection), []string{
		"Select All", "Collapse to Single Cursor",
		"-",
		"Select Next Occurrence", "Select Previous Occurrence", "Select All Occurrences in File",
		"-",
		"Add Cursor Above", "Add Cursor Below",
		"-",
		"Expand Selection", "Shrink Selection",
		"-",
		"Split Selection into Lines",
		"-",
		"Undo Selection Change", "Redo Selection Change",
	}; !slices.Equal(got, want) {
		t.Fatalf("Selection menu = %v, want %v", got, want)
	}
	transform := h.a.transformMenu(update)
	if got, want := editorMenuLabels(transform), []string{"Upper Case", "Lower Case", "Title Case", "Snake Case", "Kebab Case", "Camel Case", "Pascal Case", "-", "Sort Lines", "Reverse Lines", "Unique Lines", "Join Lines", "Trim Trailing Whitespace"}; !slices.Equal(got, want) {
		t.Fatalf("Transform menu = %v, want %v", got, want)
	}
	if item := editorMenuItem(selection, "Split Selection into Lines"); item == nil || !item.Disabled {
		t.Fatal("Split into Lines should be disabled without a selection")
	}
	if got := locales.Catalog.Format("en", commandMessages["selection.menu"], nil); got != "Selection" {
		t.Fatalf("English Selection menu label = %q", got)
	}
	if got := locales.Catalog.Format("zh-Hans", commandMessages["transform.menu"], nil); got != "文本转换" {
		t.Fatalf("Chinese Transform menu label = %q", got)
	}
	for _, id := range []string{
		"selection.all", "selection.nextOccurrence", "selection.previousOccurrence", "selection.allOccurrences",
		"selection.addCursorAbove", "selection.addCursorBelow", "selection.collapse",
		"selection.expand", "selection.shrink", "selection.splitLines",
		"selection.undoChange", "selection.redoChange",
		"transform.upperCase", "transform.lowerCase", "transform.titleCase", "transform.snakeCase", "transform.kebabCase", "transform.camelCase", "transform.pascalCase",
		"transform.sortLines", "transform.reverseLines", "transform.uniqueLines", "transform.joinLines", "transform.trimTrailingWhitespace",
	} {
		if !hasCommandID(id) {
			t.Errorf("command palette is missing %q", id)
		}
	}
}

func TestSelectionAndTransformMenuCommandsRun(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"main.go": "package main\n\nfunc main() {\n\tprintln(\"hello world\")\n}\n"}))
	d := h.open("main.go")
	st := h.a.activeEditor()
	update := func(fn func()) { fn() }

	clickEditorMenuItem(t, h.a.selectionMenu(update), "Select All")
	if got := st.Selection(); got.Start() != 0 || got.End() != d.buf.Len() {
		t.Fatalf("Select All selected %d:%d, want 0:%d", got.Start(), got.End(), d.buf.Len())
	}

	text := d.buf.String()
	start := strings.Index(text, "hello world")
	if start < 0 {
		t.Fatal("test string is missing")
	}
	st.Select(start, start+len("hello world"))
	clickEditorMenuItem(t, h.a.transformMenu(update), "Upper Case")
	if !strings.Contains(d.buf.String(), "HELLO WORLD") {
		t.Fatalf("Upper Case did not transform the selection: %q", d.buf.String())
	}
}

func TestSelectionAndTransformCommandEnablement(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"main.go": "x"}))
	if h.a.commandEnabled("selection.all") || h.a.commandEnabled("transform.upperCase") {
		t.Fatal("editor commands should be disabled without an editor")
	}
	h.open("main.go")
	st := h.a.activeEditor()
	if !h.a.commandEnabled("selection.all") || !h.a.commandEnabled("transform.upperCase") {
		t.Fatal("editor commands should be enabled for a writable editor")
	}
	for _, id := range []string{"selection.addCursorAbove", "selection.addCursorBelow", "selection.previousOccurrence", "selection.allOccurrences"} {
		if !h.a.commandEnabled(id) {
			t.Fatalf("%s should be enabled for an editor", id)
		}
	}
	if h.a.commandEnabled("selection.collapse") {
		t.Fatal("Collapse to Single Cursor should be disabled for a single cursor")
	}
	st.SetSelections(editor.Selection{Anchor: 0, Head: 0}, editor.Selection{Anchor: 1, Head: 1})
	if !h.a.commandEnabled("selection.collapse") {
		t.Fatal("Collapse to Single Cursor should be enabled for multiple cursors")
	}
	st.SetSelections(editor.Selection{Anchor: 0, Head: 0})
	if h.a.commandEnabled("selection.splitLines") {
		t.Fatal("Split Selection into Lines should be disabled without a selection")
	}
	st.Select(0, 1)
	if !h.a.commandEnabled("selection.splitLines") {
		t.Fatal("Split Selection into Lines should be enabled for a selection")
	}
	st.ReadOnly = true
	if h.a.commandEnabled("transform.upperCase") {
		t.Fatal("Transform commands should be disabled for a read-only editor")
	}
	if !h.a.commandEnabled("selection.all") {
		t.Fatal("Selection commands should remain enabled for a read-only editor")
	}
}

func editorMenuLabels(items []*mygo.MenuItem) []string {
	labels := make([]string, 0, len(items))
	for _, item := range items {
		if item.Type == mygo.MenuItemSeparator {
			labels = append(labels, "-")
		} else {
			labels = append(labels, item.Label)
		}
	}
	return labels
}

func editorMenuItem(items []*mygo.MenuItem, label string) *mygo.MenuItem {
	for _, item := range items {
		if item.Label == label {
			return item
		}
	}
	return nil
}

func clickEditorMenuItem(t *testing.T, items []*mygo.MenuItem, label string) {
	t.Helper()
	item := editorMenuItem(items, label)
	if item == nil {
		t.Fatalf("menu item %q is missing: %v", label, editorMenuLabels(items))
	}
	if item.Disabled {
		t.Fatalf("menu item %q is disabled", label)
	}
	if item.Click == nil {
		t.Fatalf("menu item %q has no action", label)
	}
	item.Click(item, nil)
}

func hasCommandID(id string) bool {
	for _, cmd := range commands() {
		if cmd.id == id {
			return true
		}
	}
	return false
}

func TestSelectionMultiCursorCommandsRun(t *testing.T) {
	useEnglishEditorMenu(t)
	source := "alpha beta\nalpha gamma\nalpha delta\n"
	h := newHarness(t, writeTree(t, map[string]string{"main.go": source}))
	h.open("main.go")
	st := h.a.activeEditor()
	update := func(fn func()) { fn() }
	second := strings.Index(source[1:], "alpha") + 1
	third := strings.Index(source[second+1:], "alpha") + second + 1
	row := func(item *mygo.MenuItem) *mygo.MenuItem { return item }

	selection := h.a.selectionMenu(update)
	for _, label := range []string{
		"Select Next Occurrence", "Select Previous Occurrence", "Select All Occurrences in File",
		"Add Cursor Above", "Add Cursor Below", "Collapse to Single Cursor", "Split Selection into Lines",
		"Undo Selection Change", "Redo Selection Change",
	} {
		item := row(editorMenuItem(selection, label))
		if item == nil || item.Subtitle == "" {
			t.Errorf("Selection menu item %q has no description: %+v", label, item)
		}
	}
	if got := editorMenuItem(selection, "Add Cursor Below").Subtitle; !strings.Contains(got, "line below") {
		t.Fatalf("Add Cursor Below subtitle = %q", got)
	}

	st.Select(0, len("alpha"))
	h.tt.Frame()
	clickEditorMenuItem(t, h.a.selectionMenu(update), "Select Next Occurrence")
	if got := len(st.Selections()); got != 2 {
		t.Fatalf("Select Next Occurrence left %d selections: %+v", got, st.Selections())
	}
	st.Select(second, second+len("alpha"))
	h.tt.Frame()
	clickEditorMenuItem(t, h.a.selectionMenu(update), "Select Previous Occurrence")
	if got := len(st.Selections()); got != 2 {
		t.Fatalf("Select Previous Occurrence left %d selections: %+v", got, st.Selections())
	}
	if got := st.Selections(); got[0].Start() != 0 || got[1].Start() != second {
		t.Fatalf("Select Previous Occurrence selections = %+v", got)
	}

	st.Select(0, len("alpha"))
	h.tt.Frame()
	clickEditorMenuItem(t, h.a.selectionMenu(update), "Select All Occurrences in File")
	if got := len(st.Selections()); got != 3 {
		t.Fatalf("Select All Occurrences in File left %d selections: %+v", got, st.Selections())
	}
	for i, start := range []int{0, second, third} {
		sel := st.Selections()[i]
		if sel.Start() != start || sel.End() != start+len("alpha") {
			t.Fatalf("occurrence %d = %+v, want %d:%d", i, sel, start, start+len("alpha"))
		}
	}

	st.Select(0, 0)
	h.tt.Frame()
	clickEditorMenuItem(t, h.a.selectionMenu(update), "Add Cursor Below")
	if got := len(st.Selections()); got != 2 {
		t.Fatalf("Add Cursor Below left %d selections: %+v", got, st.Selections())
	}
	clickEditorMenuItem(t, h.a.selectionMenu(update), "Add Cursor Below")
	if got := len(st.Selections()); got != 3 {
		t.Fatalf("second Add Cursor Below left %d selections: %+v", got, st.Selections())
	}
	clickEditorMenuItem(t, h.a.selectionMenu(update), "Collapse to Single Cursor")
	if got := len(st.Selections()); got != 1 {
		t.Fatalf("Collapse to Single Cursor left %d selections: %+v", got, st.Selections())
	}

	st.Select(second, second+1)
	h.tt.Frame()
	clickEditorMenuItem(t, h.a.selectionMenu(update), "Add Cursor Above")
	if got := len(st.Selections()); got != 2 {
		t.Fatalf("Add Cursor Above left %d selections: %+v", got, st.Selections())
	}
	clickEditorMenuItem(t, h.a.selectionMenu(update), "Collapse to Single Cursor")

	st.SetSelections(editor.Selection{Anchor: 0, Head: len("alpha beta\nalpha")})
	h.tt.Frame()
	clickEditorMenuItem(t, h.a.selectionMenu(update), "Split Selection into Lines")
	if got := len(st.Selections()); got != 2 {
		t.Fatalf("Split Selection into Lines left %d selections: %+v", got, st.Selections())
	}
	clickEditorMenuItem(t, h.a.selectionMenu(update), "Undo Selection Change")
	if got := len(st.Selections()); got >= 2 {
		t.Fatalf("Undo Selection Change did not restore the selection: %+v", st.Selections())
	}
	clickEditorMenuItem(t, h.a.selectionMenu(update), "Redo Selection Change")
	if got := len(st.Selections()); got != 2 {
		t.Fatalf("Redo Selection Change did not restore the split: %+v", st.Selections())
	}
}

func TestPaletteShowsMultiCursorCommandDescriptions(t *testing.T) {
	useEnglishEditorMenu(t)
	h := newHarness(t, writeTree(t, map[string]string{
		"main.go": "package main\n\nfunc main() {}\n",
	}))
	h.open("main.go")
	h.a.openPalette()
	h.a.quick.input.Set(">Add Cursor Below")
	h.tt.Frame()
	if len(h.a.quick.commands) == 0 || h.a.quick.commands[0].id != "selection.addCursorBelow" {
		t.Fatalf("palette did not rank Add Cursor Below first: %+v", h.a.quick.commands)
	}
	desc := commandDescription("selection.addCursorBelow")
	if desc == "" || !strings.Contains(desc, "line below") {
		t.Fatalf("Add Cursor Below description = %q", desc)
	}
	if !h.tt.HasText(commandLabel("selection.addCursorBelow")) || !h.tt.HasText(desc) {
		t.Fatalf("palette row lacks label or description: %v", h.tt.Texts())
	}

	h.a.quick.input.Set(">Edit All in Scope")
	h.tt.Frame()
	scopeDesc := commandDescription("edit.allInScope")
	if scopeDesc == "" || !strings.Contains(scopeDesc, commandLabel("selection.allOccurrences")) {
		t.Fatalf("Edit All in Scope description = %q, want it to point at %q", scopeDesc, commandLabel("selection.allOccurrences"))
	}
	if !h.tt.HasText(scopeDesc) {
		t.Fatalf("palette row lacks Edit All in Scope description: %v", h.tt.Texts())
	}
}
