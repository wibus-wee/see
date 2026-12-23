package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/encoding"
	"see/internal/fileobs"
	"see/internal/localhistory"
	"see/internal/lsp"
	"see/internal/uri"
)

// codeActionHarness opens a Go file whose fake server offers actions.
func codeActionHarness(t *testing.T, actions []lsp.CodeAction) (*harness, *doc, *editor.State) {
	t.Helper()
	root := writeTree(t, map[string]string{
		"main.go": "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tx := 1\n\tfmt.Println(x)\n}\n",
	})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	h.fc.codeActions = actions
	d := h.open("main.go")
	h.settleFrames(func() bool { return h.a.lsp.Current() != nil })
	return h, d, h.a.activeEditor()
}

func TestCodeActionGroupsOrder(t *testing.T) {
	actions := []lsp.CodeAction{
		{Title: "Generate tests", Kind: "source.generate"},
		{Title: "Rename x", Kind: "refactor.rename"},
		{Title: "Fix import", Kind: "quickfix"},
		{Title: "Fix typo", Kind: "quickfix", IsPreferred: true},
		{Title: "Other", Kind: ""},
	}
	groups := codeActionGroups(actions)
	if len(groups) != 4 {
		t.Fatalf("groups: %d", len(groups))
	}
	// Quick fixes first, the preferred one leading; refactorings next;
	// source actions; what no kind matches last, in the server's order.
	if groups[0][0].Title != "Fix typo" || groups[0][1].Title != "Fix import" {
		t.Fatalf("quickfix group: %+v", groups[0])
	}
	if groups[1][0].Title != "Rename x" {
		t.Fatalf("refactor group: %+v", groups[1])
	}
	if groups[2][0].Title != "Generate tests" {
		t.Fatalf("source group: %+v", groups[2])
	}
	if groups[3][0].Title != "Other" {
		t.Fatalf("rest group: %+v", groups[3])
	}
}

func TestCodeActionsRequestAndApply(t *testing.T) {
	fix := lsp.CodeAction{
		Title: "Fix it",
		Kind:  "quickfix",
		Edit: &lsp.WorkspaceEdit{
			Changes: map[string][]lsp.TextEdit{},
		},
	}
	h, d, st := codeActionHarness(t, []lsp.CodeAction{fix})
	// The fake server learns the document's URI when it opens, so the
	// edit can name it after.
	docURI := d.uri
	fix.Edit.Changes[docURI] = []lsp.TextEdit{
		{Range: lsp.Range{Start: lsp.Position{Line: 5, Character: 1}, End: lsp.Position{Line: 5, Character: 2}}, NewText: "y"},
	}
	st.GoTo(editor.Pos{Line: 5, Col: 1})
	h.tt.Frame()
	a := h.a
	a.codeActionAt(a.focus, d, st)
	h.settle(func() bool { return a.codeActions != nil })
	if len(a.codeActions.list) != 1 || a.codeActions.list[0].Title != "Fix it" {
		t.Fatalf("actions: %+v", a.codeActions.list)
	}
	a.runCodeAction(a.codeActions, a.codeActions.list[0])
	// The open buffer holds the edit, folded into one undo step, and the
	// server heard the change.
	if got := d.buf.Snapshot().Line(5); got != "\ty := 1" {
		t.Fatalf("line 5: %q", got)
	}
	h.settle(func() bool {
		for _, s := range h.fc.calls() {
			if s == "change main.go" {
				return true
			}
		}
		return false
	})
}

func TestCodeActionsExecuteCommand(t *testing.T) {
	cmd := lsp.Command{Title: "Run it", Command: "gopls.test"}
	h, d, st := codeActionHarness(t, []lsp.CodeAction{{Title: "Run it", Kind: "quickfix", Command: &cmd}})
	st.GoTo(editor.Pos{Line: 4, Col: 1})
	h.tt.Frame()
	a := h.a
	a.codeActionAt(a.focus, d, st)
	h.settle(func() bool { return a.codeActions != nil })
	a.runCodeAction(a.codeActions, a.codeActions.list[0])
	h.settle(func() bool {
		for _, s := range h.fc.calls() {
			if s == "executeCommand gopls.test" {
				return true
			}
		}
		return false
	})
	if h.fc.lastCommand.Command != "gopls.test" {
		t.Fatalf("command: %+v", h.fc.lastCommand)
	}
}

