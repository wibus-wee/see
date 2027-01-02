package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/locales"
)

func openSplitPreview(t *testing.T, files map[string]string, rel string) (*harness, *doc) {
	t.Helper()
	h := newHarness(t, writeTree(t, files))
	d := h.open(rel)
	h.tt.Frame()
	return h, d
}

func TestSideBySideMarkdownPreviewToggleAndLiveUpdate(t *testing.T) {
	h, d := openSplitPreview(t, map[string]string{
		"README.md": "# Initial Heading\n\nBody text.\n",
	}, "README.md")
	g := h.a.focus
	if len(g.order) != 1 {
		t.Fatalf("opening README should start with only the source tab, got %v", g.order)
	}
	if err := h.tt.Click(locales.MsgSideBySidePreview()); err != nil {
		t.Fatalf("side-by-side preview toggle is missing: %v", err)
	}
	h.tt.Frame()
	if !h.a.splitPreviewEnabled(g, d.path) {
		t.Fatal("side-by-side preview did not turn on")
	}
	if len(g.order) != 1 || g.has(markdownTab(d.path)) {
		t.Fatalf("side-by-side preview must stay in the same tab, got tabs %v", g.order)
	}
	if !h.tt.HasText("Initial Heading") {
		t.Fatalf("rendered preview heading missing; texts=%q", h.tt.Texts())
	}

	d.buf.Set("# Updated Heading\n\nFresh body.\n")
	d.notifyBufVersion(d.buf.Version())
	h.tt.Frame()
	if !h.tt.HasText("Updated Heading") {
		t.Fatalf("side-by-side preview did not update live; texts=%q", h.tt.Texts())
	}

	if err := h.tt.Click(locales.MsgClosePreview()); err != nil {
		t.Fatalf("close preview control is missing: %v", err)
	}
	h.tt.Frame()
	if h.a.splitPreviewEnabled(g, d.path) {
		t.Fatal("close preview did not turn off side-by-side preview")
	}
	if h.tt.HasText("Updated Heading") {
		t.Fatal("preview content remained after closing side-by-side preview")
	}
}

func TestSideBySideMarkdownScrollSyncAndSetting(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 80; i++ {
		fmt.Fprintf(&b, "## Section %d\n\nParagraph %d with enough text to take a line in the rendered preview.\n\n", i, i)
	}
	h, d := openSplitPreview(t, map[string]string{"LONG.md": b.String()}, "LONG.md")
	g := h.a.focus
	h.a.toggleSplitPreview(g, d.path)
	h.tt.Frame()
	for i := 0; i < 3; i++ {
		h.tt.Frame()
	}
	sp := g.splits[d.path]
	if sp == nil {
		t.Fatal("split preview state missing")
	}
	st := g.eds[d.path]
	if st == nil {
		t.Fatal("source editor state missing in split preview")
	}

	// Source -> preview: scrolling the source editor moves the preview to the
	// matching source-map block.
	st.ScrollTo(120)
	for i := 0; i < 3; i++ {
		h.tt.Frame()
	}
	if sp.previewScroll.Y() <= 0 {
		t.Fatalf("source scroll did not move preview: preview Y=%v", sp.previewScroll.Y())
	}
	previewY := sp.previewScroll.Y()

	// Preview -> source: scrolling the preview moves the source editor.
	st.ScrollTo(0)
	for i := 0; i < 3; i++ {
		h.tt.Frame()
	}
	beforeLine, _ := st.VisibleLines()
	if beforeLine != 0 {
		t.Fatalf("expected source reset to top, got line %d", beforeLine)
	}
	sp.previewScroll.ScrollTo(0, previewY)
	for i := 0; i < 3; i++ {
		h.tt.Frame()
	}
	afterLine, _ := st.VisibleLines()
	if afterLine == 0 {
		t.Fatalf("preview scroll did not move source editor: line still %d, preview Y=%v", afterLine, sp.previewScroll.Y())
	}

	// Turning synchronization off leaves the two surfaces independent.
	h.a.cfg.DisablePreviewScrollSync = true
	h.tt.Frame()
	st.ScrollTo(0)
	for i := 0; i < 3; i++ {
		h.tt.Frame()
	}
	fixedPreviewY := sp.previewScroll.Y()
	st.ScrollTo(150)
	for i := 0; i < 3; i++ {
		h.tt.Frame()
	}
	if sp.previewScroll.Y() != fixedPreviewY {
		t.Fatalf("disabled scroll sync still moved preview: before=%v after=%v", fixedPreviewY, sp.previewScroll.Y())
	}
}

