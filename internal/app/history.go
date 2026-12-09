package app

import (
	"fmt"
	"path/filepath"
	"see/locales"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
)

// The Git history, as Xcode's source control navigator and Peek: the
// commits of the branch, or of every branch, as a graph in the navigator,
// uncommitted changes on top; a commit opens in an editor with its
// message and files, and a file of it opens as a diff.

// historyPage is how many commits are read at a time.
const historyPage = 200

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
type gitHistory struct {
	commits  []git.Commit
	lanes    []string // the lanes the commits read leave for the next page
	lanesW   int      // the most lanes a row has, for the graph's width
	all      bool     // every branch, not only HEAD's
	path     string   // only commits that changed it, as the log's file scope
	head     string   // HEAD when the history was read
	loading  bool
	done     bool // no commits are left to read
	stale    bool // to be read again
	err      string
	seq      uint64
	list     ui.ListState
	total    int             // how many commits the walk has, -1 while unknown
	mainline map[string]bool // commits the unpushed and incoming counts are of
	unpushed map[string]bool // HEAD's commits the branch it tracks has not
	incoming map[string]bool
}

// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
// commitView is a commit's details, in a tab or under the log.
type commitView struct {
	root         string
	commit       git.Commit
	details      git.CommitDetails
	message      git.Message
	files        []commitFile
	filesLoaded  bool
	filesLoading bool
	shown        int
	collapsed    map[string]bool
	loading      bool
	err          string
	scroll       ui.ScrollState
}

func newCommitView(cm git.Commit) *commitView {
	return &commitView{commit: cm, loading: true, shown: commitFilesAtOnce, collapsed: map[string]bool{}}
}

// commitTab and commitFileTab are the keys of a commit's tab and of the
// diff of one of its files. They are diff tabs: not files of the
// workspace, and not kept between launches.
func commitTab(hash string) string           { return diffTabPrefix + "commit:" + hash }
func commitFileTab(hash, path string) string { return diffTabPrefix + hash + ":" + path }

// syncHistory reads the history again when it is shown and out of date.
func (a *App) syncHistory() {
	h := &a.git.history
	if h.loading || a.git.root == "" || a.git.head == "" {
		return
	}
	if h.commits == nil && h.err == "" || h.stale || h.head != a.git.head {
		a.loadHistory(true)
	}
}

// loadHistory reads a page of the history: the first again with reset,
// else the one after the commits read.
func (a *App) loadHistory(reset bool) {
	h := &a.git.history
	if a.git.root == "" || h.loading && !reset || !reset && h.done {
		return
	}
	h.seq++
	h.loading, h.stale, h.err = true, false, ""
	skip, lanes := len(h.commits), h.lanes
	if reset {
		skip, lanes = 0, nil
	}
	seq, gen, ctx, root, all, head, path := h.seq, a.gen, a.wsCtx, a.git.root, h.all, a.git.head, h.path
	go func() {
		commits, err := git.LogFile(ctx, root, all, skip, historyPage, path)
		lanes = git.Graph(commits, lanes)
		var unpushed, incoming, mainline map[string]bool
		total := -1
		if reset {
			unpushed = git.Unpushed(ctx, root)
			incoming = git.Incoming(ctx, root)
			mainline = map[string]bool{}
			for hash := range unpushed {
				mainline[hash] = true
			}
			for hash := range incoming {
				mainline[hash] = true
			}
			if path == "" {
				total = git.CountCommits(ctx, root, all)
			}
		}
		a.post.Post(func() {
			if a.gen != gen || h.seq != seq {
				return
			}
			h.loading = false
			if err != nil {
				h.err = gitErrLine(err)
				return
			}
			if reset {
				h.commits, h.lanesW, h.unpushed = nil, 0, unpushed
				h.incoming, h.mainline, h.total = incoming, mainline, total
			}
			h.commits = append(h.commits, commits...)
			h.lanes, h.head, h.done = lanes, head, len(commits) < historyPage
			for _, c := range commits {
				h.lanesW = max(h.lanesW, len(c.Before), len(c.After), c.Lane+1)
			}
		})
	}()
}