func TestCodeActionsClosedFileEdit(t *testing.T) {
	root := writeTree(t, map[string]string{
		"a.go":    "package main\n\nvar x = 1\n",
		"b.go":    "package main\n\nvar y = 1\n",
		"main.go": "package main\n\nfunc main() {}\n",
	})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	_ = h.open("main.go")
	// An edit that names b.go, which no tab holds, goes to the file on
	// disk: the next open reads the new text.
	bURI := uri.FromPath(h.a.root + "/b.go")
	edit := &lsp.WorkspaceEdit{Changes: map[string][]lsp.TextEdit{
		bURI: {{Range: lsp.Range{Start: lsp.Position{Line: 2, Character: 4}, End: lsp.Position{Line: 2, Character: 5}}, NewText: "z"}},
	}}
	if err := h.a.applyWorkspaceEdit(edit, h.a.lsp); err != nil {
		t.Fatal(err)
	}
	got, err := readFileString(h.a.root + "/b.go")
	if err != nil {
		t.Fatal(err)
	}
	if got != "package main\n\nvar z = 1\n" {
		t.Fatalf("b.go: %q", got)
	}
	// a.go is untouched.
	got, _ = readFileString(h.a.root + "/a.go")
	if got != "package main\n\nvar x = 1\n" {
		t.Fatalf("a.go: %q", got)
	}
}

func readFileString(path string) (string, error) {
	b, err := os.ReadFile(path)
	return string(b), err
}

// A compound action must not edit a file and only then discover that its second step is unsupported.
func TestCodeActionUnsupportedStepPreservesFile(t *testing.T) {
	root := writeTree(t, map[string]string{"a.go": "package a\n"})
	h := newHarness(t, root)
	path := h.a.root + "/a.go"
	edit := &lsp.WorkspaceEdit{Changes: map[string][]lsp.TextEdit{uri.FromPath(path): {{NewText: "modified"}}}}
	h.fc.noCommands = true
	h.a.applyCodeAction(&codeActions{client: h.fc, server: h.a.lsp}, &lsp.CodeAction{Edit: edit, Command: &lsp.Command{Command: "missing"}})
	if text, err := readFileString(path); err != nil || text != "package a\n" {
		t.Fatalf("unsupported command changed file: %q %v", text, err)
	}
	edit.DocumentChanges = []json.RawMessage{json.RawMessage(`{"kind":"delete","uri":"file:///elsewhere"}`)}
	if err := h.a.applyWorkspaceEdit(edit, h.a.lsp); err == nil {
		t.Fatal("accepted unsupported delete")
	}
	if text, err := readFileString(path); err != nil || text != "package a\n" {
		t.Fatalf("unsupported delete changed file: %q %v", text, err)
	}
	edit.DocumentChanges = []json.RawMessage{json.RawMessage(`{"textDocument":{"uri":"file:///not-open","version":0},"edits":[]}`)}
	if err := h.a.applyWorkspaceEdit(edit, h.a.lsp); err == nil {
		t.Fatal("accepted unverifiable version zero")
	}
	if text, err := readFileString(path); err != nil || text != "package a\n" {
		t.Fatalf("version conflict changed file: %q %v", text, err)
	}
}

func TestShowCodeActions(t *testing.T) {
	// With no active editor, showCodeActions is a safe no-op.
	emptyRoot := writeTree(t, map[string]string{"main.go": "package main\n"})
	emptyH := newHarness(t, emptyRoot)
	emptyH.a.showCodeActions()
	if emptyH.a.codeActions != nil {
		t.Fatal("expected nil codeActions with no active editor")
	}

	// With an active editor and trusted server, showCodeActions opens the menu.
	h, _, st := codeActionHarness(t, []lsp.CodeAction{
		{Title: "Quick fix", Kind: "quickfix", Edit: &lsp.WorkspaceEdit{}},
	})
	st.GoTo(editor.Pos{Line: 5, Col: 1})
	h.tt.Frame()
	h.a.showCodeActions()
	h.settle(func() bool { return h.a.codeActions != nil })
	if len(h.a.codeActions.list) != 1 || h.a.codeActions.list[0].Title != "Quick fix" {
		t.Fatalf("showCodeActions list: %+v", h.a.codeActions.list)
	}
}

