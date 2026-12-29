package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/github"
	"see/locales"
)

func TestTabModeDispatchExhaustiveAndNoFallthrough(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "before\n"})
	writeFile(t, root, "a.txt", "after\n")

	h := newHarness(t, root)
	d := h.open("a.txt")
	h.readGit()

	g := h.a.focus
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	check := func(name string, tab *gitDiffTab, want tabMode) {
		t.Helper()
		key := diffTabPrefix + "mode-" + name
		g.diffs[key] = tab
		g.active = key
		got, gotTab, gotDoc := h.a.resolveTabMode(g)
		if got != want || gotTab != tab || gotDoc != nil {
			t.Fatalf("%s: resolveTabMode = (%v, %p, %p), want (%v, %p, nil)", name, got, gotTab, gotDoc, want, tab)
		}
	}

	check("commit", &gitDiffTab{commit: &commitView{}}, tabModeCommit)
	check("search", &gitDiffTab{search: &searchEditView{}}, tabModeSearchEdit)
	check("branch", &gitDiffTab{branch: &branchDiffView{}}, tabModeBranchDiff)
	check("review", &gitDiffTab{review: &pullRequestReview{}}, tabModePRReview)
	check("pr-list", &gitDiffTab{prList: true}, tabModePRList)
	check("log", &gitDiffTab{log: &gitLogView{}}, tabModeGitLog)
	check("revision", &gitDiffTab{revision: &revisionView{path: d.path}}, tabModeRevision)
	check("localHistory", &gitDiffTab{localHistory: &localHistoryView{path: d.path}}, tabModeLocalHistory)
	check("conflict", &gitDiffTab{conflict: &gitConflictView{}}, tabModeGitConflict)
	check("loading", &gitDiffTab{name: "loading"}, tabModeDiffLoading)
	check("noChanges", &gitDiffTab{state: &editor.DiffState{}, change: true}, tabModeDiffNoChanges)
	check("diff", &gitDiffTab{state: &editor.DiffState{}}, tabModeDiff)

	g.active = d.path
	if mode, tab, doc := h.a.resolveTabMode(g); mode != tabModeDocument || tab != nil || doc != d {
		t.Fatalf("document: resolveTabMode = (%v, %p, %p), want (tabModeDocument, nil, %p)", mode, tab, doc, d)
	}
	g.active = ""
	if mode, tab, doc := h.a.resolveTabMode(g); mode != tabModeEmpty || tab != nil || doc != nil {
		t.Fatalf("empty: resolveTabMode = (%v, %p, %p), want (tabModeEmpty, nil, nil)", mode, tab, doc)
	}

	// Render a real Revision Diff tab and verify "No Editor" never renders beneath it.
	h.a.showRevision(g, d, "")
	v := g.diffs[revisionPrefix+d.path]
	h.settle(func() bool { return !v.revision.loading })
	h.tt.Frame()
	if _, found := h.tt.Find(locales.MsgNoEditor()); found {
		t.Fatal("Revision Diff tab fell through and rendered No Editor placeholder")
	}
}

