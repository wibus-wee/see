package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/internal/largedoc"
	"see/internal/search"
	"see/locales"
)

func TestModalKeyAdapterSidebarFileTree(t *testing.T) {
	root := writeTree(t, map[string]string{
		"a.txt": "alpha\n",
		"b.txt": "beta\n",
		"c.txt": "gamma\n",
		"d.txt": "delta\n",
	})
	h := newHarness(t, root)
	h.a.cfg.ModalEnabled = true
	h.a.syncModalConfig()

	aDoc := h.open("a.txt")
	h.tt.Frame()

	// Focus the sidebar file tree and ensure rows are populated.
	if err := h.tt.Focus(locales.Files()); err != nil {
		t.Fatalf("focus file tree: %v", err)
	}
	h.tt.Frame()
	if len(h.a.filter.rows) < 4 {
		t.Fatalf("expected at least 4 file tree rows, got %v", h.a.filter.rows)
	}
	h.a.filter.selected.Set(h.a.filter.rows[0])
	h.tt.Frame()

	// j moves down one row.
	h.tt.Key(0, ui.KeyJ)
	h.tt.Frame()
	if got, want := h.a.filter.selected.Peek(), h.a.filter.rows[1]; got != want {
		t.Fatalf("j selected %q, want %q", got, want)
	}

	// G jumps to last row.
	h.tt.Key(ui.Shift, ui.KeyG)
	h.tt.Frame()
	last := h.a.filter.rows[len(h.a.filter.rows)-1]
	if got := h.a.filter.selected.Peek(); got != last {
		t.Fatalf("G selected %q, want %q", got, last)
	}

	// k moves up one row.
	h.tt.Key(0, ui.KeyK)
	h.tt.Frame()
	prev := h.a.filter.rows[len(h.a.filter.rows)-2]
	if got := h.a.filter.selected.Peek(); got != prev {
		t.Fatalf("k selected %q, want %q", got, prev)
	}

	// gg jumps to first row.
	h.tt.Key(0, ui.KeyG)
	h.tt.Key(0, ui.KeyG)
	h.tt.Frame()
	if got, want := h.a.filter.selected.Peek(), h.a.filter.rows[0]; got != want {
		t.Fatalf("gg selected %q, want %q", got, want)
	}

	// j + Enter opens b.txt.
	h.tt.Key(0, ui.KeyJ)
	h.tt.Key(0, ui.KeyEnter)
	wantB := filepath.Join(root, "b.txt")
	h.settleFrames(func() bool { return h.a.activePath() == wantB && h.a.activeEditor() != nil })
	if got := h.a.activePath(); got != wantB {
		t.Fatalf("Enter in file tree opened %q, want %q", got, wantB)
	}

	// Refocus file tree and press Esc to return focus to active editor.
	if err := h.tt.Focus(locales.Files()); err != nil {
		t.Fatalf("refocus file tree: %v", err)
	}
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if st := h.a.activeEditor(); st == nil || !st.Focused() {
		t.Fatalf("Esc in file tree did not restore active editor focus (active=%q aDoc=%q)", h.a.activePath(), aDoc.path)
	}

	// Disabling modal mode must not let j move the selection.
	h.a.cfg.ModalEnabled = false
	h.a.syncModalConfig()
	if err := h.tt.Focus(locales.Files()); err != nil {
		t.Fatalf("focus file tree non-modal: %v", err)
	}
	h.a.filter.selected.Set(h.a.filter.rows[0])
	h.tt.Frame()
	h.tt.Key(0, ui.KeyJ)
	h.tt.Frame()
	if got, want := h.a.filter.selected.Peek(), h.a.filter.rows[0]; got != want {
		t.Fatalf("non-modal j moved file tree selection to %q, want %q", got, want)
	}
}

