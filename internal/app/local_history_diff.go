package app

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/localhistory"
)

const localHistoryDiffPrefix = diffTabPrefix + "local-history:"

// localHistoryAsyncBytes is when building a snapshot diff is enough
// work to move off the UI thread.
const localHistoryAsyncBytes = 128 << 10

type localHistoryView struct {
	viewRevision      *ui.Signal[uint64]
	selectionRevision *ui.Signal[uint64]
	path              string
	name              string
	doc               *doc
	buffer            *editor.Buffer
	version           uint64
	currentText       string
	snapshots         []localhistory.Snapshot
	selected          int
	selectSeq         uint64
	state             *editor.DiffState
	loading           bool
	loadErr           error
	targetErr         string
	pickerOpen        *ui.Signal[bool]
	seq               uint64
	restored          bool
}

func localHistoryTab(path string) string { return localHistoryDiffPrefix + path }

func (a *App) showActiveLocalHistory() {
	if a.focus == nil {
		return
	}
	if d := a.docs[a.activePath()]; d != nil {
		a.showLocalHistory(a.focus, d)
	}
}

func (a *App) showLocalHistory(g *group, d *doc) {
	if g == nil || !a.localHistorySupported(d) {
		a.fail(localHistoryText("localHistoryUnsupported"))
		return
	}
	if st := g.eds[d.path]; st == nil || st.Buffer != d.buf {
		return
	}
	key := localHistoryTab(d.path)
	if v := g.diffs[key]; v != nil && v.localHistory != nil {
		a.activateIn(g, key)
		a.refreshLocalHistory(g, key, v)
		return
	}
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	lh := &localHistoryView{path: d.path, name: d.name, doc: d, buffer: d.buf, version: d.buf.Version(), currentText: d.buf.Snapshot().String(), selected: -1, loading: true}
	v := &gitDiffTab{name: d.name, localHistory: lh}
	g.diffs[key] = v
	g.addTab(key, len(g.order))
	a.activateIn(g, key)
	a.loadLocalHistory(v, "")
}

func (a *App) loadLocalHistory(v *gitDiffTab, keepID string) {
	lh := v.localHistory
	lh.seq++
	defer bumpGitView(lh.viewRevision)
	seq := lh.seq
	lh.loading, lh.loadErr = true, nil
	if a.localHistoryStore == nil {
		lh.loading, lh.loadErr = false, a.localHistoryErr
		return
	}
	store, path, post := a.localHistoryStore, lh.path, a.post.Post
	a.safeGo("app/local_history_diff/loadLocalHistory", func() {
		snapshots, err := store.List(path)
		post(func() {
			if v.localHistory != lh || lh.seq != seq || !a.hasLocalHistoryView(lh) {
				return
			}
			lh.loading, lh.loadErr = false, err
			defer bumpGitView(lh.viewRevision)
			if err != nil {
				return
			}
			lh.snapshots = snapshots
			lh.selected = -1
			if len(snapshots) == 0 {
				lh.state, v.state = nil, nil
				return
			}
			index := 0
			if keepID != "" {
				for i, snap := range snapshots {
					if snap.ID == keepID {
						index = i
						break
					}
				}
			}
			a.selectLocalHistorySnapshot(v, index)
		})
	})
}

func (a *App) hasLocalHistoryView(lh *localHistoryView) bool {
	if lh == nil {
		return false
	}
	key := localHistoryTab(lh.path)
	for _, g := range a.groups() {
		if v := g.diffs[key]; v != nil && v.localHistory == lh {
			return true
		}
	}
	return false
}

func (a *App) selectLocalHistorySnapshot(v *gitDiffTab, index int) {
	if v == nil || v.localHistory == nil || index < 0 || index >= len(v.localHistory.snapshots) {
		return
	}
	lh := v.localHistory
	defer bumpGitView(lh.viewRevision)
	lh.selected = index
	snapshot := lh.snapshots[index]
	if snapshot.Corrupt {
		// Corrupt snapshots never become a diff: there is no trustworthy
		// content to show, and a nil state leaves restore with nothing
		// to apply.
		lh.state, v.state = nil, nil
		return
	}
	lh.selectSeq++
	seq := lh.selectSeq
	lh.state, v.state = nil, nil
	snapshotText, currentText := snapshot.Text, lh.currentText
	hideWhitespace := a.cfg.HideWhitespaceChanges
	lines := strings.Count(snapshotText, "\n") + strings.Count(currentText, "\n")
	if len(snapshotText)+len(currentText) <= localHistoryAsyncBytes && lines <= largeDiffMaxLines {
		state := a.newLocalHistoryDiffState(lh, snapshotText, currentText, hideWhitespace)
		lh.state, v.state = state, state
		return
	}
	a.safeGo("app/local_history_diff/selectLocalHistorySnapshot", func() {
		state := a.newLocalHistoryDiffState(lh, snapshotText, currentText, hideWhitespace)
		a.post.Post(func() {
			if lh.selectSeq != seq || lh.selected != index || !a.hasLocalHistoryView(lh) {
				return
			}
			lh.state, v.state = state, state
			bumpGitView(lh.viewRevision)
		})
	})
}

