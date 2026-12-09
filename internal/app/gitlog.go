package app

import (
	"fmt"
	"path/filepath"
	"see/locales"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/git"
)

// The Git log, as Fork's and Peek's: the history in a tab of its own,
// with room beside each commit for who made it and when, over the
// commit chosen, whose files show as diffs one after another. It reads
// the navigator's history, a page at a time.

// gitLogTab is the log's tab. It is not kept between launches.
const gitLogTab = diffTabPrefix + "log"

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
type gitLogView struct {
	pending    string
	reading    bool
	query      string
	path       string // the file its history is of, or "" for the repository's
	selected   string // the commit chosen, by hash
	list       ui.ListState
	horizontal ui.ScrollState
	detail     *commitView
}

// openGitLog shows the log in the focused group, where it is already
// open if it is.
func (a *App) openGitLog() {
	for _, g := range a.groups() {
		if g.has(gitLogTab) && g.diffs[gitLogTab] != nil {
			a.activateIn(g, gitLogTab)
			return
		}
	}
	g := a.focus
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	g.diffs[gitLogTab] = &gitDiffTab{name: locales.GitLogTitle(), log: &gitLogView{}}
	g.addTab(gitLogTab, len(g.order))
	a.activateIn(g, gitLogTab)
	a.term.maximized = false
	a.syncHistory()
}

// openFileLog shows the log scoped to the commits that changed rel, a
// path in the repository, in the tab the log already has when it does.
func (a *App) openFileLog(rel string) {
	if rel == "" {
		a.openGitLog()
		return
	}
	a.openGitLog()
	v := a.focus.diffs[gitLogTab].log
	if v.path == rel {
		return
	}
	v.path, v.pending, v.reading = rel, "", false
	v.detail, v.selected = nil, ""
	a.git.history.stale = true
	a.syncHistory()
}

// showFileHistory opens the log at the history of path, a file of the
// workspace, when it is the repository's.
func (a *App) showFileHistory(path string) {
	rel, ok := a.gitRelPath(path)
	if !ok {
		a.fail(locales.MsgNoHistoryFor() + a.workspacePath(path) + locales.MsgNotInTheRepository())
		return
	}
	a.openFileLog(rel)
}

// logMatches reports whether a commit has every word of q in its
// subject, its people, its branches or tags, or its hash from the start.
func logMatches(cm git.Commit, q string) bool {
	words := strings.Fields(strings.ToLower(q))
	if len(words) == 0 {
		return true
	}
	parts := []string{cm.Subject, cm.Author, cm.Email}
	for _, p := range cm.CoAuthors {
		parts = append(parts, p.Name, p.Email)
	}
	parts = append(parts, cm.Refs...)
	text := strings.ToLower(strings.Join(parts, "\x00"))
	for _, w := range words {
		if !strings.Contains(text, w) && !strings.HasPrefix(cm.Hash, w) {
			return false
		}
	}
	return true
}

// chooseLogCommit shows a commit under the log's rows, reading its
// message and its patch.
func (a *App) chooseLogCommit(v *gitLogView, cm git.Commit) {
	v.pending = ""
	if v.detail != nil && v.detail.commit.Hash == cm.Hash {
		return
	}
	v.selected = cm.Hash
	lc := newCommitView(cm)
	v.detail = lc
	a.loadCommitViewWhen(lc, func() bool { return v.detail == lc })
}

