package app

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/nav"
	"see/internal/workspace"
	"see/locales"
)

// bookmarksState is the navigator's bookmark list: its filter and rows.
type bookmarksState struct {
	query    *ui.Signal[string]
	revision *ui.Signal[int]
}

func bookmarkText(key string) string { return locales.Catalog.Format(i18n.Locale(), key, nil) }

// bookmarkableEditor is the editor a bookmark can sit on: loaded text
// whose cursor reads its line.
func (a *App) bookmarkableEditor() (*doc, *editor.State, bool) {
	g := a.focus
	if g == nil || g.active == "" || strings.HasPrefix(g.active, markdownTabPrefix) {
		return nil, nil, false
	}
	d := a.docs[g.active]
	st := a.activeEditor()
	if d == nil || st == nil || d.untitled || d.kind != workspace.Text {
		return nil, nil, false
	}
	return d, st, true
}

// toggleBookmark marks or unmarks the editor's line.
func (a *App) toggleBookmark() {
	d, st, ok := a.bookmarkableEditor()
	if !ok {
		return
	}
	a.bookmarks.Toggle(d.path, st.CursorPos().Line)
	a.refreshBookmarks()
	a.saveConfigSoon()
}

// bookmarkedLine lists the lines of path the user marked, for the
// editor's gutter and background.
func (a *App) bookmarkedLines(path string) []int {
	var lines []int
	for _, bm := range a.bookmarks.List {
		if bm.Path == path {
			lines = append(lines, bm.Line)
		}
	}
	return lines
}

// bookmarkLineBackgrounds tints the marked lines, a light wash a
// diagnostic's underline still reads through.
func bookmarkLineBackgrounds(lines []int, th *editor.Theme) []editor.LineBackground {
	var out []editor.LineBackground
	for _, line := range lines {
		out = append(out, editor.LineBackground{First: line, Last: line, Color: th.Info.Alpha(0.10)})
	}
	return out
}

// bookmarkGutterMarks dots the marked lines in the gutter.
func (a *App) bookmarkGutterMarks(path string) []editor.GutterMark {
	var out []editor.GutterMark
	for _, line := range a.bookmarkedLines(path) {
		out = append(out, editor.GutterMark{Line: line, Color: a.themeAccent})
	}
	return out
}

// openBookmark follows a mark the way goToProblem follows a diagnostic:
// the trail keeps where the user was.
func (a *App) openBookmark(bm nav.Bookmark) {
	if here, ok := a.here(); ok {
		a.hist.Push(here)
	}
	a.cancelNav()
	a.recordSourceOpen(a.openFile(bm.Path, &editor.Pos{Line: bm.Line}))
}

// bookmarksNavigator is the navigator's pane: a filter and the marks.
func (a *App) bookmarksNavigator() {
	if a.bookmarksUI.query == nil {
		a.bookmarksUI.query = ui.NewSignal("")
		a.bookmarksUI.revision = ui.NewSignal(0)
	}
	ui.Column().Style(s.Width(s.Fill), s.Padding(navigatorContentTop, 10), s.Gap(6)).Children(func() {
		ui.SearchField(a.bookmarksUI.query).Placeholder(bookmarkText("filterBookmarks")).Label(bookmarkText("filterBookmarks")).Style(s.Width(s.Fill))
	})
	ui.Dynamic(func() {
		a.bookmarksUI.revision.Get()
		a.bookmarksRows()
	})
}

func (a *App) bookmarksRows() {
	rows := a.filteredBookmarks()
	if len(rows) == 0 {
		text := bookmarkText("bookmarksEmpty")
		if strings.TrimSpace(a.bookmarksUI.query.Get()) != "" {
			text = bookmarkText("noMatchingBookmarks")
		}
		ui.Text(text).Style(s.TextColor(mutedColor), s.Padding(10, 12), s.Width(s.Fill))
		return
	}
	ui.List(rows, treeKey[nav.Bookmark], func(bm nav.Bookmark, _ ui.ListRow) {
		var preview string
		if d := a.docs[bm.Path]; d != nil && d.buf != nil {
			snap := d.buf.Snapshot()
			if bm.Line < snap.LineCount() {
				preview = strings.TrimSpace(snap.Line(bm.Line))
			}
		}
		location := fmt.Sprintf("%s:%d", a.workspacePath(bm.Path), bm.Line+1)
		row := ui.ButtonBase().Style(s.Width(s.Fill), s.Padding(7, 10), s.Align(s.Start)).Label(location + " — " + preview).Tooltip(location)
		row.OnClick(func() { a.openBookmark(bm) })
		row.Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
					ui.Box().Style(s.Width(12), s.Height(12), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
						if img := productSymbol(icons.Bookmark, icons.SystemSymbols); img != nil {
							paintSymbolImage(p, r, img, p.Theme().Accent)
						} else {
							p.Icon(icons.Bookmark, r, p.Theme().Accent)
						}
					})
					ui.Text(filepath.Base(bm.Path)).Style(s.FontSize(12), s.Padding(4, 0, 0, 0), s.Width(s.Fill))
					ui.Text(fmt.Sprintf(":%d", bm.Line+1)).Style(s.FontSize(11), s.TextColor(mutedColor))
				})
				if preview != "" {
					ui.Text(preview).Style(s.FontSize(11), s.TextColor(mutedColor), s.Width(s.Fill), s.NoWrap(true))
				}
			})
		})
		row.ContextMenu(func(m *ui.Menu) {
			m.Item(commandLabel("bookmark.remove")).OnClick(func() {
				a.bookmarks.Remove(bm.Path, bm.Line)
				a.refreshBookmarks()
				a.saveConfigSoon()
			})
			m.Item(commandLabel("bookmarks.clear")).OnClick(func() {
				a.bookmarks.Clear()
				a.refreshBookmarks()
				a.saveConfigSoon()
			})
		})
	}).Style(s.Grow(1), s.Width(s.Fill)).Label(bookmarkText("bookmarksTitle"))
}

func (a *App) refreshBookmarks() {
	if r := a.bookmarksUI.revision; r != nil {
		r.Set(r.Peek() + 1)
	}
}

// filteredBookmarks is the marks a filter leaves, newest first.
func (a *App) filteredBookmarks() []nav.Bookmark {
	q := ""
	if a.bookmarksUI.query != nil {
		q = strings.ToLower(strings.TrimSpace(a.bookmarksUI.query.Get()))
	}
	list := a.bookmarks.List
	out := make([]nav.Bookmark, 0, len(list))
	for i := len(list) - 1; i >= 0; i-- {
		bm := list[i]
		if q == "" || strings.Contains(strings.ToLower(a.workspacePath(bm.Path)), q) {
			out = append(out, bm)
		}
	}
	return out
}