// gitChangesHeader is the head of the Git navigator's changes: their
// number, and the actions on the repository at its end.
func (a *App) gitChangesHeader() {
	count := len(a.git.changes)
	if a.git.branchDiffMode == compareBaseMode {
		count = 0
		if a.git.branchPanel != nil {
			count = len(a.git.branchPanel.files)
		}
	}
	a.gitSectionHeader(locales.MsgChanges(), count, &a.git.changesClosed, func() {
		glyphButton(icons.ReviewPR, commandLabel("git.reviewPullRequest"), commandLabel("git.reviewPullRequest"), false, a.git.root == "").OnClick(func() {
			a.openPullRequestReview()
		})
		a.branchDiffModePicker()
		if a.git.branchDiffMode == compareBaseMode {
			return
		}
		a.gitChangesViewButton()
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		if len(a.git.changes) > 0 && glyphButton(icons.Stash, locales.MsgStashChanges(), locales.MsgStashChanges()+"…", a.git.stashing, a.git.busy).Clicked() {
			if a.git.stashing {
				a.endStash()
			} else {
				a.beginStash()
			}
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.git.syncing != "" {
			ui.Spinner().Style(style.FontSize(10)).Tooltip(a.git.syncing)
		}
		a.syncButtons()
		tip := locales.MsgRefreshStatus()
		if a.hasRemote() {
			tip = locales.MsgFetchAndRefreshStatus()
		}
		glyphButton(icons.Refresh, locales.MsgRefresh(), tip, false, a.git.busy).OnClick(func() {
			a.fetchAndRefresh()
		})
	})
}

// gitHistoryHeader is the head of the Git navigator's history, with
// the choice of every branch or HEAD's at its end.
func (a *App) gitHistoryHeader() {
	h := &a.git.history
	// TODO(mygo 1.0): gitFoldRow no longer takes a context: give the key to the element it makes with .Key
	a.gitFoldRow(gitFoldRowOptions{
		level: 0, title: locales.MsgHistory(), count: -1, closed: a.git.historyClosed, main: true,
		toggle: func() {
			a.git.historyClosed = !a.git.historyClosed
			if !a.git.historyClosed {
				a.git.repositoryView.open = false
				a.syncHistory()
			}
		},
		actions: func() {
			if h.loading {
				ui.Spinner().Style(style.FontSize(10))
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
			glyphButton(icons.Git, locales.MsgShowLog(), locales.MsgShowTheLogInATab(), false, false).OnClick(func() {
				a.openGitLog()
			})
		},
	})
}

// gitSectionHeader is the head of a section of the Git navigator, as
// VS Code's views': an arrow and its title, which a click folds and
// unfolds, a count when not negative, and actions at its end.
func (a *App) gitSectionHeader(title string, count int, closed *bool, actions func()) {
	// TODO(mygo 1.0): gitFoldRow no longer takes a context: give the key to the element it makes with .Key
	a.gitFoldRow(gitFoldRowOptions{
		level: 0, title: title, count: count, closed: *closed, main: true, actions: actions,
		toggle: func() {
			*closed = !*closed
			if closed == &a.git.historyClosed && !*closed {
				a.syncHistory()
			}
		},
	})
}

// gitCompactSectionHeader is a section head inside a view's own header:
// one level in, and softer than the view's title.
func (a *App) gitCompactSectionHeader(title string, count int, closed *bool, level int, actions func()) {
	// TODO(mygo 1.0): gitFoldRow no longer takes a context: give the key to the element it makes with .Key
	a.gitFoldRow(gitFoldRowOptions{
		level: level, title: title, count: count, closed: *closed, actions: actions,
		toggle: func() { *closed = !*closed },
	})
}

// gitFoldRowOptions is one foldable head of the Git navigator.
type gitFoldRowOptions struct {
	level   int // nesting depth; each level folds inside the last
	title   string
	count   int // negative hides the count
	closed  bool
	toggle  func()
	main    bool    // a view's own header, over the sections it holds
	icon    *ui.SVG // a repository's or a section's leading icon
	actions func()
}

// gitFoldRow draws a foldable head: its level sets how far in it stands,
// so the width of its row falls by a step per level and a child folds
// inside its parent. The whole strip before the actions toggles it, and
// the row, its actions included, shows one hover, as a source list's
// rows do.
func (a *App) gitFoldRow(o gitFoldRowOptions) {
	height := float32(gitSidebarGroupHeaderHeight)
	if o.main {
		height = gitSidebarMainHeaderHeight
	}
	inset := gitFoldInset(o.level)
	// TODO(mygo 1.0): .PaddingStart(inset) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.PaddingStart(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.NoShrink(true), style.Width(style.Fill), style.Height(height), style.PaddingStart(inset), style.PaddingEnd(sidebarInset)).Children(func() {
		row := ui.Row().Style(style.Width(style.Fill), style.Height(height), style.Gap(2), style.Align(style.Center), style.Radius(5))
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if row.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			row.Background(colors().Pill)
		}
		row.Children(func() {
			// The title starts inside the row's inset, and the button
			// grows to the actions so the whole strip folds it.
			b := ui.ButtonBase().Label(o.title).Expanded(!o.closed).Style(style.Height(height), style.Grow(1), style.MinWidth(0), style.Padding(0, 4, 0, 0), style.Radius(5), style.Gap(gitSidebarColumnGap), style.Align(style.Center), style.Justify(style.Start)).KeepFocus()
			if o.count >= 0 {
				// The badge is drawn inside the button, whose label hides
				// its text from assistive technology; the count is its
				// description.
				b.Description(fmt.Sprint(o.count))
			}
			b.OnClick(func() {
				if o.toggle != nil {
					o.toggle()
				}
			})
			turn := float32(90)
			if o.closed {
				turn = 0
			}
			b.Children(func() {
				ui.Box().Style(style.Width(gitSidebarIconColumn), style.Height(12), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
					symbolIcon(icons.Chevron, 9, colors().Dim).Rotate(turn)
				})
				if o.icon != nil {
					symbolIcon(o.icon, 13, colors().Muted)
				}
				switch {
				case o.main:
					gitSidebarMainLabel(o.title)
				case o.level <= 1:
					gitSidebarRepositoryLabel(o.title)
				default:
					gitSidebarGroupLabel(o.title)
				}
				gitSidebarCount(o.count)
			})
			if o.actions != nil {
				o.actions()
			}
		})
	})
}

