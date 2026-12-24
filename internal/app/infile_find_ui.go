package app

import (
	"context"
	"strconv"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/search"
	"see/locales"
)

type inFileFindControl struct {
	open          bool
	focusInput    bool
	input         *ui.TextInputElement
	returnFocus   overlayFocusTarget
	query         string
	querySig      *ui.Signal[string]
	caseSensitive bool
	regexpMode    bool
	finder        *InFileFinder
	err           error
	seq           uint64
	running       bool
	revision      *ui.Signal[uint64]
}

func (a *App) inFileFindControlFor(g *group, path string) *inFileFindControl {
	if g.inFileFinds == nil {
		g.inFileFinds = map[string]*inFileFindControl{}
	}
	ctrl := g.inFileFinds[path]
	if ctrl == nil {
		ctrl = &inFileFindControl{
			querySig: ui.NewSignal(""),
			revision: ui.NewSignal(uint64(0)),
		}
		g.inFileFinds[path] = ctrl
	}
	return ctrl
}

func (a *App) inFileFindOpen(g *group, d *doc) bool {
	if g == nil || d == nil || g.inFileFinds == nil {
		return false
	}
	ctrl := g.inFileFinds[d.path]
	return ctrl != nil && ctrl.open
}

func (a *App) openInFileFind(g *group, d *doc) {
	if g == nil || d == nil {
		return
	}
	ctrl := a.inFileFindControlFor(g, d.path)
	if !ctrl.open && (ctrl.input == nil || !ctrl.input.FocusWithin()) {
		ctrl.returnFocus = a.captureOverlayFocus()
	}
	ctrl.open = true
	ctrl.focusInput = true
	if ctrl.input != nil {
		ctrl.input.Focus()
	}
	bumpGitView(ctrl.revision)
	g.touch()
}

func (a *App) closeInFileFind(g *group, d *doc) {
	if g == nil || d == nil || g.inFileFinds == nil {
		return
	}
	ctrl := g.inFileFinds[d.path]
	if ctrl == nil {
		return
	}
	wasOpen := ctrl.open
	hadFinder := ctrl.finder != nil
	hadFocus := ctrl.input != nil && ctrl.input.FocusWithin()
	ctrl.open = false
	ctrl.focusInput = false
	ctrl.seq++
	ctrl.running = false
	if ctrl.finder != nil {
		ctrl.finder.Cancel()
		ctrl.finder = nil
	}
	target := ctrl.returnFocus
	ctrl.returnFocus = overlayFocusTarget{}
	bumpGitView(ctrl.revision)
	g.touch()
	if wasOpen || hadFinder || hadFocus {
		if target.kind == overlayFocusNone {
			if d.largeDoc != nil {
				target = overlayFocusTarget{kind: overlayFocusLargeDoc, group: g, docPath: d.path}
			} else if st := g.eds[d.path]; st != nil {
				target = overlayFocusTarget{kind: overlayFocusEditor, editor: st, group: g}
			}
		}
		a.restoreOverlayFocus(target)
	}
}

func (a *App) clearInFileFindForPath(g *group, path string) {
	if g == nil || path == "" || g.inFileFinds == nil {
		return
	}
	ctrl := g.inFileFinds[path]
	if ctrl == nil {
		return
	}
	ctrl.open = false
	ctrl.seq++
	ctrl.running = false
	if ctrl.finder != nil {
		ctrl.finder.Cancel()
		ctrl.finder = nil
	}
	delete(g.inFileFinds, path)
}

func (a *App) cancelInFileFindsForPath(path string) {
	if path == "" {
		return
	}
	for _, g := range a.groups() {
		a.clearInFileFindForPath(g, path)
	}
}

func (a *App) lineSourceForDoc(ctx context.Context, d *doc) LineSource {
	if d == nil {
		return nil
	}
	if d.largeDoc != nil {
		return NewLargeDocLineSourceWithContext(ctx, d.largeDoc, uint64(d.seq))
	}
	if d.buf != nil {
		return SnapshotLineSource{Snap: d.buf.Snapshot()}
	}
	return nil
}

