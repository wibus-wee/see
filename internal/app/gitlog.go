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
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
)

// The Git log, as Fork's and Peek's: the history in a tab of its own,
// with room beside each commit for who made it and when, over the
// commit chosen, whose files show as diffs one after another. It reads
// the navigator's history, a page at a time.

// gitLogTab is the log's tab. It is not kept between launches.
const gitLogTab = diffTabPrefix + "log"

type gitLogView struct {
	viewRevision   *ui.Signal[uint64]
	pending        string
	reading        bool
	query          *ui.Signal[string]
	path           string // the file its history is of, or "" for the repository's
	selected       string // the commit chosen, by hash
	selectedHashes []string
	multiReversed  bool
	multiSeq       uint64
	list           *ui.ListElement[int, string]
	scroll         *ui.ScrollState
	horizontal     *ui.ScrollState
	detail         *commitView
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
	g.diffs[gitLogTab] = &gitDiffTab{name: locales.GitLogTitle(), log: &gitLogView{viewRevision: ui.NewSignal(uint64(0)), query: ui.NewSignal("")}}
	g.addTab(gitLogTab, len(g.order))
	a.activateIn(g, gitLogTab)
	a.term.setLayout(a.term.open, false, a.term.view)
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
	defer bumpGitView(v.viewRevision)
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
	bumpGitView(v.viewRevision)
}

// gitLogContent is the log's tab: a filter over the rows of the
// commits, and the commit chosen under them. It reads the history of
// the file it is scoped to when it is.
func (a *App) gitLogContent(g *group, v *gitLogView) {
	if v.viewRevision == nil {
		v.viewRevision = ui.NewSignal(uint64(0))
	}
	if v.scroll == nil {
		v.scroll = ui.NewScrollState()
	}
	if v.horizontal == nil {
		v.horizontal = ui.NewScrollState()
	}
	h := &a.git.history
	if h.viewRevision == nil {
		h.viewRevision = ui.NewSignal(uint64(0))
	}
	type logState struct {
		view, history uint64
		query         string
	}
	ui.DynamicOn(func() logState {
		return logState{v.viewRevision.Get(), h.viewRevision.Get(), v.query.Get()}
	}, func(state logState) { a.gitLogTableContent(g, v, state.query) })
}

