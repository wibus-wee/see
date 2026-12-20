package modal

import (
	"errors"
	"testing"
)

func TestEnterInsertModes(t *testing.T) {
	tests := []struct {
		name        string
		initial     string
		startOff    int
		keys        string
		wantMode    Mode
		wantText    string
		wantCursor  int
		wantChanged bool
	}{
		{"i inserts at cursor", "hello", 2, "i", ModeInsert, "hello", 2, false},
		{"I jumps to first non-blank", "  hello", 5, "I", ModeInsert, "  hello", 2, false},
		{"a advances one ascii rune", "hello", 1, "a", ModeInsert, "hello", 2, false},
		{"a advances one utf8 rune", "a你b", 1, "a", ModeInsert, "a你b", 4, false},
		{"a on empty line stays at 0", "", 0, "a", ModeInsert, "", 0, false},
		{"A jumps to end of line", "hello\nworld", 1, "A", ModeInsert, "hello\nworld", 5, false},
		{"o opens line below", "hello\nworld", 1, "o", ModeInsert, "hello\n\nworld", 6, true},
		{"O opens line above", "hello\nworld", 8, "O", ModeInsert, "hello\n\nworld", 6, true},
		{"R enters replace mode", "hello", 1, "R", ModeReplace, "hello", 1, false},
		{"s substitutes one char", "hello", 1, "s", ModeInsert, "hllo", 1, true},
		{"2s substitutes two chars", "hello", 1, "2s", ModeInsert, "hlo", 1, true},
		{"s on empty line does not change", "", 0, "s", ModeInsert, "", 0, false},
		{"S clears entire line", "hello\nworld", 3, "S", ModeInsert, "\nworld", 0, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEngine(true, "linux", nil)
			buf := newMemBuf("/tmp/ins.txt", tc.initial)
			buf.SetCursorOffset(tc.startOff)
			res := sendKeys(e, buf, tc.keys)
			if e.Mode() != tc.wantMode || buf.Text() != tc.wantText || buf.CursorOffset() != tc.wantCursor || res.Changed != tc.wantChanged {
				t.Errorf("keys %q -> mode=%v text=%q cur=%d chg=%v, want mode=%v text=%q cur=%d chg=%v",
					tc.keys, e.Mode(), buf.Text(), buf.CursorOffset(), res.Changed,
					tc.wantMode, tc.wantText, tc.wantCursor, tc.wantChanged)
			}
		})
	}
}

