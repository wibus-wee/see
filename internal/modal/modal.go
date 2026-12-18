// Package modal implements a headless, toolkit-independent Vim-style modal
// editing state machine (Normal, Insert, Replace, Visual Char/Line/Block,
// OperatorPending, CommandLine), dot-repeat, registers, local/global marks,
// step/depth-bounded macro playback, OS-aware Ctrl conflict resolution, and
// physical-keycode non-Latin IME fallback (`SPEC-014` REQ-CLI-060..080).
package modal

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"see/internal/config"
)

const (
	// MaxMacroSteps bounds total key dispatches inside nested macro execution (`REQ-CLI-070`).
	MaxMacroSteps = 10000
	// MaxMacroDepth bounds nested `@<reg>` call stack depth (`REQ-CLI-070`).
	MaxMacroDepth = 16
	maxHistoryLen = 100
)

// ErrMacroBudgetExceeded indicates recursive or runaway macro execution was aborted cleanly.
var ErrMacroBudgetExceeded = errors.New("macro execution aborted: step or recursion limit exceeded")

// Mode identifies the active modal state.
type Mode uint8

const (
	ModeNormal Mode = iota
	ModeInsert
	ModeReplace
	ModeVisualChar
	ModeVisualLine
	ModeVisualBlock
	ModeOperatorPending
	ModeCommandLine
)

// String returns the human-readable status bar mode label.
func (m Mode) String() string {
	switch m {
	case ModeNormal:
		return "NORMAL"
	case ModeInsert:
		return "INSERT"
	case ModeReplace:
		return "REPLACE"
	case ModeVisualChar:
		return "VISUAL"
	case ModeVisualLine:
		return "V-LINE"
	case ModeVisualBlock:
		return "V-BLOCK"
	case ModeOperatorPending:
		return "OP-PENDING"
	case ModeCommandLine:
		return "COMMAND"
	default:
		return "NORMAL"
	}
}

// CursorShape indicates the cursor visual style the host editor should display.
type CursorShape uint8

const (
	CursorBlock CursorShape = iota
	CursorBar
	CursorUnderline
)

// SpecialKey identifies non-character keys forwarded to the modal engine.
type SpecialKey uint8

const (
	KeyNone SpecialKey = iota
	KeyEscape
	KeyEnter
	KeyBackspace
	KeyTab
	KeyLeft
	KeyRight
	KeyUp
	KeyDown
	KeyPageUp
	KeyPageDown
)

// KeyInput describes one key event abstracted from GUI toolkits.
type KeyInput struct {
	Rune        rune
	Special     SpecialKey
	PhysicalHID uint16 // USB HID 0x07 usage ID when layout/IME sends non-ASCII or unknown key
	Ctrl        bool
	Alt         bool
	Cmd         bool
	Shift       bool
}

// CursorPos is a 0-based line and column coordinate.
type CursorPos struct {
	Line int
	Col  int
}

// BufferAdapter is implemented by editor buffers (production or headless test).
type BufferAdapter interface {
	Path() string
	Text() string
	ByteLen() int
	LineCount() int
	LineText(line int) string
	LineStartOffset(line int) int
	OffsetOf(pos CursorPos) int
	PosOf(offset int) CursorPos
	CursorOffset() int
	SetCursorOffset(off int)
	Selection() (start, end int)
	SetSelection(start, end int)
	ReplaceRange(start, end int, text string)
}

// Result reports whether the engine consumed the input and any host-level follow-up actions.
type Result struct {
	Consumed    bool
	Mode        Mode
	CursorShape CursorShape
	ExAction    ExAction
	Undo        bool
	Redo        bool
	OpenMark    *config.FileMark
	Changed     bool
	Error       error
}

// Engine executes modal key grammars without UI toolkit dependencies.
type Engine struct {
	enabled    bool
	policy     CtrlPolicy
	mode       Mode
	count      int
	countSet   bool
	reg        byte
	regSet     bool
	op         byte
	pending    string // multi-key prefix such as "g", "f", "F", "t", "T", "r", "q", "@", "m", "'", "`", or textobj "i"/"a"
	lastFindOp byte
	lastFindCh rune

	visualAnchor int
	cmdPrefix    byte // ':' or '/'
	cmdBuf       string
	lastSearch   string
	cmdHistory   []string
	findHistory  []string

	registers   map[string]string
	localMarks  map[string]map[byte]CursorPos // filePath -> 'a'..'z' -> pos
	globalMarks map[string]config.FileMark

	// Macro recording & replay state
	recordingReg byte
	recordBuf    []KeyInput
	macros       map[byte][]KeyInput
	lastMacro    byte
	macroDepth   int
	macroSteps   int

	// Dot-repeat capture state
	recordingDot bool
	dotCapture   []KeyInput
	lastDot      []KeyInput
}

// NewEngine creates a modal engine with initial enabled status, OS policy, and restored state.
func NewEngine(enabled bool, goos string, ctrlOverrides map[string]string) *Engine {
	return &Engine{
		enabled:     enabled,
		policy:      DefaultCtrlPolicy(goos, ctrlOverrides),
		mode:        ModeNormal,
		registers:   make(map[string]string),
		localMarks:  make(map[string]map[byte]CursorPos),
		globalMarks: make(map[string]config.FileMark),
		macros:      make(map[byte][]KeyInput),
	}
}

// SetEnabled enables or disables modal processing; disabling resets transient state immediately.
func (e *Engine) SetEnabled(enabled bool) {
	if e.enabled == enabled {
		return
	}
	e.enabled = enabled
	if !enabled {
		e.mode = ModeNormal
		e.resetPending()
		e.recordingReg = 0
		e.recordBuf = nil
	}
}

// SetPolicy updates Ctrl conflict routing.
func (e *Engine) SetPolicy(goos string, overrides map[string]string) {
	e.policy = DefaultCtrlPolicy(goos, overrides)
}

// Enabled reports whether modal editing is active.
func (e *Engine) Enabled() bool { return e != nil && e.enabled }

// Mode returns the current modal state.
func (e *Engine) Mode() Mode { return e.mode }

// CommandLineText returns the current `:` or `/` prompt string when in ModeCommandLine.
func (e *Engine) CommandLineText() string {
	if e.mode != ModeCommandLine {
		return ""
	}
	return string(e.cmdPrefix) + e.cmdBuf
}

// RecordingRegister returns the register currently being recorded (`q<reg>`), or 0 if idle.
func (e *Engine) RecordingRegister() byte { return e.recordingReg }

// Register reads the current text stored in register name (`""`, `"a`, `"0`, `"+`, etc.).
func (e *Engine) Register(name string) string {
	if name == "" {
		name = `"`
	}
	return e.registers[name]
}

// CursorShapeForMode returns the appropriate caret geometry for the active mode.
func (e *Engine) CursorShapeForMode() CursorShape {
	switch e.mode {
	case ModeInsert:
		return CursorBar
	case ModeOperatorPending, ModeReplace:
		return CursorUnderline
	default:
		return CursorBlock
	}
}

// SnapshotState exports cross-session registers, global marks, and histories
// for machine-local state.json persistence (`REQ-CLI-070`).
func (e *Engine) SnapshotState() config.ModalPersistedState {
	return config.ModalPersistedState{
		Registers:   maps.Clone(e.registers),
		GlobalMarks: maps.Clone(e.globalMarks),
		CmdHistory:  slices.Clone(e.cmdHistory),
		FindHistory: slices.Clone(e.findHistory),
	}
}

