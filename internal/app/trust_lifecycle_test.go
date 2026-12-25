package app

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/langserver"
	"see/internal/lsp"
	"see/internal/tasks"
	"see/locales"
)

func TestTrustBannerVisibleOnEmptyWorkspaceAndNonEditorTabs(t *testing.T) {
	root := writeTree(t, map[string]string{"a.go": "package a\nfunc f() {}\n"})
	h := newHarness(t, root)

	// 1. Empty workspace (no tabs open): clicking Trust Folder in Problems shows
	// the window-level trust banner.
	h.a.showProblems()
	h.tt.Frame()
	if err := h.tt.Click(h.a.trustButtonLabel()); err != nil {
		t.Fatalf("click Problems trust trigger: %v", err)
	}
	h.tt.Frame()
	if !h.tt.HasText(h.a.trustBannerLead()) {
		t.Fatalf("window-level trust banner not visible on empty workspace; texts=%q", h.tt.Texts())
	}

	// Dismiss via Not Now.
	if err := h.tt.Click(locales.NotNow()); err != nil {
		t.Fatalf("click Not Now: %v", err)
	}
	h.tt.Frame()
	if h.tt.HasText(h.a.trustBannerLead()) {
		t.Fatal("trust banner remained visible after Not Now")
	}

	// 2. Non-editor tab (Git Log): triggering a task while untrusted shows the
	// window-level trust banner, and clicking Trust runs the non-LSP continuation.
	h.a.openGitLog()
	h.tt.Frame()
	ranContinuation := false
	h.a.requestTrust(func() { ranContinuation = true })
	h.tt.Frame()
	if !h.tt.HasText(h.a.trustBannerLead()) {
		t.Fatal("window-level trust banner hidden on Git Log tab")
	}
	h.a.trust()
	h.tt.Frame()
	if h.tt.HasText(h.a.trustBannerLead()) {
		t.Fatal("trust banner remained visible after granting trust")
	}
	if !ranContinuation {
		t.Fatal("non-LSP continuation did not run immediately on trust grant")
	}
}

func TestTrustTriggerFromTasksPRReviewAndQuickOpenOnEmptyWorkspace(t *testing.T) {
	root := writeTree(t, map[string]string{"go.mod": "module example.com/t\n\ngo 1.22\n", "main.go": "package main\nfunc main() {}\n"})
	h := newHarness(t, root)

	// Tasks trigger on empty workspace.
	h.a.runGoTask(tasks.Build)
	h.tt.Frame()
	if !h.a.trustAsk || !h.tt.HasText(h.a.trustBannerLead()) {
		t.Fatal("Tasks trust trigger did not display window-level trust banner on empty workspace")
	}
	h.a.dismissTrust()
	h.tt.Frame()

	// PR Review trigger on empty workspace.
	h.a.openPullRequestReview()
	h.tt.Frame()
	if !h.a.trustAsk || !h.tt.HasText(h.a.trustBannerLead()) {
		t.Fatal("PR Review trust trigger did not display window-level trust banner on empty workspace")
	}
	h.a.dismissTrust()
	h.tt.Frame()

	// Quick Open symbol mode trigger on empty workspace.
	h.a.openQuickPanel("#main")
	h.tt.Frame()
	if err := h.tt.Click(h.a.trustSearchButton()); err != nil {
		t.Fatalf("click Quick Open trust trigger: %v", err)
	}
	h.tt.Frame()
	if !h.a.trustAsk || !h.tt.HasText(h.a.trustBannerLead()) {
		t.Fatal("Quick Open trust trigger did not display window-level trust banner on empty workspace")
	}
}