func (a *App) gitLogTableContent(g *group, v *gitLogView, query string) {
	h := &a.git.history
	if h.path != v.path && !h.loading {
		h.path, h.stale = v.path, true
	}
	a.syncHistory()
	var rows []int
	for i, cm := range h.commits {
		if logMatches(cm, query) {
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
	graphVisible := strings.TrimSpace(query) == ""
	ui.Column().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.NoShrink(true), s.Width(s.Fill), s.Height(36), s.Padding(0, 12), s.Gap(8), s.Align(s.Center), s.BorderColor(separatorColor), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if v.path != "" {
				chip := ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Padding(3, 4, 3, 7), s.Radius(5), s.Background(pillColor), s.NoShrink(true)).
					Label(logText("gitLogFileScope") + " " + v.path)
				chip.Children(func() {
					fileIcon(filepath.Base(v.path), 13)
					ui.Text(v.path).Style(s.FontSize(11), s.TextColor(mutedColor), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1), s.MaxWidth(200)).TruncateMiddle()
					cl := ui.ButtonBase().Label(locales.MsgShowTheWholeHistory()).Tooltip(locales.MsgShowTheWholeHistory()).Style(s.Width(14), s.Height(14), s.Radius(3), s.Align(s.Center), s.Justify(s.Center))
					cl.Style(hoverBackground(separatorColor))
					cl.OnClick(func() { a.openWholeLog() })
					cl.Children(func() { symbolIcon(icons.Close, 9, colors().Muted) })
				})
			}
			filter := ui.TextInput(v.query)
			filter.Placeholder(locales.MsgFilterBySubjectAuthorBranchOrHash()).Label(locales.MsgFilterCommits()).
				Style(s.Grow(1), s.MaxWidth(420), s.Height(24), s.Padding(0, 8), s.FontSize(12))
			count := locales.MsgDCommitS(len(rows))
			if !h.done {
				count = fmt.Sprintf(locales.MsgDOfTheFirstDCommits(), len(rows), len(h.commits))
				if query == "" {
					count = fmt.Sprintf(locales.MsgDPlusCommits(), len(h.commits))
					// rev-list counts the whole walk ahead: say how many
					// there are, not how many are read so far.
					if h.total > len(h.commits) {
						count = fmt.Sprintf(locales.MsgDOfDCommits(), len(h.commits), h.total)
					}
				}
			}
			ui.Text(count).Style(s.FontSize(11), s.TextColor(mutedColor), s.SingleLine(true))
			ui.Box().Style(s.Grow(1))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if h.loading {
				ui.Spinner().Style(s.FontSize(10))
			}
			tip := locales.MsgShowEveryBranch()
			if h.all {
				tip = fmt.Sprintf(locales.MsgShowOnlySAndUpstream(), a.git.branch)
			}
			glyphToggle(icons.Branches, locales.MsgAllBranches(), tip, h.all, false).OnClick(func() {
				a.setHistoryAll(!h.all)
			})
			jump := ui.ButtonBase().Key("log-jump").Label(logText("gitLogJump")).Tooltip(logText("gitLogJump")).Style(s.Padding(4, 6), s.Radius(5)).KeepFocus()
			jump.Style(pressBackground(pillColor))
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
			ui.Text(logText("gitLogFilteredGraph")).Style(s.FontSize(11), s.TextColor(mutedColor), s.Padding(4, 12), s.Width(s.Fill))
		}
		if a.git.logSplit <= 0 {
			a.git.logSplit = 40
		}
		// The commits over the one chosen, the bar between them dragged
		// to share the height, as the Git navigator's sections.
		split := ui.NewSignal(a.git.logSplit)
		ui.Watch(split.Get, func(value, _ float32) { a.git.logSplit = value })
		ui.SplitVerticalPercent(split, func() {
			ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill), s.Height(s.Fill)).TrackScroll(v.horizontal).Label(logText("gitLogTable")).Children(func() {
				ui.Column().Style(s.Width(max(width, columns.minimumWidth())), s.NoShrink(true), s.Height(s.Fill)).Children(func() {
					logTableHeader(columns)
					// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					switch {
					case h.err != "":
						ui.Text(h.err).Style(s.FontSize(12), s.TextColor(errColor), s.Padding(10, 14))
					case h.commits == nil && h.loading:
						ui.Row().Style(s.Padding(10, 14), s.Gap(8)).Children(func() {
							ui.Spinner()
							ui.Text(locales.MsgReadingHistory()).Style(s.FontSize(12), s.TextColor(mutedColor))
						})
					case len(rows) == 0 && query != "" && h.done:
						ui.Text(locales.MsgNoCommitsMatch()+query+"”").Style(s.FontSize(12), s.TextColor(mutedColor), s.Padding(10, 14))
					case len(h.commits) == 0:
						ui.Text(locales.MsgNoCommits()).Style(s.FontSize(12), s.TextColor(mutedColor), s.Padding(10, 14))
					default:
						commits := h.commits
						v.list = ui.List(rows, func(i int) string { return commits[i].Hash }, func(index int, item ui.ListRow) {
							i := item.Index()
							if i == len(rows)-1 && !h.done && !h.loading {
								a.loadHistory(false)
							}
							a.logRow(v, commits[index], columns, graphVisible)
						}).RowHeight(logRowHeight).Style(s.Grow(1), s.Width(s.Fill))
						v.list.Label(locales.MsgCommits())
						v.list.TrackScroll(v.scroll)
					}
					a.resolveLogTarget(v)
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if !h.done && !h.loading {
						ui.Row().Style(s.NoShrink(true), s.Width(s.Fill), s.Padding(6, 12), s.BorderColor(separatorColor), s.BorderWidth(1, 0, 0, 0)).Children(func() {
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
						ui.Text(locales.MsgNoCommitChosen()).Style(s.FontSize(16), s.TextColor(dimColor))
					})
					return
				}
				detail := v.detail
				if detail.viewRevision == nil {
					detail.viewRevision = ui.NewSignal(uint64(0))
				}
				ui.DynamicOn(detail.viewRevision.Get, func(uint64) { a.logCommitContent(g, detail) })
			})
		}).Style(s.Grow(1), s.Width(s.Fill))
	})
}

const logRowHeight = 30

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
	return ui.ShapeText(text, s.FontSize(size), 0).Width + 2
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
	var width float32
	for _, i := range rows {
		cm := commits[i]
		if len(cm.Refs) == 0 {
			continue
		}
		shown, _ := visibleCommitRefs(cm, branch)
		var w float32
		for j, ref := range shown {
			textW := ui.ShapeText(ref, s.Of(s.FontSize(10), s.FontWeight(700)), 0).Width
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
	ui.Row().Style(s.Width(s.Fill), s.Height(26), s.Padding(0, 12), s.Gap(12), s.Align(s.Center), s.Background(func() s.Color { return colors().TabBar }), s.BorderColor(separatorColor), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		label := func(key string, width float32) {
			ui.Text(logText(key)).Style(s.Width(width), s.NoShrink(true), s.FontSize(11), s.TextColor(mutedColor), s.SingleLine(true))
		}
		label("gitLogRefs", columns.refs)
		label("gitLogGraph", columns.graph)
		ui.Text(logText("gitLogMessage")).Style(s.Grow(1), s.Basis(0), s.FontSize(11), s.TextColor(mutedColor), s.SingleLine(true))
		label("gitLogAuthor", columns.author)
		label("gitLogDate", columns.date)
		label("gitLogHash", columns.hash)
	})
}