func TestResolveCodeActionSuccessAndError(t *testing.T) {
	t.Run("success applies resolved edit", func(t *testing.T) {
		lazy := lsp.CodeAction{
			Title: "Lazy fix",
			Kind:  "quickfix",
			Data:  json.RawMessage(`{"id":1}`),
		}
		h, d, st := codeActionHarness(t, []lsp.CodeAction{lazy})
		docURI := d.uri
		h.fc.resolveCodeAction = func(ctx context.Context, action lsp.CodeAction) (*lsp.CodeAction, error) {
			action.Edit = &lsp.WorkspaceEdit{
				Changes: map[string][]lsp.TextEdit{
					docURI: {{
						Range:   lsp.Range{Start: lsp.Position{Line: 5, Character: 1}, End: lsp.Position{Line: 5, Character: 2}},
						NewText: "resolvedVar",
					}},
				},
			}
			return &action, nil
		}
		st.GoTo(editor.Pos{Line: 5, Col: 1})
		h.tt.Frame()
		h.a.showCodeActions()
		h.settle(func() bool { return h.a.codeActions != nil })
		h.a.runCodeAction(h.a.codeActions, h.a.codeActions.list[0])
		h.settle(func() bool { return !h.a.finding && d.buf.Snapshot().Line(5) == "\tresolvedVar := 1" })
		if got := d.buf.Snapshot().Line(5); got != "\tresolvedVar := 1" {
			t.Fatalf("line 5 = %q, want resolved edit", got)
		}
	})

	t.Run("error clears finding and preserves buffer", func(t *testing.T) {
		lazy := lsp.CodeAction{Title: "Broken lazy fix", Kind: "quickfix"}
		h, d, st := codeActionHarness(t, []lsp.CodeAction{lazy})
		h.fc.resolveCodeAction = func(ctx context.Context, action lsp.CodeAction) (*lsp.CodeAction, error) {
			return nil, errors.New("resolve failed")
		}
		st.GoTo(editor.Pos{Line: 5, Col: 1})
		h.tt.Frame()
		h.a.showCodeActions()
		h.settle(func() bool { return h.a.codeActions != nil })
		h.a.runCodeAction(h.a.codeActions, h.a.codeActions.list[0])
		h.settle(func() bool { return !h.a.finding && h.a.navCancel == nil })
		if got := d.buf.Snapshot().Line(5); got != "\tx := 1" {
			t.Fatalf("buffer mutated on resolve error: %q", got)
		}
	})
}

