package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"see/internal/config"
	"see/internal/langserver"
	"see/internal/languages"
	"see/internal/lsp"
	"see/internal/theme"
	"see/internal/uri"
	"see/locales"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// referencesFixture is a workspace whose a.go uses source, defined in
// b.go and used in c.go, so Find References of it finds several files.
func referencesFixture() map[string]string {
	return map[string]string{
		"a.go": "package a\n\nvar _ = source\n",
		"b.go": "package a\n\nvar source int\n",
		"c.go": "package a\n\nvar other = source + 1\n",
	}
}

// findReferencesOf asks the fake server for references of the symbol at
// the caret of a.go and waits for the popover's list, as Shift+F12 leaves it.
func findReferencesOf(t *testing.T, h *harness, d *doc) {
	t.Helper()
	h.fc.references = func(ctx context.Context, docURI string, pos lsp.Position) ([]lsp.Location, error) {
		root := h.a.root
		rng := func(line, c0, c1 int) lsp.Range {
			return lsp.Range{Start: lsp.Position{Line: line, Character: c0}, End: lsp.Position{Line: line, Character: c1}}
		}
		return []lsp.Location{
			{URI: uri.FromPath(filepath.Join(root, "a.go")), Range: rng(2, 8, 14)},
			{URI: uri.FromPath(filepath.Join(root, "b.go")), Range: rng(2, 4, 10)},
			{URI: uri.FromPath(filepath.Join(root, "c.go")), Range: rng(2, 12, 18)},
		}, nil
	}
	h.a.cfg.Trust(h.a.root)
	h.a.focus = h.a.groups()[0]
	h.a.activeEditor().GoTo(editor.Pos{Line: 2, Col: strings.Index("var _ = source", "source") + 2})
	h.tt.Frame()
	h.a.findUsages(false)
	h.settle(func() bool { return h.a.choices != nil && h.a.choices.previewEditor != nil })
	if len(h.a.choices.locs) != 3 {
		t.Fatalf("references: %d", len(h.a.choices.locs))
	}
}

// Pinning the popover's list moves it into the bottom panel: the peek
// closes, the panel opens on the references view, and the list survives.
func TestPinReferencesMovesListToPanel(t *testing.T) {
	root := writeTree(t, referencesFixture())
	h := newHarness(t, root)
	defer h.a.lsp.StopWait(5e9)
	d := h.open("a.go")
	findReferencesOf(t, h, d)

	h.a.pinReferences(h.a.choices)
	h.tt.Frame()

	if h.a.choices != nil {
		t.Fatal("the peek's list was not closed")
	}
	if !h.a.term.open || h.a.term.view != panelReferences {
		t.Fatalf("panel: open=%v view=%v", h.a.term.open, h.a.term.view)
	}
	run := h.a.references.activeRun()
	if run == nil || len(run.choices.locs) != 3 {
		t.Fatalf("pinned run: %+v", run)
	}
	if run.symbol != "source" {
		t.Fatalf("run symbol: %q", run.symbol)
	}
}

// The filter narrows the rows to the paths, names or line text matching
// it, and the count beside the field says how many pass.
func TestReferencesFilterNarrowsList(t *testing.T) {
	root := writeTree(t, referencesFixture())
	h := newHarness(t, root)
	defer h.a.lsp.StopWait(5e9)
	d := h.open("a.go")
	findReferencesOf(t, h, d)

	h.a.pinReferences(h.a.choices)
	h.a.references.filter = "b.go"
	n, files := referenceCount(h.a.references.activeRun().choices, h.a.references.filter)
	if n != 1 || files != 1 {
		t.Fatalf("filtered: %d in %d", n, files)
	}
	h.a.references.filter = "other"
	n, _ = referenceCount(h.a.references.activeRun().choices, h.a.references.filter)
	if n != 1 {
		t.Fatalf("line text filter: %d", n)
	}
	h.a.references.filter = "zzz"
	n, _ = referenceCount(h.a.references.activeRun().choices, h.a.references.filter)
	if n != 0 {
		t.Fatalf("unmatched filter: %d", n)
	}
}

