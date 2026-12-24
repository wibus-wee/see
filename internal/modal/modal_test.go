package modal

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"see/internal/config"
)

type memBuf struct {
	path string
	text string
	cur  int
	selA int
	selB int
}

func newMemBuf(path, text string) *memBuf {
	return &memBuf{path: path, text: text}
}

func (b *memBuf) Path() string   { return b.path }
func (b *memBuf) Text() string   { return b.text }
func (b *memBuf) ByteLen() int   { return len(b.text) }
func (b *memBuf) LineCount() int { return len(strings.Split(b.text, "\n")) }
func (b *memBuf) LineText(line int) string {
	lines := strings.Split(b.text, "\n")
	if line < 0 || line >= len(lines) {
		return ""
	}
	return lines[line]
}
func (b *memBuf) LineStartOffset(line int) int {
	lines := strings.Split(b.text, "\n")
	off := 0
	for i := 0; i < line && i < len(lines); i++ {
		off += len(lines[i]) + 1
	}
	return min(off, len(b.text))
}
func (b *memBuf) OffsetOf(pos CursorPos) int {
	start := b.LineStartOffset(pos.Line)
	line := b.LineText(pos.Line)
	return min(start+max(pos.Col, 0), start+len(line))
}
func (b *memBuf) PosOf(offset int) CursorPos {
	offset = min(max(offset, 0), len(b.text))
	lines := strings.Split(b.text, "\n")
	off := 0
	for i, l := range lines {
		end := off + len(l)
		if offset <= end || i == len(lines)-1 {
			return CursorPos{Line: i, Col: offset - off}
		}
		off = end + 1
	}
	return CursorPos{}
}
func (b *memBuf) CursorOffset() int { return b.cur }
func (b *memBuf) SetCursorOffset(off int) {
	b.cur = min(max(off, 0), len(b.text))
}
func (b *memBuf) Selection() (int, int) { return b.selA, b.selB }
func (b *memBuf) SetSelection(a, c int) { b.selA, b.selB = a, c }
func (b *memBuf) ReplaceRange(s, e int, ins string) {
	s = min(max(s, 0), len(b.text))
	e = min(max(e, s), len(b.text))
	b.text = b.text[:s] + ins + b.text[e:]
	if b.cur > len(b.text) {
		b.cur = len(b.text)
	}
}

func sendKeys(e *Engine, buf *memBuf, keys string) Result {
	var last Result
	for _, r := range keys {
		switch r {
		case '\x1b':
			last = e.HandleKey(KeyInput{Special: KeyEscape}, buf)
		case '\n':
			last = e.HandleKey(KeyInput{Special: KeyEnter}, buf)
		default:
			last = e.HandleKey(KeyInput{Rune: r}, buf)
			if !last.Consumed && (e.Mode() == ModeInsert || e.Mode() == ModeReplace) {
				off := buf.CursorOffset()
				buf.ReplaceRange(off, off, string(r))
				buf.SetCursorOffset(off + len(string(r)))
			}
		}
	}
	return last
}

func TestModalOperatorsTextObjectsDotRepeatAndRegisters(t *testing.T) {
	e := NewEngine(true, "darwin", nil)
	buf := newMemBuf("/tmp/a.go", `call("hello") and call("world")`+"\nline two\nline three\n")

	// Jump to `"hello"`, change inside quotes `ci"`, type `"hi"`, <Esc>, move to `"world"`, press `.`
	sendKeys(e, buf, "f\"")
	sendKeys(e, buf, "lci\"hi\x1b")
	if !strings.HasPrefix(buf.Text(), `call("hi") and call("world")`) {
		t.Fatalf("after ci\": %q", buf.Text())
	}
	sendKeys(e, buf, "2f\"l.")
	if !strings.HasPrefix(buf.Text(), `call("hi") and call("hi")`) {
		t.Fatalf("after dot repeat .: %q", buf.Text())
	}

	// Yank line to register "a and verify it persists in SnapshotState.
	sendKeys(e, buf, `"ayy`)
	if !strings.Contains(e.Register("a"), `call("hi")`) {
		t.Fatalf("register a = %q", e.Register("a"))
	}
	snap := e.SnapshotState()
	e2 := NewEngine(true, "darwin", nil)
	e2.RestoreState(&snap)
	if !strings.Contains(e2.Register("a"), `call("hi")`) {
		t.Fatalf("restored register a = %q", e2.Register("a"))
	}
}

