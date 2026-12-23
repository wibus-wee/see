package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"see/internal/lsp"
	"see/internal/nav"
	"see/internal/uri"
	"see/locales"
)

func TestNavigationCommands(t *testing.T) {
	for _, kind := range []string{"implementation", "typeDefinition"} {
		for _, result := range []string{"single", "multiple", "empty", "error", "unsupported"} {
			t.Run(kind+"/"+result, func(t *testing.T) {
				root := writeTree(t, map[string]string{"a.go": "package a\nvar source int\n", "b.go": "package a\ntype Target int\n"})
				h := newHarness(t, root)
				defer h.a.lsp.StopWait(5e9)
				h.fc.noNavigation = result == "unsupported"
				answer := func(ctx context.Context, docURI string, pos lsp.Position) ([]lsp.Location, error) {
					if pos != (lsp.Position{Line: 1, Character: 4}) {
						t.Errorf("position: %+v", pos)
					}
					if result == "error" {
						return nil, errors.New("navigation failed")
					}
					if result == "empty" {
						return nil, nil
					}
					loc := lsp.Location{URI: uri.FromPath(filepath.Join(root, "b.go")), Range: lsp.Range{Start: lsp.Position{Line: 1, Character: 5}, End: lsp.Position{Line: 1, Character: 11}}}
					if result == "multiple" {
						return []lsp.Location{loc, loc}, nil
					}
					return []lsp.Location{loc}, nil
				}
				h.fc.implementation, h.fc.typeDefinition = answer, answer
				h.a.cfg.Trust(root)
				d := h.open("a.go")
				h.settle(func() bool { return h.a.lsp.Current() != nil })
				h.a.activeEditor().GoTo(d.buf.Pos(strings.Index(d.buf.String(), "source")))
				h.tt.Frame()
				name := navigationCommand(kind)
				if result == "unsupported" {
					if h.a.commandEnabled(name) {
						t.Fatal("unsupported command enabled")
					}
					items := h.a.navigationMenuItems(func(fn func()) { fn() })
					for _, item := range items {
						if item.Label == commandLabel(name) && !item.Disabled {
							t.Fatal("unsupported menu enabled")
						}
					}
					h.a.navigateActive(kind)
					if h.a.finding {
						t.Fatal("unsupported request started")
					}
					return
				}
				if kind == "implementation" {
					h.tt.Key(ui.Cmd, ui.KeyF12)
				} else {
					h.a.openPalette()
					h.a.quick.query = ">" + name
					h.a.rankQuick()
					h.tt.Frame()
					h.tt.Key(0, ui.KeyEnter)
				}
				h.tt.Frame()
				switch result {
				case "single":
					h.settle(func() bool { return h.a.activePath() == filepath.Join(root, "b.go") && h.a.activeEditor() != nil })
					if h.a.activeEditor().Cursor() != len("package a\ntype ") {
						t.Fatalf("wrong cursor: %v", h.a.activeEditor().CursorPos())
					}
					h.a.goBack()
					h.settle(func() bool { return h.a.activePath() == d.path && h.a.activeEditor() != nil })
					if h.a.activeEditor().Cursor() != strings.Index(d.buf.String(), "source") {
						t.Fatal("history lost origin")
					}
				case "multiple":
					h.settle(func() bool { return h.a.choices != nil && h.a.choices.previewEditor != nil })
					if h.a.choices.navigation != kind || len(h.a.choices.locs) != 2 {
						t.Fatalf("choices: %+v", h.a.choices)
					}
				case "empty":
					h.settle(func() bool { return h.hasFeedback(navigationText(kind, "Empty")) })
				case "error":
					h.settle(func() bool { return h.feedbackContains("navigation failed") })
				}
			})
		}
	}
}

func TestImplementationShortcutDoesNotConflict(t *testing.T) {
	for _, cmd := range commands() {
		if cmd.shortcutKey == ui.KeyF12 && cmd.shortcutMods == ui.Cmd && cmd.name != "Go to Implementation" {
			t.Fatalf("shortcut conflicts with %s", cmd.name)
		}
		if cmd.name == "Go to Type Definition" && cmd.shortcutKey != 0 {
			t.Fatal("type definition has a default shortcut")
		}
	}
}

func TestMouseSideButtonsNavigateHistory(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "first file\n", "b.txt": "second file\n"}))
	b := h.open("b.txt")
	h.a.hist.Push(nav.Entry{Path: b.path, Line: 0, ByteColumn: 0})
	a := h.open("a.txt")
	h.a.activeEditor().GoTo(a.buf.Pos(4))
	h.tt.Frame()

	h.tt.Key(0, ui.KeyBack)
	h.tt.Frame()
	if h.a.activePath() != b.path {
		t.Fatalf("mouse back active path=%q, want %q", h.a.activePath(), b.path)
	}
	if got := h.a.activeEditor().Cursor(); got != 0 {
		t.Fatalf("mouse back cursor=%d, want 0", got)
	}

	h.tt.Key(0, ui.KeyForward)
	h.tt.Frame()
	if h.a.activePath() != a.path {
		t.Fatalf("mouse forward active path=%q, want %q", h.a.activePath(), a.path)
	}
	if got := h.a.activeEditor().Cursor(); got != 4 {
		t.Fatalf("mouse forward cursor=%d, want 4", got)
	}
}

