package app

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"see/internal/lsp"
	"see/locales"
)

func TestSymbolPathAndChildren(t *testing.T) {
	s := outlineSymbols()
	if got := symbolPath(s, 1); !slices.Equal(got, []int{0, 1}) {
		t.Fatalf("path of Name = %v", got)
	}
	if got := symbolPath(s, 3); !slices.Equal(got, []int{3}) {
		t.Fatalf("path of Helper = %v", got)
	}
	if got := symbolChildren(s, -1); !slices.Equal(got, []int{0, 2, 3}) {
		t.Fatalf("top level = %v", got)
	}
	if got := symbolChildren(s, 0); !slices.Equal(got, []int{1}) {
		t.Fatalf("children of Server = %v", got)
	}
}

func jumpShortcut(t *testing.T, name string) command {
	t.Helper()
	for _, cmd := range commands() {
		if cmd.name == name {
			if cmd.shortcutKey == 0 {
				t.Fatalf("%s has no shortcut", name)
			}
			return cmd
		}
	}
	t.Fatalf("no command %s", name)
	return command{}
}

func TestFolderlessJumpBarStartsAtFile(t *testing.T) {
	dir := writeTree(t, map[string]string{"sub/a.go": outlineSource, "sub/neighbor.txt": "neighbor"})
	h := newHarness(t, "")
	d := h.open(filepath.Join(dir, "sub", "a.go"))
	g := h.a.focus
	st := h.a.activeEditor()
	at := st.Buffer.Offset(editor.Pos{Line: 3, Col: 3})
	st.Select(at, at)
	h.a.outline.shown = outlineKey{path: d.path, doc: d}
	h.a.outline.symbols = outlineSymbols()
	h.a.outline.enc = lsp.UTF16
	var names []string
	for _, segment := range h.a.jumpBarSegments(g, d.path) {
		names = append(names, segment.name)
	}
	if !slices.Equal(names, []string{"a.go", "Server", "Name"}) {
		t.Fatalf("folderless jump bar = %q, want file and symbols only", names)
	}
	var file ui.AccessInfo
	h.settleFrames(func() bool {
		var ok bool
		file, ok = h.tt.AccessByRole(ui.RoleMenuButton, "a.go")
		return ok && file.Bounds.W > 0
	})
	clickAccess(t, h.tt, file)
	h.settle(func() bool {
		dir := h.a.dirs[filepath.Dir(d.path)]
		return dir != nil && dir.loaded
	})
	if err := h.tt.Click("neighbor.txt"); err != nil {
		t.Fatal(err)
	}
	if got := h.a.activePath(); got != filepath.Join(filepath.Dir(d.path), "neighbor.txt") {
		t.Fatalf("file crumb did not open the selected sibling (active=%q)", got)
	}
}

