package app

import (
	"context"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"see/internal/doccomment"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

var (
	parseDocComments    = doccomment.Parse
	readerParseDebounce = 40 * time.Millisecond
)

type readerCache struct {
	version       uint64
	language      string
	blocks        []doccomment.Block
	font          editor.Font
	muted, accent s.Color
	spans         map[int][]ui.Span
}

// readerPaint is the editor geometry the reader overlay needs, captured
// outside painting: reading it through editor.State during DrawOver marks
// the editor for another frame.
type readerPaint struct {
	findMatches bool
	selections  []editor.Selection
	lineTops    map[int]float64
}

func (p readerPaint) equal(q readerPaint) bool {
	if p.findMatches != q.findMatches || !slices.Equal(p.selections, q.selections) || len(p.lineTops) != len(q.lineTops) {
		return false
	}
	for row, top := range p.lineTops {
		if other, ok := q.lineTops[row]; !ok || other != top {
			return false
		}
	}
	return true
}

func (d *doc) readerVersionSignal() *ui.Signal[uint64] {
	if d.readerRevision == nil {
		d.readerRevision = ui.NewSignal(uint64(0))
	}
	return d.readerRevision
}

func (d *doc) notifyReaderCache() {
	if d == nil {
		return
	}
	sig := d.readerVersionSignal()
	sig.Set(sig.Peek() + 1)
}

// captureReaderPaint reads the editor geometry the reader overlay paints
// with. It must run outside DrawOver: editor.State's geometry getters
// refresh the editor by relayouting it, which during painting would ask
// for the same frame again forever.
func (a *App) captureReaderPaint(d *doc, st *editor.State) readerPaint {
	if a.cfg.HideDocComments || d.buf == nil || d.buf.Language() == nil {
		return readerPaint{}
	}
	language := d.buf.Language().Name
	cache := d.readerCache
	if cache == nil || cache.language != language || len(cache.blocks) == 0 {
		return readerPaint{}
	}
	if count, _ := st.FindMatches(); count > 0 {
		return readerPaint{findMatches: true}
	}
	sels := st.Selections()
	if !st.Focused() && len(sels) == 1 && sels[0].Anchor == sels[0].Head {
		sels = nil
	}
	first, last := st.VisibleLines()
	snap := d.buf.Snapshot()
	snapLen := snap.Len()
	offset := snap.LineStart(first)
	tops := make(map[int]float64)
	for _, block := range cache.blocks[sort.Search(len(cache.blocks), func(i int) bool { return cache.blocks[i].End >= offset }):] {
		if block.Start < 0 || block.Start > snapLen {
			break
		}
		if snap.LineOf(block.Start) > last {
			break
		}
		for _, line := range block.Lines {
			if line.Start < 0 || line.Start > snapLen {
				continue
			}
			row := snap.LineOf(line.Start)
			if row < first || row > last {
				continue
			}
			if _, ok := tops[row]; !ok {
				tops[row] = st.LineTop(row)
			}
			if _, ok := tops[row+1]; !ok {
				tops[row+1] = st.LineTop(row + 1)
			}
		}
	}
	return readerPaint{selections: sels, lineTops: tops}
}

func readerIndentColumn(indent string, tabSize int) int {
	if tabSize <= 0 {
		tabSize = 4
	}
	col := 0
	for _, ch := range indent {
		if ch == '\t' {
			col += tabSize - col%tabSize
		} else {
			col++
		}
	}
	return col
}

type readerSpan struct {
	text                     string
	bold, italic, code, link bool
}

var readerInline = regexp.MustCompile("`([^`]+)`|\\*\\*([^*]+)\\*\\*|\\*([^*]+)\\*|_([^_]+)_|\\[([^]\\n]+)\\](?:\\(([^)]+)\\))?|\\{@(code|link) ([^}]+)\\}")

func readerSpans(text string) []readerSpan {
	if strings.HasPrefix(text, "\t") || strings.HasPrefix(text, "    ") {
		return []readerSpan{{text: strings.ReplaceAll(text, "\t", "    "), code: true}}
	}
	if strings.HasPrefix(text, "# ") {
		return []readerSpan{{text: strings.TrimPrefix(text, "# "), bold: true}}
	}
	if strings.HasPrefix(text, "- ") || strings.HasPrefix(text, "* ") {
		text = "• " + text[2:]
	}
	var out []readerSpan
	if strings.HasPrefix(text, "@") {
		fields := strings.Fields(text)
		if len(fields) > 0 {
			label, rest := "", strings.TrimSpace(strings.TrimPrefix(text, fields[0]))
			switch fields[0] {
			case "@param":
				if strings.HasPrefix(rest, "{") {
					if end := strings.Index(rest, "}"); end >= 0 {
						rest = strings.TrimSpace(rest[end+1:])
					}
				}
				if parts := strings.Fields(rest); len(parts) > 0 {
					label = parts[0]
					rest = strings.TrimSpace(strings.TrimPrefix(rest, label))
					rest = strings.TrimPrefix(rest, "- ")
				}
			case "@return", "@returns":
				label = "Returns"
			case "@throws":
				label = "Throws"
			}
			if label != "" {
				out = append(out, readerSpan{text: label, bold: true})
				text = " " + rest
			}
		}
	}
	// Consume matches in source order, keeping malformed markup literal.
	pos := 0
	for _, m := range readerInline.FindAllStringSubmatchIndex(text, -1) {
		if m[0] > pos {
			out = append(out, readerSpan{text: text[pos:m[0]]})
		}
		span := readerSpan{}
		for group := 1; group <= 5; group++ {
			if m[group*2] >= 0 {
				span.text = text[m[group*2]:m[group*2+1]]
				span.code = group == 1
				span.bold = group == 2
				span.italic = group == 3 || group == 4
				span.link = group == 5
				break
			}
		}
		if m[14] >= 0 {
			span.text = text[m[16]:m[17]]
			span.code = text[m[14]:m[15]] == "code"
			span.link = !span.code
		}
		out = append(out, span)
		pos = m[1]
	}
	if pos < len(text) {
		out = append(out, readerSpan{text: text[pos:]})
	}
	return out
}

func readerBlockRaw(block doccomment.Block, selections []editor.Selection) bool {
	for _, sel := range selections {
		if min(sel.Anchor, sel.Head) <= block.End && max(sel.Anchor, sel.Head) >= block.Start {
			return true
		}
	}
	return false
}

func snapshotText(snap editor.Snapshot) string {
	var b strings.Builder
	b.Grow(snap.Len())
	snap.Chunks(0, snap.Len(), func(chunk string) bool {
		b.WriteString(chunk)
		return true
	})
	return b.String()
}

func (a *App) cancelReaderParse(d *doc) {
	if d == nil {
		return
	}
	d.readerSeq++
	if d.readerTimer != nil {
		d.readerTimer.Stop()
		d.readerTimer = nil
	}
	if d.readerCancel != nil {
		d.readerCancel()
		d.readerCancel = nil
	}
	d.readerPendingVer = 0
	d.readerPendingLang = ""
}

func (a *App) scheduleReaderParse(d *doc, language string) {
	if d == nil || d.buf == nil || language == "" {
		return
	}
	ver := d.buf.Version()
	if d.readerPendingVer == ver && d.readerPendingLang == language && (d.readerTimer != nil || d.readerCancel != nil) {
		return
	}
	a.cancelReaderParse(d)
	seq := d.readerSeq
	gen := a.gen
	d.readerPendingVer = ver
	d.readerPendingLang = language
	delay := readerParseDebounce
	start := func() {
		if a.gen != gen || a.docs[d.path] != d || d.readerSeq != seq || d.buf == nil {
			return
		}
		if d.buf.Version() != ver || d.buf.Language() == nil || d.buf.Language().Name != language {
			return
		}
		d.readerTimer = nil
		snap := d.buf.Snapshot()
		parentCtx := a.wsCtx
		if parentCtx == nil {
			parentCtx = context.Background()
		}
		ctx, cancel := context.WithCancel(parentCtx)
		d.readerCancel = cancel
		a.safeGo("app/doc_reader/parse", func() {
			if ctx.Err() != nil {
				return
			}
			blocks := parseDocComments(snapshotText(snap), language)
			if ctx.Err() != nil {
				return
			}
			a.post.Post(func() {
				if a.gen != gen || a.docs[d.path] != d || d.readerSeq != seq || d.buf == nil {
					return
				}
				if d.buf.Version() != snap.Version() || d.buf.Language() == nil || d.buf.Language().Name != language {
					return
				}
				d.readerCancel = nil
				d.readerPendingVer = 0
				d.readerPendingLang = ""
				d.readerCache = &readerCache{
					version:  snap.Version(),
					language: language,
					blocks:   blocks,
				}
				for _, g := range a.groups() {
					if st := g.eds[d.path]; st != nil {
						st.Refresh()
					}
				}
				d.notifyReaderCache()
			})
		})
	}
	if delay <= 0 {
		start()
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		a.post.Post(func() {
			if d.readerTimer != timer {
				return
			}
			start()
		})
	})
	d.readerTimer = timer
}

