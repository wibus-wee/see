package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"see/internal/lsp"
	"see/internal/nav"
	"see/internal/staticnav"
	"see/internal/workspace"
	"see/locales"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// The pinned references panel: a reading queue of the results Find
// References already fetches, kept in the bottom panel so it survives
// clicking into the code. The popover peek stays the quick way to see a
// list once; pinning moves it here, filtered and remembered, as the
// code-understanding exploration describes.

// referenceRun is one pinned list: the results of a request, kept after
// it is replaced so the reader can return to it.
type referenceRun struct {
	choices   *defChoices // the list, with the previews loadRelatedPreviews filled
	from      nav.Entry   // where it was asked, for the document version
	version   uint64      // the asking document's version when it was asked
	symbol    string      // the word the caret was on, labelling the run
	collapsed map[string]bool
}

// label names the run in recents: "source — 4 references".
func (r *referenceRun) label() string {
	name := r.symbol
	if name == "" {
		name = referenceTitle(r.choices.title)
	}
	return fmt.Sprintf("%s — %d %s", name, len(r.choices.locs), referenceTitle(r.choices.title))
}

// referenceTitle names a list of references or definitions in the app's
// language; other titles are already the names the app shows.
func referenceTitle(title string) string {
	switch title {
	case "references":
		return locales.MsgReferences()
	case "definitions":
		return locales.MsgDefinitions()
	case "callers":
		return locales.InspectorCallers()
	}
	return title
}

// referenceList is the panel's state: the runs it remembers, the one it
// shows, and the filter and walking position of that one.
type referenceList struct {
	runs      []*referenceRun // recent lists, newest first; the active one is runs[0]
	filter    string          // narrows rows by path, symbol name or line text
	cursor    int             // the row Space and Up/Down walk, an index of locs
	read      map[int]bool    // the rows Space marked read
	loading   bool            // a Pin References request is in flight
	err       error           // the last request's failure, shown with Retry
	noServer  bool            // the file has no language server
	symbol    string          // the word the caret is on, for the request in flight
	fromG     *group          // the group the request was made from
	fromD     *doc            // the document the request was made from
	pending   bool            // a retry should re-ask, after trust or a server appearing
	field     ui.Element
	input     *ui.Signal[string]
	revision  *ui.Signal[int]
	selection *ui.Signal[int]
	focused   bool // the list had the keyboard in the last frame
}

const (
	maxReferenceRuns     = 5   // the recents kept
	maxReferencePreviews = 500 // the references previews are loaded for
)

// referenceGroups indexes locs by file, in file order, as relatedView
// groups them in the peek.
func referenceGroups(ch *defChoices) (paths []string, groups map[string][]int) {
	groups = make(map[string][]int)
	for i, t := range ch.locs {
		if _, ok := groups[t.path]; !ok {
			paths = append(paths, t.path)
		}
		groups[t.path] = append(groups[t.path], i)
	}
	return paths, groups
}

// relatedList draws the reference rows of ch grouped by file: a file
// row with its count and collapse arrow, then one row per reference
// showing the matched line. The peek and the panel share it; select
// and open are what a click and a double click do, filter hides rows
// that do not match, and read dims a row the reader finished.
func (a *App) relatedList(ch *defChoices, collapsed map[string]bool, filter string, read map[int]bool, selectRow, open func(int)) {
	revision := ui.NewSignal(0)
	ui.Dynamic(func() {
		revision.Get()
		a.relatedRows(ch, collapsed, filter, read, selectRow, open, func() {
			revision.Set(revision.Peek() + 1)
		})
	})
}

