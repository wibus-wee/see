package app

import (
	"context"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"
	"see/internal/lsp"
	"see/internal/testutil"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const outlineSource = "package a\n\ntype Server struct {\n\tName string\n}\n\nfunc (s *Server) Start() {}\n\nfunc Helper() {}\n"

func outlineSymbols() []lsp.DocumentSymbol {
	return []lsp.DocumentSymbol{
		{Name: "Server", Detail: "struct{...}", Kind: 23, Position: lsp.Position{Line: 2, Character: 5}, Range: lsp.Range{Start: lsp.Position{Line: 2}, End: lsp.Position{Line: 4, Character: 1}}},
		{Name: "Name", Detail: "string", Kind: 8, Depth: 1, Position: lsp.Position{Line: 3, Character: 1}, Range: lsp.Range{Start: lsp.Position{Line: 3, Character: 1}, End: lsp.Position{Line: 3, Character: 12}}},
		{Name: "(*Server).Start", Detail: "func()", Kind: 6, Position: lsp.Position{Line: 6, Character: 17}, Range: lsp.Range{Start: lsp.Position{Line: 6}, End: lsp.Position{Line: 6, Character: 27}}},
		{Name: "Helper", Detail: "func()", Kind: 12, Position: lsp.Position{Line: 8, Character: 5}, Range: lsp.Range{Start: lsp.Position{Line: 8}, End: lsp.Position{Line: 8, Character: 16}}},
	}
}

func TestOutlineTreeGroupsGoReceiverMethodsByType(t *testing.T) {
	symbols := []lsp.DocumentSymbol{
		{Name: "Server", Kind: 23},
		{Name: "Name", Kind: 8, Depth: 1},
		{Name: "(*Server).Start", Kind: 6},
		{Name: "(Server).Stop", Kind: 6},
		{Name: "Helper", Kind: 12},
		{Name: "(*Box[T]).Get", Kind: 6},
		{Name: "(Box[T]).Put", Kind: 6},
	}
	sourceOrder := buildOutlineTree(symbols, false)
	if got, want := outlineNames(sourceOrder, sourceOrder.roots), []string{"Server", "(*Server).Start", "(Server).Stop", "Helper", "(*Box[T]).Get", "(Box[T]).Put"}; !slices.Equal(got, want) {
		t.Fatalf("default roots = %q, want %q", got, want)
	}
	if sourceOrder.children[sourceOrder.symbolKeys[3]] != nil {
		t.Fatal("free function unexpectedly has children")
	}

	grouped := buildOutlineTree(symbols, true)
	if got, want := outlineNames(grouped, grouped.roots), []string{"Server", "Helper", "Box"}; !slices.Equal(got, want) {
		t.Fatalf("grouped roots = %q, want %q", got, want)
	}
	if got, want := outlineNames(grouped, grouped.children[grouped.symbolKeys[0]]), []string{"Name", "Start", "Stop"}; !slices.Equal(got, want) {
		t.Fatalf("Server children = %q, want %q", got, want)
	}
	box := grouped.roots[2]
	if got, want := outlineNames(grouped, grouped.children[box]), []string{"Get", "Put"}; !slices.Equal(got, want) {
		t.Fatalf("generic receiver children = %q, want %q", got, want)
	}
	sameNameField := buildOutlineTree([]lsp.DocumentSymbol{
		{Name: "Server", Kind: 23},
		{Name: "Container", Kind: 23},
		{Name: "Server", Kind: 8, Depth: 1},
		{Name: "(*Server).Close", Kind: 6},
	}, true)
	if got, want := outlineNames(sameNameField, sameNameField.children[sameNameField.roots[0]]), []string{"Close"}; !slices.Equal(got, want) {
		t.Fatalf("Server children with same-name field = %q, want %q", got, want)
	}
	container := sameNameField.roots[1]
	field := sameNameField.children[container][0]
	if sameNameField.children[field] != nil {
		t.Fatal("receiver method was grouped under a same-name field")
	}
	if grouped.nodes[grouped.roots[1]].name != "Helper" || grouped.children[grouped.roots[1]] != nil {
		t.Fatal("free function did not remain a leaf at the top level")
	}

	filtered := sourceOrder.filtered("name")
	if got, want := outlineNames(filtered, filtered.roots), []string{"Server"}; !slices.Equal(got, want) {
		t.Fatalf("filtered roots = %q, want %q", got, want)
	}
	if got, want := outlineNames(filtered, filtered.children[filtered.roots[0]]), []string{"Name"}; !slices.Equal(got, want) {
		t.Fatalf("filtered children = %q, want %q", got, want)
	}
	if !slices.Contains(filtered.open, filtered.roots[0]) {
		t.Fatal("matching ancestor was not marked open")
	}
}

func outlineNames(tree outlineTree, keys []string) []string {
	names := make([]string, 0, len(keys))
	for _, key := range keys {
		names = append(names, tree.nodes[key].name)
	}
	return names
}

func TestOutlineShowsFollowsAndNavigates(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.go": outlineSource, "notes.txt": "plain"}))
	h.a.cfg.Trust(h.a.root)
	h.fc.documentSymbols = func(context.Context, string) ([]lsp.DocumentSymbol, error) { return outlineSymbols(), nil }
	h.a.lsp = serverOf(h.a.root, h.fc)
	defer h.a.lsp.StopWait(time.Second)
	h.open("a.go")
	st := h.a.activeEditor()
	at := st.Buffer.Offset(editor.Pos{Line: 3, Col: 3})
	st.Select(at, at)
	for _, cmd := range commands() {
		if cmd.name == "Show Outline" {
			cmd.run(h.a)
		}
	}
	h.tt.Frame()
	if h.a.navigator.Get() != navOutline || h.a.sidebarOff.Get() {
		t.Fatal("command did not show the outline")
	}
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == 4 })
	for _, text := range []string{"Outline", "a.go", "Server", "Name", "(*Server).Start", "Helper", "struct{...}", "string", "9"} {
		if !h.tt.HasText(text) {
			t.Fatalf("missing %q in %q", text, h.tt.Texts())
		}
	}
	if got := h.a.currentSymbol(); got != 1 {
		t.Fatalf("cursor in Name field marks %d", got)
	}
	if err := h.tt.Click("Outline options"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if items := drawnMenuItems(h.tt); !slices.Contains(items, "Group by type") {
		t.Fatalf("Outline options menu: %q", items)
	}
	if err := h.tt.Click("Group by type"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if _, ok := h.tt.Find("Start — method, line 7"); !h.a.outline.groupByType || !ok {
		t.Fatalf("grouped Outline: %q", h.tt.Texts())
	}
	if _, ok := h.tt.Find("(*Server).Start — method, line 7"); ok {
		t.Fatalf("grouped method kept its receiver name: %q", h.tt.Texts())
	}
	if _, ok := h.tt.Find("Helper — function, line 9"); !ok {
		t.Fatalf("free function left the top level: %q", h.tt.Texts())
	}
	if err := h.tt.Click("Outline options"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if err := h.tt.Click("Group by type"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if _, ok := h.tt.Find("(*Server).Start — method, line 7"); h.a.outline.groupByType || !ok {
		t.Fatalf("ungrouped Outline: %q", h.tt.Texts())
	}
	if err := h.tt.Click("Server — struct, line 3"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if p := st.CursorPos(); p.Line != 2 || p.Col != 5 {
		t.Fatalf("parent label did not navigate: %+v", p)
	}
	h.a.goBack()
	h.tt.Frame()
	h.tt.Frame()

	server, ok := h.tt.Find("Server — struct, line 3")
	if !ok {
		t.Fatal("missing Server row")
	}
	h.tt.ClickAt(ui.Point{X: server.X - 10, Y: server.Y + server.H/2})
	h.tt.Frame()
	if _, ok := h.tt.Find("Name — field, line 4"); ok || st.CursorPos().Line != 3 {
		t.Fatalf("disclosure click did not only collapse Server: %q %+v", h.tt.Texts(), st.CursorPos())
	}
	server, ok = h.tt.Find("Server — struct, line 3")
	if !ok {
		t.Fatal("missing collapsed Server row")
	}
	h.tt.ClickAt(ui.Point{X: server.X - 10, Y: server.Y + server.H/2})
	h.tt.Frame()
	if _, ok := h.tt.Find("Name — field, line 4"); !ok {
		t.Fatalf("disclosure click did not expand Server: %q", h.tt.Texts())
	}

	if output := os.Getenv("SEE_OUTLINE_SCREENSHOT"); output != "" {
		f, err := os.Create(output)
		if err != nil {
			t.Fatal(err)
		}
		if err = png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.tt.Click("Helper — function, line 9"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if p := st.CursorPos(); p.Line != 8 || p.Col != 5 {
		t.Fatalf("jump: %+v", p)
	}
	if got := h.a.currentSymbol(); got != 3 {
		t.Fatalf("current after jump: %d", got)
	}
	h.a.goBack()
	if p := st.CursorPos(); p.Line != 3 {
		t.Fatalf("history: %+v", p)
	}
	h.tt.Frame()
	server, ok = h.tt.Find("Server — struct, line 3")
	if !ok {
		t.Fatal("missing expanded Server row before filtering")
	}
	h.tt.ClickAt(ui.Point{X: server.X - 10, Y: server.Y + server.H/2})
	h.tt.Frame()
	if _, ok := h.tt.Find("Name — field, line 4"); ok {
		t.Fatal("Server did not collapse before filtering")
	}
	if err := h.tt.Click("Filter Symbols"); err != nil {
		t.Fatal(err)
	}
	h.tt.Type("nam")
	h.tt.Frame()
	if _, ok := h.tt.Find("Server — struct, line 3"); !ok {
		t.Fatalf("filter omitted matching ancestor: %q", h.tt.Texts())
	}
	if _, ok := h.tt.Find("Name — field, line 4"); !ok {
		t.Fatalf("filter omitted matching child: %q", h.tt.Texts())
	}
	if _, ok := h.tt.Find("Helper — function, line 9"); ok {
		t.Fatalf("filter did not retain its ancestor: %q", h.tt.Texts())
	}
	h.a.outline.setQuery("")
	h.tt.Frame()
	if _, ok := h.tt.Find("Name — field, line 4"); ok {
		t.Fatalf("clearing filter expanded the collapsed branch: %q", h.tt.Texts())
	}
	if _, ok := h.tt.Find("Server — struct, line 3"); !ok {
		t.Fatalf("clearing filter did not restore collapsed disclosure: %q", h.tt.Texts())
	}
	h.a.outline.setQuery("zzz")
	h.tt.Frame()
	if !h.tt.HasText("No matching symbols") {
		t.Fatalf("no matches: %q", h.tt.Texts())
	}
	h.a.outline.setQuery("")
	h.open("notes.txt")
	h.tt.Frame()
	if len(h.a.outline.symbols) != 0 || !h.tt.HasText("No language server is configured for this file.") {
		t.Fatalf("plain file: %q", h.tt.Texts())
	}
}

func TestOutlineFilterGroupingExpandsSyntheticReceiver(t *testing.T) {
	const source = "package a\ntype Server struct {\n\tName string\n}\nfunc (g *Ghost) Match() {}\n"
	symbols := []lsp.DocumentSymbol{
		{Name: "Server", Detail: "struct{...}", Kind: 23, Position: lsp.Position{Line: 1, Character: 5}, Range: lsp.Range{Start: lsp.Position{Line: 1}, End: lsp.Position{Line: 3, Character: 1}}},
		{Name: "Name", Detail: "string", Kind: 8, Depth: 1, Position: lsp.Position{Line: 2, Character: 1}, Range: lsp.Range{Start: lsp.Position{Line: 2, Character: 1}, End: lsp.Position{Line: 2, Character: 12}}},
		{Name: "(*Ghost).Match", Detail: "func()", Kind: 6, Position: lsp.Position{Line: 4, Character: 17}, Range: lsp.Range{Start: lsp.Position{Line: 4}, End: lsp.Position{Line: 4, Character: 32}}},
	}
	h := newHarness(t, writeTree(t, map[string]string{"a.go": source}))
	h.a.cfg.Trust(h.a.root)
	h.fc.documentSymbols = func(context.Context, string) ([]lsp.DocumentSymbol, error) { return symbols, nil }
	h.a.lsp = serverOf(h.a.root, h.fc)
	defer h.a.lsp.StopWait(time.Second)
	d := h.open("a.go")
	h.a.navigator.Set(navOutline)
	h.a.sidebarOff.Set(false)
	h.tt.Frame()
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == len(symbols) })
	view := h.a.outline.files[d.path]
	serverKey := buildOutlineTree(symbols, false).symbolKeys[0]
	server, ok := h.tt.Find("Server — struct, line 2")
	if !ok {
		t.Fatal("missing Server row before filtering")
	}
	h.tt.ClickAt(ui.Point{X: server.X - 10, Y: server.Y + server.H/2})
	h.tt.Frame()
	if _, ok := h.tt.Find("Name — field, line 3"); ok || view.expanded.Has(serverKey) {
		t.Fatalf("could not establish collapsed unfiltered Server state: %q", h.tt.Texts())
	}
	if err := h.tt.Click("Filter Symbols"); err != nil {
		t.Fatal(err)
	}
	h.tt.Type("Match")
	h.tt.Frame()
	if _, ok := h.tt.Find("(*Ghost).Match — method, line 5"); !ok {
		t.Fatalf("filter omitted ungrouped match: %q", h.tt.Texts())
	}
	if err := h.tt.Click("Outline options"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if err := h.tt.Click("Group by type"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	receiverKey := "receiver:Ghost"
	if !h.a.outline.groupByType || !view.filteredExpanded.Has(receiverKey) {
		t.Fatalf("grouping did not open the synthetic receiver under the filter: %q", h.tt.Texts())
	}
	if _, ok := h.tt.Find("Match — method, line 5"); !ok {
		t.Fatalf("grouping hid the filtered match: %q", h.tt.Texts())
	}
	h.a.outline.setQuery("")
	h.tt.Frame()
	if view.expanded.Has(serverKey) || view.filteredExpanded.Has(receiverKey) {
		t.Fatalf("clearing the filter did not restore unfiltered disclosure state: %q", h.tt.Texts())
	}
	if _, ok := h.tt.Find("Name — field, line 3"); ok {
		t.Fatalf("clearing the filter expanded the previously collapsed Server: %q", h.tt.Texts())
	}
}

func TestOutlineFilterRestoresScrollAndPerFileDisclosure(t *testing.T) {
	var source strings.Builder
	source.WriteString("package a\n")
	symbols := make([]lsp.DocumentSymbol, 0, 52)
	for i := 0; i < 50; i++ {
		source.WriteString(fmt.Sprintf("func Root%02d() {}\n", i))
		line := i + 1
		symbols = append(symbols, lsp.DocumentSymbol{
			Name: fmt.Sprintf("Root%02d", i), Kind: 12,
			Position: lsp.Position{Line: line, Character: 5},
			Range:    lsp.Range{Start: lsp.Position{Line: line}, End: lsp.Position{Line: line, Character: 16}},
		})
	}
	source.WriteString("type Server struct {\n\tName string\n}\n")
	symbols = append(symbols,
		lsp.DocumentSymbol{
			Name: "Server", Kind: 23, Position: lsp.Position{Line: 51, Character: 5},
			Range: lsp.Range{Start: lsp.Position{Line: 51}, End: lsp.Position{Line: 54}},
		},
		lsp.DocumentSymbol{
			Name: "Name", Kind: 8, Depth: 1, Position: lsp.Position{Line: 52, Character: 1},
			Range: lsp.Range{Start: lsp.Position{Line: 52, Character: 1}, End: lsp.Position{Line: 52, Character: 12}},
		},
	)
	h := newHarness(t, writeTree(t, map[string]string{"a.go": source.String(), "notes.txt": "plain"}))
	h.a.cfg.Trust(h.a.root)
	h.fc.documentSymbols = func(context.Context, string) ([]lsp.DocumentSymbol, error) { return symbols, nil }
	h.a.lsp = serverOf(h.a.root, h.fc)
	defer h.a.lsp.StopWait(time.Second)
	d := h.open("a.go")
	h.a.navigator.Set(navOutline)
	h.a.sidebarOff.Set(false)
	h.tt.Frame()
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == len(symbols) })

	view := h.a.outline.files[d.path]
	serverKey := buildOutlineTree(symbols, false).symbolKeys[50]
	view.tree.ScrollTo(50, style.Center)
	h.tt.Frame()
	server, ok := h.tt.Find("Server — struct, line 52")
	if !ok {
		t.Fatal("missing Server row after scrolling")
	}
	h.tt.ClickAt(ui.Point{X: server.X - 10, Y: server.Y + server.H/2})
	h.tt.Frame()
	if _, ok := h.tt.Find("Name — field, line 53"); ok || view.expanded.Has(serverKey) {
		t.Fatalf("Server disclosure did not collapse: %q", h.tt.Texts())
	}
	before, _ := view.tree.Visible()
	if before == 0 {
		t.Fatal("test did not scroll the unfiltered outline")
	}

	if err := h.tt.Click("Filter Symbols"); err != nil {
		t.Fatal(err)
	}
	h.tt.Type("Name")
	h.tt.Frame()
	if _, ok := h.tt.Find("Server — struct, line 52"); !ok {
		t.Fatalf("filter omitted matching ancestor: %q", h.tt.Texts())
	}
	if _, ok := h.tt.Find("Name — field, line 53"); !ok {
		t.Fatalf("filter did not temporarily reveal its matching path: %q", h.tt.Texts())
	}
	server, ok = h.tt.Find("Server — struct, line 52")
	if !ok {
		t.Fatal("missing Server row in filtered outline")
	}
	h.tt.ClickAt(ui.Point{X: server.X - 10, Y: server.Y + server.H/2})
	h.tt.Frame()
	if _, ok := h.tt.Find("Name — field, line 53"); ok || view.filteredExpanded.Has(serverKey) {
		t.Fatalf("filtered Server disclosure did not collapse: %q", h.tt.Texts())
	}
	h.tt.Frame()
	if _, ok := h.tt.Find("Name — field, line 53"); ok || view.filteredExpanded.Has(serverKey) {
		t.Fatalf("unchanged filter reopened collapsed Server: %q", h.tt.Texts())
	}
	h.a.outline.setQuery("Na")
	h.tt.Frame()
	if _, ok := h.tt.Find("Name — field, line 53"); !ok || !view.filteredExpanded.Has(serverKey) {
		t.Fatalf("query change did not expand matching path: %q", h.tt.Texts())
	}
	server, ok = h.tt.Find("Server — struct, line 52")
	if !ok {
		t.Fatal("missing Server row after filter query change")
	}
	h.tt.ClickAt(ui.Point{X: server.X - 10, Y: server.Y + server.H/2})
	h.tt.Frame()
	if _, ok := h.tt.Find("Name — field, line 53"); ok || view.filteredExpanded.Has(serverKey) {
		t.Fatalf("filtered Server disclosure did not collapse before results change: %q", h.tt.Texts())
	}
	resultVersion := h.a.outline.shown.version
	d.buf.Set(d.buf.Snapshot().String() + "\n")
	h.tt.Frame()
	h.settle(func() bool { return !h.a.outline.loading && h.a.outline.shown.version != resultVersion })
	if _, ok := h.tt.Find("Name — field, line 53"); !ok || !view.filteredExpanded.Has(serverKey) {
		t.Fatalf("results change did not expand matching path: %q", h.tt.Texts())
	}
	st := h.a.activeEditor()
	at := st.Buffer.Offset(editor.Pos{Line: 1, Col: 5})
	st.Select(at, at)
	h.a.outline.setQuery("")
	h.tt.Frame()
	after, _ := view.tree.Visible()
	if _, ok := h.tt.Find("Name — field, line 53"); after != before || view.expanded.Has(serverKey) || ok {
		t.Fatalf("filter clear did not restore state: before row %d, after %d, open %v, rows %q", before, after, view.expanded.Has(serverKey), h.tt.Texts())
	}

	h.open("notes.txt")
	h.tt.Frame()
	h.open("a.go")
	h.tt.Frame()
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == len(symbols) })
	after, _ = view.tree.Visible()
	if _, ok := h.tt.Find("Name — field, line 53"); after != before || view.expanded.Has(serverKey) || ok {
		t.Fatalf("file switch lost outline state: before row %d, after %d, open %v, rows %q", before, after, view.expanded.Has(serverKey), h.tt.Texts())
	}
	current := h.a.currentSymbol()
	if current < 0 {
		t.Fatal("missing current symbol before Git diff round trip")
	}
	h.a.outline.followed = current
	view.tree.Reveal(50, 0, 0)
	h.tt.Frame()
	beforeDiff, _ := view.tree.Visible()
	h.a.showRevision(h.a.focus, d, "")
	if h.a.activePath() != "" {
		t.Fatalf("Git revision tab active path = %q, want empty", h.a.activePath())
	}
	h.tt.Frame()
	h.a.activateIn(h.a.focus, d.path)
	h.tt.Frame()
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == len(symbols) })
	afterDiff, _ := view.tree.Visible()
	if afterDiff != beforeDiff {
		t.Fatalf("Git diff round trip changed outline scroll from row %d to %d", beforeDiff, afterDiff)
	}
}

