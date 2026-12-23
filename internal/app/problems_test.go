package app

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"see/internal/langserver"
	"see/internal/languages"
	"see/internal/lsp"
)

func TestProblemsNavigatorFiltersAndNavigates(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "first\nsecond\nthird", "b.txt": "one\ntwo\nthree"}))
	h.a.cfg.Trust(h.a.root)
	a := h.open("a.txt")
	b := h.open("b.txt")
	a.diagnosticVersion = a.buf.Version()
	a.diagnostics = []editor.Diagnostic{{Start: 13, End: 15, Message: "Later error", Source: "checker"}, {Start: 6, End: 8, Severity: editor.SeverityWarning, Message: "Earlier warning", Source: "lint"}}
	b.diagnosticVersion = b.buf.Version()
	b.diagnostics = []editor.Diagnostic{{Start: 4, End: 7, Message: "Other file error", Source: "checker"}}
	origin := h.a.activeEditor()
	origin.Select(1, 1)
	h.tt.Frame()
	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyM)
	h.settle(func() bool { return h.a.problems.started && h.a.problems.starting == 0 })
	if h.a.navigator.Get() != navProblems || h.a.sidebarOff.Get() {
		t.Fatal("shortcut did not show Problems")
	}
	for _, text := range []string{"Earlier warning", "Later error", "Other file error", "a.txt:2:1", "lint"} {
		if !h.tt.HasText(text) {
			t.Fatalf("missing %q in %q", text, h.tt.Texts())
		}
	}
	rows := h.a.problemLocations()
	if len(rows) != 3 || rows[0].path != a.path || rows[0].diagnostic.Message != "Earlier warning" {
		t.Fatalf("source ordering: %+v", rows)
	}
	// Export only when explicitly requested by the verification runner.
	if output := os.Getenv("SEE_PROBLEMS_SCREENSHOT"); output != "" {
		f, err := os.Create(output)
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
	if err := h.tt.Click("Filter Problems"); err != nil {
		t.Fatal(err)
	}
	h.tt.Type("earlier")
	h.tt.Frame()
	if h.tt.HasText("Later error") || !h.tt.HasText("Earlier warning") {
		t.Fatalf("message filtering: %q", h.tt.Texts())
	}
	// A click previews the diagnostic: the cursor goes to it, a jump Go
	// Back undoes, and the keyboard stays on the rows so Enter activates
	// the one chosen.
	label := "Warning: Earlier warning — a.txt:2:1"
	if err := h.tt.Click(label); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if h.a.activePath() != a.path || h.a.activeEditor().Cursor() != 6 {
		t.Fatal("problem did not navigate")
	}
	h.a.goBack()
	if h.a.activePath() != b.path || h.a.activeEditor().Cursor() != 1 {
		t.Fatal("Go Back did not restore origin")
	}
	h.a.problems.setQuery("CHECKER")
	h.tt.Frame()
	if len(h.a.problemLocations()) != 2 {
		t.Fatal("source filtering failed")
	}
	h.a.problems.setQuery("b.txt")
	if got := h.a.problemLocations(); len(got) != 1 || got[0].path != b.path {
		t.Fatal("path filtering failed")
	}
	h.a.problems.setQuery("no such problem")
	h.tt.Frame()
	if !h.tt.HasText("No matching problems") {
		t.Fatal("missing filtered empty state")
	}
	h.a.problems.setQuery("")
	old := rows[0]
	current := rows[2]
	b.diagnostics = nil
	h.a.openProblem(current)
	if h.a.activePath() != b.path || h.a.activeEditor().Cursor() != 1 {
		t.Fatal("withdrawn diagnostic navigated")
	}
	b.diagnostics = []editor.Diagnostic{current.diagnostic}
	a.buf.Set("new text")
	h.a.openProblem(old)
	if h.a.activePath() != b.path {
		t.Fatal("stale problem navigated")
	}
	h.tt.Frame()
	if h.tt.HasText("Earlier warning") || h.tt.HasText("Later error") {
		t.Fatal("stale problems stayed visible")
	}
	b.diagnostics = nil
	h.a.problems.refreshView()
	h.tt.Frame()
	if !h.tt.HasText("No problems reported") {
		t.Fatal("missing empty state")
	}
}

