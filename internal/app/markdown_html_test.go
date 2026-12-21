package app

import (
	"fmt"
	"slices"
	"testing"
)

const testSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="120" height="40" viewBox="0 0 120 40"><rect width="120" height="40" fill="#6e7681"/></svg>`

func htmlReadmeFixture() map[string]string {
	files := map[string]string{
		"README.md": `<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./dark.svg">
  <img alt="Hero image" src="./light.svg" width="400">
</picture>

<p>
  <a href="https://example.com/home"><strong>Website</strong></a>
  &nbsp;&middot;&nbsp;
  <a href="./guide.md">Guide</a>
</p>

<p>
  <a href="https://example.com/latest"><img alt="Latest badge" src="./badge.svg"></a>
</p>

<br>

</div>

<div align="center">

![Centered markdown image](shot.svg)

</div>

## Built

<table>
  <tr>
    <td width="50%" align="center" valign="top">
      <picture><img alt="Shot one" src="./shot.svg" width="100%"></picture>
      <br>
      <sub><strong>Diff</strong> — side-by-side diffs</sub>
    </td>
    <td width="50%" align="center" valign="top">
      <img alt="Shot two" src="./shot.svg">
    </td>
  </tr>
</table>

<details>
<summary><strong>Keyboard shortcuts</strong> — chords</summary>
<br>

| Action | Shortcut |
| --- | --- |
| Keyboard target | <kbd>⌘</kbd> |

</details>
`,
		"guide.md": "# Guide\n",
	}
	for _, name := range []string{"dark.svg", "light.svg", "badge.svg", "shot.svg"} {
		files[name] = testSVG
	}
	return files
}

func openMarkdownPreview(t *testing.T, files map[string]string) (*harness, *doc) {
	t.Helper()
	h := newHarness(t, writeTree(t, files))
	d := h.open("README.md")
	h.tt.Frame()
	h.a.openMarkdownTab(h.a.focus)
	h.tt.Frame()
	return h, d
}

func TestMarkdownPreviewRendersLimitedHTML(t *testing.T) {
	h, _ := openMarkdownPreview(t, htmlReadmeFixture())
	for _, want := range []string{"Website", "Guide", "Centered markdown image", "Built", "side-by-side diffs", "Keyboard shortcuts — chords"} {
		if !h.tt.HasText(want) {
			t.Fatalf("preview missing %q; texts=%q", want, h.tt.Texts())
		}
	}
	for _, raw := range []string{"<div align=", "<picture>", "<a href=", "<table>", "![Centered"} {
		if h.tt.HasText(raw) {
			t.Fatalf("preview shows raw HTML %q", raw)
		}
	}
	// The details body is collapsed until its summary is clicked.
	if h.tt.HasText("Keyboard target") {
		t.Fatalf("details body shown before opening; texts=%q", h.tt.Texts())
	}
	if err := h.tt.Click("Keyboard shortcuts — chords"); err != nil {
		t.Fatalf("click summary: %v", err)
	}
	h.tt.Frame()
	if !h.tt.HasText("Keyboard target") {
		t.Fatalf("details body not shown after opening; texts=%q", h.tt.Texts())
	}

	// A badge is an image inside a link: clicking it follows the HTML
	// link through the app's Markdown link handler.
	if err := h.tt.Click("Latest badge"); err != nil {
		t.Fatalf("click badge: %v", err)
	}
	h.tt.Frame()
	if got := h.tt.OpenedURLs(); !slices.Equal(got, []string{"https://example.com/latest"}) {
		t.Fatalf("opened %q", got)
	}
}

func TestMarkdownPreviewPictureFollowsAppearance(t *testing.T) {
	svg := func(w int) string {
		return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="40" viewBox="0 0 %d 40"><rect width="%d" height="40" fill="#6e7681"/></svg>`, w, w, w)
	}
	h, _ := openMarkdownPreview(t, map[string]string{
		"README.md": `<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./dark.svg">
  <img alt="Hero image" src="./light.svg">
</picture>
`,
		"dark.svg":  svg(260),
		"light.svg": svg(120),
	})
	waitWidth := func(want float32) {
		t.Helper()
		// Frame before reading the box: the image's load lands as a posted
		// signal, and its layout updates on the next frame.
		h.settle(func() bool {
			h.tt.Frame()
			rect, ok := h.tt.Find("Hero image")
			return ok && rect.W == want
		})
	}
	h.tt.SetDark(true)
	waitWidth(260)
	h.tt.SetDark(false)
	waitWidth(120)
}

func TestMarkdownPreviewHTMLFallbackShowsSource(t *testing.T) {
	h, _ := openMarkdownPreview(t, map[string]string{
		"README.md": "<div>\n<script>alert(1)</script>\n</div>\n\nAfter\n",
	})
	if !h.tt.HasText("After") {
		t.Fatal("markdown after the HTML block did not render")
	}
	if !h.tt.HasText("<script>alert(1)</script>") {
		t.Fatalf("unsupported HTML block did not fall back to source; texts=%q", h.tt.Texts())
	}
}

func TestMarkdownPreviewHTMLKeepsMarkdownImage(t *testing.T) {
	h, _ := openMarkdownPreview(t, map[string]string{
		"README.md": "![Inline](shot.svg)\n\n<img alt=\"Standalone\" src=\"shot.svg\">\n",
		"shot.svg":  testSVG,
	})
	for _, want := range []string{"Inline", "Standalone"} {
		if !h.tt.HasText(want) {
			t.Fatalf("image %q missing; texts=%q", want, h.tt.Texts())
		}
	}
}
