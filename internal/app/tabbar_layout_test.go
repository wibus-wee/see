package app

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/locales"
)

func TestCrowdedTabBarKeepsActiveTabReadableAndVisible(t *testing.T) {
	files := map[string]string{}
	for i := 0; i < 12; i++ {
		files[fmt.Sprintf("long-file-name-%02d.go", i)] = "package main\n"
	}
	h := newHarness(t, writeTree(t, files))
	for i := 0; i < 12; i++ {
		h.open(fmt.Sprintf("long-file-name-%02d.go", i))
	}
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
	assertVisible("long-file-name-00.go")
}