func TestProblemsNavigatorGroupsByFileAndFolds(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"docs/one.txt": "aaa\nbbb\nccc",
		"docs/two.txt": "ddd\neee\nfff",
	}))
	one := h.open("docs/one.txt")
	two := h.open("docs/two.txt")
	one.diagnosticVersion = one.buf.Version()
	one.diagnostics = []editor.Diagnostic{
		{Start: 8, End: 10, Severity: editor.SeverityInfo, Message: "Second file note", Source: "lint"},
		{Start: 0, End: 2, Message: "First file error", Source: "lint"},
	}
	two.diagnosticVersion = two.buf.Version()
	two.diagnostics = []editor.Diagnostic{{Start: 0, End: 1, Severity: editor.SeverityWarning, Message: "Other file warning", Source: "lint"}}
	h.a.showProblems()
	h.tt.Frame()

	// Files are Xcode's group rows: the name, its folder and the count.
	if !h.tt.HasText("one.txt") || !h.tt.HasText("two.txt") || !h.tt.HasText("docs") {
		t.Fatalf("missing file group rows in %q", h.tt.Texts())
	}
	if !h.tt.HasText("First file error") || !h.tt.HasText("Second file note") || !h.tt.HasText("Other file warning") {
		t.Fatalf("missing grouped diagnostics in %q", h.tt.Texts())
	}
	// A file's diagnostics are in line order, not severity or discovery order.
	groups := problemGroupsByFile(h.a.problemLocations())
	items := groups.items[one.path]
	if len(groups.files) != 2 || len(items) != 2 || items[0].diagnostic.Message != "First file error" || items[1].diagnostic.Message != "Second file note" {
		t.Fatalf("grouping or ordering: %+v", groups.items)
	}
	oneKey := problemKey{path: one.path, item: -1}
	if !h.a.problems.expanded.Has(oneKey) {
		t.Fatal("a file with problems did not start open")
	}

	// Clicking the file's row folds it, keeping the other file's rows.
	if err := h.tt.Click("one.txt — docs"); err != nil {
		t.Fatalf("file row click: %v in %q", err, h.tt.Texts())
	}
	h.tt.Frame()
	if h.tt.HasText("First file error") || h.tt.HasText("Second file note") || !h.tt.HasText("Other file warning") {
		t.Fatalf("folded file kept its rows in %q", h.tt.Texts())
	}
	if h.a.problems.expanded.Has(oneKey) {
		t.Fatal("the file stayed open after its row was clicked")
	}
	// Filtering keeps the grouping: only the matching file's rows show.
	h.a.problems.setQuery("other file")
	h.tt.Frame()
	if groups := problemGroupsByFile(h.a.problemLocations()); len(groups.files) != 1 || groups.files[0] != two.path {
		t.Fatalf("filtering broke the grouping: %+v", groups.files)
	}
	if !h.tt.HasText("two.txt") || !h.tt.HasText("Other file warning") || h.tt.HasText("First file error") {
		t.Fatalf("filtered grouping in %q", h.tt.Texts())
	}
	h.a.problems.setQuery("")
	h.tt.Frame()
	// Reopening through the header, then clicking the diagnostic, navigates.
	h.tt.Advance(time.Second) // the fold's click counts against a double click
	if err := h.tt.Click("one.txt — docs"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if !h.tt.HasText("First file error") {
		t.Fatalf("unfolded file lost its rows in %q", h.tt.Texts())
	}
	h.open("docs/two.txt")
	if err := h.tt.Click("Error: First file error — docs/one.txt:1:1"); err != nil {
		t.Fatalf("diagnostic click: %v in %q", err, h.tt.Texts())
	}
	h.tt.Frame()
	if h.a.activePath() != one.path {
		t.Fatal("the diagnostic row did not navigate")
	}
}