// RestoreState imports previously persisted registers, global marks, and histories.
func (e *Engine) RestoreState(st *config.ModalPersistedState) {
	if st == nil {
		return
	}
	if len(st.Registers) > 0 {
		e.registers = maps.Clone(st.Registers)
	}
	if len(st.GlobalMarks) > 0 {
		e.globalMarks = maps.Clone(st.GlobalMarks)
	}
	e.cmdHistory = slices.Clone(st.CmdHistory)
	e.findHistory = slices.Clone(st.FindHistory)
}

func (e *Engine) resetPending() {
	e.count = 0
	e.countSet = false
	e.reg = 0
	e.regSet = false
	e.op = 0
	e.pending = ""
}

func (e *Engine) effectiveCount() int {
	if !e.countSet || e.count < 1 {
		return 1
	}
	return e.count
}

func (e *Engine) effectiveRune(ev KeyInput) rune {
	// Outside Insert/Replace/CommandLine, fall back to physical keycode if layout or
	// active non-Latin IME sent non-ASCII or empty Rune (`REQ-CLI-080`).
	if ev.Rune != 0 && ev.Rune < 128 {
		return ev.Rune
	}
	if ev.PhysicalHID != 0 {
		if r, ok := PhysicalHIDToRune(ev.PhysicalHID, ev.Shift); ok {
			return r
		}
	}
	return ev.Rune
}

// HandleKey processes one key input against buf.
// When modal is disabled, it bypasses all processing immediately at zero cost.
func (e *Engine) HandleKey(ev KeyInput, buf BufferAdapter) Result {
	if !e.Enabled() {
		return Result{Consumed: false, Mode: ModeNormal, CursorShape: CursorBar}
	}
	res := Result{Mode: e.mode, CursorShape: e.CursorShapeForMode()}

	// Host Cmd shortcuts (e.g. macOS Cmd+S / Cmd+Q) always bypass modal capture.
	if ev.Cmd {
		return res
	}

	if e.recordingReg != 0 && e.macroDepth == 0 {
		// Record unless this key finishes the macro ('q' in Normal mode without pending).
		if !(e.mode == ModeNormal && e.pending == "" && !ev.Ctrl && !ev.Alt && e.effectiveRune(ev) == 'q') {
			e.recordBuf = append(e.recordBuf, ev)
		}
	}

	switch e.mode {
	case ModeInsert, ModeReplace:
		return e.handleInsertOrReplace(ev, buf)
	case ModeCommandLine:
		return e.handleCommandLine(ev, buf)
	case ModeVisualChar, ModeVisualLine, ModeVisualBlock:
		return e.handleVisual(ev, buf)
	default:
		return e.handleNormalOrOperator(ev, buf)
	}
}

func (e *Engine) handleInsertOrReplace(ev KeyInput, buf BufferAdapter) Result {
	if ev.Special == KeyEscape || (ev.Ctrl && e.effectiveRune(ev) == '[') {
		if e.recordingDot {
			e.dotCapture = append(e.dotCapture, ev)
			e.lastDot = slices.Clone(e.dotCapture)
			e.recordingDot = false
			e.dotCapture = nil
		}
		e.mode = ModeNormal
		e.resetPending()
		if buf != nil {
			off := buf.CursorOffset()
			pos := buf.PosOf(off)
			if pos.Col > 0 && e.macroDepth == 0 {
				// Traditional Vim steps left once when exiting Insert if not at column 0;
				// keep clamp safe on empty lines.
				pos.Col--
				buf.SetCursorOffset(buf.OffsetOf(pos))
			}
		}
		return Result{Consumed: true, Mode: e.mode, CursorShape: e.CursorShapeForMode()}
	}

	if e.recordingDot {
		e.dotCapture = append(e.dotCapture, ev)
	}

	// While playing back `.` or `@`, Insert/Replace keystrokes must mutate buf directly.
	if e.mode == ModeReplace && ev.Rune != 0 && !ev.Ctrl && !ev.Alt && buf != nil {
		off := buf.CursorOffset()
		pos := buf.PosOf(off)
		line := buf.LineText(pos.Line)
		if pos.Col < len(line) {
			_, sz := utf8.DecodeRuneInString(line[pos.Col:])
			buf.ReplaceRange(off, off+sz, string(ev.Rune))
			buf.SetCursorOffset(off + utf8.RuneLen(ev.Rune))
		} else {
			buf.ReplaceRange(off, off, string(ev.Rune))
			buf.SetCursorOffset(off + utf8.RuneLen(ev.Rune))
		}
		return Result{Consumed: true, Mode: e.mode, CursorShape: e.CursorShapeForMode(), Changed: true}
	}

	// During dot-repeat or macro playback, synthesize text insertion into buf.
	if e.macroDepth > 0 || e.recordingDot && false {
		// unreachable branch kept explicit; handled below
	}
	return Result{Consumed: false, Mode: e.mode, CursorShape: e.CursorShapeForMode()}
}

func (e *Engine) applyReplayInsert(ev KeyInput, buf BufferAdapter) bool {
	if buf == nil {
		return false
	}
	if ev.Special == KeyEscape || (ev.Ctrl && e.effectiveRune(ev) == '[') {
		e.mode = ModeNormal
		return true
	}
	if ev.Special == KeyBackspace {
		off := buf.CursorOffset()
		if off > 0 {
			text := buf.Text()
			_, sz := utf8.DecodeLastRuneInString(text[:off])
			if sz > 0 {
				buf.ReplaceRange(off-sz, off, "")
				buf.SetCursorOffset(off - sz)
			}
		}
		return true
	}
	if ev.Special == KeyEnter || (ev.Rune == '\n' || ev.Rune == '\r') {
		off := buf.CursorOffset()
		buf.ReplaceRange(off, off, "\n")
		buf.SetCursorOffset(off + 1)
		return true
	}
	if ev.Rune != 0 && !ev.Ctrl && !ev.Alt {
		s := string(ev.Rune)
		off := buf.CursorOffset()
		if e.mode == ModeReplace {
			pos := buf.PosOf(off)
			line := buf.LineText(pos.Line)
			if pos.Col < len(line) {
				_, sz := utf8.DecodeRuneInString(line[pos.Col:])
				buf.ReplaceRange(off, off+sz, s)
				buf.SetCursorOffset(off + len(s))
				return true
			}
		}
		buf.ReplaceRange(off, off, s)
		buf.SetCursorOffset(off + len(s))
		return true
	}
	return false
}