func (a *App) logRow(v *gitLogView, cm git.Commit, columns logTableColumns, graphVisible bool) {
	c := ui.Current()
	chosen := v.selected == cm.Hash || v.isHashSelected(cm.Hash)
	row := ui.Row().Key(cm.Hash).Style(s.Width(s.Fill), s.Height(logRowHeight), s.Padding(0, 12), s.Gap(12), s.Align(s.Center)).
		Label(cm.Subject)
	if chosen {
		row.Style(s.Background(s.Palette.Accent.Alpha(0.18)))
	} else {
		row.Style(hoverBackground(pillColor))
	}
	row.OnClick(func() { a.chooseLogCommitWithMods(v, cm, ui.Current().Modifiers()) })
	row.ContextMenu(func(m *ui.Menu) {
		m.Item(locales.MsgOpenInTab()).OnClick(func() {
			a.openCommit(cm)
		})
		m.Separator()
		m.Item(locales.MsgCopyCommitHash()).OnClick(func() {
			c.Clipboard().SetText(cm.Hash)
		})
		m.Item(locales.MsgCopySubject()).OnClick(func() {
			c.Clipboard().SetText(cm.Subject)
		})
		a.commitRowItems(m, cm)
	})

	row.Children(func() {
		ui.Row().Style(s.Width(columns.refs), s.NoShrink(true), s.Gap(4), s.Align(s.Center)).Tooltip(strings.Join(cm.Refs, "\n")).Children(func() {
			a.commitRefs(cm)
		})
		graph := ui.Box().Style(s.Width(columns.graph), s.Height(logRowHeight), s.NoShrink(true))
		if graphVisible {
			graph.Label(logText("gitLogGraph") + " " + cm.Short).Draw(func(p *ui.Painter, r ui.Rect) { drawGraphRowLanes(p, r, cm, max(a.git.history.lanesW, 1)) })
			// Decorated tips carry author identity; ordinary commits keep compact dots.
			if len(cm.Refs) > 0 {
				graph.Children(func() {
					ui.Box().Style(s.Width(20), s.Height(20), s.Position(s.Absolute), s.Left(graphX(cm.Lane)-10), s.Top((logRowHeight-20)/2), s.Radius(10), s.BorderWidth(1.5), s.BorderColor(laneColor(cm.Lane)), s.Background(func() s.Color { return colors().Editor }), s.Align(s.Center), s.Justify(s.Center)).Children(func() { a.personAvatar(cm.Author, cm.Email, 16) })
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
		ui.Text(authors(cm)).Style(s.Width(columns.author), s.NoShrink(true), s.FontSize(12), s.TextColor(mutedColor), s.SingleLine(true))
		ui.Text(logDate(cm.Date)).Style(s.Width(columns.date), s.NoShrink(true), s.FontSize(11), s.TextColor(mutedColor), s.SingleLine(true))
		ui.Text(cm.Short).Style(s.Width(columns.hash), s.NoShrink(true), s.FontSize(11), s.TextColor(dimColor), s.SingleLine(true))
	})
}

// logCommitContent is the chosen commit: its message, who and when, and
// its files' diffs one after another.
func (a *App) logCommitContent(g *group, lc *commitView) {
	cm := lc.commit
	ui.ScrollView().Key(cm.Hash).Style(s.Grow(1), s.Width(s.Fill)).TrackScroll(&lc.scroll).Label(locales.MsgCommit()).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(16, 20), s.Gap(12)).Children(func() {
			if tab := g.diffs[g.active]; tab != nil && tab.log != nil && len(tab.log.selectedHashes) == 2 {
				lv := tab.log
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text(locales.MsgComparingCommits(fmt.Sprint(len(lv.selectedHashes)))).Style(s.FontSize(12), s.TextColor(mutedColor))
					ui.Box().Style(s.Grow(1))
					ui.Button(locales.MsgSwapSides()).Style(s.FontSize(11), s.Height(22), s.Padding(0, 8)).OnClick(func() {
						lv.multiReversed = !lv.multiReversed
						a.loadMultiCommitDetail(lv)
					})
				})
			}
			a.commitDetailContent(g, lc, true)
		})
	})
}

func (v *gitLogView) isHashSelected(hash string) bool {
	for _, h := range v.selectedHashes {
		if h == hash {
			return true
		}
	}
	return false
}