func TestHandleInsertOrReplaceAndReplayInsert(t *testing.T) {
	t.Run("replace mode overwrites utf8, appends at EOL, exits with Ctrl+[", func(t *testing.T) {
		e := NewEngine(true, "linux", nil)
		buf := newMemBuf("/tmp/rep.txt", "a你")
		sendKeyInputs(e, buf,
			KeyInput{Rune: 'R'},
			KeyInput{Rune: 'X'},
			KeyInput{Rune: 'Y'},
			KeyInput{Rune: 'Z'}, // past EOL appends
			KeyInput{Rune: '[', Ctrl: true},
		)
		if e.Mode() != ModeNormal {
			t.Fatalf("expected ModeNormal, got %v", e.Mode())
		}
		if buf.Text() != "XYZ" {
			t.Fatalf("text = %q, want %q", buf.Text(), "XYZ")
		}
		// Exiting insert/replace steps cursor left by 1 when Col > 0.
		if buf.CursorOffset() != 2 {
			t.Fatalf("cursor = %d, want 2", buf.CursorOffset())
		}
	})

	t.Run("applyReplayInsert covers all branches", func(t *testing.T) {
		e := NewEngine(true, "linux", nil)
		// nil buffer returns false
		if e.applyReplayInsert(KeyInput{Rune: 'a'}, nil) {
			t.Fatal("expected false for nil buffer")
		}

		buf := newMemBuf("/tmp/replay.txt", "a你b")
		e.mode = ModeInsert
		buf.SetCursorOffset(4) // after "a你"

		// Backspace deletes multi-byte rune '你'
		if !e.applyReplayInsert(KeyInput{Special: KeyBackspace}, buf) || buf.Text() != "ab" || buf.CursorOffset() != 1 {
			t.Fatalf("backspace utf8 failed: text=%q cur=%d", buf.Text(), buf.CursorOffset())
		}
		// Backspace at offset 0 is safe no-op
		buf.SetCursorOffset(0)
		if !e.applyReplayInsert(KeyInput{Special: KeyBackspace}, buf) || buf.Text() != "ab" {
			t.Fatalf("backspace at 0 failed: text=%q", buf.Text())
		}
		// Enter inserts newline
		if !e.applyReplayInsert(KeyInput{Special: KeyEnter}, buf) || buf.Text() != "\nab" {
			t.Fatalf("enter failed: text=%q", buf.Text())
		}
		// Normal insert rune
		if !e.applyReplayInsert(KeyInput{Rune: 'x'}, buf) || buf.Text() != "\nxab" {
			t.Fatalf("insert rune failed: text=%q", buf.Text())
		}
		// Replace mode overwrites rune in line and appends at EOL
		e.mode = ModeReplace
		if !e.applyReplayInsert(KeyInput{Rune: 'Y'}, buf) || buf.Text() != "\nxYb" {
			t.Fatalf("replace in line failed: text=%q", buf.Text())
		}
		buf.SetCursorOffset(len(buf.Text()))
		if !e.applyReplayInsert(KeyInput{Rune: 'Z'}, buf) || buf.Text() != "\nxYbZ" {
			t.Fatalf("replace at EOL failed: text=%q", buf.Text())
		}
		// Ignored key (Ctrl+a) returns false
		if e.applyReplayInsert(KeyInput{Rune: 'a', Ctrl: true}, buf) {
			t.Fatal("expected false for Ctrl+a")
		}
		// Escape returns true and sets ModeNormal
		if !e.applyReplayInsert(KeyInput{Special: KeyEscape}, buf) || e.Mode() != ModeNormal {
			t.Fatalf("escape failed: mode=%v", e.Mode())
		}
	})

	t.Run("dot repeat with insert, backspace, enter, and count", func(t *testing.T) {
		e := NewEngine(true, "linux", nil)
		buf := newMemBuf("/tmp/dot.txt", "hello")
		sendKeyInputs(e, buf,
			KeyInput{Rune: 'A'},
			KeyInput{Rune: '!'},
			KeyInput{Rune: 'x'},
			KeyInput{Special: KeyBackspace},
			KeyInput{Special: KeyEscape},
		)
		if buf.Text() != "hello!" {
			t.Fatalf("after A!x<BS><Esc>: %q", buf.Text())
		}
		res := sendKeys(e, buf, ".")
		if !res.Changed || buf.Text() != "hello!!" {
			t.Fatalf("after dot repeat: changed=%v text=%q", res.Changed, buf.Text())
		}
		// Dot repeat with count on `x`
		buf.SetCursorOffset(0)
		sendKeys(e, buf, "x")
		sendKeys(e, buf, "2.")
		if buf.Text() != "lo!!" {
			t.Fatalf("after 2. on x: %q", buf.Text())
		}
	})
}