func TestJumpBarFollowsCursorAndJumps(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.go": outlineSource, "notes.txt": "plain", "sub/b.go": "package sub\n"}))
	h.a.cfg.Trust(h.a.root)
	client := &fileSymbolClient{fakeClient: h.fc, symbols: func(context.Context, string) ([]lsp.DocumentSymbol, error) { return outlineSymbols(), nil }}
	h.a.lsp = serverOf(h.a.root, client)
	defer h.a.lsp.StopWait(time.Second)
	h.open("a.go")
	st := h.a.activeEditor()
	moveTo := func(line, col int) {
		at := st.Buffer.Offset(editor.Pos{Line: line, Col: col})
		st.Select(at, at)
		h.tt.Frame()
	}
	moveTo(3, 3)
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == 4 })
	h.tt.Frame()
	for _, text := range []string{"a.go", "Server", "Name"} {
		if !h.tt.HasText(text) {
			t.Fatalf("missing %q in %q", text, h.tt.Texts())
		}
	}
	if h.a.navigator.Get() == navOutline {
		t.Fatal("the jump bar needs the outline navigator")
	}
	shot := func(env string) {
		out := os.Getenv(env)
		if out == "" {
			return
		}
		for _, dark := range []bool{false, true} {
			h.tt.SetDark(dark)
			h.tt.Frame()
			name := out
			if dark {
				name = strings.TrimSuffix(out, ".png") + "-dark.png"
			}
			f, err := os.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if err = png.Encode(f, h.tt.Image()); err != nil {
				t.Fatal(err)
			}
			if err = f.Close(); err != nil {
				t.Fatal(err)
			}
		}
		h.tt.SetDark(false)
		h.tt.Frame()
	}
	shot("SEE_JUMPBAR_SCREENSHOT")

	moveTo(8, 6)
	if !h.tt.HasText("Helper") || h.tt.HasText("Name") {
		t.Fatalf("jump bar did not follow the cursor: %q", h.tt.Texts())
	}
	moveTo(0, 2)
	if !h.tt.HasText("No Selection") {
		t.Fatalf("no No Selection outside symbols: %q", h.tt.Texts())
	}

	// Clicking a symbol segment lists its siblings.
	moveTo(3, 3)
	if err := h.tt.Click("Server"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if got := drawnMenuItems(h.tt); !slices.Equal(got, []string{"Server", "(*Server).Start", "Helper"}) {
		t.Fatalf("Server's siblings = %q", got)
	}
	shot("SEE_JUMPBAR_MENU_SCREENSHOT")
	if err := h.tt.Click("Helper"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if pos := st.CursorPos(); pos.Line != 8 {
		t.Fatalf("cursor at %v after choosing Helper", pos)
	}
	if !h.tt.HasText("Helper") || h.tt.HasText("Name") {
		t.Fatalf("jump bar did not follow the jump: %q", h.tt.Texts())
	}

	// Show Document Items opens the current-file symbol picker from the keyboard.
	moveTo(3, 3)
	docItems := jumpShortcut(t, "Show Document Items")
	h.tt.Key(docItems.shortcutMods, docItems.shortcutKey)
	h.tt.Frame()
	g := h.a.focus
	if !g.jumpSymbols || len(h.a.jumpSymbolMatches(g.jumpSymbolFilter)) != len(outlineSymbols()) {
		t.Fatalf("document items did not open the full symbol picker: open=%v matches=%d", g.jumpSymbols, len(h.a.jumpSymbolMatches(g.jumpSymbolFilter)))
	}
	if !h.tt.HasText(outlineText("filterSymbols")) {
		t.Fatalf("symbol picker has no filter field: %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if pos := st.CursorPos(); pos.Line != 3 || pos.Col != 3 || !st.Focused() {
		t.Fatalf("Escape changed editor position or focus: cursor=%v focused=%v", pos, st.Focused())
	}

	// Show Group Files lists the file's siblings, folders as submenus.
	files := jumpShortcut(t, "Show Group Files")
	h.tt.Key(files.shortcutMods, files.shortcutKey)
	h.settle(func() bool { return slices.Contains(drawnMenuItems(h.tt), "notes.txt") })
	if got := drawnMenuItems(h.tt); !slices.Equal(got, []string{"sub", "a.go", "notes.txt"}) {
		t.Fatalf("group files = %q", got)
	}
	if err := h.tt.Click("notes.txt"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if got := h.a.activePath(); got != filepath.Join(h.a.root, "notes.txt") {
		t.Fatalf("active = %q after choosing notes.txt", got)
	}
	if len(drawnMenuItems(h.tt)) != 0 {
		t.Fatal("menu still open")
	}
	if len(h.a.hist.Back) == 0 {
		t.Fatal("jumping to a file left no way back")
	}
}

func TestJumpBarSymbolPickerFiltersNavigatesAndDismisses(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.go": outlineSource}))
	h.a.cfg.Trust(h.a.root)
	client := &fileSymbolClient{fakeClient: h.fc, symbols: func(context.Context, string) ([]lsp.DocumentSymbol, error) { return outlineSymbols(), nil }}
	h.a.lsp = serverOf(h.a.root, client)
	defer h.a.lsp.StopWait(time.Second)
	h.open("a.go")
	st := h.a.activeEditor()
	moveTo := func(line, col int) {
		at := st.Buffer.Offset(editor.Pos{Line: line, Col: col})
		st.Select(at, at)
		h.tt.Frame()
	}
	moveTo(3, 3)
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == 4 })
	h.tt.Frame()
	g := h.a.focus

	if err := h.tt.Click("Name"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if !g.jumpSymbols || len(h.a.jumpSymbolMatches(g.jumpSymbolFilter)) != 4 {
		t.Fatalf("clicking the current symbol did not open all document items: open=%v matches=%d", g.jumpSymbols, len(h.a.jumpSymbolMatches(g.jumpSymbolFilter)))
	}
	h.tt.Type("elp")
	h.tt.Frame()
	if got := h.a.jumpSymbolMatches(g.jumpSymbolFilter); len(got) != 1 || got[0] != 3 {
		t.Fatalf("filter matches = %v for %q", got, g.jumpSymbolFilter)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if pos := st.CursorPos(); pos.Line != 8 || g.jumpSymbols {
		t.Fatalf("Enter did not jump to the filtered symbol: cursor=%v pickerOpen=%v", pos, g.jumpSymbols)
	}

	moveTo(3, 3)
	docItems := jumpShortcut(t, "Show Document Items")
	h.tt.Key(docItems.shortcutMods, docItems.shortcutKey)
	h.tt.Frame()
	if !g.jumpSymbols || len(h.a.jumpSymbolMatches(g.jumpSymbolFilter)) != 4 {
		t.Fatalf("Control+6 did not open the same symbol picker: open=%v matches=%d", g.jumpSymbols, len(h.a.jumpSymbolMatches(g.jumpSymbolFilter)))
	}
	h.tt.Type("e")
	h.tt.Frame()
	h.tt.Key(0, ui.KeyDown)
	h.tt.Frame()
	if g.jumpSymbolSelection != 2 {
		t.Fatalf("Down selected symbol %d, want 2", g.jumpSymbolSelection)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if pos := st.CursorPos(); pos.Line != 6 {
		t.Fatalf("Enter after keyboard navigation moved to %v, want line 6", pos)
	}

	before := st.CursorPos()
	h.tt.Key(docItems.shortcutMods, docItems.shortcutKey)
	h.tt.Frame()
	h.tt.Type("Helper")
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if pos := st.CursorPos(); pos != before || g.jumpSymbols || !st.Focused() {
		t.Fatalf("Escape changed editor position or focus: before=%v after=%v pickerOpen=%v focused=%v", before, pos, g.jumpSymbols, st.Focused())
	}
}

func TestJumpBarImmediateFilterWithNilEditorThemeAndDiagnostics(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.go": outlineSource}))
	h.a.cfg.Trust(h.a.root)
	client := &fileSymbolClient{fakeClient: h.fc, symbols: func(context.Context, string) ([]lsp.DocumentSymbol, error) { return outlineSymbols(), nil }}
	h.a.lsp = serverOf(h.a.root, client)
	defer h.a.lsp.StopWait(time.Second)
	d := h.open("a.go")
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == 4 })
	st := h.a.activeEditor()
	d.diagnosticVersion = d.buf.Version()
	d.diagnostics = []editor.Diagnostic{{Start: 0, Severity: editor.SeverityError, Message: "diagnostic"}}
	st.Theme = nil
	h.a.theme, h.a.edTheme = nil, nil
	original := d.buf.String()
	docItems := jumpShortcut(t, "Show Document Items")
	h.tt.Key(docItems.shortcutMods, docItems.shortcutKey)
	h.tt.Type("Helper")
	g := h.a.focus
	if !g.jumpSymbols || g.jumpSymbolFilter != "Helper" {
		t.Fatalf("immediate input was not filtered: open=%v filter=%q", g.jumpSymbols, g.jumpSymbolFilter)
	}
	if d.buf.String() != original {
		t.Fatal("immediate picker input changed the document")
	}
	if st.Theme != h.a.edTheme {
		t.Fatalf("editor theme = %p, want app editor theme %p", st.Theme, h.a.edTheme)
	}
}

func TestJumpBarOutsideDismissPreservesSearchFocus(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.go": outlineSource}))
	h.a.cfg.Trust(h.a.root)
	client := &fileSymbolClient{fakeClient: h.fc, symbols: func(context.Context, string) ([]lsp.DocumentSymbol, error) { return outlineSymbols(), nil }}
	h.a.lsp = serverOf(h.a.root, client)
	defer h.a.lsp.StopWait(time.Second)
	d := h.open("a.go")
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == 4 })
	docItems := jumpShortcut(t, "Show Document Items")
	h.tt.Key(docItems.shortcutMods, docItems.shortcutKey)
	filterLabel := commandLabel("files.filter")
	if err := h.tt.Click(filterLabel); err != nil {
		t.Fatalf("click file filter: %v", err)
	}
	if h.a.focus.jumpSymbols {
		t.Fatal("clicking the file filter left the picker open")
	}
	if !h.tt.Focused(filterLabel) {
		t.Fatal("outside click did not leave focus on the file filter")
	}
	original := d.buf.String()
	h.tt.Type("focus")
	if h.a.filter.query != "focus" {
		t.Fatalf("file filter query = %q, want focus", h.a.filter.query)
	}
	if d.buf.String() != original {
		t.Fatal("typing after outside dismissal changed the document")
	}
}

