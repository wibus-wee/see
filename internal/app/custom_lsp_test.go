package app

import (
	"context"
	"path/filepath"
	"testing"

	"see/internal/config"
	"see/internal/langserver"
	"see/internal/lsp"
)

// aConfiguredWorkspace returns a harness whose config names one language
// server for ".rs" files. Its command is a helper that never starts a
// real server, so the test exercises See's wiring only.
func aConfiguredWorkspace(t *testing.T, root string) *harness {
	t.Helper()
	h := newHarness(t, "")
	h.a.cfg.LSP = []config.LSPConfig{{
		Name:       "custom-lsp",
		Extensions: []string{".rs"},
		Languages:  []string{"rust"},
		Command:    []string{"see-test-lsp", "serve"},
	}}
	h.a.openWorkspace(root)
	h.settle(func() bool { d := h.a.dirs[h.a.root]; return d != nil && d.loaded })
	return h
}

func TestServerForResolvesConfiguredServer(t *testing.T) {
	root := writeTree(t, map[string]string{"main.rs": "fn main() {}\n", "a.go": "package a\n"})
	h := aConfiguredWorkspace(t, root)
	m := h.a.serverFor(filepath.Join(root, "main.rs"))
	if m == nil {
		t.Fatal("no server for a configured extension")
	}
	if m == h.a.lsp || m == h.a.clangLSP || m == h.a.tsLSP || m == h.a.cmakeLSP {
		t.Fatal("a built-in server claimed a configured extension")
	}
	// A file a built-in server covers stays with it.
	if got := h.a.serverFor(filepath.Join(root, "a.go")); got != h.a.lsp {
		t.Fatalf("a.go resolved to %p, want gopls", got)
	}
}

func TestUntrustedWorkspaceDoesNotStartConfiguredServer(t *testing.T) {
	root := writeTree(t, map[string]string{"main.rs": "fn main() {}\n"})
	h := aConfiguredWorkspace(t, root)
	m := h.a.serverFor(filepath.Join(root, "main.rs"))
	if m == nil {
		t.Fatal("no server for a configured extension")
	}
	h.open("main.rs")
	h.settle(func() bool { return h.a.trustAsk })
	if state, _ := m.Status(); state != langserver.Off {
		t.Fatalf("server ran in an untrusted workspace: %v", state)
	}
	if h.a.lsp.Current() != nil {
		t.Fatal("built-in server started")
	}
	// Swap in a client-less starter before trusting, so the server the
	// document opens is a fake rather than a process See cannot run.
	m.Stop()
	h.a.customLSPs[h.a.customIndex(m)] = langserver.New(langserver.Options{
		Name: "custom-lsp", Root: root,
		Start: func(ctx context.Context, _ string, _ []lsp.WorkspaceFolder, _ func(error)) (langserver.Client, error) {
			return h.fc, nil
		},
	})
	m = h.a.serverFor(filepath.Join(root, "main.rs"))
	h.a.trust()
	h.settle(func() bool { return m.Current() != nil })
	if state, _ := m.Status(); state != langserver.Ready {
		t.Fatalf("server never became ready: %v", state)
	}
}

func TestConfiguredServerThatFailsToStartReportsFailed(t *testing.T) {
	root := writeTree(t, map[string]string{"main.rs": "fn main() {}\n"})
	h := newHarness(t, "")
	h.a.cfg.LSP = []config.LSPConfig{{
		Name:       "custom-lsp",
		Extensions: []string{".rs"},
		Command:    []string{"see-test-lsp"},
	}}
	h.a.openWorkspace(root)
	h.settle(func() bool { d := h.a.dirs[h.a.root]; return d != nil && d.loaded })
	m := h.a.serverFor(filepath.Join(root, "main.rs"))
	if m == nil {
		t.Fatal("no server for a configured extension")
	}
	h.a.cfg.Trust(root)
	// Replace its starter with one that fails, as a missing binary would.
	m.Stop()
	h.a.customLSPs[h.a.customIndex(m)] = langserver.New(langserver.Options{
		Name: "custom-lsp", Root: root,
		Start: func(ctx context.Context, _ string, _ []lsp.WorkspaceFolder, _ func(error)) (langserver.Client, error) {
			return nil, errNoServer
		},
	})
	m = h.a.serverFor(filepath.Join(root, "main.rs"))
	h.open("main.rs")
	h.settle(func() bool {
		s, _ := m.Status()
		return s == langserver.Failed
	})
	// The toolbar surfaces the failure under the server's name.
	if a := h.a; a.customServerFor(a.activePath()) != m {
		t.Fatal("active file did not resolve to the failed server")
	}
}

var errNoServer = errorString("custom-lsp is not installed")

type errorString string

func (e errorString) Error() string { return string(e) }

func TestSwiftServerRouting(t *testing.T) {
	root := writeTree(t, map[string]string{"Package.swift": ""})
	h := newHarness(t, "")
	h.a.openWorkspace(root)
	if m := h.a.serverFor("Package.swift"); m == nil || m != h.a.swiftLSP {
		t.Fatal("Package.swift did not resolve to SourceKit-LSP")
	}
	h.a.cfg.LSP = []config.LSPConfig{{Name: "custom-swift", Extensions: []string{".swift"}, Languages: []string{"swift"}, Command: []string{"custom-swift"}}}
	h.a.openWorkspace(root)
	if m := h.a.serverFor("Package.swift"); m == nil || m == h.a.swiftLSP || m != h.a.customServerFor("Package.swift") {
		t.Fatal("configured Swift server did not take precedence")
	}
}

type symbolQueryClient struct {
	*fakeClient
	queried chan string
}

func (c *symbolQueryClient) WorkspaceSymbols(_ context.Context, query string) ([]lsp.WorkspaceSymbol, error) {
	c.queried <- query
	return nil, nil
}

func TestWorkspaceSymbolsQueryActiveCustomServerWithoutStartingSwift(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"readme.txt": ""}))
	h.a.cfg.Trust(h.a.root)
	h.a.lsp, h.a.clangLSP, h.a.cmakeLSP, h.a.tsLSP = nil, nil, nil, nil
	client := &symbolQueryClient{h.fc, make(chan string, 1)}
	m := langserver.New(langserver.Options{Root: h.a.root, Start: func(context.Context, string, []lsp.WorkspaceFolder, func(error)) (langserver.Client, error) {
		return client, nil
	}})
	h.a.customLSPs = map[int]*langserver.Server{0: m}
	if _, err := m.Get(h.a.wsCtx); err != nil {
		t.Fatal(err)
	}
	h.a.quick.open.Set(true)
	h.a.quick.query = "#needle"
	h.a.rankQuick()
	h.settle(func() bool { return !h.a.quick.symbolLoading })
	select {
	case q := <-client.queried:
		if q != "needle" {
			t.Fatal(q)
		}
	default:
		t.Fatal("active configured server not queried")
	}
	if state, _ := h.a.swiftLSP.Status(); state != langserver.Off {
		t.Fatalf("symbol lookup started Swift: %v", state)
	}
}