func TestProjectProblemsUseOnlyCurrentReports(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"nested/unopened.go": "package example\nvar _ = \"🎉\"; var _ = wrong\n"}))
	h.a.showProblems()
	h.tt.Frame()
	if h.a.lsp.Current() != nil || h.a.problems.started || !h.tt.HasText("Trust this folder to run language servers.") {
		t.Fatal("Problems must not start a server before trust")
	}
	h.a.trust()
	h.settle(func() bool { return h.a.lsp.Current() != nil })
	path := filepath.Join(h.a.root, "nested", "unopened.go")
	pos := lsp.Position{Line: 1, Character: 22}
	report := h.a.diagnosticsHandler(h.a.gen)
	send := func(path string, items []lsp.Diagnostic) {
		report(h.a.lsp, langserver.DiagnosticReport{Client: h.fc, URI: uriOf(path), Items: items})
	}
	items := []lsp.Diagnostic{{Range: lsp.Range{Start: pos, End: pos}, Message: "Workspace error", Source: "checker"}}
	send(filepath.Join(t.TempDir(), "outside.go"), items)
	send(path, items)
	h.settle(func() bool { return h.tt.HasText("Workspace error") || len(h.a.problemLocations()) > 0 })
	rows := h.a.problemLocations()
	if len(rows) != 1 || rows[0].path != path || h.a.docs[path] != nil {
		t.Fatalf("expected a single unopened-file problem: %+v", rows)
	}
	// Clicking the diagnostic of an unopened file opens it at its position.
	h.tt.Frame()
	if err := h.tt.Click("Error: Workspace error — nested/unopened.go:2:23"); err != nil {
		t.Fatalf("clicking the diagnostic of an unopened file: %v: %q", err, h.tt.Texts())
	}
	h.tt.Frame()
	if h.a.docs[path] == nil || h.a.activePath() != path {
		t.Fatal("clicking an unopened file's diagnostic did not open it")
	}
	h.a.closeDoc(path)
	h.settle(func() bool { return h.a.docs[path] == nil })
	send(path, nil)
	h.settle(func() bool { return len(h.a.problemLocations()) == 0 })
	h.a.openProblem(rows[0])
	if h.a.docs[path] != nil {
		t.Fatal("a withdrawn disk report opened an editor")
	}
	send(path, items)
	h.settle(func() bool { return len(h.a.problemLocations()) == 1 })
	h.a.removed(filepath.Dir(path))
	if len(h.a.problemLocations()) != 0 {
		t.Fatal("a removed directory retained diagnostics")
	}
}

func TestRealGoplsProjectProblemsWithoutOpenFiles(t *testing.T) {
	if os.Getenv("SEE_GOPLS") == "" {
		t.Skip("set SEE_GOPLS to the path of gopls")
	}
	const source = "package checker\nvar _ = \"🎉\"; var _ = missingIdentifier\n"
	root := writeTree(t, map[string]string{
		"go.mod":           "module example.com/project\n\ngo 1.21\n",
		"checker/check.go": source,
	})
	h := newHarness(t, "")
	h.a.startLSP = languages.StartGopls
	h.a.cfg.Trust(root)
	h.a.openWorkspace(root)
	defer h.a.lsp.StopWait(5 * time.Second)
	h.tt.Frame()
	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyM)
	path := filepath.Join(root, "checker", "check.go")
	h.settle(func() bool {
		for _, row := range h.a.problemLocations() {
			if row.path == path && strings.Contains(row.diagnostic.Message, "undefined: missingIdentifier") {
				return true
			}
		}
		return false
	})
	if !h.tt.HasText("undefined: missingIdentifier") || len(h.a.docs) != 0 {
		t.Fatal("expected the diagnostic in Problems before opening any editor tab")
	}
	changed := strings.Replace(source, "missingIdentifier", "anotherMissing", 1)
	if err := os.WriteFile(path, []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	h.a.applyEvents([]mygo.FileEvent{{Op: mygo.FileWrite, Path: "checker/check.go"}})
	h.settle(func() bool {
		rows := h.a.problemLocations()
		return len(rows) == 1 && strings.Contains(rows[0].diagnostic.Message, "undefined: anotherMissing")
	})
	if h.a.docs[path] != nil {
		t.Fatal("refreshing diagnostics reopened the editor")
	}
	h.a.openProblem(h.a.problemLocations()[0])
	h.settle(func() bool { return h.a.activeEditor() != nil })
	if h.a.activePath() != path || h.a.activeEditor().Cursor() != strings.Index(changed, "anotherMissing") {
		t.Fatalf("jump at %s:%+v", h.a.activePath(), h.a.activeEditor().CursorPos())
	}
	h.a.closeDoc(path)
	changed = strings.Replace(changed, "anotherMissing", "missingAfterClose", 1)
	if err := os.WriteFile(path, []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	h.a.applyEvents([]mygo.FileEvent{{Op: mygo.FileWrite, Path: "checker/check.go"}})
	h.settle(func() bool {
		rows := h.a.problemLocations()
		return len(rows) == 1 && strings.Contains(rows[0].diagnostic.Message, "undefined: missingAfterClose")
	})
	if h.a.docs[path] != nil {
		t.Fatal("diagnostics reopened the closed document")
	}
}

func TestProblemsOutsideWorkspaceAndClosedDocuments(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "hello"}))
	d := h.open("a.txt")
	d.diagnosticVersion = d.buf.Version()
	d.diagnostics = []editor.Diagnostic{{Start: 0, Message: "Visible"}}
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	h.a.userOpen(outside)
	other := h.a.docs[outside]
	h.settle(func() bool { return !other.loading })
	other.diagnosticVersion = other.buf.Version()
	other.diagnostics = []editor.Diagnostic{{Message: "Outside"}}
	if got := h.a.problemLocations(); len(got) != 1 || strings.Contains(got[0].diagnostic.Message, "Outside") {
		t.Fatal("included non-workspace diagnostics")
	}
	h.a.closeDoc(d.path)
	if got := h.a.problemLocations(); len(got) != 0 {
		t.Fatal("included closed document")
	}
}

