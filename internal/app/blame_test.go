package app

import (
	"context"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
	"see/internal/uiguard"
)

func TestInlineBlameAndStatus(t *testing.T) {
	h := newHarness(t, gitRepo(t, map[string]string{"a.txt": "one\ntwo\n"}))
	h.readGit()
	d := h.open("a.txt")
	h.settle(func() bool { return d.blameReady })
	st := h.a.activeEditor()
	d.ensurePaneInlays(st).languageInlays = []editor.Inlay{{Offset: 0, Text: "type hint"}}
	inlays := h.a.editorInlays(d, st)
	if len(inlays) != 2 || inlays[0].Text != "type hint" || !strings.Contains(inlays[1].Text, "See,") || !strings.Contains(inlays[1].Text, " • first") || inlays[1].Offset != 3 || !inlays[1].Trailing {
		t.Fatalf("inlays: %+v", inlays)
	}
	if !h.tt.HasText(d.blame[0].Short + " · See · " + blameDate(d.blame[0].Date)) {
		t.Fatalf("status missing: %q", h.tt.Texts())
	}
	st.Select(5, 5)
	h.tt.Frame()
	if got := h.a.editorInlays(d, st)[1].Offset; got != 7 {
		t.Fatalf("cursor line inlay offset: %d", got)
	}
	h.a.cfg.HideInlineBlame = true
	if got := h.a.editorInlays(d, st); len(got) != 1 || got[0].Text != "type hint" {
		t.Fatalf("toggle removed language hint: %+v", got)
	}
	h.a.cfg.HideInlineBlame = false
	d.buf.Set("one\nchanged\n")
	h.tt.Frame()
	if _, ok := h.a.lineBlame(d, st); ok {
		t.Fatal("stale blame survived edit")
	}
	h.settle(func() bool { return d.blameReady })
	st.Select(5, 5)
	h.tt.Frame()
	if b, ok := h.a.lineBlame(d, st); !ok || !b.Uncommitted {
		t.Fatalf("dirty line: %+v, %v", b, ok)
	}
	if got := h.a.editorInlays(d, st)[1].Text; !strings.Contains(got, logText("blameUncommitted")) {
		t.Fatalf("dirty inlay: %q", got)
	}
	if h.a.canRevealLineCommit() || !h.tt.HasText(logText("blameUncommitted")) {
		t.Fatal("uncommitted line exposed reveal or missing status")
	}
	h.a.revealLineCommit()
	if h.a.focus.active == gitLogTab {
		t.Fatal("revealed uncommitted line")
	}
	h.a.openQuickPanel(">")
	for _, r := range h.a.quick.results {
		if r.Path == commandLabel("git.revealLineCommit") {
			t.Fatal("uncommitted reveal command is present")
		}
	}
}

func TestBlameUntrackedAndEmpty(t *testing.T) {
	root := gitRepo(t, map[string]string{"empty.txt": ""})
	writeFile(t, root, "untracked.txt", "new\n")
	h := newHarness(t, root)
	h.readGit()
	for _, name := range []string{"untracked.txt", "empty.txt"} {
		d := h.open(name)
		h.settle(func() bool { return d.blameReady })
		if len(d.blame) != 0 || h.a.canRevealLineCommit() {
			t.Fatalf("blame for %s: %+v", name, d.blame)
		}
	}
}

