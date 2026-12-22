package modal

import (
	"testing"
)

func TestVisualRange(t *testing.T) {
	tests := []struct {
		name     string
		text     string
		anchor   int
		cursor   int
		wantLo   int
		wantHi   int
		wantText string
	}{
		{
			name:     "forward ascii",
			text:     "abcdef",
			anchor:   1,
			cursor:   3,
			wantLo:   1,
			wantHi:   4,
			wantText: "bcd",
		},
		{
			name:     "backward ascii",
			text:     "abcdef",
			anchor:   4,
			cursor:   1,
			wantLo:   1,
			wantHi:   5,
			wantText: "bcde",
		},
		{
			name:     "single char selection",
			text:     "abcdef",
			anchor:   2,
			cursor:   2,
			wantLo:   2,
			wantHi:   3,
			wantText: "c",
		},
		{
			name:     "multibyte utf8 forward",
			text:     "a你好b",
			anchor:   1,
			cursor:   4, // start of '好' (3 bytes)
			wantLo:   1,
			wantHi:   7,
			wantText: "你好",
		},
		{
			name:     "multibyte utf8 backward",
			text:     "a你好b",
			anchor:   4,
			cursor:   1,
			wantLo:   1,
			wantHi:   7,
			wantText: "你好",
		},
		{
			name:     "cursor at EOF",
			text:     "abc",
			anchor:   1,
			cursor:   3,
			wantLo:   1,
			wantHi:   3,
			wantText: "bc",
		},
		{
			name:     "empty buffer",
			text:     "",
			anchor:   0,
			cursor:   0,
			wantLo:   0,
			wantHi:   0,
			wantText: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEngine(true, "darwin", nil)
			buf := newMemBuf("/tmp/vis.txt", tc.text)
			e.visualAnchor = tc.anchor
			buf.SetCursorOffset(tc.cursor)
			lo, hi := e.visualRange(buf)
			if lo != tc.wantLo || hi != tc.wantHi {
				t.Fatalf("visualRange() = (%d, %d), want (%d, %d)", lo, hi, tc.wantLo, tc.wantHi)
			}
			if got := buf.Text()[lo:hi]; got != tc.wantText {
				t.Fatalf("selected text = %q, want %q", got, tc.wantText)
			}
		})
	}
}

