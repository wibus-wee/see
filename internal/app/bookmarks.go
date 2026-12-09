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

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// bookmarksState is the navigator's bookmark list: its filter and rows.
type bookmarksState struct {
	query string
	list  ui.ListState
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
	ui.Column().Style(s.Width(s.Fill), s.Padding(navigatorContentTop, 10), s.Gap(6)).Children(func() {
		// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep a.bookmarksUI.query in a *ui.Signal and pass it
		ui.SearchField(&a.bookmarksUI.query).Placeholder(bookmarkText("filterBookmarks")).Label(bookmarkText("filterBookmarks")).Style(s.Width(s.Fill))
	})
	rows := a.filteredBookmarks()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(rows) == 0 {
		text := bookmarkText("bookmarksEmpty")
		if strings.TrimSpace(a.bookmarksUI.query) != "" {
			text = bookmarkText("noMatchingBookmarks")
		}
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(text).Style(s.TextColor(colors().Muted), s.Padding(10, 12), s.Width(s.Fill))
		return
	}
	// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
	// TODO(mygo 1.0): .Rows is not in 1.0: see docs/ui/migration.md
	// TODO(mygo 1.0): ItemKey is gone: a collection's key is its second argument (ui.List(items, key, row))
	ui.List(&a.bookmarksUI.list, len(rows)).ItemKey(func(i int) any { return rows[i] }).Style(s.Grow(1), s.Width(s.Fill)).Label(bookmarkText("bookmarksTitle")).Rows(func(item ui.ListRow) {
		c := item.Context
		bm := rows[item.Index]
		var preview string
		if d := a.docs[bm.Path]; d != nil && d.buf != nil {
			snap := d.buf.Snapshot()
			if bm.Line < snap.LineCount() {
				preview = strings.TrimSpace(snap.Line(bm.Line))
			}
		}
		location := fmt.Sprintf("%s:%d", a.workspacePath(bm.Path), bm.Line+1)
		row := ui.ButtonBase(c).Style(s.Width(s.Fill), s.Padding(7, 10), s.Align(s.Start)).Label(location + " — " + preview).Tooltip(location)
		row.OnClick(func() { a.openBookmark(bm) })
		row.Children(func() {
			ui.Column(c).Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				ui.Row(c).Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): symbolIcon reads ui.Current() itself in 1.0, where this call gave it a context taken elsewhere: call it while that window's view, handlers or effects run, or keep the context in a parameter of another type
					symbolIcon(icons.Bookmark, 12, c.Theme().Accent)
					ui.Text(c, filepath.Base(bm.Path)).Style(s.FontSize(12), s.Padding(4, 0, 0, 0), s.Width(s.Fill))
					// TODO(mygo 1.0): colors reads ui.Current() itself in 1.0, where this call gave it a context taken elsewhere: call it while that window's view, handlers or effects run, or keep the context in a parameter of another type
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(c, fmt.Sprintf(":%d", bm.Line+1)).Style(s.FontSize(11), s.TextColor(colors().Muted))
				})
				if preview != "" {
					// TODO(mygo 1.0): colors reads ui.Current() itself in 1.0, where this call gave it a context taken elsewhere: call it while that window's view, handlers or effects run, or keep the context in a parameter of another type
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(c, preview).Style(s.FontSize(11), s.TextColor(colors().Muted), s.Width(s.Fill), s.NoWrap(true))
				}
			})
		})
		row.ContextMenu(func(m *ui.Menu) {
			m.Item(commandLabel("bookmark.remove")).OnClick(func() {
				a.bookmarks.Remove(bm.Path, bm.Line)
				a.saveConfigSoon()
			})
			m.Item(commandLabel("bookmarks.clear")).OnClick(func() {
				a.bookmarks.Clear()
				a.saveConfigSoon()
			})
		})
	})
}

// filteredBookmarks is the marks a filter leaves, newest first.
func (a *App) filteredBookmarks() []nav.Bookmark {
	q := strings.ToLower(strings.TrimSpace(a.bookmarksUI.query))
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
