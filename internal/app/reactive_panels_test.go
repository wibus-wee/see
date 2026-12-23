package app

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
	"see/internal/lsp"
	"see/internal/preview"
	"see/internal/prreview"
	"see/internal/reviewstate"
	"see/locales"
)

func TestReactiveCodeActionLightbulbAndMenu(t *testing.T) {
	actions := []lsp.CodeAction{
		{Title: "Fix unused variable", Kind: "quickfix", IsPreferred: true},
		{Title: "Extract helper", Kind: "refactor.extract"},
	}
	h, d, st := codeActionHarness(t, actions)
	h.tt.Frame()

	// No diagnostic yet -> lightbulb is not shown.
	if _, ok := h.tt.Find(commandLabel("codeAction.show")); ok {
		t.Fatalf("did not expect lightbulb before diagnostics exist")
	}

	// Attach a diagnostic on line 5 and notify the document's diagnostics signal.
	line5Start := d.buf.Snapshot().LineStart(5)
	d.diagnostics = []editor.Diagnostic{{
		Start:    line5Start,
		End:      line5Start + 3,
		Severity: editor.SeverityError,
		Message:  "unused x",
	}}
	d.diagnosticVersion = d.buf.Version()
	d.notifyDiagnostics()

	// Caret is still on line 0 -> lightbulb should remain hidden.
	h.tt.Frame()
	if _, ok := h.tt.Find(commandLabel("codeAction.show")); ok {
		t.Fatalf("did not expect lightbulb while caret is on line without diagnostic")
	}

	// Move caret onto diagnostic line 5 -> lightbulb appears immediately.
	st.GoTo(editor.Pos{Line: 5, Col: 1})
	h.tt.Frame()
	if _, ok := h.tt.Find(commandLabel("codeAction.show")); !ok {
		t.Fatalf("expected lightbulb to appear immediately when caret moves onto diagnostic line")
	}

	// Click the lightbulb -> codeActionMenu opens with grouped actions.
	if err := h.tt.Click(commandLabel("codeAction.show")); err != nil {
		t.Fatalf("clicking code action lightbulb: %v", err)
	}
	h.settleFrames(func() bool { return h.a.codeActions != nil })
	h.tt.Frame()
	if !h.tt.HasText("Fix unused variable") || !h.tt.HasText("Extract helper") {
		t.Fatalf("expected codeActionMenu to render grouped actions immediately")
	}

	// Escape dismisses codeActionMenu and restores the lightbulb.
	h.a.escape()
	h.tt.Frame()
	if h.a.codeActions != nil {
		t.Fatalf("expected escape to clear codeActions")
	}
	if _, ok := h.tt.Find(commandLabel("codeAction.show")); !ok {
		t.Fatalf("expected lightbulb to reappear after dismissing codeActionMenu")
	}
}

func TestReactiveTrustBannerAndReferencesPrompt(t *testing.T) {
	root := writeTree(t, map[string]string{
		"main.go": "package main\n\nfunc main() {}\n",
	})
	h := newHarness(t, root)
	h.open("main.go")
	h.tt.Frame()

	// Untrusted Go workspace requests trust on open -> banner is visible.
	if !h.tt.HasText(h.a.trustBannerLead()) {
		t.Fatalf("expected trust banner to appear on untrusted workspace")
	}

	// Clicking Not Now dismisses the banner immediately without switching tabs.
	if err := h.tt.Click(locales.NotNow()); err != nil {
		t.Fatalf("clicking Not Now: %v", err)
	}
	h.tt.Frame()
	if h.tt.HasText(h.a.trustBannerLead()) {
		t.Fatalf("expected trust banner to disappear immediately after Not Now")
	}

	// Re-triggering a gated action (Find Usages) shows the banner again immediately.
	h.a.findUsagesPinned()
	h.tt.Frame()
	if !h.a.trustAsk {
		t.Fatalf("expected gated findUsagesPinned to request trust: trustAsk=%v", h.a.trustAsk)
	}
	if !h.tt.HasText(h.a.trustBannerLead()) {
		t.Fatalf("expected trust prompt to reappear immediately on gated action")
	}

	// Verify References panel trust prompt dismisses immediately on Not Now
	// without manual rl.refreshView() and reappears on requestTrust.
	h.a.references.pending = true
	h.a.term.setLayout(true, false, panelReferences)
	h.a.setTrustAsk(true)
	h.tt.Frame()
	if !h.tt.HasText(h.a.trustBannerLead()) {
		t.Fatalf("expected References trust prompt to render")
	}

	// Clicking Trust dismisses both prompts immediately.
	if err := h.tt.Click(h.a.trustButtonLabel()); err != nil {
		t.Fatalf("clicking Trust button: %v", err)
	}
	h.tt.Frame()
	if h.a.trustAsk || !h.a.workspaceTrusted() {
		t.Fatalf("expected workspace to be trusted: trustAsk=%v trusted=%v", h.a.trustAsk, h.a.workspaceTrusted())
	}
	if h.tt.HasText(h.a.trustBannerLead()) {
		t.Fatalf("expected trust banner and References prompt to disappear immediately after Trust")
	}
}

