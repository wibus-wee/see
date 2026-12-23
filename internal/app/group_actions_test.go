package app

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/ipc"
	"see/internal/lsp"
	"see/internal/uri"
	"see/internal/workspace"
)

func TestEditorGroupKeyboardNavigation(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "first", "b.txt": "second"}))
	a := h.open("a.txt")
	left := h.a.focus
	left.eds[a.path].Select(2, 2)
	h.a.splitActive(sideRight)
	right := h.a.focus
	b := h.open("b.txt")
	right.eds[b.path].Select(3, 3)
	h.tt.Frame()
	h.tt.Key(0, ui.KeyF6)
	h.tt.Frame()
	if h.a.focus != left || h.a.activeEditor().Cursor() != 2 {
		t.Fatalf("next editor: focus=%d left=%d cursor=%d pending=%v", h.a.focus.id, left.id, h.a.activeEditor().Cursor(), h.a.focusGroupTarget)
	}
	h.tt.Key(ui.Shift, ui.KeyF6)
	h.tt.Frame()
	if h.a.focus != right || h.a.activeEditor().Cursor() != 3 {
		t.Fatal("previous editor did not wrap preserving cursor")
	}
	b.buf.Set("edited second")
	h.a.openPalette()
	h.a.quick.query = ">Move Tab to Next Editor"
	h.a.rankQuick()
	h.a.chooseQuick(0)
	h.tt.Frame()
	if h.a.focus != left || !left.has(b.path) || right.has(b.path) || h.a.docs[b.path] != b || h.a.confirm.Get() != nil {
		t.Fatal("move lost shared buffer or did not focus destination")
	}
	h.a.moveTabToNextEditor()
	h.tt.Frame()
	if !right.has(b.path) || h.a.focus != right {
		t.Fatal("move did not advance")
	}
}

func TestEditorGroupMoveRemovesEmptySource(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "first"}))
	d := h.open("a.txt")
	original := h.a.focus
	h.a.splitActive(sideRight)
	source := h.a.focus
	h.a.moveTabToNextEditor()
	h.tt.Frame()
	if len(h.a.groups()) != 1 || h.a.focus != original || source.has(d.path) || h.a.docs[d.path] != d {
		t.Fatal("empty source not removed safely")
	}
	h.tt.Key(0, ui.KeyF6)
	h.tt.Key(ui.Shift, ui.KeyF6)
	h.a.moveTabToNextEditor()
	if h.a.focus != original || !original.has(d.path) {
		t.Fatal("single-group no-op changed tabs")
	}
}

func TestEditorGroupOpaqueOverWindowMaterial(t *testing.T) {
	for _, kind := range []string{"markdown", "hex"} {
		t.Run(kind, func(t *testing.T) {
			h := newHarness(t, writeTree(t, map[string]string{"readme.md": "# Preview\n\ntext\n", "bytes.txt": "hex bytes"}))
			switch kind {
			case "markdown":
				h.open("readme.md")
				h.a.openMarkdownTab(h.a.focus)
			case "hex":
				d := h.open("bytes.txt")
				h.a.focus.hexPreview = map[string]bool{d.path: true}
			}
			h.tt.SetVibrancy(true)
			h.tt.Frame()

			img := h.tt.Image()
			transparent := 0
			for y := 100; y < 650; y += 25 {
				for x := 500; x < 1050; x += 25 {
					if img.RGBAAt(x, y).A != 255 {
						transparent++
					}
				}
			}
			if transparent != 0 {
				t.Fatalf("%s leaves %d sampled editor pixels transparent over the window material", kind, transparent)
			}
		})
	}
}

