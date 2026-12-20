package lsp

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"testing"
	"time"
)

func TestCodeActionKinds(t *testing.T) {
	f, r, w := newFake(t)
	f.caps = `{"positionEncoding":"utf-8","codeActionProvider":{"codeActionKinds":["quickfix","refactor.extract"]}}`
	c := connect(t, f, r, w, nil)
	kinds := c.CodeActionKinds()
	want := []string{"quickfix", "refactor.extract"}
	if !reflect.DeepEqual(kinds, want) {
		t.Fatalf("CodeActionKinds = %v, want %v", kinds, want)
	}
	// Mutating the returned slice must not affect the client's internal state.
	kinds[0] = "mutated"
	if !reflect.DeepEqual(c.CodeActionKinds(), want) {
		t.Fatalf("CodeActionKinds mutated: %v", c.CodeActionKinds())
	}

	f2, r2, w2 := newFake(t)
	f2.caps = `{"positionEncoding":"utf-8","codeActionProvider":true}`
	c2 := connect(t, f2, r2, w2, nil)
	if len(c2.CodeActionKinds()) != 0 {
		t.Fatalf("CodeActionKinds without kinds = %v", c2.CodeActionKinds())
	}
}

func TestWorkspaceSymbols(t *testing.T) {
	f, r, w := newFake(t)
	f.caps = `{"positionEncoding":"utf-8","workspaceSymbolProvider":true}`
	c := connect(t, f, r, w, nil)

	calls := 0
	f.navigation = func(method string, params json.RawMessage) string {
		calls++
		if method != "workspace/symbol" {
			t.Errorf("unexpected method %q", method)
		}
		var p struct {
			Query string `json:"query"`
		}
		_ = json.Unmarshal(params, &p)
		if p.Query != "Foo" {
			t.Errorf("query = %q, want Foo", p.Query)
		}
		if calls == 1 {
			return `[
				{"name":"Foo","location":{"uri":"file:///w/a.go","range":{"start":{"line":1,"character":0},"end":{"line":1,"character":3}}}},
				{"name":"NoURI","location":{"uri":""}}
			]`
		}
		return "ERROR"
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	syms, err := c.WorkspaceSymbols(ctx, "Foo")
	if err != nil {
		t.Fatal(err)
	}
	if len(syms) != 1 || syms[0].Name != "Foo" || syms[0].Location.URI != "file:///w/a.go" {
		t.Fatalf("symbols = %+v", syms)
	}
	if _, err := c.WorkspaceSymbols(ctx, "Foo"); err == nil {
		t.Fatal("expected error from failing workspace/symbol")
	}
}

func TestDidChangeWatchedFiles(t *testing.T) {
	f, r, w := newFake(t)
	gotCh := make(chan json.RawMessage, 1)
	f.watchedFiles = func(params json.RawMessage) {
		gotCh <- params
	}
	c := connect(t, f, r, w, nil)

	changes := []FileChange{
		{URI: "file:///w/a.go", Type: FileCreated},
		{URI: "file:///w/b.go", Type: FileChanged},
	}
	if err := c.DidChangeWatchedFiles(changes); err != nil {
		t.Fatal(err)
	}

	select {
	case raw := <-gotCh:
		var p struct {
			Changes []FileChange `json:"changes"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(p.Changes, changes) {
			t.Fatalf("changes = %+v, want %+v", p.Changes, changes)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("didChangeWatchedFiles notification not received")
	}
}

func TestPullDiagnostics(t *testing.T) {
	t.Run("unsupported returns nil without RPC", func(t *testing.T) {
		f, r, w := newFake(t)
		f.caps = `{"positionEncoding":"utf-8"}`
		c := connect(t, f, r, w, nil)

		items, full, err := c.Diagnostics(t.Context(), "file:///w/a.go")
		if err != nil || full || items != nil {
			t.Fatalf("Diagnostics unsupported = %+v, %v, %v", items, full, err)
		}
	})

	t.Run("full unchanged and error responses", func(t *testing.T) {
		f, r, w := newFake(t)
		f.caps = `{"positionEncoding":"utf-8","diagnosticProvider":{"interFileDependencies":false,"workspaceDiagnostics":false}}`
		c := connect(t, f, r, w, nil)

		calls := 0
		f.navigation = func(method string, params json.RawMessage) string {
			calls++
			if method != "textDocument/diagnostic" {
				t.Errorf("unexpected method %q", method)
			}
			switch calls {
			case 1:
				return `{"kind":"full","items":[{"message":"unused","severity":2,"source":"gopls"}]}`
			case 2:
				return `{"kind":"unchanged"}`
			default:
				return "ERROR"
			}
		}

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		items, full, err := c.Diagnostics(ctx, "file:///w/a.go")
		if err != nil || !full || len(items) != 1 || items[0].Message != "unused" {
			t.Fatalf("full diagnostics = %+v, %v, %v", items, full, err)
		}
		items, full, err = c.Diagnostics(ctx, "file:///w/a.go")
		if err != nil || full || len(items) != 0 {
			t.Fatalf("unchanged diagnostics = %+v, %v, %v", items, full, err)
		}
		if _, _, err := c.Diagnostics(ctx, "file:///w/a.go"); err == nil {
			t.Fatal("expected error from failing textDocument/diagnostic")
		}
	})
}

func TestResolveCodeAction(t *testing.T) {
	f, r, w := newFake(t)
	f.caps = `{"positionEncoding":"utf-8","codeActionProvider":{"resolveProvider":true}}`
	c := connect(t, f, r, w, nil)

	calls := 0
	f.navigation = func(method string, params json.RawMessage) string {
		calls++
		if method != "codeAction/resolve" {
			t.Errorf("unexpected method %q", method)
		}
		switch calls {
		case 1:
			// Server fills Edit only; original Command must be preserved.
			return `{"title":"Lazy","edit":{"changes":{"file:///w/a.go":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":1}},"newText":"x"}]}}}`
		case 2:
			// Server fills Command only; original Edit must be preserved.
			return `{"title":"Lazy2","command":{"title":"Run","command":"gopls.run"}}`
		default:
			return "ERROR"
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	origCmd := &Command{Title: "Keep", Command: "keep.cmd"}
	resolved, err := c.ResolveCodeAction(ctx, CodeAction{Title: "Lazy", Command: origCmd, Data: json.RawMessage(`{"id":1}`)})
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Edit == nil || len(resolved.Edit.Changes["file:///w/a.go"]) != 1 {
		t.Fatalf("resolved edit missing: %+v", resolved)
	}
	if resolved.Command == nil || resolved.Command.Command != "keep.cmd" {
		t.Fatalf("original command not preserved: %+v", resolved.Command)
	}

	origEdit := &WorkspaceEdit{Changes: map[string][]TextEdit{"file:///w/b.go": {{NewText: "y"}}}}
	resolved2, err := c.ResolveCodeAction(ctx, CodeAction{Title: "Lazy2", Edit: origEdit})
	if err != nil {
		t.Fatal(err)
	}
	if resolved2.Command == nil || resolved2.Command.Command != "gopls.run" {
		t.Fatalf("resolved command missing: %+v", resolved2)
	}
	if resolved2.Edit == nil || len(resolved2.Edit.Changes["file:///w/b.go"]) != 1 {
		t.Fatalf("original edit not preserved: %+v", resolved2.Edit)
	}

	if _, err := c.ResolveCodeAction(ctx, CodeAction{Title: "Fail"}); err == nil {
		t.Fatal("expected error from failing codeAction/resolve")
	}
}

func TestReferences(t *testing.T) {
	f, r, w := newFake(t)
	f.caps = `{"positionEncoding":"utf-8","referencesProvider":true}`
	c := connect(t, f, r, w, nil)

	calls := 0
	f.navigation = func(method string, params json.RawMessage) string {
		calls++
		if method != "textDocument/references" {
			t.Errorf("unexpected method %q", method)
		}
		var p struct {
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
			Position Position `json:"position"`
			Context  struct {
				IncludeDeclaration bool `json:"includeDeclaration"`
			} `json:"context"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			t.Errorf("bad params: %v", err)
		}
		if p.TextDocument.URI != "file:///w/a.go" || p.Position != (Position{Line: 2, Character: 4}) || p.Context.IncludeDeclaration {
			t.Errorf("unexpected references params: %s", params)
		}
		switch calls {
		case 1:
			return `[{"uri":"file:///w/b.go","range":{"start":{"line":3,"character":1},"end":{"line":3,"character":5}}}]`
		case 2:
			return `null`
		default:
			return "ERROR"
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	locs, err := c.References(ctx, "file:///w/a.go", Position{Line: 2, Character: 4})
	if err != nil {
		t.Fatal(err)
	}
	if len(locs) != 1 || locs[0].URI != "file:///w/b.go" || locs[0].Range.Start.Line != 3 {
		t.Fatalf("locs = %+v", locs)
	}
	locs, err = c.References(ctx, "file:///w/a.go", Position{Line: 2, Character: 4})
	if err != nil || len(locs) != 0 {
		t.Fatalf("null locs = %+v, %v", locs, err)
	}
	if _, err := c.References(ctx, "file:///w/a.go", Position{Line: 2, Character: 4}); err == nil {
		t.Fatal("expected error from failing textDocument/references")
	}
}

func TestWorkspaceEditHelpers(t *testing.T) {
	edit := &WorkspaceEdit{
		Changes: map[string][]TextEdit{
			"file:///w/a.go": {{Range: Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 0, Character: 1}}, NewText: "A"}},
			"":               {{NewText: "ignored"}},
		},
		DocumentChanges: []json.RawMessage{
			json.RawMessage(`{"textDocument":{"uri":"file:///w/a.go","version":1},"edits":[{"range":{"start":{"line":1,"character":0},"end":{"line":1,"character":1}},"newText":"A2"},"not-an-edit"]}`),
			json.RawMessage(`{"textDocument":{"uri":"file:///w/b.go","version":2},"edits":[{"range":{"start":{"line":2,"character":0},"end":{"line":2,"character":2}},"newText":"B"}]}`),
			json.RawMessage(`{"kind":"create","uri":"file:///w/new.go"}`),
			json.RawMessage(`{"kind":"rename","oldUri":"file:///w/old.go","newUri":"file:///w/renamed.go"}`),
			json.RawMessage(`{"kind":"delete","uri":"file:///w/gone.go"}`),
			json.RawMessage(`{"kind":"unknown","uri":"file:///w/other.go"}`),
			json.RawMessage(`{invalid`),
		},
	}

	uris := edit.EditURIs()
	sort.Strings(uris)
	wantURIs := []string{"file:///w/a.go", "file:///w/b.go"}
	if !reflect.DeepEqual(uris, wantURIs) {
		t.Fatalf("EditURIs = %v, want %v", uris, wantURIs)
	}

	if got := edit.ResourceChanges(); got != 3 {
		t.Fatalf("ResourceChanges = %d, want 3", got)
	}

	aEdits := edit.EditsFor("file:///w/a.go")
	if len(aEdits) != 2 || aEdits[0].NewText != "A" || aEdits[1].NewText != "A2" {
		t.Fatalf("EditsFor(a.go) = %+v", aEdits)
	}
	bEdits := edit.EditsFor("file:///w/b.go")
	if len(bEdits) != 1 || bEdits[0].NewText != "B" {
		t.Fatalf("EditsFor(b.go) = %+v", bEdits)
	}
	if len(edit.EditsFor("file:///w/none.go")) != 0 {
		t.Fatalf("EditsFor(none.go) expected empty")
	}
}

func TestPrepareRenameResultEmpty(t *testing.T) {
	var nilRes *PrepareRenameResult
	if !nilRes.Empty() {
		t.Fatal("nil PrepareRenameResult should be Empty")
	}
	if !(&PrepareRenameResult{Placeholder: "only"}).Empty() {
		t.Fatal("zero range without defaultBehavior should be Empty")
	}
	if (&PrepareRenameResult{DefaultBehavior: true}).Empty() {
		t.Fatal("defaultBehavior=true should not be Empty")
	}
	if (&PrepareRenameResult{Range: Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 0, Character: 3}}}).Empty() {
		t.Fatal("non-zero range should not be Empty")
	}
}