func TestSideBySideCSVTablePreviewSortFilterSelectAndErrorTolerance(t *testing.T) {
	data := "name,score\nalice,10\nbob,30\ncharlie,20\n"
	h, d := openSplitPreview(t, map[string]string{"data.csv": data}, "data.csv")
	g := h.a.focus
	if err := h.tt.Click(locales.MsgSideBySidePreview()); err != nil {
		t.Fatalf("CSV side-by-side preview toggle missing: %v", err)
	}
	h.tt.Frame()
	if !h.a.splitPreviewEnabled(g, d.path) {
		t.Fatal("CSV side-by-side preview did not turn on")
	}
	for _, want := range []string{"name", "score", "alice", "bob", "charlie"} {
		if !h.tt.HasText(want) {
			t.Fatalf("CSV table preview missing %q; texts=%q", want, h.tt.Texts())
		}
	}

	sp := g.splits[d.path]
	if sp == nil || sp.table == nil {
		t.Fatal("CSV table preview state missing")
	}
	if err := h.tt.Click("score"); err != nil {
		t.Fatalf("click score header: %v", err)
	}
	h.tt.Frame()
	model, ok := tableModelFromLive(d)
	if !ok || model == nil {
		t.Fatal("CSV table model missing after header click")
	}
	if got := model.Cell(0, 1); got != "10" {
		t.Fatalf("ascending numeric sort top score = %q, want 10", got)
	}
	if err := h.tt.Click("score"); err != nil {
		t.Fatalf("click score header again: %v", err)
	}
	h.tt.Frame()
	if got := model.Cell(0, 1); got != "30" {
		t.Fatalf("descending numeric sort top score = %q, want 30", got)
	}
	if !h.tt.HasText("score ▼") {
		t.Fatalf("sorted header did not show descending marker; texts=%q", h.tt.Texts())
	}

	sp.table.filter.Set("ali")
	sp.table.bump()
	h.tt.Frame()
	if h.tt.HasText("bob") || !h.tt.HasText("alice") {
		t.Fatalf("column filter did not narrow rows; texts=%q", h.tt.Texts())
	}

	sp.table.filter.Set("")
	sp.table.filterCol = 1
	sp.table.bump()
	h.tt.Frame()
	sp.table.filter.Set("30")
	sp.table.bump()
	h.tt.Frame()
	if h.tt.HasText("alice") || !h.tt.HasText("bob") {
		t.Fatalf("filter on score column did not select bob; texts=%q", h.tt.Texts())
	}

	// Cell selection + copy uses TableModel.SelectRange.
	sp.table.filter.Set("")
	sp.table.bump()
	h.tt.Frame()
	if err := h.tt.Click("bob"); err != nil {
		t.Fatalf("click bob cell: %v", err)
	}
	h.tt.Frame()
	sp.table.headR, sp.table.headC = 0, 1
	sp.table.anchorR, sp.table.anchorC = max(0, min(sp.table.anchorR, model.Rows-1)), 0
	sp.table.bump()
	h.tt.Frame()
	h.tt.Key(ui.Cmd, ui.KeyC)
	h.tt.Frame()
	if got := h.tt.Clipboard(); !strings.Contains(got, "30") {
		t.Fatalf("copied table range = %q, want selected score 30", got)
	}

	// A malformed intermediate CSV keeps the last valid table and shows a banner.
	d.buf.Set("name,score\n\"unclosed\n")
	d.notifyBufVersion(d.buf.Version())
	h.tt.Frame()
	if d.livePreview.ErrorBanner == "" {
		t.Fatal("expected CSV parse error banner")
	}
	if !h.tt.HasText("bob") || !h.tt.HasText("Preview budget exceeded") {
		t.Fatalf("last valid CSV table was not preserved with banner; texts=%q", h.tt.Texts())
	}
	d.buf.Set("name,score\ndora,50\n")
	d.notifyBufVersion(d.buf.Version())
	h.tt.Frame()
	if d.livePreview.ErrorBanner != "" || !h.tt.HasText("dora") {
		t.Fatalf("valid CSV edit did not recover preview; banner=%q texts=%q", d.livePreview.ErrorBanner, h.tt.Texts())
	}
}

func TestSideBySidePreviewCommandAndConfigDefault(t *testing.T) {
	h, d := openSplitPreview(t, map[string]string{"notes.csv": "a,b\n1,2\n"}, "notes.csv")
	g := h.a.focus
	if !h.a.commandEnabled("preview.split") {
		t.Fatal("preview.split command should be enabled for CSV")
	}
	if h.a.cfg.DisablePreviewScrollSync {
		t.Fatal("scroll sync should default on")
	}
	h.a.toggleSplitPreview(g, d.path)
	h.tt.Frame()
	if !h.a.splitPreviewEnabled(g, d.path) {
		t.Fatal("toggleSplitPreview did not enable split preview")
	}
	h.a.toggleSplitPreview(g, d.path)
	h.tt.Frame()
	if h.a.splitPreviewEnabled(g, d.path) {
		t.Fatal("toggleSplitPreview did not disable split preview")
	}
	// Markdown documents keep the adjacent preview tab path unchanged.
	h2, d2 := openSplitPreview(t, map[string]string{"README.md": "# Hello\n"}, "README.md")
	h2.a.openMarkdownTab(h2.a.focus)
	h2.tt.Frame()
	if !h2.a.focus.has(markdownTab(d2.path)) {
		t.Fatalf("adjacent Markdown preview tab regressed: tabs=%v", h2.a.focus.order)
	}
}