func TestModalMacroRecursionBudgetZeroCostAndIMEFallback(t *testing.T) {
	// Disabled engine bypasses at zero cost without mutating state.
	off := NewEngine(false, "linux", nil)
	b0 := newMemBuf("/tmp/x.txt", "abc")
	if r := off.HandleKey(KeyInput{Rune: 'x'}, b0); r.Consumed || b0.Text() != "abc" {
		t.Fatalf("disabled engine consumed/mutated: %+v %q", r, b0.Text())
	}

	// Infinite recursive macro `@a` calling `@a` must abort cleanly with ErrMacroBudgetExceeded.
	e := NewEngine(true, "darwin", nil)
	buf := newMemBuf("/tmp/m.txt", "123456\n")
	sendKeys(e, buf, "qal@aq")
	res := sendKeys(e, buf, "@a")
	if !errors.Is(res.Error, ErrMacroBudgetExceeded) {
		t.Fatalf("expected ErrMacroBudgetExceeded on runaway macro, got %+v", res)
	}
	if e.Mode() != ModeNormal {
		t.Fatalf("expected mode reset to Normal, got %v", e.Mode())
	}

	// Physical keycode fallback when non-Latin IME sends Cyrillic 'о' at HID 'j' (0x0D).
	multi := newMemBuf("/tmp/lines.txt", "first\nsecond\n")
	res = e.HandleKey(KeyInput{Rune: 'о', PhysicalHID: 0x0D}, multi)
	if !res.Consumed || multi.PosOf(multi.CursorOffset()).Line != 1 {
		t.Fatalf("physical HID fallback failed to move down a line: pos=%+v res=%+v", multi.PosOf(multi.CursorOffset()), res)
	}

	// OS-aware Ctrl policy: on Windows Ctrl+V belongs to editor, on macOS to modal.
	winPol := DefaultCtrlPolicy("windows", nil)
	macPol := DefaultCtrlPolicy("darwin", nil)
	if winPol.RouteCtrl('v') != TargetEditor || macPol.RouteCtrl('v') != TargetModal {
		t.Fatalf("unexpected OS ctrl policy: win=%v mac=%v", winPol.RouteCtrl('v'), macPol.RouteCtrl('v'))
	}
}

func sendKeyInputs(e *Engine, buf *memBuf, inputs ...KeyInput) Result {
	var last Result
	for _, ev := range inputs {
		last = e.HandleKey(ev, buf)
		if !last.Consumed && buf != nil && (e.Mode() == ModeInsert || e.Mode() == ModeReplace) {
			switch {
			case ev.Special == KeyBackspace:
				off := buf.CursorOffset()
				if off > 0 {
					_, sz := utf8.DecodeLastRuneInString(buf.Text()[:off])
					if sz > 0 {
						buf.ReplaceRange(off-sz, off, "")
						buf.SetCursorOffset(off - sz)
					}
				}
			case ev.Special == KeyEnter:
				off := buf.CursorOffset()
				buf.ReplaceRange(off, off, "\n")
				buf.SetCursorOffset(off + 1)
			case ev.Special == KeyTab:
				off := buf.CursorOffset()
				buf.ReplaceRange(off, off, "\t")
				buf.SetCursorOffset(off + 1)
			case ev.Rune != 0 && !ev.Ctrl && !ev.Alt && !ev.Cmd:
				s := string(ev.Rune)
				off := buf.CursorOffset()
				buf.ReplaceRange(off, off, s)
				buf.SetCursorOffset(off + len(s))
			}
		}
	}
	return last
}