func TestJumpBarOutsidePointerFocusesFileTreeSearch(t *testing.T) {
	const fillerCount = 381
	names := make([]string, 0, fillerCount+5)
	for i := range fillerCount {
		names = append(names, fmt.Sprintf("symbol%03d", i))
	}
	names = append(names, "retryDir", "releaseStandalonePath", "releaseStandalonePathIfIdle", "releaseStandalonePathWhen", "releaseStandalonePathAlias")
	source := "package a\n" + strings.Repeat("\n", len(names)+2)
	symbols := make([]lsp.DocumentSymbol, len(names))
	for i, name := range names {
		line := i + 1
		symbols[i] = lsp.DocumentSymbol{
			Name: name, Kind: 12, Position: lsp.Position{Line: line},
			Range: lsp.Range{Start: lsp.Position{Line: line}, End: lsp.Position{Line: line + 1}},
		}
	}
	h := newHarness(t, writeTree(t, map[string]string{"a.go": source}))
	h.tt.Resize(800, 600)
	h.a.cfg.Trust(h.a.root)
	client := &fileSymbolClient{fakeClient: h.fc, symbols: func(context.Context, string) ([]lsp.DocumentSymbol, error) { return symbols, nil }}
	h.a.lsp = serverOf(h.a.root, client)
	defer h.a.lsp.StopWait(time.Second)
	d := h.open("a.go")
	st := h.a.activeEditor()
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == len(symbols) })
	if h.a.navigator.Get() != navFiles {
		t.Fatalf("navigator=%v, want the file tree", h.a.navigator.Get())
	}
	current := symbols[fillerCount]
	at := st.Buffer.Offset(editor.Pos{Line: current.Position.Line, Col: 0})
	st.Select(at, at)
	h.tt.Frame()
	if err := h.tt.Click(current.Name); err != nil {
		t.Fatalf("open picker from current symbol crumb: %v", err)
	}
	g := h.a.focus
	if !g.jumpSymbols {
		t.Fatal("clicking the current symbol crumb did not open the picker")
	}
	if !h.tt.Focused(outlineText("filterSymbols")) {
		t.Fatal("picker input did not take focus when opened from the crumb")
	}
	filterLabel := commandLabel("files.filter")
	filterBounds, found := h.tt.Find(filterLabel)
	if !found || filterBounds.W <= 0 || filterBounds.H <= 0 {
		t.Fatalf("file-tree Search field has no visible bounds: %+v found=%v", filterBounds, found)
	}
	x, y := filterBounds.X+filterBounds.W/2, filterBounds.Y+filterBounds.H/2
	h.tt.MoveTo(ui.Point{X: x, Y: y})
	h.tt.Press(ui.Point{X: x, Y: y}, 0)
	if g.jumpSymbols {
		t.Fatal("outside pointer press did not dismiss the picker")
	}
	if !h.tt.Focused(filterLabel) {
		t.Fatal("outside pointer press did not focus the file-tree Search field")
	}
	h.tt.Release(ui.Point{X: x, Y: y})
	if !h.tt.Focused(filterLabel) {
		t.Fatal("releasing the outside pointer press lost file-tree Search focus")
	}
	h.tt.Advance(50 * time.Millisecond)
	if !h.tt.Focused(filterLabel) {
		t.Fatal("file-tree Search lost focus before typing")
	}
	original := d.buf.String()
	h.tt.Type("jumpbar")
	if h.a.filter.query != "jumpbar" {
		t.Fatalf("file-tree Search query=%q, want jumpbar", h.a.filter.query)
	}
	if d.buf.String() != original {
		t.Fatal("typing after outside pointer dismissal changed the document")
	}
}

func TestJumpBarEnterUsesHighlightedSymbolAfterTab(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.go": outlineSource}))
	h.a.cfg.Trust(h.a.root)
	client := &fileSymbolClient{fakeClient: h.fc, symbols: func(context.Context, string) ([]lsp.DocumentSymbol, error) { return outlineSymbols(), nil }}
	h.a.lsp = serverOf(h.a.root, client)
	defer h.a.lsp.StopWait(time.Second)
	d := h.open("a.go")
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == 4 })
	docItems := jumpShortcut(t, "Show Document Items")
	h.tt.Key(docItems.shortcutMods, docItems.shortcutKey)
	g := h.a.focus
	first := outlineSymbols()[0]
	firstLabel := fmt.Sprintf("%s, line %d", first.Name, first.Position.Line+1)
	h.tt.Key(0, ui.KeyTab)
	if !h.tt.Focused(firstLabel) {
		t.Fatalf("Tab did not focus first result %q", firstLabel)
	}
	h.tt.Key(0, ui.KeyDown)
	selected := g.jumpSymbolSelection
	if selected != 1 {
		t.Fatalf("Down selected symbol %d, want symbol 1", selected)
	}
	h.tt.Key(0, ui.KeyEnter)
	wantLine := outlineSymbols()[selected].Position.Line
	if got := h.a.activeEditor().CursorPos().Line; got != wantLine {
		t.Fatalf("Enter after Tab and Down jumped to line %d, want selected symbol line %d", got, wantLine)
	}
	if g.jumpSymbols {
		t.Fatal("Enter left the picker open")
	}
	if d.buf.String() != outlineSource {
		t.Fatal("choosing a symbol changed the document")
	}
}