func (a *App) relatedRows(ch *defChoices, collapsed map[string]bool, filter string, read map[int]bool, selectRow, open func(int), refresh func()) {
	if collapsed == nil {
		collapsed = make(map[string]bool)
	}
	filter = strings.ToLower(strings.TrimSpace(filter))
	paths, groups := referenceGroups(ch)

	for _, path := range paths {
		indices := groups[path]
		visible := indices[:0]
		for _, i := range indices {
			if referenceMatches(ch, i, filter) {
				visible = append(visible, i)
			}
		}
		if filter != "" && len(visible) == 0 {
			continue
		}
		file := ui.ButtonBase().Key(path).Style(s.Width(s.Fill), s.Padding(5, 8), s.Gap(6)).Label(locales.MsgToggle() + ch.title + locales.MsgIn() + a.workspacePath(path)).Tooltip(path)
		file.Style(hoverBackground(pillColor))
		file.Children(func() {
			turn := float32(90)
			if collapsed[path] {
				turn = 0
			}

			symbolIcon(icons.Chevron, 9, colors().Muted).Style(s.Rotate(turn))
			ui.Text(filepath.Base(path)).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1)).TruncateMiddle()
			ui.Text(a.workspacePath(filepath.Dir(path))).Style(s.FontSize(11), s.TextColor(mutedColor), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Grow(1), s.Shrink(1)).TruncateMiddle()
			ui.Text(fmt.Sprint(len(visible))).Style(s.FontSize(11), s.TextColor(mutedColor))
		})
		file.OnClick(func() { collapsed[path] = !collapsed[path]; refresh() })
		if collapsed[path] {
			continue
		}
		for _, i := range visible {
			t := ch.locs[i]
			label := fmt.Sprintf("%s:%d", a.workspacePath(t.path), t.pos.Line+1)
			text := t.name
			if n := t.pos.Line - t.previewStart; n >= 0 && n < len(t.preview) {
				text = strings.TrimSpace(t.preview[n])
			}
			if text == "" {
				text = label
			}
			row := ui.ButtonBase().Key(i).Style(s.Width(s.Fill), s.Padding(4, 8, 4, 25), s.Radius(4), s.Justify(s.Start)).Label(label).Tooltip(locales.MsgSelectToPreviewDoubleClickToOpen())
			if i == ch.selected {
				row.Style(s.Background(func() s.Color { return colors().SelectedRow }))
			} else {
				row.Style(hoverBackground(pillColor))
			}
			row.Children(func() {
				tx := ui.Text(text).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
				if read != nil && read[i] {
					tx.Style(s.TextColor(mutedColor))
				}
			})
			row.OnClick(func() { selectRow(i); refresh() })
			row.OnPointer(func(ev ui.PointerEvent) {
				if ev.Kind == ui.PointerRelease && ev.Button == 0 && ev.Clicks == 2 {
					open(i)
				}
			})
		}
	}
}

// referenceMatches reports whether the row of locs[i] passes filter,
// matched against its path, its symbol name and the matched line's text.
func referenceMatches(ch *defChoices, i int, filter string) bool {
	if filter == "" {
		return true
	}
	t := ch.locs[i]
	if strings.Contains(strings.ToLower(t.path), filter) || strings.Contains(strings.ToLower(t.name), filter) {
		return true
	}
	if n := t.pos.Line - t.previewStart; n >= 0 && n < len(t.preview) {
		return strings.Contains(strings.ToLower(t.preview[n]), filter)
	}
	return strings.Contains(strings.ToLower(workspace.RelPath("", t.path)), filter)
}

// pinReferences moves ch, the references list the peek shows, into
// the bottom panel and closes the peek.
func (a *App) pinReferences(ch *defChoices) {
	if ch == nil || ch.title != "references" || len(ch.locs) == 0 {
		return
	}
	a.pushReferenceRun(&referenceRun{
		choices: ch,
		from:    ch.from,
		version: a.referenceDocVersion(ch.from),
		symbol:  a.referenceSymbol(ch.from),
	})
	a.term.focus = nil
	a.term.setLayout(true, a.term.maximized, panelReferences)
	a.setChoices(nil)
}

// pinReferencesCommand runs Pin References: the references list the
// peek already shows is pinned where it is; without one, references at
// the caret are asked for and pinned when they arrive.
func (a *App) pinReferencesCommand() {
	if a.choices != nil && a.choices.title == "references" && len(a.choices.locs) > 0 {
		a.pinReferences(a.choices)
		return
	}
	a.findUsagesPinned()
}