func (a *App) newLocalHistoryDiffState(lh *localHistoryView, snapshotText, currentText string, hideWhitespace bool) *editor.DiffState {
	old := editor.NewBuffer(snapshotText)
	current := editor.NewBuffer(currentText)
	lang := languageFor(lh.name, snapshotText)
	old.SetLanguage(lang)
	current.SetLanguage(lang)
	state := &editor.DiffState{Theme: a.edTheme, LineSelection: true}
	state.OnLineSelection = func(editor.DiffLineRange) { bumpGitView(lh.selectionRevision) }
	setBufferDiffWhitespace(state, old, current, hideWhitespace)
	a.applyDiffPrefs(state)
	disableInlineForLargeDiff(state)
	state.LineSelection = !hideWhitespace
	state.GoToHunk(0)
	return state
}

func (a *App) currentLocalHistoryDoc(lh *localHistoryView) *doc {
	if lh == nil {
		return nil
	}
	d := a.docs[lh.path]
	if d == nil || d.loading || !a.localHistorySupported(d) {
		return nil
	}
	return d
}

func (a *App) localHistoryTargetCurrent(lh *localHistoryView) bool {
	d := a.currentLocalHistoryDoc(lh)
	return d != nil && d == lh.doc && d.buf == lh.buffer && d.buf.Version() == lh.version
}

func (a *App) refreshLocalHistory(g *group, key string, v *gitDiffTab) {
	if v == nil || v.localHistory == nil {
		return
	}
	lh := v.localHistory
	d := a.currentLocalHistoryDoc(lh)
	if d == nil {
		lh.targetErr = localHistoryText("localHistoryTargetClosed")
		return
	}
	keepID := ""
	if lh.selected >= 0 && lh.selected < len(lh.snapshots) {
		keepID = lh.snapshots[lh.selected].ID
	}
	lh.doc, lh.buffer = d, d.buf
	lh.version, lh.currentText = d.buf.Version(), d.buf.Snapshot().String()
	lh.targetErr = ""
	a.loadLocalHistory(v, keepID)
}

func (a *App) restoreLocalHistorySelected(g *group, key string, v *gitDiffTab) {
	if v == nil || v.localHistory == nil {
		return
	}
	lh := v.localHistory
	if lh.loading || lh.loadErr != nil || lh.targetErr != "" || !a.localHistoryTargetCurrent(lh) {
		return
	}
	if lh.selected >= 0 && lh.selected < len(lh.snapshots) && lh.snapshots[lh.selected].Corrupt {
		// Integrity failures are final: no edit derived from corrupt
		// bytes may reach the buffer, whatever the diff state says.
		return
	}
	edits := localHistorySelectedEdits(lh.state)
	if len(edits) == 0 {
		return
	}
	before := lh.buffer.Snapshot().String()
	now := time.Now()
	a.writeLocalHistory(lh.doc, before, now)
	if !applyLocalHistoryEdits(lh.buffer, lh.version, edits) {
		return
	}
	lh.doc.localHistoryVer = lh.buffer.Version()
	lh.doc.localHistorySaved = now.Add(time.Nanosecond)
	a.writeLocalHistory(lh.doc, lh.buffer.Snapshot().String(), lh.doc.localHistorySaved)
	a.onDocBufferEdited(lh.doc, false)
	lh.version, lh.currentText = lh.buffer.Version(), lh.buffer.Snapshot().String()
	a.selectLocalHistorySnapshot(v, lh.selected)
	lh.restored = true
	a.flash(localHistoryText("localHistoryRestored"))
}

func applyLocalHistoryEdits(buffer *editor.Buffer, version uint64, edits []editor.Edit) bool {
	if buffer == nil || buffer.Version() != version || len(edits) == 0 {
		return false
	}
	sort.SliceStable(edits, func(i, j int) bool {
		if edits[i].Start == edits[j].Start {
			return edits[i].End > edits[j].End
		}
		return edits[i].Start > edits[j].Start
	})
	buffer.Transact(func() {
		for _, edit := range edits {
			buffer.Edit(edit)
		}
	})
	return true
}