func TestJumpBarSymbolPickerRendersFilteredRows(t *testing.T) {
	const fillerCount = 381
	names := make([]string, 0, fillerCount+5)
	for i := range fillerCount {
		names = append(names, fmt.Sprintf("symbol%03d", i))
	}
	names = append(names, "retryDir", "releaseStandalonePath", "releaseStandalonePathIfIdle", "releaseStandalonePathWhen", "releaseStandalonePathAlias")
	source := "package a\n" + strings.Repeat("\n", len(names)+2)
	symbols := make([]lsp.DocumentSymbol, len(names))
	for i, name := range names {
		line := i + 1
		symbols[i] = lsp.DocumentSymbol{
			Name: name, Kind: 12, Position: lsp.Position{Line: line},
			Range: lsp.Range{Start: lsp.Position{Line: line}, End: lsp.Position{Line: line + 1}},
		}
	}
	h := newHarness(t, writeTree(t, map[string]string{"a.go": source}))
	h.tt.Resize(800, 600)
	h.a.cfg.Trust(h.a.root)
	client := &fileSymbolClient{fakeClient: h.fc, symbols: func(context.Context, string) ([]lsp.DocumentSymbol, error) { return symbols, nil }}
	h.a.lsp = serverOf(h.a.root, client)
	defer h.a.lsp.StopWait(time.Second)
	h.open("a.go")
	st := h.a.activeEditor()
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == len(symbols) })
	docItems := jumpShortcut(t, "Show Document Items")
	assertRowBounds := func(label string) ui.Rect {
		t.Helper()
		rect, found := h.tt.Find(label)
		if !found || rect.W < 400 || rect.H < 24 || rect.X < 0 || rect.Y < 0 || rect.X+rect.W > 800 || rect.Y+rect.H > 600 {
			t.Fatalf("row %q is clipped or outside the 800×600 DIP window: rect=%+v found=%v, want at least 400×24 DIPs", label, rect, found)
		}
		return rect
	}

	h.tt.Key(docItems.shortcutMods, docItems.shortcutKey)
	h.tt.Frame()
	g := h.a.focus
	lateIndex := slices.IndexFunc(h.a.outline.symbols, func(s lsp.DocumentSymbol) bool { return s.Name == "retryDir" })
	if lateIndex < fillerCount {
		t.Fatalf("retryDir index=%d, want at least %d", lateIndex, fillerCount)
	}
	for _, target := range []int{1, len(symbols) / 2, lateIndex} {
		for g.jumpSymbolSelection < target {
			h.tt.Key(0, ui.KeyDown)
		}
		h.tt.Frame()
		first, last := g.jumpSymbolList.Visible()
		symbol := h.a.outline.symbols[target]
		label := fmt.Sprintf("%s, line %d", symbol.Name, symbol.Position.Line+1)
		rect := assertRowBounds(label)
		if target < first || target >= last {
			t.Fatalf("selected row %d is outside visible range %d..%d: rect=%+v", target, first, last, rect)
		}
	}
	late := h.a.outline.symbols[lateIndex]
	lateLabel := fmt.Sprintf("%s, line %d", late.Name, late.Position.Line+1)
	h.tt.Type("retryDir")
	h.tt.Frame()
	first, last := g.jumpSymbolList.Visible()
	lateRect := assertRowBounds(lateLabel)
	if first != 0 || last != 1 {
		t.Fatalf("retryDir singleton after late-row filtering: visible=[%d,%d) rect=%+v", first, last, lateRect)
	}
	if err := h.tt.Click(lateLabel); err != nil {
		t.Fatalf("filtered singleton row is not clickable: %v", err)
	}
	h.tt.Frame()
	if pos := st.CursorPos(); pos.Line != late.Position.Line {
		t.Fatalf("clicking retryDir moved to %v, want line %d", pos, late.Position.Line)
	}

	h.tt.Key(docItems.shortcutMods, docItems.shortcutKey)
	h.tt.Frame()
	h.tt.Type("releaseStandalonePath")
	h.tt.Frame()
	first, last = g.jumpSymbolList.Visible()
	if first != 0 || last != 4 {
		t.Fatalf("releaseStandalonePath visible rows=[%d,%d), want [0,4)", first, last)
	}
	for _, row := range []string{
		"releaseStandalonePath",
		"releaseStandalonePathIfIdle",
		"releaseStandalonePathWhen",
		"releaseStandalonePathAlias",
	} {
		index := slices.IndexFunc(h.a.outline.symbols, func(s lsp.DocumentSymbol) bool { return s.Name == row })
		symbol := h.a.outline.symbols[index]
		label := fmt.Sprintf("%s, line %d", symbol.Name, symbol.Position.Line+1)
		assertRowBounds(label)
	}
	lastIndex := slices.IndexFunc(h.a.outline.symbols, func(s lsp.DocumentSymbol) bool { return s.Name == "releaseStandalonePathAlias" })
	lastSymbol := h.a.outline.symbols[lastIndex]
	lastLabel := fmt.Sprintf("%s, line %d", lastSymbol.Name, lastSymbol.Position.Line+1)
	if err := h.tt.Click(lastLabel); err != nil {
		t.Fatalf("fourth filtered row is not clickable: %v", err)
	}
	h.tt.Frame()
	if pos := st.CursorPos(); pos.Line != lastSymbol.Position.Line {
		t.Fatalf("clicking the fourth match moved to %v, want line %d", pos, lastSymbol.Position.Line)
	}
}

