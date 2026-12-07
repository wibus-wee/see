package app

import (
	"bytes"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestXcodeFileSymbolCategories(t *testing.T) {
	for name, want := range map[string]string{
		"main.go": "chevron.left.forwardslash.chevron.right", "README.md": "doc.text",
		"image.png": "photo", "archive.zip": "doc.zipper", "unknown": "doc",
	} {
		if got := fileSymbolName(fileIconTheme.fileIconOf(name)); got != want {
			t.Errorf("%s uses %q, want %q", name, got, want)
		}
	}
	if fileSymbolName(fileIconTheme.folder) != "folder" || fileSymbolName(fileIconTheme.folderOpen) != "folder.fill" {
		t.Fatal("the Xcode folder icons must distinguish closed and open folders")
	}
}

func TestXcodeFileIconsFallBackToPierre(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("macOS supplies SF Symbols")
	}
	old := xcodeFileIcons
	t.Cleanup(func() { xcodeFileIcons = old })
	xcodeFileIcons = false
	view := ui.NewTester(func(c *ui.Context) {
		folderGlyph(c, true, 16)
		fileIcon(c, "main.go", 16)
	}, 40, 40)
	want := bytes.Clone(view.Image().Pix)
	menu := fileMenuIcon("lang-go", false)
	xcodeFileIcons = true
	view.Frame()
	if !bytes.Equal(view.Image().Pix, want) || fileMenuIcon("lang-go", false) != menu {
		t.Fatal("file, folder, or language menu icons did not fall back to Pierre")
	}
}

// A file's icon is its name's, else its longest extension's, without
// regard to case, else the theme's file.
func TestFileIconOf(t *testing.T) {
	th := &fileIconTheme
	for name, want := range map[string]string{
		"package.json": th.names["package.json"],
		"Dockerfile":   th.names["dockerfile"],
		"main.TS":      th.extensions["ts"],
		"README.md":    th.extensions["md"],
		"notes":        th.file,
		"archive.xyz":  th.file,
	} {
		if want == "" {
			t.Fatalf("the theme has nothing for %q", name)
		}
		if got := th.fileIconOf(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	precedence := iconTheme{file: "default", names: map[string]string{"special.d.ts": "named"}, extensions: map[string]string{"ts": "short", "d.ts": "compound"}}
	for name, want := range map[string]string{"special.d.ts": "named", "other.D.TS": "compound", "other.ts": "short", "other.unknown": "default"} {
		if got := precedence.fileIconOf(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

// Every icon the theme names parses, for either appearance.
func TestFileIconsParse(t *testing.T) {
	th := &fileIconTheme
	icons := map[string]bool{th.file: true, th.folder: true, th.folderOpen: true, th.symlink: true}
	for _, m := range []map[string]string{th.names, th.extensions, th.folders} {
		for _, icon := range m {
			icons[icon] = true
		}
	}
	for icon := range icons {
		for _, dark := range []bool{false, true} {
			key := icon
			if !dark {
				key += "_light"
			}
			if _, err := fileIconFiles.ReadFile("icons/files/" + key + ".svg"); err != nil {
				t.Errorf("no %s: %v", key, err)
				continue
			}
			fileIconSVG(icon, dark)
		}
	}
}

// A language's icon is its file's: that of one of its extensions,
// else of one of the filenames it is known by, else the theme's file.
func TestLanguageIconName(t *testing.T) {
	for name, want := range map[string]string{
		"Go":         "lang-go",
		"Python":     "lang-python",
		"Markdown":   "lang-markdown",
		"Dockerfile": "docker",
		"CMake":      fileIconTheme.file,
		"Java":       fileIconTheme.file,
		"Makefile":   fileIconTheme.file,
	} {
		lang := cmakeLanguage
		if name != "CMake" {
			lang = editor.LanguageNamed(name)
		}
		if lang == nil {
			t.Fatalf("no language %q", name)
		}
		if got := languageIconName(lang); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}
