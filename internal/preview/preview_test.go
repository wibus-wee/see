package preview

import (
	"archive/zip"
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

func TestAnchorPreservingZoomAndBoundedHighZoomCrop(t *testing.T) {
	z := NewZoomState()
	px, py := 400.0, 300.0
	ox, oy := 100.0, 50.0
	anchorBeforeX := (z.ScrollX + px - ox) / z.Scale
	anchorBeforeY := (z.ScrollY + py - oy) / z.Scale

	z.ZoomAt(16.0, px, py, ox, oy)
	anchorAfterX := (z.ScrollX + px - ox) / z.Scale
	anchorAfterY := (z.ScrollY + py - oy) / z.Scale
	if math.Abs(anchorBeforeX-anchorAfterX) > 1e-6 || math.Abs(anchorBeforeY-anchorAfterY) > 1e-6 {
		t.Fatalf("pointer anchor drifted: before=(%v,%v) after=(%v,%v)", anchorBeforeX, anchorBeforeY, anchorAfterX, anchorAfterY)
	}

	z32 := ZoomState{Scale: 32.0, ScrollX: 5000, ScrollY: 4000}
	crop := z32.ViewportCropRect(2000, 2000, 800, 600, 20)
	if !crop.HighZoom || int64(crop.RasterW)*int64(crop.RasterH) > MaxViewportRasterPixels {
		t.Fatalf("expected bounded HighZoom crop, got %+v", crop)
	}
}

func TestLivePreviewPreservesLastValidFrameAndHSLDarkRemap(t *testing.T) {
	var lp LivePreviewState
	lp.Update(1, func() (any, error) {
		if err := CheckSVG([]byte(`<svg width="100" height="100"><rect/></svg>`), DefaultBudgets()); err != nil {
			return nil, err
		}
		return "frame-v1", nil
	})
	if lp.Stale || lp.LastValidFrame != "frame-v1" {
		t.Fatalf("initial valid frame failed: %+v", lp)
	}

	// Broken intermediate SVG edit must retain last valid frame + gentle error banner!
	lp.Update(2, func() (any, error) {
		if err := CheckSVG([]byte(`<svg width="100" height="100"><path d="M0 0"`), DefaultBudgets()); err != nil {
			return nil, err
		}
		return "should-not-replace", nil
	})
	if !lp.Stale || lp.LastValidFrame != "frame-v1" || lp.ErrorBanner == "" {
		t.Fatalf("expected stale previous valid frame preserved, got %+v", lp)
	}

	// RemapColorDarkHSL preserves pure red hue while mapping paper-white / ink-black.
	rW, gW, bW := RemapColorDarkHSL(255, 255, 255, 0.12, 0.90)
	if rW > 45 || gW > 45 || bW > 45 {
		t.Fatalf("white background not mapped to dark surface: (%d,%d,%d)", rW, gW, bW)
	}
	rR, gR, bR := RemapColorDarkHSL(220, 40, 40, 0.12, 0.90)
	if !(rR > gR && rR > bR) {
		t.Fatalf("red chroma hue lost in dark remap: (%d,%d,%d)", rR, gR, bR)
	}

	// Visible PDF page queue strictly prioritizes active visible page.
	q := NewPDFPageQueue(10)
	q.SetCurrentPage(5)
	first, ok := q.Next()
	if !ok || first.Page != 5 || first.IsThumbnail {
		t.Fatalf("expected current visible page 5 non-thumbnail first, got %+v", first)
	}
}

func TestParsersEnforceHardDoSBudgetsAndZipBombCap(t *testing.T) {
	// 1. Deep SVG nesting > MaxNestingDepth rejected safely.
	deepSVG := strings.Repeat("<g>", 200) + strings.Repeat("</g>", 200)
	svgDoc := `<svg width="100" height="100">` + deepSVG + `</svg>`
	if err := CheckSVG([]byte(svgDoc), Budgets{MaxNestingDepth: 64}); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded for deep SVG, got %v", err)
	}

	// 2. Huge pixel area SVG rejected safely.
	hugeAreaSVG := `<svg width="50000" height="50000"><rect/></svg>`
	if err := CheckSVG([]byte(hugeAreaSVG), DefaultBudgets()); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded for pixel area, got %v", err)
	}

	// 3. Deep nested Markdown rejected safely.
	deepMD := strings.Repeat("> ", 200) + "text\n"
	if err := CheckMarkdown([]byte(deepMD), Budgets{MaxNestingDepth: 64}); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded for deep markdown, got %v", err)
	}
	deepDetails := strings.Repeat("<details><summary>s</summary>\n", 200) + "body\n" + strings.Repeat("</details>\n", 200)
	if err := CheckMarkdown([]byte(deepDetails), DefaultBudgets()); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded for 200 nested <details>, got %v", err)
	}
	deepDivs := strings.Repeat("<div>\n", 200) + "body\n" + strings.Repeat("</div>\n", 200)
	if err := CheckMarkdown([]byte(deepDivs), DefaultBudgets()); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded for 200 nested <div>, got %v", err)
	}
	// Sequential non-nested containers and fenced HTML examples remain allowed.
	flatDivs := strings.Repeat("<div>ok</div>\n", 200)
	if err := CheckMarkdown([]byte(flatDivs), DefaultBudgets()); err != nil {
		t.Fatalf("unexpected error for flat <div> blocks: %v", err)
	}
	fencedDetails := "```html\n" + deepDetails + "```\n"
	if err := CheckMarkdown([]byte(fencedDetails), DefaultBudgets()); err != nil {
		t.Fatalf("unexpected error for fenced <details>: %v", err)
	}

	// 4. Zip bomb header/expansion capped cleanly.
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	w, _ := zw.Create("bomb.txt")
	_, _ = w.Write(bytes.Repeat([]byte("A"), 2048))
	_ = zw.Close()
	zr, err := zip.NewReader(bytes.NewReader(zbuf.Bytes()), int64(zbuf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckZipContainer(zr, Budgets{MaxDecompressedBytes: 512}); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected zip bomb rejection, got %v", err)
	}
	f, _ := zr.File[0].Open()
	defer f.Close()
	if _, err := ReadArchiveEntryBounded(f, 512); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected bounded stream rejection, got %v", err)
	}
}

