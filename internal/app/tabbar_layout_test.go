package app

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/locales"
)

func TestCrowdedTabBarKeepsActiveTabReadableAndVisible(t *testing.T) {
	h := crowdedTabHarness(t)
	h.tt.Frame()

	assertVisible := func(name string) {
		t.Helper()
		list, ok := h.tt.AccessByRole(ui.RoleTabList, locales.MsgOpenFiles())
		if !ok {
			t.Fatalf("tab list missing: %v", h.tt.AccessAll())
		}
		active, ok := h.tt.AccessByRole(ui.RoleTab, name)
		if !ok {
			t.Fatalf("active tab missing: %v", h.tt.AccessAll())
		}
		if active.Offscreen || active.Bounds.W < 150 || active.Bounds.X < list.Bounds.X-0.5 || active.Bounds.X+active.Bounds.W > list.Bounds.X+list.Bounds.W+0.5 {
			t.Fatalf("active tab is not readable and visible: list=%+v tab=%+v offscreen=%v", list.Bounds, active.Bounds, active.Offscreen)
		}
	}
	assertVisible("long-file-name-11.go")

	h.open("long-file-name-00.go")
	h.tt.Frame()
	assertVisible("long-file-name-00.go")
}

func TestCrowdedTabBarVerticalWheelScrollsSideways(t *testing.T) {
	h := crowdedTabHarness(t)
	h.tt.Frame()
	list, ok := h.tt.AccessByRole(ui.RoleTabList, locales.MsgOpenFiles())
	if !ok {
		t.Fatalf("tab list missing: %v", h.tt.AccessAll())
	}
	visible := func(name string) bool {
		tab, ok := h.tt.AccessByRole(ui.RoleTab, name)
		return ok && !tab.Offscreen && tab.Bounds.W > 0 && tab.Bounds.X >= list.Bounds.X-0.5 && tab.Bounds.X+tab.Bounds.W <= list.Bounds.X+list.Bounds.W+0.5
	}
	if visible("long-file-name-00.go") {
		t.Fatal("the first tab should start scrolled out")
	}
	point := ui.Point{X: list.Bounds.X + list.Bounds.W/2, Y: list.Bounds.Y + list.Bounds.H/2}
	scrollAcross := h.a.focus.tabScroll.MaxX() + list.Bounds.W
	h.tt.Wheel(point, 0, -scrollAcross, false, 0)
	if !visible("long-file-name-00.go") {
		first, _ := h.tt.AccessByRole(ui.RoleTab, "long-file-name-00.go")
		t.Fatalf("wheel up did not reveal the first tab: %+v offscreen=%v", first.Bounds, first.Offscreen)
	}
	h.a.focus.touch()
	h.tt.Frame()
	if !visible("long-file-name-00.go") {
		first, _ := h.tt.AccessByRole(ui.RoleTab, "long-file-name-00.go")
		t.Fatalf("rebuilding the tab bar reset its scroll position: %+v offscreen=%v", first.Bounds, first.Offscreen)
	}
	h.tt.Wheel(point, 0, scrollAcross, false, 0)
	if !visible("long-file-name-11.go") {
		last, _ := h.tt.AccessByRole(ui.RoleTab, "long-file-name-11.go")
		t.Fatalf("wheel down did not reveal the last tab again: %+v offscreen=%v", last.Bounds, last.Offscreen)
	}
	h.tt.Scroll(point, -scrollAcross, 0)
	if !visible("long-file-name-00.go") {
		first, _ := h.tt.AccessByRole(ui.RoleTab, "long-file-name-00.go")
		t.Fatalf("horizontal scrolling did not reveal the first tab again: %+v offscreen=%v", first.Bounds, first.Offscreen)
	}
}

func crowdedTabHarness(t *testing.T) *harness {
	t.Helper()
	files := map[string]string{}
	for i := 0; i < 12; i++ {
		files[fmt.Sprintf("long-file-name-%02d.go", i)] = "package main\n"
	}
	h := newHarness(t, writeTree(t, files))
	for i := 0; i < 12; i++ {
		h.open(fmt.Sprintf("long-file-name-%02d.go", i))
	}
	return h
}
