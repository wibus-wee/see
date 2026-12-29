package app

import (
	"sync"

	s "github.com/egoist/mygo/style"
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
	return symbolNameForTheme(icon, nativeProductIcons.Peek())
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
	case icons.WelcomeDocument:
		return "doc.badge.plus"
	case icons.WelcomeClone:
		return "arrow.triangle.branch"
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
	case icons.RightSidebar:
		return "sidebar.right"
	case icons.Clock:
		return "clock"
	case icons.Question:
		return "questionmark.circle"
	case icons.DocQuestion:
		return "doc.questionmark"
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
	case icons.GitOpen, icons.Page:
		return "doc"
	case icons.GitDiscard:
		return "arrow.uturn.backward"
	case icons.Git:
		return "arrow.triangle.branch"
	case icons.GitRemote, icons.Network:
		return "globe"
	case icons.GitTag:
		return "tag"
	case icons.Pull:
		return "arrow.down"
	case icons.Push, icons.CommitArrow:
		return "arrow.up"
	case icons.ReviewPR:
		return "arrow.triangle.merge"
	case icons.ReviewDiscussion:
		return "bubble.left.and.bubble.right"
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
	case icons.NavProblems:
		if native {
			return "exclamationmark.triangle.fill"
		}
	case icons.NavOutline:
		if native {
			return "list.bullet"
		}
	case icons.Markdown:
		return "doc.richtext"
	case icons.Related, icons.Chain, icons.References:
		return "link"
	case icons.Callers:
		return "arrow.down.to.line"
	case icons.Hierarchy:
		return "point.3.filled.connected.trianglepath.dotted"
	case icons.Layers:
		return "square.on.square"
	case icons.List:
		return "list.bullet"
	case icons.Outline:
		return "list.bullet.indent"
	case icons.ReplaceMatch:
		return "arrow.left.arrow.right"
	case icons.Lightbulb:
		return "lightbulb"
	case icons.Pin:
		return "pin"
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
	case icons.Prompt, icons.Terminal:
		return "terminal"
	case icons.Output:
		return "doc.plaintext"
	case icons.Tasks:
		return "checklist"
	case icons.Activity:
		return "waveform"
	case icons.Code:
		return "chevron.left.forwardslash.chevron.right"
	case icons.Hex:
		return "number"
	case icons.Chip:
		return "cpu"
	case icons.Database:
		return "cylinder"
	case icons.Package:
		return "shippingbox"
	case icons.Expand:
		return "arrow.up.left.and.arrow.down.right"
	case icons.Grid:
		return "square.grid.2x2"
	case icons.Stop:
		return "stop.fill"
	case icons.Link:
		return "arrow.up.right"
	case icons.External:
		return "arrow.up.right.square"
	case icons.Check, icons.GitCurrent:
		return "checkmark"
	case icons.CheckCircle:
		return "checkmark.circle.fill"
	case icons.XCircle:
		return "xmark.circle.fill"
	case icons.PendingCircle:
		return "clock"
	case icons.DraftCircle:
		return "circle.dashed"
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
	case icons.Diff:
		return "plus.forwardslash.minus"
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
	case icons.Info:
		return "info.circle"
	case icons.Shield:
		return "checkmark.shield"
	}
	return ""
}

// repaintOnIconTheme repaints a custom-drawn icon when its theme changes.
func repaintOnIconTheme(el ui.Element, theme *ui.Signal[bool]) ui.Element {
	ui.Watch(theme.Get, func(_, _ bool) { el.Repaint() })
	return el
}

// symbolIcon keeps the existing square icon boxes and their explicit tint.
func symbolIcon(icon *ui.SVG, size float32, color s.Color) ui.Element {
	el := productIconBox(icon, size, color, func() bool { return nativeProductIcons.Peek() })
	return repaintOnIconTheme(el, nativeProductIcons)
}

func symbolIconForTheme(icon *ui.SVG, size float32, color s.Color, native bool) ui.Element {
	return productIconBox(icon, size, color, func() bool { return native })
}

func productIconBox(icon *ui.SVG, size float32, color s.Color, native func() bool) ui.Element {
	return ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
		paintProductIcon(p, r, icon, color, native())
	})
}

func paintProductIcon(p *ui.Painter, r ui.Rect, icon *ui.SVG, color s.Color, native bool) {
	if img := productSymbol(icon, native); img != nil {
		paintSymbolImage(p, r, img, color)
		return
	}
	if color.A != 0 {
		p.Icon(icon, r, color)
	}
}

func productSymbol(icon *ui.SVG, native bool) *symbolImage {
	if native {
		return systemSymbol(symbolNameForTheme(icon, native))
	}
	return nil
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

func paintSymbolImage(p *ui.Painter, r ui.Rect, image *symbolImage, color s.Color) {
	if color.A == 0 {
		return
	}
	// Contain the native image in the icon box without distorting it.
	scale := min(r.W/image.width, r.H/image.height)
	w, h := image.width*scale, image.height*scale
	dst := ui.Rect{X: r.X + (r.W-w)/2, Y: r.Y + (r.H-h)/2, W: w, H: h}
	p.ImageRegion(image.bitmap, ui.Rect{}, dst, ui.ImageOptions{Tint: color})
}