func (e *Engine) handleCommandLine(ev KeyInput, buf BufferAdapter) Result {
	res := Result{Consumed: true, Mode: ModeCommandLine, CursorShape: CursorBlock}
	if ev.Special == KeyEscape || (ev.Ctrl && e.effectiveRune(ev) == '[') {
		e.cmdBuf = ""
		e.mode = ModeNormal
		res.Mode = ModeNormal
		return res
	}
	if ev.Special == KeyBackspace {
		if len(e.cmdBuf) > 0 {
			_, sz := utf8.DecodeLastRuneInString(e.cmdBuf)
			e.cmdBuf = e.cmdBuf[:len(e.cmdBuf)-sz]
		} else {
			e.mode = ModeNormal
			res.Mode = ModeNormal
		}
		return res
	}
	if ev.Special == KeyEnter || (ev.Rune == '\n' || ev.Rune == '\r') {
		raw := e.cmdBuf
		e.cmdBuf = ""
		e.mode = ModeNormal
		res.Mode = ModeNormal
		if e.cmdPrefix == '/' {
			if raw != "" {
				e.lastSearch = raw
				e.findHistory = appendHistory(e.findHistory, raw)
			}
			res.ExAction = ExAction{Type: ExSearch, Pattern: e.lastSearch}
			e.jumpSearch(buf, e.lastSearch, true, 1)
			return res
		}
		e.cmdHistory = appendHistory(e.cmdHistory, raw)
		act := ParseExCommand(raw)
		if act.Type == ExJumpLine && buf != nil {
			line := min(max(act.Line-1, 0), max(buf.LineCount()-1, 0))
			buf.SetCursorOffset(firstNonBlankOffset(buf, line))
		} else if act.Type == ExSubstitute && buf != nil && act.Pattern != "" {
			if applySubstitution(buf, act.Pattern, act.Replacement, act.Global) {
				res.Changed = true
			}
		}
		res.ExAction = act
		return res
	}
	if ev.Rune != 0 && !ev.Ctrl && !ev.Alt {
		e.cmdBuf += string(ev.Rune)
	}
	return res
}

func (e *Engine) handleVisual(ev KeyInput, buf BufferAdapter) Result {
	if ev.Special == KeyEscape || (ev.Ctrl && e.effectiveRune(ev) == '[') {
		e.mode = ModeNormal
		e.resetPending()
		if buf != nil {
			off := buf.CursorOffset()
			buf.SetSelection(off, off)
		}
		return Result{Consumed: true, Mode: e.mode, CursorShape: e.CursorShapeForMode()}
	}
	r := e.effectiveRune(ev)
	if ev.Ctrl {
		if e.policy.RouteCtrl(r) == TargetEditor {
			return Result{Consumed: false, Mode: e.mode, CursorShape: e.CursorShapeForMode()}
		}
	}

	if e.pending == "" && (r == 'd' || r == 'x' || r == 'c' || r == 'y' || r == '>' || r == '<') {
		if buf != nil {
			s, end := e.visualRange(buf)
			if e.mode == ModeVisualLine {
				p1, p2 := buf.PosOf(s), buf.PosOf(end)
				if r == '>' || r == '<' {
					e.indentLines(buf, p1.Line, p2.Line, r == '>')
				} else {
					e.applyLineRangeOperator(byte(r), buf, p1.Line, p2.Line)
				}
			} else {
				e.applyByteRangeOperator(byte(r), buf, s, end)
			}
			changed := r != 'y'
			if r == 'c' {
				e.mode = ModeInsert
				e.recordingDot = true
				e.dotCapture = []KeyInput{ev}
			} else {
				e.mode = ModeNormal
			}
			e.resetPending()
			return Result{Consumed: true, Mode: e.mode, CursorShape: e.CursorShapeForMode(), Changed: changed}
		}
	}

	if buf == nil {
		return Result{Consumed: true, Mode: e.mode, CursorShape: e.CursorShapeForMode()}
	}
	// Handle motions inside Visual mode.
	handled, _ := e.tryMotion(ev, r, buf, false)
	if handled {
		s, end := e.visualRange(buf)
		buf.SetSelection(s, end)
		return Result{Consumed: true, Mode: e.mode, CursorShape: e.CursorShapeForMode()}
	}
	if r == 'v' && e.mode == ModeVisualChar || r == 'V' && e.mode == ModeVisualLine {
		e.mode = ModeNormal
		off := buf.CursorOffset()
		buf.SetSelection(off, off)
	}
	return Result{Consumed: true, Mode: e.mode, CursorShape: e.CursorShapeForMode()}
}

func (e *Engine) visualRange(buf BufferAdapter) (int, int) {
	a, b := e.visualAnchor, buf.CursorOffset()
	lo, hi := min(a, b), max(a, b)
	if hi < buf.ByteLen() {
		_, sz := utf8.DecodeRuneInString(buf.Text()[hi:])
		hi += max(sz, 1)
	}
	return lo, min(hi, buf.ByteLen())
}