func TestEditorGroupFocusNonTextViews(t *testing.T) {
	var pixels bytes.Buffer
	if err := png.Encode(&pixels, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"empty", "markdown", "image", "diff", "hex"} {
		t.Run(kind, func(t *testing.T) {
			h := newHarness(t, writeTree(t, map[string]string{"source.txt": "source text", "readme.md": "# Preview", "pixel.png": pixels.String(), "bytes.txt": "hex bytes"}))
			sourceDoc := h.open("source.txt")
			source := h.a.focus
			originalEditor := h.a.activeEditor()
			destination := h.a.splitBeside(source, sideRight)
			h.a.focus = destination
			switch kind {
			case "markdown":
				h.open("readme.md")
				h.a.openMarkdownTab(destination)
			case "image":
				h.open("pixel.png")
			case "diff":
				key := diffTab("source.txt", false)
				destination.addTab(key, 0)
				destination.diffs = map[string]*gitDiffTab{key: h.a.newGitDiffTab(editor.FilePatch{}, "source.txt", false)}
				h.a.activateIn(destination, key)
			case "hex":
				d := h.open("bytes.txt")
				destination.hexPreview = map[string]bool{d.path: true}
			}
			h.a.requestGroupFocus(source)
			h.tt.Frame()
			h.tt.Frame()
			if !originalEditor.Focused() {
				t.Fatal("source did not receive initial keyboard focus")
			}
			h.tt.Key(0, ui.KeyF6)
			h.tt.Frame()
			h.tt.Frame()
			if h.a.focus != destination || originalEditor.Focused() {
				t.Fatalf("F6 did not transfer keyboard to %s", kind)
			}
			h.tt.Type("X")
			h.tt.Frame()
			if sourceDoc.buf.String() != "source text" || h.a.focus != destination {
				t.Fatal("typing reached the previous editor")
			}
			h.tt.Key(ui.Shift, ui.KeyF6)
			h.tt.Frame()
			h.tt.Frame()
			if h.a.focus != source || !originalEditor.Focused() {
				t.Fatal("reverse traversal did not restore text focus")
			}
			if kind != "empty" {
				h.a.requestGroupFocus(destination)
				h.tt.Frame()
				h.tt.Frame()
				tab := destination.active
				h.a.moveTabToNextEditor()
				h.tt.Frame()
				h.tt.Frame()
				if h.a.focus != source || source.active != tab || !source.has(tab) {
					t.Fatal("non-text move did not focus destination")
				}
				before := sourceDoc.buf.String()
				h.tt.Type("Y")
				h.tt.Frame()
				if sourceDoc.buf.String() != before {
					t.Fatal("non-text move left keyboard in previous text editor")
				}
			}
		})
	}
}

// A click into another group's editor gives it the keyboard; the app's
// focused group must follow, or a command that asks the app — Go to
// Definition from the menu or palette, Find, Save — acts on the editor
// the keyboard left while the user works in the one they clicked.
func TestEditorGroupFollowsKeyboardIntoAnotherGroup(t *testing.T) {
	root := writeTree(t, map[string]string{
		"a.go": "package a\n\nfunc helper() int { return 1 }\n",
		"b.go": "package a\n\nfunc caller() int {\n\treturn helper()\n}\n",
	})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	h.fc.def = func(_ context.Context, _ string, _ lsp.Position) ([]lsp.Location, error) {
		return []lsp.Location{{URI: uri.FromPath(filepath.Join(root, "a.go")), Range: lsp.Range{
			Start: lsp.Position{Line: 2, Character: 5}, End: lsp.Position{Line: 2, Character: 11},
		}}}, nil
	}
	a := h.open("a.go")
	left := h.a.focus
	h.a.splitActive(sideRight)
	right := h.a.focus
	b := h.open("b.go")
	h.settle(func() bool { return right.eds[b.path] != nil && right.eds[b.path] != left.eds[a.path] })
	bounds := right.textFocusHandle.Bounds()
	if bounds.W <= 0 || bounds.H <= 0 {
		t.Fatalf("right editor bounds = %+v", bounds)
	}
	h.a.requestGroupFocus(left)
	h.tt.Frame()
	h.tt.Frame()
	if h.a.focus != left {
		t.Fatal("setup did not focus the left group")
	}

	h.tt.ClickAt(ui.Point{X: bounds.X + bounds.W/2, Y: bounds.Y + bounds.H/2})
	h.tt.Frame()
	h.tt.Frame()
	if h.a.focus != right {
		t.Fatalf("clicking the right editor left the app focused on group %d, want %d", h.a.focus.id, right.id)
	}
	if h.a.activePath() != b.path || h.a.activeEditor() != right.eds[b.path] {
		t.Fatalf("active document = %q, want %q in the clicked group", h.a.activePath(), b.path)
	}

	// The command the menu's Go to Definition runs asks the app for the
	// active editor; it must reach the group the pointer went to.
	right.eds[b.path].GoTo(b.buf.Pos(strings.Index(b.buf.String(), "helper")))
	for _, cmd := range commands() {
		if cmd.id == "definition.goto" {
			cmd.run(h.a)
		}
	}
	h.settle(func() bool { return right.active == filepath.Join(root, "a.go") })
	if right.eds[a.path] == nil || right.eds[a.path].CursorPos().Line != 2 {
		t.Fatalf("Go to Definition did not land in the clicked group: %+v", right.active)
	}
	if left.active != a.path || left.eds[a.path].CursorPos().Line != 0 {
		t.Fatalf("Go to Definition moved the group the keyboard left: %q at line %d", left.active, left.eds[a.path].CursorPos().Line)
	}

	leftBounds := left.textFocusHandle.Bounds()
	h.tt.ClickAt(ui.Point{X: leftBounds.X + leftBounds.W/2, Y: leftBounds.Y + leftBounds.H/2})
	h.tt.Frame()
	h.tt.Frame()
	if h.a.focus != left {
		t.Fatal("clicking the left editor did not move the focus back")
	}
}

