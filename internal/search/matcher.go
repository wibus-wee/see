package search

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"regexp"
	"regexp/syntax"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MatchMode describes the execution tier selected by the adaptive search compiler.
type MatchMode uint8

const (
	ModeLiteral MatchMode = iota
	ModeLinearRegex
	ModeBacktrackingPrefiltered
)

// DefaultMaxBacktrackSteps caps recursive regex verification per line/block
// to prevent catastrophic backtracking stalls (ReDoS).
const DefaultMaxBacktrackSteps = 250_000

// ErrBacktrackLimit is reported when an advanced regex exceeds its step budget.
var ErrBacktrackLimit = errors.New("regex backtracking limit exceeded")

// QueryMatch holds one match within a searched line or multiline block.
type QueryMatch struct {
	Line       int
	Col        int
	End        int
	Groups     []int // start/end byte offsets relative to matched line/block
	LineText   string
	RawLineLen int
}

// Matcher compiles Options into the lowest-cost accurate matching tier.
type Matcher struct {
	opts       Options
	mode       MatchMode
	multiline  bool
	needle     string
	needleFold string
	linearRe   *regexp.Regexp
	prefilter  *regexp.Regexp
	advanced   *advPattern
	maxSteps   int
}

func (m *Matcher) Mode() MatchMode                { return m.mode }
func (m *Matcher) Multiline() bool                { return m.multiline }
func (m *Matcher) IsValidUTF8Bytes(b []byte) bool { return utf8.Valid(b) }

// NeedsBacktrackingEngine reports whether a regex query requires features
// outside standard RE2 linear automata (lookaround, backreferences, atomic groups).
func NeedsBacktrackingEngine(query string) bool {
	return strings.Contains(query, "(?=") ||
		strings.Contains(query, "(?!") ||
		strings.Contains(query, "(?<=") ||
		strings.Contains(query, "(?<!") ||
		strings.Contains(query, "(?>") ||
		hasBackreference(query)
}

func hasBackreference(pattern string) bool {
	escaped := false
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		if escaped {
			if c >= '1' && c <= '9' {
				return true
			}
			escaped = false
			continue
		}
		if c == '\\' {
			escaped = true
		}
	}
	return false
}

// RelaxPatternForPrefilter constructs a guaranteed over-approximating linear RE2
// regex from an advanced regex containing lookarounds, atomic groups, or
// backreferences by stripping lookaround assertions and widening backreferences.
func RelaxPatternForPrefilter(pattern string) string {
	var b strings.Builder
	b.Grow(len(pattern))
	for i := 0; i < len(pattern); {
		if pattern[i] == '\\' && i+1 < len(pattern) {
			next := pattern[i+1]
			if next >= '1' && next <= '9' {
				b.WriteString(`[^\r\n]*`)
				i += 2
				continue
			}
			b.WriteByte(pattern[i])
			b.WriteByte(next)
			i += 2
			continue
		}
		if strings.HasPrefix(pattern[i:], "(?>") {
			b.WriteString("(?:")
			i += 3
			continue
		}
		if strings.HasPrefix(pattern[i:], "(?=") ||
			strings.HasPrefix(pattern[i:], "(?!") ||
			strings.HasPrefix(pattern[i:], "(?<=") ||
			strings.HasPrefix(pattern[i:], "(?<!") {
			// Skip balanced group for assertions; assertions don't consume input in lookahead/behind.
			end := findBalancedParenClose(pattern, i)
			if end < 0 {
				return ""
			}
			i = end + 1
			continue
		}
		b.WriteByte(pattern[i])
		i++
	}
	return b.String()
}