func (a *App) cloneLocalHistoryTab(v *gitDiffTab) *gitDiffTab {
	if v == nil || v.localHistory == nil {
		return nil
	}
	source := v.localHistory
	clone := *source
	clone.snapshots = append([]localhistory.Snapshot(nil), source.snapshots...)
	clone.state = nil
	clone.pickerOpen, clone.viewRevision = nil, nil
	clone.selectionRevision = nil
	clone.loading = false
	clone.loadErr = nil
	copy := &gitDiffTab{name: v.name, localHistory: &clone}
	if source.selected >= 0 {
		a.selectLocalHistorySnapshot(copy, source.selected)
	}
	return copy
}

func localHistoryLineCount(text string) int {
	if text == "" {
		return 0
	}
	count := strings.Count(text, "\n")
	if !strings.HasSuffix(text, "\n") {
		count++
	}
	return count
}

type localHistoryLineSpan struct {
	start int
	end   int
	text  string
}

func localHistoryLineSpans(text string) []localHistoryLineSpan {
	var lines []localHistoryLineSpan
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			lines = append(lines, localHistoryLineSpan{start: start, end: i + 1, text: text[start : i+1]})
			start = i + 1
		}
	}
	if start < len(text) {
		lines = append(lines, localHistoryLineSpan{start: start, end: len(text), text: text[start:]})
	}
	return lines
}

func localHistorySelectedEdits(state *editor.DiffState) []editor.Edit {
	if state == nil {
		return nil
	}
	selection, ok := state.SelectedLines()
	if !ok || selection.End < selection.Start {
		return nil
	}
	oldText, newText := state.Old.Snapshot().String(), state.New.Snapshot().String()
	oldLines, newLines := localHistoryLineSpans(oldText), localHistoryLineSpans(newText)
	var edits []editor.Edit
	for _, hunk := range state.Hunks() {
		oldCount, newCount := hunk.OldEnd-hunk.OldStart, hunk.NewEnd-hunk.NewStart
		paired := min(oldCount, newCount)
		if selection.Side == editor.DiffOld {
			var pairedEdits []editor.Edit
			for offset := 0; offset < paired; offset++ {
				oldLine, newLine := hunk.OldStart+offset, hunk.NewStart+offset
				if oldLine < selection.Start || oldLine > selection.End || oldLine >= len(oldLines) || newLine >= len(newLines) {
					continue
				}
				text := oldLines[oldLine].text
				if !strings.HasSuffix(text, "\n") && newLines[newLine].end < len(newText) {
					text += "\n"
				}
				pairedEdits = append(pairedEdits, editor.Edit{Start: newLines[newLine].start, End: newLines[newLine].end, Text: text})
			}
			edits = append(edits, pairedEdits...)
			var tail strings.Builder
			for oldLine := hunk.OldStart + paired; oldLine < hunk.OldEnd; oldLine++ {
				if oldLine >= selection.Start && oldLine <= selection.End && oldLine >= 0 && oldLine < len(oldLines) {
					tail.WriteString(oldLines[oldLine].text)
				}
			}
			if tail.Len() > 0 {
				at := len(newText)
				if hunk.NewEnd < len(newLines) {
					at = newLines[hunk.NewEnd].start
				}
				text := tail.String()
				if at < len(newText) && !strings.HasSuffix(text, "\n") {
					text += "\n"
				} else if at == len(newText) && at > 0 && !strings.HasPrefix(text, "\n") {
					preceding := newText[:at]
					for i := len(pairedEdits) - 1; i >= 0; i-- {
						edit := pairedEdits[i]
						preceding = preceding[:edit.Start] + edit.Text + preceding[edit.End:]
					}
					if !strings.HasSuffix(preceding, "\n") {
						text = "\n" + text
					}
				}
				edits = append(edits, editor.Edit{Start: at, End: at, Text: text})
			}
		} else if selection.Side == editor.DiffNew {
			first, last := max(hunk.NewStart, selection.Start), min(hunk.NewEnd, selection.End+1)
			if first >= last || first < 0 || last > len(newLines) {
				continue
			}
			var replacement strings.Builder
			for newLine := first; newLine < last; newLine++ {
				oldOffset := newLine - hunk.NewStart
				if oldOffset >= paired {
					continue
				}
				oldLine := hunk.OldStart + oldOffset
				if oldLine < 0 || oldLine >= len(oldLines) {
					continue
				}
				text := oldLines[oldLine].text
				if !strings.HasSuffix(text, "\n") && newLines[newLine].end < len(newText) {
					text += "\n"
				}
				replacement.WriteString(text)
			}
			start, end := newLines[first].start, newLines[last-1].end
			text := replacement.String()
			reachesEOF := last == len(newLines) && end == len(newText)
			if reachesEOF {
				wantFinalNewline := strings.HasSuffix(oldText, "\n")
				prefix := newText[:start]
				if wantFinalNewline && !strings.HasSuffix(prefix+text, "\n") {
					text += "\n"
				} else if !wantFinalNewline && strings.HasSuffix(prefix+text, "\n") {
					if strings.HasSuffix(text, "\n") {
						text = strings.TrimSuffix(text, "\n")
					} else if start > 0 && strings.HasSuffix(prefix, "\n") {
						start--
					}
				}
			} else if end < len(newText) && text != "" && !strings.HasSuffix(text, "\n") {
				text += "\n"
			}
			edits = append(edits, editor.Edit{Start: start, End: end, Text: text})
		}
	}
	return edits
}