func TestSeverityLSP(t *testing.T) {
	cases := []struct {
		in   editor.Severity
		want int
	}{
		{editor.SeverityError, 1},
		{editor.SeverityWarning, 2},
		{editor.SeverityInfo, 3},
		{editor.SeverityHint, 4},
		{editor.Severity(99), 1},
	}
	for _, tc := range cases {
		if got := severityLSP(tc.in); got != tc.want {
			t.Errorf("severityLSP(%v) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestLineDiagnostics(t *testing.T) {
	h, d, _ := codeActionHarness(t, []lsp.CodeAction{{Title: "Fix"}})
	snap := d.buf.Snapshot()
	line5Start := snap.Offset(editor.Pos{Line: 5, Col: 1})
	line5End := snap.Offset(editor.Pos{Line: 5, Col: 2})
	line6Start := snap.Offset(editor.Pos{Line: 6, Col: 1})
	line6End := snap.Offset(editor.Pos{Line: 6, Col: 4})

	d.diagnosticVersion = snap.Version()
	d.diagnostics = []editor.Diagnostic{
		{Start: line5Start, End: line5End, Severity: editor.SeverityWarning, Message: "unused x", Source: "gopls"},
		{Start: line6Start, End: line6End, Severity: editor.SeverityError, Message: "other line", Source: "gopls"},
		{Start: -1, End: 0, Severity: editor.SeverityInfo, Message: "out of range"},
	}

	got := h.a.lineDiagnostics(d, snap, 5)
	if len(got) != 1 {
		t.Fatalf("lineDiagnostics(5) = %+v, want 1 item", got)
	}
	if got[0].Message != "unused x" || got[0].Severity != 2 || got[0].Source != "gopls" || got[0].Range.Start.Line != 5 {
		t.Fatalf("diagnostic = %+v", got[0])
	}

	// Stale diagnosticVersion returns nil.
	d.diagnosticVersion = snap.Version() + 1
	if got := h.a.lineDiagnostics(d, snap, 5); got != nil {
		t.Fatalf("stale lineDiagnostics = %+v, want nil", got)
	}

	// File with no server returns nil.
	d.diagnosticVersion = snap.Version()
	origPath := d.path
	d.path = h.a.root + "/notes.txt"
	if got := h.a.lineDiagnostics(d, snap, 5); got != nil {
		t.Fatalf("no-server lineDiagnostics = %+v, want nil", got)
	}
	d.path = origPath
}

func TestWireApplyEdit(t *testing.T) {
	root := writeTree(t, map[string]string{
		"main.go": "package main\n\nvar x = 1\n",
	})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	// Nil server is a safe no-op.
	h.a.wireApplyEdit(nil)

	// Wire a fresh server whose fake client exposes SetApplyEditHandler.
	fc := &fakeClient{enc: lsp.UTF16}
	srv := serverOf(root, fc)
	t.Cleanup(func() { srv.StopWait(5 * time.Second) })
	h.a.wireApplyEdit(srv)

	d := h.open("main.go")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := srv.Get(ctx); err != nil {
		t.Fatal(err)
	}
	fc.mu.Lock()
	handler := fc.applyEditHandler
	fc.mu.Unlock()
	if handler == nil {
		t.Fatal("wireApplyEdit did not register SetApplyEditHandler on client")
	}

	// Server calls applyEdit from a background goroutine while the app loop pumps frames.
	validEdit := &lsp.WorkspaceEdit{
		Changes: map[string][]lsp.TextEdit{
			d.uri: {{
				Range:   lsp.Range{Start: lsp.Position{Line: 2, Character: 4}, End: lsp.Position{Line: 2, Character: 5}},
				NewText: "renamed",
			}},
		},
	}
	errCh := make(chan error, 1)
	go func() {
		errCh <- handler(validEdit)
	}()
	h.settle(func() bool { return d.buf.Snapshot().Line(2) == "var renamed = 1" })
	if err := <-errCh; err != nil {
		t.Fatalf("applyEdit returned error: %v", err)
	}

	// Invalid edit propagates error back to server goroutine.
	badEdit := &lsp.WorkspaceEdit{
		DocumentChanges: []json.RawMessage{json.RawMessage(`{"kind":"delete","uri":"file:///x"}`)},
	}
	badCh := make(chan error, 1)
	go func() {
		badCh <- handler(badEdit)
	}()
	var badErr error
	h.settle(func() bool {
		select {
		case badErr = <-badCh:
			return true
		default:
			return false
		}
	})
	if badErr == nil {
		t.Fatal("expected error for unsupported delete in applyEdit")
	}
}

func TestCodeActionStaleVersionCancelled(t *testing.T) {
	h, d, st := codeActionHarness(t, nil)
	started := make(chan struct{})
	release := make(chan struct{})
	h.fc.codeActionsFn = func(ctx context.Context, u string, r lsp.Range, ds []lsp.Diagnostic) ([]lsp.CodeAction, error) {
		close(started)
		<-release
		return []lsp.CodeAction{{Title: "Stale fix", Kind: "quickfix"}}, nil
	}

	st.GoTo(editor.Pos{Line: 5, Col: 1})
	h.tt.Frame()
	h.a.codeActionAt(h.a.focus, d, st)

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("CodeActions request did not start")
	}
	// Mutate buffer so d.buf.Version() advances while CodeActions is in flight.
	st.Insert("// edit\n")
	close(release)

	// Pump frames so the posted callback runs and discards the stale response.
	for range 10 {
		h.tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if h.a.codeActions != nil {
		t.Fatalf("stale codeActions should have been ignored, got %+v", h.a.codeActions.list)
	}
}

func TestApplyWorkspaceEditSymlinkAliasUsesOpenBuffer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}
	root := writeTree(t, map[string]string{
		"real.go": "package main\n\nvar alpha = 1\n",
	})
	realPath := filepath.Join(root, "real.go")
	linkPath := filepath.Join(root, "alias.go")
	if err := os.Symlink(realPath, linkPath); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	d := h.open("alias.go")
	origDisk, err := os.ReadFile(realPath)
	if err != nil {
		t.Fatal(err)
	}

	// Server sends edit using the real path URI while the file is open via the symlink path.
	edit := &lsp.WorkspaceEdit{
		Changes: map[string][]lsp.TextEdit{
			uri.FromPath(realPath): {{
				Range:   lsp.Range{Start: lsp.Position{Line: 2, Character: 4}, End: lsp.Position{Line: 2, Character: 9}},
				NewText: "beta",
			}},
		},
	}
	if err := h.a.applyWorkspaceEdit(edit, h.a.lsp); err != nil {
		t.Fatalf("applyWorkspaceEdit: %v", err)
	}
	if got := d.buf.Snapshot().Line(2); got != "var beta = 1" {
		t.Fatalf("open symlink buffer line 2 = %q, want %q", got, "var beta = 1")
	}
	if gotDisk, err := os.ReadFile(realPath); err != nil || !bytes.Equal(gotDisk, origDisk) {
		t.Fatalf("disk file was overwritten instead of editing open buffer: %q err=%v", gotDisk, err)
	}
}

func TestApplyWorkspaceEditPreservesNonUTF8AndCapturesLocalHistory(t *testing.T) {
	root := writeTree(t, map[string]string{
		"main.go": "package main\n",
	})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	h.a.localHistoryStore = localhistory.New(t.TempDir())
	_ = h.open("main.go")

	// Write a closed UTF-16LE (with BOM) file and a closed Windows-1252 file.
	utf16Path := filepath.Join(h.a.root, "utf16.txt")
	utf16OrigText := "café foo\n"
	var utf16Buf bytes.Buffer
	if err := encoding.EncodeStream(bytes.NewBufferString(utf16OrigText), &utf16Buf, encoding.Spec{Charset: encoding.CharsetUTF16LE, BOM: true}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(utf16Path, utf16Buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	win1252Path := filepath.Join(h.a.root, "win1252.txt")
	win1252OrigText := "café bar\n"
	var win1252Buf bytes.Buffer
	if err := encoding.EncodeStream(bytes.NewBufferString(win1252OrigText), &win1252Buf, encoding.Spec{Charset: encoding.CharsetWin1252, BOM: false}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(win1252Path, win1252Buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	edit := &lsp.WorkspaceEdit{
		Changes: map[string][]lsp.TextEdit{
			uri.FromPath(utf16Path): {{
				Range:   lsp.Range{Start: lsp.Position{Line: 0, Character: 5}, End: lsp.Position{Line: 0, Character: 8}},
				NewText: "baz",
			}},
			uri.FromPath(win1252Path): {{
				Range:   lsp.Range{Start: lsp.Position{Line: 0, Character: 5}, End: lsp.Position{Line: 0, Character: 8}},
				NewText: "qux",
			}},
		},
	}
	if err := h.a.applyWorkspaceEdit(edit, h.a.lsp); err != nil {
		t.Fatalf("applyWorkspaceEdit: %v", err)
	}

	// Verify closed files were NOT opened as tabs.
	if h.a.docs[utf16Path] != nil || h.a.docs[win1252Path] != nil {
		t.Fatal("closed files must not be opened as tabs during applyWorkspaceEdit")
	}

	// Verify UTF-16LE BOM and content.
	gotUTF16Bytes, err := os.ReadFile(utf16Path)
	if err != nil {
		t.Fatal(err)
	}
	decUTF16 := encoding.DetectAndDecode(gotUTF16Bytes, "en")
	if decUTF16.Spec.Charset != encoding.CharsetUTF16LE || !decUTF16.Spec.BOM || decUTF16.Text != "café baz\n" {
		t.Fatalf("utf16 decoded = %+v", decUTF16)
	}

	// Verify Windows-1252 encoding and content.
	gotWinBytes, err := os.ReadFile(win1252Path)
	if err != nil {
		t.Fatal(err)
	}
	decWin := encoding.DetectAndDecode(gotWinBytes, "en")
	if decWin.Spec.Charset != encoding.CharsetWin1252 || decWin.Spec.BOM || decWin.Text != "café qux\n" {
		t.Fatalf("win1252 decoded = %+v", decWin)
	}

	// Verify pre-edit Local History snapshots were recorded for both closed files.
	if snaps, err := h.a.localHistoryStore.List(utf16Path); err != nil || len(snaps) != 1 || snaps[0].Text != utf16OrigText {
		t.Fatalf("utf16 local history = %+v, err=%v", snaps, err)
	}
	if snaps, err := h.a.localHistoryStore.List(win1252Path); err != nil || len(snaps) != 1 || snaps[0].Text != win1252OrigText {
		t.Fatalf("win1252 local history = %+v, err=%v", snaps, err)
	}
}

func TestApplyWorkspaceEditRollbackOnFailure(t *testing.T) {
	t.Run("fileobs precondition mismatch rolls back prior disk writes and preserves open buffer", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"open.go":   "package main\n\nvar x = 1\n",
			"first.go":  "package main\n\nvar a = 1\n",
			"second.go": "package main\n\nvar b = 1\n",
		})
		h := newHarness(t, root)
		h.a.cfg.Trust(root)
		d := h.open("open.go")
		firstPath := filepath.Join(h.a.root, "first.go")
		secondPath := filepath.Join(h.a.root, "second.go")

		// Mutate second.go externally right before it is written, after first.go is committed.
		externalContent := "package main\n\nvar b = 999 // external\n"
		h.a.testBeforeWorkspaceWrite = func(path string) {
			if path == secondPath {
				_ = os.WriteFile(secondPath, []byte(externalContent), 0o600)
			}
		}

		edit := &lsp.WorkspaceEdit{
			Changes: map[string][]lsp.TextEdit{
				d.uri: {{
					Range:   lsp.Range{Start: lsp.Position{Line: 2, Character: 4}, End: lsp.Position{Line: 2, Character: 5}},
					NewText: "x2",
				}},
				uri.FromPath(firstPath): {{
					Range:   lsp.Range{Start: lsp.Position{Line: 2, Character: 4}, End: lsp.Position{Line: 2, Character: 5}},
					NewText: "a2",
				}},
				uri.FromPath(secondPath): {{
					Range:   lsp.Range{Start: lsp.Position{Line: 2, Character: 4}, End: lsp.Position{Line: 2, Character: 5}},
					NewText: "b2",
				}},
			},
		}

		err := h.a.applyWorkspaceEdit(edit, h.a.lsp)
		if !errors.Is(err, fileobs.ErrConditionMismatch) {
			t.Fatalf("expected fileobs.ErrConditionMismatch, got %v", err)
		}
		if got, _ := readFileString(firstPath); got != "package main\n\nvar a = 1\n" {
			t.Fatalf("first.go was not rolled back: %q", got)
		}
		if got, _ := readFileString(secondPath); got != externalContent {
			t.Fatalf("second.go lost external modification: %q", got)
		}
		if got := d.buf.Snapshot().Line(2); got != "var x = 1" {
			t.Fatalf("open.go buffer was mutated despite failure: %q", got)
		}
	})

	t.Run("write error rolls back prior disk writes and preserves open buffer", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"open.go":   "package main\n\nvar x = 1\n",
			"first.go":  "package main\n\nvar a = 1\n",
			"second.go": "package main\n\nvar b = 1\n",
		})
		h := newHarness(t, root)
		h.a.cfg.Trust(root)
		d := h.open("open.go")
		firstPath := filepath.Join(h.a.root, "first.go")
		secondPath := filepath.Join(h.a.root, "second.go")

		// Replace second.go with a directory right before its commit so atomic rename fails.
		h.a.testBeforeWorkspaceWrite = func(path string) {
			if path == secondPath {
				_ = os.Remove(secondPath)
				_ = os.Mkdir(secondPath, 0o755)
			}
		}

		edit := &lsp.WorkspaceEdit{
			Changes: map[string][]lsp.TextEdit{
				d.uri: {{
					Range:   lsp.Range{Start: lsp.Position{Line: 2, Character: 4}, End: lsp.Position{Line: 2, Character: 5}},
					NewText: "x2",
				}},
				uri.FromPath(firstPath): {{
					Range:   lsp.Range{Start: lsp.Position{Line: 2, Character: 4}, End: lsp.Position{Line: 2, Character: 5}},
					NewText: "a2",
				}},
				uri.FromPath(secondPath): {{
					Range:   lsp.Range{Start: lsp.Position{Line: 2, Character: 4}, End: lsp.Position{Line: 2, Character: 5}},
					NewText: "b2",
				}},
			},
		}

		if err := h.a.applyWorkspaceEdit(edit, h.a.lsp); err == nil {
			t.Fatal("expected write error when target became a directory")
		}
		if got, _ := readFileString(firstPath); got != "package main\n\nvar a = 1\n" {
			t.Fatalf("first.go was not rolled back: %q", got)
		}
		if got := d.buf.Snapshot().Line(2); got != "var x = 1" {
			t.Fatalf("open.go buffer was mutated despite failure: %q", got)
		}
	})
}