func findBalancedParenClose(s string, openIdx int) int {
	depth := 0
	inClass := false
	escaped := false
	for i := openIdx; i < len(s); i++ {
		c := s[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' {
			escaped = true
			continue
		}
		if inClass {
			if c == ']' {
				inClass = false
			}
			continue
		}
		switch c {
		case '[':
			inClass = true
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// CompileMatcher chooses the lowest-cost accurate matching tier for opts.
// IsMultilineQuery reports whether a query spans or matches across lines.
func IsMultilineQuery(query string, isRegexp bool) bool {
	if strings.ContainsAny(query, "\n\r") {
		return true
	}
	return isRegexp && (strings.Contains(query, `\n`) || strings.Contains(query, `\r`) || strings.Contains(query, `(?s)`))
}

// CompileMatcher turns Options into a four-tier Matcher.
func CompileMatcher(opts Options) (*Matcher, error) {
	if opts.Query == "" {
		return nil, errors.New("empty query")
	}
	multiline := IsMultilineQuery(opts.Query, opts.Regexp)
	m := &Matcher{
		opts:      opts,
		multiline: multiline,
		maxSteps:  DefaultMaxBacktrackSteps,
	}

	if !opts.Regexp && !opts.WholeWord && !multiline {
		m.mode = ModeLiteral
		m.needle = opts.Query
		if !opts.CaseSensitive {
			m.needleFold = strings.ToLower(opts.Query)
		}
		return m, nil
	}

	if opts.Regexp && NeedsBacktrackingEngine(opts.Query) {
		adv, err := compileAdvPattern(opts.Query, opts.CaseSensitive, opts.WholeWord)
		if err != nil {
			return nil, err
		}
		m.mode = ModeBacktrackingPrefiltered
		m.advanced = adv
		relaxed := RelaxPatternForPrefilter(opts.Query)
		if relaxed != "" {
			if !opts.CaseSensitive {
				relaxed = "(?i)" + relaxed
			}
			if _, synErr := syntax.Parse(relaxed, syntax.Perl); synErr == nil {
				m.prefilter, _ = regexp.Compile(relaxed)
			}
		}
		return m, nil
	}

	pat := opts.Query
	if !opts.Regexp {
		pat = regexp.QuoteMeta(pat)
	}
	if opts.WholeWord {
		pat = `\b(?:` + pat + `)\b`
	}
	if !opts.CaseSensitive {
		pat = `(?i)` + pat
	}
	if _, err := syntax.Parse(pat, syntax.Perl); err != nil {
		return nil, err
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		return nil, err
	}
	m.mode = ModeLinearRegex
	m.linearRe = re
	return m, nil
}

// SearchText finds all matches in raw UTF-8 text (respecting unified LF/CR/CRLF
// line endings), returning the matches and whether a backtracking limit hit.
func (m *Matcher) SearchText(raw string, limit int) (matches []Match, capped bool) {
	if raw == "" {
		return nil, false
	}
	if m.multiline && (m.mode == ModeLinearRegex || m.mode == ModeBacktrackingPrefiltered) {
		return m.searchMultiline(raw, limit)
	}
	lineIdx := 0
	for start := 0; start <= len(raw); {
		if limit > 0 && len(matches) >= limit {
			return matches, capped
		}
		end, nextStart := nextStrictLineBounds(raw, start)
		line := raw[start:end]
		rem := -1
		if limit > 0 {
			rem = limit - len(matches)
		}
		found, hitCap := m.searchLine(lineIdx, line, rem)
		matches = append(matches, found...)
		if hitCap {
			capped = true
		}
		if nextStart < 0 {
			break
		}
		start = nextStart
		lineIdx++
	}
	return matches, capped
}

// SearchLine finds matches within a single line without materializing the full
// document. remLimit <= 0 leaves matches per line uncapped.
func (m *Matcher) SearchLine(lineIdx int, line string, remLimit int) ([]Match, bool) {
	return m.searchLine(lineIdx, line, remLimit)
}

// nextStrictLineBounds splits exclusively on \r\n, \n, or \r (never FF/VT/U+2028).
func nextStrictLineBounds(s string, start int) (end int, nextStart int) {
	for i := start; i < len(s); i++ {
		if s[i] == '\n' {
			return i, i + 1
		}
		if s[i] == '\r' {
			if i+1 < len(s) && s[i+1] == '\n' {
				return i, i + 2
			}
			return i, i + 1
		}
	}
	return len(s), -1
}

func (m *Matcher) searchLine(lineIdx int, line string, remLimit int) ([]Match, bool) {
	if line == "" {
		return nil, false
	}
	var out []Match
	lineHash := sha256.Sum256([]byte(line))

	switch m.mode {
	case ModeLiteral:
		hay := line
		needle := m.needle
		if !m.opts.CaseSensitive {
			hay = strings.ToLower(line)
			needle = m.needleFold
		}
		if len(hay) == len(line) || m.opts.CaseSensitive {
			off := 0
			for {
				idx := strings.Index(hay[off:], needle)
				if idx < 0 {
					break
				}
				sOff := off + idx
				eOff := sOff + len(needle)
				if sOff < eOff && eOff <= len(line) {
					pm := preview(lineIdx, line, sOff, eOff)
					pm.lineHash = lineHash
					out = append(out, pm)
					if remLimit > 0 && len(out) >= remLimit {
						return out, false
					}
				}
				off = sOff + max(1, len(needle))
			}
		} else {
			// Fallback if unicode lowercasing shifted byte lengths cleanly via linear regex.
			re := regexp.MustCompile("(?i)" + regexp.QuoteMeta(m.opts.Query))
			for _, sm := range re.FindAllStringIndex(line, remLimit) {
				if sm[0] >= sm[1] {
					continue
				}
				pm := preview(lineIdx, line, sm[0], sm[1])
				pm.lineHash = lineHash
				out = append(out, pm)
			}
		}
		return out, false

	case ModeLinearRegex:
		for _, sm := range m.linearRe.FindAllStringSubmatchIndex(line, remLimit) {
			if len(sm) < 2 || sm[0] < 0 || sm[1] <= sm[0] {
				continue
			}
			pm := preview(lineIdx, line, sm[0], sm[1])
			pm.lineHash = lineHash
			pm.Groups = slicesCloneInts(sm)
			pm.GroupTexts = extractGroupTexts(line, sm)
			out = append(out, pm)
		}
		return out, false

	case ModeBacktrackingPrefiltered:
		// AST-relaxed linear prefilter skips lines that cannot possibly match!
		if m.prefilter != nil && !m.prefilter.MatchString(line) {
			return nil, false
		}
		all, capped := m.advanced.findAll(line, remLimit, m.maxSteps)
		for _, sm := range all {
			if len(sm) < 2 || sm[0] >= sm[1] {
				continue
			}
			pm := preview(lineIdx, line, sm[0], sm[1])
			pm.lineHash = lineHash
			pm.Groups = sm
			pm.GroupTexts = extractGroupTexts(line, sm)
			out = append(out, pm)
		}
		return out, capped
	}
	return nil, false
}

func (m *Matcher) searchMultiline(raw string, limit int) ([]Match, bool) {
	// Normalize line starts table for mapping offsets -> (line, col).
	var lineStarts []int
	lineStarts = append(lineStarts, 0)
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\n' {
			lineStarts = append(lineStarts, i+1)
		} else if raw[i] == '\r' {
			if i+1 < len(raw) && raw[i+1] == '\n' {
				i++
			}
			lineStarts = append(lineStarts, i+1)
		}
	}
	n := -1
	if limit > 0 {
		n = limit
	}
	var rawSubs [][]int
	var capped bool
	if m.mode == ModeLinearRegex && m.linearRe != nil {
		rawSubs = m.linearRe.FindAllStringSubmatchIndex(raw, n)
	} else if m.advanced != nil {
		rawSubs, capped = m.advanced.findAll(raw, n, m.maxSteps)
	}
	var out []Match
	for _, sm := range rawSubs {
		if len(sm) < 2 || sm[0] < 0 || sm[1] <= sm[0] {
			continue
		}
		startOff := sm[0]
		endOff := sm[1]
		lineIdx := findLineIndex(lineStarts, startOff)
		lineStart := lineStarts[lineIdx]
		lineEnd, _ := nextStrictLineBounds(raw, lineStart)
		lineText := raw[lineStart:lineEnd]
		// For multi-line match preview, anchor highlight on first line portion up to lineEnd.
		colStart := startOff - lineStart
		colEnd := min(lineEnd, endOff) - lineStart
		if colEnd <= colStart {
			colEnd = len(lineText)
		}
		pm := preview(lineIdx, lineText, colStart, max(colStart+1, colEnd))
		pm.End = colStart + (endOff - startOff)
		pm.lineHash = sha256.Sum256([]byte(lineText))
		pm.Multiline = endOff > lineEnd
		pm.Groups = sm
		pm.GroupTexts = extractGroupTexts(raw, sm)
		out = append(out, pm)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, capped
}

func findLineIndex(starts []int, off int) int {
	lo, hi := 0, len(starts)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if starts[mid] <= off {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

func slicesCloneInts(s []int) []int {
	if len(s) == 0 {
		return nil
	}
	cp := make([]int, len(s))
	copy(cp, s)
	return cp
}

func extractGroupTexts(source string, submatch []int) []string {
	if len(submatch) < 2 {
		return nil
	}
	out := make([]string, len(submatch)/2)
	for idx := range out {
		s, e := submatch[idx*2], submatch[idx*2+1]
		if s >= 0 && e >= s && e <= len(source) {
			out[idx] = source[s:e]
		}
	}
	return out
}

// ExpandReplacement expands template for match text / capture groups in regex
// mode ($0, $&, $1..$9, ${1}, \1..\9, \n, \t, \\, $$), and returns template
// literally when regexpMode is false.
func ExpandReplacement(template string, source string, submatch []int, regexpMode bool) string {
	return expandReplacementLookup(template, regexpMode, func(idx int) string {
		if idx < 0 || idx*2+1 >= len(submatch) {
			return ""
		}
		s, e := submatch[idx*2], submatch[idx*2+1]
		if s < 0 || e < s || e > len(source) {
			return ""
		}
		return source[s:e]
	})
}

// ExpandReplacementWithGroups expands template using pre-extracted capture group
// strings (where index 0 is the full matched text), or returns template literally
// when regexpMode is false.
func ExpandReplacementWithGroups(template string, groups []string, regexpMode bool) string {
	return expandReplacementLookup(template, regexpMode, func(idx int) string {
		if idx < 0 || idx >= len(groups) {
			return ""
		}
		return groups[idx]
	})
}

func expandReplacementLookup(template string, regexpMode bool, groupText func(int) string) string {
	if !regexpMode {
		return template
	}
	var out strings.Builder
	out.Grow(len(template))
	for i := 0; i < len(template); {
		c := template[i]
		if c == '$' && i+1 < len(template) {
			n := template[i+1]
			switch {
			case n == '$':
				out.WriteByte('$')
				i += 2
				continue
			case n == '&':
				out.WriteString(groupText(0))
				i += 2
				continue
			case n >= '0' && n <= '9':
				out.WriteString(groupText(int(n - '0')))
				i += 2
				continue
			case n == '{':
				if end := strings.IndexByte(template[i+2:], '}'); end > 0 {
					inner := template[i+2 : i+2+end]
					if idx, err := strconv.Atoi(inner); err == nil && idx >= 0 {
						out.WriteString(groupText(idx))
						i = i + 2 + end + 1
						continue
					}
				}
			}
		}
		if c == '\\' && i+1 < len(template) {
			n := template[i+1]
			switch n {
			case 'n':
				out.WriteByte('\n')
				i += 2
				continue
			case 't':
				out.WriteByte('\t')
				i += 2
				continue
			case 'r':
				out.WriteByte('\r')
				i += 2
				continue
			case '\\':
				out.WriteByte('\\')
				i += 2
				continue
			default:
				if n >= '1' && n <= '9' {
					out.WriteString(groupText(int(n - '0')))
					i += 2
					continue
				}
			}
		}
		out.WriteByte(c)
		i++
	}
	return out.String()
}

// --- Lightweight step-bounded backtracking regex engine supporting lookarounds, atomic groups & backrefs ---

type advPattern struct {
	root       advNode
	groupCount int
	fold       bool
	wholeWord  bool
}

type advNodeKind uint8

const (
	nodeSeq advNodeKind = iota
	nodeAlt
	nodeLit
	nodeDot
	nodeClass
	nodeGroup
	nodeGroupEnd
	nodeAtomic
	nodeRepeat
	nodeLookahead
	nodeNegLookahead
	nodeLookbehind
	nodeNegLookbehind
	nodeBackref
	nodeAnchorStart
	nodeAnchorEnd
	nodeWordBoundary
)

type advNode struct {
	kind          advNodeKind
	children      []advNode
	lit           rune
	negClass      bool
	classStr      string
	groupIdx      int
	minRep        int
	maxRep        int // -1 for unlimited
	lazy          bool
	guardPosPlus1 int
}

type advParser struct {
	p          string
	pos        int
	groupCount int
	fold       bool
}

func compileAdvPattern(pattern string, caseSensitive, wholeWord bool) (*advPattern, error) {
	pr := &advParser{p: pattern, fold: !caseSensitive}
	root, err := pr.parseAlt()
	if err != nil {
		return nil, err
	}
	if pr.pos != len(pr.p) {
		return nil, errors.New("unexpected trailing characters in regex")
	}
	if wholeWord {
		root = advNode{
			kind:     nodeSeq,
			children: []advNode{{kind: nodeWordBoundary}, root, {kind: nodeWordBoundary}},
		}
	}
	return &advPattern{root: root, groupCount: pr.groupCount, fold: !caseSensitive, wholeWord: wholeWord}, nil
}

func (pr *advParser) parseAlt() (advNode, error) {
	first, err := pr.parseSeq()
	if err != nil {
		return advNode{}, err
	}
	alts := []advNode{first}
	for pr.pos < len(pr.p) && pr.p[pr.pos] == '|' {
		pr.pos++
		next, err := pr.parseSeq()
		if err != nil {
			return advNode{}, err
		}
		alts = append(alts, next)
	}
	if len(alts) == 1 {
		return alts[0], nil
	}
	return advNode{kind: nodeAlt, children: alts}, nil
}

func (pr *advParser) parseSeq() (advNode, error) {
	var seq []advNode
	for pr.pos < len(pr.p) {
		c := pr.p[pr.pos]
		if c == '|' || c == ')' {
			break
		}
		atom, err := pr.parseQuantified()
		if err != nil {
			return advNode{}, err
		}
		seq = append(seq, atom)
	}
	return advNode{kind: nodeSeq, children: seq}, nil
}

func (pr *advParser) parseQuantified() (advNode, error) {
	atom, err := pr.parseAtom()
	if err != nil {
		return advNode{}, err
	}
	for pr.pos < len(pr.p) {
		c := pr.p[pr.pos]
		minR, maxR := -1, -1
		switch c {
		case '*':
			minR, maxR = 0, -1
			pr.pos++
		case '+':
			minR, maxR = 1, -1
			pr.pos++
		case '?':
			minR, maxR = 0, 1
			pr.pos++
		case '{':
			lo, hi, end, ok := parseBraceQuant(pr.p, pr.pos)
			if !ok {
				return atom, nil
			}
			minR, maxR = lo, hi
			pr.pos = end
		default:
			return atom, nil
		}
		lazy := false
		if pr.pos < len(pr.p) && pr.p[pr.pos] == '?' {
			lazy = true
			pr.pos++
		}
		atom = advNode{kind: nodeRepeat, children: []advNode{atom}, minRep: minR, maxRep: maxR, lazy: lazy}
	}
	return atom, nil
}

func parseBraceQuant(s string, pos int) (int, int, int, bool) {
	end := strings.IndexByte(s[pos:], '}')
	if end <= 1 {
		return 0, 0, pos, false
	}
	body := s[pos+1 : pos+end]
	parts := strings.Split(body, ",")
	if len(parts) > 2 {
		return 0, 0, pos, false
	}
	lo, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || lo < 0 {
		return 0, 0, pos, false
	}
	if len(parts) == 1 {
		return lo, lo, pos + end + 1, true
	}
	right := strings.TrimSpace(parts[1])
	if right == "" {
		return lo, -1, pos + end + 1, true
	}
	hi, err := strconv.Atoi(right)
	if err != nil || hi < lo {
		return 0, 0, pos, false
	}
	return lo, hi, pos + end + 1, true
}

func (pr *advParser) parseAtom() (advNode, error) {
	c := pr.p[pr.pos]
	switch c {
	case '(':
		pr.pos++
		if strings.HasPrefix(pr.p[pr.pos:], "?:") {
			pr.pos += 2
			inner, err := pr.parseAlt()
			if err != nil || pr.pos >= len(pr.p) || pr.p[pr.pos] != ')' {
				return advNode{}, errors.New("unclosed group")
			}
			pr.pos++
			return inner, nil
		}
		if strings.HasPrefix(pr.p[pr.pos:], "?>") {
			pr.pos += 2
			inner, err := pr.parseAlt()
			if err != nil || pr.pos >= len(pr.p) || pr.p[pr.pos] != ')' {
				return advNode{}, errors.New("unclosed atomic group")
			}
			pr.pos++
			return advNode{kind: nodeAtomic, children: []advNode{inner}}, nil
		}
		var lookKind advNodeKind
		switch {
		case strings.HasPrefix(pr.p[pr.pos:], "?="):
			pr.pos += 2
			lookKind = nodeLookahead
		case strings.HasPrefix(pr.p[pr.pos:], "?!"):
			pr.pos += 2
			lookKind = nodeNegLookahead
		case strings.HasPrefix(pr.p[pr.pos:], "?<="):
			pr.pos += 3
			lookKind = nodeLookbehind
		case strings.HasPrefix(pr.p[pr.pos:], "?<!"):
			pr.pos += 3
			lookKind = nodeNegLookbehind
		}
		if lookKind != 0 {
			inner, err := pr.parseAlt()
			if err != nil || pr.pos >= len(pr.p) || pr.p[pr.pos] != ')' {
				return advNode{}, errors.New("unclosed lookaround")
			}
			pr.pos++
			return advNode{kind: lookKind, children: []advNode{inner}}, nil
		}
		pr.groupCount++
		gIdx := pr.groupCount
		inner, err := pr.parseAlt()
		if err != nil || pr.pos >= len(pr.p) || pr.p[pr.pos] != ')' {
			return advNode{}, errors.New("unclosed capture group")
		}
		pr.pos++
		return advNode{kind: nodeGroup, groupIdx: gIdx, children: []advNode{inner}}, nil

	case '[':
		start := pr.pos
		pr.pos++
		neg := false
		if pr.pos < len(pr.p) && pr.p[pr.pos] == '^' {
			neg = true
			pr.pos++
		}
		if pr.pos < len(pr.p) && pr.p[pr.pos] == ']' {
			pr.pos++
		}
		esc := false
		closed := false
		bodyStart := pr.pos
		for pr.pos < len(pr.p) {
			ch := pr.p[pr.pos]
			pr.pos++
			if esc {
				esc = false
				continue
			}
			if ch == '\\' {
				esc = true
				continue
			}
			if ch == ']' {
				closed = true
				break
			}
		}
		if !closed {
			return advNode{}, errors.New("unclosed character class")
		}
		spec := pr.p[bodyStart : pr.pos-1]
		if pr.pos-1 < bodyStart {
			spec = ""
		}
		_ = start
		return advNode{kind: nodeClass, negClass: neg, classStr: spec}, nil

	case '.':
		pr.pos++
		return advNode{kind: nodeDot}, nil
	case '^':
		pr.pos++
		return advNode{kind: nodeAnchorStart}, nil
	case '$':
		pr.pos++
		return advNode{kind: nodeAnchorEnd}, nil
	case '\\':
		pr.pos++
		if pr.pos >= len(pr.p) {
			return advNode{}, errors.New("dangling backslash")
		}
		nc := pr.p[pr.pos]
		pr.pos++
		if nc >= '1' && nc <= '9' {
			return advNode{kind: nodeBackref, groupIdx: int(nc - '0')}, nil
		}
		switch nc {
		case 'd':
			return advNode{kind: nodeClass, classStr: "0-9"}, nil
		case 'w':
			return advNode{kind: nodeClass, classStr: "a-zA-Z0-9_"}, nil
		case 's':
			return advNode{kind: nodeClass, classStr: " \t\r\n"}, nil
		case 'n':
			return advNode{kind: nodeLit, lit: '\n'}, nil
		case 't':
			return advNode{kind: nodeLit, lit: '\t'}, nil
		case 'r':
			return advNode{kind: nodeLit, lit: '\r'}, nil
		case 'b':
			return advNode{kind: nodeWordBoundary}, nil
		default:
			return advNode{kind: nodeLit, lit: rune(nc)}, nil
		}
	default:
		r, w := utf8.DecodeRuneInString(pr.p[pr.pos:])
		pr.pos += w
		return advNode{kind: nodeLit, lit: r}, nil
	}
}

func (ap *advPattern) findAll(input string, limit, maxSteps int) (matches [][]int, capped bool) {
	capsLen := (ap.groupCount + 1) * 2
	for pos := 0; pos <= len(input); {
		if limit > 0 && len(matches) >= limit {
			break
		}
		st := advExec{
			pat:      ap,
			input:    input,
			steps:    0,
			maxSteps: maxSteps,
		}
		caps := make([]int, capsLen)
		for i := range caps {
			caps[i] = -1
		}
		end, ok, hitCap := st.match(ap.root, pos, caps)
		if hitCap {
			capped = true
			break
		}
		if ok && end > pos {
			caps[0], caps[1] = pos, end
			matches = append(matches, caps)
			pos = end
			continue
		}
		if pos == len(input) {
			break
		}
		_, w := utf8.DecodeRuneInString(input[pos:])
		pos += max(1, w)
	}
	return matches, capped
}

type advExec struct {
	pat      *advPattern
	input    string
	steps    int
	maxSteps int
}

func (e *advExec) step() bool {
	e.steps++
	return e.maxSteps > 0 && e.steps > e.maxSteps
}

func (e *advExec) match(node advNode, pos int, caps []int) (int, bool, bool) {
	return e.matchSeqTail([]advNode{node}, pos, caps)
}

func (e *advExec) matchSeqTail(nodes []advNode, pos int, caps []int) (int, bool, bool) {
	if e.step() {
		return 0, false, true
	}
	if len(nodes) == 0 {
		return pos, true, false
	}
	head := nodes[0]
	tail := nodes[1:]

	switch head.kind {
	case nodeSeq:
		return e.matchSeqTail(append(append([]advNode(nil), head.children...), tail...), pos, caps)

	case nodeAlt:
		for _, ch := range head.children {
			snapshot := slicesCloneInts(caps)
			if end, ok, hitCap := e.matchSeqTail(append([]advNode{ch}, tail...), pos, snapshot); hitCap {
				return 0, false, true
			} else if ok {
				copy(caps, snapshot)
				return end, true, false
			}
		}
		return 0, false, false

	case nodeGroup:
		origStart := caps[head.groupIdx*2]
		caps[head.groupIdx*2] = pos
		seq := make([]advNode, 0, len(head.children)+1+len(tail))
		seq = append(seq, head.children...)
		seq = append(seq, advNode{kind: nodeGroupEnd, groupIdx: head.groupIdx})
		seq = append(seq, tail...)
		if end, ok, hitCap := e.matchSeqTail(seq, pos, caps); hitCap {
			return 0, false, true
		} else if ok {
			return end, true, false
		}
		caps[head.groupIdx*2] = origStart
		return 0, false, false

	case nodeGroupEnd:
		origEnd := caps[head.groupIdx*2+1]
		caps[head.groupIdx*2+1] = pos
		if end, ok, hitCap := e.matchSeqTail(tail, pos, caps); hitCap {
			return 0, false, true
		} else if ok {
			return end, true, false
		}
		caps[head.groupIdx*2+1] = origEnd
		return 0, false, false

	case nodeAtomic:
		snapshot := slicesCloneInts(caps)
		midEnd, ok, hitCap := e.matchSeqTail(head.children, pos, snapshot)
		if hitCap {
			return 0, false, true
		}
		if !ok {
			return 0, false, false
		}
		end, okTail, hitTailCap := e.matchSeqTail(tail, midEnd, snapshot)
		if hitTailCap {
			return 0, false, true
		}
		if okTail {
			copy(caps, snapshot)
			return end, true, false
		}
		return 0, false, false

	case nodeRepeat:
		return e.matchRepeat(head, tail, pos, 0, caps)

	case nodeLookahead, nodeNegLookahead:
		snap := slicesCloneInts(caps)
		_, matched, hitCap := e.matchSeqTail(head.children, pos, snap)
		if hitCap {
			return 0, false, true
		}
		want := head.kind == nodeLookahead
		if matched != want {
			return 0, false, false
		}
		return e.matchSeqTail(tail, pos, caps)

	case nodeLookbehind, nodeNegLookbehind:
		matched := false
		for back := pos; back >= 0; {
			snap := slicesCloneInts(caps)
			end, ok, hitCap := e.matchSeqTail(head.children, back, snap)
			if hitCap {
				return 0, false, true
			}
			if ok && end == pos {
				matched = true
				break
			}
			if back == 0 {
				break
			}
			_, w := utf8.DecodeLastRuneInString(e.input[:back])
			back -= max(1, w)
		}
		want := head.kind == nodeLookbehind
		if matched != want {
			return 0, false, false
		}
		return e.matchSeqTail(tail, pos, caps)

	case nodeBackref:
		idx := head.groupIdx * 2
		if idx+1 >= len(caps) || caps[idx] < 0 || caps[idx+1] < caps[idx] {
			return 0, false, false
		}
		val := e.input[caps[idx]:caps[idx+1]]
		if pos+len(val) > len(e.input) {
			return 0, false, false
		}
		seg := e.input[pos : pos+len(val)]
		if e.pat.fold {
			if !strings.EqualFold(seg, val) {
				return 0, false, false
			}
		} else if seg != val {
			return 0, false, false
		}
		return e.matchSeqTail(tail, pos+len(val), caps)

	case nodeLit:
		if pos >= len(e.input) {
			return 0, false, false
		}
		r, w := utf8.DecodeRuneInString(e.input[pos:])
		if !runeEq(r, head.lit, e.pat.fold) {
			return 0, false, false
		}
		return e.matchSeqTail(tail, pos+w, caps)

	case nodeDot:
		if pos >= len(e.input) {
			return 0, false, false
		}
		r, w := utf8.DecodeRuneInString(e.input[pos:])
		if r == '\n' || r == '\r' {
			return 0, false, false
		}
		return e.matchSeqTail(tail, pos+w, caps)

	case nodeClass:
		if pos >= len(e.input) {
			return 0, false, false
		}
		r, w := utf8.DecodeRuneInString(e.input[pos:])
		if !matchAdvClass(r, head.classStr, head.negClass, e.pat.fold) {
			return 0, false, false
		}
		return e.matchSeqTail(tail, pos+w, caps)

	case nodeAnchorStart:
		if pos != 0 && !(pos > 0 && (e.input[pos-1] == '\n' || e.input[pos-1] == '\r')) {
			return 0, false, false
		}
		return e.matchSeqTail(tail, pos, caps)

	case nodeAnchorEnd:
		if pos != len(e.input) && e.input[pos] != '\n' && e.input[pos] != '\r' {
			return 0, false, false
		}
		return e.matchSeqTail(tail, pos, caps)

	case nodeWordBoundary:
		if !isWordBoundary(e.input, pos) {
			return 0, false, false
		}
		return e.matchSeqTail(tail, pos, caps)
	}
	return 0, false, false
}

func (e *advExec) matchRepeat(rep advNode, tail []advNode, pos, _ int, caps []int) (int, bool, bool) {
	if e.step() {
		return 0, false, true
	}
	trySkip := func() (int, bool, bool) {
		if rep.minRep > 0 {
			return 0, false, false
		}
		snap := slicesCloneInts(caps)
		end, ok, hitCap := e.matchSeqTail(tail, pos, snap)
		if ok {
			copy(caps, snap)
		}
		return end, ok, hitCap
	}
	tryMore := func() (int, bool, bool) {
		if rep.maxRep == 0 {
			return 0, false, false
		}
		if rep.minRep == 0 && rep.guardPosPlus1 == pos+1 {
			return 0, false, false
		}
		snap := slicesCloneInts(caps)
		remMax := -1
		if rep.maxRep > 0 {
			remMax = rep.maxRep - 1
		}
		nextNode := advNode{
			kind:          nodeRepeat,
			children:      rep.children,
			minRep:        max(0, rep.minRep-1),
			maxRep:        remMax,
			lazy:          rep.lazy,
			guardPosPlus1: pos + 1,
		}
		seq := make([]advNode, 0, len(rep.children)+1+len(tail))
		seq = append(seq, rep.children...)
		seq = append(seq, nextNode)
		seq = append(seq, tail...)
		end, ok, hitCap := e.matchSeqTail(seq, pos, snap)
		if ok {
			copy(caps, snap)
		}
		return end, ok, hitCap
	}
	if rep.lazy {
		if end, ok, hitCap := trySkip(); hitCap || ok {
			return end, ok, hitCap
		}
		return tryMore()
	}
	if end, ok, hitCap := tryMore(); hitCap || ok {
		return end, ok, hitCap
	}
	return trySkip()
}

func runeEq(a, b rune, fold bool) bool {
	if a == b {
		return true
	}
	if !fold {
		return false
	}
	return unicode.ToLower(a) == unicode.ToLower(b)
}

func matchAdvClass(r rune, spec string, neg, fold bool) bool {
	in := false
	for i := 0; i < len(spec); {
		if spec[i] == '\\' && i+1 < len(spec) {
			switch spec[i+1] {
			case 'd':
				in = in || (r >= '0' && r <= '9')
			case 'w':
				in = in || isWordRune(r)
			case 's':
				in = in || (r == ' ' || r == '\t' || r == '\r' || r == '\n')
			case 'n':
				in = in || r == '\n'
			case 't':
				in = in || r == '\t'
			default:
				in = in || runeEq(r, rune(spec[i+1]), fold)
			}
			i += 2
			continue
		}
		lo, w1 := utf8.DecodeRuneInString(spec[i:])
		if i+w1+1 < len(spec) && spec[i+w1] == '-' {
			hi, w2 := utf8.DecodeRuneInString(spec[i+w1+1:])
			rr := r
			if fold {
				rr, lo, hi = unicode.ToLower(r), unicode.ToLower(lo), unicode.ToLower(hi)
			}
			if rr >= lo && rr <= hi {
				in = true
			}
			i += w1 + 1 + w2
			continue
		}
		if runeEq(r, lo, fold) {
			in = true
		}
		i += w1
	}
	if neg {
		return !in && r != '\n' && r != '\r'
	}
	return in
}

func isWordRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'
}

func isWordBoundary(s string, pos int) bool {
	before := false
	if pos > 0 {
		r, _ := utf8.DecodeLastRuneInString(s[:pos])
		before = isWordRune(r)
	}
	after := false
	if pos < len(s) {
		r, _ := utf8.DecodeRuneInString(s[pos:])
		after = isWordRune(r)
	}
	return before != after
}

var _ = bytes.Index