func (e *Engine) handleNormalOrOperator(ev KeyInput, buf BufferAdapter) Result {
	res := Result{Mode: e.mode, CursorShape: e.CursorShapeForMode()}

	if ev.Special == KeyEscape || (ev.Ctrl && e.effectiveRune(ev) == '[') {
		e.mode = ModeNormal
		e.resetPending()
		res.Consumed = true
		res.Mode = ModeNormal
		res.CursorShape = e.CursorShapeForMode()
		return res
	}

	r := e.effectiveRune(ev)
	if ev.Ctrl {
		if e.policy.RouteCtrl(r) == TargetEditor {
			return Result{Consumed: false, Mode: e.mode, CursorShape: e.CursorShapeForMode()}
		}
		res.Consumed = true
		switch r {
		case 'r':
			res.Redo = true
			e.resetPending()
		case 'v':
			if buf != nil {
				e.visualAnchor = buf.CursorOffset()
				e.mode = ModeVisualBlock
			}
		case 'd', 'u', 'f', 'b':
			if buf != nil {
				half := 10
				if r == 'f' || r == 'b' {
					half = 20
				}
				delta := half
				if r == 'u' || r == 'b' {
					delta = -half
				}
				cur := buf.PosOf(buf.CursorOffset())
				target := min(max(cur.Line+delta, 0), max(buf.LineCount()-1, 0))
				buf.SetCursorOffset(firstNonBlankOffset(buf, target))
			}
		}
		res.Mode = e.mode
		res.CursorShape = e.CursorShapeForMode()
		return res
	}

	// Arrow keys in Normal mode behave like h/j/k/l.
	switch ev.Special {
	case KeyLeft:
		r = 'h'
	case KeyRight:
		r = 'l'
	case KeyUp:
		r = 'k'
	case KeyDown:
		r = 'j'
	}

	// Pending multi-char prefixes ("q", "@", "m", "'", "`", `"`, "r", "f", "F", "t", "T", "i", "a")
	if e.pending != "" {
		return e.handlePending(ev, r, buf)
	}

	// Register selector `"`
	if r == '"' && e.mode == ModeNormal {
		e.pending = `"`
		res.Consumed = true
		return res
	}

	// Numeric count accumulation
	if r >= '1' && r <= '9' || (r == '0' && e.countSet) {
		e.countSet = true
		e.count = min(e.count*10+int(r-'0'), 100000)
		res.Consumed = true
		return res
	}

	res.Consumed = true

	// Operator-pending completion when same operator doubled (`dd`, `cc`, `yy`, `>>`, `<<`, `==`).
	if e.mode == ModeOperatorPending && byte(r) == e.op {
		if buf != nil {
			startLine := buf.PosOf(buf.CursorOffset()).Line
			endLine := min(startLine+e.effectiveCount()-1, max(buf.LineCount()-1, 0))
			if e.op == '>' || e.op == '<' {
				e.indentLines(buf, startLine, endLine, e.op == '>')
			} else if e.op != '=' {
				e.applyLineRangeOperator(e.op, buf, startLine, endLine)
			}
			res.Changed = e.op != 'y'
			if e.op == 'c' {
				e.mode = ModeInsert
				e.beginDot([]KeyInput{{Rune: 'c'}, {Rune: 'c'}})
			} else {
				e.mode = ModeNormal
				e.lastDot = dotSimple(e.count, []KeyInput{{Rune: rune(e.op)}, {Rune: rune(e.op)}})
			}
		} else {
			e.mode = ModeNormal
		}
		e.resetPending()
		res.Mode = e.mode
		res.CursorShape = e.CursorShapeForMode()
		return res
	}

	// Motion or text-object inside OperatorPending
	if e.mode == ModeOperatorPending {
		if r == 'i' || r == 'a' {
			e.pending = string(r)
			return res
		}
		if r == 'g' || r == 'f' || r == 'F' || r == 't' || r == 'T' {
			e.pending = string(r)
			return res
		}
		if buf != nil {
			startOff := buf.CursorOffset()
			moved, linewise := e.tryMotion(ev, r, buf, true)
			if moved {
				endOff := buf.CursorOffset()
				if linewise {
					l1 := buf.PosOf(startOff).Line
					l2 := buf.PosOf(endOff).Line
					if l1 > l2 {
						l1, l2 = l2, l1
					}
					if e.op == '>' || e.op == '<' {
						e.indentLines(buf, l1, l2, e.op == '>')
					} else {
						e.applyLineRangeOperator(e.op, buf, l1, l2)
					}
				} else {
					lo, hi := min(startOff, endOff), max(startOff, endOff)
					e.applyByteRangeOperator(e.op, buf, lo, hi)
				}
				res.Changed = e.op != 'y'
				if e.op == 'c' {
					e.mode = ModeInsert
					e.beginDot([]KeyInput{{Rune: 'c'}, ev})
				} else {
					e.mode = ModeNormal
					e.lastDot = dotSimple(e.count, []KeyInput{{Rune: rune(e.op)}, ev})
				}
				e.resetPending()
				res.Mode = e.mode
				res.CursorShape = e.CursorShapeForMode()
				return res
			}
		}
		e.mode = ModeNormal
		e.resetPending()
		res.Mode = ModeNormal
		res.CursorShape = e.CursorShapeForMode()
		return res
	}

	// Normal mode commands
	switch r {
	case 'q':
		if e.recordingReg != 0 {
			e.macros[e.recordingReg] = slices.Clone(e.recordBuf)
			e.recordingReg = 0
			e.recordBuf = nil
		} else {
			e.pending = "q"
		}
	case '@':
		e.pending = "@"
	case 'm':
		e.pending = "m"
	case '\'', '`':
		e.pending = string(r)
	case 'g', 'f', 'F', 't', 'T', 'r':
		e.pending = string(r)
	case 'd', 'c', 'y', '>', '<', '=':
		e.op = byte(r)
		e.mode = ModeOperatorPending
	case 'v':
		if buf != nil {
			e.visualAnchor = buf.CursorOffset()
			e.mode = ModeVisualChar
		}
	case 'V':
		if buf != nil {
			e.visualAnchor = buf.CursorOffset()
			e.mode = ModeVisualLine
		}
	case ':', '/':
		e.cmdPrefix = byte(r)
		e.cmdBuf = ""
		e.mode = ModeCommandLine
		e.resetPending()
	case '.':
		if len(e.lastDot) > 0 && buf != nil {
			count := e.count
			countWasSet := e.countSet
			e.resetPending()
			changed := e.replayKeys(e.lastDot, buf, count, countWasSet)
			res.Changed = changed
		} else {
			e.resetPending()
		}
	case 'u':
		res.Undo = true
		e.resetPending()
	case 'i', 'I', 'a', 'A', 'o', 'O', 'R', 's', 'S':
		if buf != nil {
			e.enterInsert(r, buf, &res)
		}
		e.resetPending()
	case 'x', 'X':
		if buf != nil {
			cnt := e.effectiveCount()
			off := buf.CursorOffset()
			text := buf.Text()
			if r == 'x' {
				end := advanceBytes(text, off, cnt, false)
				if end > off {
					e.storeRegister(text[off:end], false)
					buf.ReplaceRange(off, end, "")
					res.Changed = true
				}
			} else {
				start := retreatBytes(text, off, cnt)
				if start < off {
					e.storeRegister(text[start:off], false)
					buf.ReplaceRange(start, off, "")
					buf.SetCursorOffset(start)
					res.Changed = true
				}
			}
			e.lastDot = dotSimple(e.count, []KeyInput{{Rune: r}})
		}
		e.resetPending()
	case 'p', 'P':
		if buf != nil {
			e.paste(buf, r == 'p', &res)
		}
		e.resetPending()
	case 'J':
		if buf != nil {
			e.joinLines(buf, &res)
		}
		e.resetPending()
	case 'n', 'N':
		if buf != nil && e.lastSearch != "" {
			e.jumpSearch(buf, e.lastSearch, r == 'n', e.effectiveCount())
		}
		e.resetPending()
	default:
		if buf != nil {
			e.tryMotion(ev, r, buf, false)
		}
		e.resetPending()
	}

	res.Mode = e.mode
	res.CursorShape = e.CursorShapeForMode()
	return res
}