// findUsagesPinned asks for references at the caret, as Find References
// does, but puts the results in the panel instead of a peek.
func (a *App) findUsagesPinned() {
	g, d, path, buf, pos, ok := a.activeNavContext()
	if !ok || g == nil || buf == nil {
		return
	}
	rl := &a.references
	defer rl.refreshView()
	snap := buf.Snapshot()
	from := nav.Entry{Path: path, Line: pos.Line, ByteColumn: pos.Col}
	line := snap.Line(pos.Line)
	rl.fromG, rl.fromD, rl.pending = g, d, false
	rl.symbol = symbolAt(line, pos.Col)
	version := snap.Version()
	if d == nil {
		if staticnav.SupportsLanguage(path) {
			a.term.focus = nil
			a.term.setLayout(true, a.term.maximized, panelReferences)
			a.staticFallbackPinnedReferences(g, from, path, snap, pos, version)
		}
		return
	}
	m := a.serverFor(d.path)
	if m == nil {
		if staticnav.SupportsLanguage(d.path) {
			a.term.focus = nil
			a.term.setLayout(true, a.term.maximized, panelReferences)
			a.staticFallbackPinnedReferences(g, from, d.path, snap, pos, version)
			return
		}
		rl.noServer = true
		a.term.focus = nil
		a.term.setLayout(true, a.term.maximized, panelReferences)
		return
	}
	rl.noServer = false
	if !a.workspaceTrusted() {
		a.term.focus = nil
		a.term.setLayout(true, a.term.maximized, panelReferences)
		if staticnav.SupportsLanguage(d.path) {
			a.requestTrust(func() { a.findUsagesPinned() })
			a.staticFallbackPinnedReferences(g, from, d.path, snap, pos, version)
			return
		}
		rl.pending = true
		a.requestTrust(func() { a.findUsagesPinned() })
		return
	}
	a.term.setLayout(a.term.open, false, a.term.view)
	a.cancelNav()
	rl.loading, rl.err = true, nil
	a.term.focus = nil
	a.term.setLayout(true, a.term.maximized, panelReferences)
	ctx, cancel := context.WithTimeout(a.wsCtx, 20*time.Second)
	a.navCancel = cancel
	a.finding = true
	a.findingLabel = "Finding references…"
	seq, gen := a.navSeq, a.gen
	a.safeGo("app/references/findUsagesPinned", func() {
		defer cancel()
		c, err := m.Get(ctx)
		var locations []lsp.Location
		enc := ""
		if err == nil {
			err = m.Sync(ctx, c, d.uri, snap)
		}
		if err == nil {
			enc = c.Encoding()
			at := lsp.Position{Line: pos.Line, Character: lsp.ColumnToLSP(line, pos.Col, enc)}
			if client, ok := c.(interface {
				References(context.Context, string, lsp.Position) ([]lsp.Location, error)
			}); ok {
				locations, err = client.References(ctx, d.uri, at)
			} else {
				err = errors.New("this language server does not support references")
			}
		}
		targets, _ := targetsOf(locations)
		a.post.Post(func() {
			defer a.references.refreshView()
			if a.gen != gen || a.navSeq != seq {
				return
			}
			a.finding = false
			a.findingLabel = ""
			a.navCancel = nil
			rl.loading = false
			if d.buf.Version() != version {
				return
			}
			if (err != nil || len(targets) == 0) && !errors.Is(err, context.Canceled) && staticnav.SupportsLanguage(d.path) {
				a.staticFallbackPinnedReferences(g, from, d.path, snap, pos, version)
				return
			}
			if err != nil {
				rl.err = err
				return
			}
			if len(targets) == 0 {
				a.referencesEmpty = true
				return
			}
			ch := &defChoices{g: g, from: from, enc: enc, locs: targets, title: "references"}
			a.setGitPeek(nil)
			a.pushReferenceRun(&referenceRun{
				choices:   ch,
				from:      from,
				version:   version,
				symbol:    rl.symbol,
				collapsed: make(map[string]bool),
			})
			a.loadRelatedPreviews(ch)
			a.selectRelated(ch, ch.selected)
		})
	})
}

