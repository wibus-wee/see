package modal

import (
	"testing"
)

func TestLowLevelMotionHelpers(t *testing.T) {
	t.Run("firstNonBlankOffset", func(t *testing.T) {
		buf := newMemBuf("/tmp/fnb.txt", "   abc\n\t\txyz\n   \n\nplain")
		tests := []struct {
			name string
			line int
			want int
		}{
			{"negative line", -1, 0},
			{"past end line", 99, 0},
			{"leading spaces", 0, 3},
			{"leading tabs", 1, buf.LineStartOffset(1) + 2},
			{"all spaces", 2, buf.LineStartOffset(2) + 3},
			{"empty line", 3, buf.LineStartOffset(3)},
			{"no leading whitespace", 4, buf.LineStartOffset(4)},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := firstNonBlankOffset(buf, tc.line); got != tc.want {
					t.Errorf("firstNonBlankOffset(%d) = %d, want %d", tc.line, got, tc.want)
				}
			})
		}
	})

	t.Run("advanceBytes", func(t *testing.T) {
		tests := []struct {
			name         string
			text         string
			off          int
			cnt          int
			allowNewline bool
			want         int
		}{
			{"ascii within line", "abcdef", 1, 2, false, 3},
			{"stops at newline when disallowed", "ab\ncd", 1, 5, false, 2},
			{"crosses newline when allowed", "ab\ncd", 1, 3, true, 4},
			{"utf8 runes", "a你好b", 1, 2, false, 7},
			{"count exceeds len", "ab", 0, 10, true, 2},
			{"empty string", "", 0, 3, false, 0},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := advanceBytes(tc.text, tc.off, tc.cnt, tc.allowNewline); got != tc.want {
					t.Errorf("advanceBytes(%q, %d, %d, %v) = %d, want %d", tc.text, tc.off, tc.cnt, tc.allowNewline, got, tc.want)
				}
			})
		}
	})

	t.Run("retreatBytes", func(t *testing.T) {
		tests := []struct {
			name string
			text string
			off  int
			cnt  int
			want int
		}{
			{"ascii within line", "abcdef", 4, 2, 2},
			{"stops at newline", "ab\ncdef", 5, 5, 3},
			{"utf8 runes", "a你好b", 7, 2, 1},
			{"count exceeds offset", "ab", 1, 10, 0},
			{"at zero", "ab", 0, 2, 0},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := retreatBytes(tc.text, tc.off, tc.cnt); got != tc.want {
					t.Errorf("retreatBytes(%q, %d, %d) = %d, want %d", tc.text, tc.off, tc.cnt, got, tc.want)
				}
			})
		}
	})

	t.Run("isWordChar and charClass", func(t *testing.T) {
		tests := []struct {
			r        rune
			wantWord bool
			wantCls  int
		}{
			{'a', true, 1},
			{'Z', true, 1},
			{'5', true, 1},
			{'_', true, 1},
			{'中', true, 1},
			{' ', false, 0},
			{'\t', false, 0},
			{'\n', false, 0},
			{'.', false, 2},
			{'(', false, 2},
			{'-', false, 2},
		}
		for _, tc := range tests {
			if got := isWordChar(tc.r); got != tc.wantWord {
				t.Errorf("isWordChar(%q) = %v, want %v", tc.r, got, tc.wantWord)
			}
			if got := charClass(tc.r); got != tc.wantCls {
				t.Errorf("charClass(%q) = %d, want %d", tc.r, got, tc.wantCls)
			}
		}
	})
}