// historyNavigator is the history in the navigator.
func (a *App) historyNavigator() {
	h := &a.git.history
	a.syncHistory()
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case h.err != "":
		// TODO(mygo 1.0): .TextColor(colors().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(h.err).Style(style.FontSize(12), style.TextColor(colors().Err), style.Padding(10, 14))
	case h.commits == nil && h.loading:
		ui.Row().Style(style.Padding(8, 14), style.Gap(8)).Children(func() {
			ui.Spinner()
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.MsgReadingHistory()).Style(style.FontSize(12), style.TextColor(colors().Muted))
		})
	case len(h.commits) == 0 && a.git.head == "":
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(locales.MsgNoCommits()).Style(style.FontSize(12), style.TextColor(colors().Muted), style.Padding(10, 14))
	default:
		// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
		ui.List(&h.list, len(h.commits), func(i int) { a.historyRow(i) }).Key("git-history-list").Style(style.Grow(1), style.Width(style.Fill), style.Padding(gitSidebarSectionListTop, sidebarInset, 0, sidebarInset)).Label(locales.MsgHistory())
	}
}

// The graph's geometry: rows of one height, so that the lanes of one row
// meet those of the next.
const (
	historyRowHeight = 40
	historyGap       = 8
	avatarSize       = 22
	graphLane        = 12
	graphPad         = 8
	graphMaxLanes    = 8
)

