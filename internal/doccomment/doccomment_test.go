package doccomment

import (
	"strings"
	"testing"
)

func TestDetection(t *testing.T) {
	for _, language := range []string{"C", "C++", "JavaScript", "TypeScript", "Java", "Kotlin", "Swift", "C#", "Rust"} {
		t.Run(language, func(t *testing.T) {
			blocks := Parse("/// A `value`.\n///\n/// More details.\nfunc example() {}", language)
			if len(blocks) != 1 || len(blocks[0].Lines) != 3 || blocks[0].Lines[0].Text != "A `value`." {
				t.Fatalf("%+v", blocks)
			}
		})
	}
	for _, test := range []struct {
		name, language, text string
		count                int
	}{
		{"empty", "Go", "", 0},
		{"go line doc", "Go", "package p\n\n// A value.\nfunc f() {}", 1},
		{"separated", "Go", "package p\n\n// ordinary\n\nfunc f() {}", 0},
		{"trailing", "Go", "package p\n\nvar x = 1 // ordinary", 0},
		{"directives", "Go", "package p\n\n//go:generate command\n//nolint\n//lint:ignore\n// +build linux\n//export Foo\n//#region\nfunc f() {}", 0},
		{"mixed directives", "Go", "package p\n\n// Useful.\n//nolint\nfunc f() {}", 1},
		{"go local statement", "Go", "package p\n\nfunc f() {\n// ordinary\nf()\n}", 0},
		{"go local declaration", "Go", "package p\n\nfunc f() {\n// ordinary\nvar x int\n}", 0},
		{"go package and method", "Go", "// Package p.\npackage p\n\n// A method.\nfunc (T) f() {}", 2},
		{"go block doc", "Go", "package p\n\n/* A variable. */\nvar x int", 1},
		{"go cgo preamble", "Go", "package p\n\n/* int x; */\nimport \"C\"", 0},
		{"go incomplete edit", "Go", "package p\n\n// A function.\nfunc f() {", 1},
		{"c plain comments", "C", "// ordinary\n/* ordinary */\nint x;", 0},
		{"c doxygen", "C", "/*! Docs */\nint x;", 1},
		{"c inside ordinary block", "C", "/*\n/// not docs\n*/\nint x;", 0},
		{"c inside raw string", "C++", "auto s = R\"(\n/// not docs\n/** not docs */\n)\";", 0},
		{"rust doc", "Rust", "/// Docs\n\n", 1},
		{"rust inner", "Rust", "//! Docs", 1},
		{"csharp doc", "C#", "/// Docs\n", 1},
		{"jsdoc", "TypeScript", "/** Docs\n * @param name input\n */\nfunction f() {}", 1},
		{"single jsdoc", "JavaScript", "/** Docs */\nfunction f() {}", 1},
		{"ordinary block", "Java", "/* Not docs */", 0},
		{"empty block", "Java", "/**/", 0},
		{"unclosed", "Java", "/** broken", 0},
		{"code after block", "Java", "/** Docs */ int x;", 0},
		{"string", "Go", "package p\n\nvar s = `\n// not a comment\ncode\n`", 0},
		{"markdown", "Markdown", "// docs\ncode", 0},
		{"text", "", "/** Docs */", 0},
		{"python module", "Python", "# header\n\"\"\"Module docs.\"\"\"\nx=1", 1},
		{"python function", "Python", "def f():\n    # comment\n    \"\"\"Summary.\n    Details.\n    \"\"\"\n    pass", 1},
		{"python class", "Python", "class C:\n    '''Class docs.'''\n    pass", 1},
		{"python async", "Python", "async def f():\n    '''Docs'''\n    pass", 1},
		{"python later string", "Python", "def f():\n    x=1\n    '''Not docs'''", 0},
		{"python wrong indent", "Python", "def f():\n'''Not docs'''", 0},
		{"python assignment", "Python", "x = '''Not docs'''", 0},
		{"python string with fake declaration", "Python", "x = '''\ndef fake():\n'''\n", 0},
		{"python unclosed", "Python", "\"\"\"broken", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := Parse(test.text, test.language); len(got) != test.count {
				t.Fatalf("got %+v, want %d blocks", got, test.count)
			}
		})
	}
}

func TestExplicitLineCommentsDoNotAbsorbPlainLines(t *testing.T) {
	const text = "// code();\n/// First.\n//! Second.\n// moreCode();\nint x;"
	blocks := Parse(text, "C")
	if len(blocks) != 1 || len(blocks[0].Lines) != 2 || blocks[0].Start != strings.Index(text, "///") ||
		blocks[0].End != strings.Index(text, "\n// moreCode") || blocks[0].Lines[0].Text != "First." || blocks[0].Lines[1].Text != "Second." {
		t.Fatalf("expected exactly the explicit comment lines: %+v", blocks)
	}
}

func TestSourceRanges(t *testing.T) {
	text := "package p\n\n\t/**\n\t * Description.\n\t */\nfunc f() {}"
	blocks := Parse(text, "Go")
	if len(blocks) != 1 {
		t.Fatalf("%+v", blocks)
	}
	for i, line := range blocks[0].Lines {
		if line.End <= line.Start || !line.Hidden && strings.HasPrefix(text[line.Start:line.End], "\t") {
			t.Fatalf("bad range: %+v", line)
		}
		if i != 1 && line.Text != "" {
			t.Fatalf("marker should be spacer: %+v", line)
		}
	}
}

func TestBlockCommentAlignment(t *testing.T) {
	for _, indent := range []string{"", "\t", "    "} {
		t.Run(indent, func(t *testing.T) {
			text := indent + "/**\n" + indent + " * Description.\n" + indent + " *\n" + indent + " */\n" + indent + "function f() {}"
			blocks := Parse(text, "TypeScript")
			if len(blocks) != 1 || len(blocks[0].Lines) != 4 {
				t.Fatalf("unexpected blocks: %+v", blocks)
			}
			offsets := newSource(text).offsets
			for i, line := range blocks[0].Lines {
				if !line.Hidden && line.Start != offsets[i]+len(indent) {
					t.Errorf("line %d starts at column %d, want %d", i, line.Start-offsets[i], len(indent))
				}
			}
			if got := text[blocks[0].Lines[1].Start:blocks[0].Lines[1].End]; got != " * Description." {
				t.Fatalf("replacement must cover the space before the star: %q", got)
			}
		})
	}
}