func TestOutlineRefreshesAfterEditsAndDropsStaleResults(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.go": "package a\nfunc Old() {}\n"}))
	h.a.cfg.Trust(h.a.root)
	entered, release := make(chan struct{}, 1), make(chan struct{})
	var calls atomic.Int32
	h.fc.documentSymbols = func(ctx context.Context, _ string) ([]lsp.DocumentSymbol, error) {
		if calls.Add(1) == 1 {
			entered <- struct{}{}
			<-release
			return []lsp.DocumentSymbol{{Name: "Old", Kind: 12}}, nil
		}
		return []lsp.DocumentSymbol{{Name: "New", Kind: 12, Position: lsp.Position{Line: 1, Character: 5}}}, nil
	}
	h.a.lsp = serverOf(h.a.root, h.fc)
	defer h.a.lsp.StopWait(time.Second)
	d := h.open("a.go")
	h.a.navigator.Set(navOutline)
	h.a.sidebarOff.Set(false)
	h.tt.Frame()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("no symbols request")
	}
	if !h.tt.HasText("Loading symbols…") {
		t.Fatalf("loading state: %q", h.tt.Texts())
	}
	d.buf.Set("package a\nfunc New() {}\n")
	h.tt.Frame()
	close(release)
	h.settle(func() bool { return !h.a.outline.loading })
	if len(h.a.outline.symbols) != 1 || h.a.outline.symbols[0].Name != "New" || h.tt.HasText("Old") {
		t.Fatalf("stale outline: %+v %q", h.a.outline.symbols, h.tt.Texts())
	}
}

