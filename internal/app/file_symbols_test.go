package app

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"see/internal/largedoc"
	"see/internal/lsp"
	"see/internal/workspace"
)

func TestQuickFileSymbolStatesAndCache(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "symbols", true: "error"}[fail], func(t *testing.T) {
			h := newHarness(t, writeTree(t, map[string]string{"pkg/util.go": "package pkg\nfunc Help() {}\n"}))
			var calls atomic.Int32
			client := &fileSymbolClient{fakeClient: h.fc, symbols: func(context.Context, string) ([]lsp.DocumentSymbol, error) {
				calls.Add(1)
				if fail {
					return nil, errors.New("symbol request failed")
				}
				return []lsp.DocumentSymbol{{Name: "Help", Position: lsp.Position{Line: 1}}}, nil
			}}
			h.a.lsp = serverOf(h.a.root, client)
			defer h.a.lsp.StopWait(time.Second)
			h.a.openQuickPanel("util@")
			h.settle(func() bool { return h.a.quick.files != nil })
			path := filepath.Join(h.a.root, "pkg/util.go")
			if calls.Load() != 0 || h.a.docs[path] != nil {
				t.Fatal("untrusted query loaded a document")
			}
			h.a.cfg.Trust(h.a.root)
			h.a.openQuickPanel("util@")
			h.tt.Frame()
			h.settle(func() bool { d := h.a.docs[path]; return d != nil && !d.loading })
			h.settle(func() bool { return h.a.quick.fileLoaded || h.a.quick.symbolErr != nil })
			if fail {
				if !h.tt.HasText("symbol request failed") {
					t.Fatal("missing error state")
				}
				return
			}
			if len(h.a.quick.symbols) != 1 {
				t.Fatal("empty symbol query did not list symbols")
			}
			for _, query := range []string{"util@heL", "util@missing", "util@"} {
				h.a.quick.input.Set(query)
				h.tt.Frame()
				if !h.a.quick.fileLoaded || calls.Load() != 1 {
					t.Fatal("symbol query refetched cached symbols")
				}
				if query == "util@missing" && (len(h.a.quick.results) != 0 || !h.tt.HasText("No Matches")) {
					t.Fatal("missing empty state")
				}
			}
			h.a.openQuickPanel("absent@Help")
			h.tt.Frame()
			if len(h.a.quick.results) != 0 || h.a.quick.filePath != "" || !h.tt.HasText("No Matches") {
				t.Fatal("missing no-file state")
			}
		})
	}
}

type fileSymbolClient struct {
	*fakeClient
	symbols func(context.Context, string) ([]lsp.DocumentSymbol, error)
}

func (f *fileSymbolClient) DocumentSymbols(ctx context.Context, uri string) ([]lsp.DocumentSymbol, error) {
	return f.symbols(ctx, uri)
}

func TestFileSymbolsFilterAndNavigate(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.go": "package a\n// 中🎉 target\nfunc First() {}\nfunc Second() {}\n"}))
	h.a.cfg.Trust(h.a.root)
	client := &fileSymbolClient{fakeClient: h.fc, symbols: func(context.Context, string) ([]lsp.DocumentSymbol, error) {
		return []lsp.DocumentSymbol{{Name: "First", Position: lsp.Position{Line: 1, Character: 6}}, {Name: "Second", Position: lsp.Position{Line: 3, Character: 5}}}, nil
	}}
	h.a.lsp = serverOf(h.a.root, client)
	defer h.a.lsp.StopWait(time.Second)
	h.open("a.go")
	st := h.a.activeEditor()
	st.Select(3, 3)
	h.tt.Frame()
	h.tt.Key(ui.Alt|ui.Cmd, ui.KeyO)
	h.settle(func() bool { return h.a.quick.fileLoaded })
	if len(h.a.quick.symbols) != 2 || !h.tt.HasText("First") || !h.tt.HasText("Second") {
		t.Fatalf("missing symbols: %v", h.tt.Texts())
	}
	h.tt.Type("fIR")
	h.tt.Frame()
	if len(h.a.quick.symbols) != 1 || h.a.quick.symbols[0].name != "First" {
		t.Fatal("file symbols were not filtered")
	}
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if h.a.quick.open.Peek() || st.CursorPos().Line != 1 || st.CursorPos().Col != 10 {
		t.Fatalf("UTF-16 jump: %+v", st.CursorPos())
	}
	h.a.goBack()
	if st.Cursor() != 3 {
		t.Fatalf("history: %d", st.Cursor())
	}
	h.a.openQuickPanel("@missing")
	h.tt.Frame()
	h.settle(func() bool { return h.a.quick.fileLoaded })
	if len(h.a.quick.results) != 0 || !h.tt.HasText("No Matches") {
		t.Fatalf("empty results: %v", h.tt.Texts())
	}
}

