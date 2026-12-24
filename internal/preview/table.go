package preview

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// TableModel stores CSV/TSV cell values in a single flat slice (low heap overhead)
// with sort, column filter, cell range selection, and hard row/col/byte caps (`REQ-VIEW-080`, `REQ-VIEW-090`).
type TableModel struct {
	Cols      int
	Rows      int
	Cells     []string
	Headers   []string
	Truncated bool
}

// ParseTable parses delim-separated input (',' or '\t') under Budgets.
func ParseTable(r io.Reader, comma rune, b Budgets) (*TableModel, error) {
	b = b.withDefaults()
	if comma == 0 {
		comma = ','
	}
	cr := csv.NewReader(io.LimitReader(r, b.MaxDecompressedBytes))
	cr.Comma = comma
	cr.FieldsPerRecord = -1

	m := &TableModel{}
	var rawRows [][]string
	maxCols := 0
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("table parse error: %w", err)
		}
		if len(rec) > b.MaxTableCols {
			return nil, fmt.Errorf("%w: column count %d > %d", ErrBudgetExceeded, len(rec), b.MaxTableCols)
		}
		if len(rec) > maxCols {
			maxCols = len(rec)
		}
		if len(rawRows) >= b.MaxTableRows+1 { // +1 for header row
			m.Truncated = true
			break
		}
		rawRows = append(rawRows, rec)
	}
	if len(rawRows) == 0 {
		return m, nil
	}
	m.Headers = make([]string, maxCols)
	copy(m.Headers, rawRows[0])
	data := rawRows[1:]
	m.Cols = maxCols
	m.Rows = len(data)
	m.Cells = make([]string, m.Rows*m.Cols)
	for rowIdx, row := range data {
		base := rowIdx * m.Cols
		copy(m.Cells[base:base+m.Cols], row)
	}
	return m, nil
}

// Cell reads (row, col) safely.
func (m *TableModel) Cell(row, col int) string {
	if m == nil || row < 0 || row >= m.Rows || col < 0 || col >= m.Cols {
		return ""
	}
	return m.Cells[row*m.Cols+col]
}

// SortByCol sorts rows in-place by col (numeric if both parse as float64, else lexicographical).
func (m *TableModel) SortByCol(col int, asc bool) {
	if m == nil || col < 0 || col >= m.Cols || m.Rows <= 1 {
		return
	}
	order := make([]int, m.Rows)
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		va, vb := m.Cell(a, col), m.Cell(b, col)
		fa, erra := strconv.ParseFloat(strings.TrimSpace(va), 64)
		fb, errb := strconv.ParseFloat(strings.TrimSpace(vb), 64)
		cmp := 0
		if erra == nil && errb == nil {
			switch {
			case fa < fb:
				cmp = -1
			case fa > fb:
				cmp = 1
			}
		} else {
			cmp = strings.Compare(va, vb)
		}
		if !asc {
			return -cmp
		}
		return cmp
	})
	next := make([]string, len(m.Cells))
	for dstRow, srcRow := range order {
		copy(next[dstRow*m.Cols:(dstRow+1)*m.Cols], m.Cells[srcRow*m.Cols:(srcRow+1)*m.Cols])
	}
	m.Cells = next
}

// FilterCol returns matching row indices whose col cell contains query (case-insensitive).
func (m *TableModel) FilterCol(col int, query string) []int {
	if m == nil || col < 0 || col >= m.Cols {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(query))
	var out []int
	for r := 0; r < m.Rows; r++ {
		if q == "" || strings.Contains(strings.ToLower(m.Cell(r, col)), q) {
			out = append(out, r)
		}
	}
	return out
}

// SelectRange extracts a rectangular cell slice formatted as TSV for copy/inspection.
func (m *TableModel) SelectRange(r1, c1, r2, c2 int) string {
	if m == nil || m.Rows == 0 || m.Cols == 0 {
		return ""
	}
	r1 = max(0, min(r1, m.Rows-1))
	r2 = max(r1, min(r2, m.Rows-1))
	c1 = max(0, min(c1, m.Cols-1))
	c2 = max(c1, min(c2, m.Cols-1))
	var lines []string
	for r := r1; r <= r2; r++ {
		row := make([]string, 0, c2-c1+1)
		for c := c1; c <= c2; c++ {
			row = append(row, m.Cell(r, c))
		}
		lines = append(lines, strings.Join(row, "\t"))
	}
	return strings.Join(lines, "\n")
}