func TestOutlineStaticRefreshIsAsync(t *testing.T) {
	// Verify standalone refreshOutline with nil wsCtx does not panic and does
	// not populate static symbols synchronously on the calling UI thread.
	buf := editor.NewBuffer("package a\nfunc Standalone() {}\n")
	d := &doc{path: "/standalone/a.go", buf: buf}
	a := &App{
		docs: map[string]*doc{d.path: d},
		focus: &group{
			active: d.path,
			eds:    map[string]*editor.State{d.path: {Buffer: buf}},
		},
		post: newPoster(nil),
	}
	a.refreshOutline()
	if !a.outline.loading {
		t.Fatal("expected static refreshOutline to schedule asynchronous loading")
	}
	if len(a.outline.symbols) != 0 {
		t.Fatalf("expected no synchronous static symbols during refreshOutline, got %+v", a.outline.symbols)
	}
	if a.outline.cancel != nil {
		a.outline.cancel()
	}

	// Verify in the full app harness that the triggering frame schedules async
	// static extraction without populating symbols synchronously or starting LSP.
	h := newHarness(t, writeTree(t, map[string]string{"a.go": "package a\nfunc First() {}\n"}))
	if h.a.workspaceTrusted() {
		t.Fatal("expected harness workspace to start untrusted")
	}
	h.open("a.go")
	h.a.navigator.Set(navOutline)
	h.a.sidebarOff.Set(false)
	h.tt.Frame()
	if !h.a.outline.loading || len(h.a.outline.symbols) != 0 {
		t.Fatalf("expected triggering frame to schedule async static outline without synchronous symbols, loading=%v syms=%+v", h.a.outline.loading, h.a.outline.symbols)
	}
	if h.a.lsp.Current() != nil {
		t.Fatal("LSP started in untrusted workspace")
	}
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == 1 })
	if len(h.a.outline.symbols) != 1 || h.a.outline.symbols[0].Name != "First" || h.a.outline.enc != "utf-8" || h.a.outline.err != nil {
		t.Fatalf("unexpected async static outline result: syms=%+v enc=%q err=%v", h.a.outline.symbols, h.a.outline.enc, h.a.outline.err)
	}
}

