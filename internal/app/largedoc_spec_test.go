package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"

	"see/internal/config"
	"see/internal/encoding"
	"see/internal/hexview"
	"see/internal/workspace"
	"see/locales"
)

func TestMultiGiBHexViewBoundedViewportNoFullSlice(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "giant.bin")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	// 4 GiB sparse file (> 268M rows) — old O(count) make([]int, count) would OOM/crash.
	const size = int64(4 << 30)
	if err := f.Truncate(size); err != nil {
		f.Close()
		t.Skipf("sparse truncate unsupported: %v", err)
	}
	if _, err := f.WriteAt([]byte("MAGIC-2G"), 2<<30); err != nil {
		f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	h := newHarness(t, root)
	d := h.open("giant.bin")
	if d.kind != workspace.TooLarge {
		t.Fatalf("kind = %v, want TooLarge", d.kind)
	}
	// TooLarge banner offers one-click switch to hex view.
	if err := h.tt.Click(locales.MsgHEXVIEW()); err != nil {
		t.Fatalf("expected %q action button on TooLarge banner: %v", locales.MsgHEXVIEW(), err)
	}
	h.tt.Frame()
	h.settle(func() bool { return d.hex != nil && len(d.hex.pages) > 0 })
	if len(d.hex.pages) > 2 {
		t.Fatalf("expected O(viewport) initial pages, got %d", len(d.hex.pages))
	}

	// Jump deep to 2 GiB (0x80000000): virtualized scroll window moves cleanly without scanning.
	control := h.a.focus.hexControls[d.path]
	control.jump = "80000000"
	h.a.jumpHex(control, size)
	h.tt.Frame()
	targetPage := (int64(2<<30) / hexview.PageBytes) * hexview.PageBytes
	h.settle(func() bool { return d.hex.pages[targetPage] != nil })
	page := d.hex.pages[targetPage]
	if page == nil || !strings.HasPrefix(string(page.data), "MAGIC-2G") {
		t.Fatalf("expected page at 2 GiB to contain MAGIC-2G, got %v", page)
	}
}

func TestHexViewFillsViewportWithoutBottomGap(t *testing.T) {
	root := t.TempDir()
	// ~682 KiB file (> 43k rows), matching a lockfile scrolled mid-file.
	data := make([]byte, 682*1024)
	for i := range data {
		data[i] = byte('a' + i%26)
	}
	path := filepath.Join(root, "lock.yaml")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, root)
	h.tt.Resize(1200, 800)
	d := h.open("lock.yaml")
	g := h.a.focus
	if g.hexPreview == nil {
		g.hexPreview = map[string]bool{}
	}
	g.hexPreview[d.path] = true
	g.touch()
	h.tt.Frame()
	h.settle(func() bool { return d.hex != nil && len(d.hex.pages) > 0 })

	control := g.hexControls[d.path]
	if control == nil || control.list == nil {
		t.Fatal("expected hex view to use native virtualized ui.List")
	}
	// Scroll mid-file around 0x2A10.
	control.list.ScrollTo(0x2A1, 0)
	h.tt.Frame()
	h.settle(func() bool { return d.hex.pages[0] != nil })
	h.tt.Frame()

	listRect, ok := h.tt.Find(locales.MsgFileBytes())
	if !ok || listRect.H < 300 {
		t.Fatalf("unexpected hex list rect: ok=%v rect=%+v", ok, listRect)
	}
	first, last := control.list.Visible()
	if last <= first {
		t.Fatalf("invalid visible row range: [%d, %d)", first, last)
	}
	digits := hexOffsetDigits(d.size)
	firstLabel := fmt.Sprintf("%0*X", digits, int64(first)*hexview.RowBytes)
	nextLabel := fmt.Sprintf("%0*X", digits, int64(first+1)*hexview.RowBytes)
	lastLabel := fmt.Sprintf("%0*X", digits, int64(last-1)*hexview.RowBytes)

	rFirst, ok1 := h.tt.Find(firstLabel)
	rNext, ok2 := h.tt.Find(nextLabel)
	rLast, ok3 := h.tt.Find(lastLabel)
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("missing rendered offset rows: first(%s)=%v next(%s)=%v last(%s)=%v", firstLabel, ok1, nextLabel, ok2, lastLabel, ok3)
	}
	if pitch := rNext.Y - rFirst.Y; pitch < hexRowHeight-0.5 || pitch > hexRowHeight+0.5 {
		t.Fatalf("row pitch = %.2f, want %.2f", pitch, hexRowHeight)
	}
	if bottom := rLast.Y + hexRowHeight; bottom < listRect.Y+listRect.H-1 {
		t.Fatalf("bottom blank gap detected: last row bottom=%.2f < list bottom=%.2f", bottom, listRect.Y+listRect.H)
	}
}