func TestSingleCharEditsAndIndentJoinPaste(t *testing.T) {
	t.Run("x, X, and r", func(t *testing.T) {
		tests := []struct {
			name     string
			initial  string
			startOff int
			keys     string
			wantText string
			wantCur  int
			wantReg  string
		}{
			{"x deletes char", "abc", 1, "x", "ac", 1, "b"},
			{"3x clamps at newline", "ab\ncd", 0, "3x", "\ncd", 0, "ab"},
			{"x utf8", "a你b", 1, "x", "ab", 1, "你"},
			{"X deletes before cursor", "abc", 2, "X", "ac", 1, "b"},
			{"X at col 0 no-op", "abc", 0, "X", "abc", 0, ""},
			{"2X utf8", "a你好b", 7, "2X", "ab", 1, "你好"},
			{"r replaces ascii", "abc", 1, "rz", "azc", 1, ""},
			{"r replaces utf8", "a你b", 1, "rZ", "aZb", 1, ""},
			{"r at EOL no-op", "ab", 2, "rz", "ab", 2, ""},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				e := NewEngine(true, "linux", nil)
				buf := newMemBuf("/tmp/xxr.txt", tc.initial)
				buf.SetCursorOffset(tc.startOff)
				sendKeys(e, buf, tc.keys)
				if buf.Text() != tc.wantText || buf.CursorOffset() != tc.wantCur {
					t.Errorf("keys %q -> text=%q cur=%d, want text=%q cur=%d",
						tc.keys, buf.Text(), buf.CursorOffset(), tc.wantText, tc.wantCur)
				}
				if tc.wantReg != "" && e.Register("") != tc.wantReg {
					t.Errorf("register = %q, want %q", e.Register(""), tc.wantReg)
				}
			})
		}
	})

	t.Run("indentLines >> and << with tabs and spaces", func(t *testing.T) {
		tests := []struct {
			name     string
			initial  string
			keys     string
			wantText string
		}{
			{"indent single line", "a\nb", ">>", "\ta\nb"},
			{"indent 2 lines", "a\nb\nc", "2>>", "\ta\n\tb\nc"},
			{"outdent tab", "\ta\nb", "<<", "a\nb"},
			{"outdent 2 spaces", "  a", "<<", "a"},
			{"outdent 4 spaces", "    a", "<<", "a"},
			{"outdent 6 spaces trims 4", "      a", "<<", "  a"},
			{"outdent 1 space leaves untouched", " a", "<<", " a"},
			{"outdent 0 spaces leaves untouched", "a", "<<", "a"},
			{"== operator is consumed without text corruption", "a\nb", "==", "a\nb"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				e := NewEngine(true, "linux", nil)
				buf := newMemBuf("/tmp/ind.txt", tc.initial)
				sendKeys(e, buf, tc.keys)
				if buf.Text() != tc.wantText {
					t.Errorf("keys %q -> %q, want %q", tc.keys, buf.Text(), tc.wantText)
				}
			})
		}
	})

	t.Run("paste charwise and linewise before/after and at EOF", func(t *testing.T) {
		tests := []struct {
			name     string
			initial  string
			startOff int
			regName  string
			regVal   string
			keys     string
			wantText string
			wantChg  bool
		}{
			{"empty register no-op", "abc", 1, `"`, "", "p", "abc", false},
			{"charwise p after ascii", "abc", 1, `"`, "XY", "p", "abXYc", true},
			{"charwise p after utf8", "a你b", 1, `"`, "X", "p", "a你Xb", true},
			{"charwise p at EOL", "ab", 2, `"`, "X", "p", "abX", true},
			{"charwise P before", "abc", 1, `"`, "XY", "P", "aXYbc", true},
			{"named register paste", "abc", 0, "a", "ZZ", `"ap`, "aZZbc", true},
			{"linewise p middle line", "one\ntwo", 0, `"`, "INS\n", "p", "one\nINS\ntwo", true},
			{"linewise p at EOF without trailing newline", "one\ntwo", 4, `"`, "INS\n", "p", "one\ntwo\nINS", true},
			{"linewise P before line", "one\ntwo", 4, `"`, "INS\n", "P", "one\nINS\ntwo", true},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				e := NewEngine(true, "linux", nil)
				e.registers[tc.regName] = tc.regVal
				buf := newMemBuf("/tmp/paste.txt", tc.initial)
				buf.SetCursorOffset(tc.startOff)
				res := sendKeys(e, buf, tc.keys)
				if buf.Text() != tc.wantText || res.Changed != tc.wantChg {
					t.Errorf("keys %q -> text=%q chg=%v, want text=%q chg=%v",
						tc.keys, buf.Text(), res.Changed, tc.wantText, tc.wantChg)
				}
			})
		}
	})

	t.Run("joinLines J", func(t *testing.T) {
		tests := []struct {
			name     string
			initial  string
			startOff int
			wantText string
			wantCur  int
			wantChg  bool
		}{
			{"joins and trims leading spaces/tabs", "hello\n  \tworld\nend", 0, "hello world\nend", 5, true},
			{"joins without leading whitespace", "hello\nworld", 0, "hello world", 5, true},
			{"last line no-op", "hello\nworld", 6, "hello\nworld", 6, false},
			{"single line no-op", "only", 0, "only", 0, false},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				e := NewEngine(true, "linux", nil)
				buf := newMemBuf("/tmp/join.txt", tc.initial)
				buf.SetCursorOffset(tc.startOff)
				res := sendKeys(e, buf, "J")
				if buf.Text() != tc.wantText || buf.CursorOffset() != tc.wantCur || res.Changed != tc.wantChg {
					t.Errorf("J -> text=%q cur=%d chg=%v, want text=%q cur=%d chg=%v",
						buf.Text(), buf.CursorOffset(), res.Changed, tc.wantText, tc.wantCur, tc.wantChg)
				}
			})
		}
	})
}