func TestOutlineStaticRefreshDebouncesAndDropsStaleEdits(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.go": "package a\nfunc Initial() {}\n"}))
	if h.a.workspaceTrusted() {
		t.Fatal("expected harness workspace to start untrusted")
	}
	clock := testutil.NewFakeClock(time.Time{})
	h.a.outline.afterFunc = func(d time.Duration, fn func()) stoppableTimer {
		return clock.AfterFunc(d, fn)
	}
	d := h.open("a.go")
	h.a.navigator.Set(navOutline)
	h.a.sidebarOff.Set(false)
	h.tt.Frame()
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) == 1 })
	if h.a.outline.symbols[0].Name != "Initial" {
		t.Fatalf("initial static outline = %+v, want Initial", h.a.outline.symbols)
	}

	// Edit 1: should debounce and keep previous symbols intact without flickering.
	d.buf.Set("package a\nfunc StaleOne() {}\n")
	h.tt.Frame()
	if !h.a.outline.loading {
		t.Fatal("expected loading state during debounced static edit")
	}
	if len(h.a.outline.symbols) != 1 || h.a.outline.symbols[0].Name != "Initial" || h.a.outline.shown.doc != d {
		t.Fatalf("expected existing symbols to stay intact while debouncing, syms=%+v shown=%+v", h.a.outline.symbols, h.a.outline.shown)
	}

	// Well before outlineDebounce (350ms), Edit 1 must not have committed yet.
	clock.Advance(outlineDebounce - time.Millisecond)
	h.drain()
	h.tt.Frame()
	if !h.a.outline.loading || len(h.a.outline.symbols) != 1 || h.a.outline.symbols[0].Name != "Initial" {
		t.Fatalf("debounced static refresh committed too early: loading=%v syms=%+v", h.a.outline.loading, h.a.outline.symbols)
	}

	// Consecutive edits cancel pending refreshes and only the final edit commits.
	d.buf.Set("package a\nfunc StaleTwo() {}\n")
	h.tt.Frame()
	d.buf.Set("package a\nfunc FinalSymbol() {}\n")
	h.tt.Frame()
	if got := clock.Pending(); got != 1 {
		t.Fatalf("pending debounce timers = %d, want 1", got)
	}
	if len(h.a.outline.symbols) != 1 || h.a.outline.symbols[0].Name != "Initial" {
		t.Fatalf("expected previous symbols to remain intact until final debounce settles, syms=%+v", h.a.outline.symbols)
	}

	clock.Advance(outlineDebounce)
	h.settle(func() bool { return !h.a.outline.loading && h.a.outline.shown.version == d.buf.Version() })
	if len(h.a.outline.symbols) != 1 || h.a.outline.symbols[0].Name != "FinalSymbol" || h.a.outline.enc != "utf-8" || h.a.outline.err != nil {
		t.Fatalf("unexpected final debounced static outline: syms=%+v enc=%q err=%v", h.a.outline.symbols, h.a.outline.enc, h.a.outline.err)
	}
	if h.a.lsp.Current() != nil {
		t.Fatal("LSP started in untrusted workspace during static outline debounce")
	}
}