func TestRevisionDiffWhitespaceTogglingRefreshesInPlace(t *testing.T) {
	root := gitRepo(t, map[string]string{
		"mixed.txt":  "alpha\nbeta\ngamma\n",
		"spaces.txt": "only\nspaces\n",
	})
	h := newHarness(t, root)
	h.readGit()

	dMixed := h.open("mixed.txt")
	dMixed.buf.Set("alpha\nbeta   \nGAMMA\n")
	h.a.showRevision(h.a.focus, dMixed, "")
	vMixed := h.a.focus.diffs[revisionPrefix+dMixed.path]
	h.settle(func() bool { return !vMixed.revision.loading })
	if vMixed.state == nil || vMixed.oldBuffer == nil || vMixed.newBuffer == nil {
		t.Fatalf("revision diff missing state or source buffers: state=%v old=%v new=%v", vMixed.state, vMixed.oldBuffer, vMixed.newBuffer)
	}
	if len(vMixed.state.Hunks()) == 0 {
		t.Fatal("expected initial revision diff hunks")
	}
	h.tt.Frame()

	prevRev := vMixed.revision.viewRevision.Peek()
	prevGroupRev := h.a.focus.revision.Peek()

	// Toggle Hide Whitespace Changes ON: real change ("gamma" -> "GAMMA") stays,
	// whitespace-only change ("beta" -> "beta   ") is hidden, and signals bump.
	h.a.toggleDiffWhitespace()
	if !h.a.cfg.HideWhitespaceChanges {
		t.Fatal("HideWhitespaceChanges did not toggle on")
	}
	if got := len(vMixed.state.Hunks()); got != 1 {
		t.Fatalf("hunks with whitespace hidden = %d, want 1 (non-whitespace change must not be blanked)", got)
	}
	if h := vMixed.state.Hunks()[0]; h.OldEnd-h.OldStart != 1 || h.NewEnd-h.NewStart != 1 {
		t.Fatalf("filtered revision hunk = %+v, want single non-whitespace changed line", h)
	}
	if vMixed.revision.viewRevision.Peek() <= prevRev {
		t.Fatalf("revision viewRevision did not bump on whitespace toggle: before=%d after=%d", prevRev, vMixed.revision.viewRevision.Peek())
	}
	if h.a.focus.revision.Peek() <= prevGroupRev {
		t.Fatalf("group revision did not bump on whitespace toggle: before=%d after=%d", prevGroupRev, h.a.focus.revision.Peek())
	}

	// Toggle Hide Whitespace Changes OFF: full buffer diff and LineSelection restore.
	h.a.toggleDiffWhitespace()
	if h.a.cfg.HideWhitespaceChanges {
		t.Fatal("HideWhitespaceChanges did not toggle off")
	}
	if !vMixed.state.LineSelection {
		t.Fatal("LineSelection not restored when whitespace changes shown again")
	}
	if vMixed.state.Old != vMixed.oldBuffer || vMixed.state.New != vMixed.newBuffer {
		t.Fatal("restored revision diff did not reattach source buffers")
	}

	// Whitespace-only revision diff hides all hunks when enabled and restores when disabled.
	dSpaces := h.open("spaces.txt")
	dSpaces.buf.Set("only  \nspaces\n")
	h.a.showRevision(h.a.focus, dSpaces, "")
	vSpaces := h.a.focus.diffs[revisionPrefix+dSpaces.path]
	h.settle(func() bool { return !vSpaces.revision.loading })
	if len(vSpaces.state.Hunks()) == 0 {
		t.Fatal("expected whitespace hunk before hiding whitespace")
	}
	h.a.toggleDiffWhitespace()
	if !h.a.diffChangesHidden(vSpaces.state) {
		t.Fatalf("expected whitespace-only revision diff to report hidden changes, hunks=%d", len(vSpaces.state.Hunks()))
	}
	h.a.toggleDiffWhitespace()
	if h.a.diffChangesHidden(vSpaces.state) || len(vSpaces.state.Hunks()) == 0 {
		t.Fatal("whitespace-only revision diff did not restore hunks after toggling off")
	}
}

func TestMarkdownPreviewIsolatedFromHexView(t *testing.T) {
	root := writeTree(t, map[string]string{
		"README.md": "# Hello Markdown\n\nBody paragraph.\n",
	})
	h := newHarness(t, root)
	d := h.open("README.md")
	g := h.a.focus

	h.a.openMarkdownTab(g)
	mdTab := markdownTab(d.path)
	if g.active != mdTab {
		t.Fatalf("active = %q, want %q", g.active, mdTab)
	}

	// Switch to source tab and enable Hex View.
	h.a.activateIn(g, d.path)
	h.tt.Frame()
	if err := h.tt.Click(locales.MsgFileBytes()); err != nil {
		t.Fatalf("click hex toggle on source tab: %v", err)
	}
	h.tt.Frame()
	h.settle(func() bool { return d.hex != nil && len(d.hex.pending) == 0 })
	if !g.hexPreview[d.path] {
		t.Fatal("source tab did not enable hexPreview")
	}
	if _, found := h.tt.Find(locales.MsgHEXVIEW()); !found {
		t.Fatal("source tab did not render Hex View")
	}

	// Switch back to Markdown Preview tab: it must NOT inherit Hex View.
	h.a.activateIn(g, mdTab)
	h.tt.Frame()
	if g.hexPreview[mdTab] {
		t.Fatal("markdown preview tab inherited hexPreview state")
	}
	if _, found := h.tt.Find(locales.MsgHEXVIEW()); found {
		t.Fatal("markdown preview tab rendered Hex View instead of Markdown")
	}
	if _, found := h.tt.Find("Hello Markdown"); !found {
		t.Fatal("markdown preview tab did not render Markdown content")
	}

	// Closing the source tab must clear its hexPreview entry even while the
	// sibling Markdown Preview tab keeps the underlying document open.
	h.a.closeTab(g, d.path)
	if g.hexPreview[d.path] {
		t.Fatal("closing source tab leaked g.hexPreview entry")
	}
}

