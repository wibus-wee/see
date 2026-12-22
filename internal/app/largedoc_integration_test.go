package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/i18n"

	"see/internal/config"
	"see/internal/search"
	"see/internal/workspace"
	"see/locales"
)

func writeLargeUTF8TextFile(t *testing.T, dir, name string, targetBytes int64) (string, int, int, int) {
	t.Helper()
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	// Build a ~64 KiB repeatable UTF-8 chunk so creating a 60 MiB file takes < 100ms.
	const lineLen = 64
	const chunkLines = 1024
	var sb strings.Builder
	sb.Grow(lineLen * chunkLines)
	for i := 0; i < chunkLines; i++ {
		sb.WriteString("2026-12-22 INFO worker processed batch item payload 01234567890\n")
	}
	chunk := sb.String()

	firstLine := 0
	if _, err := f.WriteString("2026-12-22 WARN NEEDLE_MARKER first occurrence at top of log\n"); err != nil {
		t.Fatal(err)
	}
	written := int64(len("2026-12-22 WARN NEEDLE_MARKER first occurrence at top of log\n"))
	lineCount := 1
	midLine := -1

	for written < targetBytes {
		if midLine < 0 && written >= targetBytes/2 {
			midLine = lineCount
			s := "2026-12-22 ERROR NEEDLE_MARKER middle occurrence inside 60MiB log\n"
			if _, err := f.WriteString(s); err != nil {
				t.Fatal(err)
			}
			written += int64(len(s))
			lineCount++
		}
		if _, err := f.WriteString(chunk); err != nil {
			t.Fatal(err)
		}
		written += int64(len(chunk))
		lineCount += chunkLines
	}

	lastLine := lineCount
	if _, err := f.WriteString("2026-12-22 FATAL NEEDLE_MARKER final occurrence at end of log\n"); err != nil {
		t.Fatal(err)
	}
	return path, firstLine, midLine, lastLine
}

func TestLargeDoc60MiBTextViewportAndInFileFinder(t *testing.T) {
	root := t.TempDir()
	const targetSize = int64(60 << 20) // 60 MiB > 48 MiB workspace.MaxSize
	path, firstLine, midLine, lastLine := writeLargeUTF8TextFile(t, root, "server.log", targetSize)

	h := newHarness(t, root)
	h.tt.Resize(1200, 800)
	d := h.open("server.log")
	if d.err != nil {
		t.Fatalf("unexpected open error: %v", d.err)
	}
	if d.largeDoc == nil {
		t.Fatalf("expected 60 MiB UTF-8 file to open in disk-backed largedoc mode (kind=%v)", d.kind)
	}
	if d.buf != nil {
		t.Fatal("disk-backed 60 MiB document must not allocate full in-memory editor.Buffer")
	}
	if d.kind != workspace.Text {
		t.Fatalf("kind = %v, want Text", d.kind)
	}

	// Render the disk-backed text viewport and verify initial page loads bounded lines.
	h.tt.Frame()
	ctrl := h.a.focus.largeControls[d.path]
	if ctrl == nil {
		t.Fatal("expected largeDocControl for disk-backed text viewport")
	}
	h.settleFrames(func() bool { return ctrl.pages[0] != nil })
	if !strings.Contains(ctrl.pages[0].lines[0], "NEEDLE_MARKER first occurrence") {
		t.Fatalf("first viewport line = %q, want NEEDLE_MARKER first occurrence", ctrl.pages[0].lines[0])
	}
	if len(ctrl.pages) > largeDocCachePages {
		t.Fatalf("cached pages = %d, exceeds bound %d", len(ctrl.pages), largeDocCachePages)
	}

	// Verify optional switch to Hex View and back to disk-backed text view.
	if !h.tt.HasText(locales.MsgHEXVIEW()) {
		t.Fatalf("expected optional %q switch button on disk-backed banner", locales.MsgHEXVIEW())
	}
	if err := h.tt.Click(locales.MsgHEXVIEW()); err != nil {
		t.Fatalf("click %q failed: %v", locales.MsgHEXVIEW(), err)
	}
	h.tt.Frame()
	if !h.a.focus.hexPreview[d.path] {
		t.Fatal("expected hexPreview to be enabled after clicking HEX VIEW")
	}
	if err := h.tt.Click(locales.OpenAsText()); err != nil {
		t.Fatalf("click %q failed: %v", locales.OpenAsText(), err)
	}
	h.tt.Frame()
	if h.a.focus.hexPreview[d.path] {
		t.Fatal("expected hexPreview to be disabled after clicking Open as Text")
	}

	// Verify live InFileFinder with LargeDocLineSource finds all 3 markers across 60 MiB.
	findCtrl := h.a.startInFileFind(h.a.focus, d, "NEEDLE_MARKER", search.Options{
		Query:         "NEEDLE_MARKER",
		CaseSensitive: true,
	})
	h.settleFrames(func() bool { return !findCtrl.running && findCtrl.finder != nil && findCtrl.finder.Done() })
	if got := findCtrl.finder.TotalFound(); got != 3 {
		t.Fatalf("TotalFound = %d, want 3", got)
	}
	if ctrl.activeLine != int64(firstLine) {
		t.Fatalf("initial activeLine = %d, want %d", ctrl.activeLine, firstLine)
	}

	// Jump Next -> middle match, Next -> last match, Prev -> middle match.
	m2, ok := h.a.inFileFindNext(h.a.focus, d)
	if !ok || m2.Match.Line != midLine || ctrl.activeLine != int64(midLine) {
		t.Fatalf("Next() = (%+v, %v), activeLine=%d, want line %d", m2, ok, ctrl.activeLine, midLine)
	}
	m3, ok := h.a.inFileFindNext(h.a.focus, d)
	if !ok || m3.Match.Line != lastLine || ctrl.activeLine != int64(lastLine) {
		t.Fatalf("second Next() = (%+v, %v), activeLine=%d, want line %d", m3, ok, ctrl.activeLine, lastLine)
	}
	mPrev, ok := h.a.inFileFindPrev(h.a.focus, d)
	if !ok || mPrev.Match.Line != midLine || ctrl.activeLine != int64(midLine) {
		t.Fatalf("Prev() = (%+v, %v), activeLine=%d, want line %d", mPrev, ok, ctrl.activeLine, midLine)
	}
	if filepath.Clean(d.path) != filepath.Clean(path) {
		t.Fatalf("doc path mismatch: %q vs %q", d.path, path)
	}
}

