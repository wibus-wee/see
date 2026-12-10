package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"see/locales"
)

func TestNavigatorBarSegmentsScrollSideways(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"file.txt": "file\n"}))
	h.a.sidebarW.Set(210)
	h.tt.Frame()

	if _, ok := h.tt.AccessByRole(ui.RoleRadioGroup, locales.MsgNavigator()); !ok {
		t.Fatalf("navigator segmented control is missing: %v", h.tt.AccessAll())
	}
	segment := func(label string) ui.AccessInfo {
		t.Helper()
		s, ok := h.tt.AccessByRole(ui.RoleRadio, label)
		if !ok {
			t.Fatalf("navigator segment %q is missing: %v", label, h.tt.AccessAll())
		}
		return s
	}
	first := segment(locales.MsgProjectNavigator())
	second := segment(locales.MsgFindNavigator())
	last := segment(bookmarkText("bookmarksTitle"))
	if first.Bounds.W != 38 || second.Bounds.X-first.Bounds.X != 40 {
		t.Fatalf("navigator segments do not keep their fixed spacing: first %+v, second %+v", first.Bounds, second.Bounds)
	}
	if !last.Offscreen {
		t.Fatalf("narrow sidebar did not initially clip the last segment: %+v", last.Bounds)
	}

	h.tt.Wheel(ui.Point{X: 100, Y: 60}, 120, 0, false, 0)
	h.tt.Advance(150 * time.Millisecond)
	last = segment(bookmarkText("bookmarksTitle"))
	if last.Offscreen || last.Bounds.X+last.Bounds.W > 200.5 {
		t.Fatalf("horizontal scrolling did not reveal the last segment in the visible pill: %+v", last.Bounds)
	}
	img := h.tt.Image()
	br, bg, bb, ba := img.At(30, 70).RGBA()
	for x := 30; x < 190; x++ {
		r, g, b, a := img.At(x, 70).RGBA()
		if r != br || g != bg || b != bb || a != ba {
			t.Fatalf("navigator shows scroll chrome at x=%d", x)
		}
	}
	if err := h.tt.Click(bookmarkText("bookmarksTitle")); err != nil {
		t.Fatalf("clicking the revealed navigator segment: %v", err)
	}
	h.tt.Frame()
	if h.a.navigator.Get() != navBookmarks {
		t.Fatalf("clicking the revealed navigator segment chose %d", h.a.navigator.Get())
	}
}

func TestSelectedFilesIconIsCentered(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"file.txt": "file\n"}))
	segment, ok := h.tt.AccessByRole(ui.RoleRadio, locales.MsgProjectNavigator())
	if !ok || !segment.Checked || segment.Bounds.W != 38 {
		t.Fatalf("selected Files segment: %+v", segment)
	}
	img := h.tt.Image()
	b := segment.Bounds
	left, right := int(b.X+b.W), -1
	for y := int(b.Y) + 4; y < int(b.Y+b.H)-4; y++ {
		for x := int(b.X); x < int(b.X+b.W); x++ {
			p := img.RGBAAt(x, y)
			if p.R < 100 && p.G < 100 && p.B < 100 {
				left, right = min(left, x), max(right, x)
			}
		}
	}
	mid := (float32(left+right) + 1) / 2
	if right < left || mid < b.X+b.W/2-2 || mid > b.X+b.W/2+2 {
		t.Fatalf("Files glyph spans x=%d..%d in segment %+v", left, right, b)
	}
}

func TestNavigatorSegmentsDoNotDragIntoInspector(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"file.txt": "file\n"}))
	h.a.cfg.Trust(h.a.root)
	h.open("file.txt")
	h.tt.Frame()

	source, ok := h.tt.AccessByRole(ui.RoleRadio, outlineText("outlineTitle"))
	if !ok {
		t.Fatal("outline navigator segment is missing")
	}
	target, ok := h.tt.AccessByRole(ui.RoleToggleButton, inspectorText("inspectorPane"))
	if !ok {
		t.Fatalf("inspector toolbar button is missing: %v", h.tt.AccessAll())
	}
	h.tt.Press(ui.Point{X: source.Bounds.X + source.Bounds.W/2, Y: source.Bounds.Y + source.Bounds.H/2}, 0)
	h.tt.MoveTo(ui.Point{X: target.Bounds.X + target.Bounds.W/2, Y: target.Bounds.Y + target.Bounds.H/2})
	h.tt.Release(ui.Point{X: target.Bounds.X + target.Bounds.W/2, Y: target.Bounds.Y + target.Bounds.H/2})
	h.tt.Frame()

	if h.a.inspectorOpen() {
		t.Fatal("dragging across a navigator segment opened the inspector")
	}
}

func TestSidebarShowHideDoesNotAnimate(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"file.txt": "file\n"}))
	h.a.sidebarW.Set(210)
	h.tt.Frame()
	h.a.sidebarOff.Set(true)
	h.tt.Advance(300 * time.Millisecond)
	h.tt.Frame()

	h.a.sidebarOff.Set(false)
	h.tt.Frame()

	divider := sidebarDividerAccess(t, h)
	center := divider.Bounds.X + divider.Bounds.W/2
	want := h.a.sidebarW.Get() + 0.5
	if center < want-1 || center > want+1 {
		t.Fatalf("showing the sidebar moved the divider to %v, want its full width %v", center, want)
	}
}

