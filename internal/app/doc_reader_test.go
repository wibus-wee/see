package app

import (
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"see/internal/config"
	"see/internal/doccomment"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestReaderInlineFormatting(t *testing.T) {
	for _, test := range []struct {
		input string
		want  []readerSpan
	}{
		{"", nil},
		{"plain", []readerSpan{{text: "plain"}}},
		{"use `x`", []readerSpan{{text: "use "}, {text: "x", code: true}}},
		{"**bold** *italic* _also_", []readerSpan{{text: "bold", bold: true}, {text: " "}, {text: "italic", italic: true}, {text: " "}, {text: "also", italic: true}}},
		{"[site](https://example.com) [Name]", []readerSpan{{text: "site", link: true}, {text: " "}, {text: "Name", link: true}}},
		{"{@code x} {@link Foo}", []readerSpan{{text: "x", code: true}, {text: " "}, {text: "Foo", link: true}}},
		{"# Heading", []readerSpan{{text: "Heading", bold: true}}},
		{"- first", []readerSpan{{text: "• first"}}},
		{"* first", []readerSpan{{text: "• first"}}},
		{"1. first", []readerSpan{{text: "1. first"}}},
		{"    x := 1", []readerSpan{{text: "    x := 1", code: true}}},
		{"@param name description", []readerSpan{{text: "name", bold: true}, {text: " description"}}},
		{"@param {string} name - description", []readerSpan{{text: "name", bold: true}, {text: " description"}}},
		{"@returns result", []readerSpan{{text: "Returns", bold: true}, {text: " result"}}},
		{"@throws Error", []readerSpan{{text: "Throws", bold: true}, {text: " Error"}}},
		{"`broken ** [x", []readerSpan{{text: "`broken ** [x"}}},
	} {
		t.Run(test.input, func(t *testing.T) {
			if got := readerSpans(test.input); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("got %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestReaderRawSelections(t *testing.T) {
	text := "package p\n\n// Docs\n// more\nfunc f() {}"
	block := doccomment.Parse(text, "Go")[0]
	for _, test := range []struct {
		anchor, head int
		raw          bool
	}{{0, 0, false}, {12, 12, true}, {0, 15, true}, {30, 15, true}, {len(text), len(text), false}} {
		if got := readerBlockRaw(block, []editor.Selection{{Anchor: test.anchor, Head: test.head}}); got != test.raw {
			t.Errorf("%+v: %v", test, got)
		}
	}
	if readerBlockRaw(block, nil) {
		t.Fatal("no selection should render")
	}
}

func TestReaderModeCommand(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"main.go": "package main\n"}))
	a := h.a
	found := false
	for _, cmd := range commands() {
		if cmd.name == "Toggle Reader Mode" {
			found = true
			if cmd.shortcutKey != 0 {
				t.Fatal("unexpected shortcut")
			}
			cmd.run(a)
			if !a.cfg.HideDocComments {
				t.Fatal("command did not disable reader mode")
			}
		}
	}
	if !found {
		t.Fatal("missing command")
	}
}

func TestReaderModeRail(t *testing.T) {
	text := "const x = 1;\n/**\n * **Example** with `code`.\n */\nfunction f() {}\n"
	h := newHarness(t, writeTree(t, map[string]string{"example.ts": text}))
	d := h.open("example.ts")
	st := h.a.activeEditor()
	code := strings.Index(text, "function")
	st.Select(code, code)
	h.tt.Frame()
	h.tt.Frame()
	bounds := h.a.focus.textFocusHandle.Bounds()
	x := int(bounds.X + st.TextX() + 1)
	top := bounds.Y + float32(st.LineTop(1)-st.ScrollY())
	bottom := bounds.Y + float32(st.LineTop(4)-st.ScrollY())
	rowHeight := float32(st.LineTop(2) - st.LineTop(1))
	reading := h.tt.Image()
	background := reading.At(x+5, int(top+rowHeight/2))
	for y := int(top) + 1; y < int(bottom); y++ {
		if reading.At(x, y) == background {
			t.Fatalf("rail has a gap at y=%d (block %g–%g)", y, top, bottom)
		}
	}
	offset := strings.Index(text, "Example")
	caret, _ := st.Rect(offset)
	h.tt.ClickAt(ui.Point{X: bounds.X + caret.X, Y: bounds.Y + caret.Y + caret.H/2})
	h.tt.Frame()
	edited := h.tt.Image()
	y := int(top + rowHeight*1.5)
	if edited.At(x, y) == reading.At(x, y) {
		t.Fatal("reader rail remained visible in source mode")
	}
	if !st.Focused() || st.Cursor() != offset {
		t.Fatalf("click left focus=%v, caret=%d, want %d", st.Focused(), st.Cursor(), offset)
	}
	h.tt.Type("x")
	if want := text[:offset] + "x" + text[offset:]; d.buf.String() != want {
		t.Fatal("typing did not edit the comment source at the caret")
	}
	caret, _ = st.Rect(code + 1)
	h.tt.ClickAt(ui.Point{X: bounds.X + caret.X, Y: bounds.Y + caret.Y + caret.H/2})
	h.tt.Frame()
	if h.tt.Image().At(x, y) != reading.At(x, y) {
		t.Fatal("reader rail did not return when the caret left the comment")
	}
}

func TestReaderModeKeepsCommentedOutCCode(t *testing.T) {
	text := `// os_kprintf("mount yaffs\r\n");
//固定一个分区名配置为yaff2分区
// #ifdef OS_USING_VFS_YAFFS
// yaffs_nand_install("phy_sw");
// yaffs_nand_install("data");
// yaffs_nand_install("rootfs");
// #endif


// if(vfs_mount("nandflash", "/", "yaffs", 0, NULL) < 0)
// {
//     os_kprintf("mount failed\r\n");
// }
// else
// {
//     os_kprintf("mount success\r\n");
//     //file_operation_sample();
// }
// extern int gcov_collect(unsigned long interface);
// gcov_collect(2);
void mount(void) {}

/// Unmount the filesystem.
void unmount(void) {}
`
	h := newHarness(t, writeTree(t, map[string]string{"mount.c": text}))
	d := h.open("mount.c")
	st := h.a.activeEditor()
	st.Select(len(text), len(text))
	h.tt.Frame()
	h.tt.Frame()
	reading := h.tt.Image()
	bounds := h.a.focus.textFocusHandle.Bounds()
	line := d.buf.Snapshot().LineOf(strings.Index(text, "///"))
	x := int(bounds.X + st.TextX() + 1)
	rowMiddle := func(line int) int {
		return int(bounds.Y + float32((st.LineTop(line)+st.LineTop(line+1))/2-st.ScrollY()))
	}
	h.a.cfg.HideDocComments = true
	h.a.settingsChanged()
	h.tt.Frame()
	h.tt.Frame()
	source := h.tt.Image()
	if y := rowMiddle(0); reading.At(x, y) != source.At(x, y) {
		t.Fatal("commented-out code was formatted as documentation")
	}
	if y := rowMiddle(line); reading.At(x, y) == source.At(x, y) {
		t.Fatal("explicit documentation comment was not formatted")
	}
	if d.buf.String() != text {
		t.Fatal("reader mode changed source")
	}
}

func TestReaderModePreservesRows(t *testing.T) {
	for _, test := range []struct {
		name, text    string
		comment, code string
		wrap          bool
	}{
		{"example.ts", "const x = 1;\n\n/**\n * First.\n *\n * Second.\n */\nfunction f() {}\n", "/**", "function f", false},
		{"wrapped.ts", "const x = 1;\n\n/**\n * " + strings.Repeat("**Bold** [label](https://example.com) ", 18) + "\n */\nfunction f() {}\n", "**Bold**", "function f", true},
		{"module.py", "\"\"\"\nFirst.\n\nSecond.\n\"\"\"\n\nvalue = 1\n", "First.", "value = 1", false},
		{"empty.ts", "const x = 1;\n\n/**   */\nfunction f() {}\n", "/**", "function f", false},
		{"crlf.ts", "const x = 1;\r\n\r\n\t/**\r\n\t * First.\r\n\t */\r\nfunction f() {}\r\n", "First.", "function f", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newHarnessSized(t, writeTree(t, map[string]string{test.name: test.text}), &config.Config{SoftWrap: test.wrap}, 640, 950)
			d := h.open(test.name)
			source := d.buf.String()
			snap := d.buf.Snapshot()
			st := h.a.activeEditor()
			code := strings.Index(source, test.code)
			st.Select(code, code)
			h.tt.Frame()
			h.tt.Frame()
			before, ok := st.Rect(code)
			if !ok {
				t.Fatal("code has no layout")
			}
			scroll := st.ScrollY()
			comment := strings.Index(source, test.comment)
			caret, ok := st.Rect(comment)
			if !ok {
				t.Fatal("comment has no layout")
			}
			bounds := h.a.focus.textFocusHandle.Bounds()
			h.tt.ClickAt(ui.Point{X: bounds.X + caret.X, Y: bounds.Y + caret.Y + caret.H/2})
			h.tt.Frame()
			if !st.Focused() || st.Cursor() != comment {
				t.Fatalf("click left focus=%v, caret=%d, want %d", st.Focused(), st.Cursor(), comment)
			}
			h.tt.Frame()
			if test.wrap {
				row := snap.LineOf(comment)
				if st.LineTop(row+1)-st.LineTop(row) <= float64(st.Font.Size*st.LineHeight) {
					t.Fatal("fixture did not wrap")
				}
			}
			after, ok := st.Rect(code)
			if !ok || after.Y != before.Y || st.ScrollY() != scroll {
				t.Fatalf("entering source moved code: rect Y %g → %g, scroll %g → %g", before.Y, after.Y, scroll, st.ScrollY())
			}
			h.tt.ClickAt(ui.Point{X: bounds.X + after.X, Y: bounds.Y + after.Y + after.H/2})
			h.tt.Frame()
			after, ok = st.Rect(code)
			if !ok || after.Y != before.Y || st.ScrollY() != scroll {
				t.Fatalf("returning to reading moved code: rect Y %g → %g, scroll %g → %g", before.Y, after.Y, scroll, st.ScrollY())
			}
			if d.buf.String() != source {
				t.Fatal("reader mode changed source")
			}
		})
	}
}

func TestReaderAsyncParseZeroSyncOnPaintAndDropsStale(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("package big\n\n// Initial doc comment.\nfunc Init() {}\n")
	padLine := "// filler line to grow file above 3.5 MiB without exceeding 4 MiB plain limit.\n"
	for sb.Len() < (3<<20)+(512<<10) {
		sb.WriteString(padLine)
	}
	sb.WriteString("func Tail() {}\n")

	oldDebounce := readerParseDebounce
	readerParseDebounce = 15 * time.Millisecond
	t.Cleanup(func() { readerParseDebounce = oldDebounce })

	h := newHarness(t, writeTree(t, map[string]string{"big.go": sb.String()}))
	d := h.open("big.go")
	if d.buf == nil || d.buf.Language() == nil {
		t.Fatalf("expected 3.5 MiB Go file to open with language, plain=%v", d.plain)
	}

	var inPaint atomic.Bool
	var syncCalls atomic.Int32
	var totalCalls atomic.Int32
	oldParse := parseDocComments
	parseDocComments = func(text, language string) []doccomment.Block {
		totalCalls.Add(1)
		if inPaint.Load() {
			syncCalls.Add(1)
		}
		return oldParse(text, language)
	}
	t.Cleanup(func() { parseDocComments = oldParse })

	// First edit: paintReader must NEVER call parseDocComments synchronously.
	d.buf.Edit(editor.Edit{Start: len("package big\n\n// Initial "), End: len("package big\n\n// Initial "), Text: "updated "})
	v1 := d.buf.Version()
	inPaint.Store(true)
	h.tt.Frame()
	inPaint.Store(false)
	if syncCalls.Load() != 0 {
		t.Fatalf("paintReader ran %d synchronous doccomment.Parse calls on UI thread", syncCalls.Load())
	}

	// Second rapid edit before debounce fires: stale v1 must be superseded by v2.
	d.buf.Edit(editor.Edit{Start: len("package big\n\n// Initial updated "), End: len("package big\n\n// Initial updated "), Text: "final "})
	v2 := d.buf.Version()
	if v2 == v1 {
		t.Fatal("expected second edit to bump buffer version")
	}
	inPaint.Store(true)
	h.tt.Frame()
	inPaint.Store(false)
	if syncCalls.Load() != 0 {
		t.Fatalf("paintReader ran %d synchronous doccomment.Parse calls on second edit", syncCalls.Load())
	}

	h.settleFrames(func() bool {
		return d.readerCache != nil && d.readerCache.version == v2
	})
	if totalCalls.Load() == 0 {
		t.Fatal("expected background worker to parse updated doc comments")
	}
	if d.readerCache.version != v2 {
		t.Fatalf("readerCache.version = %d, want %d", d.readerCache.version, v2)
	}
	if len(d.readerCache.blocks) == 0 || !strings.Contains(d.readerCache.blocks[0].Lines[0].Text, "final") {
		t.Fatalf("expected updated doc comment block to reflect latest edit, got %+v", d.readerCache.blocks)
	}
}

func TestReaderOverlaySettlesAfterOpening(t *testing.T) {
	text := "package example\n\n// Greeting explains the greeting.\n// It spans two lines.\nfunc Greeting() {}\n"
	h := newHarness(t, writeTree(t, map[string]string{"example.go": text}))
	h.open("example.go")
	for i := 0; i < 6 && h.tt.FrameRequested(); i++ {
		h.tt.Frame()
	}
	if h.tt.FrameRequested() {
		t.Fatal("reader overlay kept requesting frames after opening")
	}
}
