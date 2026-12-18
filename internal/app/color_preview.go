package app

import (
	"fmt"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/colorliteral"
	"see/internal/workspace"
	"see/locales"
)

const (
	maxColorPreviewLiterals = 512
	colorViewportMargin     = 40
	colorSliceMaxBytes      = 64 << 10
)

type colorLiteralCache struct {
	version   uint64
	startLine int
	endLine   int
	parsed    bool
	literals  []colorliteral.Literal
}

type colorPreviewState struct {
	path         string
	start        int
	origStart    int
	origEnd      int
	curEnd       int
	origRaw      string
	curRaw       string
	version      uint64
	literal      colorliteral.Literal
	format       colorliteral.ColorFormat
	open         bool
	openSig      *ui.Signal[bool]
	dragging     bool
	dirtyWrite   bool
	dragCount    int
}

// BeginColorPicker starts an interactive single-undo-group editing session on the
// color literal at lit (`REQ-VIEW-110`).
func (a *App) BeginColorPicker(g *group, d *doc, lit colorliteral.Literal) *colorPreviewState {
	if g == nil || d == nil || d.buf == nil {
		return nil
	}
	fmtKind := colorliteral.FormatHex
	lower := strings.ToLower(lit.Raw)
	switch {
	case strings.HasPrefix(lower, "rgb"):
		fmtKind = colorliteral.FormatRGB
	case strings.HasPrefix(lower, "hsl"):
		fmtKind = colorliteral.FormatHSL
	}
	st := &colorPreviewState{
		path:      d.path,
		start:     lit.Start,
		origStart: lit.Start,
		origEnd:   lit.End,
		curEnd:    lit.End,
		origRaw:   lit.Raw,
		curRaw:    lit.Raw,
		version:   d.buf.Version(),
		literal:   lit,
		format:    fmtKind,
		open:      true,
	}
	g.colorPreview = st
	return st
}

// UpdateColorPicker previews c in fmtKind on d.buf using non-undo-polluting
// intermediate updates so N drags coalesce into 1 Commit undo step (`REQ-VIEW-110`).
func (p *colorPreviewState) UpdateColor(d *doc, c colorliteral.Color, f colorliteral.ColorFormat) {
	if p == nil || d == nil || d.buf == nil || d.lossy {
		return
	}
	p.dragging = true
	p.dragCount++
	p.format = f
	p.literal.Color = c
	formatted := colorliteral.FormatColor(c, f)
	if formatted == p.curRaw {
		return
	}
	d.buf.EditRemote(editor.Edit{Start: p.origStart, End: p.curEnd, Text: formatted})
	p.curRaw = formatted
	p.curEnd = p.origStart + len(formatted)
	p.literal.Raw = formatted
	p.literal.End = p.curEnd
	p.version = d.buf.Version()
	p.dirtyWrite = formatted != p.origRaw
}

// CycleFormat cycles HEX <-> RGB <-> HSL while preserving color value.
func (p *colorPreviewState) CycleFormat(d *doc) {
	if p == nil {
		return
	}
	p.UpdateColor(d, p.literal.Color, p.format.Next())
}

// Commit finalizes all interactive color changes as a SINGLE atomic undoable edit.
func (p *colorPreviewState) Commit(d *doc) {
	if p == nil || d == nil || d.buf == nil || !p.dirtyWrite || p.curRaw == p.origRaw {
		return
	}
	finalRaw := p.curRaw
	// Restore baseline silently before recording ONE atomic undoable Edit (`REQ-VIEW-110`).
	d.buf.EditRemote(editor.Edit{Start: p.origStart, End: p.curEnd, Text: p.origRaw})
	d.buf.Edit(editor.Edit{Start: p.origStart, End: p.origEnd, Text: finalRaw})
	p.curEnd = p.origStart + len(finalRaw)
	p.version = d.buf.Version()
	p.dirtyWrite = false
	p.dragging = false
}

// Cancel reverts any uncommitted picker drag edits back to the original literal.
func (p *colorPreviewState) Cancel(d *doc) {
	if p == nil || d == nil || d.buf == nil || !p.dirtyWrite || p.curRaw == p.origRaw {
		return
	}
	d.buf.EditRemote(editor.Edit{Start: p.origStart, End: p.curEnd, Text: p.origRaw})
	p.curRaw = p.origRaw
	p.curEnd = p.origEnd
	p.literal.Raw = p.origRaw
	p.literal.End = p.origEnd
	p.dirtyWrite = false
	p.dragging = false
	p.version = d.buf.Version()
}

func (g *group) dismissColorPreview() {
	if g.colorPreview != nil {
		g.colorPreview.open = false
		if g.colorPreview.openSig != nil {
			g.colorPreview.openSig.Set(false)
		}
		g.colorPreview = nil
	}
}

func isHashCommentFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".py", ".sh", ".bash", ".zsh", ".yml", ".yaml", ".toml", ".rb":
		return true
	}
	return false
}

func (d *doc) colorLiterals() []colorliteral.Literal {
	return d.colorLiteralsInRange(0, -1)
}