// gitLogContent is the log's tab: a filter over the rows of the
// commits, and the commit chosen under them. It reads the history of
// the file it is scoped to when it is.
func (a *App) gitLogContent(g *group, v *gitLogView) {
	h := &a.git.history
	if h.path != v.path && !h.loading {
		h.path, h.stale = v.path, true
	}
	a.syncHistory()
	a.resolveLogTarget(v)
	var rows []int
	for i, cm := range h.commits {
		if logMatches(cm, v.query) {
			rows = append(rows, i)
		}
	}
	if v.selected == "" && v.pending == "" && len(rows) > 0 {
		a.chooseLogCommit(v, h.commits[rows[0]])
	}
	width := g.focusHandle.Bounds().W
	if width <= 0 {
		width = 900
	}
	columns := logColumns(width, h.lanesW)
	columns.refs = max(columns.refs, logRefsWidth(a.git.branch, h.commits, rows))
	columns.author = max(logLabelWidth("gitLogAuthor"), logAuthorWidth(h.commits, rows))
	columns.date = max(logLabelWidth("gitLogDate"), logDateWidth(h.commits, rows))
	columns.hash = max(logLabelWidth("gitLogHash"), logHashWidth(h.commits, rows))
	graphVisible := strings.TrimSpace(v.query) == ""
	ui.Column().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
		// TODO(mygo 1.0): .BorderColor(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.NoShrink(true), s.Width(s.Fill), s.Height(36), s.Padding(0, 12), s.Gap(8), s.Align(s.Center), s.BorderColor(colors().Separator), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if v.path != "" {
				// TODO(mygo 1.0): .Background(colors().Pill) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				chip := ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Padding(3, 4, 3, 7), s.Radius(5), s.Background(colors().Pill), s.NoShrink(true)).
					Label(logText("gitLogFileScope") + " " + v.path)
				chip.Children(func() {
					fileIcon(filepath.Base(v.path), 13)
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(v.path).Style(s.FontSize(11), s.TextColor(colors().Muted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1), s.MaxWidth(200)).TruncateMiddle()
					cl := ui.ButtonBase().Label(locales.MsgShowTheWholeHistory()).Tooltip(locales.MsgShowTheWholeHistory()).Style(s.Width(14), s.Height(14), s.Radius(3), s.Align(s.Center), s.Justify(s.Center))
					// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
					if cl.Hovered() {
						// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
						cl.Background(colors().Separator)
					}
					cl.OnClick(func() { a.openWholeLog() })
					cl.Children(func() { symbolIcon(icons.Close, 9, colors().Muted) })
				})
			}
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep v.query in a *ui.Signal and pass it
			ui.TextInput(&v.query).Placeholder(locales.MsgFilterBySubjectAuthorBranchOrHash()).Label(locales.MsgFilterCommits()).
				Style(s.Grow(1), s.MaxWidth(420), s.Height(24), s.Padding(0, 8), s.FontSize(12))
			count := locales.MsgDCommitS(len(rows))
			if !h.done {
				count = fmt.Sprintf(locales.MsgDOfTheFirstDCommits(), len(rows), len(h.commits))
				if v.query == "" {
					count = fmt.Sprintf(locales.MsgDPlusCommits(), len(h.commits))
					// rev-list counts the whole walk ahead: say how many
					// there are, not how many are read so far.
					if h.total > len(h.commits) {
						count = fmt.Sprintf(locales.MsgDOfDCommits(), len(h.commits), h.total)
					}
				}
			}
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(count).Style(s.FontSize(11), s.TextColor(colors().Muted), s.SingleLine(true))
			ui.Box().Style(s.Grow(1))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if h.loading {
				ui.Spinner().Style(s.FontSize(10))
			}
			tip := locales.MsgShowEveryBranch()
			if h.all {
				tip = fmt.Sprintf(locales.MsgShowOnlySAndUpstream(), a.git.branch)
			}
			// TODO(mygo 1.0): this handler changes h.all, h.stale, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			glyphToggle(icons.Branches, locales.MsgAllBranches(), tip, h.all, false).OnClick(func() {
				h.all, h.stale = !h.all, true
				a.syncHistory()
			})
			jump := ui.ButtonBase().Key("log-jump").Label(logText("gitLogJump")).Tooltip(logText("gitLogJump")).Style(s.Padding(4, 6), s.Radius(5)).KeepFocus()
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
			if jump.Hovered() || jump.Pressed() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				jump.Background(colors().Pill)
			}
			jump.Children(func() {
				ui.Row().Style(s.Gap(3), s.Align(s.Center)).Children(func() {
					symbolIcon(icons.CommitArrow, 12, colors().Muted)
					symbolIcon(icons.Chevron, 8, colors().Dim)
				})
			})
			jump.Menu(func(m *ui.Menu) {
				m.Item(logText("gitLogRevealHEAD")).OnClick(func() {
					a.revealLogRef("HEAD")
				})
				m.Item(logText("gitLogJumpToDate") + "…").OnClick(func() {
					a.openJumpToDate()
				})
			})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !graphVisible {
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(logText("gitLogFilteredGraph")).Style(s.FontSize(11), s.TextColor(colors().Muted), s.Padding(4, 12), s.Width(s.Fill))
		}
		if a.git.logSplit <= 0 {
			a.git.logSplit = 40
		}
		// The commits over the one chosen, the bar between them dragged
		// to share the height, as the Git navigator's sections.
		// TODO(mygo 1.0): ui.SplitVerticalPercent takes a signal in 1.0, not a pointer: keep a.git.logSplit in a *ui.Signal and pass it
		ui.SplitVerticalPercent(&a.git.logSplit, func() {
			ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill), s.Height(s.Fill)).TrackScroll(&v.horizontal).Label(logText("gitLogTable")).Children(func() {
				// TODO(mygo 1.0): .Width(max(width, columns.minimumWidth())) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Column().Style(s.Width(max(width, columns.minimumWidth())), s.NoShrink(true), s.Height(s.Fill)).Children(func() {
					logTableHeader(columns)
					// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					switch {
					case h.err != "":
						// TODO(mygo 1.0): .TextColor(colors().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(h.err).Style(s.FontSize(12), s.TextColor(colors().Err), s.Padding(10, 14))
					case h.commits == nil && h.loading:
						ui.Row().Style(s.Padding(10, 14), s.Gap(8)).Children(func() {
							ui.Spinner()
							// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(locales.MsgReadingHistory()).Style(s.FontSize(12), s.TextColor(colors().Muted))
						})
					case len(rows) == 0 && v.query != "" && h.done:
						// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(locales.MsgNoCommitsMatch()+v.query+"”").Style(s.FontSize(12), s.TextColor(colors().Muted), s.Padding(10, 14))
					case len(h.commits) == 0:
						// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(locales.MsgNoCommits()).Style(s.FontSize(12), s.TextColor(colors().Muted), s.Padding(10, 14))
					default:
						// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
						// TODO(mygo 1.0): .Rows is not in 1.0: see docs/ui/migration.md
						// TODO(mygo 1.0): ItemKey is gone: a collection's key is its second argument (ui.List(items, key, row))
						ui.List(&v.list, len(rows)).ItemKey(func(i int) any { return h.commits[rows[i]].Hash }).Style(s.Grow(1), s.Width(s.Fill)).Label(locales.MsgCommits()).Rows(func(item ui.ListRow) {
							i := item.Index
							if i == len(rows)-1 && !h.done && !h.loading {
								a.loadHistory(false)
							}
							// TODO(mygo 1.0): logRow reads ui.Current() itself in 1.0, where this call gave it a context taken elsewhere: call it while that window's view, handlers or effects run, or keep the context in a parameter of another type
							a.logRow(v, h.commits[rows[i]], columns, graphVisible)
						})
					}
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if !h.done && !h.loading {
						// TODO(mygo 1.0): .BorderColor(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Row().Style(s.NoShrink(true), s.Width(s.Fill), s.Padding(6, 12), s.BorderColor(colors().Separator), s.BorderWidth(1, 0, 0, 0)).Children(func() {
							ui.Button(logText("gitLogLoadMore")).Style(s.FontSize(12)).OnClick(func() {
								a.loadHistory(false)
							})
						})
					}
				})
			})
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if v.detail == nil {
					ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						// TODO(mygo 1.0): .TextColor(colors().Dim) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(locales.MsgNoCommitChosen()).Style(s.FontSize(16), s.TextColor(colors().Dim))
					})
					return
				}
				a.logCommitContent(g, v.detail)
			})
		}).Style(s.Grow(1), s.Width(s.Fill))
	})
}

