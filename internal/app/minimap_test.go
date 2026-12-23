package app

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/syntaxhl"
	"see/internal/theme"
	"see/locales"
)

func minimapSource(lines int) string {
	var b strings.Builder
	b.WriteString("package big\n\nimport \"fmt\"\n\n")
	for i := 4; i < lines; i += 6 {
		fmt.Fprintf(&b, "// F%d prints its number.\nfunc F%d(n int) string {\n\tif n > %d {\n\t\treturn fmt.Sprint(n)\n\t}\n}\n", i, i, i)
	}
	return b.String()
}

func insertLine(d *doc, line int, text string) {
	off := d.buf.Snapshot().LineStart(line)
	s := d.buf.String()
	d.buf.Set(s[:off] + text + s[off:])
}

func absDiff(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }

func minimapReady(h *harness, g *group, d *doc) *minimap {
	h.t.Helper()
	guard := time.After(time.Minute)
	for {
		// A document edited through its buffer directly only signals the
		// minimap's reactive effect once an editor is mounted and synced.
		if st := g.eds[d.path]; st != nil {
			st.Refresh()
		}
		h.tt.Frame()
		m := g.minimaps[d.path]
		if m != nil && m.bmp != nil && !m.busy && m.version == d.buf.Version() && m.language == d.buf.Language() {
			return m
		}
		select {
		case fn := <-h.q:
			fn()
			h.ran++
		case <-time.After(time.Millisecond):
		case <-guard:
			if m == nil {
				h.t.Fatal("minimap was never created")
			}
			h.t.Fatalf("minimap not ready: bmp=%v busy=%v version=%d want=%d language=%v want=%v",
				m.bmp != nil, m.busy, m.version, d.buf.Version(), m.language, d.buf.Language())
		}
	}
}

func TestMinimapRendersAfterLanguageChanges(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte(strings.Repeat("# Heading\nSome text.\n\n", 300)), 0o644); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, root)
	d := h.open("README.md")
	g := h.a.focus
	m := minimapReady(h, g, d)
	if m.language != d.buf.Language() {
		t.Fatalf("minimap language = %v, want %v", m.language, d.buf.Language())
	}

	h.a.selectDocumentLanguage(d, nil)
	m = minimapReady(h, g, d)
	if m.language != nil {
		t.Fatalf("minimap language after switching to plain text = %v, want nil", m.language)
	}
}

func TestMinimapScrollsLargeFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "big.go"), []byte(minimapSource(60000)), 0o644); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, root)
	d := h.open("big.go")
	g, st := h.a.focus, h.a.activeEditor()
	m := minimapReady(h, g, d)
	info, ok := h.tt.AccessNamed(locales.MinimapLabel())
	if !ok {
		t.Fatal("no minimap")
	}
	r := info.Bounds
	if r.W != minimapWidth || r.X+r.W < harnessWidth-1 {
		t.Fatalf("minimap bounds %+v", r)
	}
	if m.to-m.from > minimapMaxLines || m.from != 0 {
		t.Fatalf("rendered lines %d-%d of a %d-line file", m.from, m.to, d.buf.LineCount())
	}

	// A press below the view box jumps there; the box follows the drag.
	h.tt.Press(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H - 4}, 0)
	h.tt.Frame()
	bottom := st.ScrollY()
	if max := st.LineTop(d.buf.LineCount()) - st.ViewportHeight(); bottom < max*0.95 {
		t.Fatalf("press near the end scrolled to %v of %v", bottom, max)
	}
	h.tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	h.tt.Frame()
	h.tt.Release(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	h.tt.Frame()
	mid := st.ScrollY()
	if mid <= 0 || mid >= bottom {
		t.Fatalf("drag to the middle scrolled to %v (bottom %v)", mid, bottom)
	}
	m = minimapReady(h, g, d)
	first, _ := st.VisibleLines()
	if first < m.from || first >= m.to || m.to-m.from > minimapMaxLines {
		t.Fatalf("rendered %d-%d around line %d", m.from, m.to, first)
	}

	h.tt.Wheel(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, 0, 120, false, 0)
	h.tt.Frame()
	if st.ScrollY() <= mid {
		t.Fatalf("wheel over the minimap did not scroll the editor: %v", st.ScrollY())
	}
}