func TestHandleVisualModesAndOperators(t *testing.T) {
	tests := []struct {
		name        string
		goos        string
		initial     string
		startOff    int
		inputs      []KeyInput
		wantMode    Mode
		wantText    string
		wantReg     string
		wantChanged bool
	}{
		{
			name:        "visual char forward delete d",
			goos:        "darwin",
			initial:     "abcdef",
			startOff:    1,
			inputs:      []KeyInput{{Rune: 'v'}, {Rune: 'l'}, {Rune: 'l'}, {Rune: 'd'}},
			wantMode:    ModeNormal,
			wantText:    "aef",
			wantReg:     "bcd",
			wantChanged: true,
		},
		{
			name:        "visual char backward delete x",
			goos:        "darwin",
			initial:     "abcdef",
			startOff:    4,
			inputs:      []KeyInput{{Rune: 'v'}, {Rune: 'h'}, {Rune: 'h'}, {Rune: 'x'}},
			wantMode:    ModeNormal,
			wantText:    "abf",
			wantReg:     "cde",
			wantChanged: true,
		},
		{
			name:        "visual char utf8 yank y",
			goos:        "darwin",
			initial:     "a你好世界b",
			startOff:    1,
			inputs:      []KeyInput{{Rune: 'v'}, {Rune: 'l'}, {Rune: 'y'}},
			wantMode:    ModeNormal,
			wantText:    "a你好世界b",
			wantReg:     "你好",
			wantChanged: false,
		},
		{
			name:        "visual char change c enters insert",
			goos:        "darwin",
			initial:     "hello world",
			startOff:    0,
			inputs:      []KeyInput{{Rune: 'v'}, {Rune: 'e'}, {Rune: 'c'}},
			wantMode:    ModeInsert,
			wantText:    " world",
			wantReg:     "hello",
			wantChanged: true,
		},
		{
			name:        "visual line delete d across two lines",
			goos:        "darwin",
			initial:     "one\ntwo\nthree\n",
			startOff:    0,
			inputs:      []KeyInput{{Rune: 'V'}, {Rune: 'j'}, {Rune: 'd'}},
			wantMode:    ModeNormal,
			wantText:    "three\n",
			wantReg:     "one\ntwo\n",
			wantChanged: true,
		},
		{
			name:        "visual line yank y",
			goos:        "darwin",
			initial:     "one\ntwo\nthree",
			startOff:    4,
			inputs:      []KeyInput{{Rune: 'V'}, {Rune: 'y'}},
			wantMode:    ModeNormal,
			wantText:    "one\ntwo\nthree",
			wantReg:     "two\n",
			wantChanged: false,
		},
		{
			name:        "visual line change c",
			goos:        "darwin",
			initial:     "one\ntwo\nthree",
			startOff:    4,
			inputs:      []KeyInput{{Rune: 'V'}, {Rune: 'c'}},
			wantMode:    ModeInsert,
			wantText:    "one\n\nthree",
			wantReg:     "two\n",
			wantChanged: true,
		},
		{
			name:        "visual line indent >",
			goos:        "darwin",
			initial:     "one\ntwo\nthree",
			startOff:    0,
			inputs:      []KeyInput{{Rune: 'V'}, {Rune: 'j'}, {Rune: '>'}},
			wantMode:    ModeNormal,
			wantText:    "\tone\n\ttwo\nthree",
			wantChanged: true,
		},
		{
			name:        "visual line outdent <",
			goos:        "darwin",
			initial:     "\tone\n    two\nthree",
			startOff:    0,
			inputs:      []KeyInput{{Rune: 'V'}, {Rune: 'j'}, {Rune: '<'}},
			wantMode:    ModeNormal,
			wantText:    "one\ntwo\nthree",
			wantChanged: true,
		},
		{
			name:        "visual block enter via Ctrl+V and delete",
			goos:        "darwin",
			initial:     "abcdef",
			startOff:    1,
			inputs:      []KeyInput{{Rune: 'v', Ctrl: true}, {Rune: 'l'}, {Rune: 'd'}},
			wantMode:    ModeNormal,
			wantText:    "adef",
			wantReg:     "bc",
			wantChanged: true,
		},
		{
			name:        "visual char toggle exit with v",
			goos:        "darwin",
			initial:     "abcdef",
			startOff:    1,
			inputs:      []KeyInput{{Rune: 'v'}, {Rune: 'l'}, {Rune: 'v'}},
			wantMode:    ModeNormal,
			wantText:    "abcdef",
			wantChanged: false,
		},
		{
			name:        "visual line toggle exit with V",
			goos:        "darwin",
			initial:     "one\ntwo",
			startOff:    0,
			inputs:      []KeyInput{{Rune: 'V'}, {Rune: 'j'}, {Rune: 'V'}},
			wantMode:    ModeNormal,
			wantText:    "one\ntwo",
			wantChanged: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEngine(true, tc.goos, nil)
			buf := newMemBuf("/tmp/visop.txt", tc.initial)
			buf.SetCursorOffset(tc.startOff)
			res := sendKeyInputs(e, buf, tc.inputs...)
			if e.Mode() != tc.wantMode {
				t.Errorf("mode = %v, want %v", e.Mode(), tc.wantMode)
			}
			if buf.Text() != tc.wantText {
				t.Errorf("text = %q, want %q", buf.Text(), tc.wantText)
			}
			if tc.wantReg != "" && e.Register("") != tc.wantReg {
				t.Errorf("register = %q, want %q", e.Register(""), tc.wantReg)
			}
			if res.Changed != tc.wantChanged {
				t.Errorf("Changed = %v, want %v", res.Changed, tc.wantChanged)
			}
		})
	}
}