const logRowHeight = 34

type logTableColumns struct{ refs, graph, author, date, hash float32 }

func logColumns(width float32, lanes int) logTableColumns {
	columns := logTableColumns{refs: 144, graph: max(62, graphX(max(lanes, 1)-1)+graphLane)}
	if width < 700 {
		columns.refs = 108
	}
	return columns
}

// logTextWidth is the room text takes at size, with a pixel to spare.
func logTextWidth(text string, size float32) float32 {
	c := ui.Current()
	// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
	w, _ := c.MeasureText(0, ui.Span{Text: text, Style: s.FontSize(size)})
	return w + 2
}

// logLabelWidth is the room a column header needs at its size.
func logLabelWidth(key string) float32 {
	return logTextWidth(logText(key), 11)
}

// logRefsWidth is the room the refs column needs to show the badges of
// the rows whole: the widest set of branches and tags one commit has, at
// the size and padding refBadge draws them. The column takes it as its
// width, so a long branch name is not middle-truncated.
func logRefsWidth(branch string, commits []git.Commit, rows []int) float32 {
	c := ui.Current()
	var width float32
	for _, i := range rows {
		cm := commits[i]
		if len(cm.Refs) == 0 {
			continue
		}
		shown, _ := visibleCommitRefs(cm, branch)
		var w float32
		for j, ref := range shown {
			// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
			textW, _ := c.MeasureText(0, ui.Span{Text: ref, Style: s.Of(s.FontSize(10), s.FontWeight(700))})
			w += textW + 10 // the badge's padding, 5 each side
			if j > 0 {
				w += 4 // the gap between badges
			}
		}
		width = max(width, w)
	}
	return width
}