func TestModeStringAndCursorShape(t *testing.T) {
	tests := []struct {
		mode      Mode
		wantStr   string
		wantShape CursorShape
	}{
		{ModeNormal, "NORMAL", CursorBlock},
		{ModeInsert, "INSERT", CursorBar},
		{ModeReplace, "REPLACE", CursorUnderline},
		{ModeVisualChar, "VISUAL", CursorBlock},
		{ModeVisualLine, "V-LINE", CursorBlock},
		{ModeVisualBlock, "V-BLOCK", CursorBlock},
		{ModeOperatorPending, "OP-PENDING", CursorUnderline},
		{ModeCommandLine, "COMMAND", CursorBlock},
		{Mode(255), "NORMAL", CursorBlock},
	}

	e := NewEngine(true, "darwin", nil)
	for _, tc := range tests {
		t.Run(tc.wantStr, func(t *testing.T) {
			if got := tc.mode.String(); got != tc.wantStr {
				t.Errorf("Mode(%d).String() = %q, want %q", tc.mode, got, tc.wantStr)
			}
			e.mode = tc.mode
			if got := e.CursorShapeForMode(); got != tc.wantShape {
				t.Errorf("CursorShapeForMode(%v) = %v, want %v", tc.mode, got, tc.wantShape)
			}
		})
	}
}