// Dragging a tab into another group takes its editor with it. The editor's
// Cmd+click must follow the tab, not stay bound to the group it came from:
// otherwise the definition opens in that group and the group holding the
// tab never moves.
func TestMovedTabDefinitionFollowsItsNewGroup(t *testing.T) {
	root := writeTree(t, map[string]string{
		"a.go": "package a\n\nfunc helper() int { return 1 }\n\nfunc caller() int {\n\treturn helper()\n}\n",
		"c.go": "package a\n\nvar c int\n",
	})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	h.fc.def = func(_ context.Context, _ string, _ lsp.Position) ([]lsp.Location, error) {
		return []lsp.Location{{URI: uri.FromPath(filepath.Join(root, "a.go")), Range: lsp.Range{
			Start: lsp.Position{Line: 2, Character: 5}, End: lsp.Position{Line: 2, Character: 11},
		}}}, nil
	}
	a := h.open("a.go")
	h.open("c.go")
	left := h.a.focus
	right := h.a.splitBeside(left, sideRight)
	h.settle(func() bool { return h.a.layout.find(right) != nil })
	h.a.moveTab(left, a.path, right, sideNone, 0)
	h.settle(func() bool { return right.eds[a.path] != nil })
	if left.has(a.path) || !right.has(a.path) {
		t.Fatalf("move left=%v right=%v", left.has(a.path), right.has(a.path))
	}

	h.a.requestGroupFocus(right)
	right.eds[a.path].GoTo(a.buf.Pos(strings.LastIndex(a.buf.String(), "helper") + 2))
	h.tt.Frame()
	h.tt.Frame()
	caret, ok := h.tt.TextCaret()
	if !ok {
		t.Fatal("caret is not available")
	}
	clickAtWith(h.tt, ui.Cmd, ui.Point{X: caret.X, Y: caret.Y + caret.H/2})
	h.settle(func() bool {
		return right.eds[a.path].CursorPos().Line == 2 || left.has(a.path)
	})
	h.tt.Frame()
	if right.active != a.path || right.eds[a.path].CursorPos().Line != 2 {
		t.Fatalf("the moved editor did not go to the definition: %q at line %d", right.active, right.eds[a.path].CursorPos().Line)
	}
	if left.has(a.path) {
		t.Fatalf("the definition opened in the group the tab left: %v", left.order)
	}
	if h.a.focus != right {
		t.Fatal("the group holding the moved tab lost the focus")
	}
}

