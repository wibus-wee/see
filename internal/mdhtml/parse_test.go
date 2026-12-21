package mdhtml

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func parseFragmentNodes(t *testing.T, src string) []*html.Node {
	t.Helper()
	nodes, err := parseFrag(src)
	if err != nil {
		t.Fatalf("parse %q: %v", src, err)
	}
	return nodes
}

func TestInlineMarkdownEscapesTextAndKeepsLinksAndFormatting(t *testing.T) {
	nodes := parseFragmentNodes(t, `<strong>Bold</strong> &amp; <a href="https://example.com/a b?x=1&amp;y=2"><em>Link</em></a>`)
	md, err := inlineMarkdown(nodes)
	if err != nil {
		t.Fatal(err)
	}
	want := `<strong>Bold</strong> \& [<em>Link</em>](<https://example.com/a%20b?x=1&amp;y=2>)`
	if md != want {
		t.Fatalf("markdown = %q, want %q", md, want)
	}
}

func TestInlineMarkdownCollapsesIndentedHTMLWhitespace(t *testing.T) {
	nodes := parseFragmentNodes(t, "\n      <sub><strong>Diff</strong> — side-by-side diffs</sub>\n    ")
	md, err := inlineMarkdown(nodes)
	if err != nil {
		t.Fatal(err)
	}
	if md != `<sub><strong>Diff</strong> — side-by-side diffs</sub>` {
		t.Fatalf("markdown = %q, want no leading indentation", md)
	}
}

func TestInlineMarkdownUnwrapsSpanAndRejectsImagesInText(t *testing.T) {
	nodes := parseFragmentNodes(t, `a <span>b</span> <kbd>K</kbd>`)
	md, err := inlineMarkdown(nodes)
	if err != nil {
		t.Fatal(err)
	}
	if md != `a b <kbd>K</kbd>` {
		t.Fatalf("markdown = %q", md)
	}
	if _, err := inlineMarkdown(parseFragmentNodes(t, `before <img src="a.png" alt="a"> after`)); err == nil {
		t.Fatal("image in text translated")
	}
}

func TestImageSpecPicturePicksDarkAndLightSources(t *testing.T) {
	nodes := parseFragmentNodes(t, `<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./dark.webp">
  <source media="(prefers-color-scheme: light)" srcset="./light-source.webp">
  <img alt="Hero" src="./fallback.webp" width="960" title="Cover">
</picture>`)
	spec, err := imageSpecOf(nodes[0])
	if err != nil {
		t.Fatal(err)
	}
	if spec.source(true) != "./dark.webp" || spec.source(false) != "./light-source.webp" {
		t.Fatalf("sources dark=%q light=%q", spec.source(true), spec.source(false))
	}
	if spec.alt != "Hero" || spec.title != "Cover" || spec.width.kind != widthPx || spec.width.val != 960 {
		t.Fatalf("spec = %+v", spec)
	}
}

func TestImageSpecFallsBackToImg(t *testing.T) {
	nodes := parseFragmentNodes(t, `<picture><source media="(prefers-color-scheme: dark)" srcset="./dark.svg"><img alt="Alt" src="./fallback.svg"></picture>`)
	spec, err := imageSpecOf(nodes[0])
	if err != nil {
		t.Fatal(err)
	}
	if spec.source(true) != "./dark.svg" || spec.source(false) != "./fallback.svg" {
		t.Fatalf("sources dark=%q light=%q", spec.source(true), spec.source(false))
	}
}

func TestImageSpecRefusesMalformedPictures(t *testing.T) {
	for _, src := range []string{
		`<picture><source srcset="./x.svg"></picture>`,
		`<picture><img alt="no src"></picture>`,
		`<img alt="no src">`,
		`<picture><span>x</span><img src="./x.svg"></picture>`,
	} {
		nodes := parseFragmentNodes(t, src)
		if _, err := imageSpecOf(nodes[0]); err == nil {
			t.Errorf("%s: parsed as image", src)
		}
	}
}

func TestCheckBlocksRejectsUnsupportedHTML(t *testing.T) {
	for _, src := range []string{
		`<script>alert(1)</script>`,
		`<div><unknown>x</unknown></div>`,
		`<p>text <img src="a.png" alt="a"></p>`,
		`<details><summary>a</summary><summary>b</summary></details>`,
		`<table><tr><td>ok</td><td><iframe src="x"></iframe></td></tr></table>`,
	} {
		nodes := parseFragmentNodes(t, src)
		count := 0
		if err := checkBlocks(nodes, 1, &count); err == nil {
			t.Errorf("%s: accepted", src)
		}
	}
}

func TestCheckBlocksAcceptsREADMEHeaderAndGallery(t *testing.T) {
	src := `<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./dark.webp">
  <img alt="Hero" src="./light.webp" width="960">
</picture>
<p>
  <a href="https://example.com"><strong>Website</strong></a>
  &nbsp;&middot;&nbsp;
  <a href="./README.zh-CN.md">简体中文</a>
</p>
<p>
  <a href="./latest"><img alt="Latest release" src="./badge.svg"></a>
  <a href="./more"><img alt="More" src="./badge2.svg"></a>
</p>
<br>
<table>
  <tr>
    <td width="50%" align="center" valign="top">
      <picture><img alt="Shot" src="./shot.webp" width="100%"></picture>
      <br>
      <sub><strong>Diff</strong> — side-by-side <span>diffs</span></sub>
    </td>
    <td width="50%" align="center" valign="top">
      <img alt="Other" src="./other.webp">
    </td>
  </tr>
</table>
<details>
<summary><strong>Keys</strong></summary>
<p>body</p>
</details>
</div>`
	nodes := parseFragmentNodes(t, src)
	count := 0
	if err := checkBlocks(nodes, 1, &count); err != nil {
		t.Fatalf("README fixture refused: %v", err)
	}
}

func TestParseWidth(t *testing.T) {
	for _, tc := range []struct {
		in   string
		kind widthKind
		val  float32
	}{
		{"960", widthPx, 960},
		{"200px", widthPx, 200},
		{"100%", widthPercent, 100},
		{"50%", widthPercent, 50},
		{"", widthNone, 0},
		{"wide", widthNone, 0},
		{"0", widthNone, 0},
		{"120%", widthNone, 0},
	} {
		got := parseWidth(tc.in)
		if got.kind != tc.kind || got.val != tc.val {
			t.Errorf("parseWidth(%q) = %+v, want %+v", tc.in, got, tc)
		}
	}
}

func TestPlainTextCollapsesWhitespace(t *testing.T) {
	nodes := parseFragmentNodes(t, `<strong>Keyboard</strong> shortcuts &amp; <em>more</em>`)
	if got := plainText(nodes); got != "Keyboard shortcuts & more" {
		t.Fatalf("plainText = %q", got)
	}
	if !strings.Contains(plainText(parseFragmentNodes(t, `a<br>b`)), "a b") {
		t.Fatal("br not a space")
	}
}
