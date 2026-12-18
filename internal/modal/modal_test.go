package modal

import (
	"errors"
	"strings"
	"testing"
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
func (b *memBuf) Selection() (int, int)     { return b.selA, b.selB }
func (b *memBuf) SetSelection(a, c int)     { b.selA, b.selB = a, c }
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