// startInFileFind launches a bounded, time-sliced InFileFinder session for d
// using LargeDocLineSource for disk-backed documents or SnapshotLineSource for
// in-memory buffers.
func (a *App) startInFileFind(g *group, d *doc, query string, opts search.Options) *inFileFindControl {
	if g == nil || d == nil {
		return nil
	}
	ctrl := a.inFileFindControlFor(g, d.path)
	ctrl.open = true
	ctrl.query = query
	if ctrl.querySig != nil && ctrl.querySig.Peek() != query {
		ctrl.querySig.Set(query)
	}
	ctrl.seq++
	seq := ctrl.seq
	if ctrl.finder != nil {
		ctrl.finder.Cancel()
		ctrl.finder = nil
	}
	ctrl.err = nil
	ctrl.running = false
	opts.Query = query
	if query == "" {
		bumpGitView(ctrl.revision)
		return ctrl
	}
	parentCtx := a.wsCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	src := a.lineSourceForDoc(parentCtx, d)
	if src == nil {
		bumpGitView(ctrl.revision)
		return ctrl
	}
	finder, err := NewInFileFinderWithContext(parentCtx, src, opts)
	if err != nil {
		ctrl.err = err
		bumpGitView(ctrl.revision)
		return ctrl
	}
	ctrl.finder = finder
	_, done := finder.Step(InFileInitialBudget)
	if m, ok := finder.Current(); ok {
		a.jumpToInFileMatch(g, d, m)
	}
	if done {
		ctrl.running = false
		bumpGitView(ctrl.revision)
		return ctrl
	}
	ctrl.running = true
	bumpGitView(ctrl.revision)
	gen := a.gen
	a.safeGo("app/infile_find/step", func() {
		for !finder.Done() {
			_, finished := finder.Step(InFileContinuationBudget)
			if finished {
				break
			}
			a.post.Post(func() {
				if a.gen != gen || ctrl.seq != seq || ctrl.finder != finder {
					return
				}
				bumpGitView(ctrl.revision)
			})
		}
		a.post.Post(func() {
			if a.gen != gen || ctrl.seq != seq || ctrl.finder != finder {
				return
			}
			ctrl.running = false
			if m, ok := finder.Current(); ok {
				a.jumpToInFileMatch(g, d, m)
			}
			bumpGitView(ctrl.revision)
		})
	})
	return ctrl
}

func (a *App) inFileFindNext(g *group, d *doc) (InFileMatch, bool) {
	if g == nil || d == nil {
		return InFileMatch{}, false
	}
	ctrl := a.inFileFindControlFor(g, d.path)
	if ctrl.finder == nil || ctrl.finder.IsStale() {
		q := ctrl.query
		if ctrl.querySig != nil {
			q = ctrl.querySig.Peek()
		}
		a.startInFileFind(g, d, q, search.Options{
			Query:         q,
			CaseSensitive: ctrl.caseSensitive,
			Regexp:        ctrl.regexpMode,
		})
		if ctrl.finder == nil {
			return InFileMatch{}, false
		}
		if m, ok := ctrl.finder.Current(); ok {
			return m, true
		}
		return InFileMatch{}, false
	}
	m, ok := ctrl.finder.Next()
	if ok {
		a.jumpToInFileMatch(g, d, m)
	}
	bumpGitView(ctrl.revision)
	return m, ok
}

func (a *App) inFileFindPrev(g *group, d *doc) (InFileMatch, bool) {
	if g == nil || d == nil {
		return InFileMatch{}, false
	}
	ctrl := a.inFileFindControlFor(g, d.path)
	if ctrl.finder == nil || ctrl.finder.IsStale() {
		return InFileMatch{}, false
	}
	m, ok := ctrl.finder.Prev()
	if ok {
		a.jumpToInFileMatch(g, d, m)
	}
	bumpGitView(ctrl.revision)
	return m, ok
}