// symbolAt is the identifier at col of line, for labelling a pinned list.
func symbolAt(line string, col int) string {
	isWord := func(r byte) bool {
		return r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= 0x80
	}
	col = min(col, len(line))
	start := col
	for start > 0 && isWord(line[start-1]) {
		start--
	}
	end := col
	for end < len(line) && isWord(line[end]) {
		end++
	}
	return line[start:end]
}

// pushReferenceRun shows run in the panel and remembers it, dropping the
// oldest past maxReferenceRuns and clearing the last request's state.
func (a *App) pushReferenceRun(run *referenceRun) {
	rl := &a.references
	defer rl.refreshView()
	if run.collapsed == nil {
		run.collapsed = make(map[string]bool)
	}
	rl.runs = append([]*referenceRun{run}, rl.runs...)
	if len(rl.runs) > maxReferenceRuns {
		rl.runs = rl.runs[:maxReferenceRuns]
	}
	rl.filter, rl.cursor = "", -1
	if rl.input != nil {
		rl.input.Set("")
	}
	rl.read = make(map[int]bool)
	rl.err, rl.noServer, rl.pending = nil, false, false
	a.referencesEmpty = false
	if len(run.choices.locs) > maxReferencePreviews {
		// Loading previews for every hit of a huge list is memory the
		// panel does not need; the run keeps its rows without them.
		for i := range run.choices.locs[maxReferencePreviews:] {
			run.choices.locs[maxReferencePreviews+i].preview = nil
		}
	}
}

// referenceDocVersion is the version of the document the run was asked
// from, so a stale list — asked before an edit — can be dropped.
func (a *App) referenceDocVersion(from nav.Entry) uint64 {
	if d := a.docs[from.Path]; d != nil && d.buf != nil {
		return d.buf.Version()
	}
	return 0
}

// referenceSymbol is the word at the position the run was asked from,
// the ByteColumn the request recorded.
func (a *App) referenceSymbol(from nav.Entry) string {
	if d := a.docs[from.Path]; d != nil && d.buf != nil {
		snap := d.buf.Snapshot()
		if from.Line >= 0 && from.Line < snap.LineCount() {
			return symbolAt(snap.Line(from.Line), from.ByteColumn)
		}
	}
	return ""
}

// referencesStale reports whether the document the run was asked from
// changed since: an edit made the list's positions unreliable.
func (a *App) referencesStale(run *referenceRun) bool {
	if run == nil {
		return false
	}
	d := a.docs[run.from.Path]
	if d == nil || d.buf == nil {
		return false
	}
	return d.buf.Version() != run.version
}

func (a *App) dropStaleReferences() {
	rl := &a.references
	n := len(rl.runs)
	rl.runs = slices.DeleteFunc(rl.runs, a.referencesStale)
	if len(rl.runs) != n {
		rl.refreshView()
	}
}

// referenceAdvance marks the cursor's row read and walks to the next
// unread row, wrapping past read ones. Space on a row is this.
func (a *App) referenceAdvance() {
	rl := &a.references
	run := rl.activeRun()
	if run == nil || len(run.choices.locs) == 0 {
		return
	}
	ch := run.choices
	if rl.cursor >= 0 && rl.cursor < len(ch.locs) {
		rl.read[rl.cursor] = true
	}
	next := -1
	for i := 1; i <= len(ch.locs); i++ {
		j := (rl.cursor + i) % len(ch.locs)
		if !rl.read[j] && referenceMatches(ch, j, strings.ToLower(strings.TrimSpace(rl.filter))) {
			next = j
			break
		}
	}
	if next < 0 {
		next = (rl.cursor + 1) % len(ch.locs)
	}
	rl.cursor = next
	a.selectRelated(ch, next)
	rl.refreshSelection()
}

// referenceMove walks the cursor without marking read, as Up and Down.
func (a *App) referenceMove(delta int) {
	rl := &a.references
	run := rl.activeRun()
	if run == nil || len(run.choices.locs) == 0 {
		return
	}
	ch := run.choices
	filter := strings.ToLower(strings.TrimSpace(rl.filter))
	for i := 1; i <= len(ch.locs); i++ {
		j := (rl.cursor + delta*i + len(ch.locs)) % len(ch.locs)
		if referenceMatches(ch, j, filter) {
			rl.cursor = j
			a.selectRelated(ch, j)
			rl.refreshSelection()
			return
		}
	}
}