func graphX(lane int) float32 { return graphPad + float32(lane)*graphLane }

// laneColors are the graph's lanes', by column.
var laneColors = []style.Color{
	style.RGB(0x0a, 0x84, 0xff), style.RGB(0xff, 0x9f, 0x0a), style.RGB(0x30, 0xd1, 0x58), style.RGB(0xbf, 0x5a, 0xf2),
	style.RGB(0xff, 0x37, 0x5f), style.RGB(0x64, 0xd2, 0xff), style.RGB(0xff, 0xd6, 0x0a), style.RGB(0xac, 0x8e, 0x68),
}

func laneColor(i int) style.Color { return laneColors[i%len(laneColors)] }

// historyRow is a commit, as Peek's: after its lanes of the graph, its
// author's avatar with the first co-author's over its corner, its
// subject, and under it the branches and tags at it, when and who; an
// arrow up marks a commit not pushed yet, as Xcode's.
func (a *App) historyRow(i int) {
	c := ui.Current()
	h := &a.git.history
	if i == len(h.commits)-1 && !h.done && !h.loading {
		a.loadHistory(false)
	}
	cm := h.commits[i]
	open := a.focus.active == commitTab(cm.Hash)
	// The arrows belong to HEAD's lane alone: of every branch, a commit
	// that is also unpushed or incoming is not one to push or pull here.
	mainline := h.mainline == nil || h.mainline[cm.Hash]
	unpushed := mainline && h.unpushed[cm.Hash]
	incoming := mainline && h.incoming[cm.Hash]
	row := ui.Row().Key(cm.Hash).Style(style.Width(style.Fill), style.Height(historyRowHeight), style.Padding(0, 8, 0, 0), style.Gap(historyGap), style.Align(style.Center), style.Radius(6)).
		Label(cm.Subject)
	// A light selection, for the graph to show through.
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case open:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(style.Palette.Accent.Alpha(0.2))
	case row.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(colors().Pill)
	}
	row.OnClick(func() { a.openCommit(cm) })
	row.ContextMenu(func(m *ui.Menu) {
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
		lanes := min(max(h.lanesW, 1), graphMaxLanes)
		// TODO(mygo 1.0): .Size(graphX(lanes-1) + graphLane) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Width(graphX(lanes-1)+graphLane), style.Height(historyRowHeight), style.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
			drawGraphRow(p, r, cm)
		})
		a.commitAvatars(cm, avatarSize)
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(1)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(4), style.Align(style.Center)).Children(func() {
				commitSubject(cm.Subject, commitSubjectRow)
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if unpushed {
					ui.Text("↑").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(style.Palette.Accent), style.NoShrink(true)).Tooltip(locales.MsgNotPushedYet())
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if incoming {
					ui.Text("↓").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(style.Palette.Accent), style.NoShrink(true)).Tooltip(logText("gitIncomingCommit"))
				}
			})
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(a.commitByline(cm)).Style(style.FontSize(11), style.TextColor(colors().Muted), style.SingleLine(true))
		})
	})
}

// commitByline is the line under a commit's subject: the branches and
// tags at it but the one checked out, when, and who.
func (a *App) commitByline(cm git.Commit) string {
	var parts []string
	shown, active := visibleCommitRefs(cm, a.git.branch)
	for _, ref := range shown {
		if ref != active {
			parts = append(parts, ref)
		}
	}
	return strings.Join(append(parts, shortDate(cm.Date, time.Now()), authors(cm)), " · ")
}