// Space marks the row under the cursor read and previews the next, so
// the list is walked without the mouse and without leaving the panel.
func TestReferencesSpaceWalksRows(t *testing.T) {
	root := writeTree(t, referencesFixture())
	h := newHarness(t, root)
	defer h.a.lsp.StopWait(5e9)
	d := h.open("a.go")
	findReferencesOf(t, h, d)

	h.a.pinReferences(h.a.choices)
	rl := &h.a.references
	rl.cursor = 0

	h.a.referenceAdvance()
	if !rl.read[0] || rl.cursor != 1 {
		t.Fatalf("after space: cursor=%d read=%v", rl.cursor, rl.read)
	}
	h.a.referenceAdvance()
	h.a.referenceAdvance()
	if rl.cursor != 0 || !rl.read[0] || !rl.read[1] || !rl.read[2] {
		t.Fatalf("wrapped walk: cursor=%d read=%v", rl.cursor, rl.read)
	}
}

// A list asked before the document changed is stale: the panel drops it
// on the next frame rather than show positions that no longer hold.
func TestReferencesStaleListDropped(t *testing.T) {
	root := writeTree(t, referencesFixture())
	h := newHarness(t, root)
	defer h.a.lsp.StopWait(5e9)
	d := h.open("a.go")
	findReferencesOf(t, h, d)

	h.a.pinReferences(h.a.choices)
	run := h.a.references.activeRun()
	if h.a.referencesStale(run) {
		t.Fatal("fresh list is stale")
	}
	st := h.a.activeEditor()
	st.Insert("x")
	h.tt.Frame()
	if !h.a.referencesStale(run) {
		t.Fatal("edited document left the list fresh")
	}
	if h.a.references.activeRun() != nil {
		t.Fatal("stale list stayed active")
	}
}

// An appearance change recolors a preview made under the old one: the
// theme every editor state keeps is replaced in place, so nothing
// holding it stays behind — the white preview a dark window showed.
func TestReferencesPreviewFollowsAppearance(t *testing.T) {
	root := writeTree(t, referencesFixture())
	h := newHarness(t, root)
	defer h.a.lsp.StopWait(5e9)
	d := h.open("a.go")
	findReferencesOf(t, h, d)
	h.a.pinReferences(h.a.choices)
	h.tt.Frame()

	st := h.a.references.activeRun().choices.previewEditor
	th := h.a.edTheme
	h.tt.SetDark(!h.a.theme.Dark)
	h.tt.Frame()
	if h.a.edTheme != th {
		t.Fatal("the appearance replaced the theme object: states keeping it went stale")
	}
	if want := theme.For(h.a.theme.Dark).Editor; st.Theme.Background != want {
		t.Fatalf("the preview kept the old appearance: %v, want %v", st.Theme.Background, want)
	}
}

// A second pin becomes the active list; the first stays in recents for
// the clock button, up to the cap of kept runs.
func TestSecondPinKeepsRecent(t *testing.T) {
	root := writeTree(t, referencesFixture())
	h := newHarness(t, root)
	defer h.a.lsp.StopWait(5e9)
	d := h.open("a.go")
	findReferencesOf(t, h, d)
	h.a.pinReferences(h.a.choices)
	first := h.a.references.activeRun()

	findReferencesOf(t, h, d)
	h.a.pinReferences(h.a.choices)

	rl := &h.a.references
	if len(rl.runs) != 2 || rl.runs[0] == first || rl.runs[1] != first {
		t.Fatalf("runs: %d first-kept=%v", len(rl.runs), len(rl.runs) > 1 && rl.runs[1] == first)
	}

	// Recents hold at most maxReferenceRuns.
	for i := 0; i < maxReferenceRuns+2; i++ {
		h.a.pushReferenceRun(&referenceRun{choices: &defChoices{title: fmt.Sprintf("r%d", i)}})
	}
	if len(rl.runs) != maxReferenceRuns {
		t.Fatalf("recents cap: %d", len(rl.runs))
	}
}

