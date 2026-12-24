package app

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/langserver"
	"see/internal/lsp"
	"see/internal/testutil"
)

func TestFoldingRangesRefreshAfterEditWithoutSwitchingTabs(t *testing.T) {
	var calls atomic.Int32
	h, d := foldHarness(t, func(context.Context, string) ([]lsp.FoldingRange, error) {
		n := calls.Add(1)
		if n == 1 {
			return []lsp.FoldingRange{{StartLine: 7, EndLine: 9}}, nil
		}
		return []lsp.FoldingRange{{StartLine: 8, EndLine: 11}}, nil
	})
	settleFolds(h, d)
	if end, ok := d.foldFolder.FoldEnd(7); !ok || end != 9 {
		t.Fatalf("initial FoldEnd(7) = %d, %v; want 9, true", end, ok)
	}

	// Edit the buffer in-place without switching tabs: the reactive ui.Effect
	// must trigger a fresh folding range request after foldSettle.
	d.buf.Edit(editor.Edit{Start: 0, End: 0, Text: "// edited\n"})
	h.settle(func() bool {
		h.tt.Frame()
		return calls.Load() >= 2 && d.foldBufVer == d.buf.Version()
	})
	if end, ok := d.foldFolder.FoldEnd(8); !ok || end != 11 {
		t.Fatalf("post-edit FoldEnd(8) = %d, %v; want 11, true", end, ok)
	}
}

func TestUpgradeLanguagePreservesSemanticHighlighterWhenFoldingArrives(t *testing.T) {
	text := foldLSPSource
	releaseFolds := make(chan struct{})
	foldStarted := make(chan struct{})
	var foldOnce sync.Once
	var semCalls atomic.Int32

	root := writeTree(t, map[string]string{"main.go": text})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	h.fc.semanticTypes = []string{"keyword", "variable", "function"}
	h.fc.semanticTokens = func(context.Context, string, int, int) (*lsp.SemanticTokensData, error) {
		semCalls.Add(1)
		return &lsp.SemanticTokensData{Data: []uint32{7, 5, 5, 2, 0}}, nil
	}
	h.fc.foldingRanges = func(ctx context.Context, _ string) ([]lsp.FoldingRange, error) {
		foldOnce.Do(func() { close(foldStarted) })
		select {
		case <-releaseFolds:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return []lsp.FoldingRange{{StartLine: 7, EndLine: 12}}, nil
	}

	var hookCount atomic.Int32
	made := make(chan *semanticHighlighter, 4)
	semanticHighlighterHook = func(hl *semanticHighlighter) {
		hookCount.Add(1)
		select {
		case made <- hl:
		default:
		}
	}
	t.Cleanup(func() { semanticHighlighterHook = nil })

	d := h.open("main.go")
	hl := liveHighlighter(t, h, d, made)

	// Wait for folding request to be in flight, then release it.
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case <-foldStarted:
			goto release
		case fn := <-h.q:
			fn()
		case <-deadline.C:
			t.Fatal("folding range request never started")
		}
	}
release:
	close(releaseFolds)
	settleFolds(h, d)

	if got := hookCount.Load(); got != 1 {
		t.Fatalf("semanticHighlighter created %d times, want 1", got)
	}
	if d.semantic != hl {
		t.Fatal("d.semantic pointer changed when folding ranges arrived")
	}
	if !hl.ready || len(hl.lineOf) == 0 {
		t.Fatal("cached semantic tokens were discarded when folding ranges arrived")
	}
	if got := kindAt(mustTokens(t, hl, 7, "func first() {"), 5); got != editor.TokenFunction {
		t.Fatalf("semantic token color lost after folding wrap: got %v, want function", got)
	}
	if end, ok := d.foldFolder.FoldEnd(7); !ok || end != 12 {
		t.Fatalf("FoldEnd(7) = %d, %v; want 12, true", end, ok)
	}
}

