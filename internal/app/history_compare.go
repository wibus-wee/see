package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
	"see/locales"
)

const selectionHistoryPrefix = diffTabPrefix + "selection:"

type selectionHistoryView struct {
	viewRevision *ui.Signal[uint64]
	root         string
	path         string
	relPath      string
	startLine    int
	endLine      int
	entries      []git.SelectionHistoryEntry
	selected     int
	diff         *editor.DiffState
	loading      bool
	err          string
	seq          uint64
	scroll       ui.ScrollState
}

func (v *selectionHistoryView) revisionSignal() *ui.Signal[uint64] {
	if v.viewRevision == nil {
		v.viewRevision = ui.NewSignal(uint64(0))
	}
	return v.viewRevision
}

// compareWithPreviousVersion compares the active file with HEAD when local
// changes exist (including unsaved edits), or with the previous commit in the
// file's history when it matches HEAD.
func (a *App) compareWithPreviousVersion() {
	if a.focus == nil {
		return
	}
	d := a.docs[a.activePath()]
	if d == nil || d.buf == nil || d.untitled {
		return
	}
	rel, ok := a.gitRelPath(d.path)
	if !ok || a.git.root == "" {
		a.fail(locales.MsgNoHistoryFor() + a.workspacePath(d.path) + locales.MsgNotInTheRepository())
		return
	}
	g := a.focus
	root, gen, current := a.git.root, a.gen, d.buf.Snapshot().String()
	ctx := a.gitCtx()
	if ctx == nil {
		ctx = context.Background()
		if !a.workspaceTrusted() {
			ctx = git.WithUntrusted(ctx)
		}
	}
	slashed := filepath.ToSlash(rel)
	a.safeGo("app/history_compare/compareWithPreviousVersion", func() {
		commits, err := git.LogFile(ctx, root, false, 0, 2, slashed)
		var targetHash string
		if err == nil && len(commits) > 0 {
			headText, headErr := git.FileAtCommit(ctx, root, slashed, commits[0].Hash)
			if headErr != nil {
				err = headErr
			} else if string(headText) == current {
				if len(commits) >= 2 {
					targetHash = commits[1].Hash
				}
			} else {
				targetHash = commits[0].Hash
			}
		}
		a.post.Post(func() {
			if a.gen != gen || a.git.root != root {
				return
			}
			if err != nil {
				a.fail(err.Error())
				return
			}
			if targetHash == "" {
				a.fail(locales.MsgNoPreviousVersion())
				return
			}
			a.showRevision(g, d, targetHash)
		})
	})
}

func (a *App) showSelectionHistory() {
	if a.focus == nil {
		return
	}
	d := a.docs[a.activePath()]
	st := a.activeEditor()
	if d == nil || d.buf == nil || d.untitled || st == nil {
		return
	}
	rel, ok := a.gitRelPath(d.path)
	if !ok || a.git.root == "" {
		a.fail(locales.MsgNoHistoryFor() + a.workspacePath(d.path) + locales.MsgNotInTheRepository())
		return
	}
	sel := st.Selection()
	startLine := st.CursorPos().Line + 1
	endLine := startLine
	if !sel.Empty() {
		startLine = d.buf.Pos(sel.Start()).Line + 1
		endPos := d.buf.Pos(sel.End())
		endLine = endPos.Line + 1
		if endPos.Col == 0 && endLine > startLine {
			endLine--
		}
	}
	a.openSelectionHistory(a.focus, d.path, filepath.ToSlash(rel), startLine, endLine)
}

func (a *App) openSelectionHistory(g *group, absPath, relPath string, startLine, endLine int) {
	if g == nil || a.git.root == "" || relPath == "" {
		return
	}
	key := selectionHistoryPrefix + absPath
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	v := &selectionHistoryView{
		viewRevision: ui.NewSignal(uint64(0)),
		root:         a.git.root,
		path:         absPath,
		relPath:      relPath,
		startLine:    max(1, startLine),
		endLine:      max(max(1, startLine), endLine),
		loading:      true,
		scroll:       *ui.NewScrollState(),
	}
	tabName := fmt.Sprintf("%s:%d–%d", filepath.Base(absPath), v.startLine, v.endLine)
	if v.startLine == v.endLine {
		tabName = fmt.Sprintf("%s:%d", filepath.Base(absPath), v.startLine)
	}
	g.diffs[key] = &gitDiffTab{name: tabName, root: a.git.root, selectionHistory: v}
	if !g.has(key) {
		g.addTab(key, len(g.order))
	}
	a.activateIn(g, key)
	a.term.setLayout(a.term.open, false, a.term.view)
	a.loadSelectionHistory(v)
}