func TestWordAndParagraphMotions(t *testing.T) {
	t.Run("moveWordForward", func(t *testing.T) {
		tests := []struct {
			name  string
			text  string
			off   int
			count int
			forOp bool
			want  int
		}{
			{"word to next word", "foo bar baz", 0, 1, false, 4},
			{"word count 2", "foo bar baz", 0, 2, false, 8},
			{"word to punct", "foo.bar", 0, 1, false, 3},
			{"punct to word", "foo.bar", 3, 1, false, 4},
			{"from spaces", "   foo", 0, 1, false, 3},
			{"forOp stops at newline on last count", "foo\nbar", 0, 1, true, 3},
			{"non-forOp crosses newline", "foo\nbar", 0, 1, false, 4},
			{"utf8 words", "你好 世界", 0, 1, false, 7},
			{"count exceeds buffer", "foo bar", 0, 10, false, 7},
			{"empty string", "", 0, 1, false, 0},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := moveWordForward(tc.text, tc.off, tc.count, tc.forOp); got != tc.want {
					t.Errorf("moveWordForward(%q, %d, %d, %v) = %d, want %d", tc.text, tc.off, tc.count, tc.forOp, got, tc.want)
				}
			})
		}
	})

	t.Run("moveWordEnd", func(t *testing.T) {
		tests := []struct {
			name  string
			text  string
			off   int
			count int
			want  int
		}{
			{"start to end of word", "foo bar", 0, 1, 2},
			{"from end to next word end", "foo bar", 2, 1, 6},
			{"count 2", "foo bar baz", 0, 2, 6},
			{"trailing spaces to EOF", "foo   ", 2, 1, 6},
			{"punct token", "foo...bar", 2, 1, 5},
			{"utf8 word", "你好 世界", 0, 1, 3},
			{"empty string", "", 0, 1, 0},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := moveWordEnd(tc.text, tc.off, tc.count); got != tc.want {
					t.Errorf("moveWordEnd(%q, %d, %d) = %d, want %d", tc.text, tc.off, tc.count, got, tc.want)
				}
			})
		}
	})

	t.Run("moveWordBackward", func(t *testing.T) {
		tests := []struct {
			name  string
			text  string
			off   int
			count int
			want  int
		}{
			{"from middle of word", "foo bar", 6, 1, 4},
			{"from start of second word", "foo bar", 4, 1, 0},
			{"count 2", "foo bar baz", 10, 2, 4},
			{"leading spaces to zero", "   foo", 3, 1, 0},
			{"across punct", "foo.bar", 4, 1, 3},
			{"utf8 backward", "你好 世界", 7, 1, 0},
			{"at zero", "foo", 0, 1, 0},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := moveWordBackward(tc.text, tc.off, tc.count); got != tc.want {
					t.Errorf("moveWordBackward(%q, %d, %d) = %d, want %d", tc.text, tc.off, tc.count, got, tc.want)
				}
			})
		}
	})

	t.Run("moveParagraph", func(t *testing.T) {
		text := "p1a\np1b\n\n\np2a\np2b\n\np3a"
		buf := newMemBuf("/tmp/para.txt", text)
		tests := []struct {
			name     string
			line     int
			forward  bool
			count    int
			wantLine int
		}{
			{"forward from p1a to blank", 0, true, 1, 2},
			{"forward from blank to next blank", 2, true, 1, 6},
			{"forward count 2", 0, true, 2, 6},
			{"forward past end clamps", 0, true, 10, 7},
			{"backward from p3a to blank", 7, false, 1, 6},
			{"backward from blank to prev blank", 6, false, 1, 3},
			{"backward past start clamps", 7, false, 10, 0},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				gotOff := moveParagraph(buf, tc.line, tc.forward, tc.count)
				wantOff := buf.LineStartOffset(tc.wantLine)
				if gotOff != wantOff {
					t.Errorf("moveParagraph(line=%d, fwd=%v, cnt=%d) = %d, want %d (line %d)",
						tc.line, tc.forward, tc.count, gotOff, wantOff, tc.wantLine)
				}
			})
		}
	})
}