func (a *App) localHistoryContent(g *group, v *gitDiffTab) {
	lh := v.localHistory
	if lh.viewRevision == nil {
		lh.viewRevision = ui.NewSignal(uint64(0))
	}
	ui.DynamicOn(lh.viewRevision.Get, func(uint64) { a.localHistoryDocument(g, v) })
}

func (a *App) localHistoryDocument(g *group, v *gitDiffTab) {
	lh := v.localHistory
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(32), s.Padding(0, 12), s.Gap(8), s.Align(s.Center), s.BorderColor(separatorColor), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			symbolIcon(icons.Clock, 14, s.Palette.Accent)
			ui.Text(localHistoryText("localHistoryTab")).Style(s.FontSize(12), s.FontWeight(s.Bold))
			ui.Text("·").Style(s.TextColor(dimColor))
			ui.Text(filepath.Base(lh.path)).Style(s.FontSize(12), s.TextColor(mutedColor), s.SingleLine(true), s.Ellipsis("…"))
			ui.Box().Style(s.Grow(1))
			ui.Text(localHistoryText("localHistoryLocalOnly")).Style(s.FontSize(11), s.TextColor(mutedColor), s.SingleLine(true))
		})
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case lh.loading:
			ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
				ui.Spinner()
				ui.Text(localHistoryText("localHistoryLoading")).Style(s.FontSize(13), s.TextColor(mutedColor))
			})
		case lh.loadErr != nil:
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
				ui.Text(localHistoryText("localHistoryLoadError")+lh.loadErr.Error()).Style(s.FontSize(13), s.TextColor(errColor))
				ui.Button(localHistoryText("localHistoryRetry")).OnClick(func() {
					a.refreshLocalHistory(g, g.active, v)
				})
			})
		case len(lh.snapshots) == 0:
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
				ui.Text(localHistoryText("localHistoryNoSnapshots")).Style(s.FontSize(15), s.TextColor(mutedColor))
				ui.Text(localHistoryText("localHistoryNoSnapshotsDetail")).Style(s.FontSize(12), s.TextColor(dimColor))
			})
		default:
			if lh.state != nil && a.diffChangesHidden(lh.state) {
				a.hiddenWhitespaceDiff()
			} else if lh.state != nil {
				a.activityRegion(ui.Column(), lh.path, true).Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
					view := editor.DiffView(lh.state).Style(s.Grow(1), s.Width(s.Fill))
					if a.focusGroupTarget == g {
						view.Focus()
					}
					if a.focusGroupTarget == nil && view.FocusWithin() {
						a.observeFocusedGroup(g)
					}
				})
			} else if lh.selected >= 0 && lh.selected < len(lh.snapshots) && lh.snapshots[lh.selected].Corrupt {
				ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
					ui.Text(localHistoryText("localHistoryCorrupt")).Style(s.FontSize(13), s.TextColor(errColor))
					ui.Text(localHistoryText("localHistoryCorruptDetail")).Style(s.FontSize(12), s.TextColor(dimColor))
				})
			} else {
				ui.Box().Style(s.Grow(1))
			}
		}
		a.localHistoryStatusBar(g, v)
	})
}