func TestMarkdownPreviewToggleFollowsDocumentLanguage(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"notes.txt": "ordinary prose\n"}))
	d := h.open("notes.txt")
	h.tt.Frame()
	if _, ok := h.tt.Find(locales.MsgMarkdownPreview()); ok {
		t.Fatal("a non-Markdown document offered a Markdown preview toggle")
	}

	// Content detection marks an extensionless-language document Markdown;
	// the toggle must appear without a rebuild of the group.
	d.buf.Set("# Rendered Heading\n\nBody.\n")
	h.tt.Frame()
	h.settle(func() bool { return documentLanguage(d) != nil && documentLanguage(d).Name == "Markdown" })
	h.tt.Frame()
	if _, ok := h.tt.Find(locales.MsgMarkdownPreview()); !ok {
		t.Fatal("detecting Markdown language did not offer the preview toggle")
	}
	if !h.a.commandEnabled("markdown.preview") {
		t.Fatal("Open Preview command stayed disabled for a Markdown language document")
	}

	// Choosing plain text takes the affordance with it.
	h.a.selectDocumentLanguage(d, nil)
	h.tt.Frame()
	if _, ok := h.tt.Find(locales.MsgMarkdownPreview()); ok {
		t.Fatal("plain-text language kept the Markdown preview toggle")
	}
	if h.a.commandEnabled("markdown.preview") {
		t.Fatal("Open Preview command stayed enabled for a plain-text document")
	}

	// Choosing Markdown again brings it back and it opens a rendered tab.
	h.a.selectDocumentLanguage(d, editor.LanguageNamed("Markdown"))
	h.tt.Frame()
	if err := h.tt.Click(locales.MsgMarkdownPreview()); err != nil {
		t.Fatalf("click preview toggle: %v", err)
	}
	h.tt.Frame()
	g := h.a.focus
	if g.active != markdownTab(d.path) {
		t.Fatalf("active = %q, want %q", g.active, markdownTab(d.path))
	}
	if _, ok := h.tt.Find("Rendered Heading"); !ok {
		t.Fatal("Markdown preview did not render the document")
	}
}

func TestUntitledMarkdownPreviewOpensAndReturnsToSource(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"keep.txt": "keep\n"}))
	h.a.newFile()
	d := h.a.docs[h.a.activePath()]
	h.settle(func() bool { return !d.loading && d.buf != nil })
	d.buf.Set("# Rendered Heading\n\nBody.\n")
	h.a.selectDocumentLanguage(d, editor.LanguageNamed("Markdown"))
	h.tt.Frame()
	if err := h.tt.Click(locales.MsgMarkdownPreview()); err != nil {
		t.Fatalf("untitled Markdown document has no preview toggle: %v", err)
	}
	h.tt.Frame()
	g := h.a.focus
	if g.active != markdownTab(d.path) {
		t.Fatalf("active = %q, want preview tab %q", g.active, markdownTab(d.path))
	}
	if _, ok := h.tt.Find("Rendered Heading"); !ok {
		t.Fatal("Markdown preview did not render the untitled document")
	}
	if err := h.tt.Click(locales.MsgMarkdownSource()); err != nil {
		t.Fatalf("click source toggle: %v", err)
	}
	h.tt.Frame()
	if g.active != d.path {
		t.Fatalf("active = %q, want source tab %q", g.active, d.path)
	}
}