func TestReactivePRReviewControls(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("AppData", home)

	root := t.TempDir()
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	g := h.a.focus
	key := diffTabPrefix + "pr-reactive-test"

	var patchBuf strings.Builder
	for i := range 10 {
		name := fmt.Sprintf("file_%02d.go", i)
		fmt.Fprintf(&patchBuf, "diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n@@ -1 +1 @@\n-old_%02d\n+new_%02d\n", name, name, name, name, i, i)
	}
	files, err := reviewFiles("full", patchBuf.String())
	if err != nil {
		t.Fatal(err)
	}
	v := &pullRequestReview{
		root: root,
		key:  key,
		review: &prreview.Review{
			URL:         "https://example.test/o/r/pull/42",
			Number:      42,
			Title:       "Reactive PR Review",
			Author:      "alice",
			HeadSHA:     "headsha",
			HeadRefName: "feat/reactive",
			BaseRefName: "main",
			State:       "OPEN",
			Threads: []prreview.Thread{{
				ID:       "thread-1",
				Path:     "file_00.go",
				Line:     1,
				DiffSide: "RIGHT",
				Comments: []prreview.Comment{{
					Author: struct{ Login string }{Login: "bob"},
					Body:   "Please simplify this line",
				}},
			}},
		},
		state: reviewstate.State{
			Drafts: []reviewstate.Draft{{
				ID:      "draft-1",
				HeadSHA: "headsha",
				Path:    "file_00.go",
				Line:    1,
				Side:    "RIGHT",
				Body:    "Draft note body",
			}},
		},
		scopes: [2][]reviewFile{files, nil},
	}
	g.diffs = map[string]*gitDiffTab{key: {name: "PR", review: v}}
	g.addTab(key, len(g.order))
	h.a.activateIn(g, key)
	h.tt.Frame()

	// 1. PR switcher opens immediately and Cancel closes it.
	if err := h.tt.Click(fmt.Sprintf("%s / #42 ▾", filepath.Base(root))); err != nil {
		t.Fatalf("clicking PR switcher: %v", err)
	}
	h.tt.Frame()
	if !v.choosing || !h.tt.HasText(prText("prOpen")) {
		t.Fatalf("expected PR switcher chooser to open immediately")
	}
	if err := h.tt.Click(locales.Cancel()); err != nil {
		t.Fatalf("clicking Cancel on PR switcher: %v", err)
	}
	h.tt.Frame()
	if v.choosing {
		t.Fatalf("expected Cancel to close PR switcher")
	}

	// 2. Drafts toggle opens draft list immediately.
	if err := h.tt.Click(fmt.Sprintf("%s · 1", prText("prDrafts"))); err != nil {
		t.Fatalf("clicking Drafts toggle: %v", err)
	}
	h.tt.Frame()
	if !v.draftsOpen || !h.tt.HasText("Draft note body") {
		t.Fatalf("expected Drafts list to open immediately")
	}
	if err := h.tt.Click(fmt.Sprintf("%s · 1", prText("prDrafts"))); err != nil {
		t.Fatalf("toggling Drafts off: %v", err)
	}
	h.tt.Frame()
	if v.draftsOpen {
		t.Fatalf("expected Drafts list to close on second click")
	}

	// 3. File pagination switches page immediately.
	if !h.tt.HasText("1–8 / 10") {
		t.Fatalf("expected initial file page 1–8 / 10")
	}
	if err := h.tt.Click(prText("prDiffNext")); err != nil {
		t.Fatalf("clicking Next page: %v", err)
	}
	h.tt.Frame()
	if !h.tt.HasText("9–10 / 10") {
		t.Fatalf("expected second file page 9–10 / 10 immediately")
	}
	if err := h.tt.Click(prText("prDiffPrevious")); err != nil {
		t.Fatalf("clicking Previous page: %v", err)
	}
	h.tt.Frame()
	if !h.tt.HasText("1–8 / 10") {
		t.Fatalf("expected first file page 1–8 / 10 after Previous")
	}

	// 4. File fold toggle collapses file diff immediately.
	if err := h.tt.Click(prText("prDiffFold")); err != nil {
		t.Fatalf("clicking file fold toggle: %v", err)
	}
	h.tt.Frame()
	if !v.expanded["\x00fold:file_00.go"] {
		t.Fatalf("expected file_00.go to be folded")
	}
	if h.tt.HasText("new_00") {
		t.Fatalf("expected folded file diff lines to hide immediately")
	}
	// Unfold so thread is visible again.
	if err := h.tt.Click(prText("prDiffFold")); err != nil {
		t.Fatalf("unfolding file_00.go: %v", err)
	}
	h.tt.Frame()

	// 5. Viewed checkbox updates state and bumps view/nav revisions immediately.
	navBefore := v.navRevisionSignal().Peek()
	if err := h.tt.Click(prText("prDiffViewed")); err != nil {
		t.Fatalf("clicking Viewed checkbox: %v", err)
	}
	h.tt.Frame()
	if v.state.Viewed[v.viewKey("file_00.go")] != files[0].fingerprint {
		t.Fatalf("expected Viewed state to persist for file_00.go")
	}
	if v.navRevisionSignal().Peek() == navBefore {
		t.Fatalf("expected Viewed checkbox to bump navRevision")
	}

	// 6. Thread expand -> Resolve confirmation UI updates immediately.
	if err := h.tt.Click(prText("prDiffThread")); err != nil {
		t.Fatalf("clicking thread header: %v", err)
	}
	h.tt.Frame()
	if !v.expanded["thread-1"] || !h.tt.HasText(prText("prDiffResolve")) {
		t.Fatalf("expected thread to expand and show Resolve button immediately")
	}
	if err := h.tt.Click(prText("prDiffResolve")); err != nil {
		t.Fatalf("clicking Resolve button: %v", err)
	}
	h.tt.Frame()
	if v.confirmThread != "thread-1" || !h.tt.HasText(prText("prDiffConfirm")+" · "+prText("prDiffResolve")) {
		t.Fatalf("expected Resolve confirmation button to appear immediately")
	}
	if err := h.tt.Click(prText("prDiffCancel")); err != nil {
		t.Fatalf("clicking Resolve Cancel: %v", err)
	}
	h.tt.Frame()
	if v.confirmThread != "" {
		t.Fatalf("expected confirmThread to clear on Cancel")
	}

	// 7. Review submit validation error updates banner immediately.
	v.mutate(func() { v.state.Drafts = nil })
	h.tt.Frame()
	if err := h.tt.Click(prText("prFinish")); err != nil {
		t.Fatalf("clicking Finish review: %v", err)
	}
	h.tt.Frame()
	if !v.submitting || !h.tt.HasText(prText("prPublish")) {
		t.Fatalf("expected submit panel to open immediately")
	}
	if err := h.tt.Click(prText("prPublish")); err != nil {
		t.Fatalf("clicking Publish review: %v", err)
	}
	h.tt.Frame()
	if !h.tt.HasText(locales.PrMissingComment()) {
		t.Fatalf("expected validation error banner %q to render immediately", locales.PrMissingComment())
	}

	// 8. inspectPRCallers error path updates banner immediately.
	wantInspectMsg := reviewSourceMessage(reviewSourceHeadMismatch)
	h.a.inspectPRCallers(g, v, "missing.go", 1)
	h.settleFrames(func() bool { return v.msg == wantInspectMsg })
	if !h.tt.HasText(wantInspectMsg) {
		t.Fatalf("expected inspectPRCallers error banner %q to render immediately, got %q", wantInspectMsg, v.msg)
	}
}