func TestSplitNonClonableDiffTabs(t *testing.T) {
	cases := []struct {
		name  string
		key   string
		mkTab func() *gitDiffTab
	}{
		{
			name: "search_edit",
			key:  searchEditTab,
			mkTab: func() *gitDiffTab {
				return &gitDiffTab{name: "Search", search: &searchEditView{scroll: ui.NewScrollState(), revision: ui.NewSignal(0)}}
			},
		},
		{
			name: "pr_review",
			key:  diffTabPrefix + "pr:1",
			mkTab: func() *gitDiffTab {
				return &gitDiffTab{name: "PR #1", review: &pullRequestReview{key: diffTabPrefix + "pr:1"}}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"_sole_tab", func(t *testing.T) {
			h := newHarness(t, writeTree(t, map[string]string{"a.txt": "alpha"}))
			g := h.a.focus
			tab := tc.mkTab()
			g.diffs = map[string]*gitDiffTab{tc.key: tab}
			g.addTab(tc.key, 0)
			h.a.activateIn(g, tc.key)
			g.cycle = []string{tc.key}

			h.a.splitActive(sideRight)

			gs := h.a.groups()
			if len(gs) != 1 {
				t.Fatalf("splitting sole %s tab left %d groups, want 1", tc.name, len(gs))
			}
			for _, gr := range gs {
				if len(gr.order) == 0 {
					t.Fatalf("splitting sole %s tab left an empty pane", tc.name)
				}
				for _, c := range gr.cycle {
					if !gr.has(c) {
						t.Fatalf("stale cycle entry %q in group %d", c, gr.id)
					}
				}
			}
			if h.a.focus == nil || !h.a.focus.has(tc.key) || h.a.focus.active != tc.key || h.a.focus.diffs[tc.key] != tab {
				t.Fatalf("sole %s tab was not preserved after split: active=%q order=%v", tc.name, h.a.focus.active, h.a.focus.order)
			}
		})

		t.Run(tc.name+"_multi_tab", func(t *testing.T) {
			h := newHarness(t, writeTree(t, map[string]string{"a.txt": "alpha"}))
			docA := h.open("a.txt")
			source := h.a.focus
			tab := tc.mkTab()
			source.diffs = map[string]*gitDiffTab{tc.key: tab}
			source.addTab(tc.key, len(source.order))
			h.a.activateIn(source, tc.key)
			source.cycle = []string{tc.key, docA.path}
			revBefore := source.revisionSignal().Peek()

			h.a.splitActive(sideRight)

			if len(h.a.groups()) != 2 {
				t.Fatalf("splitting multi-tab %s left %d groups, want 2", tc.name, len(h.a.groups()))
			}
			target := h.a.focus
			if target == source || !target.has(tc.key) || target.active != tc.key || target.diffs[tc.key] != tab {
				t.Fatalf("target group did not receive %s tab: active=%q order=%v", tc.name, target.active, target.order)
			}
			if source.has(tc.key) || source.diffs[tc.key] != nil {
				t.Fatalf("source group still holds %s tab: order=%v", tc.name, source.order)
			}
			if source.active != docA.path {
				t.Fatalf("source active = %q, want %q", source.active, docA.path)
			}
			if slices.Contains(source.cycle, tc.key) {
				t.Fatalf("source cycle still contains moved %s tab: %v", tc.name, source.cycle)
			}
			if source.revisionSignal().Peek() <= revBefore {
				t.Fatalf("source group was not touched after detaching %s tab", tc.name)
			}
		})
	}
}

func TestMoveTabWithOpenMarkdownPreviewKeepsSourceEditorBoundToSource(t *testing.T) {
	root := writeTree(t, map[string]string{
		"readme.md": "# Title\n\nhello markdown\n",
	})
	h := newHarness(t, root)

	md := h.open("readme.md")
	left := h.a.focus
	h.a.openMarkdownTab(left)
	if !left.has(markdownTab(md.path)) || left.eds[md.path] == nil {
		t.Fatalf("setup did not open markdown preview alongside source editor")
	}
	sourceEd := left.eds[md.path]

	right := h.a.splitBeside(left, sideRight)
	h.a.moveTab(left, md.path, right, sideNone, 0)

	if !left.has(markdownTab(md.path)) || left.has(md.path) {
		t.Fatalf("left tabs after move = %v, want only markdown preview", left.order)
	}
	if !right.has(md.path) || right.eds[md.path] == nil {
		t.Fatalf("right did not receive moved document tab and editor")
	}
	if left.eds[md.path] != sourceEd {
		t.Fatalf("source editor was unexpectedly replaced or deleted")
	}
	if right.eds[md.path] == sourceEd {
		t.Fatalf("target group reused editor still retained by source group")
	}
	if h.a.focus != right {
		t.Fatalf("expected focus on target group after move, got group %d", h.a.focus.id)
	}

	// Callbacks on the editor retained in left must still target left, not right.
	sourceEd.OnDefinition(0)
	if h.a.focus != left {
		t.Fatalf("source editor callback targeted group %d, want source group %d", h.a.focus.id, left.id)
	}

	// Callbacks on the newly allocated editor in right must target right.
	right.eds[md.path].OnDefinition(0)
	if h.a.focus != right {
		t.Fatalf("target editor callback targeted group %d, want target group %d", h.a.focus.id, right.id)
	}
}

func TestCloseSplitStdinDocumentCancelsOnlyOnFinalPane(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "alpha"}))
	streamPath := filepath.Join(t.TempDir(), "stdin.stream")
	if err := os.WriteFile(streamPath, []byte("initial"), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	var cancelCount atomic.Int32
	draft := filepath.Join(t.TempDir(), "stdin-draft.txt")
	buf := editor.NewBuffer("initial")
	buf.Edit(editor.Edit{Start: buf.Len(), End: buf.Len(), Text: " streamed"})
	d := &doc{
		path:            draft,
		uri:             uriOf(draft),
		name:            "Untitled",
		untitled:        true,
		cache:           &draftCache{},
		buf:             buf,
		kind:            workspace.Text,
		stdinStreamPath: streamPath,
		stdinCancel: func() {
			cancelCount.Add(1)
			cancel()
		},
	}
	h.a.docs[draft] = d
	h.a.openFile(draft, nil)

	left := h.a.focus
	h.a.splitActive(sideRight)
	right := h.a.focus
	if left == right || !left.hasDocument(draft) || !right.hasDocument(draft) {
		t.Fatalf("setup did not split stdin document across two panes")
	}

	// Closing the first pane must keep the stdin stream alive for the remaining pane.
	h.a.closeTab(left, draft)
	if h.a.confirm.Get() != nil {
		t.Fatalf("closing active stdin stream pane opened a dirty-save confirmation dialog")
	}
	if len(h.a.groups()) != 1 || h.a.groups()[0] != right {
		t.Fatalf("expected only right group to remain, got %d groups", len(h.a.groups()))
	}
	if h.a.docs[draft] != d {
		t.Fatalf("document was released while still open in remaining split pane")
	}
	if cancelCount.Load() != 0 || ctx.Err() != nil {
		t.Fatalf("stdinCancel ran while another split pane still held the document")
	}
	if d.stdinCancel == nil || d.stdinStreamPath != streamPath {
		t.Fatalf("stdin stream state was cleared prematurely: cancel=%v path=%q", d.stdinCancel != nil, d.stdinStreamPath)
	}
	if ipc.IsStdinCancelled(streamPath) {
		t.Fatalf("IPC stdin cancel signal was sent while another split pane still held the document")
	}

	// Closing the final pane must cancel the stream and release the document.
	h.a.closeTab(right, draft)
	if h.a.confirm.Get() != nil {
		t.Fatalf("closing final active stdin stream pane opened a dirty-save confirmation dialog")
	}
	if h.a.docs[draft] != nil {
		t.Fatalf("document was not released after final pane closed")
	}
	if cancelCount.Load() != 1 || ctx.Err() != context.Canceled {
		t.Fatalf("stdinCancel count = %d, ctx.Err() = %v; want 1, context.Canceled", cancelCount.Load(), ctx.Err())
	}
	if d.stdinCancel != nil || d.stdinStreamPath != "" {
		t.Fatalf("stdin stream state was not cleared on release: cancel=%v path=%q", d.stdinCancel != nil, d.stdinStreamPath)
	}
	if !ipc.IsStdinCancelled(streamPath) {
		t.Fatalf("IPC stdin cancel signal was not sent when final pane closed")
	}
}

func TestSplitPaletteCommands(t *testing.T) {
	for _, name := range []string{"editorGroup.splitRight", "editorGroup.splitDown"} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "")
			if h.a.commandEnabled(name) {
				t.Fatal("split enabled without a tab")
			}
			h.a.newFile()
			h.a.openPalette()
			h.a.quick.query = ">" + name
			h.a.rankQuick()
			h.a.chooseQuick(0)
			if len(h.a.groups()) != 2 {
				t.Fatal("palette command did not split editor")
			}
		})
	}
}