func (a *App) chooseLogCommitWithMods(v *gitLogView, cm git.Commit, mods ui.Modifiers) {
	if mods&(ui.Cmd|ui.Ctrl|ui.Shift) == 0 {
		v.selectedHashes = nil
		v.multiReversed = false
		a.chooseLogCommit(v, cm)
		return
	}
	commits := a.git.history.commits
	visible := commits
	if v.query != nil {
		if q := strings.TrimSpace(v.query.Peek()); q != "" {
			visible = make([]git.Commit, 0, len(commits))
			for _, c := range commits {
				if logMatches(c, q) {
					visible = append(visible, c)
				}
			}
		}
	}
	if mods&ui.Shift != 0 && v.selected != "" {
		aIdx, bIdx := -1, -1
		for i, c := range visible {
			if c.Hash == v.selected {
				aIdx = i
			}
			if c.Hash == cm.Hash {
				bIdx = i
			}
		}
		if aIdx >= 0 && bIdx >= 0 {
			lo, hi := min(aIdx, bIdx), max(aIdx, bIdx)
			hashes := make([]string, 0, hi-lo+1)
			for i := lo; i <= hi; i++ {
				hashes = append(hashes, visible[i].Hash)
			}
			v.selectedHashes = hashes
			v.multiReversed = false
			if len(hashes) >= 2 {
				a.loadMultiCommitDetail(v)
				return
			}
		}
	}
	// Cmd/Ctrl toggle selection.
	if len(v.selectedHashes) == 0 && v.selected != "" && v.selected != cm.Hash {
		v.selectedHashes = []string{v.selected}
	}
	found := false
	for i, h := range v.selectedHashes {
		if h == cm.Hash {
			v.selectedHashes = append(v.selectedHashes[:i], v.selectedHashes[i+1:]...)
			found = true
			break
		}
	}
	if !found {
		v.selectedHashes = append(v.selectedHashes, cm.Hash)
	}
	v.multiReversed = false
	if len(v.selectedHashes) >= 2 {
		// Order selectedHashes to match commit log order (newest first).
		selectedSet := map[string]bool{}
		for _, h := range v.selectedHashes {
			selectedSet[h] = true
		}
		ordered := make([]string, 0, len(v.selectedHashes))
		for _, c := range commits {
			if selectedSet[c.Hash] {
				ordered = append(ordered, c.Hash)
			}
		}
		if len(ordered) >= 2 {
			v.selectedHashes = ordered
		}
		a.loadMultiCommitDetail(v)
		return
	}
	if len(v.selectedHashes) == 1 {
		v.selectedHashes = nil
	}
	a.chooseLogCommit(v, cm)
}

func (a *App) loadMultiCommitDetail(v *gitLogView) {
	if v == nil || len(v.selectedHashes) < 2 || a.git.root == "" || a.wsCtx == nil {
		return
	}
	v.multiSeq++
	seq, gen, root, ctx := v.multiSeq, a.gen, a.git.root, a.gitCtx()
	hashes := append([]string(nil), v.selectedHashes...)
	reversed := v.multiReversed
	label := fmt.Sprintf("%s (%d)", locales.MsgCombinedChanges(), len(hashes))
	if len(hashes) == 2 {
		from, to := hashes[1], hashes[0]
		if reversed {
			from, to = to, from
		}
		if len(from) > 7 {
			from = from[:7]
		}
		if len(to) > 7 {
			to = to[:7]
		}
		label = fmt.Sprintf("%s → %s", from, to)
	}
	cv := &commitView{
		viewRevision: ui.NewSignal(uint64(0)),
		root:         root,
		commit:       git.Commit{Hash: "multi:" + strings.Join(hashes, ","), Short: fmt.Sprintf("%d", len(hashes)), Subject: label},
		loading:      true,
		shown:        commitFilesAtOnce,
		collapsed:    map[string]bool{},
		scroll:       *ui.NewScrollState(),
	}
	v.detail = cv
	bumpGitView(v.viewRevision)
	a.safeGo("app/gitlog/loadMultiCommitDetail", func() {
		stats, patch, err := git.MultiCommitPatch(ctx, root, hashes, reversed)
		a.post.Post(func() {
			if a.gen != gen || a.git.root != root || v.multiSeq != seq || v.detail != cv {
				return
			}
			cv.loading = false
			if err != nil {
				cv.err = gitErrLine(err)
				bumpGitView(cv.viewRevision)
				return
			}
			cv.details = git.CommitDetails{Files: stats}
			cv.filesLoaded = true
			patches, _ := editor.ParsePatch(string(patch))
			cv.files = a.commitFilesFromPatches(stats, patches)
			bumpGitView(cv.viewRevision)
			bumpGitView(v.viewRevision)
		})
	})
}