// authors names who made a commit, as Peek: the author, and one
// co-author by name or more by their number.
func authors(cm git.Commit) string {
	switch len(cm.CoAuthors) {
	case 0:
		return cm.Author
	case 1:
		return locales.Catalog.Format(i18n.Locale(), "msgAuthorAndCoAuthor", map[string]any{"author": cm.Author, "coauthor": cm.CoAuthors[0].Name})
	}
	n := len(cm.CoAuthors)
	return locales.Catalog.Format(i18n.Locale(), "msgAuthorAndNOthers", map[string]any{"author": cm.Author, "count": n})
}

// shortDate is when, as short as a list has room for, as Peek's and
// Finder's: the time today, Yesterday, the weekday this week, else the
// date.
func shortDate(t, now time.Time) string {
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	text := func(key string) string { return locales.Catalog.Format(i18n.Locale(), key, nil) }
	switch {
	case !t.Before(today):
		return t.Format("15:04")
	case !t.Before(today.AddDate(0, 0, -1)):
		return text("relativeYesterday")
	case !t.Before(today.AddDate(0, 0, -6)):
		return text("relative" + t.Weekday().String())
	case t.Year() == now.Year():
		return t.Format(text("relativeDateThisYear"))
	}
	return t.Format(text("relativeDateWithYear"))
}

// fullDate is a commit's date and weekday in full, in the app's language.
func fullDate(t time.Time) string {
	text := func(key string) string { return locales.Catalog.Format(i18n.Locale(), key, nil) }
	return locales.Catalog.Format(i18n.Locale(), "relativeFullDate", map[string]any{
		"weekday": text("relative" + t.Weekday().String()),
		"date":    t.Format(text("relativeDateWithYear")),
		"time":    t.Format("15:04"),
	})
}

// refBadge is a branch or tag pointing at a commit.
func refBadge(name string, current bool) {
	bg, fg := colors().Pill, colors().Muted
	if current {
		bg, fg = style.Palette.Accent.Alpha(0.18), style.Palette.Accent
	}
	// MinWidth(0) lets the badge give way inside its column: without it
	// the text keeps its full width and the column's clip cuts it
	// mid-glyph, without even the ellipsis.
	// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Background(bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(name).Style(style.FontSize(10), style.FontWeight(style.Bold), style.TextColor(fg), style.Background(bg), style.Padding(0, 5), style.Radius(4), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(2)).TruncateMiddle()
}

// drawGraphRow draws a commit's row of the graph: the lanes passing by,
// those that end in its dot, and those leaving it for its parents.
func drawGraphRow(p *ui.Painter, r ui.Rect, cm git.Commit) {
	drawGraphRowLanes(p, r, cm, graphMaxLanes)
}

// graphSegment is one piece of a lane in a row: a vertical line when
// both ends share a lane, a curve when the line moves between lanes.
// Separating the geometry from the painter makes the topology testable.
type graphSegment struct {
	x0, y0, x1, y1 float32
	color          style.Color
}

// graphRowSegments is every line the row draws before its dot: the
// lanes arriving above, passing through or ending at the dot, and the
// lanes the commit's parents leave below it.
func graphRowSegments(r ui.Rect, cm git.Commit, laneLimit int) []graphSegment {
	mid := r.Y + r.H/2
	x := func(lane int) float32 { return r.X + graphX(min(lane, laneLimit-1)) }
	var segs []graphSegment
	add := func(x0, y0, x1, y1 float32, color style.Color) {
		segs = append(segs, graphSegment{x0, y0, x1, y1, color})
	}
	for i, hash := range cm.Before {
		switch {
		case hash == "":
		case hash != cm.Hash:
			add(x(i), r.Y, x(i), r.Y+r.H, laneColor(i)) // passing by
		default:
			add(x(i), r.Y, x(cm.Lane), mid, laneColor(i)) // ending here
		}
	}
	for _, parent := range cm.Parents {
		for j, hash := range cm.After {
			if hash == parent {
				color := laneColor(j)
				if j == cm.Lane {
					color = laneColor(cm.Lane)
				}
				add(x(cm.Lane), mid, x(j), r.Y+r.H, color)
				break
			}
		}
	}
	return segs
}