func TestProjectProblemsStartSwiftForUnopenedFile(t *testing.T) {
	t.Setenv("SEE_SOURCEKIT_LSP", filepath.Join(t.TempDir(), "missing"))
	h := newHarness(t, writeTree(t, map[string]string{"Sources/Main.swift": ""}))
	h.a.showProblems()
	if state, _ := h.a.swiftLSP.Status(); state != langserver.Off || h.a.problems.started {
		t.Fatal("Problems scanned an untrusted Swift workspace")
	}
	h.a.trust()
	h.settle(func() bool { return h.a.swiftErr != nil })
}

func TestProblemsAutoExpandsNewDiagnosticFilesOnPublication(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"a.go": "package a\nvar x = bad1\n",
		"b.go": "package a\nvar y = bad2\n",
	}))
	aDoc := h.open("a.go")
	h.a.showProblems()
	h.a.trust()
	h.tt.Frame()
	h.settle(func() bool { return h.a.problems.started && h.a.problems.starting == 0 && h.a.lsp.Current() != nil })
	if !h.tt.HasText("No problems reported") {
		t.Fatalf("expected empty problems view before diagnostics, got %q", h.tt.Texts())
	}

	report := h.a.diagnosticsHandler(h.a.gen)
	snap := aDoc.buf.Snapshot()
	pos := lsp.Position{Line: 1, Character: 8}
	report(h.a.lsp, langserver.DiagnosticReport{
		Client: h.fc,
		URI:    uriOf(aDoc.path),
		Buffer: &snap,
		Items:  []lsp.Diagnostic{{Range: lsp.Range{Start: pos, End: pos}, Message: "undefined: bad1", Source: "compiler"}},
	})
	h.settle(func() bool { return len(h.a.problemLocations()) == 1 })
	if !h.tt.HasText("undefined: bad1") {
		t.Fatalf("published open-document diagnostic did not render without OnFrame: %q", h.tt.Texts())
	}
	aKey := problemKey{path: aDoc.path, item: -1}
	if !h.a.problems.expanded.Has(aKey) {
		t.Fatal("newly published open-document problem file did not auto-expand")
	}

	// Collapsing a.go must stick when another file publishes diagnostics.
	h.a.problems.expanded.Delete(aKey)
	h.tt.Frame()
	if h.tt.HasText("undefined: bad1") {
		t.Fatalf("collapsed a.go still showed diagnostics: %q", h.tt.Texts())
	}

	bPath := filepath.Join(h.a.root, "b.go")
	report(h.a.lsp, langserver.DiagnosticReport{
		Client: h.fc,
		URI:    uriOf(bPath),
		Items:  []lsp.Diagnostic{{Range: lsp.Range{Start: pos, End: pos}, Message: "undefined: bad2", Source: "compiler"}},
	})
	h.settle(func() bool { return len(h.a.problemLocations()) == 2 })
	if !h.tt.HasText("undefined: bad2") {
		t.Fatalf("published disk diagnostic did not render without OnFrame: %q", h.tt.Texts())
	}
	bKey := problemKey{path: bPath, item: -1}
	if !h.a.problems.expanded.Has(bKey) {
		t.Fatal("newly published disk-diagnostic file did not auto-expand")
	}
	if h.a.problems.expanded.Has(aKey) || h.tt.HasText("undefined: bad1") {
		t.Fatalf("publishing diagnostics for b.go reopened collapsed a.go: %q", h.tt.Texts())
	}
}