func (a *App) loadSelectionHistory(v *selectionHistoryView) {
	if v == nil || v.root == "" {
		return
	}
	v.seq++
	seq, gen, root, rel, startLine, endLine := v.seq, a.gen, v.root, v.relPath, v.startLine, v.endLine
	ctx := a.gitCtx()
	if ctx == nil {
		ctx = context.Background()
		if !a.workspaceTrusted() {
			ctx = git.WithUntrusted(ctx)
		}
	}
	a.safeGo("app/history_compare/loadSelectionHistory", func() {
		entries, err := git.LogSelection(ctx, root, rel, startLine, endLine, 30)
		a.post.Post(func() {
			if a.gen != gen || v.seq != seq {
				return
			}
			v.loading = false
			if err != nil {
				v.err = gitErrLine(err)
				bumpGitView(v.revisionSignal())
				return
			}
			v.entries = entries
			v.selected = 0
			a.selectSelectionHistoryEntry(v, 0)
		})
	})
}

func (a *App) selectSelectionHistoryEntry(v *selectionHistoryView, idx int) {
	if v == nil || idx < 0 || idx >= len(v.entries) {
		v.diff = nil
		bumpGitView(v.revisionSignal())
		return
	}
	v.selected = idx
	raw := v.entries[idx].Patch
	patches, err := editor.ParsePatch(raw)
	if err != nil || len(patches) == 0 {
		v.diff = nil
		bumpGitView(v.revisionSignal())
		return
	}
	d := &editor.DiffState{Theme: a.edTheme}
	a.setDiffPatch(d, patches[0], false)
	a.applyDiffPrefs(d)
	d.Editable = false
	v.diff = d
	bumpGitView(v.revisionSignal())
}

func (a *App) selectionHistoryContent(g *group, v *selectionHistoryView) {
	ui.DynamicOn(v.revisionSignal().Get, func(uint64) {
		switch {
		case v.loading:
			ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
				ui.Spinner()
				ui.Text(locales.MsgReadingHistory()).Style(s.FontSize(13), s.TextColor(mutedColor))
			})
		case v.err != "":
			ui.Text(v.err).Style(s.FontSize(13), s.TextColor(errColor), s.Padding(16))
		case len(v.entries) == 0:
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(locales.MsgNoCommits()).Style(s.FontSize(14), s.TextColor(mutedColor))
			})
		default:
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
				ui.ScrollView().Key("sel-hist-list").Style(s.Width(s.Fill), s.Height(168), s.BorderColor(separatorColor), s.BorderWidth(0, 0, 1, 0)).TrackScroll(&v.scroll).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Padding(6, 10), s.Gap(2)).Children(func() {
						for i, e := range v.entries {
							idx := i
							cm := e.Commit
							row := ui.Row().Key(cm.Hash).Style(s.Width(s.Fill), s.Height(26), s.Padding(0, 8), s.Gap(8), s.Align(s.Center), s.Radius(4), s.Cursor(s.CursorPointer))
							if i == v.selected {
								row.Style(s.Background(s.Palette.Accent.Alpha(0.18)))
							} else {
								row.Style(hoverBackground(pillColor))
							}
							row.OnClick(func() { a.selectSelectionHistoryEntry(v, idx) })
							row.Children(func() {
								ui.Text(cm.Short).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(s.Palette.Accent), s.NoShrink(true))
								ui.Text(cm.Subject).Style(s.FontSize(12), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
								ui.Text(strings.TrimSpace(cm.Author)).Style(s.FontSize(11), s.TextColor(mutedColor), s.NoShrink(true))
								ui.Text(blameDate(cm.Date)).Style(s.FontSize(11), s.TextColor(mutedColor), s.NoShrink(true))
							})
						}
					})
				})
				if v.diff != nil {
					editor.DiffView(v.diff).Key("sel-hist-diff").Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))
				} else {
					ui.Text(branchDiffText("gitNoTextDiff")).Style(s.FontSize(12), s.TextColor(mutedColor), s.Padding(12))
				}
			})
		}
	})
}