func TestNavigatorKeyboardSelectionScrollsIntoView(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"file.txt": "file\n"}))
	h.a.sidebarW.Set(210)
	h.tt.Frame()
	if err := h.tt.Click(locales.MsgProjectNavigator()); err != nil {
		t.Fatalf("focusing the navigator: %v", err)
	}
	for range 5 {
		h.tt.Key(0, ui.KeyRight)
		h.tt.Advance(80 * time.Millisecond)
	}
	if h.a.navigator.Get() != navBookmarks {
		t.Fatalf("right arrows chose navigator %d", h.a.navigator.Get())
	}
	last, ok := h.tt.AccessByRole(ui.RoleRadio, bookmarkText("bookmarksTitle"))
	if !ok || last.Offscreen {
		t.Fatalf("keyboard selection did not scroll the last segment into view: %+v", last.Bounds)
	}
}

func TestNavigatorBarNamesSegmentsOnHover(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"file.txt": "file\n"}))
	h.tt.Frame()
	name := locales.MsgProjectNavigator()
	seg, ok := h.tt.AccessByRole(ui.RoleRadio, name)
	if !ok {
		t.Fatalf("navigator segment %q is missing: %v", name, h.tt.AccessAll())
	}
	h.tt.MoveTo(ui.Point{X: seg.Bounds.X + seg.Bounds.W/2, Y: seg.Bounds.Y + seg.Bounds.H/2})
	h.tt.Advance(700 * time.Millisecond)
	if !h.tt.HasText(name) {
		t.Fatalf("resting on the segment does not show %q: %v", name, h.tt.Texts())
	}
}

func TestNavigatorBarSegmentsAreAccessible(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"file.txt": "file\n"}))
	h.tt.Frame()
	if _, ok := h.tt.AccessByRole(ui.RoleRadioGroup, locales.MsgNavigator()); !ok {
		t.Fatalf("navigator segmented control is missing: %v", h.tt.AccessAll())
	}
	names := []string{
		locales.MsgProjectNavigator(),
		locales.MsgFindNavigator(),
		locales.MsgGitNavigator(),
		problemText("problemsList"),
		outlineText("outlineTitle"),
		bookmarkText("bookmarksTitle"),
	}
	for i, name := range names {
		seg, ok := h.tt.AccessByRole(ui.RoleRadio, name)
		if !ok {
			t.Fatalf("navigator segment %q is missing: %v", name, h.tt.AccessAll())
		}
		if !seg.Focusable || !seg.Segment {
			t.Errorf("navigator segment %q is not a focusable segment: %+v", name, seg)
		}
		if seg.Description != name {
			t.Errorf("navigator segment %q has description %q", name, seg.Description)
		}
		if seg.Checked != (i == h.a.navigator.Get()) {
			t.Errorf("navigator segment %q checked = %v with %d chosen", name, seg.Checked, h.a.navigator.Get())
		}
	}
}

func TestProjectTreeRowsStayInsideSidebarInset(t *testing.T) {
	changed := "changed-file-with-a-very-long-name-that-middle-truncates-in-the-sidebar.prompt.md"
	plain := "plain-file-with-a-very-long-name-that-middle-truncates-in-the-sidebar.prompt.md"
	root := writeTree(t, map[string]string{
		changed: "x\n",
		plain:   "x\n",
	})
	h := newHarness(t, root)
	h.a.sidebarW.Set(260)
	h.a.git.root = root
	h.a.git.decor = map[string]byte{filepath.Join(root, changed): 'U'}
	h.a.filter.refreshView()
	h.tt.Frame()

	visibleEnd := h.a.sidebarW.Get() - sidebarInset
	plainRect, ok := h.tt.Find(plain)
	if !ok {
		t.Fatalf("plain file row is missing: %q", h.tt.Texts())
	}
	if end := plainRect.X + plainRect.W; end > visibleEnd+0.5 {
		t.Fatalf("file name reaches past the sidebar's visible inset: end=%v limit=%v", end, visibleEnd)
	}

	changedRect, ok := h.tt.Find(changed)
	if !ok {
		t.Fatalf("changed file row is missing: %q", h.tt.Texts())
	}
	statusRect, ok := h.tt.Find("U")
	if !ok {
		t.Fatalf("changed file status is missing: %q", h.tt.Texts())
	}
	if changedRect.X+changedRect.W >= statusRect.X {
		t.Fatalf("file name overlaps its git status: name=%+v status=%+v", changedRect, statusRect)
	}
	if end := statusRect.X + statusRect.W; end > visibleEnd+0.5 {
		t.Fatalf("git status reaches past the sidebar's visible inset: end=%v limit=%v", end, visibleEnd)
	}
	if gap := visibleEnd - (statusRect.X + statusRect.W); gap < 4.5 || gap > 7.5 {
		t.Fatalf("git status does not keep the row's trailing padding: gap=%v status=%+v", gap, statusRect)
	}
}
