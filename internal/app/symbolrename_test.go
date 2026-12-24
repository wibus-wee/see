package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/lsp"
	"see/internal/uri"
	"see/locales"
)

// renameHarness opens a Go file whose fake server renames.
func renameHarness(t *testing.T) (*harness, *doc, *editor.State) {
	t.Helper()
	root := writeTree(t, map[string]string{
		"main.go":  "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tx := 1\n\tfmt.Println(x)\n}\n",
		"other.go": "package main\n\nvar x = 2\n",
	})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	d := h.open("main.go")
	h.settleFrames(func() bool { return h.a.lsp.Current() != nil })
	return h, d, h.a.activeEditor()
}

func TestRenameSymbolAppliesOpenAndClosedFiles(t *testing.T) {
	h, d, st := renameHarness(t)
	mainURI := d.uri
	otherURI := uri.FromPath(h.a.root + "/other.go")

	h.fc.prepareRename = func(ctx context.Context, u string, pos lsp.Position) (*lsp.PrepareRenameResult, error) {
		return &lsp.PrepareRenameResult{
			Range:       lsp.Range{Start: lsp.Position{Line: 5, Character: 1}, End: lsp.Position{Line: 5, Character: 2}},
			Placeholder: "x",
		}, nil
	}
	var gotName string
	h.fc.rename = func(ctx context.Context, u string, pos lsp.Position, newName string) (*lsp.WorkspaceEdit, error) {
		gotName = newName
		return &lsp.WorkspaceEdit{Changes: map[string][]lsp.TextEdit{
			mainURI: {
				{Range: lsp.Range{Start: lsp.Position{Line: 5, Character: 1}, End: lsp.Position{Line: 5, Character: 2}}, NewText: newName},
				{Range: lsp.Range{Start: lsp.Position{Line: 6, Character: 13}, End: lsp.Position{Line: 6, Character: 14}}, NewText: newName},
			},
			otherURI: {
				{Range: lsp.Range{Start: lsp.Position{Line: 2, Character: 4}, End: lsp.Position{Line: 2, Character: 5}}, NewText: newName},
			},
		}}, nil
	}

	st.GoTo(editor.Pos{Line: 5, Col: 1})
	h.tt.Frame()
	a := h.a
	a.renameSymbol()
	h.settle(func() bool { return a.rename != nil })
	if a.rename.name != "x" {
		t.Fatalf("seed: %q", a.rename.name)
	}
	a.rename.name = "y"
	a.submitSymbolRename(a.rename)
	// The rename request is async: wait until the edit is applied and
	// the prompt is gone.
	h.settle(func() bool { return a.rename == nil && d.buf.Snapshot().Line(5) == "\ty := 1" })
	// The open buffer holds the rename, and the unopened file changed on
	// disk.
	if got := d.buf.Snapshot().Line(5); got != "\ty := 1" {
		t.Fatalf("main.go line 5: %q", got)
	}
	if got := d.buf.Snapshot().Line(6); got != "\tfmt.Println(y)" {
		t.Fatalf("main.go line 6: %q", got)
	}
	got, err := readFileString(h.a.root + "/other.go")
	if err != nil {
		t.Fatal(err)
	}
	if got != "package main\n\nvar y = 2\n" {
		t.Fatalf("other.go: %q", got)
	}
	if gotName != "y" {
		t.Fatalf("newName: %q", gotName)
	}
	// The open doc told the server it changed.
	h.settle(func() bool {
		for _, s := range h.fc.calls() {
			if s == "change main.go" {
				return true
			}
		}
		return false
	})
}

func TestRenameSymbolNoProvider(t *testing.T) {
	h, _, st := renameHarness(t)
	h.fc.noRename = true
	st.GoTo(editor.Pos{Line: 5, Col: 1})
	h.tt.Frame()
	a := h.a
	a.renameSymbol()
	if a.rename != nil {
		t.Fatal("rename should not have started")
	}
}

