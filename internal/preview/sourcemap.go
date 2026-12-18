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