func TestLineRangeOperatorsAndRegisters(t *testing.T) {
	t.Run("dd, cc, yy edge cases", func(t *testing.T) {
		// Delete last line without trailing newline trims preceding newline.
		e := NewEngine(true, "linux", nil)
		buf := newMemBuf("/tmp/lro.txt", "one\ntwo")
		buf.SetCursorOffset(4)
		sendKeys(e, buf, "dd")
		if buf.Text() != "one" {
			t.Fatalf("dd on last line: %q, want %q", buf.Text(), "one")
		}

		// cc clears line and enters insert mode.
		buf2 := newMemBuf("/tmp/lro2.txt", "one\ntwo\nthree")
		buf2.SetCursorOffset(4)
		sendKeys(e, buf2, "cc")
		if buf2.Text() != "one\n\nthree" || e.Mode() != ModeInsert {
			t.Fatalf("cc -> text=%q mode=%v", buf2.Text(), e.Mode())
		}

		// Guard checks on applyByteRangeOperator out of bounds.
		e.applyByteRangeOperator('d', buf2, 5, 2)
		e.applyByteRangeOperator('d', buf2, -1, 2)
		e.applyByteRangeOperator('d', buf2, 0, 999)
	})

	t.Run("numbered delete registers 1..9 shift and uppercase append", func(t *testing.T) {
		e := NewEngine(true, "linux", nil)
		buf := newMemBuf("/tmp/regs.txt", "L1\nL2\nL3\nL4\nL5\nL6\nL7\nL8\nL9\nL10\n")

		// Delete 10 lines one by one; register "1 gets newest, "9 gets 2nd line.
		for i := 0; i < 10; i++ {
			sendKeys(e, buf, "dd")
		}
		if e.Register("1") != "L10\n" || e.Register("2") != "L9\n" || e.Register("9") != "L2\n" {
			t.Fatalf("numbered registers: 1=%q 2=%q 9=%q", e.Register("1"), e.Register("2"), e.Register("9"))
		}

		// Uppercase named register appends to lowercase register.
		buf2 := newMemBuf("/tmp/regs2.txt", "first\nsecond\nthird\n")
		sendKeys(e, buf2, `"ayy`)
		sendKeys(e, buf2, `j"Ayy`)
		if e.Register("a") != "first\nsecond\n" {
			t.Fatalf("uppercase yank append register a = %q", e.Register("a"))
		}
		// Clipboard register "+" also updates unnamed `"` and `"0`.
		sendKeys(e, buf2, `j"+yy`)
		if e.Register("+") != "third\n" || e.Register("0") != "third\n" || e.Register("") != "third\n" {
			t.Fatalf("clipboard yank registers: +=%q 0=%q \"=%q", e.Register("+"), e.Register("0"), e.Register(""))
		}
		// Named register delete with uppercase appends too.
		buf3 := newMemBuf("/tmp/regs3.txt", "alpha\nbeta\n")
		sendKeys(e, buf3, `"bdd`)
		sendKeys(e, buf3, `"Bdd`)
		if e.Register("b") != "alpha\nbeta\n" {
			t.Fatalf("uppercase delete append register b = %q", e.Register("b"))
		}
	})
}

