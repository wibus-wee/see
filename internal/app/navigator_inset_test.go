package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"see/locales"
)

// Every navigator starts its first row at the same distance under the
// selector bar, so switching views never jumps the content up or down.
// Controls of different heights are compared by their top edge within a
// few pixels rather than exactly.
func TestNavigatorViewsStartTheirContentOnOneLine(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.go": "package a\n\nfunc A() {}\n"})
	h := newHarness(t, root)
	h.readGit()
	h.a.cfg.Trust(root)
	h.open("a.go")

	top := func(name string) float32 {
		t.Helper()
		info, ok := h.tt.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Fatalf("%q is missing: %v", name, h.tt.AccessAll())
		}
		return info.Bounds.Y
	}
	searchTop := func() float32 {
		t.Helper()
		for _, info := range h.tt.AccessAll() {
			if info.Role == ui.RoleTextField && info.Name != "" {
				return info.Bounds.Y
			}
		}
		t.Fatalf("no search field: %v", h.tt.AccessAll())
		return 0
	}

	views := []struct {
		name string
		nav  int
		top  func() float32
	}{
		{"project", navFiles, func() float32 { return top(commandLabel("files.newFile")) }},
		{"find", navFind, searchTop},
		{"git", navGit, func() float32 { return top(locales.MsgChanges()) }},
		{"problems", navProblems, searchTop},
		{"outline", navOutline, func() float32 {
			info, ok := h.tt.AccessByRole(ui.RoleMenuButton, outlineText("outlineOptions"))
			if !ok {
				t.Fatalf("outline options are missing: %v", h.tt.AccessAll())
			}
			return info.Bounds.Y
		}},
		{"bookmarks", navBookmarks, searchTop},
	}
	first := float32(-1)
	for _, view := range views {
		h.a.navigator.Set(view.nav)
		h.tt.Frame()
		y := view.top()
		if first < 0 {
			first = y
		}
		if diff := y - first; diff < -6 || diff > 6 {
			t.Errorf("%s's first row starts at y=%v, %v from the others at %v", view.name, y, diff, first)
		}
	}
}

// The outline's count and options stand on the filter field's line, not
// in a title row of their own.
func TestOutlineOptionsShareTheFilterRow(t *testing.T) {
	root := writeTree(t, map[string]string{"a.go": "package a\n\nfunc A() {}\n"})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	h.open("a.go")
	h.a.navigator.Set(navOutline)
	h.tt.Frame()

	options, ok := h.tt.AccessByRole(ui.RoleMenuButton, outlineText("outlineOptions"))
	if !ok {
		t.Fatalf("outline options are missing: %v", h.tt.AccessAll())
	}
	var field ui.AccessInfo
	for _, info := range h.tt.AccessAll() {
		if info.Role == ui.RoleTextField && info.Name == outlineText("filterSymbols") {
			field = info
			break
		}
	}
	if field.Name == "" {
		t.Fatalf("outline filter is missing: %v", h.tt.AccessAll())
	}
	if abs(center(options)-center(field)) > 0.5 {
		t.Errorf("outline options stand at %v, off the filter field's line %v", center(options), center(field))
	}
}
