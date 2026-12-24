package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/langserver"
	"see/internal/lsp"
	"see/internal/operr"
	"see/internal/testutil"
	"see/locales"
)

func withFastLSPRetryBackoffs(t *testing.T) {
	t.Helper()
	orig := lspRetryBackoffs
	lspRetryBackoffs = []time.Duration{
		10 * time.Millisecond,
		20 * time.Millisecond,
		30 * time.Millisecond,
	}
	t.Cleanup(func() { lspRetryBackoffs = orig })
}

func TestSplitPaneInlaysIndependentWithoutCrossCancellation(t *testing.T) {
	root := writeTree(t, map[string]string{
		"main.go":  bigInlaySource(200),
		"other.go": "package main\n\nfunc other() {}\n",
	})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)

	var canceled atomic.Int32
	h.fc.inlayHints = func(ctx context.Context, _ string, r lsp.Range) ([]lsp.InlayHint, error) {
		// Brief delay so concurrent requests from both panes overlap in flight.
		select {
		case <-time.After(20 * time.Millisecond):
		case <-ctx.Done():
			canceled.Add(1)
			return nil, ctx.Err()
		}
		var hints []lsp.InlayHint
		for line := r.Start.Line; line <= r.End.Line; line += 4 {
			hints = append(hints, lsp.InlayHint{
				Position: lsp.Position{Line: line, Character: 2},
				Label:    fmt.Sprintf(": L%d", line),
				Kind:     1,
			})
		}
		return hints, nil
	}

	d := h.open("main.go")
	leftGroup := h.a.focus
	leftSt := leftGroup.eds[d.path]
	if leftSt == nil {
		t.Fatal("left editor state missing")
	}

	// Open the same document in a second split pane at a distinct scroll offset.
	h.a.splitActive(sideRight)
	h.tt.Frame()
	groups := h.a.groups()
	if len(groups) != 2 {
		t.Fatalf("expected 2 groups after split, got %d", len(groups))
	}
	rightGroup := groups[1]
	rightSt := rightGroup.eds[d.path]
	if rightSt == nil || rightSt == leftSt {
		t.Fatalf("expected distinct editor state in right pane: left=%p right=%p", leftSt, rightSt)
	}

	// Scroll right pane far down so both panes have completely disjoint visible ranges.
	rightSt.SetScrollY(rightSt.LineTop(120))
	h.tt.Frame()

	// Reset cancellation counter after initial split setup and render multiple frames
	// while both panes are visible simultaneously.
	canceled.Store(0)
	h.settle(func() bool {
		h.tt.Frame()
		lp := d.paneInlays(leftSt)
		rp := d.paneInlays(rightSt)
		return lp != nil && len(lp.languageInlays) > 0 && lp.key.first < 20 &&
			rp != nil && len(rp.languageInlays) > 0 && rp.key.first >= 100
	})

	// Render additional frames with both panes visible; neither should cancel the other.
	for i := 0; i < 10; i++ {
		h.tt.Frame()
	}
	if got := canceled.Load(); got != 0 {
		t.Fatalf("cross-pane inlay cancellations = %d, want 0", got)
	}

	leftInlays := h.a.editorInlays(d, leftSt)
	rightInlays := h.a.editorInlays(d, rightSt)
	if len(leftInlays) == 0 || len(rightInlays) == 0 {
		t.Fatalf("expected inlays in both panes: left=%d right=%d", len(leftInlays), len(rightInlays))
	}
	if leftInlays[0].Text == rightInlays[0].Text {
		t.Fatalf("expected distinct hints for distinct scroll ranges: left=%q right=%q", leftInlays[0].Text, rightInlays[0].Text)
	}

	// Switching the right pane away from main.go cleans up rightSt's inlay state
	// while preserving leftSt's cached inlays.
	rightPane := d.paneInlays(rightSt)
	h.a.focus = rightGroup
	h.open("other.go")
	if d.paneInlays(rightSt) != nil || rightPane.timer != nil || rightPane.cancel != nil {
		t.Fatalf("switching pane away leaked inlay state: present=%v timer=%v cancel=%v",
			d.paneInlays(rightSt) != nil, rightPane.timer != nil, rightPane.cancel != nil)
	}
	if d.paneInlays(leftSt) == nil || len(d.paneInlays(leftSt).languageInlays) == 0 {
		t.Fatal("switching right pane cleared left pane's inlays")
	}

	// Closing the remaining pane cleans up leftSt's inlay state.
	leftPane := d.paneInlays(leftSt)
	h.a.closeTab(leftGroup, d.path)
	if d.paneInlays(leftSt) != nil || leftPane.timer != nil || leftPane.cancel != nil {
		t.Fatalf("closing pane leaked inlay state: present=%v timer=%v cancel=%v",
			d.paneInlays(leftSt) != nil, leftPane.timer != nil, leftPane.cancel != nil)
	}
}