func TestRevealBlameBeyondFirstPage(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "old\n"})
	pinGitEnv(t)
	ctx := context.Background()
	hash := git.Head(ctx, root)
	for i := 0; i < historyPage+1; i++ {
		if _, err := git.Command(ctx, root, "-c", "user.name=See", "-c", "user.email=see@example.com", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-qm", fmt.Sprintf("new %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	h := newHarness(t, root)
	h.readGit()
	h.a.openGitLog()
	h.settle(func() bool { return !h.a.git.history.loading })
	v := h.a.focus.diffs[gitLogTab].log
	v.query.Set("obstructing filter")
	h.tt.Frame()
	h.a.revealLogCommit(hash)
	h.tt.Frame()
	h.settle(func() bool { return !h.a.git.history.loading })
	h.settle(func() bool { return v.selected == hash && v.detail != nil && !v.detail.loading })
	if v.query.Peek() != "" || len(h.a.git.history.commits) <= historyPage || !h.tt.HasText("first") {
		t.Fatalf("reveal: query=%q commits=%d texts=%q", v.query.Peek(), len(h.a.git.history.commits), h.tt.Texts())
	}
}

func TestRevealCommitOutsideHistoryAndError(t *testing.T) {
	root := historyRepo(t)
	h := newHarness(t, root)
	h.readGit()
	h.a.openGitLog()
	h.settle(func() bool { return !h.a.git.history.loading })
	v := h.a.focus.diffs[gitLogTab].log
	h.settle(func() bool { return v.detail != nil && !v.detail.loading })
	cm := h.a.git.history.commits[len(h.a.git.history.commits)-1]
	h.a.git.history.commits = h.a.git.history.commits[:1]
	h.a.git.history.done = true
	h.a.revealLogCommit(cm.Hash)
	h.tt.Frame()
	h.settle(func() bool { return v.selected == cm.Hash && v.detail != nil && !v.detail.loading })
	h.a.revealLogCommit(strings.Repeat("f", 40))
	h.tt.Frame()
	h.settle(func() bool { return v.pending == "" })
	if errmsg, isErr := h.feedbackError(); !isErr || !strings.HasPrefix(errmsg, logText("blameRevealFailed")) {
		t.Fatalf("missing error: %v", h.feedbackTexts())
	}
}

func TestBlameHoverOnTrailingInlay(t *testing.T) {
	h := newHarness(t, gitRepo(t, map[string]string{"a.txt": "one\ntwo\n"}))
	h.readGit()
	d := h.open("a.txt")
	h.settle(func() bool { return d.blameReady })
	st := h.a.activeEditor()
	// The caret at the first line's end gives the position where its
	// trailing blame starts; just past it the pointer is on the text.
	st.GoTo(editor.Pos{Line: 0, Col: 3})
	h.tt.Frame()
	caret, ok := h.tt.TextCaret()
	if !ok {
		t.Fatal("line end caret is not available")
	}
	h.tt.MoveTo(ui.Point{X: caret.X + caret.H, Y: caret.Y + caret.H/2})
	h.tt.Advance(1500 * time.Millisecond)
	h.tt.Frame()
	if !h.tt.HasText("first") {
		t.Fatalf("blame hover missing subject: %q", h.tt.Texts())
	}
	if !h.tt.HasText(d.blame[0].Short) {
		t.Fatalf("blame hover missing hash: %q", h.tt.Texts())
	}
	if os.Getenv("SEE_BLAME_SCREENSHOTS") == "1" {
		writeBlameHoverScreenshots(t, h)
		d.blame[0].Subject = "feat: a rather long commit subject that should wrap across lines to test how the card handles it"
		h.tt.MoveTo(ui.Point{X: caret.X - caret.H, Y: caret.Y + caret.H/2})
		h.tt.Advance(1500 * time.Millisecond)
		h.tt.Frame()
		h.tt.MoveTo(ui.Point{X: caret.X + caret.H, Y: caret.Y + caret.H/2})
		h.tt.Advance(1500 * time.Millisecond)
		h.tt.Frame()
		writeBlameHoverScreenshot(t, h, false, "blame-hover-long.png")
	}
	// The hash opens the commit in the Git Log.
	if err := h.tt.Click(commandLabel("git.revealLineCommit") + ": " + d.blame[0].Short); err != nil {
		t.Fatalf("hash is not clickable: %v", err)
	}
	h.settle(func() bool { return h.a.focus != nil && h.a.focus.active == gitLogTab })
}

func TestBlameHoverDismissedOffTrailing(t *testing.T) {
	h := newHarness(t, gitRepo(t, map[string]string{"a.txt": "one\ntwo\n"}))
	h.readGit()
	d := h.open("a.txt")
	h.settle(func() bool { return d.blameReady })
	st := h.a.activeEditor()
	st.GoTo(editor.Pos{Line: 0, Col: 3})
	h.tt.Frame()
	caret, ok := h.tt.TextCaret()
	if !ok {
		t.Fatal("line end caret is not available")
	}
	h.tt.MoveTo(ui.Point{X: caret.X + caret.H, Y: caret.Y + caret.H/2})
	h.tt.Advance(1500 * time.Millisecond)
	h.tt.Frame()
	if !h.tt.HasText("first") {
		t.Fatalf("blame hover missing: %q", h.tt.Texts())
	}
	// Hovering the line's own text, past the hide grace, closes the card.
	h.tt.MoveTo(ui.Point{X: caret.X - caret.H, Y: caret.Y + caret.H/2})
	h.tt.Advance(1500 * time.Millisecond)
	h.tt.Frame()
	if h.tt.HasText("first") {
		t.Fatalf("blame hover survived moving into the text: %q", h.tt.Texts())
	}
}

func TestBlameHoverUncommitted(t *testing.T) {
	h := newHarness(t, gitRepo(t, map[string]string{"a.txt": "one\ntwo\n"}))
	h.readGit()
	d := h.open("a.txt")
	h.settle(func() bool { return d.blameReady })
	d.buf.Set("one\nchanged\n")
	h.tt.Frame()
	h.settle(func() bool { return d.blameReady })
	st := h.a.activeEditor()
	st.GoTo(editor.Pos{Line: 1, Col: len("changed")})
	st.Refresh()
	h.tt.Frame()
	caret, ok := h.tt.TextCaret()
	if !ok {
		t.Fatal("line end caret is not available")
	}
	h.tt.MoveTo(ui.Point{X: caret.X + caret.H, Y: caret.Y + caret.H/2})
	h.tt.Advance(1500 * time.Millisecond)
	h.tt.Frame()
	if !h.tt.HasText(logText("blameUncommitted")) {
		t.Fatalf("uncommitted blame hover missing: %q", h.tt.Texts())
	}
}

func TestBlameHoverPatchLoadsAsyncAndCaches(t *testing.T) {
	h := newHarness(t, gitRepo(t, map[string]string{"a.txt": "one\ntwo\n"}))
	h.readGit()
	d := h.open("a.txt")
	h.settle(func() bool { return d.blameReady })

	st := h.a.activeEditor()
	st.GoTo(editor.Pos{Line: 0, Col: 3})
	h.tt.Frame()
	caret, ok := h.tt.TextCaret()
	if !ok {
		t.Fatal("line end caret is not available")
	}

	var calls atomic.Int32
	var calledOnUIThread atomic.Bool
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	origSummary := blameCommitPatchSummary
	blameCommitPatchSummary = func(ctx context.Context, root, hash string, maxLines int) (string, error) {
		calls.Add(1)
		if uiguard.IsUIThread() {
			calledOnUIThread.Store(true)
		}
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return origSummary(ctx, root, hash, maxLines)
	}
	t.Cleanup(func() {
		blameCommitPatchSummary = origSummary
		select {
		case <-release:
		default:
			close(release)
		}
	})

	uiguard.ClearUIThreadForTest()
	prevMode := uiguard.SetMode(uiguard.ModeStrict)
	unreg := uiguard.RegisterUIThread()
	t.Cleanup(func() {
		unreg()
		uiguard.SetMode(prevMode)
		uiguard.ClearUIThreadForTest()
	})

	// Trigger hover while patch fetch is blocked on release: UI thread must not block.
	h.tt.MoveTo(ui.Point{X: caret.X + caret.H, Y: caret.Y + caret.H/2})
	h.tt.Advance(1500 * time.Millisecond)
	h.tt.Frame()

	if !h.tt.HasText("first") || !h.tt.HasText(d.blame[0].Short) {
		t.Fatalf("blame hover missing immediate metadata: %q", h.tt.Texts())
	}
	if _, total := uiguard.Violations(); total != 0 {
		t.Fatalf("uiguard recorded %d UI-thread blocking violation(s) on blame hover", total)
	}

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for async blame patch fetch to start")
	}
	if calledOnUIThread.Load() {
		t.Fatal("blameCommitPatchSummary ran on the registered UI thread")
	}

	// Unblock git show and settle until the async result posts back and renders.
	close(release)
	key := blamePatchCacheKey(h.a.git.root, d.blame[0].Hash, h.a.workspaceTrusted())
	h.settle(func() bool {
		e := h.a.blamePatchCache().entries[key]
		return e != nil && e.fetched && e.sig.Peek() != ""
	})
	hasPatch := func() bool {
		for _, text := range h.tt.Texts() {
			if strings.Contains(text, "a.txt") && strings.Contains(text, "diff --git") {
				return true
			}
		}
		return false
	}
	if !hasPatch() {
		t.Fatalf("blame hover missing async patch summary after settle: %q", h.tt.Texts())
	}

	if calls.Load() != 1 {
		t.Fatalf("expected 1 CommitPatchSummary call, got %d", calls.Load())
	}
	if _, total := uiguard.Violations(); total != 0 {
		t.Fatalf("uiguard recorded %d UI-thread blocking violation(s) after async patch load", total)
	}

	// Dismiss and hover the same line again: cached patch should render immediately without refetching.
	h.tt.MoveTo(ui.Point{X: caret.X - caret.H, Y: caret.Y + caret.H/2})
	h.tt.Advance(1500 * time.Millisecond)
	h.tt.Frame()
	if h.tt.HasText("first") {
		t.Fatalf("blame hover did not dismiss: %q", h.tt.Texts())
	}

	h.tt.MoveTo(ui.Point{X: caret.X + caret.H, Y: caret.Y + caret.H/2})
	h.tt.Advance(1500 * time.Millisecond)
	h.tt.Frame()
	if !hasPatch() {
		t.Fatalf("cached blame patch summary did not render immediately on repeat hover: %q", h.tt.Texts())
	}
	if calls.Load() != 1 {
		t.Fatalf("repeat hover triggered refetch: calls=%d, want 1", calls.Load())
	}
	if _, total := uiguard.Violations(); total != 0 {
		t.Fatalf("uiguard recorded %d UI-thread blocking violation(s) on repeat hover", total)
	}
}