func TestUntitledMarkdownPreviewTabSurvivesSessionRestore(t *testing.T) {
	root := writeTree(t, map[string]string{"keep.txt": "keep\n"})
	h := newHarness(t, root)
	h.a.newFile()
	d := h.a.docs[h.a.activePath()]
	h.settle(func() bool { return !d.loading && d.buf != nil })
	const body = "# Rendered Heading\n\nBody.\n"
	d.buf.Set(body)
	h.a.selectDocumentLanguage(d, editor.LanguageNamed("Markdown"))
	h.tt.Frame()
	if err := h.tt.Click(locales.MsgMarkdownPreview()); err != nil {
		t.Fatalf("untitled Markdown document has no preview toggle: %v", err)
	}
	h.tt.Frame()
	preview := markdownTab(d.path)
	if h.a.focus.active != preview {
		t.Fatalf("active = %q, want preview tab %q", h.a.focus.active, preview)
	}
	// Keep only the preview tab, so the draft itself depends on it.
	h.a.closeTab(h.a.focus, d.path)
	h.tt.Frame()
	if !h.a.focus.has(preview) || h.a.focus.has(d.path) {
		t.Fatalf("preview-only draft tabs = %v", h.a.focus.order)
	}
	h.a.cacheDraft(d)
	h.eventually(2*time.Second, func() bool {
		b, err := os.ReadFile(d.path)
		return err == nil && string(b) == body
	}, "draft cache did not receive the buffer")
	h.a.captureSession()

	next := newHarness(t, "")
	next.a.cfg = h.a.cfg
	next.a.openWorkspace(root)
	next.settle(func() bool {
		if len(next.a.groups()) == 0 {
			return false
		}
		g := next.a.groups()[0]
		if !g.has(preview) {
			return false
		}
		rd := next.a.docs[d.path]
		return rd != nil && !rd.loading && rd.buf != nil
	})
	g := next.a.groups()[0]
	if g.active != preview {
		t.Fatalf("restored active = %q, want preview tab %q", g.active, preview)
	}
	// The tester made before openWorkspace still holds the pre-restore
	// layout; build one over the restored window's view.
	view := ui.NewTester(next.a.view, harnessWidth, harnessHeight)
	view.Frame()
	if _, ok := view.Find("Rendered Heading"); !ok {
		t.Fatalf("restored untitled preview tab did not render the draft: %v", view.Texts())
	}
}

func TestUntitledHexViewShowsBufferBytes(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"keep.txt": "keep\n"}))
	h.a.newFile()
	d := h.a.docs[h.a.activePath()]
	h.settle(func() bool { return !d.loading && d.buf != nil })
	d.buf.Set("hello\n")
	h.tt.Frame()
	if err := h.tt.Click(locales.MsgFileBytes()); err != nil {
		t.Fatalf("untitled document has no hex toggle: %v", err)
	}
	h.tt.Frame()
	h.settle(func() bool { return d.hex != nil && len(d.hex.pending) == 0 && d.hex.bufVersion == d.buf.Version() })
	if _, ok := h.tt.Find(locales.MsgHEXVIEW()); !ok {
		t.Fatal("hex view did not render for the untitled document")
	}
	if d.hex == nil || d.hex.sess == nil {
		t.Fatal("untitled hex view has no byte session")
	}
	data, _, err := d.hex.sess.ReadAt(context.Background(), 0, d.hex.sess.Size())
	if err != nil || string(data) != "hello\n" {
		t.Fatalf("untitled hex bytes = %q, err=%v; want %q", data, err, "hello\n")
	}

	if err := h.tt.Click(locales.MsgFileText()); err != nil {
		t.Fatalf("click text toggle: %v", err)
	}
	h.tt.Frame()
	d.buf.Set("fresh bytes\n")
	h.tt.Frame()
	if err := h.tt.Click(locales.MsgFileBytes()); err != nil {
		t.Fatalf("click hex toggle after edit: %v", err)
	}
	h.tt.Frame()
	h.settle(func() bool { return d.hex != nil && len(d.hex.pending) == 0 && d.hex.bufVersion == d.buf.Version() })
	data, _, err = d.hex.sess.ReadAt(context.Background(), 0, d.hex.sess.Size())
	if err != nil || string(data) != "fresh bytes\n" {
		t.Fatalf("hex bytes after edit = %q, err=%v; want %q", data, err, "fresh bytes\n")
	}
}