func (e *Engine) handlePending(ev KeyInput, r rune, buf BufferAdapter) Result {
	p := e.pending
	e.pending = ""
	res := Result{Consumed: true, Mode: e.mode, CursorShape: e.CursorShapeForMode()}

	switch p {
	case `"`:
		if r != 0 {
			e.reg = byte(r)
			e.regSet = true
		}
		return res
	case "q":
		if r >= 'a' && r <= 'z' {
			e.recordingReg = byte(r)
			e.recordBuf = nil
		}
		e.resetPending()
		return res
	case "@":
		reg := byte(r)
		if reg == '@' {
			reg = e.lastMacro
		}
		if reg >= 'a' && reg <= 'z' {
			e.lastMacro = reg
			e.resetPending()
			err := e.executeMacro(reg, buf)
			res.Error = err
			res.Changed = err == nil
		} else {
			e.resetPending()
		}
		res.Mode = e.mode
		res.CursorShape = e.CursorShapeForMode()
		return res
	case "m":
		if buf != nil {
			pos := buf.PosOf(buf.CursorOffset())
			if r >= 'a' && r <= 'z' {
				m := e.localMarks[buf.Path()]
				if m == nil {
					m = make(map[byte]CursorPos)
					e.localMarks[buf.Path()] = m
				}
				m[byte(r)] = pos
			} else if r >= 'A' && r <= 'Z' {
				e.globalMarks[string(r)] = config.FileMark{Path: buf.Path(), Line: pos.Line, Col: pos.Col}
			}
		}
		e.resetPending()
		return res
	case "'", "`":
		if buf != nil {
			if r >= 'a' && r <= 'z' {
				if pos, ok := e.localMarks[buf.Path()][byte(r)]; ok {
					buf.SetCursorOffset(buf.OffsetOf(pos))
				}
			} else if r >= 'A' && r <= 'Z' {
				if fm, ok := e.globalMarks[string(r)]; ok {
					if fm.Path == buf.Path() {
						buf.SetCursorOffset(buf.OffsetOf(CursorPos{Line: fm.Line, Col: fm.Col}))
					} else {
						cp := fm
						res.OpenMark = &cp
					}
				}
			}
		}
		e.resetPending()
		return res
	case "r":
		if buf != nil && r != 0 {
			off := buf.CursorOffset()
			linePos := buf.PosOf(off)
			line := buf.LineText(linePos.Line)
			if linePos.Col < len(line) {
				_, sz := utf8.DecodeRuneInString(line[linePos.Col:])
				buf.ReplaceRange(off, off+sz, string(r))
				res.Changed = true
				e.lastDot = []KeyInput{{Rune: 'r'}, {Rune: r}}
			}
		}
		e.resetPending()
		return res
	case "g":
		if r == 'g' && buf != nil {
			targetLine := 0
			if e.countSet {
				targetLine = min(max(e.count-1, 0), max(buf.LineCount()-1, 0))
			}
			dest := firstNonBlankOffset(buf, targetLine)
			if e.mode == ModeOperatorPending {
				curLine := buf.PosOf(buf.CursorOffset()).Line
				lo, hi := min(curLine, targetLine), max(curLine, targetLine)
				e.applyLineRangeOperator(e.op, buf, lo, hi)
				res.Changed = e.op != 'y'
				e.mode = ModeNormal
			} else {
				buf.SetCursorOffset(dest)
				if e.mode == ModeVisualChar || e.mode == ModeVisualLine {
					s, end := e.visualRange(buf)
					buf.SetSelection(s, end)
				}
			}
		}
		e.resetPending()
		res.Mode = e.mode
		res.CursorShape = e.CursorShapeForMode()
		return res
	case "f", "F", "t", "T":
		if buf != nil && r != 0 {
			e.lastFindOp = p[0]
			e.lastFindCh = r
			inclusive := e.mode == ModeOperatorPending
			start := buf.CursorOffset()
			if target, ok := findCharInLine(buf, p[0], r, e.effectiveCount(), inclusive); ok {
				if e.mode == ModeOperatorPending {
					lo, hi := min(start, target), max(start, target)
					e.applyByteRangeOperator(e.op, buf, lo, hi)
					res.Changed = e.op != 'y'
					if e.op == 'c' {
						e.mode = ModeInsert
						e.beginDot([]KeyInput{{Rune: 'c'}, {Rune: rune(p[0])}, {Rune: r}})
					} else {
						e.mode = ModeNormal
					}
				} else {
					buf.SetCursorOffset(target)
					if e.mode == ModeVisualChar || e.mode == ModeVisualLine {
						s, end := e.visualRange(buf)
						buf.SetSelection(s, end)
					}
				}
			} else if e.mode == ModeOperatorPending {
				e.mode = ModeNormal
			}
		}
		e.resetPending()
		res.Mode = e.mode
		res.CursorShape = e.CursorShapeForMode()
		return res
	case "i", "a":
		if buf != nil && e.mode == ModeOperatorPending {
			lo, hi, ok := textObjectRange(buf, p == "i", r)
			if ok {
				e.applyByteRangeOperator(e.op, buf, lo, hi)
				res.Changed = e.op != 'y'
				if e.op == 'c' {
					e.mode = ModeInsert
					e.beginDot([]KeyInput{{Rune: 'c'}, {Rune: rune(p[0])}, {Rune: r}})
				} else {
					e.mode = ModeNormal
					e.lastDot = dotSimple(e.count, []KeyInput{{Rune: rune(e.op)}, {Rune: rune(p[0])}, {Rune: r}})
				}
			} else {
				e.mode = ModeNormal
			}
		} else {
			e.mode = ModeNormal
		}
		e.resetPending()
		res.Mode = e.mode
		res.CursorShape = e.CursorShapeForMode()
		return res
	}
	e.resetPending()
	return res
}

func (e *Engine) executeMacro(reg byte, buf BufferAdapter) error {
	seq := slices.Clone(e.macros[reg])
	if len(seq) == 0 {
		return nil
	}
	if e.macroDepth == 0 {
		e.macroSteps = 0
	}
	e.macroDepth++
	defer func() { e.macroDepth-- }()
	if e.macroDepth > MaxMacroDepth {
		e.mode = ModeNormal
		e.resetPending()
		return ErrMacroBudgetExceeded
	}
	repeat := e.effectiveCount()
	if e.macroDepth > 1 {
		repeat = 1
	}
	for iter := 0; iter < repeat; iter++ {
		for _, k := range seq {
			e.macroSteps++
			if e.macroSteps > MaxMacroSteps {
				e.mode = ModeNormal
				e.resetPending()
				return ErrMacroBudgetExceeded
			}
			if e.mode == ModeInsert || e.mode == ModeReplace {
				if !e.applyReplayInsert(k, buf) {
					r := e.HandleKey(k, buf)
					if r.Error != nil {
						return r.Error
					}
				}
			} else {
				r := e.HandleKey(k, buf)
				if r.Error != nil {
					return r.Error
				}
			}
		}
	}
	return nil
}

func (e *Engine) beginDot(prefix []KeyInput) {
	e.recordingDot = true
	e.dotCapture = slices.Clone(prefix)
}

func dotSimple(count int, seq []KeyInput) []KeyInput {
	return seq
}

func (e *Engine) replayKeys(seq []KeyInput, buf BufferAdapter, count int, countSet bool) bool {
	if len(seq) == 0 {
		return false
	}
	changed := false
	savedRec := e.recordingDot
	e.recordingDot = false
	defer func() { e.recordingDot = savedRec }()

	if countSet && count > 0 {
		e.count = count
		e.countSet = true
	}
	for _, k := range seq {
		if e.mode == ModeInsert || e.mode == ModeReplace {
			if e.applyReplayInsert(k, buf) {
				changed = true
			}
			continue
		}
		r := e.HandleKey(k, buf)
		if r.Changed {
			changed = true
		}
	}
	e.mode = ModeNormal
	e.resetPending()
	return changed
}

func (e *Engine) enterInsert(cmd rune, buf BufferAdapter, res *Result) {
	off := buf.CursorOffset()
	pos := buf.PosOf(off)
	line := buf.LineText(pos.Line)
	lineStart := buf.LineStartOffset(pos.Line)
	switch cmd {
	case 'i':
		e.mode = ModeInsert
		e.beginDot([]KeyInput{{Rune: 'i'}})
	case 'I':
		buf.SetCursorOffset(firstNonBlankOffset(buf, pos.Line))
		e.mode = ModeInsert
		e.beginDot([]KeyInput{{Rune: 'I'}})
	case 'a':
		if pos.Col < len(line) {
			_, sz := utf8.DecodeRuneInString(line[pos.Col:])
			buf.SetCursorOffset(off + sz)
		}
		e.mode = ModeInsert
		e.beginDot([]KeyInput{{Rune: 'a'}})
	case 'A':
		buf.SetCursorOffset(lineStart + len(line))
		e.mode = ModeInsert
		e.beginDot([]KeyInput{{Rune: 'A'}})
	case 'o':
		eol := lineStart + len(line)
		buf.ReplaceRange(eol, eol, "\n")
		buf.SetCursorOffset(eol + 1)
		res.Changed = true
		e.mode = ModeInsert
		e.beginDot([]KeyInput{{Rune: 'o'}})
	case 'O':
		buf.ReplaceRange(lineStart, lineStart, "\n")
		buf.SetCursorOffset(lineStart)
		res.Changed = true
		e.mode = ModeInsert
		e.beginDot([]KeyInput{{Rune: 'O'}})
	case 'R':
		e.mode = ModeReplace
		e.beginDot([]KeyInput{{Rune: 'R'}})
	case 's':
		end := advanceBytes(buf.Text(), off, e.effectiveCount(), false)
		if end > off {
			e.storeRegister(buf.Text()[off:end], false)
			buf.ReplaceRange(off, end, "")
			res.Changed = true
		}
		e.mode = ModeInsert
		e.beginDot([]KeyInput{{Rune: 's'}})
	case 'S':
		buf.ReplaceRange(lineStart, lineStart+len(line), "")
		buf.SetCursorOffset(lineStart)
		res.Changed = true
		e.mode = ModeInsert
		e.beginDot([]KeyInput{{Rune: 'S'}})
	}
}