func TestSourceMapAnchorsAndLineFraction(t *testing.T) {
	m := NewSourceMap([]SourceSpan{
		{ID: "block-0", Kind: "heading", StartByte: 0, EndByte: 8, StartLine: 0, EndLine: 0},
		{ID: "block-1", Kind: "paragraph", StartByte: 10, EndByte: 40, StartLine: 2, EndLine: 4},
	}, 10)
	if got := m.AnchorForLine(3); got != "block-1" {
		t.Fatalf("AnchorForLine(3) = %q, want block-1", got)
	}
	if got := m.AnchorForLine(8); got != "block-1" {
		t.Fatalf("AnchorForLine(8) = %q, want nearest preceding block-1", got)
	}
	if got := m.FractionForLine(9); got != 1 {
		t.Fatalf("FractionForLine(9) = %v, want 1", got)
	}
	if got := m.LineForFraction(0.5); got != 5 {
		t.Fatalf("LineForFraction(0.5) = %d, want 5", got)
	}
	if got := m.LineForFraction(2); got != 9 {
		t.Fatalf("LineForFraction clamps to 9, got %d", got)
	}
}

func TestTableModelAndOffsetDriftTable(t *testing.T) {
	csvData := "name,score\nalice,10\nbob,30\ncharlie,20\n"
	tbl, err := ParseTable(strings.NewReader(csvData), ',', DefaultBudgets())
	if err != nil || tbl.Rows != 3 || tbl.Cols != 2 {
		t.Fatalf("ParseTable = %+v, err=%v", tbl, err)
	}
	tbl.SortByCol(1, false)
	if tbl.Cell(0, 0) != "bob" || tbl.Cell(2, 0) != "alice" {
		t.Fatalf("SortByCol desc failed: top=%q bottom=%q", tbl.Cell(0, 0), tbl.Cell(2, 0))
	}
	if matches := tbl.FilterCol(0, "ali"); len(matches) != 1 || matches[0] != 2 {
		t.Fatalf("FilterCol = %v", matches)
	}
	if sel := tbl.SelectRange(0, 0, 1, 1); sel != "bob\t30\ncharlie\t20" {
		t.Fatalf("SelectRange = %q", sel)
	}

	dt := NewOffsetDriftTable([]SourceSpan{{ID: "cb-1", Kind: "checkbox", StartByte: 50, EndByte: 55}})
	dt.RecordEdit(10, 12)
	sp, ok := dt.SpanByID("cb-1")
	if !ok || sp.StartByte != 62 || sp.EndByte != 67 {
		t.Fatalf("OffsetDriftTable translated span = %+v, ok=%v", sp, ok)
	}
	if !RunWithinFrameBudget(50*time.Millisecond, func() {}) {
		t.Fatal("no-op exceeded 50ms budget")
	}
}