func TestMacrosMarksUndoCtrlScrollAndArrows(t *testing.T) {
	t.Run("macros with insert, @@ repeat, count, and step limit", func(t *testing.T) {
		e := NewEngine(true, "linux", nil)
		buf := newMemBuf("/tmp/mac.txt", "a\nb\nc\n")

		// Record macro 'a': append '!' and move down.
		sendKeyInputs(e, buf,
			KeyInput{Rune: 'q'}, KeyInput{Rune: 'a'},
			KeyInput{Rune: 'A'}, KeyInput{Rune: '!'}, KeyInput{Special: KeyEscape}, KeyInput{Rune: 'j'},
			KeyInput{Rune: 'q'},
		)
		if buf.Text() != "a!\nb\nc\n" {
			t.Fatalf("after recording: %q", buf.Text())
		}
		// Play @a then @@
		sendKeys(e, buf, "@a@@")
		if buf.Text() != "a!\nb!\nc!\n" {
			t.Fatalf("after @a@@: %q", buf.Text())
		}

		// Empty macro and invalid macro register are safe no-ops.
		res := sendKeys(e, buf, "@z")
		if res.Error != nil {
			t.Fatalf("empty macro @z errored: %v", res.Error)
		}
		res = sendKeys(e, buf, "@1")
		if res.Error != nil {
			t.Fatalf("invalid macro @1 errored: %v", res.Error)
		}

		// Step budget exceeded when macro execution exceeds MaxMacroSteps.
		longSeq := make([]KeyInput, MaxMacroSteps+1)
		for i := range longSeq {
			longSeq[i] = KeyInput{Rune: '0'}
		}
		e.macros['b'] = longSeq
		res = sendKeys(e, buf, "@b")
		if !errors.Is(res.Error, ErrMacroBudgetExceeded) {
			t.Fatalf("expected ErrMacroBudgetExceeded for step limit, got %+v", res)
		}
	})

	t.Run("local marks and same-file global marks", func(t *testing.T) {
		e := NewEngine(true, "linux", nil)
		buf := newMemBuf("/tmp/marks.txt", "line0\nline1\nline2\n")
		sendKeys(e, buf, "jllmajlmA")
		buf.SetCursorOffset(0)

		sendKeys(e, buf, "'a")
		if pos := buf.PosOf(buf.CursorOffset()); pos.Line != 1 || pos.Col != 2 {
			t.Fatalf("'a pos=%+v, want {1 2}", pos)
		}
		res := sendKeys(e, buf, "`A")
		if res.OpenMark != nil {
			t.Fatalf("same-file global mark should not emit OpenMark: %+v", res.OpenMark)
		}
		if pos := buf.PosOf(buf.CursorOffset()); pos.Line != 2 || pos.Col != 3 {
			t.Fatalf("`A pos=%+v, want {2 3}", pos)
		}
	})

	t.Run("undo, redo, ctrl scroll, arrow keys, and escape in normal", func(t *testing.T) {
		e := NewEngine(true, "darwin", nil)
		var text string
		for i := 0; i < 30; i++ {
			text += "  line\n"
		}
		buf := newMemBuf("/tmp/nav.txt", text)

		if res := sendKeys(e, buf, "u"); !res.Undo {
			t.Fatalf("expected Undo=true, got %+v", res)
		}
		if res := e.HandleKey(KeyInput{Rune: 'r', Ctrl: true}, buf); !res.Redo {
			t.Fatalf("expected Redo=true, got %+v", res)
		}

		// Ctrl+D (+10), Ctrl+F (+20 -> clamp), Ctrl+U (-10), Ctrl+B (-20)
		e.HandleKey(KeyInput{Rune: 'd', Ctrl: true}, buf)
		if buf.PosOf(buf.CursorOffset()).Line != 10 {
			t.Fatalf("Ctrl+D line=%d, want 10", buf.PosOf(buf.CursorOffset()).Line)
		}
		e.HandleKey(KeyInput{Rune: 'f', Ctrl: true}, buf)
		if buf.PosOf(buf.CursorOffset()).Line != 30 {
			t.Fatalf("Ctrl+F line=%d, want 30", buf.PosOf(buf.CursorOffset()).Line)
		}
		e.HandleKey(KeyInput{Rune: 'u', Ctrl: true}, buf)
		if buf.PosOf(buf.CursorOffset()).Line != 20 {
			t.Fatalf("Ctrl+U line=%d, want 20", buf.PosOf(buf.CursorOffset()).Line)
		}
		e.HandleKey(KeyInput{Rune: 'b', Ctrl: true}, buf)
		if buf.PosOf(buf.CursorOffset()).Line != 0 {
			t.Fatalf("Ctrl+B line=%d, want 0", buf.PosOf(buf.CursorOffset()).Line)
		}

		// Arrow keys move like h/j/k/l.
		sendKeyInputs(e, buf,
			KeyInput{Special: KeyDown},
			KeyInput{Special: KeyRight},
			KeyInput{Special: KeyLeft},
			KeyInput{Special: KeyUp},
		)
		if buf.PosOf(buf.CursorOffset()).Line != 0 {
			t.Fatalf("after arrow roundtrip pos=%+v", buf.PosOf(buf.CursorOffset()))
		}

		// Escape cancels operator-pending mode.
		sendKeys(e, buf, "d")
		if e.Mode() != ModeOperatorPending {
			t.Fatalf("expected ModeOperatorPending, got %v", e.Mode())
		}
		res := e.HandleKey(KeyInput{Special: KeyEscape}, buf)
		if !res.Consumed || e.Mode() != ModeNormal {
			t.Fatalf("Escape in op-pending failed: %+v", res)
		}
	})
}
