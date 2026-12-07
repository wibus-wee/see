package app

import (
	"sync"

	"github.com/egoist/mygo/ui"
)

// The SVGs are independent fallbacks for platforms without SF Symbols.
// macOS obtains the symbols from AppKit at runtime, not from bundled artwork.
var symbolCache sync.Map // map[string]*symbolImage

type symbolImage struct {
	bitmap        *ui.Bitmap
	width, height float32
}

func symbolName(icon *ui.SVG) string {
	return symbolNameForTheme(icon, icons.SystemSymbols)
}

func symbolNameForTheme(icon *ui.SVG, native bool) string {
	switch icon {
	case icons.Add:
		return "document.badge.plus"
	case icons.Plus:
		return "plus"
	case icons.Folder:
		return "folder.fill"
	case icons.NewFolder:
		return "folder.badge.plus"
	case icons.WelcomeFolder:
		return "folder"
	case icons.WelcomeOpen:
		return "folder"
	case icons.WelcomeReopen:
		return "clock.arrow.circlepath"
	case icons.Search:
		return "magnifyingglass"
	case icons.SearchSolid:
		if native {
			return "magnifyingglass"
		}
	case icons.Ellipsis:
		return "ellipsis"
	case icons.Sidebar:
		return "sidebar.left"
	case icons.SplitH:
		return "rectangle.split.2x1"
	case icons.SplitV:
		return "rectangle.split.1x2"
	case icons.Back:
		return "chevron.left"
	case icons.Forward, icons.Chevron:
		return "chevron.right"
	case icons.Close:
		return "xmark"
	case icons.Minus:
		return "minus"
	case icons.Refresh:
		return "arrow.clockwise"
	case icons.GitOpen:
		return "doc"
	case icons.GitDiscard:
		return "arrow.uturn.backward"
	case icons.Git:
		return "arrow.triangle.branch"
	case icons.NavGit:
		if native {
			return "arrow.triangle.branch"
		}
	case icons.Collapse:
		return "rectangle.compress.vertical"
	case icons.Bookmark:
		return "bookmark"
	case icons.NavBookmark:
		if native {
			return "bookmark"
		}
	case icons.Markdown:
		return "doc.richtext"
	case icons.Related:
		return "link"
	case icons.Panel:
		return "rectangle.bottomthird.inset.filled"
	case icons.Hammer:
		return "hammer"
	case icons.Bell:
		return "bell"
	case icons.Gear:
		return "gearshape"
	case icons.Lines:
		return "text.alignleft"
	case icons.Flask:
		return "flask"
	case icons.Sparkle:
		return "sparkles"
	case icons.Command:
		return "command"
	case icons.Trash:
		return "trash"
	case icons.Stash:
		return "tray.and.arrow.down"
	case icons.Maximize:
		return "chevron.up"
	case icons.Restore:
		return "chevron.down"
	case icons.Prompt:
		return "terminal"
	case icons.Link:
		return "arrow.up.right"
	case icons.Check:
		return "checkmark"
	case icons.Copy:
		return "doc.on.doc"
	case icons.DiffSplit:
		return "rectangle.split.2x1"
	case icons.DiffInline:
		return "rectangle.grid.1x2"
	case icons.DiffWhitespace:
		return "space"
	case icons.DiffUnchanged:
		return "line.3.horizontal"
	case icons.ChangeUp:
		return "chevron.up"
	case icons.ChangeDown:
		return "chevron.down"
	case icons.Branches:
		return "point.3.connected.trianglepath.dotted"
	case icons.Braces:
		return "curlybraces"
	case icons.Worktree:
		return "square.stack.3d.up"
	case icons.CommitArrow:
		return "arrow.up"
	case icons.Key:
		return "key"
	case icons.OpenInTab:
		return "rectangle.on.rectangle"
	case icons.Error:
		return "xmark.octagon.fill"
	case icons.Warning:
		return "exclamationmark.triangle.fill"
	case icons.InfoFilled:
		return "info.circle.fill"
	}
	return ""
}

// symbolIcon keeps the existing square icon boxes and their explicit tint.
func symbolIcon(c *ui.Context, icon *ui.SVG, size float32, color ui.Color) ui.Element {
	return symbolIconForTheme(c, icon, size, color, icons.SystemSymbols)
}

func symbolIconForTheme(c *ui.Context, icon *ui.SVG, size float32, color ui.Color, native bool) ui.Element {
	if native {
		if img := systemSymbol(symbolNameForTheme(icon, native)); img != nil {
			return symbolImageIcon(c, img, size, color)
		}
	}
	return ui.Box(c).Size(size, size).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
		if color.A != 0 {
			p.Icon(icon, r, color)
		}
	})
}

func systemSymbol(name string) *symbolImage {
	if name == "" {
		return nil
	}
	entry, ok := symbolCache.Load(name)
	if !ok {
		entry, _ = symbolCache.LoadOrStore(name, loadSystemSymbol(name))
	}
	img := entry.(*symbolImage)
	if img.bitmap == nil {
		return nil
	}
	return img
}

func symbolImageIcon(c *ui.Context, image *symbolImage, size float32, color ui.Color) ui.Element {
	return ui.Box(c).Size(size, size).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
		if color.A == 0 {
			return
		}
		// Contain the native image in the icon box without distorting it.
		scale := min(r.W/image.width, r.H/image.height)
		w, h := image.width*scale, image.height*scale
		dst := ui.Rect{X: r.X + (r.W-w)/2, Y: r.Y + (r.H-h)/2, W: w, H: h}
		p.ImageRegion(image.bitmap, ui.Rect{}, dst, ui.ImageOptions{Tint: color})
	})
}