func makeLargeOutlineSource(ext string, lines int) string {
	var b strings.Builder
	b.Grow(lines * 36)
	switch ext {
	case ".go":
		b.WriteString("package bench\n\n")
		for i := 0; i < lines-2; i++ {
			if i%20 == 0 {
				fmt.Fprintf(&b, "func Fn%05d(x int) int { return x + %d }\n", i, i)
			} else {
				fmt.Fprintf(&b, "// comment line %05d\n", i)
			}
		}
	case ".ts":
		for i := 0; i < lines; i++ {
			if i%20 == 0 {
				fmt.Fprintf(&b, "export function fn%05d(x: number): number { return x + %d; }\n", i, i)
			} else {
				fmt.Fprintf(&b, "const v%05d = %d;\n", i, i)
			}
		}
	}
	return b.String()
}

func BenchmarkRefreshOutlineStaticLargeFiles(b *testing.B) {
	cases := []struct {
		name  string
		file  string
		ext   string
		lines int
	}{
		{name: "Go_5000", file: "/bench/large.go", ext: ".go", lines: 5000},
		{name: "Go_20000", file: "/bench/large.go", ext: ".go", lines: 20000},
		{name: "TS_5000", file: "/bench/large.ts", ext: ".ts", lines: 5000},
		{name: "TS_20000", file: "/bench/large.ts", ext: ".ts", lines: 20000},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			src := makeLargeOutlineSource(tc.ext, tc.lines)
			buf := editor.NewBuffer(src)
			st := &editor.State{Buffer: buf}
			d := &doc{path: tc.file, buf: buf}
			g := &group{
				active: tc.file,
				eds:    map[string]*editor.State{tc.file: st},
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			a := &App{
				wsCtx: ctx,
				docs:  map[string]*doc{tc.file: d},
				focus: g,
				post:  newPoster(nil),
			}
			a.outline.shown = outlineKey{
				path:     tc.file,
				doc:      d,
				buf:      buf,
				editable: true,
				static:   true,
			}
			b.Cleanup(func() {
				if a.outline.cancel != nil {
					a.outline.cancel()
				}
			})

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				if i%2 == 0 {
					buf.Edit(editor.Edit{Start: 0, End: 0, Text: " "})
				} else {
					buf.Edit(editor.Edit{Start: 0, End: 1, Text: ""})
				}
				b.StartTimer()
				a.refreshOutline()
			}
		})
	}
}

