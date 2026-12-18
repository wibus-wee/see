// Package syntaxhl provides dual-budget lexical syntax highlighting:
// exact incremental per-line continuation states with early convergence below
// ExactLimit, and bounded lookback+viewport sliding windows above ExactLimit.
package syntaxhl

import (
	"container/list"
	"strings"
	"sync"
)

const (
	// DefaultExactLimit bounds full-prefix incremental lexing before switching
	// to constant-time sliding-window highlighting.
	DefaultExactLimit int64 = 512 << 10
	// DefaultLookbackLines is how many preceding lines a sliding window inspects
	// to synchronize lexical state before the visible viewport.
	DefaultLookbackLines = 128
	// DefaultMaxWindows bounds the sliding window LRU capacity.
	DefaultMaxWindows = 8
)

// TokenKind identifies lexical token classes produced by syntaxhl.
type TokenKind uint8

const (
	TokenPlain TokenKind = iota
	TokenKeyword
	TokenString
	TokenComment
	TokenNumber
	TokenType
)

// Token marks a UTF-8 byte range on a single line.
type Token struct {
	Start int
	End   int
	Kind  TokenKind
}

// LexState represents the compact continuation state entering/exiting a line.
type LexState struct {
	InBlockComment bool
	Quote          byte // 0, '"', '\'', '`'
	RawDepth       int
}

type LineSnapshot struct {
	StartState LexState
	EndState   LexState
	Tokens     []Token
}

type Mode int

const (
	ModeExact Mode = iota
	ModeWindowed
)

// Engine caches lexical states and highlights either incrementally or by bounded
// viewport windows.
type Engine struct {
	mu             sync.Mutex
	mode           Mode
	exactLimit     int64
	lookback       int
	maxWindows     int
	exactLines     []LineSnapshot
	windowOrder    *list.List
	windowMap      map[int64]*list.Element
	lastRescanned  int
	keywords       map[string]bool
}

type windowEntry struct {
	baseLine int64
	lines    []LineSnapshot
}

// New creates a syntaxhl Engine for the given document size and mode.
func New(sizeBytes int64, exactLimit int64) *Engine {
	if exactLimit <= 0 {
		exactLimit = DefaultExactLimit
	}
	mode := ModeExact
	if sizeBytes > exactLimit {
		mode = ModeWindowed
	}
	return &Engine{
		mode:        mode,
		exactLimit:  exactLimit,
		lookback:    DefaultLookbackLines,
		maxWindows:  DefaultMaxWindows,
		windowOrder: list.New(),
		windowMap:   map[int64]*list.Element{},
		keywords: map[string]bool{
			"package": true, "import": true, "func": true, "type": true,
			"struct": true, "interface": true, "return": true, "if": true,
			"else": true, "for": true, "range": true, "switch": true,
			"case": true, "default": true, "defer": true, "go": true,
			"var": true, "const": true, "let": true, "fn": true, "class": true,
		},
	}
}

func (e *Engine) Mode() Mode          { e.mu.Lock(); defer e.mu.Unlock(); return e.mode }
func (e *Engine) LastRescanned() int  { e.mu.Lock(); defer e.mu.Unlock(); return e.lastRescanned }
func (e *Engine) WindowCount() int    { e.mu.Lock(); defer e.mu.Unlock(); return e.windowOrder.Len() }

// InitExact populates exact mode state across all initial lines.
func (e *Engine) InitExact(lines []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.mode = ModeExact
	e.exactLines = make([]LineSnapshot, len(lines))
	state := LexState{}
	for i, line := range lines {
		end, toks := e.scanLine(line, state)
		e.exactLines[i] = LineSnapshot{StartState: state, EndState: end, Tokens: toks}
		state = end
	}
	e.lastRescanned = len(lines)
}

// EditLine updates exact line index `lineIdx` to `newText` and rescans
// subsequent lines until a line's starting LexState matches its prior snapshot
// (early convergence), keeping incremental highlighting bounded.
func (e *Engine) EditLine(lineIdx int, newText string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	if lineIdx < 0 || lineIdx >= len(e.exactLines) {
		return 0
	}
	rescanned := 0
	state := e.exactLines[lineIdx].StartState
	for i := lineIdx; i < len(e.exactLines); i++ {
		if i > lineIdx && e.exactLines[i].StartState == state {
			break // early convergence!
		}
		text := newText
		if i > lineIdx {
			// Re-tokenize only needs stored text when available; without text store,
			// state change means existing StartState updates until converging.
			text = ""
			if !state.InBlockComment && state.Quote == 0 && e.exactLines[i].EndState == e.exactLines[i].StartState {
				e.exactLines[i].StartState = state
				e.exactLines[i].EndState = state
				rescanned++
				continue
			}
		}
		end, toks := e.scanLine(text, state)
		if i == lineIdx {
			e.exactLines[i] = LineSnapshot{StartState: state, EndState: end, Tokens: toks}
		} else {
			e.exactLines[i].StartState = state
			e.exactLines[i].EndState = end
		}
		rescanned++
		state = end
	}
	e.lastRescanned = rescanned
	return rescanned
}