func TestFindCharInvertAndMatchingBracket(t *testing.T) {
	t.Run("invertFindOp", func(t *testing.T) {
		tests := []struct{ in, want byte }{
			{'f', 'F'}, {'F', 'f'}, {'t', 'T'}, {'T', 't'}, {'x', 'x'},
		}
		for _, tc := range tests {
			if got := invertFindOp(tc.in); got != tc.want {
				t.Errorf("invertFindOp(%q) = %q, want %q", tc.in, got, tc.want)
			}
		}
	})

	t.Run("findCharInLine", func(t *testing.T) {
		buf := newMemBuf("/tmp/findc.txt", "ab_cd_ef_你_gh")
		tests := []struct {
			name      string
			startOff  int
			op        byte
			target    rune
			count     int
			inclusive bool
			wantOff   int
			wantOK    bool
		}{
			{"f forward", 0, 'f', '_', 1, false, 2, true},
			{"f forward count 2", 0, 'f', '_', 2, false, 5, true},
			{"f forward inclusive", 0, 'f', '_', 1, true, 3, true},
			{"t forward", 0, 't', '_', 1, false, 1, true},
			{"t forward inclusive", 0, 't', '_', 1, true, 2, true},
			{"f forward utf8", 0, 'f', '你', 1, false, 9, true},
			{"f forward not found", 0, 'f', 'z', 1, false, 0, false},
			{"F backward", 8, 'F', '_', 1, false, 5, true},
			{"F backward count 2", 8, 'F', '_', 2, false, 2, true},
			{"T backward", 8, 'T', '_', 1, false, 6, true},
			{"F backward not found", 8, 'F', 'z', 1, false, 0, false},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				buf.SetCursorOffset(tc.startOff)
				got, ok := findCharInLine(buf, tc.op, tc.target, tc.count, tc.inclusive)
				if ok != tc.wantOK || got != tc.wantOff {
					t.Errorf("findCharInLine() = (%d, %v), want (%d, %v)", got, ok, tc.wantOff, tc.wantOK)
				}
			})
		}
	})

	t.Run("findMatchingBracket", func(t *testing.T) {
		tests := []struct {
			name   string
			text   string
			off    int
			want   int
			wantOK bool
		}{
			{"open paren nested", "(a(b)c)", 0, 6, true},
			{"inner open paren", "(a(b)c)", 2, 4, true},
			{"close paren nested", "(a(b)c)", 6, 0, true},
			{"square brackets", "[1[2]3]", 0, 6, true},
			{"curly braces reverse", "{x{y}z}", 6, 0, true},
			{"unmatched open", "(abc", 0, 0, false},
			{"unmatched close", "abc)", 3, 0, false},
			{"non bracket char", "(abc)", 1, 0, false},
			{"negative offset", "(a)", -1, 0, false},
			{"past end offset", "(a)", 3, 0, false},
			{"empty string", "", 0, 0, false},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				got, ok := findMatchingBracket(tc.text, tc.off)
				if ok != tc.wantOK || got != tc.want {
					t.Errorf("findMatchingBracket(%q, %d) = (%d, %v), want (%d, %v)", tc.text, tc.off, got, ok, tc.want, tc.wantOK)
				}
			})
		}
	})
}

func TestTextObjectsAndDelims(t *testing.T) {
	t.Run("textObjectRange", func(t *testing.T) {
		tests := []struct {
			name     string
			text     string
			off      int
			inner    bool
			obj      rune
			wantText string
			wantOK   bool
		}{
			{"iw", "foo bar", 1, true, 'w', "foo", true},
			{"aw includes trailing space", "foo  bar", 1, false, 'w', "foo  ", true},
			{"iw utf8", "你好 世界", 3, true, 'w', "你好", true},
			{"iw empty buffer", "", 0, true, 'w', "", false},
			{"i double quote inside", `x "hello" y`, 4, true, '"', "hello", true},
			{"a double quote", `x "hello" y`, 4, false, '"', `"hello"`, true},
			{"i double quote before on line", `x "hello" y`, 0, true, '"', "hello", true},
			{"i double quote unmatched", `x "hello y`, 4, true, '"', "", false},
			{"i double quote none on line", "no quotes\n\"next\"", 2, true, '"', "", false},
			{"i single quote", "a 'hi' b", 3, true, '\'', "hi", true},
			{"i paren", "fn(a(b)c)", 5, true, '(', "b", true},
			{"a paren via b", "fn(a(b)c)", 3, false, 'b', "(a(b)c)", true},
			{"i bracket", "arr[1[2]]", 4, true, '[', "1[2]", true},
			{"a bracket", "arr[1[2]]", 4, false, ']', "[1[2]]", true},
			{"i brace via B", "map{k:{v}}", 4, true, 'B', "k:{v}", true},
			{"a brace", "map{k:{v}}", 7, false, '}', "{v}", true},
			{"unmatched open delim", "(abc", 2, true, '(', "", false},
			{"outside delim", "abc (def)", 1, true, '(', "", false},
			{"unknown object", "abc", 1, true, 'z', "", false},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				buf := newMemBuf("/tmp/tobj.txt", tc.text)
				buf.SetCursorOffset(tc.off)
				lo, hi, ok := textObjectRange(buf, tc.inner, tc.obj)
				if ok != tc.wantOK {
					t.Fatalf("textObjectRange ok=%v, want %v (lo=%d hi=%d)", ok, tc.wantOK, lo, hi)
				}
				if ok && tc.text[lo:hi] != tc.wantText {
					t.Errorf("textObjectRange slice=%q, want %q", tc.text[lo:hi], tc.wantText)
				}
			})
		}
	})

	t.Run("delimObjectRange with off >= len and nested close", func(t *testing.T) {
		// Offset past closing paren is outside the delimited block.
		if lo, hi, ok := delimObjectRange("(a(b)c)", 7, '(', ')', true); ok || lo != 0 || hi != 0 {
			t.Fatalf("delimObjectRange past close: (%d,%d,%v), want (0,0,false)", lo, hi, ok)
		}
		// Cursor on outer closing paren still matches outer pair.
		lo, hi, ok := delimObjectRange("(a(b)c)", 6, '(', ')', false)
		if !ok || lo != 0 || hi != 7 {
			t.Fatalf("delimObjectRange on close: (%d,%d,%v), want (0,7,true)", lo, hi, ok)
		}
	})
}