func TestEngineConfigAndInspection(t *testing.T) {
	t.Run("nil engine Enabled is false", func(t *testing.T) {
		var nilEng *Engine
		if nilEng.Enabled() {
			t.Fatal("expected nil engine Enabled() == false")
		}
	})

	t.Run("SetEnabled toggles and resets transient state on disable", func(t *testing.T) {
		e := NewEngine(true, "darwin", nil)
		buf := newMemBuf("/tmp/cfg.txt", "hello world")

		// No-op when setting same state.
		e.SetEnabled(true)
		if !e.Enabled() {
			t.Fatal("expected enabled")
		}

		// Start macro recording and enter OperatorPending with count and register.
		sendKeys(e, buf, `qa"b2d`)
		if e.RecordingRegister() != 'a' {
			t.Fatalf("RecordingRegister() = %q, want 'a'", e.RecordingRegister())
		}
		if e.Mode() != ModeOperatorPending {
			t.Fatalf("Mode() = %v, want ModeOperatorPending", e.Mode())
		}

		// Disabling must reset mode, pending, and macro recording.
		e.SetEnabled(false)
		if e.Enabled() || e.Mode() != ModeNormal || e.RecordingRegister() != 0 {
			t.Fatalf("disable did not reset state: enabled=%v mode=%v rec=%q", e.Enabled(), e.Mode(), e.RecordingRegister())
		}
		// Re-enabling starts clean.
		e.SetEnabled(true)
		if !e.Enabled() || e.Mode() != ModeNormal {
			t.Fatalf("re-enable state unexpected: enabled=%v mode=%v", e.Enabled(), e.Mode())
		}
	})

	t.Run("SetPolicy dynamically updates Ctrl routing", func(t *testing.T) {
		e := NewEngine(true, "windows", nil)
		buf := newMemBuf("/tmp/pol.txt", "abcdef")
		res := e.HandleKey(KeyInput{Rune: 'v', Ctrl: true}, buf)
		if res.Consumed || e.Mode() != ModeNormal {
			t.Fatalf("windows Ctrl+V should pass to editor: res=%+v", res)
		}

		e.SetPolicy("darwin", nil)
		res = e.HandleKey(KeyInput{Rune: 'v', Ctrl: true}, buf)
		if !res.Consumed || e.Mode() != ModeVisualBlock {
			t.Fatalf("darwin Ctrl+V should enter VisualBlock: res=%+v mode=%v", res, e.Mode())
		}

		e.SetPolicy("darwin", map[string]string{"ctrl+v": "editor"})
		e.HandleKey(KeyInput{Special: KeyEscape}, buf)
		res = e.HandleKey(KeyInput{Rune: 'v', Ctrl: true}, buf)
		if res.Consumed || e.Mode() != ModeNormal {
			t.Fatalf("overridden Ctrl+V should pass to editor: res=%+v", res)
		}
	})

	t.Run("CommandLineText and Register inspection", func(t *testing.T) {
		e := NewEngine(true, "linux", nil)
		buf := newMemBuf("/tmp/inspect.txt", "hello world\n")

		if got := e.CommandLineText(); got != "" {
			t.Fatalf("CommandLineText in Normal = %q, want empty", got)
		}
		sendKeys(e, buf, ":w")
		if got := e.CommandLineText(); got != ":w" {
			t.Fatalf("CommandLineText in : = %q, want :w", got)
		}
		sendKeyInputs(e, buf, KeyInput{Special: KeyEscape})
		if got := e.CommandLineText(); got != "" {
			t.Fatalf("CommandLineText after Escape = %q, want empty", got)
		}

		sendKeys(e, buf, "/hel")
		if got := e.CommandLineText(); got != "/hel" {
			t.Fatalf("CommandLineText in / = %q, want /hel", got)
		}
		sendKeyInputs(e, buf, KeyInput{Special: KeyEscape})

		// Empty register name maps to unnamed register `"`.
		sendKeys(e, buf, "yy")
		if got := e.Register(""); got != "hello world\n" {
			t.Fatalf("Register(\"\") = %q, want %q", got, "hello world\n")
		}
		if got := e.Register(`"`); got != "hello world\n" {
			t.Fatalf("Register(`\"`) = %q, want %q", got, "hello world\n")
		}
		if got := e.Register("z"); got != "" {
			t.Fatalf("Register(\"z\") = %q, want empty", got)
		}
	})

	t.Run("SnapshotState and RestoreState", func(t *testing.T) {
		e := NewEngine(true, "linux", nil)
		buf := newMemBuf("/tmp/snap.txt", "line1\nline2\n")
		sendKeys(e, buf, `"ayy`)
		sendKeys(e, buf, "jmA")
		sendKeys(e, buf, ":w\n")
		sendKeys(e, buf, "/line2\n")

		snap := e.SnapshotState()
		if snap.Registers["a"] != "line1\n" {
			t.Fatalf("snapshot register a = %q", snap.Registers["a"])
		}
		if snap.GlobalMarks["A"].Path != "/tmp/snap.txt" || snap.GlobalMarks["A"].Line != 1 {
			t.Fatalf("snapshot mark A = %+v", snap.GlobalMarks["A"])
		}
		if len(snap.CmdHistory) != 1 || snap.CmdHistory[0] != "w" {
			t.Fatalf("snapshot cmdHistory = %v", snap.CmdHistory)
		}
		if len(snap.FindHistory) != 1 || snap.FindHistory[0] != "line2" {
			t.Fatalf("snapshot findHistory = %v", snap.FindHistory)
		}

		// Mutating snapshot must not affect original engine.
		snap.Registers["a"] = "mutated"
		if e.Register("a") != "line1\n" {
			t.Fatalf("mutating snapshot affected engine: %q", e.Register("a"))
		}

		// Restore nil is a no-op.
		e2 := NewEngine(true, "linux", nil)
		e2.RestoreState(nil)
		if e2.Register("a") != "" {
			t.Fatalf("RestoreState(nil) mutated registers")
		}

		// Restore empty state preserves empty initialized maps.
		e2.RestoreState(&config.ModalPersistedState{})
		if e2.Register("a") != "" {
			t.Fatalf("RestoreState(empty) unexpected register: %q", e2.Register("a"))
		}

		// Restore populated state clones maps and slices.
		snap2 := e.SnapshotState()
		e2.RestoreState(&snap2)
		if e2.Register("a") != "line1\n" {
			t.Fatalf("restored register a = %q", e2.Register("a"))
		}
		snap3 := e2.SnapshotState()
		if len(snap3.CmdHistory) != 1 || len(snap3.FindHistory) != 1 || snap3.GlobalMarks["A"].Line != 1 {
			t.Fatalf("restored state mismatch: %+v", snap3)
		}
	})

	t.Run("HandleKey Cmd bypass and unmapped PhysicalHID fallback", func(t *testing.T) {
		e := NewEngine(true, "darwin", nil)
		buf := newMemBuf("/tmp/cmdkey.txt", "abc\ndef\n")

		// Cmd shortcuts always bypass modal engine.
		res := e.HandleKey(KeyInput{Rune: 's', Cmd: true}, buf)
		if res.Consumed || buf.Text() != "abc\ndef\n" {
			t.Fatalf("Cmd+s should bypass: res=%+v text=%q", res, buf.Text())
		}

		// Non-ASCII rune with unmapped HID falls back to original rune without panic.
		res = e.HandleKey(KeyInput{Rune: '中', PhysicalHID: 0xFFFF}, buf)
		if !res.Consumed || buf.CursorOffset() != 0 {
			t.Fatalf("unmapped HID fallback unexpected: res=%+v cur=%d", res, buf.CursorOffset())
		}

		// Shifted PhysicalHID (0x0A = 'g', Shift -> 'G') jumps to last line.
		res = e.HandleKey(KeyInput{Rune: 'п', PhysicalHID: 0x0A, Shift: true}, buf)
		if !res.Consumed || buf.PosOf(buf.CursorOffset()).Line != 2 {
			t.Fatalf("shifted HID 'G' failed: pos=%+v res=%+v", buf.PosOf(buf.CursorOffset()), res)
		}
	})

	t.Run("HandleKey with nil BufferAdapter across modes", func(t *testing.T) {
		e := NewEngine(true, "darwin", nil)
		// Normal mode commands with nil buf must not panic.
		for _, ev := range []KeyInput{
			{Rune: 'x'}, {Rune: 'X'}, {Rune: 'p'}, {Rune: 'P'}, {Rune: 'J'},
			{Rune: 'n'}, {Rune: 'N'}, {Rune: '.'}, {Rune: 'i'}, {Rune: 'v'},
			{Rune: 'V'}, {Rune: 'v', Ctrl: true}, {Rune: 'd', Ctrl: true},
			{Rune: 'd'}, {Rune: 'd'}, // doubled operator with nil buf
			{Rune: 'd'}, {Rune: 'w'}, // operator + motion with nil buf
			{Rune: 'd'}, {Rune: 'i'}, {Rune: 'w'}, // operator + textobj with nil buf
			{Rune: 'm'}, {Rune: 'a'}, // mark with nil buf
			{Rune: '\''}, {Rune: 'a'}, // jump mark with nil buf
			{Rune: 'r'}, {Rune: 'z'}, // replace char with nil buf
			{Rune: 'g'}, {Rune: 'g'}, // gg with nil buf
			{Rune: 'f'}, {Rune: 'a'}, // find char with nil buf
			{Rune: 'j'}, // motion with nil buf
		} {
			_ = e.HandleKey(ev, nil)
		}
		if e.Mode() != ModeNormal {
			t.Fatalf("expected ModeNormal after nil buf commands, got %v", e.Mode())
		}
	})
}