func (a *App) paintReader(p *ui.Painter, bounds ui.Rect, d *doc, st *editor.State, colors []editor.Replacement, reader readerPaint) {
	if a.cfg.HideDocComments || d.buf == nil || d.buf.Language() == nil {
		return
	}
	language := d.buf.Language().Name
	cache := d.readerCache
	if cache == nil || cache.version != d.buf.Version() || cache.language != language {
		a.scheduleReaderParse(d, language)
	}
	if cache == nil || cache.language != language || len(cache.blocks) == 0 {
		return
	}
	if reader.findMatches {
		return // Keep matches on the original text visible during Find.
	}
	muted, accent := s.Palette.Text.Alpha(0.72), s.Palette.Accent
	if cache.spans == nil || cache.font != st.Font || cache.muted != muted || cache.accent != accent {
		cache.font, cache.muted, cache.accent = st.Font, muted, accent
		cache.spans = make(map[int][]ui.Span)
	}
	fontSize, lineHeight := st.Font.Size, st.LineHeight
	if fontSize <= 0 {
		fontSize = 13
	}
	if lineHeight <= 0 {
		lineHeight = 1.5
	}
	attrs := s.Of(s.FontSize(fontSize), s.LineHeight(lineHeight))
	track := float32(0)
	if !st.NoScrollbars {
		track = st.Scrollbar.Resolve(p.Theme()).TrackWidth
	}
	textX := bounds.X + st.TextX()
	clip := ui.Rect{X: textX - 4, Y: bounds.Y, W: bounds.X + bounds.W - track - textX + 4, H: bounds.H}
	if clip.W <= 0 {
		return
	}
	scroll, snap := st.ScrollY(), d.buf.Snapshot()
	snapLen := snap.Len()
	first, last := st.VisibleLines()
	offset := snap.LineStart(first)
	sels := reader.selections
	for _, block := range cache.blocks[sort.Search(len(cache.blocks), func(i int) bool { return cache.blocks[i].End >= offset }):] {
		if block.Start < 0 || block.Start > snapLen {
			break
		}
		startLine := snap.LineOf(block.Start)
		if startLine > last {
			break
		}
		if readerBlockRaw(block, sels) {
			continue
		}
		lineText := snap.Line(startLine)
		indent := len(lineText) - len(strings.TrimLeft(lineText, " \t"))
		railX := textX - st.ScrollX()
		if indent > 0 {
			tabSize := st.TabSize
			if tabSize <= 0 && d.buf.Language() != nil {
				tabSize = d.buf.Language().TabSize
			}
			railX = bounds.X + st.ColumnX(readerIndentColumn(lineText[:indent], tabSize))
		}
		p.Clip(clip, 0, func() {
			for _, line := range block.Lines {
				if line.Start < 0 || line.Start > snapLen {
					continue
				}
				row := snap.LineOf(line.Start)
				if row < first || row > last {
					continue
				}
				top, ok := reader.lineTops[row]
				if !ok {
					continue
				}
				next, ok := reader.lineTops[row+1]
				if !ok {
					continue
				}
				y := bounds.Y + float32(top-scroll)
				height := float32(next - top)
				if height <= 0 {
					continue
				}
				// A swatch is an interactive element on top of the source row.
				color := sort.Search(len(colors), func(i int) bool { return colors[i].Start >= line.Start })
				if color == len(colors) || colors[color].Start >= line.End {
					p.Fill(ui.Rect{X: clip.X, Y: y, W: clip.W, H: height}, st.Theme.Background, 0)
					if line.Text != "" {
						x := railX + 10
						width := float32(0)
						if st.SoftWrap {
							width = max(fontSize*4, clip.X+clip.W-4-x)
							if st.WrapColumn > 0 {
								width = min(width, float32(st.WrapColumn)*fontSize*0.6)
							}
						}
						spans := cache.lineSpans(line, fontSize)
						layout := ui.ShapeRichText(spans, attrs, width)
						if layout.Height > height {
							// The source owns the row heights, including when it wraps.
							p.Transform(ui.Matrix{A: 1, D: height / layout.Height, Y: y}, func() {
								p.TextSpans(layout, spans, x, 0, muted)
							})
						} else {
							p.TextSpans(layout, spans, x, y+(min(height, fontSize*lineHeight)-layout.Lines[0].Height)/2, muted)
						}
					}
				}
				p.Fill(ui.Rect{X: railX, Y: y, W: 2, H: height}, s.Palette.Text.Alpha(0.42), 0)
			}
		})
	}
}

func (c *readerCache) lineSpans(line doccomment.Line, fontSize float32) []ui.Span {
	if spans, ok := c.spans[line.Start]; ok {
		return spans
	}
	parts := readerSpans(line.Text)
	spans := make([]ui.Span, 0, len(parts))
	for _, part := range parts {
		color := c.muted
		if part.link {
			color = c.accent
		}
		look := s.Of(s.FontSize(fontSize), s.TextColor(color), s.Italic(part.italic))
		if part.bold {
			look = s.Of(look, s.FontWeight(600))
		}
		if part.code {
			family := c.font.Family
			if family == "" {
				family = "monospace"
			}
			look = s.Of(look, s.Font(family), s.Background(s.Palette.Text.Alpha(0.06)), s.Radius(2))
		}
		spans = append(spans, ui.Span{Text: part.text, Style: look})
	}
	c.spans[line.Start] = spans
	return spans
}