func (e *Engine) tryMotion(ev KeyInput, r rune, buf BufferAdapter, forOp bool) (moved bool, linewise bool) {
	cnt := e.effectiveCount()
	off := buf.CursorOffset()
	pos := buf.PosOf(off)
	switch r {
	case 'h':
		lineStart := buf.LineStartOffset(pos.Line)
		col := pos.Col
		text := buf.LineText(pos.Line)
		for i := 0; i < cnt && col > 0; i++ {
			_, sz := utf8.DecodeLastRuneInString(text[:col])
			col -= sz
		}
		buf.SetCursorOffset(lineStart + col)
		return true, false
	case 'l':
		lineStart := buf.LineStartOffset(pos.Line)
		line := buf.LineText(pos.Line)
		col := pos.Col
		limit := len(line)
		for i := 0; i < cnt && col < limit; i++ {
			_, sz := utf8.DecodeRuneInString(line[col:])
			if !forOp && col+sz >= limit {
				break
			}
			col += sz
		}
		buf.SetCursorOffset(lineStart + col)
		return true, false
	case 'j':
		target := min(pos.Line+cnt, max(buf.LineCount()-1, 0))
		buf.SetCursorOffset(buf.OffsetOf(CursorPos{Line: target, Col: pos.Col}))
		return true, true
	case 'k':
		target := max(pos.Line-cnt, 0)
		buf.SetCursorOffset(buf.OffsetOf(CursorPos{Line: target, Col: pos.Col}))
		return true, true
	case '0':
		buf.SetCursorOffset(buf.LineStartOffset(pos.Line))
		return true, false
	case '^':
		buf.SetCursorOffset(firstNonBlankOffset(buf, pos.Line))
		return true, false
	case '$':
		eol := buf.LineStartOffset(pos.Line) + len(buf.LineText(pos.Line))
		buf.SetCursorOffset(eol)
		return true, false
	case 'G':
		target := max(buf.LineCount()-1, 0)
		if e.countSet {
			target = min(max(e.count-1, 0), max(buf.LineCount()-1, 0))
		}
		buf.SetCursorOffset(firstNonBlankOffset(buf, target))
		return true, true
	case 'w':
		buf.SetCursorOffset(moveWordForward(buf.Text(), off, cnt, forOp))
		return true, false
	case 'e':
		dest := moveWordEnd(buf.Text(), off, cnt)
		if forOp && dest < buf.ByteLen() {
			_, sz := utf8.DecodeRuneInString(buf.Text()[dest:])
			dest += max(sz, 1)
		}
		buf.SetCursorOffset(dest)
		return true, false
	case 'b':
		buf.SetCursorOffset(moveWordBackward(buf.Text(), off, cnt))
		return true, false
	case '%':
		if dest, ok := findMatchingBracket(buf.Text(), off); ok {
			if forOp && dest > off {
				_, sz := utf8.DecodeRuneInString(buf.Text()[dest:])
				dest += max(sz, 1)
			}
			buf.SetCursorOffset(dest)
			return true, false
		}
		return false, false
	case '{', '}':
		buf.SetCursorOffset(moveParagraph(buf, pos.Line, r == '}', cnt))
		return true, true
	case ';', ',':
		if e.lastFindOp != 0 {
			op := e.lastFindOp
			if r == ',' {
				op = invertFindOp(op)
			}
			if target, ok := findCharInLine(buf, op, e.lastFindCh, cnt, forOp); ok {
				buf.SetCursorOffset(target)
				return true, false
			}
		}
		return false, false
	}
	return false, false
}

func (e *Engine) applyByteRangeOperator(op byte, buf BufferAdapter, lo, hi int) {
	if hi < lo || lo < 0 || hi > buf.ByteLen() {
		return
	}
	text := buf.Text()
	snippet := text[lo:hi]
	switch op {
	case 'y':
		e.storeYank(snippet, false)
	case 'd', 'c', 'x':
		e.storeRegister(snippet, false)
		buf.ReplaceRange(lo, hi, "")
		buf.SetCursorOffset(lo)
	}
}

func (e *Engine) applyLineRangeOperator(op byte, buf BufferAdapter, startLine, endLine int) {
	if buf.LineCount() == 0 {
		return
	}
	startLine = max(0, min(startLine, buf.LineCount()-1))
	endLine = max(startLine, min(endLine, buf.LineCount()-1))
	startOff := buf.LineStartOffset(startLine)
	endOff := buf.LineStartOffset(endLine) + len(buf.LineText(endLine))
	text := buf.Text()
	// Include trailing newline if present; otherwise trim preceding newline when deleting last line.
	hasTrailingNL := endOff < len(text) && text[endOff] == '\n'
	if hasTrailingNL {
		endOff++
	}
	snippet := text[startOff:endOff]
	if !strings.HasSuffix(snippet, "\n") {
		snippet += "\n"
	}
	switch op {
	case 'y':
		e.storeYank(snippet, true)
	case 'c':
		lineStart := buf.LineStartOffset(startLine)
		lineEnd := buf.LineStartOffset(endLine) + len(buf.LineText(endLine))
		e.storeRegister(text[lineStart:lineEnd]+"\n", true)
		buf.ReplaceRange(lineStart, lineEnd, "")
		buf.SetCursorOffset(lineStart)
	case 'd':
		e.storeRegister(snippet, true)
		delStart := startOff
		if !hasTrailingNL && delStart > 0 && text[delStart-1] == '\n' {
			delStart--
		}
		buf.ReplaceRange(delStart, endOff, "")
		newLine := min(startLine, max(buf.LineCount()-1, 0))
		buf.SetCursorOffset(firstNonBlankOffset(buf, newLine))
	}
}

func (e *Engine) indentLines(buf BufferAdapter, startLine, endLine int, indent bool) {
	for line := endLine; line >= startLine; line-- {
		off := buf.LineStartOffset(line)
		if indent {
			buf.ReplaceRange(off, off, "\t")
		} else {
			txt := buf.LineText(line)
			if strings.HasPrefix(txt, "\t") {
				buf.ReplaceRange(off, off+1, "")
			} else if strings.HasPrefix(txt, "  ") {
				trim := min(4, len(txt)-len(strings.TrimLeft(txt, " ")))
				buf.ReplaceRange(off, off+trim, "")
			}
		}
	}
}

