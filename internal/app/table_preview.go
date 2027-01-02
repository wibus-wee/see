package app

import (
	"fmt"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/preview"
	"see/locales"
)

const maxTablePreviewBytes = 8 << 20

const (
	tableRowHeight  float32 = 26
	tableCellPadX   float32 = 8
	tableCellMinW   float32 = 72
	tableCellMaxW   float32 = 260
	tableCharWidth  float32 = 7
	tableFallbackVP float32 = 480
)

// tablePreviewState keeps CSV/TSV preview interactions that outlive a rebuild:
// sort order, column filter, selected cell range, and its redraw signal.
type tablePreviewState struct {
	filter  *ui.Signal[string]
	rev     *ui.Signal[uint64]
	sortCol int
	sortAsc bool

	filterCol int
	anchorR   int
	anchorC   int
	headR     int
	headC     int
}

func newTablePreviewState() *tablePreviewState {
	return &tablePreviewState{
		filter:  ui.NewSignal(""),
		rev:     ui.NewSignal(uint64(0)),
		sortCol: -1,
		sortAsc: true,
		anchorR: -1,
		anchorC: -1,
		headR:   -1,
		headC:   -1,
	}
}

func (t *tablePreviewState) bump() {
	t.rev.Set(t.rev.Peek() + 1)
}

func (a *App) splitTablePreview(g *group, d *doc, st *editor.State, sp *splitPreviewState) {
	if sp.table == nil {
		sp.table = newTablePreviewState()
	}
	t := sp.table
	if d.livePreview == nil {
		d.livePreview = &preview.LivePreviewState{}
	}
	ui.Row().Style(s.Width(s.Fill), s.Height(30), s.NoShrink(true), s.Padding(0, 8), s.Gap(6), s.Align(s.Center), s.BorderColor(colors().Separator), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.SearchField(t.filter).Key("table-filter:"+d.path).Placeholder(locales.MsgFilterTableRows()).Label(locales.MsgFilterTableRows()).Style(s.Grow(1), s.Height(24)).OnChange(func() {
			t.bump()
		})
		ui.Dynamic(func() {
			t.rev.Get()
			d.bufVersionSignal().Get()
			model, _ := tableModelFromLive(d)
			if model == nil || model.Cols == 0 {
				return
			}
			col := max(0, min(t.filterCol, model.Cols-1))
			btn := ui.ButtonBase().Key("table-filter-col:"+d.path).Label(locales.MsgTableFilterColumn()).Style(s.Height(22), s.Padding(0, 8), s.Radius(4), s.NoShrink(true)).KeepFocus()
			btn.Style(hoverBackground(pillColor))
			btn.Children(func() {
				ui.Text(model.Headers[col]+" ▾").Style(s.FontSize(11), s.TextColor(colors().Muted), s.SingleLine(true), s.MaxWidth(120), s.Ellipsis("…"))
			})
			btn.PopoverMenuButton(func(m *ui.Menu) {
				for c := 0; c < model.Cols; c++ {
					idx := c
					label := model.Headers[c]
					if strings.TrimSpace(label) == "" {
						label = fmt.Sprintf("#%d", c+1)
					}
					m.Item(label).Radio(c == col).OnClick(func() {
						t.filterCol = idx
						t.bump()
					})
				}
			}, ui.PopoverMenuButtonOptions{Panel: popoverMenuPanel()})
		})
	})
	scroll := ui.ScrollView().Key("split-table-scroll:"+d.path).Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Overflow(s.ScrollBoth)).TrackScroll(sp.previewScroll).Focusable().Label(locales.MsgPreview())
	scroll.OnFocus(func(focused bool) {
		if focused && a.focusGroupTarget == nil {
			a.observeFocusedGroup(g)
		}
	})
	scroll.OnShortcut(ui.Cmd, ui.KeyC, func() {
		model, _ := tableModelFromLive(d)
		if model == nil {
			return
		}
		if r1, c1, r2, c2 := t.selectedRange(); r1 >= 0 {
			a.copyText(model.SelectRange(r1, c1, r2, c2))
		}
	})
	vp := scroll.Size()
	scroll.Children(func() {
		ui.Dynamic(func() {
			if st != nil {
				st.Version()
			}
			d.bufVersionSignal().Get()
			t.rev.Get()
			query := t.filter.Get()
			sp.previewScroll.Y()
			sp.previewScroll.X()
			a.updateTableLivePreview(d, sp, t)
			model, _ := tableModelFromLive(d)
			size := vp.Get()
			ui.Column().Style(s.Width(s.Fill), s.Align(s.Start)).Children(func() {
				if d.livePreview.ErrorBanner != "" {
					a.banner(colors().WarnBg, "Preview budget exceeded: "+d.livePreview.ErrorBanner, nil)
				}
				if model == nil || model.Cols == 0 {
					ui.Text(locales.MsgTablePreviewEmpty()).Style(s.FontSize(12), s.TextColor(colors().Muted), s.Padding(16))
					return
				}
				a.renderTableWindow(d, sp, t, model, query, size)
			})
		})
	})
}