func TestFileSymbolsRejectStaleBufferResults(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.go": "package a\nfunc Old() {}\n"}))
	h.a.cfg.Trust(h.a.root)
	entered, release := make(chan context.Context, 1), make(chan struct{})
	var calls atomic.Int32
	client := &fileSymbolClient{fakeClient: h.fc, symbols: func(ctx context.Context, _ string) ([]lsp.DocumentSymbol, error) {
		if calls.Add(1) == 1 {
			entered <- ctx
			<-release
			return []lsp.DocumentSymbol{{Name: "Old"}}, nil
		}
		return []lsp.DocumentSymbol{{Name: "New", Position: lsp.Position{Line: 1, Character: 5}}}, nil
	}}
	h.a.lsp = serverOf(h.a.root, client)
	defer h.a.lsp.StopWait(time.Second)
	d := h.open("a.go")
	h.a.openQuickPanel("@")
	h.tt.Frame()
	var firstContext context.Context
	select {
	case firstContext = <-entered:
	case <-time.After(time.Second):
		t.Fatal("no symbols request")
	}
	d.buf.Set("package a\nfunc New() {}\n")
	close(release)
	// The request cancels its context after posting its completion. Avoid a
	// frame here: ranking the edited buffer would cancel that context early.
	select {
	case <-firstContext.Done():
	case <-time.After(time.Second):
		t.Fatal("stale request did not post completion")
	}
	for len(h.q) > 0 {
		(<-h.q)()
	}
	if h.a.quick.fileLoaded || len(h.a.quick.symbols) != 0 {
		t.Fatal("stale request populated the edited file's symbols")
	}
	h.tt.Frame()
	h.settle(func() bool { return h.a.quick.fileLoaded })
	if len(h.a.quick.symbols) != 1 || h.a.quick.symbols[0].name != "New" {
		t.Fatalf("stale results replaced symbols: %+v", h.a.quick.symbols)
	}
	h.a.openQuickPanel("@")
	h.a.focus.active = ""
	h.tt.Frame()
	if len(h.a.quick.results) != 0 || !h.tt.HasText("Open a text file to search its symbols.") {
		t.Fatal("missing no-editor state")
	}
}