func (d *doc) colorLiteralsInRange(firstLine, lastLine int) []colorliteral.Literal {
	if d.buf == nil || d.plain || d.lossy || d.buf.Len() > workspace.PlainLimit {
		return nil
	}
	totalLines := d.buf.LineCount()
	if totalLines <= 0 {
		return nil
	}
	if lastLine < 0 {
		firstLine = 0
		lastLine = min(totalLines-1, 200)
	}
	loLine := max(0, firstLine-colorViewportMargin)
	hiLine := min(totalLines-1, lastLine+colorViewportMargin)

	version := d.buf.Version()
	if d.colorCache.parsed && d.colorCache.version == version &&
		d.colorCache.startLine == loLine && d.colorCache.endLine == hiLine {
		return d.colorCache.literals
	}

	startOff := d.buf.Offset(editor.Pos{Line: loLine, Col: 0})
	endOff := d.buf.Offset(editor.Pos{Line: hiLine, Col: len(d.buf.Line(hiLine))})
	if endOff-startOff > colorSliceMaxBytes {
		endOff = startOff + colorSliceMaxBytes
	}
	sliceText := d.buf.Slice(startOff, endOff)
	literals := colorliteral.ParseCodeSlice(sliceText, startOff, isHashCommentFile(d.path), maxColorPreviewLiterals)
	d.colorCache = colorLiteralCache{
		version:   version,
		startLine: loLine,
		endLine:   hiLine,
		parsed:    true,
		literals:  literals,
	}
	return literals
}

func (a *App) colorReplacements(g *group, d *doc, st *editor.State) []editor.Replacement {
	first, last := 0, -1
	if st != nil {
		first, last = st.VisibleLines()
		if last < first {
			first, last = 0, -1
		}
	}
	literals := d.colorLiteralsInRange(first, last)
	if len(literals) == 0 {
		return nil
	}
	fontSize := st.Font.Size
	if fontSize <= 0 {
		fontSize = 13
	}
	const dotSize, gap = float32(10), float32(4)
	replacements := make([]editor.Replacement, 0, len(literals))
	for _, literal := range literals {
		literal := literal
		glyph := literal.Raw[:1]
		glyphWidth := fontSize * 0.6
		replacements = append(replacements, editor.Replacement{
			Start:       literal.Start,
			End:         literal.Start + 1,
			Width:       dotSize + gap + glyphWidth,
			Interactive: true,
			Content: func(e ui.Element, r editor.Replacement) {
				var dot ui.Element
				open := ui.NewSignal(false)
				e.Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(gap), s.Align(s.Center)).Children(func() {
						label := fmt.Sprintf(locales.ColorPreviewButton(), literal.Raw)
						key := struct {
							group  int
							path   string
							offset int
						}{g.id, d.path, r.Start}
						dot = ui.ButtonBase().Key(key).Style(
							s.Width(dotSize), s.Height(dotSize), s.Radius(dotSize/2), s.NoShrink(true), s.Cursor(s.CursorPointer),
							s.Background(colorliteralColor(literal.Color)), s.BorderWidth(1), s.BorderColor(s.Palette.TextMuted),
							s.Hover(s.BorderWidth(2), s.BorderColor(s.Palette.Accent)),
							s.Pressed(s.BorderWidth(2), s.BorderColor(s.Palette.Accent)),
						).KeepFocus().Label(label).Tooltip(label)
						dot.OnClick(func() {
							a.observeFocusedGroup(g)
							g.dismissColorPreview()
							cp := a.BeginColorPicker(g, d, literal)
							if cp != nil {
								cp.openSig = open
							}
							open.Set(true)
						})
						ui.Text(glyph).Style(s.Font(st.Font.Family), s.FontSize(fontSize), s.TextColor(s.Palette.Text)).
							OnPointer(func(ev ui.PointerEvent) {
								if ev.Kind != ui.PointerPress || ev.Button != 0 {
									return
								}
								offset := r.Start
								if ev.X >= glyphWidth/2 {
									offset = r.End
								}
								st.SetSelections(editor.Selection{Anchor: offset, Head: offset})
							})
					})
				})
				ui.Popover(dot, open, func(_ ui.Element) {
					if preview := g.colorPreview; preview != nil && preview.openSig == open {
						colorPreviewPanel(d, preview)
					}
				})
				ui.Effect(func() {
					if preview := g.colorPreview; !open.Get() && preview != nil && preview.openSig == open {
						preview.Commit(d)
						g.dismissColorPreview()
					}
				})
				ui.OnCleanup(func() {
					if preview := g.colorPreview; preview != nil && preview.openSig == open {
						preview.Commit(d)
						g.dismissColorPreview()
					}
				})
			},
		})
	}
	return replacements
}

func colorPreviewPanel(d *doc, preview *colorPreviewState) {
	label := fmt.Sprintf(locales.ColorPreviewButton(), preview.literal.Raw)
	ui.Column().Style(s.Padding(6), s.Gap(6)).Children(func() {
		ui.Box().Key("color-preview-canvas").Style(s.Width(120), s.Height(40), s.Radius(4), s.Overflow(s.Clip)).
			Role(ui.RoleGroup).Label(label).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Box().Key("color-preview-light").Style(s.Grow(1), s.Height(s.Fill), s.Background(s.RGB(255, 255, 255))).Role(ui.RoleGroup).Label(locales.ColorPreviewLight())
				ui.Box().Key("color-preview-dark").Style(s.Grow(1), s.Height(s.Fill), s.Background(s.RGB(24, 24, 27))).Role(ui.RoleGroup).Label(locales.ColorPreviewDark())
			})
			ui.Box().Key("color-preview-band").Style(s.Position(s.Absolute), s.Left(6), s.Right(6), s.Top(10), s.Height(20), s.Radius(3), s.Background(colorliteralColor(preview.literal.Color)))
		})
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(preview.literal.Raw).Style(s.FontSize(11), s.SingleLine(true))
			ui.Button("Format").Style(s.FontSize(10), s.Padding(2, 6)).OnClick(func() {
				preview.CycleFormat(d)
			})
		})
	})
}

func colorliteralColor(color colorliteral.Color) s.Color {
	return s.RGBA(color.R, color.G, color.B, float32(color.A)/255)
}