func tableModelFromLive(d *doc) (*preview.TableModel, bool) {
	if d == nil || d.livePreview == nil {
		return nil, false
	}
	m, ok := d.livePreview.LastValidFrame.(*preview.TableModel)
	return m, ok
}

func (a *App) updateTableLivePreview(d *doc, sp *splitPreviewState, t *tablePreviewState) {
	if d == nil || d.buf == nil {
		return
	}
	v := d.buf.Version()
	if sp.tableVerSet && sp.tableVer == v {
		return
	}
	sp.tableVerSet, sp.tableVer = true, v
	if d.buf.Len() > maxTablePreviewBytes {
		d.livePreview.Update(v, func() (any, error) {
			return nil, fmt.Errorf("%w: table exceeds %d bytes", preview.ErrBudgetExceeded, maxTablePreviewBytes)
		})
		return
	}
	raw := strings.TrimPrefix(d.buf.String(), "\uFEFF")
	d.livePreview.Update(v, func() (any, error) {
		m, err := preview.ParseTable(strings.NewReader(raw), tableDelimiter(d.path), preview.DefaultBudgets())
		if err != nil {
			return nil, err
		}
		return m, nil
	})
	if model, ok := tableModelFromLive(d); ok && t.sortCol >= 0 && t.sortCol < model.Cols {
		model.SortByCol(t.sortCol, t.sortAsc)
	}
}

func tableColumnWidths(m *preview.TableModel) ([]float32, float32) {
	widths := make([]float32, m.Cols)
	for c := 0; c < m.Cols; c++ {
		w := runeWidth(m.Headers[c])*tableCharWidth + 2*tableCellPadX + 12
		limit := min(m.Rows, 200)
		for r := 0; r < limit; r++ {
			if cw := runeWidth(m.Cell(r, c))*tableCharWidth + 2*tableCellPadX; cw > w {
				w = cw
			}
		}
		widths[c] = max(tableCellMinW, min(tableCellMaxW, w))
	}
	var total float32
	for _, w := range widths {
		total += w
	}
	return widths, total
}

func runeWidth(s string) float32 {
	return float32(utf8.RuneCountInString(s))
}

func (t *tablePreviewState) filteredRows(m *preview.TableModel, query string) []int {
	query = strings.TrimSpace(query)
	if query != "" && m.Cols > 0 {
		return m.FilterCol(max(0, min(t.filterCol, m.Cols-1)), query)
	}
	rows := make([]int, m.Rows)
	for i := range rows {
		rows[i] = i
	}
	return rows
}

func (t *tablePreviewState) selectedRange() (r1, c1, r2, c2 int) {
	if t.anchorR < 0 || t.headR < 0 {
		return -1, -1, -1, -1
	}
	r1, r2 = min(t.anchorR, t.headR), max(t.anchorR, t.headR)
	c1, c2 = min(t.anchorC, t.headC), max(t.anchorC, t.headC)
	return r1, c1, r2, c2
}

func (t *tablePreviewState) cellSelected(r, c int) bool {
	r1, c1, r2, c2 := t.selectedRange()
	return r1 >= 0 && r >= r1 && r <= r2 && c >= c1 && c <= c2
}

