package mdhtml

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
)

func TestPrepareGroupsHTMLOnlyDivAcrossBlocks(t *testing.T) {
	src := "<div align=\"center\">\n\n" +
		"<picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"./dark.webp\">\n  <img alt=\"Hero\" src=\"./light.webp\" width=\"960\">\n</picture>\n\n" +
		"<p>\n  <a href=\"https://example.com\"><strong>Website</strong></a>\n  &nbsp;&middot;&nbsp;\n  <a href=\"./README.zh-CN.md\">简体中文</a>\n</p>\n\n" +
		"<br>\n\n" +
		"</div>\n\nAfter\n"
	r := &Renderer{}
	doc := r.Prepare(src)
	if len(doc.regions) != 1 {
		t.Fatalf("regions = %d, want 1", len(doc.regions))
	}
	reg := doc.regions["0"]
	if reg == nil || reg.kind != regionFragment {
		t.Fatalf("region = %+v, want fragment", reg)
	}
	for _, want := range []string{"<div align=\"center\">", "<picture>", "<a href=\"https://example.com\">", "</div>"} {
		if !strings.Contains(reg.html, want) {
			t.Errorf("fragment missing %q:\n%s", want, reg.html)
		}
	}
	if strings.Contains(doc.Source(), "<picture>") || strings.Contains(doc.Source(), "Website") {
		t.Fatalf("prepared source kept grouped HTML:\n%s", doc.Source())
	}
	if !strings.Contains(doc.Source(), "After") {
		t.Fatalf("prepared source lost following Markdown:\n%s", doc.Source())
	}
	id, ok := parsePlaceholder(placeholder("0"))
	if !ok || id != "0" {
		t.Fatalf("placeholder parse = %q, %v", id, ok)
	}
	if _, ok := parsePlaceholder("<div data-see-mdhtml=\"0\" class=\"x\"></div>"); ok {
		t.Fatal("placeholder with extra attribute parsed")
	}
	if _, ok := parsePlaceholder("x <div data-see-mdhtml=\"0\"></div>"); ok {
		t.Fatal("placeholder with leading text parsed")
	}
}

func TestPrepareDetailsRegionKeepsBodyMarkdown(t *testing.T) {
	src := "<details>\n<summary><strong>Keyboard shortcuts</strong> — macOS chords</summary>\n<br>\n\n" +
		"| Action | Shortcut |\n| --- | --- |\n| Copy | <kbd>⌘</kbd> <kbd>C</kbd> |\n\n" +
		"</details>\n\nNext\n"
	r := &Renderer{}
	doc := r.Prepare(src)
	if len(doc.regions) != 1 {
		t.Fatalf("regions = %d, want 1", len(doc.regions))
	}
	reg := doc.regions["0"]
	if reg == nil || reg.kind != regionDetails {
		t.Fatalf("region = %+v, want details", reg)
	}
	if !strings.Contains(reg.summary, "<strong>Keyboard shortcuts</strong>") || !strings.Contains(reg.summary, "macOS chords") {
		t.Fatalf("summary = %q", reg.summary)
	}
	if reg.body == nil || !strings.Contains(reg.body.Source(), "| Action | Shortcut |") {
		t.Fatalf("details body = %+v", reg.body)
	}
	if strings.Contains(doc.Source(), "| Action |") {
		t.Fatalf("prepared source kept details body:\n%s", doc.Source())
	}
	if !strings.Contains(doc.Source(), "Next") {
		t.Fatalf("prepared source lost trailing text:\n%s", doc.Source())
	}
}

func TestPrepareCenteredDivWithMarkdownBody(t *testing.T) {
	src := "<div align=\"center\">\n\n# Title\n\ntext\n\n</div>\n"
	r := &Renderer{}
	doc := r.Prepare(src)
	reg := doc.regions["0"]
	if reg == nil || reg.kind != regionMarkdown {
		t.Fatalf("region = %+v, want markdown container", reg)
	}
	if reg.align != style.Center {
		t.Fatalf("align = %v, want center", reg.align)
	}
	if reg.body == nil || !strings.Contains(reg.body.Source(), "# Title") {
		t.Fatalf("body = %+v", reg.body)
	}
	if reg.body.align != style.Center {
		t.Fatalf("body align = %v, want center", reg.body.align)
	}
}

func TestPrepareIgnoresContainersInsideCodeFences(t *testing.T) {
	src := "```html\n<div align=\"center\">\n\nHello\n\n</div>\n```\n"
	r := &Renderer{}
	doc := r.Prepare(src)
	if len(doc.regions) != 0 {
		t.Fatalf("regions = %+v, want none", doc.regions)
	}
	if doc.Source() != src {
		t.Fatalf("source changed:\n%s", doc.Source())
	}
}

func TestPrepareNestedRegionsRecurseIntoBody(t *testing.T) {
	src := "<div align=\"center\">\n\n" +
		"<details>\n<summary>Inner</summary>\n\nBody\n\n</details>\n\n" +
		"</div>\n"
	r := &Renderer{}
	doc := r.Prepare(src)
	if len(doc.regions) != 1 {
		t.Fatalf("outer regions = %d, want 1", len(doc.regions))
	}
	outer := doc.regions["0"]
	if outer.kind != regionMarkdown {
		t.Fatalf("outer kind = %v, want markdown container", outer.kind)
	}
	if len(outer.body.regions) != 1 {
		t.Fatalf("inner regions = %d, want 1", len(outer.body.regions))
	}
	if inner := outer.body.regions["0"]; inner == nil || inner.kind != regionDetails {
		t.Fatalf("inner = %+v, want details", inner)
	}
}

func TestPrepareUnclosedContainerRunsToEnd(t *testing.T) {
	src := "<div align=\"center\">\n\n# Title\n"
	r := &Renderer{}
	doc := r.Prepare(src)
	reg := doc.regions["0"]
	if reg == nil || reg.kind != regionMarkdown {
		t.Fatalf("region = %+v, want markdown container to the end", reg)
	}
	if !strings.Contains(reg.body.Source(), "# Title") {
		t.Fatalf("body = %q", reg.body.Source())
	}
}

func TestPrepareLeavesPlainHTMLBlockAlone(t *testing.T) {
	src := "<p align=\"center\">Hi</p>\n"
	r := &Renderer{}
	doc := r.Prepare(src)
	if len(doc.regions) != 0 || doc.Source() != src {
		t.Fatalf("doc = %+v, source %q", doc.regions, doc.Source())
	}
}

func TestPrepareBoundsDeeplyNestedContainers(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "details",
			src:  strings.Repeat("<details>\n<summary>S</summary>\n\n", 210) + "# Leaf\n\n" + strings.Repeat("</details>\n\n", 210),
		},
		{
			name: "div",
			src:  strings.Repeat("<div align=\"center\">\n\n", 210) + "# Leaf\n\n" + strings.Repeat("</div>\n\n", 210),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &Renderer{}
			doc := r.Prepare(tc.src)
			depth := 0
			cur := doc
			var leaf *region
			for cur != nil && len(cur.regions) > 0 {
				reg := cur.regions["0"]
				if reg == nil {
					break
				}
				leaf = reg
				if reg.body == nil {
					break
				}
				depth++
				cur = reg.body
			}
			if depth != maxDepth {
				t.Fatalf("recursion depth = %d, want %d", depth, maxDepth)
			}
			if leaf == nil || leaf.kind != regionFragment {
				t.Fatalf("leaf region = %+v, want regionFragment fallback past cap", leaf)
			}
		})
	}
}
