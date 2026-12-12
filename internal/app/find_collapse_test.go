package app

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"see/internal/search"
	"see/locales"
)

func findResultRows(a *App) int {
	rows := len(a.find.results)
	for _, file := range a.find.results {
		if a.find.expanded.Has(findKey{path: file.Path, match: -1}) {
			rows += len(file.Matches)
		}
	}
	return rows
}

func findCollapseHarness(t *testing.T) *harness {
	t.Helper()
	root := writeTree(t, map[string]string{
		"docs/a.txt": "seed a\n",
		"docs/b.txt": "seed b\n",
	})
	h := newHarness(t, root)
	for _, rel := range []string{"docs/a.txt", "docs/b.txt"} {
		path := filepath.Join(root, filepath.FromSlash(rel))
		h.a.find.results = append(h.a.find.results, search.File{Path: path, Matches: []search.Match{{
			Line: 0, Col: 0, End: 4, Preview: "seed", PreStart: 0, PreEnd: 4,
		}}})
		h.a.find.expanded.Add(findKey{path: path, match: -1})
	}
	h.a.find.stats = search.Stats{Files: 2, Matches: 2}
	h.a.find.ran = search.Options{Query: "seed"}
	h.a.sidebarOff.Set(false)
	h.a.navigator.Set(navFind)
	h.tt.Frame()
	return h
}

func findFileRow(t *testing.T, h *harness, name string) ui.AccessInfo {
	t.Helper()
	for _, info := range h.tt.AccessAll() {
		if info.Role == ui.RoleTreeItem && info.Expandable && len(info.Name) >= len(name) && info.Name[:len(name)] == name {
			return info
		}
	}
	t.Fatalf("no file row %q in %v", name, h.tt.AccessAll())
	return ui.AccessInfo{}
}

func clickFindFileRow(t *testing.T, h *harness, name string) {
	t.Helper()
	row := findFileRow(t, h, name)
	h.tt.ClickAt(ui.Point{X: row.Bounds.X + 60, Y: row.Bounds.Y + row.Bounds.H/2})
	h.tt.Frame()
}

func TestFindNavigatorResultRowHeight(t *testing.T) {
	h := findCollapseHarness(t)
	for _, replace := range []bool{false, true} {
		h.a.find.showReplace = replace
		h.a.find.replace.Set(replace)
		h.tt.Frame()
		assertWorkspaceTreeRowHeights(t, h, locales.MsgFindResults(), 4)
	}
}

func assertWorkspaceTreeRowHeights(t *testing.T, h *harness, label string, wantCount int) {
	t.Helper()
	wantHeight := float32(h.a.cfg.SidebarMetrics(h.a.cfg.SidebarPreset()).RowHeight)
	tree, ok := h.tt.AccessByRole(ui.RoleTree, label)
	if !ok {
		t.Fatalf("missing %q tree", label)
	}
	count := 0
	for _, row := range h.tt.AccessAll() {
		b := row.Bounds
		if row.Role != ui.RoleTreeItem || b.X < tree.Bounds.X || b.X >= tree.Bounds.X+tree.Bounds.W ||
			b.Y < tree.Bounds.Y || b.Y >= tree.Bounds.Y+tree.Bounds.H {
			continue
		}
		count++
		if math.Abs(float64(b.H-wantHeight)) > 0.01 {
			t.Errorf("row %q height = %g, want %g", row.Name, row.Bounds.H, wantHeight)
		}
	}
	if count != wantCount {
		t.Fatalf("rendered %d tree rows, want %d", count, wantCount)
	}
}

func TestFindNavigatorFileRowClickFoldsAndExpands(t *testing.T) {
	h := findCollapseHarness(t)
	aPath := filepath.Join(h.a.root, "docs", "a.txt")
	aKey := findKey{path: aPath, match: -1}
	before := findResultRows(h.a)
	if before != 4 || !h.a.find.expanded.Has(aKey) {
		t.Fatalf("initial rows=%d open=%v", before, h.a.find.expanded.Has(aKey))
	}

	clickFindFileRow(t, h, "a.txt")
	if got := findResultRows(h.a); got != 3 {
		t.Fatalf("clicking the file row did not fold it: rows=%d", got)
	}
	if h.a.find.expanded.Has(aKey) {
		t.Fatal("the file stayed open after its row was clicked")
	}

	h.tt.Advance(time.Second)
	clickFindFileRow(t, h, "a.txt")
	if got := findResultRows(h.a); got != before {
		t.Fatalf("clicking the file row again did not expand it: rows=%d", got)
	}
	if !h.a.find.expanded.Has(aKey) {
		t.Fatal("the file did not reopen after its row was clicked")
	}
}

func TestFindNavigatorEnterTogglesAFileRow(t *testing.T) {
	h := findCollapseHarness(t)
	aPath := filepath.Join(h.a.root, "docs", "a.txt")
	aKey := findKey{path: aPath, match: -1}

	clickFindFileRow(t, h, "a.txt")
	if h.a.find.expanded.Has(aKey) {
		t.Fatal("setup click did not fold the file")
	}
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if got := findResultRows(h.a); got != 4 {
		t.Fatalf("Enter did not expand the chosen file row: rows=%d", got)
	}
	if !h.a.find.expanded.Has(aKey) {
		t.Fatal("the file stayed closed after Enter")
	}

	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if got := findResultRows(h.a); got != 3 {
		t.Fatalf("Enter did not fold the chosen file row again: rows=%d", got)
	}
	if h.a.find.expanded.Has(aKey) {
		t.Fatal("the file stayed open after Enter")
	}
}

