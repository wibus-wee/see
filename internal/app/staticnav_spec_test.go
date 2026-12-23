package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/lsp"
	"see/internal/nav"
	"see/internal/staticnav"
)

func TestStaticNavSpecUntrustedWorkspaceZeroExecFullReading(t *testing.T) {
	root := writeTree(t, map[string]string{
		"a.go": strings.Join([]string{
			"package demo",
			"func Worker() {}",
			"func Caller() { Helper() }",
		}, "\n") + "\n",
		"b.go":   "package demo\nfunc Helper() {}\n",
		"doc.md": "# Top Heading\n```sh\n# Ignored Fence\n```\n## Sub Heading\n",
	})
	h := newHarness(t, root)
	if h.a.workspaceTrusted() {
		t.Fatal("expected harness workspace to start untrusted")
	}

	// Open Markdown and verify stateful Outline excludes code fence `# Ignored Fence`
	h.open("doc.md")
	h.a.navigator.Set(navOutline)
	h.a.sidebarOff.Set(false)
	h.tt.Frame()
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == 2 })
	if len(h.a.outline.symbols) != 2 || h.a.outline.symbols[0].Name != "Top Heading" || h.a.outline.symbols[1].Name != "Sub Heading" {
		t.Fatalf("unexpected untrusted Markdown outline symbols: %+v", h.a.outline.symbols)
	}
	if h.a.lsp.Current() != nil {
		t.Fatal("LSP started in untrusted workspace")
	}

	// Switch to a.go -> Outline, @ file symbols, Next/Prev method, Go-to-Definition all work with zero LSP!
	d := h.open("a.go")
	h.tt.Frame()
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == 2 })
	if len(h.a.outline.symbols) != 2 {
		t.Fatalf("expected 2 Go outline symbols in untrusted repo, got %+v", h.a.outline.symbols)
	}

	h.a.openQuickPanel("@")
	h.tt.Frame()
	if !h.a.quick.fileLoaded || len(h.a.quick.symbols) != 2 {
		t.Fatalf("expected @ file symbols in untrusted repo, loaded=%v syms=%+v", h.a.quick.fileLoaded, h.a.quick.symbols)
	}
	h.a.quick.open.Set(false)

	st := h.a.activeEditor()
	st.GoTo(editor.Pos{Line: 0, Col: 0})
	h.a.goToMethod(1)
	if st.CursorPos().Line != 1 {
		t.Fatalf("expected goToMethod(1) to land on line 1, got %+v", st.CursorPos())
	}

	// Static Go-to-Definition on Helper() inside Caller() jumps to b.go!
	off := d.buf.Offset(editor.Pos{Line: 2, Col: 18})
	h.a.goToDefinition(h.a.focus, d, off)
	h.settle(func() bool { return h.a.activePath() == filepath.Join(root, "b.go") && !h.a.finding })
	if h.a.activePath() != filepath.Join(root, "b.go") || h.a.lsp.Current() != nil {
		t.Fatalf("expected static jump to b.go with nil LSP, active=%s lsp=%v", h.a.activePath(), h.a.lsp.Current())
	}
}