func TestMinimapMarksAndSetting(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.go": minimapSource(400)})
	h := newHarness(t, root)
	h.readGit()
	d := h.open("a.go")
	g, st := h.a.focus, h.a.activeEditor()
	h.settle(func() bool { return d.gitChanges != nil })
	line := 4
	insertLine(d, line, "// added\n")
	st.Refresh()
	h.settleFrames(func() bool { return d.gitChanges != nil && len(d.gitChanges.Hunks()) == 1 })
	m := minimapReady(h, g, d)

	info, _ := h.tt.AccessNamed(locales.MinimapLabel())
	r := info.Bounds
	px := h.tt.Image().RGBAAt(int(r.X+3), int(r.Y+float32(line)*minimapRow+1))
	if want := h.a.edTheme.Added; absDiff(px.R, want.R)+absDiff(px.G, want.G)+absDiff(px.B, want.B) > 40 {
		t.Fatalf("Git change mark %v, want about %v", px, want)
	}

	d.diagnosticVersion = d.buf.Version()
	d.diagnostics = []editor.Diagnostic{{Start: d.buf.Snapshot().LineStart(10), End: d.buf.Snapshot().LineStart(10) + 3, Severity: editor.SeverityError}}
	st.Find("F100(")
	h.settle(func() bool { h.tt.Frame(); return !m.matchBusy && m.matchKey.query == "F100(" })
	if len(m.diagLines) != 1 || m.diagLines[0].line != 10 {
		t.Fatalf("diagnostic marks: %+v", m.diagLines)
	}
	if len(m.matches) != 1 || !strings.Contains(d.buf.Line(m.matches[0]), "F100(") {
		t.Fatalf("match marks: %v", m.matches)
	}

	h.a.cfg.HideMinimap = true
	h.a.settingsChanged()
	h.tt.Frame()
	if _, ok := h.tt.AccessNamed(locales.MinimapLabel()); ok {
		t.Fatal("hidden minimap still shows")
	}
	h.a.cfg.HideMinimap = false
	h.a.settingsChanged()
	h.tt.Frame()
	if _, ok := h.tt.AccessNamed(locales.MinimapLabel()); !ok {
		t.Fatal("minimap did not come back")
	}
}

func TestMinimapLayout(t *testing.T) {
	l := layoutMinimap(100, 600, 0, 300, 1500)
	if l.off != 0 || l.boxY != 0 || l.track != 300 || l.boxH != 60 {
		t.Fatalf("short file: %+v", l)
	}
	if y := l.scrollFor(l.track - l.boxH); y != l.maxScroll {
		t.Fatalf("scrollFor end: %v", y)
	}
	l = layoutMinimap(10000, 600, 75000, 900, 150000)
	if l.boxY <= 0 || l.boxY >= l.track-l.boxH || l.off <= 0 {
		t.Fatalf("long file: %+v", l)
	}
	if got := l.scrollFor(l.boxY); got < 74999 || got > 75001 {
		t.Fatalf("round trip: %v", got)
	}
}

