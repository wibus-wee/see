package formatter

import (
	"unicode/utf8"
)

// ByteEdit represents a minimal half-open byte replacement [Start, End) in the
// original document text so unrelated lines, carets, and folds remain intact,
// and all edits apply inside a single undoable transaction (`REQ-RUN-050`).
type ByteEdit struct {
	Start int
	End   int
	Text  string
}

type lineSlice struct {
	start    int // byte start in source
	end      int // byte end excluding EOL
	fullEnd  int // byte end including EOL
	raw      string
	withEOL  string
}

func splitLinesWithOffsets(s string) []lineSlice {
	if s == "" {
		return nil
	}
	var out []lineSlice
	i := 0
	n := len(s)
	for i < n {
		start := i
		for i < n && s[i] != '\n' && s[i] != '\r' {
			i++
		}
		end := i
		if i < n {
			if s[i] == '\r' && i+1 < n && s[i+1] == '\n' {
				i += 2
			} else {
				i++
			}
		}
		out = append(out, lineSlice{
			start:   start,
			end:     end,
			fullEnd: i,
			raw:     s[start:end],
			withEOL: s[start:i],
		})
	}
	return out
}

// ComputeMinimalLineEdits computes a minimal Myers line-level diff between
// beforeText and afterText and translates it into minimal disjoint ByteEdits.
func ComputeMinimalLineEdits(beforeText, afterText string) []ByteEdit {
	if beforeText == afterText {
		return nil
	}
	a := splitLinesWithOffsets(beforeText)
	b := splitLinesWithOffsets(afterText)

	// Fast trim of identical prefix and suffix lines.
	prefix := 0
	for prefix < len(a) && prefix < len(b) && a[prefix].withEOL == b[prefix].withEOL {
		prefix++
	}
	aEnd, bEnd := len(a), len(b)
	for aEnd > prefix && bEnd > prefix && a[aEnd-1].withEOL == b[bEnd-1].withEOL {
		aEnd--
		bEnd--
	}

	subA := a[prefix:aEnd]
	subB := b[prefix:bEnd]

	// Guard quadratic blowup on enormous whole-file rewrites: single minimal block replace.
	const maxMyersSum = 4000
	if len(subA)+len(subB) > maxMyersSum {
		startOff := len(beforeText)
		if prefix < len(a) {
			startOff = a[prefix].start
		}
		endOff := len(beforeText)
		if aEnd < len(a) {
			endOff = a[aEnd].start
		}
		afterStart := len(afterText)
		if prefix < len(b) {
			afterStart = b[prefix].start
		}
		afterEnd := len(afterText)
		if bEnd < len(b) {
			afterEnd = b[bEnd].start
		}
		return []ByteEdit{{Start: startOff, End: endOff, Text: afterText[afterStart:afterEnd]}}
	}

	ops := myersDiffLines(subA, subB)
	var edits []ByteEdit
	for i := 0; i < len(ops); {
		if ops[i].kind == diffKeep {
			i++
			continue
		}
		var delStart, delEnd int
		var insText string
		haveDel := false
		for i < len(ops) && ops[i].kind != diffKeep {
			if ops[i].kind == diffDel {
				sl := subA[ops[i].idx]
				if !haveDel {
					delStart = sl.start
					haveDel = true
				}
				delEnd = sl.fullEnd
			} else {
				insText += subB[ops[i].idx].withEOL
			}
			i++
		}
		if !haveDel {
			// Pure insertion right before next line or end of prefix/file
			insertOff := len(beforeText)
			if i < len(ops) && ops[i].kind == diffKeep {
				insertOff = subA[ops[i].idx].start
			} else if aEnd < len(a) {
				insertOff = a[aEnd].start
			} else if len(a) > 0 && aEnd > 0 {
				insertOff = a[aEnd-1].fullEnd
			}
			delStart, delEnd = insertOff, insertOff
		}
		edits = append(edits, ByteEdit{Start: delStart, End: delEnd, Text: insText})
	}
	return edits
}