func TestOutlineRendersSymbolsOnGitDiffTab(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.go": outlineSource}))
	diffKey := diffTabPrefix + "outline"
	h.a.focus.diffs = map[string]*gitDiffTab{
		diffKey: {
			root:  h.a.root,
			name:  "a.go",
			state: &editor.DiffState{Old: editor.NewBuffer("package a\n"), New: editor.NewBuffer(outlineSource)},
		},
	}
	h.a.focus.addTab(diffKey, 0)
	h.a.activateIn(h.a.focus, diffKey)
	if got := h.a.activePath(); got != "" {
		t.Fatalf("activePath() on diff tab = %q, want empty", got)
	}

	h.a.navigator.Set(navOutline)
	h.a.sidebarOff.Set(false)
	h.tt.Frame()
	h.settle(func() bool { return !h.a.outline.loading && len(h.a.outline.symbols) > 0 })
	h.tt.Frame()

	wantPath := filepath.Join(h.a.root, "a.go")
	model := h.a.prepareOutlineResults()
	if model.path != wantPath {
		t.Fatalf("prepareOutlineResults path = %q, want %q", model.path, wantPath)
	}
	if model.view == nil {
		t.Fatal("prepareOutlineResults returned nil view on Git Diff tab")
	}
	if len(model.display.roots) == 0 {
		t.Fatal("prepareOutlineResults returned empty symbol tree on Git Diff tab")
	}
	for _, want := range []string{"Server", "Helper"} {
		if !h.tt.HasText(want) {
			t.Fatalf("Outline did not render %q on Git Diff tab; texts=%q", want, h.tt.Texts())
		}
	}
}