func TestQuickFileSymbolReleasesUntabbedDocsOnSwitchAndClose(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"open.go":   "package p\nfunc OpenFn() {}\n",
		"first.go":  "package p\nfunc FirstFn() {}\n",
		"second.go": "package p\nfunc SecondFn() {}\n",
	}))
	h.a.cfg.Trust(h.a.root)
	h.open("open.go")
	openPath := filepath.Join(h.a.root, "open.go")
	firstPath := filepath.Join(h.a.root, "first.go")
	secondPath := filepath.Join(h.a.root, "second.go")

	h.a.openQuickPanel("first@")
	h.settle(func() bool { return h.a.quick.files != nil })
	h.tt.Frame()
	h.settle(func() bool { d := h.a.docs[firstPath]; return d != nil && !d.loading })
	if h.a.docs[firstPath] == nil || h.a.docs[openPath] == nil {
		t.Fatalf("expected first.go and open.go in docs, got first=%v open=%v", h.a.docs[firstPath] != nil, h.a.docs[openPath] != nil)
	}

	h.a.quick.input.Set("second@")
	h.tt.Frame()
	h.settle(func() bool { d := h.a.docs[secondPath]; return d != nil && !d.loading })
	if h.a.docs[firstPath] != nil {
		t.Fatal("switching targetPath leaked first.go in a.docs")
	}
	if h.a.docs[secondPath] == nil {
		t.Fatal("expected second.go in a.docs")
	}

	// Targeting an already-tabbed file releases previous untabbed doc and keeps tabbed doc.
	h.a.quick.input.Set("open@")
	h.tt.Frame()
	if h.a.docs[secondPath] != nil {
		t.Fatal("switching to tabbed target leaked second.go in a.docs")
	}
	if h.a.docs[openPath] == nil {
		t.Fatal("tabbed open.go was unexpectedly released")
	}

	// Leaving targeted mode releases untabbed doc.
	h.a.quick.input.Set("first@")
	h.tt.Frame()
	h.settle(func() bool { d := h.a.docs[firstPath]; return d != nil && !d.loading })
	h.a.quick.input.Set("first")
	h.tt.Frame()
	if h.a.docs[firstPath] != nil {
		t.Fatal("leaving targeted mode leaked first.go in a.docs")
	}

	// Closing Quick Open via Escape releases untabbed doc and preserves tabbed doc.
	h.a.quick.input.Set("second@")
	h.tt.Frame()
	h.settle(func() bool { d := h.a.docs[secondPath]; return d != nil && !d.loading })
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.quick.open.Peek() {
		t.Fatal("Escape did not close Quick Open")
	}
	if h.a.docs[secondPath] != nil {
		t.Fatal("closing Quick Open leaked second.go in a.docs")
	}
	if h.a.docs[openPath] == nil {
		t.Fatal("closing Quick Open released tabbed open.go")
	}
	if len(h.a.docs) != 1 {
		t.Fatalf("expected only tabbed open.go in a.docs, got %d entries", len(h.a.docs))
	}
}

func TestQuickFileSymbolLargeDocClearsLoadingAndClosesHandle(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"big.go": "package big\nfunc Large() {}\n",
	}))
	h.a.cfg.Trust(h.a.root)
	bigPath := filepath.Join(h.a.root, "big.go")

	h.a.openQuickPanel("big@")
	h.settle(func() bool { return h.a.quick.files != nil })
	h.tt.Frame()
	h.settle(func() bool { d := h.a.docs[bigPath]; return d != nil && !d.loading })

	// Simulate an in-flight large-doc load for the targeted Quick Open query.
	d := h.a.docs[bigPath]
	d.buf = nil
	d.loading = true
	h.a.quick.fileLoaded = false
	h.a.quick.fileSymbols = nil
	h.a.quick.ranked = "\x00"
	h.a.rankQuick()
	if !h.a.quick.symbolLoading || !h.a.quick.targetLoading {
		t.Fatalf("expected Quick Open loading state while doc loads, symbolLoading=%v targetLoading=%v", h.a.quick.symbolLoading, h.a.quick.targetLoading)
	}

	ld, err := largedoc.Open(bigPath, largedoc.Options{SmallLimit: 1, ReadOnly: true})
	if err != nil {
		t.Fatalf("largedoc.Open: %v", err)
	}
	h.a.applyLargeDocLoaded(d, ld, ld.Spec().Charset, workspace.File{Size: ld.LogicalBytes()})
	h.tt.Frame()
	if h.a.quick.symbolLoading {
		t.Fatal("Quick Open remained in loading state after applyLargeDocLoaded without another keystroke")
	}
	if d.largeDoc != ld {
		t.Fatal("expected largeDoc to be attached before Quick Open closes")
	}

	h.a.closeQuickOpen()
	h.tt.Frame()
	if h.a.docs[bigPath] != nil {
		t.Fatal("closing Quick Open leaked large doc in a.docs")
	}
	if d.largeDoc != nil {
		t.Fatal("closing Quick Open did not close largedoc.Document handle")
	}
}
