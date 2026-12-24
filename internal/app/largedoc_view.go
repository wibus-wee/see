package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/encoding"
	"see/internal/largedoc"
	"see/internal/workspace"
	"see/locales"
)

const (
	largeDocPageLines     = int64(256)
	largeDocCachePages    = 16
	largeDocWindowMaxRows = int64(65536)
	largeDocWindowMargin  = int64(4096)
	largeDocRowHeight     = float32(20)
)

type largeDocPage struct {
	startLine int64
	lines     []string
	used      uint64
}

type largeDocControl struct {
	version             int
	pages               map[int64]*largeDocPage
	pending             map[int64]bool
	clock               uint64
	activeLine          int64
	err                 error
	list                *ui.ListElement[int64, int64]
	focusList           bool
	windowStart         *ui.Signal[int64]
	renderedWindowStart int64
	hasPendingScroll    bool
	pendingScrollLine   int64
	revision            *ui.Signal[uint64]
}

func (c *largeDocControl) ensureWindow() *ui.Signal[int64] {
	if c.windowStart == nil {
		c.windowStart = ui.NewSignal(int64(0))
	}
	return c.windowStart
}

func (c *largeDocControl) rebaseWindowForVisible(first, last int, totalLines int64) bool {
	if totalLines <= largeDocWindowMaxRows || last <= first {
		return false
	}
	ws := c.ensureWindow()
	start := ws.Peek()
	maxStart := max(int64(0), totalLines-largeDocWindowMaxRows)
	winRows := min(largeDocWindowMaxRows, max(int64(0), totalLines-start))
	nearBottom := start < maxStart && int64(last) >= winRows-largeDocWindowMargin
	nearTop := start > 0 && int64(first) <= largeDocWindowMargin
	if !nearBottom && !nearTop {
		return false
	}
	anchorLine := start + int64(first)
	nextStart := max(int64(0), anchorLine-largeDocWindowMaxRows/2)
	if nextStart > maxStart {
		nextStart = maxStart
	}
	if nextStart == start {
		return false
	}
	ws.Set(nextStart)
	c.hasPendingScroll = true
	c.pendingScrollLine = anchorLine
	if c.list != nil {
		c.list.ScrollTo(int(anchorLine-nextStart), style.Start)
	}
	return true
}

func (c *largeDocControl) scrollToLine(line, totalLines int64) {
	if totalLines <= 0 {
		return
	}
	if line < 0 {
		line = 0
	}
	if line >= totalLines {
		line = totalLines - 1
	}
	c.activeLine = line
	c.hasPendingScroll = false
	ws := c.ensureWindow()
	start := ws.Peek()
	if line < start || line >= start+largeDocWindowMaxRows {
		nextStart := max(int64(0), line-largeDocWindowMaxRows/2)
		if maxStart := max(int64(0), totalLines-largeDocWindowMaxRows); nextStart > maxStart {
			nextStart = maxStart
		}
		ws.Set(nextStart)
		start = nextStart
	}
	if c.list != nil {
		c.list.ScrollTo(int(line-start), 0)
	}
	bumpGitView(c.revision)
}

func (a *App) largeDocControlFor(g *group, d *doc) *largeDocControl {
	if g.largeControls == nil {
		g.largeControls = map[string]*largeDocControl{}
	}
	ctrl := g.largeControls[d.path]
	if ctrl == nil {
		ctrl = &largeDocControl{
			version:    d.seq,
			pages:      map[int64]*largeDocPage{},
			pending:    map[int64]bool{},
			activeLine: -1,
			revision:   ui.NewSignal(uint64(0)),
		}
		g.largeControls[d.path] = ctrl
	}
	if ctrl.version != d.seq {
		ctrl.version = d.seq
		ctrl.pages = map[int64]*largeDocPage{}
		ctrl.pending = map[int64]bool{}
		ctrl.activeLine = -1
		ctrl.err = nil
		ctrl.renderedWindowStart = 0
		ctrl.hasPendingScroll = false
		if ctrl.windowStart != nil {
			ctrl.windowStart.Set(0)
		}
		bumpGitView(ctrl.revision)
	}
	return ctrl
}

func (a *App) requestLargeDocPage(d *doc, ctrl *largeDocControl, pageStart int64) {
	if d == nil || d.largeDoc == nil || ctrl == nil || ctrl.pending[pageStart] {
		return
	}
	ctrl.pending[pageStart] = true
	ld := d.largeDoc
	gen, seq := a.gen, d.seq
	parentCtx := a.wsCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	a.safeGo("app/largedoc_view/requestPage", func() {
		lines, err := ld.Viewport(parentCtx, pageStart, largeDocPageLines)
		a.post.Post(func() {
			if a.gen != gen || a.docs[d.path] != d || d.seq != seq || d.largeDoc != ld {
				return
			}
			delete(ctrl.pending, pageStart)
			if err != nil {
				ctrl.err = err
				bumpGitView(ctrl.revision)
				return
			}
			ctrl.err = nil
			ctrl.clock++
			ctrl.pages[pageStart] = &largeDocPage{
				startLine: pageStart,
				lines:     lines,
				used:      ctrl.clock,
			}
			if len(ctrl.pages) > largeDocCachePages {
				var evictKey int64
				var oldest uint64
				first := true
				for k, p := range ctrl.pages {
					if k == pageStart {
						continue
					}
					if first || p.used < oldest {
						evictKey = k
						oldest = p.used
						first = false
					}
				}
				if !first {
					delete(ctrl.pages, evictKey)
				}
			}
			bumpGitView(ctrl.revision)
		})
	})
}

