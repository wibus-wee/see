package app

import (
	"math"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"

	"see/internal/preview"
	"see/locales"
)

// splitPreviewState is one tab's side-by-side preview: its scroll position,
// divider ratio, source map, and the table UI state for CSV/TSV documents.
type splitPreviewState struct {
	previewScroll *ui.ScrollState
	pct           *ui.Signal[float32]
	sourceMap     *preview.SourceMap
	sourceMapVer  uint64
	tableVer      uint64
	tableVerSet   bool
	lastAnchor    string
	fromSource    bool
	fromPreview   bool
	table         *tablePreviewState
}

func newSplitPreviewState() *splitPreviewState {
	return &splitPreviewState{
		previewScroll: ui.NewScrollState(),
		pct:           ui.NewSignal[float32](50),
	}
}

func isTableDocument(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".csv", ".tsv":
		return true
	}
	return false
}

func tableDelimiter(path string) rune {
	if strings.EqualFold(filepath.Ext(path), ".tsv") {
		return '\t'
	}
	return ','
}

// splitPreviewDocument reports whether d has a text-driven preview that can
// sit beside its editor in the same tab (`REQ-VIEW-070`, `REQ-VIEW-080`).
func splitPreviewDocument(d *doc) bool {
	if d == nil || d.buf == nil || d.err != nil {
		return false
	}
	return markdownDocument(d) || isTableDocument(d.path)
}

func (a *App) splitPreviewEnabled(g *group, path string) bool {
	return g != nil && g.splits[path] != nil
}

func (a *App) toggleSplitPreview(g *group, path string) {
	if g == nil || path == "" {
		return
	}
	if isMarkdownTab(path) {
		path = tabPath(path)
	}
	if g.splits == nil {
		g.splits = map[string]*splitPreviewState{}
	}
	if g.splits[path] != nil {
		delete(g.splits, path)
	} else {
		if !splitPreviewDocument(a.docs[path]) {
			return
		}
		g.splits[path] = newSplitPreviewState()
	}
	g.touch()
}

func (a *App) splitPreviewDocumentView(c *ui.Context, g *group, d *doc, st *editor.State, sp *splitPreviewState) {
	ui.SplitPercent(sp.pct, func() {
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0)).Children(func() {
			a.documentEditorPanel(c, g, d, st)
		})
	}, func() {
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Overflow(s.Clip), s.BorderColor(colors().Separator), s.BorderWidth(0, 0, 0, 1)).Children(func() {
			a.splitPreviewControls(g, d)
			if markdownDocument(d) {
				a.splitMarkdownPreview(g, d, st, sp)
			} else {
				a.splitTablePreview(g, d, st, sp)
			}
		})
	}).Key(sp).Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0))
}

func (a *App) splitPreviewControls(g *group, d *doc) {
	ui.Row().Style(s.Width(s.Fill), s.Height(28), s.NoShrink(true), s.Padding(0, 8), s.Gap(6), s.Align(s.Center), s.BorderColor(colors().Separator), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Text(locales.MsgPreview()).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(colors().Muted), s.SingleLine(true))
		ui.Box().Style(s.Grow(1))
		if markdownDocument(d) {
			label, tip := locales.MsgPreviewScrollSync(), locales.MsgTogglePreviewScrollSync()
			glyphToggle(icons.Chain, label, tip, !a.cfg.DisablePreviewScrollSync, false).OnClick(func() {
				a.cfg.DisablePreviewScrollSync = !a.cfg.DisablePreviewScrollSync
				if sp := g.splits[d.path]; sp != nil {
					sp.lastAnchor = ""
				}
				a.settingsChanged()
				g.touch()
			})
		}
		glyphButton(icons.Close, locales.MsgClosePreview(), locales.MsgClosePreview(), false, false).OnClick(func() {
			a.toggleSplitPreview(g, d.path)
		})
	})
}