func TestExCommandsMarksAndSubstitutions(t *testing.T) {
	e := NewEngine(true, "linux", nil)
	buf := newMemBuf("/tmp/ex.txt", "foo one\nfoo two\n")

	// Cross-file global mark
	sendKeys(e, buf, "jmA")
	other := newMemBuf("/tmp/other.txt", "hello\n")
	res := sendKeys(e, other, "'A")
	if res.OpenMark == nil || res.OpenMark.Path != "/tmp/ex.txt" || res.OpenMark.Line != 1 {
		t.Fatalf("expected OpenMark to /tmp/ex.txt line 1, got %+v", res.OpenMark)
	}

	// :%s substitution & :q!
	sendKeys(e, buf, ":%s/foo/bar/g\n")
	if buf.Text() != "bar one\nbar two\n" {
		t.Fatalf("after :%%s = %q", buf.Text())
	}
	qres := sendKeys(e, buf, ":wq\n")
	if qres.ExAction.Type != ExSaveAndQuit {
		t.Fatalf("expected ExSaveAndQuit, got %+v", qres.ExAction)
	}
}

func TestStoreSharedAcrossSessionsWithIsolatedTransientState(t *testing.T) {
	store := NewStore(true, "darwin", nil)
	s1 := store.NewSession()
	s2 := store.NewSession()

	bufA := newMemBuf("/tmp/a.txt", "alpha beta gamma\nsecond line\n")
	bufB := newMemBuf("/tmp/b.txt", "one two three\nfour five\n")

	// Enter Visual mode with a large anchor in session 1.
	sendKeys(s1, bufA, "$v")
	if s1.Mode() != ModeVisualChar {
		t.Fatalf("s1 mode = %v, want ModeVisualChar", s1.Mode())
	}
	if s2.Mode() != ModeNormal {
		t.Fatalf("s2 mode = %v, want ModeNormal (must not inherit s1 mode)", s2.Mode())
	}

	// Pressing 'd' in s2 enters OperatorPending rather than deleting with s1's visualAnchor.
	sendKeys(s2, bufB, "d")
	if s2.Mode() != ModeOperatorPending {
		t.Fatalf("s2 mode after d = %v, want ModeOperatorPending", s2.Mode())
	}
	if bufB.Text() != "one two three\nfour five\n" {
		t.Fatalf("bufB mutated unexpectedly: %q", bufB.Text())
	}
	if s1.Mode() != ModeVisualChar {
		t.Fatalf("s1 mode altered by s2: %v", s1.Mode())
	}

	// Resetting s1 clears only s1's transient state.
	s1.Reset()
	if s1.Mode() != ModeNormal || s1.visualAnchor != 0 {
		t.Fatalf("s1 not reset: mode=%v anchor=%d", s1.Mode(), s1.visualAnchor)
	}
	if s2.Mode() != ModeOperatorPending {
		t.Fatalf("s2 affected by s1.Reset(): mode=%v", s2.Mode())
	}
	s2.Reset()

	// Yank in s1 and paste in s2 via shared Store registers.
	sendKeys(s1, bufA, `0"ayy`)
	if store.Register("a") != "alpha beta gamma\n" {
		t.Fatalf("shared register a = %q", store.Register("a"))
	}
	sendKeys(s2, bufB, `0"ap`)
	if !strings.Contains(bufB.Text(), "alpha beta gamma\n") {
		t.Fatalf("s2 failed to paste shared register a: %q", bufB.Text())
	}

	// SnapshotState / RestoreState work directly on Store.
	sendKeys(s1, bufA, "mA")
	snap := store.SnapshotState()
	restored := NewStore(true, "darwin", nil)
	restored.RestoreState(&snap)
	if restored.Register("a") != "alpha beta gamma\n" || restored.SnapshotState().GlobalMarks["A"].Path != "/tmp/a.txt" {
		t.Fatalf("restored store mismatch: reg=%q marks=%+v", restored.Register("a"), restored.SnapshotState().GlobalMarks)
	}

	// Disabling store aborts active macro recording cleanly.
	sendKeys(s1, bufA, "qa")
	if store.RecordingRegister() != 'a' {
		t.Fatalf("RecordingRegister() = %q, want 'a'", store.RecordingRegister())
	}
	store.SetEnabled(false)
	if store.RecordingRegister() != 0 || s1.Enabled() || s2.Enabled() {
		t.Fatalf("disabling store did not abort recording/disable sessions: rec=%q s1=%v s2=%v", store.RecordingRegister(), s1.Enabled(), s2.Enabled())
	}
}
