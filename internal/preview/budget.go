// Package preview provides pointer-anchored visual zoom with bounded viewport
// rasterization, error-tolerant split previews, prioritized PDF dark-mode
// lightness remapping, flat CSV tables, DoS-budgeted parsers, and editable
// rich-document source maps (`SPEC-015` REQ-VIEW-060..100).
package preview

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// ErrBudgetExceeded is returned when an untrusted preview input exceeds DoS safety caps (`REQ-VIEW-090`).
var ErrBudgetExceeded = errors.New("preview parser budget exceeded")

// Budgets enforces hard limits across native in-process document/media parsers.
type Budgets struct {
	MaxNodes             int
	MaxNestingDepth      int
	MaxPixelArea         int64
	MaxDecompressedBytes int64
	MaxTableRows         int
	MaxTableCols         int
}

// DefaultBudgets returns conservative hard ceilings blocking zip bombs, deep nesting, and OOM payloads.
func DefaultBudgets() Budgets {
	return Budgets{
		MaxNodes:             50_000,
		MaxNestingDepth:      128,
		MaxPixelArea:         64_000_000,
		MaxDecompressedBytes: 64 << 20,
		MaxTableRows:         200_000,
		MaxTableCols:         1024,
	}
}

func (b Budgets) withDefaults() Budgets {
	d := DefaultBudgets()
	if b.MaxNodes <= 0 {
		b.MaxNodes = d.MaxNodes
	}
	if b.MaxNestingDepth <= 0 {
		b.MaxNestingDepth = d.MaxNestingDepth
	}
	if b.MaxPixelArea <= 0 {
		b.MaxPixelArea = d.MaxPixelArea
	}
	if b.MaxDecompressedBytes <= 0 {
		b.MaxDecompressedBytes = d.MaxDecompressedBytes
	}
	if b.MaxTableRows <= 0 {
		b.MaxTableRows = d.MaxTableRows
	}
	if b.MaxTableCols <= 0 {
		b.MaxTableCols = d.MaxTableCols
	}
	return b
}

// CheckSVG validates well-formedness and enforces MaxNodes, MaxNestingDepth,
// and width*height <= MaxPixelArea bounds iterably without recursion (`REQ-VIEW-090`).
func CheckSVG(src []byte, b Budgets) error {
	b = b.withDefaults()
	if int64(len(src)) > b.MaxDecompressedBytes {
		return fmt.Errorf("%w: svg exceeds %d bytes", ErrBudgetExceeded, b.MaxDecompressedBytes)
	}
	dec := xml.NewDecoder(bytes.NewReader(src))
	dec.Strict = true
	depth, nodes := 0, 0
	sawRoot := false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("svg syntax error: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			nodes++
			if nodes > b.MaxNodes {
				return fmt.Errorf("%w: svg nodes > %d", ErrBudgetExceeded, b.MaxNodes)
			}
			depth++
			if depth > b.MaxNestingDepth {
				return fmt.Errorf("%w: svg nesting depth > %d", ErrBudgetExceeded, b.MaxNestingDepth)
			}
			if !sawRoot {
				sawRoot = true
				if !strings.EqualFold(t.Name.Local, "svg") {
					return fmt.Errorf("svg root element expected, got <%s>", t.Name.Local)
				}
				if err := checkSVGPixelBudget(t.Attr, b.MaxPixelArea); err != nil {
					return err
				}
			}
		case xml.EndElement:
			if depth > 0 {
				depth--
			}
		}
	}
	if !sawRoot {
		return errors.New("svg empty or missing root <svg> element")
	}
	if depth != 0 {
		return errors.New("svg unclosed element")
	}
	return nil
}

func checkSVGPixelBudget(attrs []xml.Attr, maxArea int64) error {
	var w, h float64
	for _, a := range attrs {
		switch strings.ToLower(a.Name.Local) {
		case "width":
			w = parseSVGDim(a.Value)
		case "height":
			h = parseSVGDim(a.Value)
		}
	}
	if w > 0 && h > 0 {
		if w*h > float64(maxArea) {
			return fmt.Errorf("%w: pixel area %.0f exceeds %d", ErrBudgetExceeded, w*h, maxArea)
		}
	}
	return nil
}

func parseSVGDim(v string) float64 {
	v = strings.TrimSpace(v)
	v = strings.TrimSuffix(strings.TrimSuffix(v, "px"), "pt")
	n, _ := strconv.ParseFloat(v, 64)
	return n
}

// CheckMarkdown scans Markdown structure iteratively enforcing MaxNodes and
// MaxNestingDepth (blockquotes/lists) without stack overflow on hostile nesting (`REQ-VIEW-090`).
func CheckMarkdown(src []byte, b Budgets) error {
	b = b.withDefaults()
	if int64(len(src)) > b.MaxDecompressedBytes {
		return fmt.Errorf("%w: markdown exceeds %d bytes", ErrBudgetExceeded, b.MaxDecompressedBytes)
	}
	nodes := 0
	for line := range strings.SplitSeq(string(src), "\n") {
		nodes++
		if nodes > b.MaxNodes {
			return fmt.Errorf("%w: markdown blocks > %d", ErrBudgetExceeded, b.MaxNodes)
		}
		depth := countMarkdownNesting(line)
		if depth > b.MaxNestingDepth {
			return fmt.Errorf("%w: markdown nesting depth %d > %d", ErrBudgetExceeded, depth, b.MaxNestingDepth)
		}
	}
	return nil
}

func countMarkdownNesting(line string) int {
	depth := 0
	i := 0
	for i < len(line) {
		switch line[i] {
		case '>':
			depth++
			i++
		case ' ', '\t':
			// Detect consecutive indented list markers (2+ spaces or tab)
			spaces := 0
			for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
				if line[i] == '\t' {
					spaces += 4
				} else {
					spaces++
				}
				i++
			}
			if spaces >= 2 && i < len(line) && (line[i] == '-' || line[i] == '*' || line[i] == '+') {
				depth += spaces / 2
			}
			continue
		default:
			if line[i] == '-' || line[i] == '*' || line[i] == '+' {
				depth++
				i++
				continue
			}
			return depth
		}
	}
	return depth
}

// CheckZipContainer inspects a zip-based container (e.g. DOCX/ODF/EPUB) without
// allocating uncompressed payloads, rejecting entry counts or total expanded size over budget (`REQ-VIEW-090`).
func CheckZipContainer(zr *zip.Reader, b Budgets) error {
	b = b.withDefaults()
	if zr == nil {
		return errors.New("nil zip container")
	}
	if len(zr.File) > b.MaxNodes {
		return fmt.Errorf("%w: archive entries %d > %d", ErrBudgetExceeded, len(zr.File), b.MaxNodes)
	}
	var total uint64
	for _, f := range zr.File {
		if total+f.UncompressedSize64 > uint64(b.MaxDecompressedBytes) {
			return fmt.Errorf("%w: decompressed archive size exceeds %d bytes", ErrBudgetExceeded, b.MaxDecompressedBytes)
		}
		total += f.UncompressedSize64
	}
	return nil
}

// ReadArchiveEntryBounded reads from r up to maxBytes, returning ErrBudgetExceeded
// if the compressed stream expands past maxBytes (defending against forged zip headers).
func ReadArchiveEntryBounded(r io.Reader, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultBudgets().MaxDecompressedBytes
	}
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: decompressed entry exceeds %d bytes", ErrBudgetExceeded, maxBytes)
	}
	return data, nil
}