func TestTrustAndConfirmBannersStayWithinEditorColumn(t *testing.T) {
	root := writeTree(t, map[string]string{"a.go": "package a\nfunc f() {}\n"})
	h := newHarness(t, root)
	h.tt.Resize(1280, 760)
	h.a.sidebarOff.Set(false)
	h.open("a.go")
	h.a.setRightSidebarTab("file")
	h.a.setRightSidebarOpen(true)
	h.a.requestTrust(nil)
	h.tt.Frame()

	sidebarRight := h.a.sidebarW.Peek()
	inspector, ok := h.tt.Find(rightSidebarText("inspectorIdentity"))
	if !ok {
		t.Fatalf("right sidebar not visible")
	}

	lead, ok := h.tt.Find(h.a.trustBannerLead())
	if !ok {
		t.Fatalf("trust banner lead not found")
	}
	if lead.X < sidebarRight {
		t.Fatalf("trust banner overlapped left sidebar: lead.X=%.1f < sidebarRight=%.1f", lead.X, sidebarRight)
	}
	trustBtn, ok := h.tt.Find(h.a.trustButtonLabel())
	if !ok {
		t.Fatalf("trust button not found")
	}
	if trustBtn.X+trustBtn.W > inspector.X {
		t.Fatalf("trust banner overlapped right sidebar: button right=%.1f > inspector.X=%.1f", trustBtn.X+trustBtn.W, inspector.X)
	}

	// Confirm in-window fallback banner must also stay strictly inside the editor column.
	const confirmMsg = "Discard unsaved changes before closing?"
	h.a.confirm.Set(&confirmation{
		message:  confirmMsg,
		inWindow: true,
		actions:  []action{{label: "Cancel", fn: func() {}}},
	})
	h.tt.Frame()

	confirmRect, ok := h.tt.Find(confirmMsg)
	if !ok {
		t.Fatalf("in-window confirm banner not found")
	}
	if confirmRect.X < sidebarRight {
		t.Fatalf("in-window confirm banner overlapped left sidebar: X=%.1f < sidebarRight=%.1f", confirmRect.X, sidebarRight)
	}
	if confirmRect.X+confirmRect.W > inspector.X {
		t.Fatalf("in-window confirm banner overlapped right sidebar: right=%.1f > inspector.X=%.1f", confirmRect.X+confirmRect.W, inspector.X)
	}
}