func openLargeTextDoc(path, langHint string) (*largedoc.Document, encoding.Charset) {
	if isImagePath(path) || isVideoPath(path) {
		return nil, ""
	}
	ld, err := largedoc.Open(path, largedoc.Options{
		SmallLimit: workspace.MaxSize,
		LocaleHint: langHint,
		ReadOnly:   true,
	})
	if err != nil || ld == nil {
		return nil, ""
	}
	if ld.Binary() {
		_ = ld.Close()
		return nil, ""
	}
	return ld, ld.Spec().Charset
}

func (a *App) applyLargeDocLoaded(d *doc, ld *largedoc.Document, charset encoding.Charset, f workspace.File) {
	if a.quick.filePath == d.path {
		defer a.quick.refreshView()
	}
	if d.largeDoc != nil && d.largeDoc != ld {
		a.cancelInFileFindsForPath(d.path)
		_ = d.largeDoc.Close()
	}
	d.largeDoc = ld
	d.buf = nil
	d.lossy = ld.Lossy()
	d.charset = charset
	a.finishDocLoading(d)
	d.err = nil
	d.setDiskStatus(false, false)
	d.kind, d.size, d.plain = workspace.Text, f.Size, true
	d.stamp = fileStamp{f.Size, f.ModTime}
	a.resetHexView(d)
	d.image = nil
	a.finishPendingPreview(d)
	for _, g := range a.groups() {
		if g.hasDocument(d.path) {
			g.touch()
		}
	}
}

func (a *App) closeDocResources(d *doc) {
	if d == nil {
		return
	}
	a.cancelInFileFindsForPath(d.path)
	if d.largeDoc != nil {
		_ = d.largeDoc.Close()
		d.largeDoc = nil
	}
	a.cancelReaderParse(d)
}

// activeLargeDoc returns the focused group and document when the active tab is
// a disk-backed large text document (not currently switched to hex preview).
func (a *App) activeLargeDoc() (*group, *doc) {
	if a.focus == nil || isMarkdownTab(a.focus.active) {
		return nil, nil
	}
	p := a.activePath()
	if p == "" || a.focus.hexPreview[p] {
		return nil, nil
	}
	d := a.docs[p]
	if d == nil || d.largeDoc == nil {
		return nil, nil
	}
	return a.focus, d
}

func (a *App) canGoToLine() bool {
	if a.activeEditor() != nil {
		return true
	}
	_, d := a.activeLargeDoc()
	return d != nil
}

func largeFileDocSize(d *doc) int64 {
	if d == nil {
		return 0
	}
	sz := d.size
	if d.largeDoc != nil {
		if lb := d.largeDoc.LogicalBytes(); lb > sz {
			sz = lb
		}
	} else if d.buf != nil {
		if bl := int64(d.buf.Len()); bl > sz {
			sz = bl
		}
	}
	return sz
}

// largeFileBannerText returns a localized banner describing every disabled
// editor capability for d's active size tier, or "" when no large-file
// restrictions apply.
func largeFileBannerText(d *doc) string {
	if d == nil {
		return ""
	}
	sz := largeFileDocSize(d)
	var features []string
	if sz > largeSaveThreshold {
		features = append(features, locales.MsgLargeFileFeatureFormatOnSave())
	}
	if sz > workspace.PlainLimit || d.plain {
		features = append(features, locales.MsgLargeFileFeatureLanguage())
	}
	if sz > maxRecoveryBytes {
		features = append(features, locales.MsgLargeFileFeatureRecovery())
	}
	if sz > workspace.MaxSize || d.largeDoc != nil {
		features = append(features, locales.MsgLargeFileFeatureDiskBacked())
	}
	if len(features) == 0 {
		return ""
	}
	return locales.MsgLargeFileBanner(size(sz), strings.Join(features, locales.MsgLargeFileListSeparator()))
}

func documentBannerText(d *doc) string {
	if d == nil {
		return ""
	}
	largeMsg := largeFileBannerText(d)
	if d.lossy && largeMsg != "" {
		return locales.MsgLossyFileBanner() + " " + largeMsg
	}
	if d.lossy {
		return locales.MsgLossyFileBanner()
	}
	return largeMsg
}