func TestHandleVisualEscapeCtrlAndNilBuffer(t *testing.T) {
	t.Run("Escape and Ctrl+[ clear selection", func(t *testing.T) {
		for _, esc := range []KeyInput{{Special: KeyEscape}, {Rune: '[', Ctrl: true}} {
			e := NewEngine(true, "darwin", nil)
			buf := newMemBuf("/tmp/ve.txt", "abcdef")
			sendKeyInputs(e, buf, KeyInput{Rune: 'v'}, KeyInput{Rune: 'l'}, KeyInput{Rune: 'l'})
			a, b := buf.Selection()
			if a == b {
				t.Fatalf("expected non-empty visual selection, got (%d, %d)", a, b)
			}
			res := e.HandleKey(esc, buf)
			if !res.Consumed || e.Mode() != ModeNormal {
				t.Fatalf("escape %+v failed: res=%+v", esc, res)
			}
			a, b = buf.Selection()
			if a != b || a != buf.CursorOffset() {
				t.Fatalf("selection not cleared to cursor: sel=(%d,%d) cur=%d", a, b, buf.CursorOffset())
			}
		}
	})

	t.Run("TargetEditor Ctrl passes through in visual mode", func(t *testing.T) {
		e := NewEngine(true, "linux", nil)
		buf := newMemBuf("/tmp/vc.txt", "abcdef")
		sendKeyInputs(e, buf, KeyInput{Rune: 'v'}, KeyInput{Rune: 'l'})

		// On Linux, Ctrl+C routes to TargetEditor.
		res := e.HandleKey(KeyInput{Rune: 'c', Ctrl: true}, buf)
		if res.Consumed || e.Mode() != ModeVisualChar {
			t.Fatalf("expected Ctrl+C passthrough in visual mode, got res=%+v mode=%v", res, e.Mode())
		}
		// Unhandled key in visual mode is still consumed without leaving visual mode.
		res = e.HandleKey(KeyInput{Rune: 'z'}, buf)
		if !res.Consumed || e.Mode() != ModeVisualChar {
			t.Fatalf("expected unhandled key consumed in visual mode, got res=%+v mode=%v", res, e.Mode())
		}
	})

	t.Run("nil buffer in visual mode", func(t *testing.T) {
		e := NewEngine(true, "darwin", nil)
		e.mode = ModeVisualChar
		// Operator with nil buffer falls through safely.
		res := e.HandleKey(KeyInput{Rune: 'd'}, nil)
		if !res.Consumed || e.Mode() != ModeVisualChar {
			t.Fatalf("nil buf visual d: res=%+v", res)
		}
		// Escape with nil buffer exits cleanly.
		res = e.HandleKey(KeyInput{Special: KeyEscape}, nil)
		if !res.Consumed || e.Mode() != ModeNormal {
			t.Fatalf("nil buf visual escape: res=%+v", res)
		}
	})
}

func TestVisualRangeClampsOutOfBoundsAnchorAndCursor(t *testing.T) {
	tests := []struct {
		name   string
		text   string
		anchor int
		cursor int
		wantLo int
		wantHi int
	}{
		{
			name:   "anchor beyond shrunk buffer",
			text:   "short",
			anchor: 500,
			cursor: 1,
			wantLo: 1,
			wantHi: 5,
		},
		{
			name:   "negative anchor",
			text:   "short",
			anchor: -10,
			cursor: 2,
			wantLo: 0,
			wantHi: 3,
		},
		{
			name:   "empty buffer with stale anchor",
			text:   "",
			anchor: 42,
			cursor: 0,
			wantLo: 0,
			wantHi: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEngine(true, "darwin", nil)
			buf := newMemBuf("/tmp/clamp.txt", tc.text)
			e.visualAnchor = tc.anchor
			buf.SetCursorOffset(tc.cursor)
			lo, hi := e.visualRange(buf)
			if lo != tc.wantLo || hi != tc.wantHi {
				t.Fatalf("visualRange() = (%d, %d), want (%d, %d)", lo, hi, tc.wantLo, tc.wantHi)
			}
		})
	}
}
