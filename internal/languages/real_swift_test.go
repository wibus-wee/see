package languages

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/langserver"
	"see/internal/lsp"
	"see/internal/uri"
)

func TestRealSourceKit(t *testing.T) {
	if os.Getenv("SEE_SOURCEKIT_LSP") == "" {
		t.Skip("set SEE_SOURCEKIT_LSP to the path of sourcekit-lsp")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "main.swift")
	text := "func answer() -> Int {\n  let value = 42\n  return value\n}\nlet broken =\n"
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	doc := uri.FromPath(path)
	reported := make(chan struct{}, 1)
	onDiagnostics := func(_ *langserver.Server, report langserver.DiagnosticReport) {
		if report.URI == doc {
			for _, d := range report.Items {
				if d.Severity == 1 && d.Range.Start.Line >= 4 {
					select {
					case reported <- struct{}{}:
					default:
					}
					return
				}
			}
		}
	}
	server := NewSwiftServer(root, []lsp.WorkspaceFolder{{URI: uri.FromPath(root), Name: "Swift"}}, nil, onDiagnostics, nil)
	defer server.StopWait(5 * time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := server.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Sync(ctx, c, doc, editor.NewBuffer(text).Snapshot()); err != nil {
		t.Fatal(err)
	}
	locations, err := c.Definition(ctx, doc, lsp.Position{Line: 2, Character: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(locations) != 1 || locations[0].URI != doc || locations[0].Range.Start.Line != 1 {
		t.Fatalf("definition of value = %+v, want declaration on second line of main.swift", locations)
	}
	select {
	case <-reported:
	case <-ctx.Done():
		t.Fatal("no error diagnostic for incomplete declaration")
	}
}