func TestInFileFinderLiveSnapshotLineSource(t *testing.T) {
	root := writeTree(t, map[string]string{
		"sample.txt": "alpha\nbeta target\ngamma\ndelta target\n",
	})
	h := newHarness(t, root)
	d := h.open("sample.txt")
	st := h.a.focus.eds[d.path]
	if st == nil {
		t.Fatal("missing editor state")
	}

	ctrl := h.a.startInFileFind(h.a.focus, d, "target", search.Options{Query: "target", CaseSensitive: true})
	h.settleFrames(func() bool { return !ctrl.running && ctrl.finder != nil && ctrl.finder.Done() })
	if ctrl.finder.TotalFound() != 2 {
		t.Fatalf("TotalFound = %d, want 2", ctrl.finder.TotalFound())
	}
	if got := st.CursorPos().Line; got != 1 {
		t.Fatalf("cursor line after initial find = %d, want 1", got)
	}
	if _, ok := h.a.inFileFindNext(h.a.focus, d); !ok {
		t.Fatal("inFileFindNext failed")
	}
	if got := st.CursorPos().Line; got != 3 {
		t.Fatalf("cursor line after Next = %d, want 3", got)
	}
}

func TestLargeFileTieredLocalizedBanners(t *testing.T) {
	origLocale := i18n.Locale()
	t.Cleanup(func() { i18n.SetLocaleFunc(func() string { return origLocale }) })

	for _, loc := range []string{"en", "zh-Hans"} {
		t.Run(loc, func(t *testing.T) {
			loc := loc
			i18n.SetLocaleFunc(func() string { return loc })
			msgs := locales.In(loc)

			cases := []struct {
				name       string
				size       int64
				plain      bool
				want       []string
				wantAbsent []string
			}{
				{
					name: "3MiB",
					size: 3 << 20,
					want: []string{msgs.MsgLargeFileFeatureFormatOnSave()},
					wantAbsent: []string{
						msgs.MsgLargeFileFeatureLanguage(),
						msgs.MsgLargeFileFeatureRecovery(),
						msgs.MsgLargeFileFeatureDiskBacked(),
					},
				},
				{
					name:  "5MiB",
					size:  5 << 20,
					plain: true,
					want: []string{
						msgs.MsgLargeFileFeatureFormatOnSave(),
						msgs.MsgLargeFileFeatureLanguage(),
					},
					wantAbsent: []string{
						msgs.MsgLargeFileFeatureRecovery(),
						msgs.MsgLargeFileFeatureDiskBacked(),
					},
				},
				{
					name:  "10MiB",
					size:  10 << 20,
					plain: true,
					want: []string{
						msgs.MsgLargeFileFeatureFormatOnSave(),
						msgs.MsgLargeFileFeatureLanguage(),
						msgs.MsgLargeFileFeatureRecovery(),
					},
					wantAbsent: []string{
						msgs.MsgLargeFileFeatureDiskBacked(),
					},
				},
				{
					name:  "60MiB",
					size:  60 << 20,
					plain: true,
					want: []string{
						msgs.MsgLargeFileFeatureFormatOnSave(),
						msgs.MsgLargeFileFeatureLanguage(),
						msgs.MsgLargeFileFeatureRecovery(),
						msgs.MsgLargeFileFeatureDiskBacked(),
					},
				},
			}
			for _, tc := range cases {
				d := &doc{size: tc.size, plain: tc.plain}
				got := largeFileBannerText(d)
				if got == "" {
					t.Fatalf("%s (%s): expected non-empty banner", tc.name, loc)
				}
				for _, w := range tc.want {
					if !strings.Contains(got, w) {
						t.Errorf("%s (%s): banner %q missing expected feature %q", tc.name, loc, got, w)
					}
				}
				for _, absent := range tc.wantAbsent {
					if strings.Contains(got, absent) {
						t.Errorf("%s (%s): banner %q unexpectedly mentions %q", tc.name, loc, got, absent)
					}
				}
			}
		})
	}

	// Verify live rendered UI displays the localized 3 MiB banner.
	i18n.SetLocaleFunc(func() string { return "en" })
	root := t.TempDir()
	content := strings.Repeat("0123456789abcdef\n", (3<<20)/17+10)
	if err := os.WriteFile(filepath.Join(root, "three.txt"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{ConfirmClose: true, Language: "en"}
	h := newHarnessWithConfig(t, root, cfg)
	d := h.open("three.txt")
	h.tt.Frame()
	wantBanner := largeFileBannerText(d)
	if !h.tt.HasText(wantBanner) {
		t.Fatalf("UI missing localized 3 MiB banner %q (size=%d)", wantBanner, d.size)
	}
	if fmt.Sprintf("%d", d.size) == "0" {
		t.Fatal("unexpected zero doc size")
	}
}
