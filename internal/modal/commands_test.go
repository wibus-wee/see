package modal

import (
	"fmt"
	"reflect"
	"testing"
)

func TestParseExCommand(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want ExAction
	}{
		{name: "empty", raw: "", want: ExAction{Type: ExNone}},
		{name: "colon only", raw: ":", want: ExAction{Type: ExNone}},
		{name: "whitespace only", raw: ":   \t ", want: ExAction{Type: ExNone}},
		{name: "jump line 1", raw: ":1", want: ExAction{Type: ExJumpLine, Line: 1}},
		{name: "jump line without colon", raw: " 42 ", want: ExAction{Type: ExJumpLine, Line: 42}},
		{name: "zero line is unknown", raw: ":0", want: ExAction{Type: ExMessage, Message: "unknown command: 0"}},
		{name: "negative line is unknown", raw: ":-3", want: ExAction{Type: ExMessage, Message: "unknown command: -3"}},
		{name: "save short", raw: ":w", want: ExAction{Type: ExSave}},
		{name: "save long", raw: ":write", want: ExAction{Type: ExSave}},
		{name: "quit short", raw: ":q", want: ExAction{Type: ExQuit}},
		{name: "quit long", raw: ":quit", want: ExAction{Type: ExQuit}},
		{name: "wq", raw: ":wq", want: ExAction{Type: ExSaveAndQuit}},
		{name: "x", raw: ":x", want: ExAction{Type: ExSaveAndQuit}},
		{name: "exit", raw: ":exit", want: ExAction{Type: ExSaveAndQuit}},
		{name: "force quit short", raw: ":q!", want: ExAction{Type: ExForceQuit}},
		{name: "force quit long", raw: ":quit!", want: ExAction{Type: ExForceQuit}},
		{
			name: "substitute global",
			raw:  ":%s/foo/bar/g",
			want: ExAction{Type: ExSubstitute, Pattern: "foo", Replacement: "bar", Global: true},
		},
		{
			name: "substitute non-global",
			raw:  ":%s/foo/bar/",
			want: ExAction{Type: ExSubstitute, Pattern: "foo", Replacement: "bar", Global: false},
		},
		{
			name: "substitute without trailing delimiter",
			raw:  ":%s/foo/bar",
			want: ExAction{Type: ExSubstitute, Pattern: "foo", Replacement: "bar", Global: false},
		},
		{
			name: "substitute alternate delimiter",
			raw:  ":%s#a/b#c/d#g",
			want: ExAction{Type: ExSubstitute, Pattern: "a/b", Replacement: "c/d", Global: true},
		},
		{
			name: "substitute escaped delimiter",
			raw:  `:%s/a\/b/c\/d/g`,
			want: ExAction{Type: ExSubstitute, Pattern: "a/b", Replacement: "c/d", Global: true},
		},
		{
			name: "substitute incomplete prefix",
			raw:  ":%s",
			want: ExAction{Type: ExMessage, Message: "unknown command: %s"},
		},
		{
			name: "substitute missing replacement",
			raw:  ":%s/onlyone",
			want: ExAction{Type: ExMessage, Message: "unknown command: %s/onlyone"},
		},
		{
			name: "unknown command",
			raw:  ":set number",
			want: ExAction{Type: ExMessage, Message: "unknown command: set number"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseExCommand(tc.raw)
			if got != tc.want {
				t.Errorf("ParseExCommand(%q) = %+v, want %+v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestSplitUnescaped(t *testing.T) {
	tests := []struct {
		name  string
		s     string
		delim byte
		want  []string
	}{
		{name: "empty", s: "", delim: '/', want: []string{""}},
		{name: "no delim", s: "abc", delim: '/', want: []string{"abc"}},
		{name: "simple split", s: "foo/bar/g", delim: '/', want: []string{"foo", "bar", "g"}},
		{name: "escaped delim", s: `a\/b/c\/d/`, delim: '/', want: []string{"a/b", "c/d", ""}},
		{name: "escaped backslash before delim", s: `a\\/b`, delim: '/', want: []string{`a\`, "b"}},
		{name: "trailing backslash", s: `abc\`, delim: '/', want: []string{"abc"}},
		{name: "consecutive delimiters", s: "a//b", delim: '/', want: []string{"a", "", "b"}},
		{name: "utf8 content", s: "你好/世界/g", delim: '/', want: []string{"你好", "世界", "g"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := splitUnescaped(tc.s, tc.delim)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("splitUnescaped(%q, %q) = %#v, want %#v", tc.s, tc.delim, got, tc.want)
			}
		})
	}
}

func TestHandleCommandLine(t *testing.T) {
	t.Run("cancel with Escape and Ctrl+[", func(t *testing.T) {
		for _, cancel := range []KeyInput{{Special: KeyEscape}, {Rune: '[', Ctrl: true}} {
			e := NewEngine(true, "linux", nil)
			buf := newMemBuf("/tmp/cmd.txt", "alpha\nbeta\n")
			sendKeys(e, buf, ":wq")
			if e.Mode() != ModeCommandLine || e.CommandLineText() != ":wq" {
				t.Fatalf("expected command line :wq, got mode=%v text=%q", e.Mode(), e.CommandLineText())
			}
			res := e.HandleKey(cancel, buf)
			if !res.Consumed || res.Mode != ModeNormal || e.Mode() != ModeNormal || e.CommandLineText() != "" {
				t.Fatalf("cancel %+v failed: res=%+v text=%q", cancel, res, e.CommandLineText())
			}
		}
	})

	t.Run("backspace deletes utf8 runes and exits on empty", func(t *testing.T) {
		e := NewEngine(true, "linux", nil)
		buf := newMemBuf("/tmp/cmd.txt", "hello")
		sendKeys(e, buf, ":a你")
		if e.CommandLineText() != ":a你" {
			t.Fatalf("got %q, want :a你", e.CommandLineText())
		}
		// Ctrl/Alt runes are ignored in command line.
		e.HandleKey(KeyInput{Rune: 'z', Ctrl: true}, buf)
		e.HandleKey(KeyInput{Rune: 'z', Alt: true}, buf)
		if e.CommandLineText() != ":a你" {
			t.Fatalf("ctrl/alt mutated cmdBuf: %q", e.CommandLineText())
		}

		e.HandleKey(KeyInput{Special: KeyBackspace}, buf)
		if e.CommandLineText() != ":a" {
			t.Fatalf("after 1st backspace: %q", e.CommandLineText())
		}
		e.HandleKey(KeyInput{Special: KeyBackspace}, buf)
		if e.CommandLineText() != ":" {
			t.Fatalf("after 2nd backspace: %q", e.CommandLineText())
		}
		res := e.HandleKey(KeyInput{Special: KeyBackspace}, buf)
		if res.Mode != ModeNormal || e.Mode() != ModeNormal || e.CommandLineText() != "" {
			t.Fatalf("expected exit to Normal on empty backspace, got res=%+v", res)
		}
	})

	t.Run("jump line clamps and moves to first non-blank", func(t *testing.T) {
		e := NewEngine(true, "linux", nil)
		buf := newMemBuf("/tmp/cmd.txt", "first\n   second\n\tthird")
		res := sendKeys(e, buf, ":2\n")
		if res.ExAction.Type != ExJumpLine || res.ExAction.Line != 2 {
			t.Fatalf("unexpected ExAction: %+v", res.ExAction)
		}
		wantOff := buf.LineStartOffset(1) + 3
		if buf.CursorOffset() != wantOff {
			t.Fatalf("cursor=%d, want %d", buf.CursorOffset(), wantOff)
		}

		// Out-of-bounds line clamps to last line.
		sendKeys(e, buf, ":999\n")
		wantLast := buf.LineStartOffset(2) + 1
		if buf.CursorOffset() != wantLast {
			t.Fatalf("cursor=%d, want %d", buf.CursorOffset(), wantLast)
		}
	})

	t.Run("substitution non-global and no-op and empty pattern", func(t *testing.T) {
		e := NewEngine(true, "linux", nil)
		buf := newMemBuf("/tmp/sub.txt", "foo foo\nfoo foo")
		res := sendKeys(e, buf, ":%s/foo/bar/\n")
		if !res.Changed || buf.Text() != "bar foo\nbar foo" {
			t.Fatalf("non-global sub: changed=%v text=%q", res.Changed, buf.Text())
		}

		res = sendKeys(e, buf, ":%s/missing/zzz/g\n")
		if res.Changed || buf.Text() != "bar foo\nbar foo" {
			t.Fatalf("no-match sub should not mark Changed: changed=%v text=%q", res.Changed, buf.Text())
		}

		res = sendKeys(e, buf, ":%s//zzz/g\n")
		if res.Changed || buf.Text() != "bar foo\nbar foo" {
			t.Fatalf("empty pattern sub should not mark Changed: changed=%v text=%q", res.Changed, buf.Text())
		}
	})

	t.Run("search command line with CR and empty repeat", func(t *testing.T) {
		e := NewEngine(true, "linux", nil)
		buf := newMemBuf("/tmp/find.txt", "alpha beta alpha")
		res := sendKeyInputs(e, buf,
			KeyInput{Rune: '/'},
			KeyInput{Rune: 'a'}, KeyInput{Rune: 'l'}, KeyInput{Rune: 'p'}, KeyInput{Rune: 'h'}, KeyInput{Rune: 'a'},
			KeyInput{Rune: '\r'},
		)
		if res.ExAction.Type != ExSearch || res.ExAction.Pattern != "alpha" {
			t.Fatalf("unexpected search ExAction: %+v", res.ExAction)
		}
		if buf.CursorOffset() != 11 {
			t.Fatalf("after /alpha cursor=%d, want 11", buf.CursorOffset())
		}

		// Empty `/` reuses lastSearch and wraps around.
		res = sendKeys(e, buf, "/\n")
		if res.ExAction.Type != ExSearch || res.ExAction.Pattern != "alpha" {
			t.Fatalf("empty / should reuse lastSearch, got %+v", res.ExAction)
		}
		if buf.CursorOffset() != 0 {
			t.Fatalf("after empty / wrap cursor=%d, want 0", buf.CursorOffset())
		}
	})

	t.Run("nil buffer in command line", func(t *testing.T) {
		e := NewEngine(true, "linux", nil)
		e.HandleKey(KeyInput{Rune: ':'}, nil)
		e.HandleKey(KeyInput{Rune: '2'}, nil)
		res := e.HandleKey(KeyInput{Special: KeyEnter}, nil)
		if res.ExAction.Type != ExJumpLine || res.Mode != ModeNormal {
			t.Fatalf("nil buf :2 got %+v", res)
		}
		e.HandleKey(KeyInput{Rune: '/'}, nil)
		e.HandleKey(KeyInput{Rune: 'x'}, nil)
		res = e.HandleKey(KeyInput{Special: KeyEnter}, nil)
		if res.ExAction.Type != ExSearch || res.ExAction.Pattern != "x" {
			t.Fatalf("nil buf /x got %+v", res)
		}
	})
}

func TestApplySubstitution(t *testing.T) {
	tests := []struct {
		name     string
		initial  string
		pat      string
		rep      string
		global   bool
		wantText string
		wantChg  bool
	}{
		{
			name:     "global ascii",
			initial:  "a b a\na a",
			pat:      "a",
			rep:      "x",
			global:   true,
			wantText: "x b x\nx x",
			wantChg:  true,
		},
		{
			name:     "first per line",
			initial:  "a b a\na a\nnone",
			pat:      "a",
			rep:      "x",
			global:   false,
			wantText: "x b a\nx a\nnone",
			wantChg:  true,
		},
		{
			name:     "utf8 replacement",
			initial:  "你好 世界 你好",
			pat:      "你好",
			rep:      "hi",
			global:   false,
			wantText: "hi 世界 你好",
			wantChg:  true,
		},
		{
			name:     "no match",
			initial:  "hello",
			pat:      "xyz",
			rep:      "abc",
			global:   true,
			wantText: "hello",
			wantChg:  false,
		},
		{
			name:     "empty buffer",
			initial:  "",
			pat:      "a",
			rep:      "b",
			global:   true,
			wantText: "",
			wantChg:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			buf := newMemBuf("/tmp/s.txt", tc.initial)
			got := applySubstitution(buf, tc.pat, tc.rep, tc.global)
			if got != tc.wantChg || buf.Text() != tc.wantText {
				t.Errorf("applySubstitution() = (%v, %q), want (%v, %q)", got, buf.Text(), tc.wantChg, tc.wantText)
			}
		})
	}
}

func TestAppendHistory(t *testing.T) {
	var hist []string
	// Empty item is ignored.
	hist = appendHistory(hist, "")
	if len(hist) != 0 {
		t.Fatalf("empty item should not be appended: %v", hist)
	}
	// Normal append.
	hist = appendHistory(hist, "w")
	hist = appendHistory(hist, "w") // consecutive duplicate ignored
	if !reflect.DeepEqual(hist, []string{"w"}) {
		t.Fatalf("consecutive dup should be ignored: %v", hist)
	}
	hist = appendHistory(hist, "q")
	hist = appendHistory(hist, "w") // non-consecutive duplicate allowed
	if !reflect.DeepEqual(hist, []string{"w", "q", "w"}) {
		t.Fatalf("unexpected history: %v", hist)
	}

	// Exceeding maxHistoryLen retains only the newest maxHistoryLen entries.
	var big []string
	for i := 0; i < maxHistoryLen+25; i++ {
		big = appendHistory(big, fmt.Sprintf("cmd-%d", i))
	}
	if len(big) != maxHistoryLen {
		t.Fatalf("len(big) = %d, want %d", len(big), maxHistoryLen)
	}
	if big[0] != "cmd-25" || big[len(big)-1] != fmt.Sprintf("cmd-%d", maxHistoryLen+24) {
		t.Fatalf("unexpected retained bounds: first=%q last=%q", big[0], big[len(big)-1])
	}
}