func (a *App) renderTableWindow(d *doc, sp *splitPreviewState, t *tablePreviewState, m *preview.TableModel, query string, vp ui.Size) {
	widths, totalW := tableColumnWidths(m)
	colOff := make([]float32, m.Cols+1)
	for c, w := range widths {
		colOff[c+1] = colOff[c] + w
	}
	vpW := float32(vp.Width)
	if vpW <= 0 {
		vpW = tableFallbackVP
	}
	vpH := float32(vp.Height)
	if vpH <= 0 {
		vpH = tableFallbackVP
	}
	scrollX := sp.previewScroll.X()
	firstCol := 0
	for firstCol < m.Cols && colOff[firstCol+1] <= scrollX {
		firstCol++
	}
	lastCol := firstCol
	for lastCol < m.Cols && colOff[lastCol] < scrollX+vpW+40 {
		lastCol++
	}
	lead, trail := colOff[firstCol], totalW-colOff[lastCol]
	rows := t.filteredRows(m, query)
	totalRows := len(rows) + 1
	scrollY := sp.previewScroll.Y()
	firstRow := max(0, int(scrollY/tableRowHeight)-2)
	lastRow := min(totalRows, firstRow+int(vpH/tableRowHeight)+5)
	rowWidth := totalW
	if rowWidth <= 0 {
		rowWidth = vpW
	}
	ui.Column().Style(s.Width(rowWidth), s.Align(s.Start)).Children(func() {
		if firstRow > 0 {
			ui.Box().Style(s.Height(float32(firstRow)*tableRowHeight), s.Width(rowWidth))
		}
		for displayRow := firstRow; displayRow < lastRow; displayRow++ {
			if displayRow == 0 {
				a.tableHeaderRow(d, t, m, widths, firstCol, lastCol, lead, trail, rowWidth)
				continue
			}
			modelRow := rows[displayRow-1]
			if modelRow < 0 || modelRow >= m.Rows {
				continue
			}
			a.tableDataRow(d, t, m, modelRow, widths, firstCol, lastCol, lead, trail, rowWidth)
		}
		if lastRow < totalRows {
			ui.Box().Style(s.Height(float32(totalRows-lastRow)*tableRowHeight), s.Width(rowWidth))
		}
	})
}

func (a *App) tableHeaderRow(d *doc, t *tablePreviewState, m *preview.TableModel, widths []float32, firstCol, lastCol int, lead, trail, rowWidth float32) {
	ui.Row().Style(s.Width(rowWidth), s.Height(tableRowHeight), s.NoShrink(true), s.Align(s.Center), s.Background(colors().TabBar), s.BorderColor(colors().Separator), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		if lead > 0 {
			ui.Box().Style(s.Width(lead), s.Height(tableRowHeight))
		}
		for c := firstCol; c < lastCol; c++ {
			idx := c
			label := m.Headers[c]
			if strings.TrimSpace(label) == "" {
				label = fmt.Sprintf("#%d", c+1)
			}
			text := label
			if t.sortCol == c {
				if t.sortAsc {
					text += " ▲"
				} else {
					text += " ▼"
				}
			}
			btn := ui.ButtonBase().Key(struct {
				path string
				kind string
				col  int
			}{d.path, "header", c}).Label(label).Style(s.Width(widths[c]), s.Height(tableRowHeight), s.Padding(0, tableCellPadX), s.NoShrink(true), s.Align(s.Start), s.Justify(s.Start))
			btn.Style(hoverBackground(pillColor))
			btn.OnClick(func() {
				if t.sortCol == idx {
					t.sortAsc = !t.sortAsc
				} else {
					t.sortCol, t.sortAsc = idx, true
				}
				if model, ok := tableModelFromLive(d); ok && idx < model.Cols {
					model.SortByCol(idx, t.sortAsc)
				}
				t.bump()
			})
			btn.Children(func() {
				ui.Text(text).Style(s.FontSize(11), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"))
			})
		}
		if trail > 0 {
			ui.Box().Style(s.Width(trail), s.Height(tableRowHeight))
		}
	})
}

func (a *App) tableDataRow(d *doc, t *tablePreviewState, m *preview.TableModel, modelRow int, widths []float32, firstCol, lastCol int, lead, trail, rowWidth float32) {
	ui.Row().Style(s.Width(rowWidth), s.Height(tableRowHeight), s.NoShrink(true), s.Align(s.Center)).Children(func() {
		if lead > 0 {
			ui.Box().Style(s.Width(lead), s.Height(tableRowHeight))
		}
		for c := firstCol; c < lastCol; c++ {
			idx, row := c, modelRow
			text := m.Cell(row, c)
			cell := ui.ButtonBase().Key(struct {
				path string
				kind string
				row  int
				col  int
			}{d.path, "cell", row, c}).Label(text).Style(s.Width(widths[c]), s.Height(tableRowHeight), s.Padding(0, tableCellPadX), s.NoShrink(true), s.Align(s.Start), s.Justify(s.Start))
			if t.cellSelected(row, c) {
				cell.Style(s.Background(colors().Pill))
			} else {
				cell.Style(hoverBackground(pillColor))
			}
			cell.OnClick(func() {
				shift := ui.Current().Modifiers()&ui.Shift != 0
				if shift && t.anchorR >= 0 {
					t.headR, t.headC = row, idx
				} else {
					t.anchorR, t.anchorC = row, idx
					t.headR, t.headC = row, idx
				}
				t.bump()
			})
			cell.Children(func() {
				ui.Text(text).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"))
			})
		}
		if trail > 0 {
			ui.Box().Style(s.Width(trail), s.Height(tableRowHeight))
		}
	})
}