// Find References shows its list over the editor without opening the
// bottom panel, at the editor's size, and its close button and Escape close
// it; the peek is remade for the list the request returns.
func TestReferencesPeekAppearsOverTheEditorAndCloses(t *testing.T) {
	root := writeTree(t, referencesFixture())
	h := newHarness(t, root)
	defer h.a.lsp.StopWait(5e9)
	d := h.open("a.go")
	findReferencesOf(t, h, d)
	h.tt.Frame()

	title := fmt.Sprintf("%d %s", 3, referenceTitle("references"))
	closeLabel := locales.MsgCloseReferencesPreview()
	closeInfo, ok := h.tt.AccessByRole(ui.RoleButton, closeLabel)
	if !ok {
		t.Fatalf("references peek close button %q missing: %q", closeLabel, h.tt.Texts())
	}
	if !h.tt.HasText(title) {
		t.Fatalf("references peek %q missing: %q", title, h.tt.Texts())
	}
	if h.a.term.open {
		t.Fatal("references peek opened the bottom panel")
	}
	if closeInfo.Bounds.X <= h.a.sidebarW.Peek()+100 {
		t.Fatalf("references peek collapsed to %+v instead of the editor's width", closeInfo.Bounds)
	}

	if err := h.tt.Click(closeLabel); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if h.a.choices != nil || h.tt.HasText(title) {
		t.Fatalf("close button left the references peek: choices=%v texts=%q", h.a.choices, h.tt.Texts())
	}

	findReferencesOf(t, h, d)
	h.tt.Frame()
	if !h.tt.HasText(title) {
		t.Fatalf("references peek did not return: %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.choices != nil || h.tt.HasText(title) {
		t.Fatalf("Escape left the references peek: choices=%v texts=%q", h.a.choices, h.tt.Texts())
	}
}

func attachCustomServer(t *testing.T, h *harness, ext string, fc *fakeClient) *langserver.Server {
	t.Helper()
	spec := config.LSPConfig{
		Name:       "fake-custom",
		Command:    []string{"fake-custom"},
		Extensions: []string{ext},
		Languages:  []string{"custom"},
	}
	srv := serverOf(h.a.root, fc)
	t.Cleanup(func() { srv.StopWait(5 * time.Second) })
	idx := len(h.a.customLSPSpecs)
	h.a.customLSPSpecs = append(h.a.customLSPSpecs, spec)
	if h.a.customLSPs == nil {
		h.a.customLSPs = map[int]*langserver.Server{}
	}
	if h.a.customCovers == nil {
		h.a.customCovers = map[int]func(string) bool{}
	}
	h.a.customLSPs[idx] = srv
	h.a.customCovers[idx] = languages.ConfiguredCovers(spec)
	return srv
}

func TestPinReferencesCommand(t *testing.T) {
	t.Run("pins existing peek choices", func(t *testing.T) {
		root := writeTree(t, referencesFixture())
		h := newHarness(t, root)
		defer h.a.lsp.StopWait(5e9)
		d := h.open("a.go")
		findReferencesOf(t, h, d)

		h.a.pinReferencesCommand()
		h.tt.Frame()
		if h.a.choices != nil {
			t.Fatal("peek choices not cleared by pinReferencesCommand")
		}
		if !h.a.term.open || h.a.term.view != panelReferences || h.a.references.activeRun() == nil {
			t.Fatalf("panel not populated: open=%v view=%v run=%v", h.a.term.open, h.a.term.view, h.a.references.activeRun())
		}
	})

	t.Run("requests pinned references when no peek is open", func(t *testing.T) {
		root := writeTree(t, referencesFixture())
		h := newHarness(t, root)
		defer h.a.lsp.StopWait(5e9)
		h.fc.references = func(ctx context.Context, docURI string, pos lsp.Position) ([]lsp.Location, error) {
			return []lsp.Location{
				{URI: uri.FromPath(filepath.Join(h.a.root, "b.go")), Range: lsp.Range{Start: lsp.Position{Line: 2, Character: 4}, End: lsp.Position{Line: 2, Character: 10}}},
			}, nil
		}
		h.a.cfg.Trust(root)
		h.open("a.go")
		h.a.focus = h.a.groups()[0]
		h.a.activeEditor().GoTo(editor.Pos{Line: 2, Col: strings.Index("var _ = source", "source") + 2})
		h.tt.Frame()

		h.a.pinReferencesCommand()
		h.settle(func() bool { return h.a.references.activeRun() != nil && !h.a.references.loading })
		run := h.a.references.activeRun()
		if run == nil || len(run.choices.locs) != 1 || run.symbol != "source" {
			t.Fatalf("pinned run = %+v", run)
		}
	})
}

func TestFindUsagesPinnedStates(t *testing.T) {
	t.Run("no server and no staticnav sets noServer", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"notes.txt": "hello world\n",
		})
		h := newHarness(t, root)
		h.a.cfg.Trust(root)
		h.open("notes.txt")
		h.a.focus = h.a.groups()[0]
		h.a.activeEditor().GoTo(editor.Pos{Line: 0, Col: 1})
		h.tt.Frame()

		h.a.findUsagesPinned()
		h.tt.Frame()
		if !h.a.references.noServer || !h.a.term.open || h.a.term.view != panelReferences {
			t.Fatalf("noServer=%v open=%v view=%v", h.a.references.noServer, h.a.term.open, h.a.term.view)
		}
	})

	t.Run("untrusted workspace without staticnav sets pending and requests trust", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"a.foo": "alpha beta\n",
		})
		h := newHarness(t, root)
		attachCustomServer(t, h, ".foo", &fakeClient{enc: lsp.UTF16})
		h.open("a.foo")
		h.a.focus = h.a.groups()[0]
		h.a.activeEditor().GoTo(editor.Pos{Line: 0, Col: 2})
		h.tt.Frame()

		h.a.findUsagesPinned()
		h.tt.Frame()
		if !h.a.references.pending || !h.a.trustAsk || !h.a.term.open || h.a.term.view != panelReferences {
			t.Fatalf("untrusted non-staticnav: pending=%v trustAsk=%v open=%v view=%v",
				h.a.references.pending, h.a.trustAsk, h.a.term.open, h.a.term.view)
		}
	})

	t.Run("untrusted workspace with staticnav requests trust and runs static fallback", func(t *testing.T) {
		root := writeTree(t, referencesFixture())
		h := newHarness(t, root)
		h.open("a.go")
		h.a.focus = h.a.groups()[0]
		h.a.activeEditor().GoTo(editor.Pos{Line: 2, Col: strings.Index("var _ = source", "source") + 2})
		h.tt.Frame()

		h.a.findUsagesPinned()
		h.settle(func() bool { return h.a.references.activeRun() != nil || h.a.referencesEmpty })
		if !h.a.trustAsk {
			t.Fatal("expected trust prompt for untrusted .go workspace")
		}
		if !h.a.term.open || h.a.term.view != panelReferences {
			t.Fatalf("panel state: open=%v view=%v", h.a.term.open, h.a.term.view)
		}
	})

	t.Run("static fallback when no server supports language", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"a.py": "def helper():\n    return 1\n\nx = helper()\n",
		})
		h := newHarness(t, root)
		h.a.cfg.Trust(root)
		h.open("a.py")
		h.a.focus = h.a.groups()[0]
		h.a.activeEditor().GoTo(editor.Pos{Line: 3, Col: 6})
		h.tt.Frame()

		h.a.findUsagesPinned()
		h.settle(func() bool { return h.a.references.activeRun() != nil || h.a.referencesEmpty })
		if h.a.references.noServer {
			t.Fatal("python should use static fallback, not noServer")
		}
		if h.a.references.activeRun() == nil {
			t.Fatal("expected static fallback pinned references for python")
		}
	})

	t.Run("trusted server error sets rl.err when staticnav unsupported", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"a.foo": "alpha beta\n",
		})
		h := newHarness(t, root)
		h.a.cfg.Trust(root)
		fc := &fakeClient{
			enc: lsp.UTF16,
			references: func(ctx context.Context, u string, pos lsp.Position) ([]lsp.Location, error) {
				return nil, errors.New("server exploded")
			},
		}
		attachCustomServer(t, h, ".foo", fc)
		h.open("a.foo")
		h.a.focus = h.a.groups()[0]
		h.a.activeEditor().GoTo(editor.Pos{Line: 0, Col: 2})
		h.tt.Frame()

		h.a.findUsagesPinned()
		h.settle(func() bool { return !h.a.references.loading && h.a.references.err != nil })
		if h.a.references.err == nil || !strings.Contains(h.a.references.err.Error(), "server exploded") {
			t.Fatalf("rl.err = %v", h.a.references.err)
		}
	})

	t.Run("trusted server empty result sets referencesEmpty when staticnav unsupported", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"a.foo": "alpha beta\n",
		})
		h := newHarness(t, root)
		h.a.cfg.Trust(root)
		fc := &fakeClient{
			enc: lsp.UTF16,
			references: func(ctx context.Context, u string, pos lsp.Position) ([]lsp.Location, error) {
				return nil, nil
			},
		}
		attachCustomServer(t, h, ".foo", fc)
		h.open("a.foo")
		h.a.focus = h.a.groups()[0]
		h.a.activeEditor().GoTo(editor.Pos{Line: 0, Col: 2})
		h.tt.Frame()

		h.a.findUsagesPinned()
		h.settle(func() bool { return !h.a.references.loading && h.a.referencesEmpty })
		if !h.a.referencesEmpty {
			t.Fatal("expected referencesEmpty to be true")
		}
	})
}