func TestMotionsInNormalAndOperatorPending(t *testing.T) {
	t.Run("normal motions h j k l 0 ^ $ G gg w e b % { } ; ,", func(t *testing.T) {
		e := NewEngine(true, "linux", nil)
		buf := newMemBuf("/tmp/mot.txt", "  alpha (beta) gamma\nsecond line\n\nfourth line")

		sendKeys(e, buf, "^")
		if buf.CursorOffset() != 2 {
			t.Fatalf("^ offset=%d, want 2", buf.CursorOffset())
		}
		sendKeys(e, buf, "0")
		if buf.CursorOffset() != 0 {
			t.Fatalf("0 offset=%d, want 0", buf.CursorOffset())
		}
		sendKeys(e, buf, "$")
		if buf.CursorOffset() != 20 {
			t.Fatalf("$ offset=%d, want 20", buf.CursorOffset())
		}
		sendKeys(e, buf, "h")
		if buf.CursorOffset() != 19 {
			t.Fatalf("h offset=%d, want 19", buf.CursorOffset())
		}
		sendKeys(e, buf, "0w")
		if buf.CursorOffset() != 2 {
			t.Fatalf("w offset=%d, want 2", buf.CursorOffset())
		}
		sendKeys(e, buf, "e")
		if buf.CursorOffset() != 6 {
			t.Fatalf("e offset=%d, want 6", buf.CursorOffset())
		}
		sendKeys(e, buf, "b")
		if buf.CursorOffset() != 2 {
			t.Fatalf("b offset=%d, want 2", buf.CursorOffset())
		}
		// Jump to '(' and match ')' with '%'
		sendKeys(e, buf, "f(")
		if buf.CursorOffset() != 8 {
			t.Fatalf("f( offset=%d, want 8", buf.CursorOffset())
		}
		sendKeys(e, buf, "%")
		if buf.CursorOffset() != 13 {
			t.Fatalf("%% offset=%d, want 13", buf.CursorOffset())
		}
		// ';' and ',' repeat find
		sendKeys(e, buf, "0fa;")
		if buf.CursorOffset() != 6 {
			t.Fatalf("fa; offset=%d, want 6", buf.CursorOffset())
		}
		sendKeys(e, buf, ",")
		if buf.CursorOffset() != 2 {
			t.Fatalf(", offset=%d, want 2", buf.CursorOffset())
		}
		// Paragraph motions
		sendKeys(e, buf, "}")
		if buf.PosOf(buf.CursorOffset()).Line != 2 {
			t.Fatalf("} line=%d, want 2", buf.PosOf(buf.CursorOffset()).Line)
		}
		sendKeys(e, buf, "{")
		if buf.PosOf(buf.CursorOffset()).Line != 0 {
			t.Fatalf("{ line=%d, want 0", buf.PosOf(buf.CursorOffset()).Line)
		}
		// G, 2G, gg, 4gg
		sendKeys(e, buf, "G")
		if buf.PosOf(buf.CursorOffset()).Line != 3 {
			t.Fatalf("G line=%d, want 3", buf.PosOf(buf.CursorOffset()).Line)
		}
		sendKeys(e, buf, "2G")
		if buf.PosOf(buf.CursorOffset()).Line != 1 {
			t.Fatalf("2G line=%d, want 1", buf.PosOf(buf.CursorOffset()).Line)
		}
		sendKeys(e, buf, "gg")
		if buf.PosOf(buf.CursorOffset()).Line != 0 {
			t.Fatalf("gg line=%d, want 0", buf.PosOf(buf.CursorOffset()).Line)
		}
		sendKeys(e, buf, "4gg")
		if buf.PosOf(buf.CursorOffset()).Line != 3 {
			t.Fatalf("4gg line=%d, want 3", buf.PosOf(buf.CursorOffset()).Line)
		}
		// k moves up
		sendKeys(e, buf, "2k")
		if buf.PosOf(buf.CursorOffset()).Line != 1 {
			t.Fatalf("2k line=%d, want 1", buf.PosOf(buf.CursorOffset()).Line)
		}
	})

	t.Run("operator pending with motions, find, gg, and text objects", func(t *testing.T) {
		tests := []struct {
			name     string
			initial  string
			startOff int
			keys     string
			wantText string
			wantMode Mode
		}{
			{"de deletes to word end inclusive", "hello world", 0, "de", " world", ModeNormal},
			{"dw deletes word", "hello world", 0, "dw", "world", ModeNormal},
			{"d% deletes matching parens", "(abc) def", 0, "d%", " def", ModeNormal},
			{"d% on non-bracket cancels", "abc def", 0, "d%", "abc def", ModeNormal},
			{"df deletes through char", "abc_def", 0, "df_", "def", ModeNormal},
			{"cf enters insert", "abc_def", 0, "cf_", "def", ModeInsert},
			{"df not found cancels", "abcdef", 0, "dfz", "abcdef", ModeNormal},
			{"dgg deletes lines up to top", "one\ntwo\nthree", 4, "dgg", "three", ModeNormal},
			{"dk deletes current and previous line", "one\ntwo\nthree", 4, "dk", "three", ModeNormal},
			{">j indents two lines", "one\ntwo\nthree", 0, ">j", "\tone\n\ttwo\nthree", ModeNormal},
			{"<j outdents two lines", "\tone\n\ttwo\nthree", 0, "<j", "one\ntwo\nthree", ModeNormal},
			{"cw enters insert", "hello world", 0, "cw", "world", ModeInsert},
			{"di( deletes inside parens", "fn(arg)", 4, "di(", "fn()", ModeNormal},
			{"di( outside parens cancels", "fn(arg)", 0, "di(", "fn(arg)", ModeNormal},
			{"invalid motion in op-pending cancels", "abc", 0, "d;", "abc", ModeNormal},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				e := NewEngine(true, "linux", nil)
				buf := newMemBuf("/tmp/opm.txt", tc.initial)
				buf.SetCursorOffset(tc.startOff)
				sendKeys(e, buf, tc.keys)
				if buf.Text() != tc.wantText || e.Mode() != tc.wantMode {
					t.Errorf("keys %q -> text=%q mode=%v, want text=%q mode=%v",
						tc.keys, buf.Text(), e.Mode(), tc.wantText, tc.wantMode)
				}
			})
		}
	})
}