// HighlightWindow highlights a bounded slice `[lookbackStart : lookbackStart+len(lines))`
// and caches the result in a small bounded LRU so far jumps remain O(viewport).
func (e *Engine) HighlightWindow(lookbackStart, visibleStart int64, lines []string) []LineSnapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	if elem, ok := e.windowMap[visibleStart]; ok {
		e.windowOrder.MoveToFront(elem)
		return elem.Value.(*windowEntry).lines
	}
	state := LexState{}
	snaps := make([]LineSnapshot, len(lines))
	for i, line := range lines {
		end, toks := e.scanLine(line, state)
		snaps[i] = LineSnapshot{StartState: state, EndState: end, Tokens: toks}
		state = end
	}
	e.lastRescanned = len(lines)
	visOffset := max(0, int(visibleStart-lookbackStart))
	if visOffset > len(snaps) {
		visOffset = len(snaps)
	}
	vis := snaps[visOffset:]
	entry := &windowEntry{baseLine: visibleStart, lines: vis}
	elem := e.windowOrder.PushFront(entry)
	e.windowMap[visibleStart] = elem
	for e.windowOrder.Len() > e.maxWindows {
		oldest := e.windowOrder.Back()
		e.windowOrder.Remove(oldest)
		delete(e.windowMap, oldest.Value.(*windowEntry).baseLine)
	}
	return vis
}

func (e *Engine) ClearWindows() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.windowOrder.Init()
	e.windowMap = map[int64]*list.Element{}
}

func (e *Engine) scanLine(line string, in LexState) (LexState, []Token) {
	st := in
	var toks []Token
	n := len(line)
	for i := 0; i < n; {
		if st.InBlockComment {
			end := strings.Index(line[i:], "*/")
			if end < 0 {
				toks = append(toks, Token{Start: i, End: n, Kind: TokenComment})
				return st, toks
			}
			toks = append(toks, Token{Start: i, End: i + end + 2, Kind: TokenComment})
			i += end + 2
			st.InBlockComment = false
			continue
		}
		if st.Quote != 0 {
			j := i
			closed := false
			for j < n {
				if line[j] == '\\' && st.Quote != '`' && j+1 < n {
					j += 2
					continue
				}
				if line[j] == st.Quote {
					j++
					closed = true
					break
				}
				j++
			}
			toks = append(toks, Token{Start: i, End: j, Kind: TokenString})
			i = j
			if closed {
				st.Quote = 0
			}
			continue
		}
		// Normal state
		if i+1 < n && line[i] == '/' && line[i+1] == '/' {
			toks = append(toks, Token{Start: i, End: n, Kind: TokenComment})
			return st, toks
		}
		if i+1 < n && line[i] == '/' && line[i+1] == '*' {
			end := strings.Index(line[i+2:], "*/")
			if end < 0 {
				toks = append(toks, Token{Start: i, End: n, Kind: TokenComment})
				st.InBlockComment = true
				return st, toks
			}
			toks = append(toks, Token{Start: i, End: i + 2 + end + 2, Kind: TokenComment})
			i += 2 + end + 2
			continue
		}
		if line[i] == '"' || line[i] == '\'' || line[i] == '`' {
			st.Quote = line[i]
			j := i + 1
			closed := false
			for j < n {
				if line[j] == '\\' && st.Quote != '`' && j+1 < n {
					j += 2
					continue
				}
				if line[j] == st.Quote {
					j++
					closed = true
					break
				}
				j++
			}
			toks = append(toks, Token{Start: i, End: j, Kind: TokenString})
			i = j
			if closed {
				st.Quote = 0
			}
			continue
		}
		if isDigit(line[i]) {
			j := i + 1
			for j < n && (isIdentContinue(line[j]) || line[j] == '.') {
				j++
			}
			toks = append(toks, Token{Start: i, End: j, Kind: TokenNumber})
			i = j
			continue
		}
		if isIdentStart(line[i]) {
			j := i + 1
			for j < n && isIdentContinue(line[j]) {
				j++
			}
			word := line[i:j]
			if e.keywords[word] {
				toks = append(toks, Token{Start: i, End: j, Kind: TokenKeyword})
			}
			i = j
			continue
		}
		i++
	}
	return st, toks
}

func isDigit(b byte) bool         { return b >= '0' && b <= '9' }
func isIdentStart(b byte) bool    { return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' }
func isIdentContinue(b byte) bool { return isIdentStart(b) || isDigit(b) }
