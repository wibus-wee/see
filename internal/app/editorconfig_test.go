package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEditorConfigParsesCommonPropertiesAndGlobs(t *testing.T) {
	root := writeTree(t, map[string]string{
		".editorconfig": strings.Join([]string{
			"\ufeffroot = true",
			"",
			"# a comment",
			"; another comment",
			"[*]",
			"indent_style = space",
			"indent_size = 4",
			"tab_width = 8",
			"max_line_length = 100",
			"",
			"[*.{go,py}]",
			"indent_size = 2",
			"",
			"[Makefile]",
			"indent_style = tab",
			"",
			"[src/**]",
			"indent_size: 3",
			"",
			"[lib/[a-c].txt]",
			"indent_size = tab",
			"",
			"[docs/{api,guide}/*.md]",
			"indent_size = 2",
			"",
			"[file{1..3}.txt]",
			"indent_size = 5",
			"",
			"[*.md]",
			"max_line_length = off",
		}, "\n"),
	})
	data, err := os.ReadFile(filepath.Join(root, ".editorconfig"))
	if err != nil {
		t.Fatal(err)
	}
	parsed := parseEditorConfig(data, newEditorConfigBudget(editorConfigOptions{}))
	if !parsed.root {
		t.Fatal("root = true was not parsed")
	}
	cases := []struct {
		path string
		want editorConfigProps
	}{
		{"main.go", editorConfigProps{indentStyle: "space", indentSize: 2, tabWidth: 8, maxLineLength: 100}},
		{"nested/thing.py", editorConfigProps{indentStyle: "space", indentSize: 2, tabWidth: 8, maxLineLength: 100}},
		{"Makefile", editorConfigProps{indentStyle: "tab", indentSize: 4, tabWidth: 8, maxLineLength: 100}},
		{"src/a/b.go", editorConfigProps{indentStyle: "space", indentSize: 3, tabWidth: 8, maxLineLength: 100}},
		{"lib/b.txt", editorConfigProps{indentStyle: "space", indentSizeTab: true, tabWidth: 8, maxLineLength: 100}},
		{"lib/z.txt", editorConfigProps{indentStyle: "space", indentSize: 4, tabWidth: 8, maxLineLength: 100}},
		{"docs/api/a.md", editorConfigProps{indentStyle: "space", indentSize: 2, tabWidth: 8, maxLineLength: -1}},
		{"docs/other/a.md", editorConfigProps{indentStyle: "space", indentSize: 4, tabWidth: 8, maxLineLength: -1}},
		{"file2.txt", editorConfigProps{indentStyle: "space", indentSize: 5, tabWidth: 8, maxLineLength: 100}},
		{"file4.txt", editorConfigProps{indentStyle: "space", indentSize: 4, tabWidth: 8, maxLineLength: 100}},
		{"notes.md", editorConfigProps{indentStyle: "space", indentSize: 4, tabWidth: 8, maxLineLength: -1}},
	}
	for _, c := range cases {
		got := parsed.propsFor(c.path, newEditorConfigBudget(editorConfigOptions{}))
		if got != c.want {
			t.Errorf("props for %q = %+v, want %+v", c.path, got, c.want)
		}
	}
}

func TestEditorConfigLookupUsesNearestWithRootAndBoundary(t *testing.T) {
	base := writeTree(t, map[string]string{
		".editorconfig":             "[*]\nindent_style = tab\nindent_size = 8\n",
		"other/x.go":                "",
		"ws/.editorconfig":          "root = true\n\n[*]\nindent_style = space\nindent_size = 4\n\n[*.md]\nindent_size = 2\n",
		"ws/pkg/.editorconfig":      "[*]\nindent_size = 3\n",
		"ws/pkg/a.go":               "",
		"ws/pkg/notes.md":           "",
		"ws/top.go":                 "",
		"ws/isolated/.editorconfig": "root = true\n",
		"ws/isolated/b.go":          "",
	})
	ws := filepath.Join(base, "ws")
	cases := []struct {
		name     string
		file     string
		boundary string
		want     editorConfigProps
	}{
		{"nearest overrides parent size", filepath.Join(ws, "pkg", "a.go"), ws, editorConfigProps{indentStyle: "space", indentSize: 3}},
		{"nearest wildcard beats parent extension match", filepath.Join(ws, "pkg", "notes.md"), ws, editorConfigProps{indentStyle: "space", indentSize: 3}},
		{"root stops upward search", filepath.Join(ws, "isolated", "b.go"), ws, editorConfigProps{}},
		{"workspace root properties apply", filepath.Join(ws, "top.go"), ws, editorConfigProps{indentStyle: "space", indentSize: 4}},
		{"boundary hides parent of workspace", filepath.Join(base, "other", "x.go"), filepath.Join(base, "other"), editorConfigProps{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := lookupEditorConfig(c.file, c.boundary, editorConfigOptions{})
			if got.props != c.want {
				t.Fatalf("lookup props = %+v, want %+v", got.props, c.want)
			}
			if got.limited {
				t.Fatal("lookup reported a limit hit for normal files")
			}
		})
	}
}

func TestEditorConfigSymlinkCannotEscapeBoundary(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "outside.editorconfig")
	if err := os.WriteFile(outside, []byte("[*]\nindent_style = tab\nindent_size = 8\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(base, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(ws, ".editorconfig")); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	got := lookupEditorConfig(filepath.Join(ws, "a.go"), ws, editorConfigOptions{})
	if got.props != (editorConfigProps{}) {
		t.Fatalf("symlinked .editorconfig escaped the boundary: %+v", got.props)
	}
}

func TestEditorConfigLimitsSkipLargeFilesAndTimeOut(t *testing.T) {
	root := writeTree(t, map[string]string{})
	huge := "[*]\nindent_style = tab\n" + strings.Repeat("# filler\n", 30000)
	if err := os.WriteFile(filepath.Join(root, ".editorconfig"), []byte(huge), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := lookupEditorConfig(filepath.Join(root, "a.go"), root, editorConfigOptions{}); got.props != (editorConfigProps{}) || !got.limited {
		t.Fatalf("oversized .editorconfig = %+v, want empty limited result", got)
	}

	root = writeTree(t, map[string]string{
		".editorconfig": "[*]\nindent_style = space\nindent_size = 2\n",
	})
	calls := 0
	now := func() time.Time {
		calls++
		return time.Unix(0, 0).Add(time.Duration(calls) * time.Millisecond)
	}
	if got := lookupEditorConfig(filepath.Join(root, "a.go"), root, editorConfigOptions{Timeout: time.Millisecond, Now: now}); got.props != (editorConfigProps{}) || !got.limited {
		t.Fatalf("timed out lookup = %+v, want empty limited result", got)
	}
}

// A slow filesystem or a descheduled worker stretches a lookup well past a
// short wall-clock instant. The default budget must still return the file's
// properties rather than silently dropping them as a timeout.
func TestEditorConfigDefaultTimeoutToleratesSlowFileLookup(t *testing.T) {
	root := writeTree(t, map[string]string{
		".editorconfig": "[*]\nindent_style = space\nindent_size = 2\n",
	})
	calls := 0
	slow := func() time.Time {
		calls++
		return time.Unix(0, 0).Add(time.Duration(calls) * 150 * time.Millisecond)
	}
	got := lookupEditorConfig(filepath.Join(root, "a.go"), root, editorConfigOptions{Now: slow})
	want := editorConfigProps{indentStyle: "space", indentSize: 2}
	if got.props != want || got.limited {
		t.Fatalf("slow lookup = %+v, want %+v without hitting a limit", got, want)
	}
}