func TestRenameSymbolPrepareRejects(t *testing.T) {
	h, _, st := renameHarness(t)
	h.fc.prepareRename = func(ctx context.Context, u string, pos lsp.Position) (*lsp.PrepareRenameResult, error) {
		return nil, lsp.ErrNoRename
	}
	h.fc.rename = func(ctx context.Context, u string, pos lsp.Position, newName string) (*lsp.WorkspaceEdit, error) {
		t.Fatal("rename should not be called")
		return nil, nil
	}
	st.GoTo(editor.Pos{Line: 0, Col: 0})
	h.tt.Frame()
	a := h.a
	a.renameSymbol()
	h.settle(func() bool { return a.renameCancel == nil && !a.finding })
	if a.rename != nil {
		t.Fatal("rename should not have opened")
	}
}

func TestRenameCommandEnabled(t *testing.T) {
	h, _, _ := renameHarness(t)
	h.fc.rename = func(ctx context.Context, u string, pos lsp.Position, n string) (*lsp.WorkspaceEdit, error) {
		return &lsp.WorkspaceEdit{}, nil
	}
	if !h.a.commandEnabled("symbol.rename") {
		t.Fatal("rename should be enabled")
	}
	h.fc.noRename = true
	if h.a.commandEnabled("symbol.rename") {
		t.Fatal("rename should be disabled without the provider")
	}
}

func openRenamePrompt(t *testing.T, h *harness, st *editor.State, withPrepare bool) {
	t.Helper()
	if withPrepare {
		h.fc.prepareRename = func(ctx context.Context, u string, pos lsp.Position) (*lsp.PrepareRenameResult, error) {
			return &lsp.PrepareRenameResult{
				Range:       lsp.Range{Start: lsp.Position{Line: 5, Character: 1}, End: lsp.Position{Line: 5, Character: 2}},
				Placeholder: "x",
			}, nil
		}
	} else {
		h.fc.prepareRename = nil
	}
	if h.fc.rename == nil {
		h.fc.rename = func(ctx context.Context, u string, pos lsp.Position, newName string) (*lsp.WorkspaceEdit, error) {
			return &lsp.WorkspaceEdit{}, nil
		}
	}
	st.GoTo(editor.Pos{Line: 5, Col: 1})
	h.tt.Frame()
	h.a.renameSymbol()
	h.settle(func() bool { return h.a.rename != nil })
}

func TestSubmitSymbolRenameEdgeCases(t *testing.T) {
	t.Run("empty name posts notice without calling server", func(t *testing.T) {
		h, _, st := renameHarness(t)
		called := false
		h.fc.rename = func(ctx context.Context, u string, pos lsp.Position, newName string) (*lsp.WorkspaceEdit, error) {
			called = true
			return &lsp.WorkspaceEdit{}, nil
		}
		openRenamePrompt(t, h, st, true)
		h.a.rename.name = "   "
		h.a.submitSymbolRename(h.a.rename)
		if called {
			t.Fatal("server Rename should not be called for empty name")
		}
		if h.a.rename == nil || h.a.rename.applying {
			t.Fatalf("rename state after empty submit: %+v", h.a.rename)
		}
	})

	t.Run("server error resets applying", func(t *testing.T) {
		h, _, st := renameHarness(t)
		h.fc.rename = func(ctx context.Context, u string, pos lsp.Position, newName string) (*lsp.WorkspaceEdit, error) {
			return nil, errors.New("rename failed")
		}
		openRenamePrompt(t, h, st, true)
		r := h.a.rename
		r.name = "y"
		h.a.submitSymbolRename(r)
		h.settle(func() bool { return !r.applying })
		if h.a.rename != r {
			t.Fatal("rename prompt should remain open after server error")
		}
	})

	t.Run("empty edit cancels rename", func(t *testing.T) {
		h, _, st := renameHarness(t)
		h.fc.rename = func(ctx context.Context, u string, pos lsp.Position, newName string) (*lsp.WorkspaceEdit, error) {
			return &lsp.WorkspaceEdit{}, nil
		}
		openRenamePrompt(t, h, st, true)
		h.a.rename.name = "y"
		h.a.submitSymbolRename(h.a.rename)
		h.settle(func() bool { return h.a.rename == nil })
	})

	t.Run("edit failure resets applying and preserves buffer", func(t *testing.T) {
		h, d, st := renameHarness(t)
		h.fc.rename = func(ctx context.Context, u string, pos lsp.Position, newName string) (*lsp.WorkspaceEdit, error) {
			return &lsp.WorkspaceEdit{
				DocumentChanges: []json.RawMessage{json.RawMessage(`{"kind":"delete","uri":"file:///elsewhere"}`)},
			}, nil
		}
		openRenamePrompt(t, h, st, true)
		r := h.a.rename
		r.name = "y"
		h.a.submitSymbolRename(r)
		h.settle(func() bool { return !r.applying })
		if h.a.rename != r {
			t.Fatal("rename prompt should stay open after edit rejection")
		}
		if got := d.buf.Snapshot().Line(5); got != "\tx := 1" {
			t.Fatalf("buffer mutated on failed rename edit: %q", got)
		}
	})

	t.Run("stale sequence ignores late rename response", func(t *testing.T) {
		h, d, st := renameHarness(t)
		started := make(chan struct{})
		release := make(chan struct{})
		mainURI := d.uri
		h.fc.rename = func(ctx context.Context, u string, pos lsp.Position, newName string) (*lsp.WorkspaceEdit, error) {
			close(started)
			<-release
			return &lsp.WorkspaceEdit{
				Changes: map[string][]lsp.TextEdit{
					mainURI: {{
						Range:   lsp.Range{Start: lsp.Position{Line: 5, Character: 1}, End: lsp.Position{Line: 5, Character: 2}},
						NewText: newName,
					}},
				},
			}, nil
		}
		openRenamePrompt(t, h, st, true)
		r := h.a.rename
		r.name = "z"
		h.a.submitSymbolRename(r)
		<-started
		// Bump sequence and cancel before the server replies.
		h.a.renameSeq++
		h.a.cancelRename()
		close(release)
		for range 10 {
			h.tt.Frame()
		}
		if got := d.buf.Snapshot().Line(5); got != "\tx := 1" {
			t.Fatalf("stale rename response applied edit: %q", got)
		}
	})
}