func TestStaticNavSpecLSPFallbackDirtyOverlayFlipAndStaleDiscard(t *testing.T) {
	root := writeTree(t, map[string]string{
		"def.go":  "package demo\nfunc TargetFn() {}\n",
		"call.go": "package demo\nfunc use() {}\n",
	})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	// Broken/empty LSP simulates failed semantic provider -> triggers automatic static fallback
	client := &fileSymbolClient{fakeClient: h.fc, symbols: func(context.Context, string) ([]lsp.DocumentSymbol, error) {
		return nil, errors.New("lsp crashed")
	}}
	h.a.lsp = serverOf(root, client)
	defer h.a.lsp.StopWait(time.Second)

	// Edit call.go WITHOUT saving (dirty buffer references newly written declaration or existing fn)
	dCall := h.open("call.go")
	dCall.buf.Set("package demo\nfunc use() {\n\tNewUnsavedDef()\n}\n")
	dDef := h.open("def.go")
	dDef.buf.Set("package demo\nfunc TargetFn() {}\nfunc NewUnsavedDef() {}\n")

	// Activate call.go and jump to NewUnsavedDef() in dirty def.go even while LSP fails
	h.a.userOpen(filepath.Join(root, "call.go"))
	h.tt.Frame()
	off := dCall.buf.Offset(editor.Pos{Line: 2, Col: 4})
	h.a.goToDefinition(h.a.focus, dCall, off)
	h.settle(func() bool { return h.a.activePath() == filepath.Join(root, "def.go") && !h.a.finding })
	if h.a.activePath() != filepath.Join(root, "def.go") {
		t.Fatalf("expected fallback jump across unsaved dirty buffers to def.go, got %s", h.a.activePath())
	}

	// Definition-to-usages flip on declaration `NewUnsavedDef` in def.go -> shows usages choices (call.go & def.go)
	declOff := dDef.buf.Offset(editor.Pos{Line: 2, Col: 7})
	h.a.goToDefinition(h.a.focus, dDef, declOff)
	h.settle(func() bool { return h.a.choices != nil && !h.a.finding })
	if h.a.choices == nil || h.a.choices.title != "references" || len(h.a.choices.locs) != 2 {
		t.Fatalf("expected definition-to-usages flip to show 2 references, got %+v", h.a.choices)
	}

	// Cancelling / Escape clears choices cleanly
	h.a.escape()
	if h.a.choices != nil {
		t.Fatal("expected Escape to dismiss navigation choices")
	}

	// Outline falls back to static symbols when LSP returns error
	h.a.navigator.Set(navOutline)
	h.a.sidebarOff.Set(false)
	h.tt.Frame()
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == 2 })
	if len(h.a.outline.symbols) != 2 {
		t.Fatalf("expected outline static fallback after LSP error, got %+v", h.a.outline.symbols)
	}

	// Diff view static navigation support (`REQ-NAV-080`)
	h.a.focus.diffs = map[string]*gitDiffTab{
		diffTabPrefix + "static": {
			root:  root,
			name:  "call.go",
			state: &editor.DiffState{Old: editor.NewBuffer("package demo\nfunc use() {}\n"), New: dCall.buf},
		},
	}
	h.a.focus.addTab(diffTabPrefix+"static", 0)
	h.a.activateIn(h.a.focus, diffTabPrefix+"static")
	h.a.focus.diffs[diffTabPrefix+"static"].state.New = dCall.buf
	if _, _, path, _, _, ok := h.a.activeNavContext(); !ok || path != filepath.Join(root, "call.go") {
		t.Fatalf("expected activeNavContext on diff tab to resolve call.go, ok=%v path=%q", ok, path)
	}

	// Bounded runtime grammar loading from .see/grammars/*.json (`REQ-NAV-090`)
	gramPath := filepath.Join(root, ".see", "grammars", "custom.json")
	if err := os.MkdirAll(filepath.Dir(gramPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gramPath, []byte(`{"name":"CustomScript","extensions":[".cscr"],"rules":[{"name":"kw","match":"\\bproc\\b","token":"keyword"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	done := h.a.ensureGrammarRegistry().LoadAsync(context.Background(), []string{gramPath})
	if err := <-done; err != nil {
		t.Fatalf("custom grammar load failed: %v", err)
	}
	lang := h.a.grammarLanguageFor("hello.cscr")
	if lang == nil || lang.Name != "CustomScript" {
		t.Fatalf("expected CustomScript dynamic language, got %+v", lang)
	}

	_ = ui.KeyEscape
}

func TestStaticNavStaleCallbacksPreserveNewerTimerAndCancelClearsReferencesLoading(t *testing.T) {
	root := writeTree(t, map[string]string{
		"a.go": "package demo\nfunc Caller() { Helper() }\n",
		"b.go": "package demo\nfunc Helper() {}\n",
	})
	h := newHarness(t, root)
	d := h.open("a.go")
	st := h.a.activeEditor()
	pos := editor.Pos{Line: 1, Col: 18}
	st.GoTo(pos)
	from := nav.Entry{Path: d.path, Line: pos.Line, ByteColumn: pos.Col}

	// 1. Stale startStaticNavigation callback must not stop or clear a newer request's navTimer.
	h.a.startStaticNavigation(h.a.focus, from, d.path, d.buf.Snapshot(), pos, staticnav.QueryDefinition, "definition", 0, 0, nil)
	h.a.cancelNav()
	newerTimer := time.NewTimer(time.Hour)
	defer newerTimer.Stop()
	h.a.navTimer = newerTimer

	// Wait for the canceled goroutine to post its completion and drain all posted callbacks.
	deadline := time.Now().Add(2 * time.Second)
	for len(h.q) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	for len(h.q) > 0 {
		(<-h.q)()
	}
	if h.a.navTimer != newerTimer {
		t.Fatal("stale startStaticNavigation callback cleared newer navTimer")
	}
	if !newerTimer.Stop() {
		t.Fatal("stale startStaticNavigation callback stopped newer navTimer")
	}

	// 2. Canceling an in-flight staticFallbackPinnedReferences resets a.references.loading,
	// refreshes the References view, and its stale callback does not touch a newer navTimer.
	h.a.showPanelView(panelReferences)
	h.tt.Frame()
	h.a.staticFallbackPinnedReferences(h.a.focus, from, d.path, d.buf.Snapshot(), pos, d.buf.Version())
	if !h.a.references.loading {
		t.Fatal("expected staticFallbackPinnedReferences to set a.references.loading = true")
	}
	revBeforeCancel := h.a.references.revision.Peek()

	h.a.cancelNav()
	if h.a.references.loading {
		t.Fatal("cancelNav did not reset a.references.loading to false")
	}
	if h.a.references.revision.Peek() <= revBeforeCancel {
		t.Fatal("cancelNav did not refresh the References view")
	}

	newerRefTimer := time.NewTimer(time.Hour)
	defer newerRefTimer.Stop()
	h.a.navTimer = newerRefTimer

	deadline = time.Now().Add(2 * time.Second)
	for len(h.q) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	for len(h.q) > 0 {
		(<-h.q)()
	}
	if h.a.navTimer != newerRefTimer {
		t.Fatal("stale staticFallbackPinnedReferences callback cleared newer navTimer")
	}
	if !newerRefTimer.Stop() {
		t.Fatal("stale staticFallbackPinnedReferences callback stopped newer navTimer")
	}
}