func TestReactiveBranchDiffStatusBar(t *testing.T) {
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.git.root = root
	g := h.a.focus
	v := &branchDiffView{
		scroll:    *ui.NewScrollState(),
		root:      root,
		baseRef:   "main",
		baseName:  "main",
		loading:   true,
		seq:       1,
		shown:     branchDiffFilesAtOnce,
		collapsed: map[string]bool{},
		viewed:    map[string]bool{},
	}
	key := branchDiffTab("main")
	g.diffs = map[string]*gitDiffTab{key: {name: "Since main", branch: v}}
	g.addTab(key, len(g.order))
	h.a.activateIn(g, key)
	h.tt.Frame()

	// While loading, totals are absent and Refresh button is disabled.
	if h.tt.HasText("+5") || h.tt.HasText("−2") {
		t.Fatalf("did not expect diff totals before acceptBranchDiff completes")
	}
	if _, ok := h.tt.Find(branchDiffText("gitRefreshComparison")); !ok {
		t.Fatalf("expected Refresh button in branchDiffStatusBar")
	}

	// Completing acceptBranchDiff updates totals and enables Refresh immediately.
	files := []branchDiffFile{
		{FileStat: git.FileStat{Path: "a.go", Added: 3, Deleted: 1}},
		{FileStat: git.FileStat{Path: "b.go", Added: 2, Deleted: 1}},
	}
	h.a.acceptBranchDiff(v, 1, h.a.gen, "main", root, "fp-1", git.BranchDiffResult{Patch: []byte("diff")}, files, nil)
	h.tt.Frame()
	if !h.tt.HasText("2") || !h.tt.HasText("+5") || !h.tt.HasText("−2") {
		t.Fatalf("expected branchDiffStatusBar to show file count 2 and totals +5 / −2 immediately")
	}
	if v.loading {
		t.Fatalf("expected loading to be false after acceptBranchDiff")
	}
}