// activeRun is the list the panel shows, or nil with none pinned yet.
func (rl *referenceList) activeRun() *referenceRun {
	if len(rl.runs) == 0 {
		return nil
	}
	return rl.runs[0]
}

// referenceShowRun restores a recent list, as its clock menu asks.
func (a *App) referenceShowRun(run *referenceRun) {
	if run == nil || a.referencesStale(run) {
		return
	}
	rl := &a.references
	defer rl.refreshView()
	for i, r := range rl.runs {
		if r == run {
			rl.runs = append([]*referenceRun{r}, append(slices.Clone(rl.runs[:i]), rl.runs[i+1:]...)...)
			break
		}
	}
	rl.filter, rl.cursor = "", -1
	if rl.input != nil {
		rl.input.Set("")
	}
	rl.read = make(map[int]bool)
	rl.err, rl.noServer = nil, false
	a.referencesEmpty = false
}

// referencesView draws the pinned references panel: a filter field with
// the recents menu, a count, and the shared reference list of the active
// run, over which Space walks the rows as a reading queue.
func (rl *referenceList) refreshView() {
	if rl.revision != nil {
		rl.revision.Set(rl.revision.Peek() + 1)
	}
}

func (rl *referenceList) refreshSelection() {
	if rl.selection != nil {
		rl.selection.Set(rl.selection.Peek() + 1)
	}
}