func (a *App) splitMarkdownPreview(g *group, d *doc, st *editor.State, sp *splitPreviewState) {
	md := a.newMarkdownPreview(d)
	md.setAnchorBlock(markdownBlockAnchor)
	d.addMarkdownPreview(md)
	ui.OnCleanup(func() {
		d.removeMarkdownPreview(md)
		md.clearImageCaches()
	})
	scroll := ui.ScrollView().Key("split-preview:"+d.path).Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).TrackScroll(sp.previewScroll).Focusable().Label(locales.MsgPreview())
	scroll.OnFocus(func(focused bool) {
		if focused && a.focusGroupTarget == nil {
			a.observeFocusedGroup(g)
		}
	})
	scroll.Children(func() {
		ui.Dynamic(func() {
			if st != nil {
				st.Version()
			}
			d.bufVersionSignal().Get()
			a.trustGenSignal().Get()
			d.updateMarkdownLivePreview()
			if sp.sourceMap == nil || sp.sourceMapVer != d.markdownVersion {
				sp.sourceMap = buildMarkdownSourceMap(d.markdownText)
				sp.sourceMapVer = d.markdownVersion
			}
			ui.Column().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				if d.livePreview.ErrorBanner != "" {
					a.banner(colors().WarnBg, "Preview budget exceeded: "+d.livePreview.ErrorBanner, nil)
				}
				if d.livePreview.LastValidFrame == nil && d.livePreview.ErrorBanner != "" {
					return
				}
				ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(20, 24, 48, 24)).Children(func() {
					md.make(d.markdownText).Style(s.Width(s.Fill), s.MaxWidth(850))
				})
			})
		})
	})
	a.watchSplitMarkdownScroll(d, st, sp, md)
}

func (a *App) watchSplitMarkdownScroll(d *doc, st *editor.State, sp *splitPreviewState, md *markdownPreview) {
	if st == nil {
		return
	}
	ui.Watch(func() float64 { return st.ScrollY() }, func(_, _ float64) {
		if a.cfg.DisablePreviewScrollSync {
			return
		}
		if sp.fromPreview {
			sp.fromPreview = false
			return
		}
		if sp.sourceMap == nil {
			return
		}
		first, _ := st.VisibleLines()
		anchor := sp.sourceMap.AnchorForLine(first)
		if anchor != "" && anchor == sp.lastAnchor {
			return
		}
		sp.lastAnchor = anchor
		sp.fromSource = true
		if md.view == nil || anchor == "" || !md.view.ScrollToAnchor(anchor) {
			sp.fromSource = false
			sp.lastAnchor = ""
			if maxY := sp.previewScroll.MaxY(); maxY > 0 {
				sp.previewScroll.ScrollTo(0, float32(sp.sourceMap.FractionForLine(first)*float64(maxY)))
			}
		}
	})
	ui.Watch(func() float32 { return sp.previewScroll.Y() }, func(y, _ float32) {
		if a.cfg.DisablePreviewScrollSync {
			return
		}
		if sp.fromSource {
			sp.fromSource = false
			return
		}
		if sp.sourceMap == nil || d == nil || d.buf == nil {
			return
		}
		maxY := sp.previewScroll.MaxY()
		f := 0.0
		if maxY > 0 {
			f = math.Max(0, math.Min(1, float64(y)/float64(maxY)))
		}
		line := min(sp.sourceMap.LineForFraction(f), max(0, d.buf.LineCount()-1))
		if first, _ := st.VisibleLines(); first == line {
			return
		}
		sp.fromPreview = true
		sp.lastAnchor = sp.sourceMap.AnchorForLine(line)
		st.ScrollTo(line)
	})
}

func markdownBlockAnchor(d *parser.Document, name string) int {
	ord, ok := strings.CutPrefix(name, "block-")
	if !ok {
		return -1
	}
	n, err := strconv.Atoi(ord)
	if err != nil || n < 0 {
		return -1
	}
	count := 0
	for i := range d.Children(0) {
		if count == n {
			return i
		}
		count++
	}
	return -1
}

func buildMarkdownSourceMap(raw string) *preview.SourceMap {
	d := parser.New(parser.Default)
	d.Set(raw)
	starts := lineStarts(raw)
	lineAt := func(off int) int {
		if off < 0 {
			off = 0
		}
		if off > len(raw) {
			off = len(raw)
		}
		return max(0, sort.SearchInts(starts, off+1)-1)
	}
	var spans []preview.SourceSpan
	ord := 0
	for i := range d.Children(0) {
		b := d.Block(i)
		end := b.End
		if end > b.Start {
			end--
		}
		spans = append(spans, preview.SourceSpan{
			ID:        "block-" + strconv.Itoa(ord),
			Kind:      b.Kind.String(),
			StartByte: b.Start,
			EndByte:   b.End,
			StartLine: lineAt(b.Start),
			EndLine:   lineAt(end),
		})
		ord++
	}
	lineCount := strings.Count(raw, "\n") + 1
	return preview.NewSourceMap(spans, lineCount)
}

func lineStarts(src string) []int {
	starts := []int{0}
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}