// logAuthorWidth is the room the author column needs for the widest
// byline of the rows, at the size logRow draws it.
func logAuthorWidth(commits []git.Commit, rows []int) float32 {
	var width float32
	for _, i := range rows {
		width = max(width, logTextWidth(authors(commits[i]), 12))
	}
	return width
}

// logDate is when a commit was made, to the second: the log's date
// column has room for the whole stamp, unlike the navigator's byline.
func logDate(t time.Time) string { return t.Format("2006-01-02 15:04:05") }

// logDateWidth is the room the date column needs: a stand-in stamp of
// the widest digits keeps the column steady as the clock ticks, and the
// rows widen it when the font draws their own stamps wider.
func logDateWidth(commits []git.Commit, rows []int) float32 {
	width := logTextWidth("8888-88-88 88:88:88", 11)
	for _, i := range rows {
		width = max(width, logTextWidth(logDate(commits[i].Date), 11))
	}
	return width + 4
}

// logHashWidth is the room the hash column needs for a commit's short
// hash.
func logHashWidth(commits []git.Commit, rows []int) float32 {
	var width float32
	for _, i := range rows {
		width = max(width, logTextWidth(commits[i].Short, 11))
	}
	return width
}

func (columns logTableColumns) minimumWidth() float32 {
	const count = 6
	return columns.refs + columns.graph + columns.author + columns.date + columns.hash + 160 + 24 + float32(count-1)*12
}

func logText(key string) string { return locales.Catalog.Format(i18n.Locale(), key, nil) }

func logTableHeader(columns logTableColumns) {
	// TODO(mygo 1.0): .Background(colors().TabBar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(s.Width(s.Fill), s.Height(26), s.Padding(0, 12), s.Gap(12), s.Align(s.Center), s.Background(colors().TabBar), s.BorderColor(colors().Separator), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		label := func(key string, width float32) {
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(logText(key)).Style(s.Width(width), s.NoShrink(true), s.FontSize(11), s.TextColor(colors().Muted), s.SingleLine(true))
		}
		label("gitLogRefs", columns.refs)
		label("gitLogGraph", columns.graph)
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(logText("gitLogMessage")).Style(s.Grow(1), s.Basis(0), s.FontSize(11), s.TextColor(colors().Muted), s.SingleLine(true))
		label("gitLogAuthor", columns.author)
		label("gitLogDate", columns.date)
		label("gitLogHash", columns.hash)
	})
}