func TestModalKeyAdapterWorkspaceSearchResultsTree(t *testing.T) {
	root := writeTree(t, map[string]string{
		"alpha.txt": "needle one\nline two\n",
		"beta.txt":  "line one\nneedle two\n",
	})
	h := newHarness(t, root)
	h.a.cfg.ModalEnabled = true
	h.a.syncModalConfig()

	h.open("alpha.txt")
	alphaPath := filepath.Join(root, "alpha.txt")
	betaPath := filepath.Join(root, "beta.txt")

	f := &h.a.find
	f.results = []search.File{
		{
			Path: alphaPath,
			Matches: []search.Match{
				{Line: 0, Col: 0, End: 6, Preview: "needle one"},
			},
		},
		{
			Path: betaPath,
			Matches: []search.Match{
				{Line: 1, Col: 0, End: 6, Preview: "needle two"},
			},
		},
	}
	f.expanded.Add(findKey{path: alphaPath, match: -1})
	f.expanded.Add(findKey{path: betaPath, match: -1})
	f.refreshView()
	h.a.navigator.Set(navFind)
	h.tt.Frame()

	rows := selectedTreeRows(h.a.findRoots(), h.a.findChildren, f.expanded)
	if len(rows) != 4 {
		t.Fatalf("expected 4 find tree rows (2 files + 2 matches), got %d: %+v", len(rows), rows)
	}
	f.selected.Set(rows[0])
	if err := h.tt.Focus(locales.MsgFindResults()); err != nil {
		t.Fatalf("focus find results tree: %v", err)
	}
	h.tt.Frame()

	// j moves to row 1 (alpha match).
	h.tt.Key(0, ui.KeyJ)
	h.tt.Frame()
	if got := f.selected.Peek(); got != rows[1] {
		t.Fatalf("j selected %+v, want %+v", got, rows[1])
	}

	// G moves to last row (beta match).
	h.tt.Key(ui.Shift, ui.KeyG)
	h.tt.Frame()
	if got := f.selected.Peek(); got != rows[3] {
		t.Fatalf("G selected %+v, want %+v", got, rows[3])
	}

	// k moves to row 2 (beta file header).
	h.tt.Key(0, ui.KeyK)
	h.tt.Frame()
	if got := f.selected.Peek(); got != rows[2] {
		t.Fatalf("k selected %+v, want %+v", got, rows[2])
	}

	// gg moves back to row 0.
	h.tt.Key(0, ui.KeyG)
	h.tt.Key(0, ui.KeyG)
	h.tt.Frame()
	if got := f.selected.Peek(); got != rows[0] {
		t.Fatalf("gg selected %+v, want %+v", got, rows[0])
	}

	// G + Enter activates beta match and opens beta.txt at line 1.
	h.tt.Key(ui.Shift, ui.KeyG)
	h.tt.Key(0, ui.KeyEnter)
	h.settleFrames(func() bool { return h.a.activePath() == betaPath && h.a.activeEditor() != nil })
	if got := h.a.activePath(); got != betaPath {
		t.Fatalf("Enter in find results opened %q, want %q", got, betaPath)
	}
	if st := h.a.activeEditor(); st == nil || st.CursorPos().Line != 1 {
		t.Fatalf("Enter in find results cursor line = %v, want 1", st)
	}

	// Refocus find results tree and press Esc -> returns focus to active editor.
	if err := h.tt.Focus(locales.MsgFindResults()); err != nil {
		t.Fatalf("refocus find results tree: %v", err)
	}
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if st := h.a.activeEditor(); st == nil || !st.Focused() {
		t.Fatalf("Esc in find results tree did not restore editor focus")
	}
}

