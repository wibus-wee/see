package app

import (
	"context"
	"fmt"
	"image/png"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"
	"see/internal/lsp"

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
	client := &fileSymbolClient{fakeClient: h.fc, symbols: func(context.Context, string) ([]lsp.DocumentSymbol, error) { return outlineSymbols(), nil }}
	h.a.lsp = serverOf(h.a.root, client)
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
	client := &fileSymbolClient{fakeClient: h.fc, symbols: func(context.Context, string) ([]lsp.DocumentSymbol, error) { return symbols, nil }}
	h.a.lsp = serverOf(h.a.root, client)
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
	client := &fileSymbolClient{fakeClient: h.fc, symbols: func(context.Context, string) ([]lsp.DocumentSymbol, error) { return symbols, nil }}
	h.a.lsp = serverOf(h.a.root, client)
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
	client := &fileSymbolClient{fakeClient: h.fc, symbols: func(ctx context.Context, _ string) ([]lsp.DocumentSymbol, error) {
		if calls.Add(1) == 1 {
			entered <- struct{}{}
			<-release
			return []lsp.DocumentSymbol{{Name: "Old", Kind: 12}}, nil
		}
		return []lsp.DocumentSymbol{{Name: "New", Kind: 12, Position: lsp.Position{Line: 1, Character: 5}}}, nil
	}}
	h.a.lsp = serverOf(h.a.root, client)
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
