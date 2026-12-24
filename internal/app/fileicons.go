package app

import (
	"bytes"
	"embed"
	"image/png"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// A file's icon is as VS Code shows it with an icon theme, as kero's:
// Pierre's (icons/files, brought in with scripts/fileicons), in their own
// colors, for the light appearance or the dark one. A file's is that of
// its name, else of its longest extension, else the theme's file; a
// folder's is the theme's folder, open or not (folderGlyph).

//go:embed icons/files/*.svg
var fileIconFiles embed.FS

// iconTheme is an icon theme's icons, by the names, extensions and
// folders they are for, lowercase (fileicons_gen.go).
type iconTheme struct {
	file, folder, folderOpen, symlink string
	names, extensions, folders        map[string]string
}

// fileIconOf is the icon of a file of the theme.
func (t *iconTheme) fileIconOf(name string) string {
	name = strings.ToLower(name)
	if icon, ok := t.names[name]; ok {
		return icon
	}
	// The longest extension first: "d.ts" before "ts".
	for i := strings.IndexByte(name, '.'); i >= 0; {
		if icon, ok := t.extensions[name[i+1:]]; ok {
			return icon
		}
		j := strings.IndexByte(name[i+1:], '.')
		if j < 0 {
			break
		}
		i += 1 + j
	}
	return t.file
}

// fileIcons are the theme's icons parsed, by name and appearance; only
// the UI thread reads and writes it.
var fileIcons = map[string]*ui.SVG{}

// fileIconSVG is an icon of the theme, for the dark appearance or the
// light one.
func fileIconSVG(icon string, dark bool) *ui.SVG {
	key := icon
	if !dark {
		key += "_light"
	}
	if svg := fileIcons[key]; svg != nil {
		return svg
	}
	b, err := fileIconFiles.ReadFile("icons/files/" + key + ".svg")
	if err != nil {
		b, err = fileIconFiles.ReadFile("icons/files/" + fileIconTheme.file + ".svg")
		if err != nil {
			panic("see: no file icon " + key)
		}
	}
	svg := ui.MustParseSVG(b)
	fileIcons[key] = svg
	return svg
}

// fileIcon draws a file's icon by its name.
func fileIcon(name string, size float32) {
	fileGlyph(fileIconTheme.fileIconOf(name), size, colors().Muted)
}

func folderGlyph(open bool, size float32) {
	icon := fileIconTheme.folder
	if open {
		icon = fileIconTheme.folderOpen
	}
	fileGlyph(icon, size, colors().Folder)
}

func fileGlyph(icon string, size float32, tint s.Color) {
	el := fileGlyphBox(icon, size, tint, func() bool { return nativeFileIcons.Peek() })
	repaintOnIconTheme(el, nativeFileIcons)
}

func fileGlyphForTheme(icon string, size float32, tint s.Color, native bool) {
	fileGlyphBox(icon, size, tint, func() bool { return native })
}

func fileGlyphBox(icon string, size float32, tint s.Color, native func() bool) ui.Element {
	return ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
		if native() {
			if img := systemSymbol(fileSymbolName(icon)); img != nil {
				paintSymbolImage(p, r, img, tint)
				return
			}
		}
		p.Image(fileIconSVG(icon, p.Theme().Dark), r, ui.Contain)
	})
}

func fileSymbolName(icon string) string {
	switch icon {
	case fileIconTheme.folder:
		return "folder"
	case fileIconTheme.folderOpen:
		return "folder.fill"
	case fileIconTheme.symlink:
		return "doc.badge.arrow.up"
	case "image-duo", "svg-2":
		return "photo"
	case "file-zip-duo":
		return "doc.zipper"
	case "file-table-duo":
		return "tablecells"
	case "font":
		return "textformat"
	case "file-text-duo", "lang-markdown", "claude":
		return "doc.text"
	case "bash-duo":
		return "terminal"
	case "braces", "yml", "docker", "git", "vscode":
		return "gearshape"
	case "npm", "bun-duo":
		return "shippingbox"
	case fileIconTheme.file:
		return "doc"
	default:
		return "chevron.left.forwardslash.chevron.right"
	}
}

// languageIconName is the file icon the language menu shows by a
// language: that of a file of one of its extensions, else of one of
// the filenames it is known by, else the theme's file.
func languageIconName(lang *editor.Language) string {
	for _, ext := range lang.Extensions {
		if icon := fileIconTheme.fileIconOf("file" + ext); icon != fileIconTheme.file {
			return icon
		}
	}
	for _, name := range lang.Filenames {
		if icon, ok := fileIconTheme.names[strings.ToLower(name)]; ok {
			return icon
		}
	}
	return fileIconTheme.file
}

// menuIcons are the menu icons made of the theme's SVGs, by icon and
// appearance; only the UI thread reads and writes it, as fileIcons.
// mygo.NewMenuIconSVG rasterizes, so each is made once, not as menus
// build.
var menuIcons = map[string]*mygo.MenuIcon{}
var symbolMenuIcons = map[string]*mygo.MenuIcon{}

// fileMenuIcon is a menu icon of the theme's icon, in its own colors,
// for the dark appearance or the light one.
func fileMenuIcon(icon string, dark bool) ui.MenuIcon {
	if nativeFileIcons.Peek() {
		if i := fileSymbolMenuIcon(fileSymbolName(icon)); i != nil {
			return i
		}
	}
	key := icon
	if !dark {
		key += "_light"
	}
	if i := menuIcons[key]; i != nil {
		return i
	}
	i, err := mygo.NewMenuIconSVG(fileIconSVG(icon, dark), false)
	if err != nil {
		return nil
	}
	menuIcons[key] = i
	return i
}

func fileSymbolMenuIcon(name string) *mygo.MenuIcon {
	if i, ok := symbolMenuIcons[name]; ok {
		return i
	}
	var icon *mygo.MenuIcon
	if mask := systemSymbolMask(name); mask != nil {
		var buf bytes.Buffer
		if png.Encode(&buf, mask) == nil {
			icon, _ = mygo.NewMenuIcon(buf.Bytes(), true)
		}
	}
	symbolMenuIcons[name] = icon
	return icon
}