func (a *App) largeDocView(g *group, d *doc) {
	if d == nil || d.largeDoc == nil {
		return
	}
	ctrl := a.largeDocControlFor(g, d)
	totalLines := d.largeDoc.LineCount()
	windowStart := ctrl.ensureWindow()
	lineDigits := max(4, len(strconv.FormatInt(totalLines, 10)))
	charWidth := ui.ShapeText("0", style.Of(style.Font("monospace"), style.FontSize(12)), 0).Width
	gutterWidth := float32(lineDigits+2) * charWidth

	ui.Column().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
		// Localized large-file tier banner + optional Hex View switch.
		if msg := documentBannerText(d); msg != "" {
			ui.Row().Style(style.Width(style.Fill), style.Padding(4, 12), style.Gap(8), style.Align(style.Center), style.Background(colors().TabBar), style.BorderColor(hairlineColor), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Text(msg).Style(style.FontSize(11), style.TextColor(colors().Muted), style.Grow(1), style.Shrink(1))
				ui.Text(locales.MsgLargeDocLines(strconv.FormatInt(totalLines, 10))).Style(style.FontSize(11), style.TextColor(colors().Muted), style.NoShrink(true))
				ui.Button(locales.MsgHEXVIEW()).Style(style.Height(22), style.FontSize(11), style.NoShrink(true)).OnClick(func() {
					if g.hexPreview == nil {
						g.hexPreview = map[string]bool{}
					}
					g.hexPreview[d.path] = true
					g.touch()
				})
			})
		}

		// Integrated bounded InFileFinder bar backed by LargeDocLineSource.
		a.inFileFindBar(g, d, nil, true)

		// Virtualized scrollable text viewport.
		ui.DynamicOn(func() bool {
			ctrl.revision.Get()
			return ctrl.err != nil
		}, func(failed bool) {
			if failed {
				ui.Row().Style(style.Gap(8), style.Padding(12, 16)).Children(func() {
					ui.Text(ctrl.err.Error()).Style(style.FontSize(12), style.TextColor(colors().Err))
					ui.Button(locales.Retry()).OnClick(func() {
						ctrl.err = nil
						ctrl.pages = map[int64]*largeDocPage{}
						ctrl.pending = map[int64]bool{}
						bumpGitView(ctrl.revision)
					})
				})
				return
			}
			list := ui.List(func() []int64 {
				start := windowStart.Get()
				ctrl.renderedWindowStart = start
				winRows := min(largeDocWindowMaxRows, max(int64(0), totalLines-start))
				rows := make([]int64, winRows)
				for i := range rows {
					rows[i] = start + int64(i)
				}
				return rows
			}, func(lineIdx int64) int64 { return lineIdx }, func(lineIdx int64, _ ui.ListRow) {
				pageStart := (lineIdx / largeDocPageLines) * largeDocPageLines
				ui.DynamicOn(func() *largeDocPage {
					ctrl.revision.Get()
					return ctrl.pages[pageStart]
				}, func(page *largeDocPage) {
					lineText := "…"
					if page != nil {
						ctrl.clock++
						page.used = ctrl.clock
						if off := int(lineIdx - pageStart); off >= 0 && off < len(page.lines) {
							lineText = page.lines[off]
						} else {
							lineText = ""
						}
					}
					rowStyle := style.Of(style.Height(largeDocRowHeight), style.Width(style.Fill), style.Padding(0, 12), style.Gap(8), style.Align(style.Center))
					if ctrl.activeLine == lineIdx {
						rowStyle = style.Of(rowStyle, style.Background(colors().WarnBg))
					}
					ui.Row().Style(rowStyle).Children(func() {
						ui.Text(fmt.Sprintf("%*d", lineDigits, lineIdx+1)).Style(style.Width(gutterWidth), style.Font("monospace"), style.FontSize(12), style.TextColor(colors().Muted), style.NoShrink(true))
						ui.Text(lineText).Style(style.Font("monospace"), style.FontSize(12), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
					})
				})
				ui.Effect(func() {
					ctrl.revision.Get()
					if d.largeDoc != nil && ctrl.pages[pageStart] == nil {
						a.requestLargeDocPage(d, ctrl, pageStart)
					}
				})
			}).RowHeight(largeDocRowHeight).Style(style.Grow(1), style.Width(style.Fill)).Label(locales.MsgLargeDocReadOnly())
			list.Focusable()
			list.Key(d.path + "\x00largedoc")
			ctrl.list = list
			ui.OnFrame(func(ui.Frame) bool {
				if ctrl.list != list {
					return false
				}
				start := windowStart.Peek()
				if ctrl.renderedWindowStart != start {
					return true
				}
				if ctrl.hasPendingScroll {
					targetRow := int(ctrl.pendingScrollLine - start)
					first, last := list.Visible()
					ctrl.hasPendingScroll = false
					if last <= first || first != targetRow {
						list.ScrollTo(targetRow, style.Start)
					}
					return true
				}
				first, last := list.Visible()
				ctrl.rebaseWindowForVisible(first, last, totalLines)
				return true
			})
			if a.focusGroupTarget == g || ctrl.focusList {
				ctrl.focusList = false
				list.Focus()
			}
		})
	})
}