func (a *App) jumpToInFileMatch(g *group, d *doc, m InFileMatch) {
	if g == nil || d == nil {
		return
	}
	if d.largeDoc != nil {
		ctrl := a.largeDocControlFor(g, d)
		ctrl.scrollToLine(int64(m.Match.Line), d.largeDoc.LineCount())
		return
	}
	if st := g.eds[d.path]; st != nil && d.buf != nil {
		line := min(max(m.Match.Line, 0), max(0, d.buf.LineCount()-1))
		lineStart := d.buf.Snapshot().LineStart(line)
		start := min(lineStart+max(0, m.Match.Col), d.buf.Len())
		end := min(lineStart+max(m.Match.Col, m.Match.End), d.buf.Len())
		st.GoTo(editor.Pos{Line: line, Col: max(0, m.Match.Col)})
		st.Select(start, end)
		st.Refresh()
	}
}

func (a *App) inFileFindBar(g *group, d *doc, st *editor.State, alwaysVisible bool) {
	ctrl := a.inFileFindControlFor(g, d.path)
	if !alwaysVisible && !ctrl.open {
		return
	}
	ui.Row().Style(style.Width(style.Fill), style.Padding(6, 12), style.Gap(6), style.Align(style.Center), style.Background(toolbarColor), style.BorderColor(hairlineColor), style.BorderWidth(0, 0, 1, 0)).Children(func() {
		input := ui.TextInput(ctrl.querySig).Placeholder(locales.MsgLargeDocFindPlaceholder()).OnSubmit(func() {
			q := ctrl.querySig.Peek()
			if ctrl.finder != nil && ctrl.query == q && !ctrl.finder.IsStale() {
				a.inFileFindNext(g, d)
				return
			}
			a.startInFileFind(g, d, q, search.Options{
				Query:         q,
				CaseSensitive: ctrl.caseSensitive,
				Regexp:        ctrl.regexpMode,
			})
		})
		input.Label(locales.MsgLargeDocFindPlaceholder()).Style(style.Grow(1), style.MinWidth(120), style.Height(24), style.FontSize(12))
		input.OnShortcut(0, ui.KeyEscape, func() {
			a.closeInFileFind(g, d)
		})
		ctrl.input = input
		if ctrl.focusInput {
			ctrl.focusInput = false
			input.Focus()
		}
		ui.Button(locales.MsgLargeDocPrevMatch()).Style(style.Height(24), style.FontSize(11)).OnClick(func() {
			a.inFileFindPrev(g, d)
		})
		ui.Button(locales.MsgLargeDocNextMatch()).Style(style.Height(24), style.FontSize(11)).OnClick(func() {
			a.inFileFindNext(g, d)
		})
		ui.Dynamic(func() {
			ctrl.revision.Get()
			switch {
			case ctrl.err != nil:
				ui.Text(ctrl.err.Error()).Style(style.FontSize(11), style.TextColor(colors().Err), style.NoShrink(true))
			case ctrl.finder == nil || ctrl.query == "":
			case ctrl.running:
				ui.Text(locales.MsgLargeDocScanning(strconv.Itoa(ctrl.finder.TotalFound()))).Style(style.FontSize(11), style.TextColor(colors().Muted), style.NoShrink(true))
			case ctrl.finder.TotalFound() == 0:
				ui.Text(locales.MsgLargeDocNoMatches()).Style(style.FontSize(11), style.TextColor(colors().Muted), style.NoShrink(true))
			default:
				cur := 1
				if m, ok := ctrl.finder.Current(); ok {
					cur = m.GlobalIndex + 1
				}
				ui.Text(locales.MsgLargeDocMatches(strconv.Itoa(cur), strconv.Itoa(ctrl.finder.TotalFound()))).Style(style.FontSize(11), style.TextColor(colors().Muted), style.NoShrink(true))
			}
		})
		if !alwaysVisible {
			ui.Button(locales.Close()).Style(style.Height(24), style.FontSize(11)).OnClick(func() {
				a.closeInFileFind(g, d)
			})
		}
	})
}