func installDelayedStarter(h *harness, client langserver.Client) (started <-chan struct{}, release func()) {
	startedCh := make(chan struct{}, 4)
	releaseCh := make(chan struct{})
	var once sync.Once
	h.a.startLSP = func(func(string, ...any)) langserver.Starter {
		return func(ctx context.Context, root string, _ []lsp.WorkspaceFolder, _ func(error)) (langserver.Client, error) {
			select {
			case startedCh <- struct{}{}:
			default:
			}
			select {
			case <-releaseCh:
				return client, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	h.a.stopLanguageServers()
	h.a.initLanguageServers()
	return startedCh, func() { once.Do(func() { close(releaseCh) }) }
}

func TestDeferredLSPContinuationsWaitForServerReady(t *testing.T) {
	t.Run("format", func(t *testing.T) {
		root := writeTree(t, map[string]string{"a.go": "package a\nfunc  f() {}\n"})
		h := newHarness(t, root)
		h.fc.format.document = &struct {
			opts  lsp.FormattingOptions
			edits []lsp.TextEdit
			err   error
		}{
			edits: []lsp.TextEdit{{
				Range:   lsp.Range{Start: lsp.Position{Line: 1, Character: 0}, End: lsp.Position{Line: 1, Character: 12}},
				NewText: "func f() {}",
			}},
		}
		started, release := installDelayedStarter(h, h.fc)
		defer release()

		d := h.open("a.go")
		st := h.a.activeEditor()
		h.a.formatAt(h.a.focus, d, st, false)
		if !h.a.trustAsk {
			t.Fatal("formatAt did not request trust")
		}
		if h.a.lsp.Current() != nil {
			t.Fatal("untrusted workspace started language server")
		}

		h.a.trust()
		waitForSignalOrTimeout(t, h, started, "delayed LSP start")
		// Must not have shown "Code actions unavailable" while waiting.
		if strings.Contains(h.feedbackText(), locales.MsgCodeActionUnavailable()) {
			t.Fatalf("unexpected unavailable notice while waiting: %q", h.feedbackText())
		}
		release()
		h.settle(func() bool { return d.buf.String() == "package a\nfunc f() {}\n" })
		if strings.Contains(h.feedbackText(), locales.MsgCodeActionUnavailable()) {
			t.Fatalf("unexpected unavailable notice after ready: %q", h.feedbackText())
		}
	})

	t.Run("codeAction", func(t *testing.T) {
		root := writeTree(t, map[string]string{"a.go": "package a\nfunc f() {}\n"})
		h := newHarness(t, root)
		h.fc.codeActions = []lsp.CodeAction{{Title: "Organize Imports"}}
		started, release := installDelayedStarter(h, h.fc)
		defer release()

		d := h.open("a.go")
		st := h.a.activeEditor()
		h.a.codeActionAt(h.a.focus, d, st)
		if !h.a.trustAsk {
			t.Fatal("codeActionAt did not request trust")
		}

		h.a.trust()
		waitForSignalOrTimeout(t, h, started, "delayed LSP start")
		release()
		h.settle(func() bool { return h.a.codeActions != nil && len(h.a.codeActions.list) == 1 })
		if strings.Contains(h.feedbackText(), locales.MsgCodeActionUnavailable()) {
			t.Fatalf("unexpected unavailable notice: %q", h.feedbackText())
		}
	})

	t.Run("renameSymbol", func(t *testing.T) {
		root := writeTree(t, map[string]string{"a.go": "package a\nfunc helper() {}\n"})
		h := newHarness(t, root)
		h.fc.rename = func(context.Context, string, lsp.Position, string) (*lsp.WorkspaceEdit, error) {
			return &lsp.WorkspaceEdit{}, nil
		}
		h.fc.prepareRename = func(context.Context, string, lsp.Position) (*lsp.PrepareRenameResult, error) {
			return &lsp.PrepareRenameResult{
				Range:       lsp.Range{Start: lsp.Position{Line: 1, Character: 5}, End: lsp.Position{Line: 1, Character: 11}},
				Placeholder: "helper",
			}, nil
		}
		started, release := installDelayedStarter(h, h.fc)
		defer release()

		d := h.open("a.go")
		st := h.a.activeEditor()
		st.GoTo(editor.Pos{Line: 1, Col: 6})
		h.a.renameSymbolAt(h.a.focus, d, st)
		if !h.a.trustAsk {
			t.Fatal("renameSymbolAt did not request trust")
		}

		h.a.trust()
		waitForSignalOrTimeout(t, h, started, "delayed LSP start")
		release()
		h.settle(func() bool { return h.a.rename != nil })
		if strings.Contains(h.feedbackText(), locales.MsgCodeActionUnavailable()) {
			t.Fatalf("unexpected unavailable notice: %q", h.feedbackText())
		}
	})
}

func TestDeferredLSPContinuationsAbortSilentlyOnInvalidation(t *testing.T) {
	cases := []struct {
		name       string
		invalidate func(h *harness, d *doc, st *editor.State)
	}{
		{
			name: "bufferEdit",
			invalidate: func(h *harness, d *doc, st *editor.State) {
				st.Insert("// edited\n")
			},
		},
		{
			name: "tabClose",
			invalidate: func(h *harness, d *doc, st *editor.State) {
				h.a.closeTab(h.a.focus, d.path)
			},
		},
		{
			name: "trustRevoke",
			invalidate: func(h *harness, d *doc, st *editor.State) {
				h.a.removeTrust(h.a.root)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := writeTree(t, map[string]string{"a.go": "package a\nfunc f() {}\n"})
			h := newHarness(t, root)
			h.fc.codeActions = []lsp.CodeAction{{Title: "Quick Fix"}}
			started, release := installDelayedStarter(h, h.fc)
			defer release()

			d := h.open("a.go")
			st := h.a.activeEditor()
			h.a.codeActionAt(h.a.focus, d, st)
			h.a.trust()
			waitForSignalOrTimeout(t, h, started, "delayed LSP start")

			tc.invalidate(h, d, st)
			release()
			h.drain()
			h.tt.Frame()

			if h.a.codeActions != nil {
				t.Fatalf("%s: deferred codeAction ran despite invalidation", tc.name)
			}
			if strings.Contains(h.feedbackText(), locales.MsgCodeActionUnavailable()) {
				t.Fatalf("%s: showed unavailable notice on silent abort: %q", tc.name, h.feedbackText())
			}
		})
	}
}

func TestFeatureCachesRefreshOnTrustGrant(t *testing.T) {
	root := writeTree(t, map[string]string{
		"a.go": foldLSPSource,
		"b.go": "package example\n\nimport \"fmt\"\n\nfunc helper() { fmt.Println() }\n",
	})
	h := newHarness(t, root)
	lspSymbols := []lsp.DocumentSymbol{
		{Name: "LSPOnlySymbol", Kind: 12, Position: lsp.Position{Line: 7, Character: 5}, Range: lsp.Range{Start: lsp.Position{Line: 7}, End: lsp.Position{Line: 9}}},
	}
	h.fc.documentSymbols = func(context.Context, string) ([]lsp.DocumentSymbol, error) {
		return lspSymbols, nil
	}
	h.fc.hover = func(context.Context, string, lsp.Position) (string, *lsp.Range, error) {
		return "```go\nfunc helper()\n```\n\nReturns the LSP hover doc.", nil, nil
	}
	h.fc.foldingRanges = func(context.Context, string) ([]lsp.FoldingRange, error) {
		return []lsp.FoldingRange{{StartLine: 7, EndLine: 12, Kind: "region"}}, nil
	}
	h.fc.documentLinks = func(context.Context, string) ([]lsp.DocumentLink, error) {
		return []lsp.DocumentLink{{
			Range:  lsp.Range{Start: lsp.Position{Line: 0, Character: 0}, End: lsp.Position{Line: 0, Character: 7}},
			Target: "https://pkg.go.dev/fmt",
		}}, nil
	}
	h.a.startLSP = func(func(string, ...any)) langserver.Starter {
		return func(context.Context, string, []lsp.WorkspaceFolder, func(error)) (langserver.Client, error) {
			return h.fc, nil
		}
	}
	h.a.stopLanguageServers()
	h.a.initLanguageServers()

	// Open two tabs while untrusted: a.go (background) and b.go (active).
	docA := h.open("a.go")
	docB := h.open("b.go")
	h.a.navigator.Set(navOutline)
	h.a.setRightSidebarOpen(true)
	stB := h.a.activeEditor()
	stB.GoTo(stB.Buffer.Pos(strings.Index(docB.buf.String(), "helper")))
	h.tt.Frame()

	// While untrusted: Outline uses static fallback, Quick Help caches untrusted subject,
	// and neither folding ranges nor document links have been fetched.
	h.a.requestInspector(inspectorSubject{
		path:    docB.path,
		doc:     docB,
		version: docB.buf.Version(),
		offset:  strings.Index(docB.buf.String(), "helper"),
		name:    "helper",
	})
	if !h.a.rightSidebar.hasSubject {
		t.Fatal("expected untrusted Quick Help to cache hasSubject")
	}
	revBefore := h.a.rightSidebar.contentRev.Peek()
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) > 0 })
	if len(h.a.outline.symbols) == 0 || h.a.outline.symbols[0].Name == "LSPOnlySymbol" {
		t.Fatalf("expected static fallback outline while untrusted, got %+v", h.a.outline.symbols)
	}
	if len(docA.foldRanges) != 0 || len(docB.docLinks) != 0 {
		t.Fatal("untrusted workspace fetched folding ranges or document links")
	}

	// Grant trust WITHOUT switching tabs.
	h.a.trust()
	if h.a.rightSidebar.contentRev.Peek() <= revBefore {
		t.Fatal("trust grant did not bump Quick Help contentRev")
	}

	// Verify Outline transitions to LSP symbols, Quick Help loads hover doc,
	// and BOTH active (docB) and background (docA) tabs get links & folding ranges.
	h.settle(func() bool {
		h.tt.Frame()
		outlineOK := !h.a.outline.loading && len(h.a.outline.symbols) == 1 && h.a.outline.symbols[0].Name == "LSPOnlySymbol"
		linksOK := len(docB.docLinks) == 1 && len(docA.docLinks) == 1
		foldsOK := len(docA.foldRanges) > 0 && docA.wrappedFold && docA.wrappedLang != nil
		helpOK := h.tt.HasText("Returns the LSP hover doc.")
		return outlineOK && linksOK && foldsOK && helpOK
	})
}

