package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/uri"
)

func TestOpenTermLinkFileURI(t *testing.T) {
	root := writeTree(t, map[string]string{
		"docs/my note.md": "# Top\n\nline three\n\n## Next Step\n\nbody\n",
		"main.go":         "package main\n\nfunc main() {\n\tprintln(123)\n}\n",
	})
	h := newHarness(t, root)
	h.a.term = termPanel{open: true, view: panelTerminal, maximized: true}

	notePath := filepath.Join(root, "docs", "my note.md")
	noteURI := uri.FromPath(notePath)
	if !h.a.openTermLink(nil, noteURI) {
		t.Fatalf("openTermLink(%q) = false, want true", noteURI)
	}
	if h.a.term.maximized {
		t.Fatal("opening a file:// link from a maximized terminal left the panel maximized")
	}
	if d := h.a.docs[notePath]; d == nil || !d.focusOnLoad {
		t.Fatalf("opening an unloaded file:// link did not mark focusOnLoad: %+v", d)
	}
	h.settle(func() bool {
		return h.a.focus.eds[notePath] != nil && h.a.activeEditor() == h.a.focus.eds[notePath]
	})
	if h.a.docs[notePath].focusOnLoad {
		t.Fatal("focusOnLoad was not consumed once the editor loaded")
	}
	if got := h.tt.OpenedURLs(); len(got) != 0 {
		t.Fatalf("local file:// link also called OpenURL: %v", got)
	}

	// file://localhost/... with a Markdown heading fragment jumps to that heading.
	localHostURI := strings.Replace(noteURI, "file://", "file://localhost", 1) + "#next-step"
	if !h.a.openTermLink(nil, localHostURI) {
		t.Fatalf("openTermLink(%q) = false, want true", localHostURI)
	}
	if h.a.focusEditor != h.a.activeEditor() {
		t.Fatal("opening an already-loaded file:// link did not request editor focus")
	}
	h.tt.Frame()
	if got := h.a.focus.eds[notePath].CursorPos(); got.Line != 4 {
		t.Fatalf("markdown heading cursor = %+v, want line 4", got)
	}
}

func TestOpenTermLinkFileURILineAndColumn(t *testing.T) {
	root := writeTree(t, map[string]string{
		"main.go": "package main\n\nfunc main() {\n\tprintln(123)\n}\n",
	})
	mainPath := filepath.Join(root, "main.go")
	mainURI := uri.FromPath(mainPath)

	cases := []struct {
		name string
		link string
		want editor.Pos
	}{
		{"hash L line", mainURI + "#L4", editor.Pos{Line: 3, Col: 0}},
		{"hash L line:col", mainURI + "#L4:5", editor.Pos{Line: 3, Col: 4}},
		{"hash L lineCcol", mainURI + "#L4C5", editor.Pos{Line: 3, Col: 4}},
		{"colon line:col", mainURI + ":4:5", editor.Pos{Line: 3, Col: 4}},
		{"plain path line:col", "main.go:4:5", editor.Pos{Line: 3, Col: 4}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, root)
			if !h.a.openTermLink(nil, tc.link) {
				t.Fatalf("openTermLink(%q) = false, want true", tc.link)
			}
			h.settle(func() bool {
				return h.a.focus.eds[mainPath] != nil && !h.a.docs[mainPath].loading
			})
			h.tt.Frame()
			if got := h.a.focus.eds[mainPath].CursorPos(); got != tc.want {
				t.Fatalf("cursor = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestOpenTermLinkLeavesExternalDirAndMissing(t *testing.T) {
	root := writeTree(t, map[string]string{
		"sub/a.txt": "hi\n",
	})
	h := newHarness(t, root)

	dirURI := uri.FromPath(filepath.Join(root, "sub"))
	missingURI := uri.FromPath(filepath.Join(root, "missing.txt"))
	cases := []string{
		"https://example.com/docs",
		"http://localhost:8080",
		"mailto:test@example.com",
		dirURI,
		missingURI,
		"missing.txt",
		"file://otherhost/share/x",
		"file:////host/share/x",
		"file://localhost//host/share/x",
		"file:///%2F%2Fhost/share/x",
		"file://localhost/%2F%2Fhost/share/x",
		"file:///%5C%5Chost/share/x",
		"file://localhost/%5C%5Chost/share/x",
	}
	for _, link := range cases {
		if h.a.openTermLink(nil, link) {
			t.Errorf("openTermLink(%q) = true, want false", link)
		}
	}
	if len(h.a.docs) != 0 {
		t.Fatalf("rejected links opened docs: %+v", h.a.docs)
	}
}

func TestOpenTermLinkLineRange(t *testing.T) {
	root := writeTree(t, map[string]string{"note.md": "one\ntwo\nthree\nfour\n"})
	path := filepath.Join(root, "note.md")
	url := uri.FromPath(path)
	h := newHarness(t, root)
	for _, link := range []string{"note.md:2-3", "note.md#L2-L3", url + ":2-3", url + "#L2-L3"} {
		t.Run(link, func(t *testing.T) {
			if !h.a.openTermLink(nil, link) {
				t.Fatalf("openTermLink(%q) = false, want true", link)
			}
			h.settle(func() bool { return h.a.focus.eds[path] != nil })
			st := h.a.focus.eds[path]
			if got := st.CursorPos(); got != (editor.Pos{Line: 1}) {
				t.Fatalf("cursor = %v, want first line of range", got)
			}
			if got := st.SelectedText(); got != "two\nthree" {
				t.Fatalf("selection = %q, want both lines", got)
			}
			st.GoTo(editor.Pos{})
		})
	}
}