// TestMinimapScreenshots writes the editor with its minimap in light and
// dark to SEE_MINIMAP_SHOTS, for review.
func TestMinimapScreenshots(t *testing.T) {
	dir := os.Getenv("SEE_MINIMAP_SHOTS")
	if dir == "" {
		t.Skip("SEE_MINIMAP_SHOTS not set")
	}
	src, err := os.ReadFile("editor_area.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, dark := range []bool{false, true} {
		h := newHarness(t, gitRepo(t, map[string]string{"editor_area.go": string(src)}))
		h.tt.SetDark(dark)
		h.readGit()
		d := h.open("editor_area.go")
		g, st := h.a.focus, h.a.activeEditor()
		h.settle(func() bool { return d.gitChanges != nil })
		insertLine(d, 60, "\t// Minimap preview edit.\n")
		d.diagnosticVersion = d.buf.Version()
		d.diagnostics = []editor.Diagnostic{
			{Start: d.buf.Snapshot().LineStart(140), End: d.buf.Snapshot().LineStart(140) + 4, Severity: editor.SeverityError},
			{Start: d.buf.Snapshot().LineStart(260), End: d.buf.Snapshot().LineStart(260) + 4, Severity: editor.SeverityWarning},
		}
		st.SetDiagnostics(d.diagnosticVersion, d.diagnostics)
		st.Find("minimap")
		st.SetScrollY(st.LineTop(200))
		m := minimapReady(h, g, d)
		h.settle(func() bool {
			h.tt.Frame()
			return !m.matchBusy && m.matchKey.query != "" && len(d.gitChanges.Hunks()) > 0
		})
		h.tt.Frame()
		name := "minimap-light.png"
		if dark {
			name = "minimap-dark.png"
		}
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
}

func drawMinimapReference(text editor.Snapshot, lang *editor.Language, t *editor.Theme, from, to int) *image.RGBA {
	const cols = (minimapWidth - minimapPadX - 4) / minimapCol
	img := image.NewRGBA(image.Rect(0, 0, minimapWidth*minimapDensity, max(1, to-from)*minimapRow*minimapDensity))
	var hl editor.Highlighter
	if lang != nil && lang.Tokenizer != nil {
		hl = editor.NewTokenHighlighter(lang.Tokenizer, text)
	}
	if hl != nil && !hl.Highlight(to-1, 2*time.Second) {
		hl = nil
	}
	tab := 4
	if lang != nil && lang.TabSize > 0 {
		tab = lang.TabSize
	}
	plain := t.Text
	var toks []editor.Token
	for i := from; i < to; i++ {
		line := text.Line(i)
		toks = toks[:0]
		if hl != nil {
			toks, _ = hl.Tokens(i, line, toks)
		}
		y := (i - from) * minimapRow * minimapDensity
		col, tok := 0, 0
		for off := 0; off < len(line) && col < cols; {
			r, n := utf8.DecodeRuneInString(line[off:])
			for tok < len(toks) && toks[tok].End <= off {
				tok++
			}
			switch r {
			case ' ':
				col++
			case '\t':
				col += tab - col%tab
			default:
				c := plain
				if tok < len(toks) {
					c = t.TokenColor(toks[tok].Kind)
				}
				fillMinimap(img, minimapPadX+col*minimapCol, y, c)
				col++
			}
			off += n
		}
	}
	return img
}

func TestMinimapExactParitySmallFile(t *testing.T) {
	var b strings.Builder
	b.WriteString("package small\n\n/*\n")
	// Start a multiline block comment more than DefaultLookbackLines above `from`
	// so only exact lexing from line 0 produces comment-colored pixels at `from`.
	for i := 0; i < syntaxhl.DefaultLookbackLines+40; i++ {
		fmt.Fprintf(&b, "block comment line %d\n", i)
	}
	b.WriteString("still in comment\n*/\n")
	b.WriteString("var raw = `multiline\n\traw string\nwith func keyword inside`\n")
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&b, "func f%d(x int) int {\n\treturn x + %d\n}\n", i, i)
	}
	src := b.String()
	if int64(len(src)) > syntaxhl.DefaultExactLimit {
		t.Fatalf("fixture size %d exceeds DefaultExactLimit %d", len(src), syntaxhl.DefaultExactLimit)
	}

	buf := editor.NewBuffer(src)
	lang := editor.LanguageFor("small.go")
	buf.SetLanguage(lang)
	_, th := theme.New(ui.LightTheme(), 1)
	snap := buf.Snapshot()

	from := syntaxhl.DefaultLookbackLines + 20
	to := snap.LineCount()
	got := drawMinimap(snap, lang, th, from, to)
	want := drawMinimapReference(snap, lang, th, from, to)
	if got.Rect != want.Rect || got.Stride != want.Stride || !bytes.Equal(got.Pix, want.Pix) {
		t.Fatalf("drawMinimap RGBA pixels differ from full-prefix TokenHighlighter on small file (lines %d-%d)", from, to)
	}
}

func TestMinimapBoundedLookbackLargeFile(t *testing.T) {
	var b strings.Builder
	const totalLines = 16000
	const from = 10000
	const to = from + minimapMaxLines
	const longLineIdx = from + 10
	for i := 0; i < totalLines; i++ {
		if i == longLineIdx {
			b.WriteString(strings.Repeat("x", minimapMaxTokenize+50))
			b.WriteByte('\n')
			continue
		}
		fmt.Fprintf(&b, "line_%05d := %d // padding to push total file bytes well above 512 KiB\n", i, i)
	}
	src := b.String()
	if int64(len(src)) <= syntaxhl.DefaultExactLimit {
		t.Fatalf("fixture size %d must exceed DefaultExactLimit %d", len(src), syntaxhl.DefaultExactLimit)
	}

	var calls int
	var firstLine, lastLine string
	var firstState uint64
	var stateBeforeLong, stateAfterLong uint64
	mockTok := editor.TokenizerFunc(func(line string, state uint64, dst []editor.Token) ([]editor.Token, uint64) {
		if calls == 0 {
			firstLine = line
			firstState = state
		}
		lastLine = line
		calls++
		if strings.HasPrefix(line, fmt.Sprintf("line_%05d ", longLineIdx-1)) {
			stateBeforeLong = 42
			return append(dst, editor.Token{End: len(line), Kind: editor.TokenKeyword}), 42
		}
		if strings.HasPrefix(line, fmt.Sprintf("line_%05d ", longLineIdx+1)) {
			stateAfterLong = state
		}
		return append(dst, editor.Token{End: len(line), Kind: editor.TokenComment}), state + 1
	})

	buf := editor.NewBuffer(src)
	lang := &editor.Language{Name: "Mock", Tokenizer: mockTok}
	_, th := theme.New(ui.LightTheme(), 1)
	snap := buf.Snapshot()

	img := drawMinimap(snap, lang, th, from, to)

	maxCalls := (to - from) + syntaxhl.DefaultLookbackLines
	if calls > maxCalls {
		t.Fatalf("Tokenize called %d times, want <= %d", calls, maxCalls)
	}
	// One line in [from, to) exceeds minimapMaxTokenize so it must be skipped.
	if calls != maxCalls-1 {
		t.Fatalf("Tokenize called %d times, want %d (skipping 1 long line)", calls, maxCalls-1)
	}
	wantFirstPrefix := fmt.Sprintf("line_%05d ", from-syntaxhl.DefaultLookbackLines)
	if !strings.HasPrefix(firstLine, wantFirstPrefix) {
		t.Fatalf("first tokenized line = %q, want prefix %q", firstLine, wantFirstPrefix)
	}
	if firstState != 0 {
		t.Fatalf("first tokenized state = %d, want 0", firstState)
	}
	wantLastPrefix := fmt.Sprintf("line_%05d ", to-1)
	if !strings.HasPrefix(lastLine, wantLastPrefix) {
		t.Fatalf("last tokenized line = %q, want prefix %q", lastLine, wantLastPrefix)
	}
	if stateAfterLong != stateBeforeLong {
		t.Fatalf("state after >10000-byte line = %d, want preserved state %d", stateAfterLong, stateBeforeLong)
	}
	// Verify the >10000-byte line was painted with plain text color rather than comment color.
	y := (longLineIdx - from) * minimapRow * minimapDensity
	gotPx := img.RGBAAt(minimapPadX*minimapDensity, y)
	plainImg := image.NewRGBA(image.Rect(0, 0, minimapWidth*minimapDensity, minimapRow*minimapDensity))
	fillMinimap(plainImg, minimapPadX, 0, th.Text)
	wantPx := plainImg.RGBAAt(minimapPadX*minimapDensity, 0)
	if gotPx != wantPx {
		t.Fatalf("long line pixel = %v, want plain %v", gotPx, wantPx)
	}
}