func TestSemanticTokensStaleFallsBackAndCoalescesConcurrentEdits(t *testing.T) {
	text := "package main\n\nvar x int\n"
	secondStarted := make(chan struct{})
	releaseSecond := make(chan struct{})
	var calls atomic.Int32

	h, d, made := semanticHarness(t, text, func(ctx context.Context, _ string, _, _ int) (*lsp.SemanticTokensData, error) {
		n := calls.Add(1)
		if n == 2 {
			close(secondStarted)
			select {
			case <-releaseSecond:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		// Mark identifier at line 2 col 4 length 1 as TokenFunction (differs from base Go tokenizer).
		return &lsp.SemanticTokensData{Data: []uint32{2, 4, 1, 2, 0}}, nil
	})
	hl := liveHighlighter(t, h, d, made)
	if got := kindAt(mustTokens(t, hl, 2, "var x int"), 4); got != editor.TokenFunction {
		t.Fatalf("initial token = %v, want function", got)
	}

	// First edit starts the blocked second fetch and marks tokens stale.
	d.buf.Set("package main\n\nvar y int\n")
	h.tt.Frame()
	select {
	case <-secondStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("second semantic token fetch did not start")
	}

	// While stale, Tokens must fall back to base tokenizer (not cached semantic spans).
	if !hl.stale.Load() {
		t.Fatal("expected semanticHighlighter to be marked stale after edit")
	}
	if got := kindAt(mustTokens(t, hl, 2, "var y int"), 4); got == editor.TokenFunction {
		t.Fatalf("stale semantic token merged onto edited line: got %v", got)
	}

	// Rapid edits while fetch #2 is in flight must coalesce and trigger a fresh fetch.
	d.buf.Set("package main\n\nvar z int\n")
	h.tt.Frame()
	d.buf.Set("package main\n\nvar w int\n")
	h.tt.Frame()
	wantVersion := d.buf.Version()

	close(releaseSecond)
	h.settle(func() bool {
		h.tt.Frame()
		return !hl.stale.Load() && hl.version == wantVersion && calls.Load() >= 3
	})
	if got := kindAt(mustTokens(t, hl, 2, "var w int"), 4); got != editor.TokenFunction {
		t.Fatalf("converged semantic token = %v, want function", got)
	}
}

func TestServerFailureClearsDiagnosticsAndRecoveryRepopulatesAnnotations(t *testing.T) {
	var (
		mu          sync.Mutex
		exitCb      func(error)
		foldCalls   atomic.Int32
		linkCalls   atomic.Int32
		inlayCalls  atomic.Int32
		semCalls    atomic.Int32
		clientIndex atomic.Int32
	)
	root := writeTree(t, map[string]string{
		"main.go":  foldLSPSource,
		"other.go": "package example\n\nfunc other() {}\n",
	})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	h.fc.semanticTypes = []string{"keyword", "variable", "function"}
	h.fc.semanticTokens = func(context.Context, string, int, int) (*lsp.SemanticTokensData, error) {
		semCalls.Add(1)
		return &lsp.SemanticTokensData{Data: []uint32{7, 5, 5, 2, 0}}, nil
	}
	h.fc.foldingRanges = func(context.Context, string) ([]lsp.FoldingRange, error) {
		foldCalls.Add(1)
		return []lsp.FoldingRange{{StartLine: 7, EndLine: 12}}, nil
	}
	h.fc.documentLinks = func(context.Context, string) ([]lsp.DocumentLink, error) {
		linkCalls.Add(1)
		return []lsp.DocumentLink{{
			Range:  lsp.Range{Start: lsp.Position{Line: 3, Character: 1}, End: lsp.Position{Line: 3, Character: 6}},
			Target: "https://pkg.go.dev/fmt",
		}}, nil
	}
	h.fc.inlayHints = func(context.Context, string, lsp.Range) ([]lsp.InlayHint, error) {
		inlayCalls.Add(1)
		return []lsp.InlayHint{{
			Position: lsp.Position{Line: 7, Character: 12},
			Label:    ": void",
			Kind:     1,
		}}, nil
	}
	h.a.startLSP = func(func(string, ...any)) langserver.Starter {
		return func(_ context.Context, _ string, _ []lsp.WorkspaceFolder, onExit func(error)) (langserver.Client, error) {
			clientIndex.Add(1)
			mu.Lock()
			exitCb = onExit
			mu.Unlock()
			return h.fc, nil
		}
	}
	h.a.stopLanguageServers()
	h.a.initLanguageServers()

	d := h.open("main.go")
	h.settle(func() bool {
		h.tt.Frame()
		return foldCalls.Load() >= 1 && linkCalls.Load() >= 1 && inlayCalls.Load() >= 1 && semCalls.Load() >= 1
	})

	// Publish an open-buffer diagnostic via the server's handler.
	snap := d.buf.Snapshot()
	h.a.diagnosticsHandler(h.a.gen)(h.a.lsp, langserver.DiagnosticReport{
		Client: h.fc,
		URI:    d.uri,
		Buffer: &snap,
		Items: []lsp.Diagnostic{{
			Range:    lsp.Range{Start: lsp.Position{Line: 0, Character: 0}, End: lsp.Position{Line: 0, Character: 7}},
			Severity: 1,
			Message:  "test error",
		}},
	})
	h.settle(func() bool {
		return len(d.diagnostics) == 1 && len(h.a.problemLocations()) == 1
	})

	// Crash the server -> Failed must clear open-buffer diagnostics and Problems.
	mu.Lock()
	crash := exitCb
	mu.Unlock()
	crash(errors.New("gopls crashed"))
	h.settle(func() bool {
		h.tt.Frame()
		return h.a.lspState == langserver.Failed && len(d.diagnostics) == 0 && len(h.a.problemLocations()) == 0
	})

	foldBefore := foldCalls.Load()
	linkBefore := linkCalls.Load()
	inlayBefore := inlayCalls.Load()
	semBefore := semCalls.Load()

	// Retry server -> Ready must bump server epoch and repopulate all annotations without switching tabs.
	h.a.retryLSP()
	h.settle(func() bool {
		h.tt.Frame()
		return h.a.lspState == langserver.Ready &&
			foldCalls.Load() > foldBefore &&
			linkCalls.Load() > linkBefore &&
			inlayCalls.Load() > inlayBefore &&
			semCalls.Load() > semBefore
	})
}

func TestToolbarUnservedFileShowsNoGoplsErrorPill(t *testing.T) {
	root := writeTree(t, map[string]string{
		"main.go":   "package main\n",
		"README.md": "# Hello\n",
		"data.json": "{}\n",
	})
	h := newHarness(t, root)
	h.open("main.go")
	h.a.onServerState(h.a.lsp, "gopls", langserver.Failed, errors.New("gopls missing"), false)
	h.tt.Frame()

	state, _, name, _ := h.a.activeServer()
	if state != langserver.Failed || name != "gopls" {
		t.Fatalf("main.go activeServer = (%v, %q), want (Failed, gopls)", state, name)
	}

	h.open("README.md")
	h.tt.Frame()
	state, err, name, retry := h.a.activeServer()
	if state != langserver.Off || err != nil || name != "" || retry != nil {
		t.Fatalf("README.md activeServer = (%v, %v, %q, %v), want empty/Off", state, err, name, retry != nil)
	}
	if h.tt.HasText("gopls") {
		t.Fatalf("toolbar showed gopls error pill on Markdown file: %q", h.tt.Texts())
	}

	h.open("data.json")
	h.tt.Frame()
	if state, _, name, _ := h.a.activeServer(); state != langserver.Off || name != "" {
		t.Fatalf("data.json activeServer = (%v, %q), want (Off, \"\")", state, name)
	}
}

func TestResolveCodeActionDropsStaleEditAfterBufferChange(t *testing.T) {
	root := writeTree(t, map[string]string{"main.go": "package main\n\nfunc f() {}\n"})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	d := h.open("main.go")

	started, release := make(chan struct{}), make(chan struct{})
	h.fc.resolveCodeAction = func(ctx context.Context, action lsp.CodeAction) (*lsp.CodeAction, error) {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		action.Edit = &lsp.WorkspaceEdit{
			Changes: map[string][]lsp.TextEdit{
				d.uri: {{
					Range:   lsp.Range{Start: lsp.Position{Line: 0, Character: 0}, End: lsp.Position{Line: 0, Character: 7}},
					NewText: "BROKEN",
				}},
			},
		}
		return &action, nil
	}

	cs := &codeActions{
		doc:     d,
		server:  h.a.lsp,
		client:  h.fc,
		version: d.buf.Version(),
	}
	h.a.resolveCodeAction(cs, lsp.CodeAction{Title: "Quick fix"})

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("resolveCodeAction never started")
	}

	// User edits the buffer while resolve is in flight.
	d.buf.Edit(editor.Edit{Start: 0, End: 0, Text: "// user edit\n"})
	wantText := d.buf.String()

	close(release)
	testutil.Eventually(t, 5*time.Second, nil, func() bool {
		drainHarnessPosts(h)
		return !h.a.finding
	}, "resolveCodeAction did not settle")

	if got := d.buf.String(); got != wantText {
		t.Fatalf("stale resolved code action mutated edited buffer:\ngot:  %q\nwant: %q", got, wantText)
	}
}

func TestReleaseIfUnusedCancelsInlayTimerAndContext(t *testing.T) {
	root := writeTree(t, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	d := h.open("main.go")
	st := h.a.activeEditor()
	h.a.syncInlayHints(d, st)

	p := d.paneInlays(st)
	if p == nil || p.timer == nil || p.cancel == nil {
		t.Fatal("expected pending inlay timer and cancel func before tab close")
	}
	h.a.closeTab(h.a.focus, d.path)
	if d.paneInlays(st) != nil || p.timer != nil || p.cancel != nil {
		t.Fatalf("releaseIfUnused leaked inlay state: pane=%v timer=%v cancel=%v", d.paneInlays(st) != nil, p.timer != nil, p.cancel != nil)
	}
}