func (a *App) logRow(v *gitLogView, cm git.Commit, columns logTableColumns, graphVisible bool) {
	c := ui.Current()
	chosen := v.selected == cm.Hash
	row := ui.Row().Key(cm.Hash).Style(s.Width(s.Fill), s.Height(logRowHeight), s.Padding(0, 12), s.Gap(12), s.Align(s.Center)).
		Label(cm.Subject)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if chosen {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(s.Palette.Accent.Alpha(0.18))
	} else if row.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(colors().Pill)
	}
	row.OnClick(func() { a.chooseLogCommit(v, cm) })
	row.ContextMenu(func(m *ui.Menu) {
		m.Item(locales.MsgOpenInTab()).OnClick(func() {
			a.openCommit(cm)
		})
		m.Separator()
		m.Item(locales.MsgCopyCommitHash()).OnClick(func() {
			// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
			c.Services().WriteClipboard(cm.Hash)
		})
		m.Item(locales.MsgCopySubject()).OnClick(func() {
			c.Services().WriteClipboard(cm.Subject)
		})
		a.commitRowItems(m, cm)
	})

	row.Children(func() {
		// TODO(mygo 1.0): .Width(columns.refs) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Width(columns.refs), s.NoShrink(true), s.Gap(4), s.Align(s.Center)).Tooltip(strings.Join(cm.Refs, "\n")).Children(func() {
			a.commitRefs(cm)
		})
		// TODO(mygo 1.0): .Size(columns.graph) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		graph := ui.Box().Style(s.Width(columns.graph), s.Height(logRowHeight), s.NoShrink(true))
		if graphVisible {
			graph.Label(logText("gitLogGraph") + " " + cm.Short).Draw(func(p *ui.Painter, r ui.Rect) { drawGraphRowLanes(p, r, cm, max(a.git.history.lanesW, 1)) })
			// Decorated tips carry author identity; ordinary commits keep compact dots.
			if len(cm.Refs) > 0 {
				graph.Children(func() {
					// TODO(mygo 1.0): .Left(graphX(cm.Lane) - 10) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Border(laneColor(cm.Lane)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Background(colors().Editor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Style(s.Width(20), s.Height(20), s.Position(s.Absolute), s.Left(graphX(cm.Lane)-10), s.Top((logRowHeight-20)/2), s.Radius(10), s.BorderWidth(1.5), s.BorderColor(laneColor(cm.Lane)), s.Background(colors().Editor), s.Align(s.Center), s.Justify(s.Center)).Children(func() { a.personAvatar(cm.Author, cm.Email, 16) })
				})
			}
		}
		ui.Row().Style(s.Grow(1), s.Shrink(1), s.Basis(0), s.Gap(5), s.Align(s.Center)).Children(func() {
			commitSubject(cm.Subject, commitSubjectRow)
			h := &a.git.history
			mainline := h.mainline == nil || h.mainline[cm.Hash]
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if mainline && h.unpushed[cm.Hash] {
				ui.Text("↑").Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent), s.NoShrink(true)).Tooltip(locales.MsgNotPushedYet())
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if mainline && h.incoming[cm.Hash] {
				ui.Text("↓").Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent), s.NoShrink(true)).Tooltip(logText("gitIncomingCommit"))
			}
		})
		// TODO(mygo 1.0): .Width(columns.author) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(authors(cm)).Style(s.Width(columns.author), s.NoShrink(true), s.FontSize(12), s.TextColor(colors().Muted), s.SingleLine(true))
		// TODO(mygo 1.0): .Width(columns.date) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(logDate(cm.Date)).Style(s.Width(columns.date), s.NoShrink(true), s.FontSize(11), s.TextColor(colors().Muted), s.SingleLine(true))
		// TODO(mygo 1.0): .Width(columns.hash) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(colors().Dim) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(cm.Short).Style(s.Width(columns.hash), s.NoShrink(true), s.FontSize(11), s.TextColor(colors().Dim), s.SingleLine(true))
	})
}

// logCommitContent is the chosen commit: its message, who and when, and
// its files' diffs one after another.
func (a *App) logCommitContent(g *group, lc *commitView) {
	cm := lc.commit
	ui.ScrollView().Key(cm.Hash).Style(s.Grow(1), s.Width(s.Fill)).TrackScroll(&lc.scroll).Label(locales.MsgCommit()).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(16, 20), s.Gap(12)).Children(func() {
			a.commitDetailContent(g, lc, true)
		})
	})
}