func TestJumpBarKeepsDeepCurrentSymbolReachableWhenNarrow(t *testing.T) {
	const source = "package a\nfunc f() {}\n"
	current := strings.Repeat("VeryLongCurrentSymbol", 4)
	var symbols []lsp.DocumentSymbol
	for depth := 0; depth < 6; depth++ {
		symbols = append(symbols, lsp.DocumentSymbol{
			Name:     strings.Repeat("Ancestor", 3) + string(rune('A'+depth)),
			Kind:     12,
			Depth:    depth,
			Position: lsp.Position{Line: 1},
			Range:    lsp.Range{Start: lsp.Position{Line: 1}, End: lsp.Position{Line: 2}},
		})
	}
	symbols = append(symbols,
		lsp.DocumentSymbol{
			Name:     "AlternateParent",
			Kind:     12,
			Depth:    5,
			Position: lsp.Position{Line: 1},
			Range:    lsp.Range{Start: lsp.Position{Line: 1}, End: lsp.Position{Line: 2}},
		},
		lsp.DocumentSymbol{
			Name:     current,
			Kind:     12,
			Depth:    6,
			Position: lsp.Position{Line: 1},
			Range:    lsp.Range{Start: lsp.Position{Line: 1}, End: lsp.Position{Line: 2}},
		},
		lsp.DocumentSymbol{
			Name:     "Alternate",
			Kind:     12,
			Depth:    6,
			Position: lsp.Position{Line: 2},
			Range:    lsp.Range{Start: lsp.Position{Line: 2}, End: lsp.Position{Line: 3}},
		},
	)
	parent := symbols[6].Name
	h := newHarness(t, writeTree(t, map[string]string{"deep/branch/a.go": source}))
	h.a.cfg.Trust(h.a.root)
	client := &fileSymbolClient{fakeClient: h.fc, symbols: func(context.Context, string) ([]lsp.DocumentSymbol, error) { return symbols, nil }}
	h.a.lsp = serverOf(h.a.root, client)
	defer h.a.lsp.StopWait(time.Second)
	h.open("deep/branch/a.go")
	h.a.sidebarOff.Set(true)
	st := h.a.activeEditor()
	at := st.Buffer.Offset(editor.Pos{Line: 1, Col: 5})
	st.Select(at, at)
	h.tt.Resize(315, harnessHeight)
	h.tt.Advance(300 * time.Millisecond)
	h.tt.Frame()
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == len(symbols) })
	h.tt.Frame()
	h.tt.Frame()

	r, ok := h.tt.Find(current)
	if !ok || r.W <= 0 || r.X < 0 || r.X+r.W > 315 {
		t.Fatalf("current symbol is not reachable within the narrow editor: bounds=%+v found=%v", r, ok)
	}

	if out := os.Getenv("SEE_JUMPBAR_OVERFLOW_SCREENSHOT"); out != "" {
		for _, dark := range []bool{false, true} {
			h.tt.SetDark(dark)
			h.tt.Frame()
			name := out
			if dark {
				name = strings.TrimSuffix(out, ".png") + "-dark.png"
			}
			f, err := os.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if err = png.Encode(f, h.tt.Image()); err != nil {
				t.Fatal(err)
			}
			if err = f.Close(); err != nil {
				t.Fatal(err)
			}
		}
		h.tt.SetDark(false)
		h.tt.Frame()
	}

	openJumpBarOverflow(t, h, func(items []string) bool { return slices.Contains(items, parent) })
	if got := drawnMenuItems(h.tt); slices.Contains(got, "a.go") || slices.Contains(got, current) {
		t.Fatalf("overflow items = %q", got)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if err := h.tt.Click(current); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if !h.a.focus.jumpSymbols || len(h.a.jumpSymbolMatches(h.a.focus.jumpSymbolFilter)) != len(symbols) {
		t.Fatalf("current symbol did not open the full picker: open=%v matches=%d", h.a.focus.jumpSymbols, len(h.a.jumpSymbolMatches(h.a.focus.jumpSymbolFilter)))
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	openJumpBarOverflow(t, h, func(items []string) bool { return slices.Contains(items, parent) })
	if err := chooseJumpSubmenuItem(h.tt, parent, symbols[5].Name); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if len(drawnMenuItems(h.tt)) != 0 {
		t.Fatal("choosing a hidden symbol sibling did not dismiss the menu")
	}
	h.tt.Key(0, ui.KeyEscape)
	files := jumpShortcut(t, "Show Group Files")
	h.tt.Key(files.shortcutMods, files.shortcutKey)
	h.settleFrames(func() bool { return slices.Contains(drawnMenuItems(h.tt), "a.go") })
	if got := drawnMenuItems(h.tt); !slices.Contains(got, "a.go") {
		t.Fatalf("keyboard file menu = %q", got)
	}
	h.tt.Key(0, ui.KeyEscape)
	if len(drawnMenuItems(h.tt)) != 0 {
		t.Fatal("Escape left the file menu open")
	}
}

func TestJumpBarShowsWholeModerateCurrentSymbolWhenRoomRemains(t *testing.T) {
	const current = "OtherRow"
	source := "package a\nfunc f() {}\n"
	symbols := make([]lsp.DocumentSymbol, 0, 7)
	for depth := 0; depth < 6; depth++ {
		symbols = append(symbols, lsp.DocumentSymbol{
			Name:     strings.Repeat("Ancestor", 2) + string(rune('A'+depth)),
			Kind:     12,
			Depth:    depth,
			Position: lsp.Position{Line: 1},
			Range:    lsp.Range{Start: lsp.Position{Line: 1}, End: lsp.Position{Line: 2}},
		})
	}
	symbols = append(symbols, lsp.DocumentSymbol{
		Name:     current,
		Kind:     12,
		Depth:    6,
		Position: lsp.Position{Line: 1},
		Range:    lsp.Range{Start: lsp.Position{Line: 1}, End: lsp.Position{Line: 2}},
	})
	h := newHarness(t, writeTree(t, map[string]string{"deep/branch/a.go": source}))
	h.a.cfg.Trust(h.a.root)
	client := &fileSymbolClient{fakeClient: h.fc, symbols: func(context.Context, string) ([]lsp.DocumentSymbol, error) { return symbols, nil }}
	h.a.lsp = serverOf(h.a.root, client)
	defer h.a.lsp.StopWait(time.Second)
	h.open("deep/branch/a.go")
	st := h.a.activeEditor()
	at := st.Buffer.Offset(editor.Pos{Line: 1, Col: 5})
	st.Select(at, at)
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == len(symbols) })

	h.tt.Resize(1800, harnessHeight)
	h.tt.Advance(300 * time.Millisecond)
	h.tt.Frame()
	h.tt.Frame()
	if _, ok := h.tt.Find("Jump Bar overflow"); ok {
		t.Fatal("wide Jump Bar shows an overflow pill when every crumb fits")
	}
	fullBounds, ok := h.tt.Find(current)
	if !ok {
		t.Fatalf("missing current symbol %q", current)
	}
	h.tt.Resize(harnessWidth, harnessHeight)
	h.tt.Advance(300 * time.Millisecond)
	h.tt.Frame()
	h.tt.Frame()
	actualBounds, ok := h.tt.Find(current)
	if !ok {
		t.Fatalf("missing current symbol %q at normal width", current)
	}
	if actualBounds.W < fullBounds.W-0.5 || actualBounds.H != fullBounds.H ||
		actualBounds.X < 0 || actualBounds.X+actualBounds.W > harnessWidth {
		t.Fatalf("current symbol %q is truncated despite free space: full=%+v normal=%+v", current, fullBounds, actualBounds)
	}
}

