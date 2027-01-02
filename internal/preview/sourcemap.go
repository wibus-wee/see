package preview

import "time"

// DefaultRichFrameBudget limits synchronous WYSIWYG/rich-doc reflow before degrading to async/partial update (`REQ-VIEW-100`).
const DefaultRichFrameBudget = 4 * time.Millisecond

// SourceSpan maps a rendered block or leaf node back to exact UTF-8 byte offsets
// in the underlying source Markdown/rich document (`REQ-VIEW-100`).
type SourceSpan struct {
	ID        string
	Kind      string // "heading", "paragraph", "checkbox", "table_cell", "code_fence"
	StartByte int
	EndByte   int
	StartLine int // 0-based inclusive source line, when the span comes from lines
	EndLine   int // 0-based inclusive source line
}

// ByteDelta records an incremental edit in SourceMap space so downstream spans
// adjust without synchronous full reparse when edits occur inside the frame budget.
type ByteDelta struct {
	AtByte int
	Delta  int
}

// OffsetDriftTable tracks incremental byte shifts across blocks and leaves (`REQ-VIEW-100`).
type OffsetDriftTable struct {
	spans  []SourceSpan
	drifts []ByteDelta
}

// NewOffsetDriftTable constructs a drift table initialized from parsed source spans.
func NewOffsetDriftTable(spans []SourceSpan) *OffsetDriftTable {
	cp := make([]SourceSpan, len(spans))
	copy(cp, spans)
	return &OffsetDriftTable{spans: cp}
}

// RecordEdit appends a byte delta (newLen - oldLen) at byte position at.
func (t *OffsetDriftTable) RecordEdit(at, delta int) {
	if t == nil || delta == 0 {
		return
	}
	t.drifts = append(t.drifts, ByteDelta{AtByte: at, Delta: delta})
}

// Translate translates an original parsed byte offset through recorded drifts.
func (t *OffsetDriftTable) Translate(origOffset int) int {
	cur := origOffset
	if t == nil {
		return cur
	}
	for _, d := range t.drifts {
		if d.AtByte <= cur {
			cur += d.Delta
		}
	}
	return max(0, cur)
}

// SpanByID looks up the current drifted source byte span for an interactive leaf/block.
func (t *OffsetDriftTable) SpanByID(id string) (SourceSpan, bool) {
	if t == nil {
		return SourceSpan{}, false
	}
	for _, sp := range t.spans {
		if sp.ID == id {
			sp.StartByte = t.Translate(sp.StartByte)
			sp.EndByte = max(sp.StartByte, t.Translate(sp.EndByte))
			return sp, true
		}
	}
	return SourceSpan{}, false
}

// SourceMap maps rendered top-level Markdown blocks back to source lines so a
// side-by-side preview can follow the editor and the editor can follow the
// preview (`REQ-VIEW-070`). Spans are ordered by source position.
type SourceMap struct {
	Spans     []SourceSpan
	LineCount int
}

// NewSourceMap builds a source map from parsed block spans and the source's
// total line count.
func NewSourceMap(spans []SourceSpan, lineCount int) *SourceMap {
	lines := max(1, lineCount)
	cp := make([]SourceSpan, len(spans))
	copy(cp, spans)
	for i := range cp {
		cp[i].StartLine = max(0, cp[i].StartLine)
		if cp[i].EndLine < cp[i].StartLine {
			cp[i].EndLine = cp[i].StartLine
		}
		cp[i].EndLine = min(cp[i].EndLine, lines-1)
	}
	return &SourceMap{Spans: cp, LineCount: lines}
}

// AnchorForLine returns the block anchor containing line (clamped to the
// nearest block), or "" when the map has no spans.
func (m *SourceMap) AnchorForLine(line int) string {
	sp, ok := m.SpanForLine(line)
	if !ok {
		return ""
	}
	return sp.ID
}

// SpanForLine returns the span covering line, or the nearest preceding span
// (or first when before all spans).
func (m *SourceMap) SpanForLine(line int) (SourceSpan, bool) {
	if m == nil || len(m.Spans) == 0 {
		return SourceSpan{}, false
	}
	line = max(0, min(line, m.LineCount-1))
	best := m.Spans[0]
	for _, sp := range m.Spans {
		if sp.StartLine <= line {
			best = sp
			if line <= sp.EndLine {
				return sp, true
			}
			continue
		}
		break
	}
	return best, true
}

// FractionForLine returns the preview scroll fraction (0..1) for a source line.
func (m *SourceMap) FractionForLine(line int) float64 {
	if m == nil || m.LineCount <= 1 {
		return 0
	}
	line = max(0, min(line, m.LineCount-1))
	return float64(line) / float64(m.LineCount-1)
}

// LineForFraction returns the source line for a preview scroll fraction (0..1).
func (m *SourceMap) LineForFraction(f float64) int {
	if m == nil || m.LineCount <= 1 {
		return 0
	}
	if f < 0 {
		f = 0
	}
	if f > 1 {
		f = 1
	}
	return int(f*float64(m.LineCount-1) + 0.5)
}

// RunWithinFrameBudget executes syncWork and reports whether execution stayed
// under budget (when false, callers schedule full reparse asynchronously) (`REQ-VIEW-100`).
func RunWithinFrameBudget(budget time.Duration, work func()) bool {
	if budget <= 0 {
		budget = DefaultRichFrameBudget
	}
	start := time.Now()
	if work != nil {
		work()
	}
	return time.Since(start) <= budget
}