func TestFindNavigatorCollapsesAndExpandsAllFiles(t *testing.T) {
	h := findCollapseHarness(t)
	collapseLabel := locales.Catalog.Format(i18n.Locale(), "msgCollapseAllResults", nil)
	expandLabel := locales.Catalog.Format(i18n.Locale(), "msgExpandAllResults", nil)

	if err := h.tt.Click(collapseLabel); err != nil {
		t.Fatalf("collapse all control: %v", err)
	}
	h.tt.Frame()
	if got := findResultRows(h.a); got != 2 {
		t.Fatalf("collapse all left %d rows, want only the 2 file rows", got)
	}
	if got := len(h.a.find.expanded.PeekKeys()); got != 0 {
		t.Fatalf("collapse all left %d files open", got)
	}

	if err := h.tt.Click(expandLabel); err != nil {
		t.Fatalf("expand all control: %v", err)
	}
	h.tt.Frame()
	if got := findResultRows(h.a); got != 4 {
		t.Fatalf("expand all shows %d rows, want the files and their matches", got)
	}
	if got := len(h.a.find.expanded.PeekKeys()); got != 2 {
		t.Fatalf("expand all left %d files open", got)
	}
}

func TestFindNavigatorFilesFoundAfterCollapseAllStayFolded(t *testing.T) {
	h := findCollapseHarness(t)
	collapseLabel := locales.Catalog.Format(i18n.Locale(), "msgCollapseAllResults", nil)
	expandLabel := locales.Catalog.Format(i18n.Locale(), "msgExpandAllResults", nil)

	if err := h.tt.Click(collapseLabel); err != nil {
		t.Fatalf("collapse all control: %v", err)
	}
	h.tt.Frame()

	late := filepath.Join(h.a.root, "docs", "late.txt")
	h.a.addFindResults([]search.File{{
		Path:    late,
		Matches: []search.Match{{Line: 1, Col: 1, End: 5, Preview: "late seed"}},
	}})
	h.tt.Frame()
	if h.a.find.expanded.Has(findKey{path: late, match: -1}) {
		t.Fatal("a file found after collapse all arrived expanded")
	}

	if err := h.tt.Click(expandLabel); err != nil {
		t.Fatalf("expand all control: %v", err)
	}
	h.tt.Frame()
	later := filepath.Join(h.a.root, "docs", "later.txt")
	h.a.addFindResults([]search.File{{
		Path:    later,
		Matches: []search.Match{{Line: 1, Col: 1, End: 5, Preview: "later seed"}},
	}})
	h.tt.Frame()
	if !h.a.find.expanded.Has(findKey{path: later, match: -1}) {
		t.Fatal("a file found after expand all arrived folded")
	}
}

func TestFindNavigatorChevronClickFoldsOnce(t *testing.T) {
	h := findCollapseHarness(t)
	row := findFileRow(t, h, "a.txt")
	h.tt.ClickAt(ui.Point{X: row.Bounds.X + 12, Y: row.Bounds.Y + row.Bounds.H/2})
	h.tt.Frame()
	if got := findResultRows(h.a); got != 3 {
		t.Fatalf("chevron click: rows=%d, want 3; 4 would mean the row click toggled it back", got)
	}
	h.tt.ClickAt(ui.Point{X: row.Bounds.X + 12, Y: row.Bounds.Y + row.Bounds.H/2})
	h.tt.Frame()
	if got := findResultRows(h.a); got != 4 {
		t.Fatalf("chevron click again: rows=%d, want 4", got)
	}
}

func TestFindNavigatorOneButtonMorphsBetweenCollapseAndExpand(t *testing.T) {
	h := findCollapseHarness(t)
	collapseLabel := locales.Catalog.Format(i18n.Locale(), "msgCollapseAllResults", nil)
	expandLabel := locales.Catalog.Format(i18n.Locale(), "msgExpandAllResults", nil)

	// All files open: the control offers collapse, and there is no separate
	// expand control beside it.
	collapse, ok := h.tt.AccessNamed(collapseLabel)
	if !ok {
		t.Fatalf("initial control should offer collapse all: %v", h.tt.AccessAll())
	}
	if _, found := h.tt.AccessNamed(expandLabel); found {
		t.Fatal("a separate expand control is visible while every file is open")
	}
	if err := h.tt.Click(collapseLabel); err != nil {
		t.Fatalf("click collapse all: %v", err)
	}
	h.tt.Frame()

	// All files folded: a control in the same place now offers expand, not
	// collapse.
	expand, ok := h.tt.AccessNamed(expandLabel)
	if !ok {
		t.Fatalf("folded control should offer expand all: %v", h.tt.AccessAll())
	}
	if _, found := h.tt.AccessNamed(collapseLabel); found {
		t.Fatal("the control still offers collapse while every file is folded")
	}
	if expand.Bounds != collapse.Bounds {
		t.Fatalf("the control moved: collapse at %v, expand at %v", collapse.Bounds, expand.Bounds)
	}
	if err := h.tt.Click(expandLabel); err != nil {
		t.Fatalf("click expand all: %v", err)
	}
	h.tt.Frame()
	if got := len(h.a.find.expanded.PeekKeys()); got != 2 {
		t.Fatalf("expand all left %d files open", got)
	}
}