func TestJumpBarShowsWholeModerateCurrentSymbolInSplitPane(t *testing.T) {
	h, current, _, fileName := newSplitJumpBarHarness(t)

	h.tt.Resize(2800, harnessHeight)
	h.tt.Advance(300 * time.Millisecond)
	h.tt.Frame()
	h.tt.Frame()
	fullBounds, ok := h.tt.Find(current)
	if !ok {
		t.Fatalf("missing current symbol %q at wide split width", current)
	}
	fullFileBounds, ok := jumpBarButtonBounds(h.tt, fileName, fullBounds)
	if !ok {
		t.Fatalf("missing long filename %q at wide split width", fileName)
	}

	h.tt.Resize(1280, harnessHeight)
	h.tt.Advance(300 * time.Millisecond)
	h.tt.Frame()
	h.tt.Frame()
	actualBounds, ok := h.tt.Find(current)
	if !ok {
		t.Fatalf("missing current symbol %q in 640px split pane", current)
	}
	actualFileBounds, ok := jumpBarButtonBounds(h.tt, fileName, actualBounds)
	if !ok {
		t.Fatalf("missing long filename %q in 640px split pane", fileName)
	}
	pillBounds, pillOK := h.tt.Find("Jump Bar overflow")
	if !pillOK {
		t.Fatal("missing Jump Bar overflow pill")
	}
	if pillBounds.W > 32 || pillBounds.H > 24 || pillBounds.X+pillBounds.W >= actualFileBounds.X {
		t.Fatalf("directory capsule is not before the visible file: pill=%+v file=%+v", pillBounds, actualFileBounds)
	}
	actualImage := h.tt.Image()
	bytesBounds, bytesOK := h.tt.Find(locales.MsgFileBytes())
	if !bytesOK {
		t.Fatal("missing file-bytes toggle in split pane")
	}
	t.Logf("current symbol at 640px pane: %+v; filename: %+v (wide: %+v); file-bytes toggle: %+v", actualBounds, actualFileBounds, fullFileBounds, bytesBounds)
	if actualFileBounds.W+1 >= fullFileBounds.W {
		t.Fatalf("long filename was not shortened: narrow=%+v wide=%+v", actualFileBounds, fullFileBounds)
	}
	if actualBounds.W < 56+23 || actualFileBounds.W < 56+23 {
		t.Fatalf("destinations lost their readable label budgets: file=%+v current=%+v", actualFileBounds, actualBounds)
	}
	if _, ok := jumpBarButtonBounds(h.tt, "settings", actualBounds); !ok {
		t.Fatal("nearest directory should stay visible")
	}

	if out := os.Getenv("SEE_JUMPBAR_SPLIT_SCREENSHOT"); out != "" {
		f, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, actualImage); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if out := os.Getenv("SEE_JUMPBAR_SPLIT_DARK_BAR_SCREENSHOT"); out != "" {
		h.tt.SetDark(true)
		h.tt.Frame()
		f, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		h.tt.SetDark(false)
		h.tt.Frame()
	}

	if err := h.tt.Click("Jump Bar overflow"); err != nil {
		t.Fatal(err)
	}
	if got := drawnMenuItems(h.tt); !slices.Contains(got, "packages") || slices.Contains(got, fileName) || slices.Contains(got, "settings") {
		t.Fatalf("split-pane overflow items = %q", got)
	}
	if out := os.Getenv("SEE_JUMPBAR_SPLIT_LIGHT_MENU_SCREENSHOT"); out != "" {
		f, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestJumpBarKeepsFileAndSymbolCrumbsAt510DIP(t *testing.T) {
	const current = "WorkspaceMachineAccordionRowWithAnIntentionallyLongName"
	h, _, _, fileName := newSplitJumpBarHarnessWithSize(t, 1020, current)
	h.tt.SetDark(false)
	h.tt.Frame()
	currentTextBounds, ok := h.tt.Find(current)
	if !ok {
		t.Fatalf("missing long current symbol %q", current)
	}
	currentBounds, ok := jumpBarButtonBounds(h.tt, current, currentTextBounds)
	if !ok {
		t.Fatalf("missing current-symbol button for %q", current)
	}
	fileBounds, visible := jumpBarButtonBounds(h.tt, fileName, currentTextBounds)
	if !visible || fileBounds.W < 56+23 {
		t.Fatalf("missing readable filename crumb in the 510-DIP Jump Bar: %+v", fileBounds)
	}
	pillBounds, ok := h.tt.Find("Jump Bar overflow")
	if !ok || pillBounds.W > 32 || pillBounds.H > 24 || pillBounds.X+pillBounds.W > fileBounds.X || pillBounds.X+pillBounds.W > currentBounds.X {
		t.Fatalf("directory capsule missing or out of order: pill=%+v file=%+v current=%+v", pillBounds, fileBounds, currentBounds)
	}
	saveJumpBarScreenshot(t, "SEE_JUMPBAR_510_LIGHT_SCREENSHOT", h.tt.Image())
	icon := fileIconSVG(fileIconTheme.fileIconOf(fileName), false).Image(13, 13, nil)
	if jumpBarPillHasFileIconPaint(h.tt.Image(), pillBounds, icon) {
		t.Fatal("colored file icon paints over the overflow pill")
	}
	h.tt.SetDark(true)
	h.tt.Frame()
	darkPillBounds, ok := h.tt.Find("Jump Bar overflow")
	if !ok {
		t.Fatal("missing overflow pill in Dark appearance")
	}
	darkIcon := fileIconSVG(fileIconTheme.fileIconOf(fileName), true).Image(13, 13, nil)
	if jumpBarPillHasFileIconPaint(h.tt.Image(), darkPillBounds, darkIcon) {
		t.Fatal("dark file icon paints over the overflow pill")
	}
	saveJumpBarScreenshot(t, "SEE_JUMPBAR_510_DARK_SCREENSHOT", h.tt.Image())
	h.tt.SetDark(false)
	h.tt.Frame()

	siblingsDir := filepath.Join(h.a.root, "packages", "components", "src", "components", "settings")
	h.a.loadDir(siblingsDir)
	h.settle(func() bool {
		d := h.a.dirs[siblingsDir]
		return d != nil && d.loaded
	})
	showSiblingFiles := func() {
		files := jumpShortcut(t, "Show Group Files")
		h.tt.Key(files.shortcutMods, files.shortcutKey)
		h.settleFrames(func() bool { return slices.Contains(drawnMenuItems(h.tt), "neighbor.go") })
		got := drawnMenuItems(h.tt)
		if len(got) != 2 || !slices.Contains(got, fileName) || !slices.Contains(got, "neighbor.go") {
			t.Fatalf("Show Group Files should open direct siblings, got %q", got)
		}
	}
	showSiblingFiles()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.focus.jumpFilesDirect {
		t.Fatal("dismissed direct sibling menu left its temporary mode enabled")
	}
	if err := h.tt.Click("Jump Bar overflow"); err != nil {
		t.Fatal(err)
	}
	if got := drawnMenuItems(h.tt); !slices.Contains(got, "packages") || slices.Contains(got, fileName) || slices.Contains(got, "neighbor.go") {
		t.Fatalf("mouse capsule did not return to full overflow after dismiss: %q", got)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()

	showSiblingFiles()
	if err := h.tt.Click("neighbor.go"); err != nil {
		t.Fatal(err)
	}
	neighbor := filepath.Join(h.a.root, "packages", "components", "src", "components", "settings", "neighbor.go")
	h.settle(func() bool {
		d := h.a.docs[neighbor]
		return h.a.activePath() == neighbor && d != nil && !d.loading
	})
	if h.a.focus.jumpFilesDirect {
		t.Fatal("selecting a sibling left the temporary direct-menu mode enabled")
	}
	st := h.a.activeEditor()
	at := st.Buffer.Offset(editor.Pos{Line: 1, Col: 5})
	st.Select(at, at)
	h.settleFrames(func() bool {
		return h.a.outline.shown.path == neighbor && !h.a.outline.loading && len(h.a.outline.symbols) > 0
	})
	if _, ok := h.tt.Find("Jump Bar overflow"); !ok {
		t.Fatal("missing overflow pill after selecting a sibling")
	}
	if err := h.tt.Click("Jump Bar overflow"); err != nil {
		t.Fatal(err)
	}
	if got := drawnMenuItems(h.tt); !slices.Contains(got, "packages") || slices.Contains(got, "neighbor.go") {
		t.Fatalf("mouse capsule did not return to full overflow after selection: %q", got)
	}
	if got, want := h.a.activePath(), neighbor; got != want {
		t.Fatalf("Show Group Files selected %q, want %q", got, want)
	}
}

func TestJumpBarOverflowOpensFromKeyboard(t *testing.T) {
	h, _, _, fileName := newSplitJumpBarHarness(t)
	const label = "Jump Bar overflow"
	if err := h.tt.Click(label); err != nil {
		t.Fatal(err)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if !h.tt.Focused(label) {
		t.Fatal("closing the overflow menu did not return focus to its pill")
	}
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if got := drawnMenuItems(h.tt); !slices.Contains(got, "packages") || slices.Contains(got, fileName) {
		t.Fatalf("keyboard-opened overflow items = %q", got)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if len(drawnMenuItems(h.tt)) != 0 {
		t.Fatal("Escape left the Jump Bar overflow menu open")
	}
}

func TestJumpBarCompressesUnicodeBeforeFoldingSecondaryRoot(t *testing.T) {
	const first = "日本語のとても長いディレクトリ名"
	const second = "別のとても長いディレクトリの名前"
	const filename = "非常に長いドキュメントのファイル名.go"
	path := filepath.Join(first, second, "System", "Library", filename)
	primary := writeTree(t, map[string]string{"primary.go": "package main"})
	secondary := writeTree(t, map[string]string{
		path:           "package main",
		"secondary.go": "package main",
	})
	h := newMultiRootHarness(t, primary)
	h.a.addWorkspaceFolder(secondary)
	h.a.openIn(h.a.focus, filepath.Join(secondary, path), goTo{})
	h.settle(func() bool { return h.a.activeEditor() != nil })
	h.a.sidebarOff.Set(true)
	resize := func(width int) {
		h.tt.Resize(float32(width), harnessHeight)
		h.tt.Advance(300 * time.Millisecond)
		h.tt.Frame()
		h.tt.Frame()
	}
	resize(1400)
	var wide ui.AccessInfo
	h.settleFrames(func() bool {
		var ok bool
		wide, ok = h.tt.AccessByRole(ui.RoleMenuButton, first)
		return ok && wide.Bounds.W > 0
	})
	resize(600)
	if _, ok := h.tt.Find("Jump Bar overflow"); ok {
		t.Fatal("directories folded before reaching minimum width")
	}
	narrow, ok := h.tt.AccessByRole(ui.RoleMenuButton, first)
	if !ok || narrow.Bounds.W < 22 || narrow.Bounds.W >= wide.Bounds.W {
		t.Fatalf("Unicode directory did not compress: wide=%+v narrow=%+v", wide.Bounds, narrow.Bounds)
	}
	for _, name := range []string{"System", "Library", filename} {
		if _, ok := h.tt.AccessByRole(ui.RoleMenuButton, name); !ok {
			t.Fatalf("missing segment %q after compression", name)
		}
	}
	h.tt.ClickAt(ui.Point{X: narrow.Bounds.X + narrow.Bounds.W/2, Y: narrow.Bounds.Y + narrow.Bounds.H/2})
	h.settle(func() bool {
		d := h.a.dirs[secondary]
		return d != nil && d.loaded
	})
	if got := drawnMenuItems(h.tt); !slices.Contains(got, "secondary.go") {
		t.Fatalf("compressed directory menu = %q, want secondary.go (roots: %q)", got, h.a.workspaceFolderPaths())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()

	resize(310)
	rootName := h.a.workspaceFolderLabel(secondary)
	root, rootOK := h.tt.AccessByRole(ui.RoleMenuButton, rootName)
	pill, pillOK := h.tt.AccessByRole(ui.RoleMenuButton, "Jump Bar overflow")
	file, fileOK := h.tt.AccessByRole(ui.RoleMenuButton, filename)
	if !rootOK || !pillOK || !fileOK || root.Bounds.X+root.Bounds.W >= pill.Bounds.X || pill.Bounds.X+pill.Bounds.W >= file.Bounds.X {
		t.Fatalf("root, overflow and file are out of order: root=%+v pill=%+v file=%+v", root.Bounds, pill.Bounds, file.Bounds)
	}
	if err := h.tt.Click("Jump Bar overflow"); err != nil {
		t.Fatal(err)
	}
	if got := drawnMenuItems(h.tt); !slices.Contains(got, first) || slices.Contains(got, filename) || slices.Contains(got, rootName) {
		t.Fatalf("overflow repeated a visible segment or omitted the hidden directory: %q", got)
	}
	if err := chooseJumpSubmenuItem(h.tt, first, "secondary.go"); err != nil {
		t.Fatal(err)
	}
	if got := h.a.activePath(); got != filepath.Join(secondary, "secondary.go") {
		t.Fatalf("opening a collapsed directory sibling used the wrong root: %q", got)
	}
}

func TestJumpBarOverflowUsesDarkAppTheme(t *testing.T) {
	h, _, _, fileName := newSplitJumpBarHarness(t)
	h.tt.SetDark(true)
	h.tt.Frame()
	if err := h.tt.Click("Jump Bar overflow"); err != nil {
		t.Fatal(err)
	}
	if got := drawnMenuItems(h.tt); !slices.Contains(got, "packages") || slices.Contains(got, fileName) {
		t.Fatalf("split-pane overflow items = %q", got)
	}
	itemBounds, ok := h.tt.Find("packages")
	if !ok {
		t.Fatal("Jump Bar overflow menu is not drawn in the app window")
	}
	img := h.tt.Image()
	px := img.RGBAAt(int(itemBounds.X+1), int(itemBounds.Y+1))
	if px.R > 128 || px.G > 128 || px.B > 128 {
		t.Fatalf("Jump Bar overflow panel is not dark in explicit Dark appearance: pixel=%v at %+v", px, itemBounds)
	}
	if out := os.Getenv("SEE_JUMPBAR_SPLIT_DARK_SCREENSHOT"); out != "" {
		f, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func openJumpBarOverflow(t *testing.T, h *harness, matches func([]string) bool) {
	t.Helper()
	for _, item := range h.tt.AccessAll() {
		if item.Name != "Jump Bar overflow" {
			continue
		}
		r := item.Bounds
		h.tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		if matches(drawnMenuItems(h.tt)) {
			return
		}
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Frame()
	}
	t.Fatal("no matching Jump Bar overflow capsule")
}

func chooseJumpSubmenuItem(tt *ui.Tester, submenu, name string) error {
	if err := tt.Click(submenu); err != nil {
		return err
	}
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyHome)
	for range drawnMenuItems(tt) {
		if tt.Focused(name) {
			tt.Key(0, ui.KeyEnter)
			return nil
		}
		tt.Key(0, ui.KeyDown)
	}
	return fmt.Errorf("could not choose %q in submenu %q", name, submenu)
}

func newSplitJumpBarHarness(t *testing.T) (*harness, string, string, string) {
	return newSplitJumpBarHarnessWithSize(t, 1280, "WorkspaceMachineAccordionRow")
}

func newSplitJumpBarHarnessWithSize(t *testing.T, windowWidth int, current string) (*harness, string, string, string) {
	t.Helper()
	const parent = "WorkspaceMachineAccordionRowControllerWithMetrics"
	const fileName = "workspace_machine_accordion_configuration_and_runtime.go"
	const filePath = "packages/components/src/components/settings/" + fileName
	const neighborPath = "packages/components/src/components/settings/neighbor.go"
	names := []string{
		"WorkspaceRepository",
		"WorkspaceMachine",
		"WorkspaceMachineAccordion",
		"WorkspaceMachineAccordionRowModel",
		"WorkspaceMachineAccordionRowConfiguration",
		parent,
		current,
	}
	symbols := make([]lsp.DocumentSymbol, 0, len(names))
	for depth, name := range names {
		symbols = append(symbols, lsp.DocumentSymbol{
			Name:     name,
			Kind:     12,
			Depth:    depth,
			Position: lsp.Position{Line: 1},
			Range:    lsp.Range{Start: lsp.Position{Line: 1}, End: lsp.Position{Line: 2}},
		})
	}
	root := writeTree(t, map[string]string{
		filePath:     "package settings\nfunc current() {}\n",
		neighborPath: "package settings\nfunc neighbor() {}\n",
	})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	client := &fileSymbolClient{fakeClient: h.fc, symbols: func(context.Context, string) ([]lsp.DocumentSymbol, error) {
		return symbols, nil
	}}
	h.a.lsp = serverOf(root, client)
	t.Cleanup(func() { h.a.lsp.StopWait(time.Second) })
	h.a.splitActive(sideRight)
	h.open(filePath)
	st := h.a.activeEditor()
	at := st.Buffer.Offset(editor.Pos{Line: 1, Col: 5})
	st.Select(at, at)
	h.a.sidebarOff.Set(true)
	h.tt.Resize(float32(windowWidth), harnessHeight)
	h.tt.Advance(300 * time.Millisecond)
	h.tt.Frame()
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == len(symbols) })
	h.tt.Frame()
	h.tt.Frame()
	return h, current, parent, fileName
}

func jumpBarPillHasFileIconPaint(img *image.RGBA, bounds ui.Rect, icon *image.RGBA) bool {
	x, y := int(bounds.X+0.5), int(bounds.Y+0.5)
	if x < 0 || y < 0 || x+int(bounds.W) > img.Bounds().Max.X || y+int(bounds.H) > img.Bounds().Max.Y {
		return true
	}
	iconColors := make(map[[3]uint8]struct{})
	for py := 0; py < icon.Bounds().Dy(); py++ {
		for px := 0; px < icon.Bounds().Dx(); px++ {
			pixel := icon.RGBAAt(px, py)
			if pixel.A == 255 && max(pixel.R, pixel.G, pixel.B)-min(pixel.R, pixel.G, pixel.B) > 30 {
				iconColors[[3]uint8{pixel.R, pixel.G, pixel.B}] = struct{}{}
			}
		}
	}
	if len(iconColors) == 0 {
		return true
	}
	for py := 0; py < int(bounds.H); py++ {
		for px := 0; px < int(bounds.W); px++ {
			pixel := img.RGBAAt(x+px, y+py)
			if _, ok := iconColors[[3]uint8{pixel.R, pixel.G, pixel.B}]; ok {
				return true
			}
		}
	}
	return false
}

func saveJumpBarScreenshot(t *testing.T, env string, img *image.RGBA) {
	t.Helper()
	out := os.Getenv(env)
	if out == "" {
		return
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func jumpBarButtonBounds(tt *ui.Tester, name string, row ui.Rect) (ui.Rect, bool) {
	for _, item := range tt.AccessAll() {
		bounds := item.Bounds
		if item.Name == name && bounds.Y <= row.Y+row.H && bounds.Y+bounds.H >= row.Y {
			return bounds, true
		}
	}
	return ui.Rect{}, false
}