func (e *Engine) paste(buf BufferAdapter, after bool, res *Result) {
	regName := `"`
	if e.regSet && e.reg != 0 {
		regName = string(e.reg)
	}
	val := e.registers[regName]
	if val == "" {
		return
	}
	linewise := strings.HasSuffix(val, "\n")
	off := buf.CursorOffset()
	pos := buf.PosOf(off)
	if linewise {
		targetLine := pos.Line
		if after {
			eol := buf.LineStartOffset(targetLine) + len(buf.LineText(targetLine))
			text := val
			if eol == buf.ByteLen() && strings.HasSuffix(text, "\n") {
				text = "\n" + strings.TrimSuffix(text, "\n")
			} else if buf.Text()[eol:eol+1] == "\n" {
				eol++
			}
			buf.ReplaceRange(eol, eol, text)
			buf.SetCursorOffset(eol)
		} else {
			ls := buf.LineStartOffset(targetLine)
			buf.ReplaceRange(ls, ls, val)
			buf.SetCursorOffset(ls)
		}
		res.Changed = true
		return
	}
	ins := off
	if after {
		line := buf.LineText(pos.Line)
		if pos.Col < len(line) {
			_, sz := utf8.DecodeRuneInString(line[pos.Col:])
			ins += sz
		}
	}
	buf.ReplaceRange(ins, ins, val)
	buf.SetCursorOffset(ins + max(len(val)-1, 0))
	res.Changed = true
}

func (e *Engine) joinLines(buf BufferAdapter, res *Result) {
	pos := buf.PosOf(buf.CursorOffset())
	if pos.Line+1 >= buf.LineCount() {
		return
	}
	eol := buf.LineStartOffset(pos.Line) + len(buf.LineText(pos.Line))
	nextStart := buf.LineStartOffset(pos.Line + 1)
	nextText := buf.LineText(pos.Line + 1)
	leadSpaces := len(nextText) - len(strings.TrimLeft(nextText, " \t"))
	buf.ReplaceRange(eol, nextStart+leadSpaces, " ")
	buf.SetCursorOffset(eol)
	res.Changed = true
}

func (e *Engine) storeYank(val string, _ bool) {
	if e.regSet && e.reg != 0 {
		e.writeNamedRegister(e.reg, val)
		if e.reg != '+' && e.reg != '*' {
			return
		}
	}
	e.registers[`"`] = val
	e.registers["0"] = val
}

func (e *Engine) storeRegister(val string, linewise bool) {
	if e.regSet && e.reg != 0 {
		e.writeNamedRegister(e.reg, val)
	}
	e.registers[`"`] = val
	if linewise || strings.ContainsRune(val, '\n') {
		for i := 9; i >= 2; i-- {
			prev := e.registers[string(rune('0'+i-1))]
			if prev != "" {
				e.registers[string(rune('0'+i))] = prev
			}
		}
		e.registers["1"] = val
	}
}

func (e *Engine) writeNamedRegister(reg byte, val string) {
	if reg >= 'A' && reg <= 'Z' {
		lower := string(reg + ('a' - 'A'))
		e.registers[lower] += val
		return
	}
	e.registers[string(reg)] = val
}

func (e *Engine) jumpSearch(buf BufferAdapter, pat string, forward bool, count int) {
	if buf == nil || pat == "" {
		return
	}
	text := buf.Text()
	cur := buf.CursorOffset()
	for i := 0; i < count; i++ {
		if forward {
			start := min(cur+1, len(text))
			if idx := strings.Index(text[start:], pat); idx >= 0 {
				cur = start + idx
			} else if idx := strings.Index(text[:start], pat); idx >= 0 {
				cur = idx
			}
		} else {
			if idx := strings.LastIndex(text[:cur], pat); idx >= 0 {
				cur = idx
			} else if idx := strings.LastIndex(text[cur:], pat); idx >= 0 {
				cur = cur + idx
			}
		}
	}
	buf.SetCursorOffset(cur)
}

func applySubstitution(buf BufferAdapter, pat, rep string, global bool) bool {
	text := buf.Text()
	var updated string
	if global {
		updated = strings.ReplaceAll(text, pat, rep)
	} else {
		lines := strings.Split(text, "\n")
		for i, line := range lines {
			if idx := strings.Index(line, pat); idx >= 0 {
				lines[i] = line[:idx] + rep + line[idx+len(pat):]
			}
		}
		updated = strings.Join(lines, "\n")
	}
	if updated == text {
		return false
	}
	buf.ReplaceRange(0, len(text), updated)
	return true
}

func appendHistory(hist []string, item string) []string {
	if item == "" {
		return hist
	}
	if len(hist) > 0 && hist[len(hist)-1] == item {
		return hist
	}
	hist = append(hist, item)
	if len(hist) > maxHistoryLen {
		hist = slices.Clone(hist[len(hist)-maxHistoryLen:])
	}
	return hist
}

func firstNonBlankOffset(buf BufferAdapter, line int) int {
	if line < 0 || line >= buf.LineCount() {
		return 0
	}
	start := buf.LineStartOffset(line)
	text := buf.LineText(line)
	col := 0
	for col < len(text) && (text[col] == ' ' || text[col] == '\t') {
		col++
	}
	return start + col
}

func advanceBytes(text string, off, cnt int, allowNewline bool) int {
	cur := off
	for i := 0; i < cnt && cur < len(text); i++ {
		if !allowNewline && text[cur] == '\n' {
			break
		}
		_, sz := utf8.DecodeRuneInString(text[cur:])
		cur += max(sz, 1)
	}
	return cur
}

func retreatBytes(text string, off, cnt int) int {
	cur := off
	for i := 0; i < cnt && cur > 0; i++ {
		if text[cur-1] == '\n' {
			break
		}
		_, sz := utf8.DecodeLastRuneInString(text[:cur])
		cur -= max(sz, 1)
	}
	return cur
}