func TestReferenceMove(t *testing.T) {
	root := writeTree(t, referencesFixture())
	h := newHarness(t, root)
	defer h.a.lsp.StopWait(5e9)

	// No-op when no run is active.
	h.a.referenceMove(1)

	d := h.open("a.go")
	findReferencesOf(t, h, d)
	h.a.pinReferences(h.a.choices)
	rl := &h.a.references
	rl.cursor = 0

	// Forward movement does not mark rows read.
	h.a.referenceMove(1)
	if rl.cursor != 1 || len(rl.read) != 0 {
		t.Fatalf("move(+1): cursor=%d read=%v", rl.cursor, rl.read)
	}
	// Backward movement wraps cleanly.
	h.a.referenceMove(-1)
	if rl.cursor != 0 {
		t.Fatalf("move(-1): cursor=%d, want 0", rl.cursor)
	}
	h.a.referenceMove(-1)
	if rl.cursor != 2 {
		t.Fatalf("wrap move(-1): cursor=%d, want 2", rl.cursor)
	}

	// Filter-aware stepping skips non-matching rows.
	rl.filter = "b.go"
	rl.cursor = 0
	h.a.referenceMove(1)
	if rl.cursor != 1 {
		t.Fatalf("filtered move(+1): cursor=%d, want 1 (b.go)", rl.cursor)
	}
}