func TestJumpSearch(t *testing.T) {
	t.Run("forward and backward with wrap and count", func(t *testing.T) {
		e := NewEngine(true, "linux", nil)
		buf := newMemBuf("/tmp/search.txt", "cat dog cat bird cat")

		// Search for "cat" from offset 0 -> hits offset 8.
		sendKeys(e, buf, "/cat\n")
		if buf.CursorOffset() != 8 {
			t.Fatalf("/cat cursor=%d, want 8", buf.CursorOffset())
		}
		// n -> offset 17
		sendKeys(e, buf, "n")
		if buf.CursorOffset() != 17 {
			t.Fatalf("1st n cursor=%d, want 17", buf.CursorOffset())
		}
		// n wraps -> offset 0
		sendKeys(e, buf, "n")
		if buf.CursorOffset() != 0 {
			t.Fatalf("wrap n cursor=%d, want 0", buf.CursorOffset())
		}
		// N wraps backward -> offset 17
		sendKeys(e, buf, "N")
		if buf.CursorOffset() != 17 {
			t.Fatalf("wrap N cursor=%d, want 17", buf.CursorOffset())
		}
		// 2N jumps back twice -> offset 0
		sendKeys(e, buf, "2N")
		if buf.CursorOffset() != 0 {
			t.Fatalf("2N cursor=%d, want 0", buf.CursorOffset())
		}
		// Pattern not found leaves cursor unchanged.
		sendKeys(e, buf, "/missing\n")
		if buf.CursorOffset() != 0 {
			t.Fatalf("missing search moved cursor to %d", buf.CursorOffset())
		}
	})

	t.Run("nil buffer and empty pattern are no-ops", func(t *testing.T) {
		e := NewEngine(true, "linux", nil)
		e.jumpSearch(nil, "a", true, 1)
		buf := newMemBuf("/tmp/s2.txt", "abc")
		buf.SetCursorOffset(1)
		e.jumpSearch(buf, "", true, 1)
		if buf.CursorOffset() != 1 {
			t.Fatalf("empty pattern moved cursor to %d", buf.CursorOffset())
		}
	})
}