func TestCancelRenameCancelsInFlight(t *testing.T) {
	h, _, st := renameHarness(t)
	ctxCanceled := make(chan bool, 1)
	started := make(chan struct{})
	h.fc.prepareRename = func(ctx context.Context, u string, pos lsp.Position) (*lsp.PrepareRenameResult, error) {
		close(started)
		<-ctx.Done()
		ctxCanceled <- errors.Is(ctx.Err(), context.Canceled)
		return nil, ctx.Err()
	}
	h.fc.rename = func(ctx context.Context, u string, pos lsp.Position, newName string) (*lsp.WorkspaceEdit, error) {
		return &lsp.WorkspaceEdit{}, nil
	}
	st.GoTo(editor.Pos{Line: 5, Col: 1})
	h.tt.Frame()
	h.a.renameSymbol()
	<-started
	h.a.cancelRename()
	if h.a.rename != nil || h.a.renameCancel != nil {
		t.Fatalf("cancelRename left state: rename=%v cancel=%v", h.a.rename, h.a.renameCancel)
	}
	if !<-ctxCanceled {
		t.Fatal("in-flight prepareRename context was not canceled")
	}
}

func TestRenameStripHeadlessRendering(t *testing.T) {
	// With prepareRename range in light mode, then dark mode, then Escape cancels.
	h, _, st := renameHarness(t)
	openRenamePrompt(t, h, st, true)
	h.a.focus.touch()
	h.tt.Frame()

	if _, ok := h.tt.AccessByRole(ui.RoleTextField, locales.RenameSymbol()); !ok {
		t.Fatalf("renameStrip element with label %q not rendered", locales.RenameSymbol())
	}
	if !h.a.rename.selected {
		t.Fatal("renameStrip did not select seed text on first frame")
	}

	h.tt.SetDark(true)
	h.a.focus.touch()
	h.tt.Frame()

	h.tt.Key(0, ui.KeyEscape)
	h.a.focus.touch()
	h.tt.Frame()
	if h.a.rename != nil {
		t.Fatal("Escape on renameStrip did not cancel rename")
	}

	// Without prepareRename (r.rng == nil), renameStrip falls back to wordAt.
	openRenamePrompt(t, h, st, false)
	h.a.focus.touch()
	h.tt.Frame()
	if _, ok := h.tt.AccessByRole(ui.RoleTextField, locales.RenameSymbol()); !ok {
		t.Fatalf("renameStrip without range not rendered")
	}
}