func TestModalKeyAdapterQuickOpenAndCommandPalette(t *testing.T) {
	root := writeTree(t, map[string]string{
		"alpha.txt": "alpha\n",
		"beta.txt":  "beta\n",
		"gamma.txt": "gamma\n",
		"jkg.txt":   "jkg\n",
	})
	h := newHarness(t, root)
	h.a.cfg.ModalEnabled = true
	h.a.syncModalConfig()

	h.open("alpha.txt")
	h.a.quick.files = []string{"alpha.txt", "beta.txt", "gamma.txt", "jkg.txt"}
	h.tt.Frame()

	// Open Quick Open via Cmd+P.
	h.tt.Key(ui.Cmd, ui.KeyP)
	h.tt.Frame()
	if !h.a.quick.open.Peek() {
		t.Fatal("Cmd+P did not open Quick Open")
	}

	// Typing j, k, g in filter input mode must NOT be intercepted.
	h.tt.Type("jkg")
	h.tt.Frame()
	if got := h.a.quick.input.Peek(); got != "jkg" {
		t.Fatalf("Quick Open input = %q, want %q (filter typing must not be blocked)", got, "jkg")
	}

	// Filter to match all 4 .txt files.
	h.a.quick.input.Set("txt")
	h.tt.Frame()
	if len(h.a.quick.results) < 4 {
		t.Fatalf("expected 4 Quick Open results, got %d", len(h.a.quick.results))
	}

	// First Esc switches to modal list navigation mode instead of closing.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if !h.a.quick.open.Peek() || !h.a.quick.modalListMode {
		t.Fatalf("first Esc in modal Quick Open: open=%v modalListMode=%v, want true/true", h.a.quick.open.Peek(), h.a.quick.modalListMode)
	}

	// j, G, k, gg drive selection in modal list navigation mode.
	h.tt.Key(0, ui.KeyJ)
	h.tt.Frame()
	if h.a.quick.sel != 1 {
		t.Fatalf("Quick Open j -> sel=%d, want 1", h.a.quick.sel)
	}
	h.tt.Key(ui.Shift, ui.KeyG)
	h.tt.Frame()
	if want := len(h.a.quick.results) - 1; h.a.quick.sel != want {
		t.Fatalf("Quick Open G -> sel=%d, want %d", h.a.quick.sel, want)
	}
	h.tt.Key(0, ui.KeyK)
	h.tt.Frame()
	if want := len(h.a.quick.results) - 2; h.a.quick.sel != want {
		t.Fatalf("Quick Open k -> sel=%d, want %d", h.a.quick.sel, want)
	}
	h.tt.Key(0, ui.KeyG)
	h.tt.Key(0, ui.KeyG)
	h.tt.Frame()
	if h.a.quick.sel != 0 {
		t.Fatalf("Quick Open gg -> sel=%d, want 0", h.a.quick.sel)
	}

	// Second Esc closes Quick Open and restores editor focus.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.quick.open.Peek() {
		t.Fatal("second Esc in modal Quick Open did not close overlay")
	}
	if st := h.a.activeEditor(); st == nil || !st.Focused() {
		t.Fatal("closing Quick Open did not restore active editor focus")
	}

	// Open Quick Open again, filter to multiple files, switch to modal list mode, move with j, and Enter to activate.
	h.tt.Key(ui.Cmd, ui.KeyP)
	h.tt.Frame()
	h.a.quick.input.Set("txt")
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Key(0, ui.KeyJ)
	h.tt.Frame()
	chosenRel := h.a.quick.results[h.a.quick.sel].Path
	h.tt.Key(0, ui.KeyEnter)
	h.settleFrames(func() bool { return h.a.activePath() == filepath.Join(root, chosenRel) })
	if h.a.quick.open.Peek() {
		t.Fatal("Enter in modal Quick Open did not close overlay")
	}
	if got, want := h.a.activePath(), filepath.Join(root, chosenRel); got != want {
		t.Fatalf("Enter in modal Quick Open opened %q, want %q", got, want)
	}

	// Command Palette (>): Esc switches to modal list navigation, j/G/gg work, second Esc closes.
	h.a.openQuickPanel(">")
	h.tt.Frame()
	if len(h.a.quick.results) < 2 {
		t.Fatalf("expected Command Palette results, got %d", len(h.a.quick.results))
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if !h.a.quick.open.Peek() || !h.a.quick.modalListMode {
		t.Fatalf("first Esc in Command Palette: open=%v modalListMode=%v, want true/true", h.a.quick.open.Peek(), h.a.quick.modalListMode)
	}
	h.tt.Key(0, ui.KeyJ)
	h.tt.Frame()
	if h.a.quick.sel != 1 {
		t.Fatalf("Command Palette j -> sel=%d, want 1", h.a.quick.sel)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.quick.open.Peek() {
		t.Fatal("second Esc in Command Palette did not close overlay")
	}

	// Non-modal mode keeps single-press Esc dismissal.
	h.a.cfg.ModalEnabled = false
	h.a.syncModalConfig()
	h.tt.Key(ui.Cmd, ui.KeyP)
	h.tt.Frame()
	if !h.a.quick.open.Peek() {
		t.Fatal("Cmd+P did not open Quick Open in non-modal mode")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.quick.open.Peek() {
		t.Fatal("single Esc did not close Quick Open in non-modal mode")
	}
}

func TestQuickOpenFocusRestorationFromTerminalAndEditor(t *testing.T) {
	root := writeTree(t, map[string]string{
		"a.txt": "hello\n",
		"b.txt": "world\n",
	})
	h := newHarness(t, root)
	h.open("a.txt")
	h.a.quick.files = []string{"a.txt", "b.txt"}

	// Set up a split terminal panel with two panes, focused on p2.
	p1 := &termPane{id: 1, title: "zsh"}
	p2 := &termPane{id: 2, title: "node"}
	tab := &termTab{
		id:   1,
		name: "main",
		root: &termNode{
			id:     1,
			first:  &termNode{id: 1, pane: p1},
			second: &termNode{id: 2, pane: p2},
			ratio:  50,
		},
		active: p2,
	}
	focusSig := ui.NewSignal[*termPane](p2)
	h.setTerminalPanel(termPanel{
		open:     true,
		view:     panelTerminal,
		tabs:     []*termTab{tab},
		active:   tab,
		focus:    p2,
		focusSig: focusSig,
	})
	h.a.term.requestFocus(p2)
	h.tt.Frame()

	if !h.a.terminalFocused() || h.a.term.focusedPane() != p2 {
		t.Fatalf("precondition failed: terminalFocused=%v focusedPane=%p want %p", h.a.terminalFocused(), h.a.term.focusedPane(), p2)
	}

	// Cmd+P from focused terminal, then Esc -> restores terminalFocused() on p2.
	h.tt.Key(ui.Cmd, ui.KeyP)
	h.tt.Frame()
	if !h.a.quick.open.Peek() {
		t.Fatal("Cmd+P from terminal did not open Quick Open")
	}
	if h.a.terminalFocused() {
		t.Fatal("terminal should not be focused while Quick Open is open")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.quick.open.Peek() {
		t.Fatal("Esc did not close Quick Open")
	}
	if !h.a.terminalFocused() || h.a.term.focusedPane() != p2 {
		t.Fatalf("Esc did not restore terminal focus to p2: terminalFocused=%v focusedPane=%p want %p", h.a.terminalFocused(), h.a.term.focusedPane(), p2)
	}

	// Cmd+P from focused terminal, then backdrop click -> restores terminalFocused() on p2.
	h.tt.Key(ui.Cmd, ui.KeyP)
	h.tt.Frame()
	if !h.a.quick.open.Peek() {
		t.Fatal("second Cmd+P from terminal did not open Quick Open")
	}
	h.tt.ClickAt(ui.Point{X: 8, Y: 8})
	h.tt.Frame()
	if h.a.quick.open.Peek() {
		t.Fatal("backdrop click did not close Quick Open")
	}
	if !h.a.terminalFocused() || h.a.term.focusedPane() != p2 {
		t.Fatalf("backdrop click did not restore terminal focus to p2: terminalFocused=%v focusedPane=%p want %p", h.a.terminalFocused(), h.a.term.focusedPane(), p2)
	}

	// Stale/exited terminal pane must not be restored; fall back to active editor.
	h.tt.Key(ui.Cmd, ui.KeyP)
	h.tt.Frame()
	p2.exited = true
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.term.focusedPane() == p2 {
		t.Fatal("exited terminal pane must not be restored")
	}
	if st := h.a.activeEditor(); st == nil || !st.Focused() {
		t.Fatal("expected fallback to active editor when recorded terminal pane exited")
	}

	// Cmd+P from focused editor -> Esc and backdrop click restore editor focus.
	st := h.a.activeEditor()
	if st == nil || !st.Focused() {
		t.Fatal("editor should be focused before Cmd+P")
	}
	h.tt.Key(ui.Cmd, ui.KeyP)
	h.tt.Frame()
	if h.a.quick.returnFocus.kind != overlayFocusEditor || h.a.quick.returnFocus.editor != st {
		t.Fatalf("Cmd+P did not capture editor returnFocus: got %+v, want editor %p", h.a.quick.returnFocus, st)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if !st.Focused() {
		t.Fatal("Esc from Quick Open did not restore editor keyboard focus")
	}

	h.tt.Key(ui.Cmd, ui.KeyP)
	h.tt.Frame()
	h.tt.ClickAt(ui.Point{X: 8, Y: 8})
	h.tt.Frame()
	if !st.Focused() {
		t.Fatal("backdrop click did not restore editor keyboard focus")
	}
}

func TestInFileFindFocusAndEscapePlainAndLargeDoc(t *testing.T) {
	t.Run("plain_document", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"plain.txt": "alpha line\nneedle match one\nneedle match two\n",
		})
		h := newHarness(t, root)
		d := h.open("plain.txt")
		d.plain = true
		h.a.focus.touch()
		h.tt.Frame()

		st := h.a.activeEditor()
		if st == nil {
			t.Fatal("expected active editor for plain document")
		}

		// Cmd+F opens inFileFindBar and focuses its text input.
		h.tt.Key(ui.Cmd, ui.KeyF)
		h.tt.Frame()
		ctrl := h.a.focus.inFileFinds[d.path]
		if ctrl == nil || !ctrl.open {
			t.Fatal("Cmd+F did not open inFileFindBar for plain document")
		}
		if !h.tt.Focused(locales.MsgLargeDocFindPlaceholder()) {
			t.Fatal("Cmd+F did not focus inFileFindBar text input on plain document")
		}

		// Start a search and dismiss via input Escape shortcut.
		h.a.startInFileFind(h.a.focus, d, "needle", search.Options{Query: "needle"})
		finder := ctrl.finder
		if finder == nil {
			t.Fatal("expected active InFileFinder")
		}
		h.tt.Frame()

		h.tt.Key(0, ui.KeyEscape)
		h.tt.Frame()
		if ctrl.open {
			t.Fatal("Esc in input did not close inFileFindBar on plain document")
		}
		if ctrl.finder != nil || !finder.Done() {
			t.Fatal("Esc in input did not cancel active InFileFinder")
		}
		if !st.Focused() {
			t.Fatal("Esc in input did not restore editor focus on plain document")
		}

		// Re-open with Cmd+F, start a search, and dismiss via App.escape().
		h.tt.Key(ui.Cmd, ui.KeyF)
		h.tt.Frame()
		h.a.startInFileFind(h.a.focus, d, "needle", search.Options{Query: "needle"})
		finder2 := ctrl.finder
		if finder2 == nil {
			t.Fatal("expected second active InFileFinder")
		}
		h.a.escape()
		h.tt.Frame()
		if ctrl.open {
			t.Fatal("App.escape() did not close inFileFindBar on plain document")
		}
		if ctrl.finder != nil || !finder2.Done() {
			t.Fatal("App.escape() did not cancel active InFileFinder")
		}
		if !st.Focused() {
			t.Fatal("App.escape() did not restore editor focus on plain document")
		}
	})

	t.Run("large_document", func(t *testing.T) {
		root := t.TempDir()
		largePath := filepath.Join(root, "big.log")
		if err := os.WriteFile(largePath, []byte("first line\nneedle match here\nthird line\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		ld, err := largedoc.Open(largePath, largedoc.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ld.Close() })

		h := newHarness(t, root)
		d := h.open("big.log")
		d.largeDoc = ld
		d.buf = nil
		delete(h.a.focus.eds, d.path)
		h.a.focus.touch()
		h.tt.Frame()

		// Focus the largeDoc viewport first so the input is definitely unfocused.
		ldCtrl := h.a.largeDocControlFor(h.a.focus, d)
		if ldCtrl.list == nil {
			t.Fatal("expected largeDocView list to be mounted")
		}
		ldCtrl.list.Focus()
		h.tt.Frame()
		if h.tt.Focused(locales.MsgLargeDocFindPlaceholder()) {
			t.Fatal("find input should not be focused before Cmd+F")
		}

		// Cmd+F must focus the search input even though alwaysVisible is true.
		h.tt.Key(ui.Cmd, ui.KeyF)
		h.tt.Frame()
		if !h.tt.Focused(locales.MsgLargeDocFindPlaceholder()) {
			t.Fatal("Cmd+F did not focus inFileFindBar text input on largeDoc")
		}

		// Start a search and press Esc: cancel finder, move focus out of input, keep bar visible.
		ctrl := h.a.startInFileFind(h.a.focus, d, "needle", search.Options{Query: "needle"})
		finder := ctrl.finder
		if finder == nil {
			t.Fatal("expected active InFileFinder on largeDoc")
		}
		h.tt.Frame()

		h.tt.Key(0, ui.KeyEscape)
		h.tt.Frame()
		if ctrl.finder != nil || !finder.Done() {
			t.Fatal("Esc did not cancel active InFileFinder on largeDoc")
		}
		if h.tt.Focused(locales.MsgLargeDocFindPlaceholder()) {
			t.Fatal("Esc did not move focus out of inFileFindBar input on largeDoc")
		}
		if !ldCtrl.list.FocusWithin() {
			t.Fatal("Esc did not return focus to largeDoc viewport")
		}
		if _, ok := h.tt.Find(locales.MsgLargeDocFindPlaceholder()); !ok {
			t.Fatal("Esc must keep alwaysVisible inFileFindBar mounted on largeDoc")
		}
	})
}