func TestBlamePatchCacheBoundedEviction(t *testing.T) {
	c := &blamePatchCache{entries: make(map[string]*blamePatchEntry)}
	for i := range blamePatchCacheLimit + 10 {
		key := fmt.Sprintf("/repo\x00%040d\x00t", i)
		c.getOrCreate(key)
	}
	if len(c.entries) != blamePatchCacheLimit {
		t.Fatalf("cache size = %d, want %d", len(c.entries), blamePatchCacheLimit)
	}
	oldestKey := fmt.Sprintf("/repo\x00%040d\x00t", 0)
	if _, exists := c.entries[oldestKey]; exists {
		t.Fatalf("oldest entry %q was not evicted", oldestKey)
	}
	newestKey := fmt.Sprintf("/repo\x00%040d\x00t", blamePatchCacheLimit+9)
	if _, exists := c.entries[newestKey]; !exists {
		t.Fatalf("newest entry %q missing from cache", newestKey)
	}
}

func writeBlameHoverScreenshot(t *testing.T, h *harness, dark bool, name string) {
	t.Helper()
	h.tt.SetDark(dark)
	h.tt.Frame()
	dir := os.Getenv("SEE_BLAME_SCREENSHOT_DIR")
	if dir == "" {
		dir = os.Getenv("HOME")
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, h.tt.Image()); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func writeBlameHoverScreenshots(t *testing.T, h *harness) {
	t.Helper()
	writeBlameHoverScreenshot(t, h, false, "blame-hover-light.png")
	writeBlameHoverScreenshot(t, h, true, "blame-hover-dark.png")
}

func TestBlameZeroFlickerLineShift(t *testing.T) {
	root := gitRepo(t, map[string]string{"file_00.go": "package p\nfunc F00() int { return 0 }\n"})
	writeFile(t, root, "file_00.go", "package p\nfunc F00() int { return 0 }\n// changed\n")

	h := newHarness(t, root)
	h.readGit()
	d := h.open("file_00.go")
	h.a.wsCtx = context.Background()
	d.blameKey = h.a.gitBaseKey(d)
	d.blameVersion = d.buf.Version()
	d.blameLineCount = d.buf.LineCount()
	d.blameReady = true
	d.blame = []git.BlameLine{
		{Hash: "aaa", Short: "aaa", Author: "Alice", Date: time.Now(), Subject: "init"},
		{Hash: "bbb", Short: "bbb", Author: "Bob", Date: time.Now(), Subject: "body"},
		{Hash: "ccc", Short: "ccc", Author: "Carol", Date: time.Now(), Subject: "end"},
	}
	st := h.a.activeEditor()
	st.GoTo(editor.Pos{Line: 1, Col: 0})
	d.buf.Edit(editor.Edit{Start: d.buf.Offset(editor.Pos{Line: 1, Col: 0}), End: d.buf.Offset(editor.Pos{Line: 1, Col: 0}), Text: "// inserted\n"})
	h.a.syncBlame(d)
	if !d.blameProvisional || len(d.blame) != 4 || d.blame[0].Author != "Alice" || !d.blame[1].Uncommitted || d.blame[2].Author != "Bob" {
		t.Fatalf("zero-flicker blame shift failed: provisional=%v lineCount=%d blame=%+v", d.blameProvisional, d.buf.LineCount(), d.blame)
	}
	if got, ok := h.a.lineBlameForGutter(d, 2); !ok || got.Author != "Bob" {
		t.Fatalf("lineBlameForGutter(2) = %+v, %v", got, ok)
	}
	if marks := h.a.blameGutterMarks(d); len(marks) != 4 {
		t.Fatalf("expected 4 non-flickering gutter marks, got %d", len(marks))
	}
}