func TestReactiveSplitMarkdownPreview(t *testing.T) {
	root := writeTree(t, map[string]string{
		"README.md": "# Initial Heading\n\nBody text.\n",
	})
	h := newHarness(t, root)
	d := h.open("README.md")
	h.tt.Frame()

	// Split right and open Markdown Preview in the second group.
	h.a.splitActive(sideRight)
	h.tt.Frame()
	previewGroup := h.a.focus
	h.a.openMarkdownTab(previewGroup)
	h.tt.Frame()

	if !h.tt.HasText("Initial Heading") {
		t.Fatalf("expected initial markdown heading in preview")
	}

	// Edit the shared document buffer in the source editor split.
	d.buf.Set("# Updated Live Heading\n\nFresh content.\n")
	d.notifyBufVersion(d.buf.Version())
	h.tt.Frame()

	if !h.tt.HasText("Updated Live Heading") {
		t.Fatalf("expected split markdown preview to update live after buffer edit")
	}
}

func TestReactiveImagePreviewZoom(t *testing.T) {
	root := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 120, 80))
	for y := range 80 {
		for x := range 120 {
			img.SetRGBA(x, y, color.RGBA{R: 40, G: 120, B: 220, A: 255})
		}
	}
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, img); err != nil {
		t.Fatal(err)
	}
	imgPath := filepath.Join(root, "sample.png")
	if err := os.WriteFile(imgPath, pngBytes.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, root)
	d := h.open("sample.png")
	h.tt.Frame()

	if !h.tt.HasText("120 × 80") || !h.tt.HasText("100%") {
		t.Fatalf("expected initial 120 × 80 and 100%% zoom metadata")
	}
	imgRect, ok := h.tt.Find(locales.MsgImagePreview())
	if !ok {
		t.Fatalf("expected image preview element")
	}
	initialW := imgRect.W

	// Zoom in with Cmd+=.
	h.tt.Key(ui.Cmd, ui.KeyEqual)
	h.tt.Frame()
	if !h.tt.HasText("125%") {
		t.Fatalf("expected Cmd+= to update zoom to 125%%, scale=%v", d.imageZoom.Scale)
	}
	zoomedRect, ok := h.tt.Find(locales.MsgImagePreview())
	if !ok || zoomedRect.W <= initialW {
		t.Fatalf("expected rendered image width to grow on Cmd+=: ok=%v before=%v after=%v", ok, initialW, zoomedRect.W)
	}

	// Zoom out with Cmd+-.
	h.tt.Key(ui.Cmd, ui.KeyMinus)
	h.tt.Frame()
	if !h.tt.HasText("100%") {
		t.Fatalf("expected Cmd+- to return zoom to 100%%, scale=%v", d.imageZoom.Scale)
	}

	// Zoom in again then reset with Cmd+0.
	h.tt.Key(ui.Cmd, ui.KeyEqual)
	h.tt.Frame()
	h.tt.Key(ui.Cmd, ui.Key0)
	h.tt.Frame()
	if !h.tt.HasText("100%") {
		t.Fatalf("expected Cmd+0 to reset zoom to fit (100%%), scale=%v", d.imageZoom.Scale)
	}

	// Verify high-zoom ViewportCropRect bounds raster layout cleanly.
	z := preview.NewZoomState()
	z.ZoomAt(32.0, 400, 300, 0, 0)
	crop := z.ViewportCropRect(120, 80, 800, 600, 20)
	if !crop.HighZoom {
		t.Fatalf("expected HighZoom at 32x")
	}
	w, ht, ox, oy := imagePreviewLayout(120, 80, z, crop)
	if w <= 120 || ht <= 80 || ox < 0 || ox > 1 || oy < 0 || oy > 1 {
		t.Fatalf("unexpected high-zoom layout: w=%v h=%v obj=(%v,%v)", w, ht, ox, oy)
	}
}