func strokeGraphSegment(p *ui.Painter, s graphSegment) {
	var path ui.Path
	if s.x0 == s.x1 {
		path.MoveTo(s.x0, s.y0).LineTo(s.x1, s.y1)
	} else {
		m := (s.y0 + s.y1) / 2
		path.MoveTo(s.x0, s.y0).CubeTo(s.x0, m, s.x1, m, s.x1, s.y1)
	}
	p.StrokePath(&path, 1.5, s.color)
}

func drawGraphRowLanes(p *ui.Painter, r ui.Rect, cm git.Commit, laneLimit int) {
	mid := r.Y + r.H/2
	x := func(lane int) float32 { return r.X + graphX(min(lane, laneLimit-1)) }
	for _, s := range graphRowSegments(r, cm, laneLimit) {
		strokeGraphSegment(p, s)
	}
	color := laneColor(cm.Lane)
	var dot ui.Path
	dot.Circle(x(cm.Lane), mid, 4)
	if len(cm.Parents) > 1 {
		p.FillPath(&dot, p.Theme().Background)
		p.StrokePath(&dot, 2, color)
	} else {
		p.FillPath(&dot, color)
	}
	if len(cm.Refs) > 0 && cm.Refs[0] == "HEAD" {
		var ring ui.Path
		ring.Circle(x(cm.Lane), mid, 6.5)
		p.StrokePath(&ring, 1.5, color)
	}
}

// openCommit shows a commit in the focused editor, reading its message
// and files.
func (a *App) openCommit(cm git.Commit) {
	g := a.focus
	key := commitTab(cm.Hash)
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	if v := g.diffs[key]; v != nil && g.has(key) {
		a.activateIn(g, key)
		return
	}
	v := newCommitView(cm)
	g.diffs[key] = &gitDiffTab{name: cm.Subject, rev: cm.Short, hash: cm.Hash, commit: v}
	// One commit at a time takes the preview tab, as files do.
	if old := g.preview; old != "" && old != key && strings.HasPrefix(old, diffTabPrefix+"commit:") {
		a.closeTab(g, old)
	}
	g.addTab(key, len(g.order))
	g.preview = key
	a.activateIn(g, key)
	a.term.maximized = false
	a.loadCommitView(v)
}

// loadCommitView reads a commit's message and files into v.
func (a *App) loadCommitView(v *commitView) { a.loadCommitViewWhen(v, nil) }

// loadCommitViewWhen is loadCommitView for a view still current when
// valid says so, as the log's chosen commit is while it stays chosen.
func (a *App) loadCommitViewWhen(v *commitView, valid func() bool) {
	cm := v.commit
	v.loading, v.err = true, ""
	v.filesLoaded, v.filesLoading = false, false
	gen, scopeSeq, ctx, root := a.gen, a.git.scopeSeq, a.wsCtx, a.git.root
	go func() {
		d, msg, files, err := a.readCommitDetails(ctx, root, cm.Hash, cm.Email)
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq {
				return
			}
			if valid != nil && !valid() {
				return
			}
			v.root = root
			v.loading, v.details, v.message, v.files = false, d, msg, files
			v.filesLoaded = err == nil
			if err != nil {
				v.err = gitErrLine(err)
			}
		})
	}()
}

// loadCommitFilesView reads a commit's diffs after its summary, as a
// restored tab does when it first shows.
func (a *App) loadCommitFilesView(v *commitView) {
	if v.filesLoaded || v.filesLoading {
		return
	}
	v.filesLoading = true
	cm, d := v.commit, v.details
	gen, scopeSeq, ctx, root := a.gen, a.git.scopeSeq, a.wsCtx, a.git.root
	go func() {
		files := a.readCommitFiles(ctx, root, cm.Hash, d)
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq {
				return
			}
			v.root = root
			v.files, v.filesLoaded, v.filesLoading = files, true, false
		})
	}()
}