func isWordChar(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func charClass(r rune) int {
	if unicode.IsSpace(r) {
		return 0
	}
	if isWordChar(r) {
		return 1
	}
	return 2
}

func moveWordForward(text string, off, count int, forOp bool) int {
	cur := off
	for i := 0; i < count && cur < len(text); i++ {
		r, sz := utf8.DecodeRuneInString(text[cur:])
		cls := charClass(r)
		if cls != 0 {
			for cur < len(text) {
				nr, nsz := utf8.DecodeRuneInString(text[cur:])
				if charClass(nr) != cls {
					break
				}
				cur += nsz
			}
		}
		_ = sz
		for cur < len(text) {
			nr, nsz := utf8.DecodeRuneInString(text[cur:])
			if forOp && i == count-1 && nr == '\n' {
				return cur
			}
			if !unicode.IsSpace(nr) {
				break
			}
			cur += nsz
		}
	}
	return cur
}

func moveWordEnd(text string, off, count int) int {
	cur := off
	for i := 0; i < count && cur < len(text); i++ {
		_, sz := utf8.DecodeRuneInString(text[cur:])
		cur += sz
		for cur < len(text) {
			r, rsz := utf8.DecodeRuneInString(text[cur:])
			if !unicode.IsSpace(r) {
				break
			}
			cur += rsz
		}
		if cur >= len(text) {
			return len(text)
		}
		r, _ := utf8.DecodeRuneInString(text[cur:])
		cls := charClass(r)
		last := cur
		for cur < len(text) {
			nr, nsz := utf8.DecodeRuneInString(text[cur:])
			if charClass(nr) != cls {
				break
			}
			last = cur
			cur += nsz
		}
		cur = last
	}
	return cur
}

func moveWordBackward(text string, off, count int) int {
	cur := off
	for i := 0; i < count && cur > 0; i++ {
		for cur > 0 {
			r, sz := utf8.DecodeLastRuneInString(text[:cur])
			if !unicode.IsSpace(r) {
				break
			}
			cur -= sz
		}
		if cur == 0 {
			break
		}
		r, _ := utf8.DecodeLastRuneInString(text[:cur])
		cls := charClass(r)
		for cur > 0 {
			nr, sz := utf8.DecodeLastRuneInString(text[:cur])
			if charClass(nr) != cls {
				break
			}
			cur -= sz
		}
	}
	return cur
}

func moveParagraph(buf BufferAdapter, line int, forward bool, count int) int {
	total := buf.LineCount()
	cur := line
	step := 1
	if !forward {
		step = -1
	}
	for i := 0; i < count; i++ {
		for cur+step >= 0 && cur+step < total && strings.TrimSpace(buf.LineText(cur)) == "" {
			cur += step
		}
		for cur+step >= 0 && cur+step < total && strings.TrimSpace(buf.LineText(cur+step)) != "" {
			cur += step
		}
		if cur+step >= 0 && cur+step < total {
			cur += step
		}
	}
	return buf.LineStartOffset(min(max(cur, 0), max(total-1, 0)))
}

func findCharInLine(buf BufferAdapter, op byte, target rune, count int, inclusive bool) (int, bool) {
	pos := buf.PosOf(buf.CursorOffset())
	line := buf.LineText(pos.Line)
	lineStart := buf.LineStartOffset(pos.Line)
	forward := op == 'f' || op == 't'
	till := op == 't' || op == 'T'
	col := pos.Col
	found := 0
	if forward {
		if col < len(line) {
			_, sz := utf8.DecodeRuneInString(line[col:])
			col += sz
		}
		for col < len(line) {
			r, sz := utf8.DecodeRuneInString(line[col:])
			if r == target {
				found++
				if found == count {
					dest := lineStart + col
					if till {
						_, prevSz := utf8.DecodeLastRuneInString(line[:col])
						dest -= max(prevSz, 1)
					}
					if inclusive {
						dest = lineStart + col + sz
						if till {
							dest = lineStart + col
						}
					}
					return dest, true
				}
			}
			col += sz
		}
		return 0, false
	}
	for col > 0 {
		r, sz := utf8.DecodeLastRuneInString(line[:col])
		col -= sz
		if r == target {
			found++
			if found == count {
				dest := lineStart + col
				if till {
					dest += sz
				}
				return dest, true
			}
		}
	}
	return 0, false
}

func invertFindOp(op byte) byte {
	switch op {
	case 'f':
		return 'F'
	case 'F':
		return 'f'
	case 't':
		return 'T'
	case 'T':
		return 't'
	default:
		return op
	}
}

func findMatchingBracket(text string, off int) (int, bool) {
	if off < 0 || off >= len(text) {
		return 0, false
	}
	pairs := map[byte]byte{'(': ')', '[': ']', '{': '}', ')': '(', ']': '[', '}': '{'}
	open := map[byte]bool{'(': true, '[': true, '{': true}
	ch := text[off]
	match, ok := pairs[ch]
	if !ok {
		return 0, false
	}
	depth := 0
	if open[ch] {
		for i := off; i < len(text); i++ {
			if text[i] == ch {
				depth++
			} else if text[i] == match {
				depth--
				if depth == 0 {
					return i, true
				}
			}
		}
		return 0, false
	}
	for i := off; i >= 0; i-- {
		if text[i] == ch {
			depth++
		} else if text[i] == match {
			depth--
			if depth == 0 {
				return i, true
			}
		}
	}
	return 0, false
}

func textObjectRange(buf BufferAdapter, inner bool, obj rune) (int, int, bool) {
	text := buf.Text()
	off := buf.CursorOffset()
	switch obj {
	case 'w':
		if len(text) == 0 || off >= len(text) {
			return 0, 0, false
		}
		r, _ := utf8.DecodeRuneInString(text[off:])
		cls := charClass(r)
		lo, hi := off, off
		for lo > 0 {
			pr, sz := utf8.DecodeLastRuneInString(text[:lo])
			if charClass(pr) != cls {
				break
			}
			lo -= sz
		}
		for hi < len(text) {
			nr, sz := utf8.DecodeRuneInString(text[hi:])
			if charClass(nr) != cls {
				break
			}
			hi += sz
		}
		if !inner {
			for hi < len(text) && (text[hi] == ' ' || text[hi] == '\t') {
				hi++
			}
		}
		return lo, hi, hi > lo
	case '"', '\'':
		return quoteObjectRange(text, off, byte(obj), inner)
	case '(', ')', 'b':
		return delimObjectRange(text, off, '(', ')', inner)
	case '[', ']':
		return delimObjectRange(text, off, '[', ']', inner)
	case '{', '}', 'B':
		return delimObjectRange(text, off, '{', '}', inner)
	}
	return 0, 0, false
}

func quoteObjectRange(text string, off int, q byte, inner bool) (int, int, bool) {
	lineStart := strings.LastIndexByte(text[:min(off, len(text))], '\n') + 1
	lineEndRel := strings.IndexByte(text[min(off, len(text)):], '\n')
	lineEnd := len(text)
	if lineEndRel >= 0 {
		lineEnd = min(off, len(text)) + lineEndRel
	}
	left := -1
	for i := off; i >= lineStart; i-- {
		if i < len(text) && text[i] == q {
			left = i
			break
		}
	}
	if left < 0 {
		rel := strings.IndexByte(text[min(off, len(text)):lineEnd], q)
		if rel < 0 {
			return 0, 0, false
		}
		left = min(off, len(text)) + rel
	}
	rightRel := strings.IndexByte(text[left+1:lineEnd], q)
	if rightRel < 0 {
		return 0, 0, false
	}
	right := left + 1 + rightRel
	if inner {
		return left + 1, right, true
	}
	return left, right + 1, true
}

func delimObjectRange(text string, off int, open, close byte, inner bool) (int, int, bool) {
	depth := 0
	left := -1
	for i := off; i >= 0; i-- {
		if i >= len(text) {
			continue
		}
		if text[i] == close && i != off {
			depth++
		} else if text[i] == open {
			if depth == 0 {
				left = i
				break
			}
			depth--
		}
	}
	if left < 0 {
		return 0, 0, false
	}
	depth = 0
	right := -1
	for i := left + 1; i < len(text); i++ {
		if text[i] == open {
			depth++
		} else if text[i] == close {
			if depth == 0 {
				right = i
				break
			}
			depth--
		}
	}
	if right < 0 {
		return 0, 0, false
	}
	if inner {
		return left + 1, right, true
	}
	return left, right + 1, true
}