func TestInlayHintsRetriesAfterTransientError(t *testing.T) {
	withFastLSPRetryBackoffs(t)
	var calls atomic.Int32
	h, d, st := inlayHarness(t, func(context.Context, string, lsp.Range) ([]lsp.InlayHint, error) {
		if calls.Add(1) == 1 {
			return nil, errors.New("temporary server busy")
		}
		return []lsp.InlayHint{{Position: lsp.Position{Line: 5, Character: 4}, Label: ": int", Kind: 1}}, nil
	})

	h.settle(func() bool {
		h.tt.Frame()
		return len(docLanguageInlays(d, st)) == 1
	})
	if got := calls.Load(); got != 2 {
		t.Fatalf("InlayHints calls = %d, want 2 (1 transient error + 1 retry)", got)
	}
	if p := d.paneInlays(st); p == nil || p.retry.attempts != 0 {
		t.Fatalf("retry counter was not reset after success: %+v", p)
	}
}

func TestFoldingRangesRetriesAfterTransientError(t *testing.T) {
	withFastLSPRetryBackoffs(t)
	var calls atomic.Int32
	h, d := foldHarness(t, func(context.Context, string) ([]lsp.FoldingRange, error) {
		if calls.Add(1) == 1 {
			return nil, errors.New("temporary server busy")
		}
		return []lsp.FoldingRange{{StartLine: 7, EndLine: 12}}, nil
	})

	settleFolds(h, d)
	if got := calls.Load(); got != 2 {
		t.Fatalf("FoldingRanges calls = %d, want 2 (1 transient error + 1 retry)", got)
	}
	if d.foldRetry.attempts != 0 {
		t.Fatalf("foldRetry.attempts = %d, want 0 after success", d.foldRetry.attempts)
	}
}

func TestDocumentLinksRetriesAfterTransientError(t *testing.T) {
	withFastLSPRetryBackoffs(t)
	var calls atomic.Int32
	h, d := linkHarness(t, func(context.Context, string) ([]lsp.DocumentLink, error) {
		if calls.Add(1) == 1 {
			return nil, errors.New("temporary server busy")
		}
		return []lsp.DocumentLink{{
			Range:  lsp.Range{Start: lsp.Position{Line: 2, Character: 8}, End: lsp.Position{Line: 2, Character: 13}},
			Target: "https://pkg.go.dev/fmt",
		}}, nil
	})

	settleLinks(h, d)
	if got := calls.Load(); got != 2 {
		t.Fatalf("DocumentLinks calls = %d, want 2 (1 transient error + 1 retry)", got)
	}
	if d.linkRetry.attempts != 0 {
		t.Fatalf("linkRetry.attempts = %d, want 0 after success", d.linkRetry.attempts)
	}
}