func TestRevocationCleanupAndRetrustReactivation(t *testing.T) {
	root := writeTree(t, map[string]string{
		"go.mod": "module example.com/t\n\ngo 1.22\n",
		"a.go":   foldLSPSource,
		"b.go":   foldLSPSource,
	})
	h := newHarness(t, root)
	h.fc.foldingRanges = func(context.Context, string) ([]lsp.FoldingRange, error) {
		return []lsp.FoldingRange{{StartLine: 7, EndLine: 12, Kind: "region"}}, nil
	}
	h.fc.semanticTypes = []string{"function"}
	h.fc.semanticTokens = func(context.Context, string, int, int) (*lsp.SemanticTokensData, error) {
		return &lsp.SemanticTokensData{}, nil
	}

	docA := h.open("a.go")
	docB := h.open("b.go") // docA is now background, docB is foreground
	h.a.showProblems()
	h.a.trust()

	h.settle(func() bool {
		h.tt.Frame()
		return h.a.problems.started && h.a.problems.starting == 0 &&
			docA.wrappedLang != nil && docB.wrappedLang != nil &&
			len(docA.foldRanges) > 0 && len(docB.foldRanges) > 0
	})

	probRevBefore := h.a.problems.revision.Peek()
	m := h.a.lsp

	// Revoke trust.
	h.a.removeTrust(root)
	h.tt.Frame()

	if m.Current() != nil || h.a.lsp == m || h.a.lsp.Current() != nil || h.a.tsLSP.Current() != nil || h.a.clangLSP.Current() != nil || h.a.cmakeLSP.Current() != nil {
		t.Fatal("revoked workspace retained a running language server")
	}
	if h.a.lspState != langserver.Off || h.a.cfg.IsTrusted(root) || !h.a.trustAsk {
		t.Fatal("revoked workspace retained running status or trust")
	}
	if h.a.problems.started {
		t.Fatal("enforceTrust did not reset a.problems.started")
	}
	if h.a.problems.revision.Peek() <= probRevBefore {
		t.Fatal("enforceTrust did not refresh Problems view")
	}
	if docA.wrappedLang != nil || docA.foldRanges != nil || docA.foldFolder != nil {
		t.Fatal("enforceTrust did not clear folding/wrappedLang on background tab")
	}
	if docB.wrappedLang != nil || docB.foldRanges != nil || docB.foldFolder != nil {
		t.Fatal("enforceTrust did not clear folding/wrappedLang on foreground tab")
	}

	// Re-trust: workspace diagnostics and wrapped semantic/folding layers must reactivate.
	h.a.trust()
	if h.a.lsp == nil || h.a.lsp == m {
		t.Fatal("re-trusting did not create fresh servers")
	}
	h.settle(func() bool {
		h.tt.Frame()
		return h.a.problems.started && h.a.problems.starting == 0 &&
			docA.wrappedLang != nil && docB.wrappedLang != nil &&
			len(docA.foldRanges) > 0 && len(docB.foldRanges) > 0
	})
}