func TestDocumentSaveResetsHexView(t *testing.T) {
	root := writeTree(t, map[string]string{
		"data.txt": "short\n",
	})
	h := newHarness(t, root)
	d := h.open("data.txt")
	g := h.a.focus

	// Open Hex View and render once to pin a rangeio.Session and page cache.
	if g.hexPreview == nil {
		g.hexPreview = map[string]bool{}
	}
	g.hexPreview[d.path] = true
	g.touch()
	h.tt.Frame()
	h.settle(func() bool { return d.hex != nil && len(d.hex.pending) == 0 })
	if d.hex == nil || d.hex.sess == nil {
		t.Fatal("hex view did not initialize rangeio session")
	}
	if got := d.hex.sess.Size(); got != int64(len("short\n")) {
		t.Fatalf("initial hex session size = %d, want %d", got, len("short\n"))
	}

	// Edit buffer to longer content and save.
	updated := "much longer saved content\n"
	d.buf.Set(updated)
	if !h.a.saveDoc(d, false) {
		t.Fatalf("saveDoc failed: %v", h.feedbackTexts())
	}
	if d.hex != nil {
		t.Fatal("finishSaveDoc did not reset stale hex view state")
	}
	if d.size != int64(len(updated)) {
		t.Fatalf("d.size after save = %d, want %d", d.size, len(updated))
	}

	// Next frame in Hex View must reopen with the new size and bytes.
	h.tt.Frame()
	h.settle(func() bool { return d.hex != nil && len(d.hex.pending) == 0 })
	if d.hex == nil || d.hex.sess == nil {
		t.Fatal("hex view did not reopen session after save")
	}
	if got := d.hex.sess.Size(); got != int64(len(updated)) {
		t.Fatalf("reopened hex session size = %d, want %d", got, len(updated))
	}
}

