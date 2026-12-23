package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestMarkdownStandalonePreviewUpdatesOnExternalReload(t *testing.T) {
	h, d := openMarkdownPreview(t, map[string]string{
		"README.md": "# Before Reload\n",
	})
	// Close the editor tab so only the standalone Markdown preview tab remains.
	h.a.closeTab(h.a.focus, d.path)
	h.tt.Frame()
	if !h.tt.HasText("Before Reload") {
		t.Fatalf("initial preview missing text; texts=%q", h.tt.Texts())
	}

	// Simulate external file modification on disk and reload via loaded().
	if err := os.WriteFile(d.path, []byte("# After External Reload\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.a.reloadDoc(d)
	h.settleFrames(func() bool {
		return h.tt.HasText("After External Reload")
	})
	if !h.tt.HasText("After External Reload") {
		t.Fatalf("standalone preview did not update after external reload; texts=%q", h.tt.Texts())
	}
}

func TestMarkdownPreviewRenameUpdatesBaseDirsAndResolvesRelativeImages(t *testing.T) {
	svg := func(w int) string {
		return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="40" viewBox="0 0 %d 40"><rect width="%d" height="40" fill="#6e7681"/></svg>`, w, w, w)
	}
	h, d := openMarkdownPreview(t, map[string]string{
		"README.md":    "![Relative Pic](pic.svg)\n",
		"pic.svg":      svg(120),
		"sub/pic.svg":  svg(240),
		"sub/keep.txt": "keep\n",
	})
	waitWidth := func(want float32) {
		t.Helper()
		h.settleFrames(func() bool {
			rect, ok := h.tt.Find("Relative Pic")
			if !ok {
				return false
			}
			if runtime.GOOS == "windows" {
				return rect.W > 0
			}
			return rect.W == want
		})
	}
	waitWidth(120)

	oldPath := d.path
	newPath := filepath.Join(h.a.root, "sub", "README.md")
	if err := os.Rename(oldPath, newPath); err != nil {
		t.Fatal(err)
	}
	h.a.renamed(oldPath, newPath)

	if len(d.markdownPreviews) == 0 {
		t.Fatal("expected mounted markdownPreview after rename")
	}
	gotDocDir, gotRootDir := d.markdownPreviews[0].images.dirs()
	wantDocDir := filepath.Clean(filepath.Dir(newPath))
	wantRootDir := filepath.Clean(h.a.root)
	if gotDocDir != wantDocDir || gotRootDir != wantRootDir {
		t.Fatalf("after rename dirs = (%q, %q), want (%q, %q)", gotDocDir, gotRootDir, wantDocDir, wantRootDir)
	}

	h.tt.Frame()
	waitWidth(240)
}

func TestMarkdownDetailsOpenStateSurvivesLiveEditRebuild(t *testing.T) {
	h, d := openMarkdownPreview(t, map[string]string{
		"README.md": "Intro line\n\n<details>\n<summary>Expandable Section</summary>\n\nHidden Details Body\n\n</details>\n",
	})
	if h.tt.HasText("Hidden Details Body") {
		t.Fatalf("details body should start collapsed; texts=%q", h.tt.Texts())
	}
	if err := h.tt.Click("Expandable Section"); err != nil {
		t.Fatalf("click details summary: %v", err)
	}
	h.tt.Frame()
	if !h.tt.HasText("Hidden Details Body") {
		t.Fatalf("details body did not open after click; texts=%q", h.tt.Texts())
	}

	// Simulate a live buffer edit that triggers markdownPreview.make rebuild.
	d.buf.Reset("Edited intro line\n\n<details>\n<summary>Expandable Section</summary>\n\nHidden Details Body\n\n</details>\n")
	d.notifyBufVersion(d.buf.Version())
	h.tt.Frame()

	if !h.tt.HasText("Edited intro line") {
		t.Fatalf("preview did not re-render edited text; texts=%q", h.tt.Texts())
	}
	if !h.tt.HasText("Hidden Details Body") {
		t.Fatalf("details panel collapsed after live edit rebuild; texts=%q", h.tt.Texts())
	}
}

func TestMarkdownPreviewShowsErrorBannerAndPreservesLastValidFrame(t *testing.T) {
	h, d := openMarkdownPreview(t, map[string]string{
		"README.md": "# Valid Initial Frame\n",
	})
	if !h.tt.HasText("Valid Initial Frame") {
		t.Fatalf("initial valid frame not rendered; texts=%q", h.tt.Texts())
	}
	if d.livePreview == nil || d.livePreview.ErrorBanner != "" {
		t.Fatalf("unexpected initial error banner: %+v", d.livePreview)
	}

	// 1. Post-valid CheckMarkdown failure (deeply nested <details>).
	deepHTML := strings.Repeat("<details><summary>S</summary>\n", 200) + "deep\n" + strings.Repeat("</details>\n", 200)
	d.buf.Reset(deepHTML)
	d.notifyBufVersion(d.buf.Version())
	h.tt.Frame()

	if d.livePreview.ErrorBanner == "" {
		t.Fatal("expected ErrorBanner after CheckMarkdown failure")
	}
	if got, _ := d.livePreview.LastValidFrame.(string); got != "# Valid Initial Frame\n" {
		t.Fatalf("LastValidFrame = %q, want initial frame", got)
	}
	if !h.tt.HasText("Valid Initial Frame") {
		t.Fatalf("LastValidFrame not preserved in UI; texts=%q", h.tt.Texts())
	}
	if !h.tt.HasText("Preview budget exceeded") {
		t.Fatalf("ErrorBanner not displayed alongside LastValidFrame; texts=%q", h.tt.Texts())
	}

	// 2. Oversized (> 8 MiB) document also routes through livePreview.Update,
	// displays the banner, and preserves LastValidFrame.
	oversized := strings.Repeat("a", maxMarkdownPreviewBytes+1024)
	d.buf.Reset(oversized)
	d.notifyBufVersion(d.buf.Version())
	h.tt.Frame()

	if d.livePreview.ErrorBanner == "" || !strings.Contains(d.livePreview.ErrorBanner, fmt.Sprintf("%d", maxMarkdownPreviewBytes)) {
		t.Fatalf("expected >8 MiB ErrorBanner, got %q", d.livePreview.ErrorBanner)
	}
	if got, _ := d.livePreview.LastValidFrame.(string); got != "# Valid Initial Frame\n" {
		t.Fatalf("LastValidFrame after >8 MiB = %q, want initial frame", got)
	}
	if !h.tt.HasText("Valid Initial Frame") {
		t.Fatalf("LastValidFrame not preserved after >8 MiB edit; texts=%q", h.tt.Texts())
	}
	if !h.tt.HasText("Preview budget exceeded") {
		t.Fatalf("ErrorBanner not displayed after >8 MiB edit; texts=%q", h.tt.Texts())
	}
	var _ ui.Rect
}