func TestSemanticTokensRetriesAfterTransientError(t *testing.T) {
	withFastLSPRetryBackoffs(t)
	var calls atomic.Int32
	text := "package main\n\nvar x int\n"
	h, d, made := semanticHarness(t, text, func(context.Context, string, int, int) (*lsp.SemanticTokensData, error) {
		if calls.Add(1) == 1 {
			return nil, errors.New("temporary server busy")
		}
		return &lsp.SemanticTokensData{Data: []uint32{2, 4, 1, 2, 0}}, nil
	})

	hl := liveHighlighter(t, h, d, made)
	if got := calls.Load(); got != 2 {
		t.Fatalf("SemanticTokens calls = %d, want 2 (1 transient error + 1 retry)", got)
	}
	if got := kindAt(mustTokens(t, hl, 2, "var x int"), 4); got != editor.TokenFunction {
		t.Fatalf("semantic token after retry = %v, want function", got)
	}
	if hl.retry.attempts != 0 {
		t.Fatalf("semantic retry attempts = %d, want 0 after success", hl.retry.attempts)
	}
}

func TestLSPRetryIsBoundedAndSkipsUnsupportedOrCanceled(t *testing.T) {
	withFastLSPRetryBackoffs(t)

	t.Run("bounded at 3 retries", func(t *testing.T) {
		var calls atomic.Int32
		h, d := foldHarness(t, func(context.Context, string) ([]lsp.FoldingRange, error) {
			calls.Add(1)
			return nil, errors.New("persistent transient error")
		})
		// Initial attempt + 3 retries = 4 calls total.
		h.settle(func() bool {
			h.tt.Frame()
			return calls.Load() >= 4 && d.foldRetry.timer == nil
		})
		// Wait past another backoff window to verify no 5th call fires.
		time.Sleep(80 * time.Millisecond)
		drainHarnessPosts(h)
		if got := calls.Load(); got != 4 {
			t.Fatalf("FoldingRanges calls = %d, want bounded 4 (1 initial + 3 retries)", got)
		}
	})

	t.Run("unsupported error is never retried", func(t *testing.T) {
		var calls atomic.Int32
		h, d := linkHarness(t, func(context.Context, string) ([]lsp.DocumentLink, error) {
			calls.Add(1)
			return nil, operr.New(operr.Unsupported, operr.Permanent, nil)
		})
		h.settle(func() bool {
			h.tt.Frame()
			return calls.Load() >= 1 && d.linkCancel == nil
		})
		time.Sleep(80 * time.Millisecond)
		drainHarnessPosts(h)
		if got := calls.Load(); got != 1 {
			t.Fatalf("unsupported DocumentLinks retried: calls = %d, want 1", got)
		}
	})

	t.Run("canceled error is never retried", func(t *testing.T) {
		if shouldRetryLSPAnnotation(context.Background(), context.Canceled) {
			t.Fatal("shouldRetryLSPAnnotation returned true for context.Canceled")
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if shouldRetryLSPAnnotation(ctx, errors.New("transient")) {
			t.Fatal("shouldRetryLSPAnnotation returned true for canceled ctx")
		}
		if shouldRetryLSPAnnotation(context.Background(), &lsp.Error{Code: lsp.CodeMethodNotFound, Message: "not found"}) {
			t.Fatal("shouldRetryLSPAnnotation returned true for CodeMethodNotFound")
		}
	})
}

func TestResolveAndOpenDocLinkConcurrentReloadAndCloseRaceFree(t *testing.T) {
	root := writeTree(t, map[string]string{
		"main.go": "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println() }\n",
	})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)

	resolveStarted := make(chan struct{})
	releaseResolve := make(chan struct{})
	var startOnce sync.Once
	var resolvedCount atomic.Int32

	h.fc.documentLinks = func(context.Context, string) ([]lsp.DocumentLink, error) {
		return nil, nil
	}
	h.fc.documentLinkResolve = func(ctx context.Context, link *lsp.DocumentLink) (*lsp.DocumentLink, error) {
		startOnce.Do(func() { close(resolveStarted) })
		select {
		case <-releaseResolve:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		resolvedCount.Add(1)
		out := *link
		out.Target = "https://pkg.go.dev/fmt"
		return &out, nil
	}

	d := h.open("main.go")
	link := &docLink{
		start: 22,
		end:   27,
		data: lsp.DocumentLink{
			Range: lsp.Range{Start: lsp.Position{Line: 2, Character: 8}, End: lsp.Position{Line: 2, Character: 13}},
			Data:  json.RawMessage(`{"id":1}`),
		},
	}

	// Start lazy resolution, then concurrently mutate/replace the buffer and close the tab.
	h.a.resolveAndOpenDocLink(d, link)
	select {
	case <-resolveStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("documentLink/resolve did not start")
	}

	// Replace buffer and mutate link.data on the UI thread while background goroutine is running.
	link.data.Data[0] = ' '
	d.buf = editor.NewBuffer("package main\n// reloaded\n")
	h.a.closeTab(h.a.focus, d.path)

	close(releaseResolve)
	testutil.Eventually(t, 5*time.Second, nil, func() bool {
		drainHarnessPosts(h)
		return resolvedCount.Load() == 1
	}, "resolveAndOpenDocLink goroutine did not finish")
	drainHarnessPosts(h)

	if len(h.tt.OpenedURLs()) != 0 {
		t.Fatalf("stale resolved link opened after buffer replacement/close: %v", h.tt.OpenedURLs())
	}
}

func TestOnServerStateInvalidatesHoverCacheOnFailedAndReady(t *testing.T) {
	root := writeTree(t, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	d := h.open("main.go")

	seedHover := func() {
		h.a.hover.cache = map[hoverKey]hoverResult{
			{path: d.path, version: d.buf.Version(), offset: 0}: {
				start: 0, end: 7, markdown: "cached hover", at: time.Now(),
			},
		}
	}

	// Transition to Failed must invalidate hover cache immediately.
	seedHover()
	epochBefore := h.a.hover.epoch
	h.a.onServerState(h.a.lsp, "gopls", langserver.Failed, errors.New("crashed"), false)
	if len(h.a.hover.cache) != 0 {
		t.Fatalf("hover cache survived langserver.Failed transition: %+v", h.a.hover.cache)
	}
	if h.a.hover.epoch <= epochBefore {
		t.Fatalf("hover epoch did not advance on Failed: before=%d after=%d", epochBefore, h.a.hover.epoch)
	}

	// Transition to Ready must also invalidate hover cache immediately.
	seedHover()
	epochBefore = h.a.hover.epoch
	h.a.onServerState(h.a.lsp, "gopls", langserver.Ready, nil, false)
	if len(h.a.hover.cache) != 0 {
		t.Fatalf("hover cache survived langserver.Ready transition: %+v", h.a.hover.cache)
	}
	if h.a.hover.epoch <= epochBefore {
		t.Fatalf("hover epoch did not advance on Ready: before=%d after=%d", epochBefore, h.a.hover.epoch)
	}
}

func TestToolbarDegradedStateShowsClickableRetryButton(t *testing.T) {
	root := writeTree(t, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	h.tt.Resize(1000, 600)
	h.open("main.go")

	h.a.onServerState(h.a.lsp, "gopls", langserver.Degraded, errors.New("sync timeout"), false)
	h.tt.Frame()

	retryLabel := locales.MsgRetry() + "gopls"
	if _, ok := h.tt.Find(retryLabel); !ok {
		t.Fatalf("degraded toolbar missing Retry button %q; texts=%q", retryLabel, h.tt.Texts())
	}

	epochBefore := h.a.serverEpochPeek(h.a.lsp)
	if err := h.tt.Click(retryLabel); err != nil {
		t.Fatalf("clicking degraded Retry button failed: %v", err)
	}
	h.tt.Frame()
	if got := h.a.serverEpochPeek(h.a.lsp); got <= epochBefore {
		t.Fatalf("clicking degraded Retry button did not trigger retryServer: epoch %d -> %d", epochBefore, got)
	}
}