func TestBinaryLogOpenAsReadOnlyTextFromHexView(t *testing.T) {
	root := t.TempDir()
	logBytes := []byte("transforming (17) \x1b[2m\x00commonjsHelpers.js\x1b[22m\n")
	if err := os.WriteFile(filepath.Join(root, "turbo-build.log"), logBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, root)
	d := h.open("turbo-build.log")
	if d.kind != workspace.Binary {
		t.Fatalf("kind = %v, want Binary due to NUL byte", d.kind)
	}
	h.tt.Frame()
	if !h.tt.HasText(locales.OpenAsText()) {
		t.Fatalf("expected %q button in hex toolbar for binary log file", locales.OpenAsText())
	}

	if err := h.tt.Click(locales.OpenAsText()); err != nil {
		t.Fatalf("click %q failed: %v", locales.OpenAsText(), err)
	}
	h.settle(func() bool { return !d.loading && d.kind == workspace.Text && d.buf != nil })
	h.tt.Frame()

	if !d.lossy {
		t.Fatal("expected lossy=true after opening binary file as text")
	}
	got := d.buf.String()
	if strings.ContainsRune(got, 0) {
		t.Fatalf("opened text still contains raw NUL byte: %q", got)
	}
	if !strings.Contains(got, "\uFFFDcommonjsHelpers.js") {
		t.Fatalf("expected NUL replaced with U+FFFD, got %q", got)
	}
	st := h.a.focus.eds[d.path]
	if st == nil || !st.ReadOnly {
		t.Fatalf("expected read-only editor state, got %+v", st)
	}
	if h.a.saveDoc(d, false) {
		t.Fatal("saveDoc allowed overwriting binary file opened as read-only text")
	}
	if !h.a.canViewBytes(d.path) {
		t.Fatal("expected hex view toggle to remain available after opening binary file as text")
	}
}

func TestAppEncodingLosslessRoundTripAndMostlyUTF8ReadOnlyGuard(t *testing.T) {
	root := t.TempDir()
	// 1. GB18030 file auto-decodes losslessly and saves back in GB18030.
	gbPath := filepath.Join(root, "notes.gb")
	gbEnc := simplifiedchinese.GB18030.NewEncoder()
	gbBytes, _, err := transform.Bytes(gbEnc, []byte("初始中文内容\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gbPath, gbBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. Mostly-UTF-8 file with 2 broken bytes stays BadEncoding until ShowReplacement (lossy read-only).
	mostlyPath := filepath.Join(root, "mostly.txt")
	mostlyBytes := append([]byte(strings.Repeat("汉字有效字符", 500)), 0x80, 0x81)
	if err := os.WriteFile(mostlyPath, mostlyBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := config.Load(filepath.Join(t.TempDir(), "config.json"))
	cfg.Language = "zh-Hans"
	h := newHarnessWithConfig(t, root, cfg)

	dGB := h.open("notes.gb")
	if dGB.kind != workspace.Text || dGB.charset != encoding.CharsetGB18030 {
		t.Fatalf("GB18030 doc = (kind=%v, charset=%q)", dGB.kind, dGB.charset)
	}
	if dGB.buf.String() != "初始中文内容\n" {
		t.Fatalf("decoded text = %q", dGB.buf.String())
	}
	dGB.buf.Set("修改后中文\n")
	if !h.a.saveDoc(dGB, false) {
		t.Fatalf("failed saving edited GB18030 document: %+v", h.feedback)
	}
	savedRaw, err := os.ReadFile(gbPath)
	if err != nil {
		t.Fatal(err)
	}
	wantRaw, _, _ := transform.Bytes(simplifiedchinese.GB18030.NewEncoder(), []byte("修改后中文\n"))
	if string(savedRaw) != string(wantRaw) {
		t.Fatalf("saved raw bytes mismatch GB18030 round-trip")
	}

	// Mostly-UTF-8 file stays BadEncoding initially (never guessed as legacy codepage!).
	dMostly := h.open("mostly.txt")
	if dMostly.kind != workspace.BadEncoding {
		t.Fatalf("mostly-UTF-8 file kind = %v, want BadEncoding", dMostly.kind)
	}
	// Switching to lossy replacement view allows reading but blocks saveDoc overwrite.
	dMostly.lossy = true
	h.a.reloadDoc(dMostly)
	h.settle(func() bool { return !dMostly.loading && dMostly.buf != nil })
	dMostly.buf.Set("tampered")
	if h.a.saveDoc(dMostly, false) {
		t.Fatal("saveDoc allowed overwriting lossy document")
	}
}

func TestMemoryReclaimOnHiddenWindowAndLargeDocSkipLinearize(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "big.bin")
	if err := os.WriteFile(p, []byte("hello world"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, root)
	d := h.open("big.bin")
	d.hex = &hexState{
		pages:    map[int64]*hexPage{0: {data: make([]byte, 4096)}},
		revision: ui.NewSignal(uint64(0)),
	}
	d.markdownText = "# cached markdown"
	d.markdownCached = true

	evicted, _ := h.a.reclaimIdleMemory(true)
	if evicted != 1 || len(d.hex.pages) != 0 || d.markdownCached || d.markdownText != "" {
		t.Fatalf("reclaimIdleMemory did not clear caches: evicted=%d pages=%d md=%v", evicted, len(d.hex.pages), d.markdownCached)
	}

	// Large doc recovery guard (> maxRecoveryBytes) removes recovery instead of blocking.
	bigDocPath := filepath.Join(root, "large.txt")
	if err := os.WriteFile(bigDocPath, []byte("seed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bigDoc := h.open("large.txt")
	bigText := strings.Repeat("0123456789abcdef", (maxRecoveryBytes/16)+100)
	bigDoc.buf.Set(bigText)
	h.a.cacheRecovery(bigDoc)
	if name, err := recoveryPath(root, bigDocPath); err == nil {
		if _, err := os.Stat(name); err == nil {
			t.Fatal(fmt.Sprintf("recovery file written despite exceeding %d byte budget", maxRecoveryBytes))
		}
	}
}