type diffKind uint8

const (
	diffKeep diffKind = iota
	diffDel
	diffIns
)

type diffOp struct {
	kind diffKind
	idx  int
}

func myersDiffLines(a, b []lineSlice) []diffOp {
	n, m := len(a), len(b)
	if n == 0 && m == 0 {
		return nil
	}
	if n == 0 {
		ops := make([]diffOp, m)
		for i := range m {
			ops[i] = diffOp{kind: diffIns, idx: i}
		}
		return ops
	}
	if m == 0 {
		ops := make([]diffOp, n)
		for i := range n {
			ops[i] = diffOp{kind: diffDel, idx: i}
		}
		return ops
	}

	maxD := n + m
	v := make([]int, 2*maxD+1)
	var trace [][]int
	offset := maxD
	for d := 0; d <= maxD; d++ {
		cp := make([]int, len(v))
		copy(cp, v)
		trace = append(trace, cp)
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[offset+k-1] < v[offset+k+1]) {
				x = v[offset+k+1]
			} else {
				x = v[offset+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x].withEOL == b[y].withEOL {
				x++
				y++
			}
			v[offset+k] = x
			if x >= n && y >= m {
				return backtrackMyers(trace, a, b, d, offset)
			}
		}
	}
	return nil
}

func backtrackMyers(trace [][]int, a, b []lineSlice, maxD, offset int) []diffOp {
	x, y := len(a), len(b)
	var rev []diffOp
	for d := maxD; d > 0; d-- {
		v := trace[d]
		k := x - y
		var prevK int
		if k == -d || (k != d && v[offset+k-1] < v[offset+k+1]) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := v[offset+prevK]
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			x--
			y--
			rev = append(rev, diffOp{kind: diffKeep, idx: x})
		}
		if x == prevX {
			y--
			rev = append(rev, diffOp{kind: diffIns, idx: y})
		} else {
			x--
			rev = append(rev, diffOp{kind: diffDel, idx: x})
		}
	}
	for x > 0 && y > 0 {
		x--
		y--
		rev = append(rev, diffOp{kind: diffKeep, idx: x})
	}
	// Reverse in place
	for l, r := 0, len(rev)-1; l < r; l, r = l+1, r-1 {
		rev[l], rev[r] = rev[r], rev[l]
	}
	return rev
}

// RangeOffsets translates UTF-8 byte offsets [byteStart, byteEnd) in text to
// rune offsets and UTF-16 code-unit offsets cleanly for formatters such as
// Prettier or clang-format (`REQ-RUN-060`).
type RangeOffsets struct {
	ByteStart  int
	ByteEnd    int
	RuneStart  int
	RuneEnd    int
	UTF16Start int
	UTF16End   int
}

// ConvertByteRange converts byte range [start, end) in text into UTF-16 code units
// and rune counts without splitting multi-byte UTF-8 or surrogate characters.
func ConvertByteRange(text string, start, end int) RangeOffsets {
	start = clampRuneBoundary(text, max(0, min(start, len(text))))
	end = clampRuneBoundary(text, max(start, min(end, len(text))))

	runesBefore, utf16Before := countRunesAndUTF16(text[:start])
	runesMid, utf16Mid := countRunesAndUTF16(text[start:end])
	return RangeOffsets{
		ByteStart:  start,
		ByteEnd:    end,
		RuneStart:  runesBefore,
		RuneEnd:    runesBefore + runesMid,
		UTF16Start: utf16Before,
		UTF16End:   utf16Before + utf16Mid,
	}
}

func clampRuneBoundary(s string, pos int) int {
	for pos > 0 && pos < len(s) && !utf8.RuneStart(s[pos]) {
		pos--
	}
	return pos
}

func countRunesAndUTF16(s string) (runes, utf16 int) {
	for _, r := range s {
		runes++
		if r > 0xFFFF {
			utf16 += 2
		} else {
			utf16++
		}
	}
	return runes, utf16
}
