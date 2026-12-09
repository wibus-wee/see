package app

import (
	"reflect"
	"strings"
	"testing"

	"see/internal/doccomment"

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

func TestReaderReplacementMerge(t *testing.T) {
	colors := []editor.Replacement{{Start: 5, End: 6}}
	reader := []editor.Replacement{{Start: 0, End: 10}, {Start: 10, End: 20}}
	if got := mergeReaderReplacements(colors, reader); len(got) != 2 || got[1].Start != 10 {
		t.Fatalf("%+v", got)
	}
	if got := mergeReaderReplacements(nil, nil); len(got) != 0 {
		t.Fatal(got)
	}
	if got := mergeReaderReplacements(nil, reader); len(got) != 2 {
		t.Fatal(got)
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

func TestReaderModeEditorRevealAndToggle(t *testing.T) {
	text := "package example\n\n// Description with `code`.\n// More details.\nfunc f() {}\n"
	h := newHarness(t, writeTree(t, map[string]string{"main.go": text}))
	d := h.open("main.go")
	st := h.a.activeEditor()
	h.tt.Frame()
	if got := st.Replacements(); len(got) != 2 {
		t.Fatalf("rendered replacements: %+v", got)
	}
	st.SetSelections(editor.Selection{Anchor: strings.Index(text, "Description"), Head: strings.Index(text, "Description")})
	h.tt.Frame()
	if got := st.Replacements(); len(got) != 0 {
		t.Fatalf("caret did not reveal block: %+v", got)
	}
	st.SetSelections(editor.Selection{})
	h.tt.Frame()
	if got := st.Replacements(); len(got) != 2 {
		t.Fatalf("moving out did not render: %+v", got)
	}
	h.a.cfg.HideDocComments = true
	h.a.settingsChanged()
	h.tt.Frame()
	if got := st.Replacements(); len(got) != 0 {
		t.Fatalf("toggle did not reveal source: %+v", got)
	}
	if d.buf.String() != text {
		t.Fatal("reader mode changed source")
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
	got := st.Replacements()
	if len(got) != 1 || got[0].Start != strings.Index(text, "///") || got[0].Label != "Unmount the filesystem." {
		t.Fatalf("expected only the explicit doc comment to render: %+v", got)
	}
	if d.buf.String() != text {
		t.Fatal("reader mode changed source")
	}
}

func TestReaderDelimiterRowsCollapse(t *testing.T) {
	for _, test := range []struct {
		name, text      string
		hidden, spacers []int
	}{
		{"example.ts", "const x = 1;\n\n/**\n * First.\n *\n * Second.\n */\nfunction f() {}\n", []int{2, 6}, []int{1, 4}},
		{"example.py", "value = 1\n\ndef f():\n    \"\"\"\n    First.\n\n    Second.\n    \"\"\"\n    pass\n", []int{3, 7}, []int{1, 5}},
		{"module.py", "\"\"\"\nFirst.\n\nSecond.\n\"\"\"\n\nvalue = 1\n", []int{0, 4}, []int{2, 5}},
		{"empty.ts", "const x = 1;\n\n/**   */\nfunction f() {}\n", []int{2}, []int{1}},
		{"empty.py", "def f():\n    '''   '''\n    pass\n", []int{1}, nil},
		{"crlf.ts", "const x = 1;\r\n\r\n\t/**\r\n\t * First.\r\n\t *\r\n\t */\r\nfunction f() {}\r\n", []int{2, 5}, []int{1, 4}},
		{"example.go", "package p\n\n// First.\n//\n// Second.\nfunc f() {}\n", nil, []int{1, 3}},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness(t, writeTree(t, map[string]string{test.name: test.text}))
			d := h.open(test.name)
			source := d.buf.String()
			st := h.a.activeEditor()
			st.Select(len(source)-2, len(source)-2)
			st.Refresh()
			h.tt.Frame()
			for _, line := range test.hidden {
				if height := st.LineTop(line+1) - st.LineTop(line); height != 0 {
					t.Errorf("delimiter line %d still has height %g", line+1, height)
				}
			}
			for _, line := range test.spacers {
				if height := st.LineTop(line+1) - st.LineTop(line); height <= 0 {
					t.Errorf("spacer line %d lost its height", line+1)
				}
			}
			replacements := st.Replacements()
			for i, r := range replacements {
				if i > 0 && replacements[i-1].End > r.Start {
					t.Fatalf("overlapping replacements: %+v", replacements)
				}
				if r.Content == nil {
					if r.Text != "" || source[r.End-1] != '\n' {
						t.Fatalf("delimiter must hide the whole row: %+v", r)
					}
					color := editor.Replacement{Start: r.Start, End: r.Start + 1, Text: "color"}
					merged := mergeReaderReplacements([]editor.Replacement{color}, replacements)
					if len(merged) != len(replacements) {
						t.Fatalf("color overlap did not drop exactly one hidden range: %+v", merged)
					}
				}
			}
			for _, line := range test.hidden {
				offset := d.buf.Snapshot().LineStart(line)
				st.Select(offset, offset)
				st.Refresh()
				h.tt.Frame()
				if len(st.Replacements()) != 0 || st.LineTop(line+1) <= st.LineTop(line) {
					t.Fatalf("caret on hidden delimiter line %d did not restore source", line+1)
				}
			}
			if d.buf.String() != source {
				t.Fatal("reader mode changed source")
			}
		})
	}
}