func TestReferenceShowRun(t *testing.T) {
	root := writeTree(t, referencesFixture())
	h := newHarness(t, root)
	defer h.a.lsp.StopWait(5e9)
	d := h.open("a.go")

	findReferencesOf(t, h, d)
	h.a.pinReferences(h.a.choices)
	first := h.a.references.activeRun()

	findReferencesOf(t, h, d)
	h.a.pinReferences(h.a.choices)
	second := h.a.references.activeRun()

	rl := &h.a.references
	rl.filter = "b.go"
	rl.cursor = 1
	rl.read[0] = true
	rl.err = errors.New("old error")
	rl.noServer = true
	h.a.referencesEmpty = true

	// Nil run is a no-op.
	h.a.referenceShowRun(nil)
	if rl.activeRun() != second {
		t.Fatal("referenceShowRun(nil) changed active run")
	}

	// Restoring the older run moves it to runs[0] and clears transient state.
	h.a.referenceShowRun(first)
	if rl.activeRun() != first || len(rl.runs) != 2 || rl.runs[1] != second {
		t.Fatalf("runs after restore: active=%v len=%d", rl.activeRun() == first, len(rl.runs))
	}
	if rl.filter != "" || rl.cursor != -1 || len(rl.read) != 0 || rl.err != nil || rl.noServer || h.a.referencesEmpty {
		t.Fatalf("transient state not reset: filter=%q cursor=%d read=%v err=%v noServer=%v empty=%v",
			rl.filter, rl.cursor, rl.read, rl.err, rl.noServer, h.a.referencesEmpty)
	}

	// Stale run is ignored (and an edit drops stale runs immediately).
	h.a.activeEditor().Insert("x")
	findReferencesOf(t, h, d)
	h.a.pinReferences(h.a.choices)
	fresh := h.a.references.activeRun()
	h.a.referenceShowRun(second)
	if rl.activeRun() != fresh {
		t.Fatal("stale run should not be restored")
	}
}