// openCommitFile shows the diff of a file of a commit beside the others.
func (a *App) openCommitFile(g *group, cm git.Commit, f git.FileStat) {
	hash := fileCommit(cm, f)
	key := commitFileTab(hash, f.Path)
	if g.has(key) && g.diffs[key] != nil {
		a.activateIn(g, key)
		a.recordActiveTab(g)
		return
	}
	a.git.diffSeq++
	seq, gen, ctx, root := a.git.diffSeq, a.gen, a.wsCtx, a.git.root
	go func() {
		out, err := git.CommitFileDiff(ctx, root, hash, f)
		patches, parseErr := editor.ParsePatch(string(out))
		a.post.Post(func() {
			if a.gen != gen || a.git.diffSeq != seq || a.layout.find(g) == nil {
				return
			}
			switch {
			case err != nil:
				a.fail(locales.MsgGitDiff() + gitErrLine(err))
				return
			case parseErr != nil || len(patches) == 0 || patches[0].Binary:
				a.fail(locales.MsgNoTextDiffAvailableFor() + f.Path)
				return
			}
			v := a.newGitDiffTab(patches[0], f.Path, false)
			v.rev, v.hash, v.oldPath = cm.Short, hash, f.OldPath
			v.state.LineSelection = true
			v.state.NoLineNumbers = false
			v.state.OnLineSelection = func(r editor.DiffLineRange) {
				v.lineSel, v.lineSelOn = r, true
			}
			if g.diffs == nil {
				g.diffs = map[string]*gitDiffTab{}
			}
			g.diffs[key] = v
			at := len(g.order)
			if i := indexOf(g.order, commitTab(cm.Hash)); i >= 0 {
				at = i + 1
			}
			if g.preview == commitTab(cm.Hash) {
				g.preview = "" // a commit looked into stays
			}
			g.addTab(key, at)
			a.activateIn(g, key)
			a.recordActiveTab(g)
		})
	}()
}

// commitFileBar is the bar under a commit's file open as a diff: the
// commit it is of, and the permalink of the lines selected at it.
func (a *App) commitFileBar(v *gitDiffTab) {
	p := colors()
	// TODO(mygo 1.0): .BorderColor(p.Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Width(style.Fill), style.Height(30), style.Padding(0, 8), style.Gap(6), style.Align(style.Center), style.BorderColor(p.Separator), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(v.rev).Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if v.oldPath != "" {
			// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(filepath.ToSlash(v.oldPath)+" → "+filepath.ToSlash(v.name)).Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1))
		}
		ui.Box().Style(style.Grow(1))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if v.state != nil {
			add, del := v.state.Stats()
			// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("+%d −%d", add, del).Style(style.FontSize(11), style.TextColor(p.Muted))
		}
		a.diffLinkButton(v, a.commitFileLinkTarget(v))
	})
}

// fileCommit is the commit f's diff is read from: a stash's untracked
// files are of a commit of their own.
func fileCommit(cm git.Commit, f git.FileStat) string {
	if f.Commit != "" {
		return f.Commit
	}
	return cm.Hash
}

func indexOf(s []string, v string) int {
	for i, x := range s {
		if x == v {
			return i
		}
	}
	return -1
}

// commitContent is a commit's tab: its message, who made it and when,
// and the files it changed.
func (a *App) commitContent(g *group, v *commitView) {
	cm := v.commit
	ui.ScrollView().Key(cm.Hash).Style(style.Grow(1), style.Width(style.Fill)).TrackScroll(&v.scroll).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(20, 24), style.Gap(14)).Children(func() {
			a.commitDetailContent(g, v, false)
		})
	})
}