func TestMultiWindowTrustBroadcastSync(t *testing.T) {
	root1 := writeTree(t, map[string]string{"a.go": foldLSPSource})
	root2 := writeTree(t, map[string]string{"b.go": "package b\nfunc g() {}\n"})

	h1 := newHarness(t, root1)
	h2 := newHarness(t, root1)
	h3 := newHarness(t, root2)

	// Share one config pointer and one trustHub across all three windows, as main.go does.
	h2.a.cfg = h1.a.cfg
	h3.a.cfg = h1.a.cfg
	h3.a.cfg.Trust(root2)
	h3.a.trustState.knownTrusted = true

	hub := newTrustHub()
	for _, h := range []*harness{h1, h2, h3} {
		hh := h
		hh.a.trustHub = hub
		hub.register(hh.a, func(fn func()) { hh.a.post.Post(fn) }, func() bool { return true })
	}

	h2.fc.foldingRanges = func(context.Context, string) ([]lsp.FoldingRange, error) {
		return []lsp.FoldingRange{{StartLine: 7, EndLine: 12, Kind: "region"}}, nil
	}

	h1.open("a.go")
	doc2 := h2.open("a.go")
	h3.open("b.go")
	h1.a.requestTrust(nil)
	h2.a.requestTrust(nil)
	h1.tt.Frame()
	h2.tt.Frame()
	h3.tt.Frame()

	if !h2.tt.HasText(h2.a.trustBannerLead()) {
		t.Fatal("sibling window did not show trust banner initially")
	}
	h3GenBefore := h3.a.trustGeneration()

	// Grant trust in window 1: window 2 must dismiss banner and activate LSP + folding ranges.
	h1.a.trust()
	h2.settle(func() bool {
		h2.tt.Frame()
		return !h2.a.trustAsk && !h2.tt.HasText(h2.a.trustBannerLead()) &&
			h2.a.lsp != nil && h2.a.lsp.Current() != nil && len(doc2.foldRanges) > 0
	})
	h3.drain()
	if h3.a.trustGeneration() != h3GenBefore {
		t.Fatal("granting trust for root1 disturbed unrelated already-trusted window on root2")
	}

	// Revoke trust in window 1: window 2 must stop its LSP, clear folding wrappers, and show banner.
	oldLSP2 := h2.a.lsp
	h1.a.removeTrust(root1)
	h2.settle(func() bool {
		h2.tt.Frame()
		return h2.a.trustAsk && h2.tt.HasText(h2.a.trustBannerLead()) &&
			oldLSP2.Current() == nil && doc2.wrappedLang == nil
	})
	h3.drain()
	if !h3.a.workspaceTrusted() || h3.a.trustAsk {
		t.Fatal("revoking trust for root1 disturbed unrelated window on root2")
	}
}

func (h *harness) feedbackText() string {
	var b strings.Builder
	for _, ev := range h.a.feedback.events {
		b.WriteString(ev.msg)
		b.WriteByte('\n')
	}
	return b.String()
}