func (a *App) referencesView() {
	rl := &a.references
	if rl.input == nil {
		rl.input = ui.NewSignal(rl.filter)
		rl.revision = ui.NewSignal(0)
		rl.selection = ui.NewSignal(0)
	}
	pal := colors()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(6, 12), s.Gap(8), s.Align(s.Center), s.BorderColor(pal.Hairline), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			clock := ui.ButtonBase().Label(locales.MsgRecentReferenceLists()).Tooltip(locales.MsgRecentReferenceLists()).Style(s.Width(22), s.Height(22), s.Radius(6), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).KeepFocus()
			clock.Style(hoverBackground(pillColor))
			clock.Children(func() { symbolIcon(icons.Clock, 13, pal.Muted) })
			clock.Menu(func(m *ui.Menu) {
				if len(rl.runs) == 0 {
					m.Item(locales.MsgNoRecentLists()).Disabled(true)
					return
				}
				for _, r := range rl.runs {
					item := m.Item(r.label())
					if r == rl.activeRun() {
						item.Checked(true)
					}
					item.OnClick(func() { a.referenceShowRun(r) })
				}
			})
			ui.SearchField(rl.input).OnChange(func() {
				rl.filter = rl.input.Peek()
				rl.cursor = -1
				rl.refreshView()
			}).Placeholder(locales.MsgFilterByPathSymbolOrLineText()).Label(locales.MsgFilterReferences()).
				Style(s.Width(s.Fill), s.Height(26), s.FontSize(12)).Ref(&rl.field)
			ui.Dynamic(func() {
				rl.revision.Get()
				run := rl.activeRun()
				if rl.loading {
					ui.Spinner()
				}
				if run != nil {
					n, files := referenceCount(run.choices, rl.filter)
					ui.Text(locales.MsgReferencesCountDInDFiles(fmt.Sprint(n), fmt.Sprint(files))).Style(s.FontSize(12), s.TextColor(pal.Muted), s.SingleLine(true), s.NoShrink(true))
				}
			})

		})
		ui.Dynamic(func() {
			rl.revision.Get()
			a.trustSignal().Get()
			run := rl.activeRun()
			switch {
			case rl.err != nil:
				ui.Row().Style(s.Width(s.Fill), s.Padding(6, 12), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(rl.err.Error()).Style(s.FontSize(12), s.TextColor(pal.Err), s.Grow(1), s.Shrink(1))
					ui.Button(locales.MsgRetry()).Label(locales.MsgRetry()).OnClick(func() {
						rl.err = nil
						a.findUsagesPinned()
					})
				})
			case rl.noServer:
				ui.Text(locales.MsgNoLanguageServerIsConfiguredForThisFile()).Style(s.FontSize(12), s.TextColor(pal.Muted), s.Padding(12))
			case rl.pending && a.trustAsk:
				ui.Column().Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(8)).Children(func() {
					ui.Text(a.trustBannerLead()).Style(s.FontSize(12), s.FontWeight(600), s.Width(s.Fill))
					ui.Text(locales.TrustBannerDetail()).Style(s.FontSize(11), s.TextColor(pal.Muted), s.Width(s.Fill))
					ui.Row().Style(s.Gap(8)).Children(func() {
						ui.Button(a.trustButtonLabel()).Label(a.trustButtonLabel()).OnClick(a.trust)
						ui.Button(locales.NotNow()).Label(locales.NotNow()).OnClick(func() {
							rl.pending = false
							a.dismissTrust()
						})
					})
				})
			case run == nil && a.referencesEmpty:
				ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Padding(12), s.Gap(4)).Children(func() {
					ui.Text(locales.MsgNoReferencesFound()).Style(s.FontSize(12))
					ui.Text(locales.MsgReferencesMayMissUnopened()).Style(s.FontSize(11), s.TextColor(pal.Muted))
				})
			case run == nil:
				ui.Text(locales.MsgNoPinnedReferences()).Style(s.FontSize(12), s.TextColor(pal.Muted), s.Padding(12))
			default:
				ch := run.choices
				box := ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Overflow(s.Clip)).Focusable().Label(locales.MsgNavigationResults())
				box.Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
						ui.Column().Style(s.Grow(2), s.Height(s.Fill), s.Overflow(s.Clip)).Children(func() {
							ui.DynamicOn(func() *editor.State {
								rl.selection.Get()
								return ch.previewEditor
							}, func(preview *editor.State) {
								if preview == nil {
									message := "Loading code preview…"
									if ch.buffers != nil {
										message = "Code preview unavailable"
									}
									ui.Text(message).Style(s.FontSize(12), s.TextColor(mutedColor), s.Padding(12))
								} else {
									editor.View(preview).Key("reference-code").Style(s.Grow(1), s.Width(s.Fill))
								}
							})
						})
						ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.BorderColor(pal.Separator), s.BorderWidth(0, 0, 0, 1)).Children(func() {
							ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Label(locales.MsgNavigationResults()).Children(func() {
								ui.Column().Style(s.Width(s.Fill)).Children(func() {
									ui.Dynamic(func() {
										rl.selection.Get()
										a.relatedList(ch, run.collapsed, rl.filter, rl.read,
											func(i int) {
												box.Focus(ui.FocusOptions{PreventScroll: true})
												rl.cursor = i
												a.selectRelated(ch, i)
												rl.refreshSelection()
											},
											func(i int) { a.jump(ch.g, ch.from, ch.locs[i], ch.enc) })
									})
								})
							})
						})
					})
				})
				ui.Effect(func() { rl.focused = box.FocusWithin() })
				box.OnShortcut(0, ui.KeySpace, func() { box.Focus(); a.referenceAdvance() })
				box.OnShortcut(0, ui.KeyDown, func() { box.Focus(); a.referenceMove(1) })
				box.OnShortcut(0, ui.KeyUp, func() { box.Focus(); a.referenceMove(-1) })
				box.OnShortcut(0, ui.KeyEnter, func() {
					if rl.cursor >= 0 && rl.cursor < len(ch.locs) {
						a.jump(ch.g, ch.from, ch.locs[rl.cursor], ch.enc)
					}
				})
			}
		})
	})
}

// referenceCount is the rows passing filter and the files they are in.
func referenceCount(ch *defChoices, filter string) (n, files int) {
	filter = strings.ToLower(strings.TrimSpace(filter))
	seen := map[string]bool{}
	for i, t := range ch.locs {
		if !referenceMatches(ch, i, filter) {
			continue
		}
		n++
		if !seen[t.path] {
			seen[t.path] = true
			files++
		}
	}
	return n, files
}
