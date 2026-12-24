package app

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/internal/config"
	"see/locales"
)

func TestFolderlessToolbarFollowsActiveDocument(t *testing.T) {
	dir := writeTree(t, map[string]string{"first-file.txt": "first", "second-file.txt": "second"})
	h := newHarness(t, "")
	h.tt.Resize(1000, 600)
	first := h.open(filepath.Join(dir, "first-file.txt"))
	checkTitle := func(name string) {
		t.Helper()
		if title, ok := h.tt.Find(name); !ok || title.Y+title.H > toolbarHeight {
			t.Fatalf("%q missing from toolbar: bounds=%+v found=%v", name, title, ok)
		}
	}
	checkTitle(first.name)
	if _, ok := h.tt.Find(locales.MsgOpenFiles()); ok {
		t.Fatal("one folderless document should not show a tab bar")
	}
	for _, label := range []string{locales.MsgNavigator(), locales.MsgSwitchProject(), locales.MsgShowLog()} {
		if _, ok := h.tt.Find(label); ok {
			t.Errorf("folderless toolbar shows workspace control %q", label)
		}
	}
	for _, label := range []string{locales.MsgOpenQuickly(), commandLabel("editorGroup.splitRight"), locales.Terminal(), rightSidebarText("rightSidebarPane")} {
		if _, ok := h.tt.Find(label); !ok {
			t.Errorf("folderless toolbar is missing %q", label)
		}
	}
	second := h.open(filepath.Join(dir, "second-file.txt"))
	checkTitle(second.name)
	if _, ok := h.tt.Find(locales.MsgOpenFiles()); !ok {
		t.Fatal("two folderless documents should show the tab bar")
	}
	h.a.activateTabNumber(1)
	h.tt.Frame()
	checkTitle(first.name)
	if title, ok := h.tt.Find(second.name); ok && title.Y < toolbarHeight {
		t.Fatal("inactive document is still shown in the toolbar")
	}
	h.tt.SetTitleBar(ui.TitleBar{Height: toolbarHeight, Right: 150, Bottom: toolbarHeight})
	h.tt.Resize(480, 600)
	if err := h.tt.Click(toolbarMoreLabel()); err != nil {
		t.Fatal(err)
	}
	if items := drawnMenuItems(h.tt); !slices.Contains(items, commandLabel("editorGroup.splitRight")) || slices.Contains(items, locales.MsgShowLog()) {
		t.Fatalf("unexpected folderless toolbar overflow: %v", items)
	}
}

func TestWindowToolbarFitsBesideVisibleNavigator(t *testing.T) {
	root := writeTree(t, map[string]string{"see/main.go": "package main\n"})
	h := newHarnessWithConfig(t, filepath.Join(root, "see"), &config.Config{SidebarWidth: 260})
	h.open("main.go")
	h.a.git.branch = "b1c4a82"
	h.tt.SetDark(false)
	h.tt.SetTitleBar(ui.TitleBar{Height: 48, Right: 207, Bottom: 48})
	h.tt.Resize(800, 600)

	if divider := alignedWindowToolbarDivider(t, h); divider != 260 {
		t.Fatalf("expected Files divider at x=260 DIP; got %v", divider)
	}
	project, _ := h.tt.Find(locales.MsgSwitchProject())
	branch, _ := h.tt.Find(locales.MsgSwitchBranch())
	quick, _ := h.tt.Find(locales.MsgOpenQuickly())
	if project.W < 32 || branch.W < 48 || quick.W != 32 || quick.X < branch.X+branch.W {
		t.Errorf("project, branch, and compact Open Quickly should have separate room: project=%+v branch=%+v quick=%+v", project, branch, quick)
	}

	h.tt.Resize(1000, 600)
	wideProject, _ := h.tt.Find(locales.MsgSwitchProject())
	wideBranch, _ := h.tt.Find(locales.MsgSwitchBranch())
	wideQuick, _ := h.tt.Find(locales.MsgOpenQuickly())
	if wideProject.W < project.W || wideBranch.W < branch.W || wideQuick.W < 32 || wideQuick.X < wideBranch.X+wideBranch.W {
		t.Errorf("wider layout must not compress the project or branch: project=%+v branch=%+v quick=%+v; narrow project=%+v branch=%+v", wideProject, wideBranch, wideQuick, project, branch)
	}
}

func TestWindowToolbarCompactActionsAndSidebarResize(t *testing.T) {
	root := writeTree(t, map[string]string{"main.go": "package main\n"})
	cfg := &config.Config{SidebarWidth: 460}
	h := newHarnessWithConfig(t, root, cfg)
	h.open("main.go")
	h.tt.SetTitleBar(ui.TitleBar{Height: 48, Right: 150, Bottom: 48})
	h.tt.Resize(480, 600)

	if divider := alignedWindowToolbarDivider(t, h); divider >= 460 {
		t.Fatalf("oversized sidebar left no room for the toolbar: divider x=%v", divider)
	}
	more, ok := h.tt.Find(toolbarMoreLabel())
	if !ok || more.W != 32 || more.X+more.W > 480-150 {
		t.Fatalf("overflow menu must fit before the window controls: %+v (found=%v)", more, ok)
	}
	if err := h.tt.Click(locales.MsgOpenQuickly()); err != nil || !h.a.quick.open.Peek() {
		t.Fatalf("compact Open Quickly did not open: %v", err)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.ClickAt(ui.Point{X: more.X + more.W/2, Y: more.Y + more.H/2})
	if err := h.tt.Click(commandLabel("editorGroup.splitRight")); err != nil {
		t.Fatal(err)
	}
	if len(h.a.groups()) != 2 {
		t.Fatal("Split Right in the overflow menu did not open a second pane")
	}

	h.tt.Resize(1250, 700)
	if divider := alignedWindowToolbarDivider(t, h); divider != 460 || cfg.SidebarWidth != 460 {
		t.Fatalf("widening did not restore the saved sidebar: divider x=%v, saved=%v", divider, cfg.SidebarWidth)
	}
	if _, ok := h.tt.Find(toolbarMoreLabel()); ok {
		t.Fatal("the overflow menu remained after restoring a wide window")
	}
	if button, ok := h.tt.AccessByRole(ui.RoleButton, locales.MsgOpenQuickly()); !ok || button.Bounds.W != 132 {
		t.Fatalf("the labeled Open Quickly button was not restored: %+v (found=%v)", button.Bounds, ok)
	}
}

func alignedWindowToolbarDivider(t *testing.T, h *harness) float32 {
	t.Helper()
	divider, ok := h.tt.Find(locales.MsgResizePanes())
	if !ok || divider.X < 4 {
		t.Fatalf("Files divider missing: %+v (found=%v)", divider, ok)
	}
	img := h.tt.Image()
	x, y := int(divider.X), 4
	if left, before, edge, after := img.At(2, y), img.At(x-2, y), img.At(x, y), img.At(x+2, y); left != before || left == edge || left == after || edge == after {
		t.Errorf("toolbar header does not end at the Files divider: x=%v start=%v before=%v edge=%v after=%v", divider.X, left, before, edge, after)
	}
	return divider.X
}