// The terminal panel being open must not block history navigation once
// the editor has the keyboard back. Regression: terminalFocused read a
// snapshot taken when the panel was last built while the terminal had
// the keyboard; clicking the editor does not rebuild the panel, so the
// snapshot stayed true and Alt+Left / mouse Back / Forward did nothing
// until the panel was closed.
func TestHistoryNavigationReturnsAfterTerminalPanelFocus(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "first file\n", "b.txt": "second file\n"}))
	b := h.open("b.txt")
	h.a.hist.Push(nav.Entry{Path: b.path, Line: 0, ByteColumn: 0})
	a := h.open("a.txt")
	h.a.activeEditor().GoTo(a.buf.Pos(4))

	p := &termPane{id: 1, title: "zsh"}
	tab := &termTab{id: 1, root: &termNode{id: 1, pane: p}, active: p}
	h.setTerminalPanel(termPanel{open: true, view: panelTerminal, tabs: []*termTab{tab}, active: tab, focus: p})
	h.tt.Frame()
	if err := h.tt.Focus(locales.MsgHideThePanel()); err != nil {
		t.Fatal(err)
	}
	if !h.a.terminalFocused() {
		t.Fatal("the panel did not have the keyboard")
	}
	h.tt.Key(0, ui.KeyBack)
	h.tt.Frame()
	if h.a.activePath() != a.path {
		t.Fatalf("mouse back while the panel has the keyboard moved to %q, want %q", h.a.activePath(), a.path)
	}

	h.a.requestGroupFocus(h.a.focus)
	h.tt.Frame()
	if h.a.terminalFocused() {
		t.Fatal("the terminal kept the keyboard after the editor took it")
	}
	h.tt.Key(0, ui.KeyBack)
	h.tt.Frame()
	if h.a.activePath() != b.path {
		t.Fatalf("mouse back after editor refocus: active path=%q, want %q", h.a.activePath(), b.path)
	}
	if got := h.a.activeEditor().Cursor(); got != 0 {
		t.Fatalf("mouse back cursor=%d, want 0", got)
	}

	h.tt.Key(0, ui.KeyForward)
	h.tt.Frame()
	if h.a.activePath() != a.path {
		t.Fatalf("mouse forward after editor refocus: active path=%q, want %q", h.a.activePath(), a.path)
	}
}

func TestGoBackReusesTabInAnotherGroup(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "first file\n", "b.txt": "second file\n"}))
	b := h.open("b.txt")
	h.a.activeEditor().GoTo(b.buf.Pos(1))
	h.a.hist.Push(nav.Entry{Path: b.path, Line: 0, ByteColumn: 0})
	h.a.splitActive(sideRight)
	right := h.a.focus
	if len(h.a.groups()) != 2 || !right.has(b.path) {
		t.Fatal("split did not show the document in a second group")
	}
	a := h.open("a.txt") // a.txt opens in the focused right group
	h.a.activeEditor().GoTo(a.buf.Pos(4))
	left := right // b.txt's other group
	for _, g := range h.a.groups() {
		if g != right {
			left = g
		}
	}
	h.a.closeTab(right, b.path) // now only the left group shows b.txt
	h.a.goBack()
	if h.a.focus != left || left.active != b.path {
		t.Fatalf("Go Back did not focus the group already showing the file: focus=%v active=%q", h.a.focus == left, left.active)
	}
	n := 0
	for _, g := range h.a.groups() {
		for _, p := range g.order {
			if p == b.path {
				n++
			}
		}
	}
	if n != 1 {
		t.Fatalf("Go Back opened a duplicate tab: %d tabs of b.txt", n)
	}
	if got := h.a.activeEditor().Cursor(); got != 0 {
		t.Fatalf("Go Back did not restore the recorded position: cursor %d", got)
	}
}

func TestDefinitionF12Dispatch(t *testing.T) {
	root := writeTree(t, map[string]string{"a.go": "package a\nvar source int\n"})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	h.fc.def = func(context.Context, string, lsp.Position) ([]lsp.Location, error) { return nil, nil }
	h.open("a.go")
	h.settle(func() bool { return h.a.lsp.Current() != nil })
	h.tt.Frame()
	h.tt.Key(0, ui.KeyF12)
	h.tt.Frame()
	h.settle(func() bool { return slices.Contains(h.fc.calls(), "definition") })
	h.a.lsp.Stop()
}