func TestVideoPausesOnTabSwitchCloseAndHexToggle(t *testing.T) {
	root := writeTree(t, map[string]string{
		"other.txt": "hello\n",
	})
	clipPath := filepath.Join(root, "clip.mp4")
	if err := os.WriteFile(clipPath, []byte("fake video bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, root)
	other := h.open("other.txt")
	g := h.a.focus

	p, _ := testVideoPlayer(t)
	g.videos = map[string]*videoPreview{filepath.Join(h.a.root, "clip.mp4"): {player: p}}
	vid := h.open("clip.mp4")
	if !p.Playing() {
		t.Fatal("expected test video player to start playing")
	}

	// Switching away from the video tab via activateIn pauses playback.
	h.a.activateIn(g, other.path)
	if p.Playing() {
		t.Fatal("activateIn did not pause hidden video player")
	}

	// Returning to video tab, resuming, then toggling Hex View pauses playback.
	h.a.activateIn(g, vid.path)
	p.Play()
	if !p.Playing() {
		t.Fatal("failed to resume test video player")
	}
	h.tt.Frame()
	if err := h.tt.Click(locales.MsgFileBytes()); err != nil {
		t.Fatalf("click hex toggle on video tab: %v", err)
	}
	h.tt.Frame()
	h.settle(func() bool { return vid.hex != nil && len(vid.hex.pending) == 0 })
	if p.Playing() {
		t.Fatal("toggling Hex View on video tab did not pause playback")
	}
}

func TestPullRequestReviewLoadCancelButtonAndTimeout(t *testing.T) {
	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.trust()

	// 1. Cancel button aborts an in-flight load and returns to the picker.
	started := make(chan struct{})
	cancelled := make(chan struct{})
	release := make(chan struct{})
	stubPRReview(t, func(ctx context.Context, _ string, _ int) (*github.Review, error) {
		close(started)
		<-ctx.Done()
		close(cancelled)
		<-release
		return &github.Review{Number: 99, URL: "https://example.test/o/r/pull/99", HeadSHA: "late"}, nil
	}, nil, nil)

	h.a.openPullRequestReview()
	key := diffTabPrefix + "pr-review:" + h.a.root
	v := h.a.focus.diffs[key].review
	<-started
	h.tt.Frame()

	if err := h.tt.Click(locales.Cancel()); err != nil {
		t.Fatalf("Cancel button not rendered while PR review is loading: %v", err)
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("Cancel button did not cancel in-flight PR load context")
	}
	close(release)
	h.tt.Frame()
	if v.busy {
		t.Fatal("PR review remained busy after Cancel")
	}
	if _, ok := h.tt.Find(prText("prOpen")); !ok {
		t.Fatal("PR picker not shown after cancelling load")
	}

	// 2. Bounded timeout clears busy and surfaces a clear timeout error message.
	origTimeout := prReviewLoadTimeout
	prReviewLoadTimeout = 25 * time.Millisecond
	t.Cleanup(func() { prReviewLoadTimeout = origTimeout })

	stubPRReview(t, func(ctx context.Context, _ string, _ int) (*github.Review, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}, nil, nil)

	v.numberText = "77"
	h.a.loadPullRequestReview(v)
	h.settle(func() bool { return !v.busy })
	if !strings.Contains(strings.ToLower(v.msg), "timed out") {
		t.Fatalf("timeout msg = %q, want timeout message", v.msg)
	}

	// 3. Active mutation blocks tab close, renders Cancel button, and cancels on click.
	v.busy = true
	v.mutating = true
	v.refreshView()
	h.tt.Frame()
	if _, ok := h.tt.Find(locales.Cancel()); !ok {
		t.Fatal("Cancel button should render during active PR mutation")
	}
	h.a.closeTab(h.a.focus, key)
	if !h.a.focus.has(key) {
		t.Fatal("tab close guard failed to block closing PR tab during active mutation")
	}
	h.tt.Frame()
	if err := h.tt.Click(locales.Cancel()); err != nil {
		t.Fatalf("click Cancel during active PR mutation: %v", err)
	}
	h.tt.Frame()
	if v.busy || v.mutating {
		t.Fatalf("PR review remained busy/mutating after Cancel: busy=%v mutating=%v", v.busy, v.mutating)
	}
	if !strings.Contains(strings.ToLower(v.msg), "github") {
		t.Fatalf("cancel notice = %q, want warning that update may still have reached GitHub", v.msg)
	}
	_ = ui.KeyEscape
}

func TestMarkdownAndHexPreviewMutualExclusion(t *testing.T) {
	root := writeTree(t, map[string]string{
		"README.md": "# Mutual Exclusion\n\nBody text.\n",
	})
	h := newHarness(t, root)
	d := h.open("README.md")
	g := h.a.focus

	// 1. Legacy inline Markdown preview tab: enabling Hex view clears g.markdownPreview[p].
	g.markdownPreview = map[string]bool{d.path: true}
	g.touch()
	h.tt.Frame()
	if err := h.tt.Click(locales.MsgFileBytes()); err != nil {
		t.Fatalf("click Hex toggle on legacy inline Markdown preview tab: %v", err)
	}
	h.tt.Frame()
	h.settle(func() bool { return d.hex != nil && len(d.hex.pending) == 0 })
	if !g.hexPreview[d.path] {
		t.Fatal("expected g.hexPreview[p] to be enabled")
	}
	if g.markdownPreview[d.path] {
		t.Fatal("enabling Hex view did not clear legacy g.markdownPreview[p]")
	}

	// 2. Clicking Show Markdown Source from a Markdown preview tab clears g.hexPreview[p]
	// so the source editor renders Markdown text rather than Hex view.
	h.a.openMarkdownTab(g)
	mdTab := markdownTab(d.path)
	if g.active != mdTab {
		t.Fatalf("active = %q, want %q", g.active, mdTab)
	}
	h.tt.Frame()
	if err := h.tt.Click(locales.MsgMarkdownSource()); err != nil {
		t.Fatalf("click Show Markdown Source on preview tab: %v", err)
	}
	h.tt.Frame()
	if g.active != d.path {
		t.Fatalf("active = %q, want source tab %q", g.active, d.path)
	}
	if g.hexPreview[d.path] {
		t.Fatal("Show Markdown Source did not clear g.hexPreview[p]")
	}
	if g.markdownPreview[d.path] {
		t.Fatal("Show Markdown Source did not clear g.markdownPreview[p]")
	}
	if _, found := h.tt.Find(locales.MsgHEXVIEW()); found {
		t.Fatal("source tab still rendered Hex View after clicking Show Markdown Source")
	}
}