func TestMinimapRestartsAndPlainText(t *testing.T) {
	files, err := editor.ParsePatch(`--- a/app.go
+++ b/app.go
@@ -1,2 +1,2 @@
-/* open block comment
+/* still open block comment
  inside comment
@@ -20,2 +20,2 @@
-func a() {}
+func b() {}
 return
`)
	if err != nil {
		t.Fatal(err)
	}
	d := &editor.DiffState{}
	d.SetPatch(files[0])
	snap := d.New.Snapshot()
	if restarts := snap.Restarts(); len(restarts) < 2 {
		t.Fatalf("expected at least 2 restarts from patch, got %v", restarts)
	}

	var states []uint64
	mockTok := editor.TokenizerFunc(func(line string, state uint64, dst []editor.Token) ([]editor.Token, uint64) {
		states = append(states, state)
		return append(dst, editor.Token{End: len(line), Kind: editor.TokenKeyword}), state + 1
	})
	_, th := theme.New(ui.LightTheme(), 1)
	lang := &editor.Language{Name: "Mock", Tokenizer: mockTok}

	got := drawMinimap(snap, lang, th, 0, snap.LineCount())
	want := drawMinimapReference(snap, lang, th, 0, snap.LineCount())
	if !bytes.Equal(got.Pix, want.Pix) {
		t.Fatalf("drawMinimap with Restarts differs from TokenHighlighter reference")
	}
	for _, r := range snap.Restarts() {
		if r < len(states) && states[r] != 0 {
			t.Fatalf("line %d is in Restarts() but received state %d, want 0", r, states[r])
		}
	}

	// Plain-text rendering when lang == nil or lang.Tokenizer == nil.
	nilLang := drawMinimap(snap, nil, th, 0, snap.LineCount())
	nilTok := drawMinimap(snap, &editor.Language{Name: "Plain"}, th, 0, snap.LineCount())
	if !bytes.Equal(nilLang.Pix, nilTok.Pix) {
		t.Fatalf("nil language and nil Tokenizer rendered different pixels")
	}
}

func BenchmarkMinimapRender(b *testing.B) {
	buf := editor.NewBuffer(minimapSource(200000))
	buf.SetLanguage(editor.LanguageFor("big.go"))
	_, t := theme.New(ui.LightTheme(), 1)
	snap, lang := buf.Snapshot(), buf.Language()
	for b.Loop() {
		drawMinimap(snap, lang, t, 100000, 100000+minimapMaxLines)
	}
}

func BenchmarkMinimapRenderOffsets(b *testing.B) {
	buf := editor.NewBuffer(minimapSource(200000))
	buf.SetLanguage(editor.LanguageFor("big.go"))
	_, t := theme.New(ui.LightTheme(), 1)
	snap, lang := buf.Snapshot(), buf.Language()
	for _, from := range []int{0, 100000, 198800} {
		b.Run(fmt.Sprintf("line_%d", from), func(b *testing.B) {
			for b.Loop() {
				drawMinimap(snap, lang, t, from, from+minimapMaxLines)
			}
		})
	}
}