func (a *App) localHistoryStatusBar(g *group, v *gitDiffTab) {
	lh := v.localHistory
	palette := colors()
	if lh.selectionRevision == nil {
		lh.selectionRevision = ui.NewSignal(uint64(0))
	}
	ui.Row().Style(s.Width(s.Fill), s.Height(30), s.Padding(0, 8), s.Gap(7), s.Align(s.Center), s.BorderColor(palette.Separator), s.Background(palette.Editor), s.BorderWidth(1, 0, 0, 0)).Children(func() {
		selectedLabel := localHistoryText("localHistoryChooseSnapshot")
		if lh.selected >= 0 && lh.selected < len(lh.snapshots) {
			selectedLabel = lh.snapshots[lh.selected].CreatedAt.Local().Format("2006-01-02 15:04:05")
		}
		picker := ui.ButtonBase().Key("local-history-snapshot").Label(selectedLabel).Tooltip(localHistoryText("localHistoryChooseSnapshot")).
			Style(s.Height(22), s.Padding(0, 8), s.Radius(11)).KeepFocus().Disabled(lh.loading || len(lh.snapshots) == 0)
		picker.Style(s.Background(palette.WarnBg))
		picker.Children(func() {
			ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
				ui.Text(selectedLabel).Style(s.FontSize(11), s.TextColor(palette.Text), s.SingleLine(true), s.Ellipsis("…"))
				symbolIcon(icons.Chevron, 9, palette.Muted)
			})
		})
		if lh.pickerOpen == nil {
			lh.pickerOpen = ui.NewSignal(false)
		}
		picker.PopoverMenuButton(func(menu *ui.Menu) {
			for i, snapshot := range lh.snapshots {
				label := snapshot.CreatedAt.Local().Format("2006-01-02 15:04:05")
				if snapshot.Corrupt {
					label += "  ·  " + localHistoryText("localHistoryCorruptTag")
				} else {
					lines := localHistoryFormat("localHistorySnapshotLines", map[string]any{"lines": localHistoryLineCount(snapshot.Text)})
					label = fmt.Sprintf("%s  ·  %s", label, lines)
				}
				menu.Item(label).OnClick(func() {
					a.selectLocalHistorySnapshot(v, i)
				})
			}
		}, ui.PopoverMenuButtonOptions{Open: lh.pickerOpen, Panel: popoverMenuPanel()})
		ui.Text("→").Style(s.FontSize(11), s.TextColor(palette.Dim), s.SingleLine(true))
		target := localHistoryText("localHistoryWorkingTree")
		if lh.doc != nil && lh.buffer != nil && lh.buffer.Modified() {
			target = localHistoryText("localHistoryCurrentUnsaved")
		}
		ui.Text(target).Style(s.FontSize(11), s.TextColor(palette.Text), s.SingleLine(true))
		ui.Box().Style(s.Grow(1))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if lh.state != nil {
			added, deleted := lh.state.Stats()
			ui.Textf("+%d", added).Style(s.FontSize(11), s.TextColor(a.gitStatusColor('A')), s.SingleLine(true))
			ui.Textf("−%d", deleted).Style(s.FontSize(11), s.TextColor(a.gitStatusColor('D')), s.SingleLine(true))
		}
		canRestore := func() bool {
			lh.selectionRevision.Get()
			return a.localHistoryTargetCurrent(lh) && !lh.loading && lh.loadErr == nil && lh.targetErr == "" && len(localHistorySelectedEdits(lh.state)) > 0
		}
		ui.Dynamic(func() {
			lh.selectionRevision.Get()
			if !a.localHistoryTargetCurrent(lh) {
				message := lh.targetErr
				if message == "" {
					message = localHistoryText("localHistoryStale")
				}
				ui.Text(message).Style(s.FontSize(11), s.TextColor(palette.Err), s.SingleLine(true), s.Ellipsis("…"))
			} else if !canRestore() && lh.state != nil && !a.diffChangesHidden(lh.state) {
				ui.Text(localHistoryText("localHistorySelectChangedLines")).Style(s.FontSize(11), s.TextColor(palette.Muted), s.SingleLine(true))
			}
		})
		ui.Button(localHistoryText("localHistoryRefresh")).Disabled(lh.loading).OnClick(func() {
			a.refreshLocalHistory(g, g.active, v)
		})
		ui.Button(localHistoryText("localHistoryRestoreSelected")).
			Tooltip(localHistoryText("localHistorySelectChangedLines")).Disabled(func() bool { return !canRestore() }).OnClick(func() {
			a.restoreLocalHistorySelected(g, g.active, v)
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if lh.restored {
			ui.Button(localHistoryText("localHistoryOpenFile")).OnClick(func() {
				if g.has(lh.path) {
					a.activateIn(g, lh.path)
				} else {
					a.openIn(g, lh.path, goTo{})
				}
			})
		}
	})
}
