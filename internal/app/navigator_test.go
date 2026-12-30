package app

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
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
	last := segment(prText("prNavTitle"))
	if first.Bounds.W != 31 || second.Bounds.X-first.Bounds.X != 33 {
		t.Fatalf("navigator segments do not keep their fixed spacing: first %+v, second %+v", first.Bounds, second.Bounds)
	}
	if !last.Offscreen {
		t.Fatalf("narrow sidebar did not initially clip the last segment: %+v", last.Bounds)
	}

	h.tt.Wheel(ui.Point{X: 100, Y: 60}, 120, 0, false, 0)
	h.tt.Advance(150 * time.Millisecond)
	last = segment(prText("prNavTitle"))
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
	if err := h.tt.Click(prText("prNavTitle")); err != nil {
		t.Fatalf("clicking the revealed navigator segment: %v", err)
	}
	h.tt.Frame()
	if h.a.navigator.Get() != navPullRequests {
		t.Fatalf("clicking the revealed navigator segment chose %d", h.a.navigator.Get())
	}
}

func TestSelectedFilesIconIsCentered(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"file.txt": "file\n"}))
	segment, ok := h.tt.AccessByRole(ui.RoleRadio, locales.MsgProjectNavigator())
	if !ok || !segment.Checked || segment.Bounds.W != 31 {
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

func TestActiveNavigatorDropIntoRightSidebarWaitsForTheNextBuild(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"file.txt": "file\n"}))
	h.a.cfg.Trust(h.a.root)
	h.open("file.txt")
	h.a.setRightSidebarOpen(true)
	h.tt.Frame()

	source, ok := h.tt.AccessByRole(ui.RoleRadio, locales.MsgProjectNavigator())
	if !ok {
		t.Fatalf("project navigator segment is missing: %v", h.tt.AccessAll())
	}
	target, ok := h.tt.Find(rightSidebarText("inspectorEmpty"))
	if !ok {
		t.Fatalf("right sidebar drop target is missing: %q", h.tt.Texts())
	}
	h.tt.Press(ui.Point{X: source.Bounds.X + source.Bounds.W/2, Y: source.Bounds.Y + source.Bounds.H/2}, 0)
	h.tt.MoveTo(ui.Point{X: target.X + target.W/2, Y: target.Y + target.H/2})
	h.tt.Release(ui.Point{X: target.X + target.W/2, Y: target.Y + target.H/2})
	h.tt.Frame()

	if h.a.rightNavigator != navFiles || h.a.navigator.Get() == navFiles {
		t.Fatalf("active navigator move left=%d right=%d", h.a.navigator.Get(), h.a.rightNavigator)
	}
}

func TestNavigatorViewCanMoveToRightSidebar(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"file.txt": "file\n"}))
	h.a.cfg.Trust(h.a.root)
	h.open("file.txt")
	h.a.setRightSidebarOpen(true)
	h.tt.Frame()

	source, ok := h.tt.AccessByRole(ui.RoleRadio, outlineText("outlineTitle"))
	if !ok {
		t.Fatal("outline navigator segment is missing")
	}
	target, ok := h.tt.Find(rightSidebarText("inspectorEmpty"))
	if !ok {
		t.Fatalf("right sidebar drop target is missing: %q", h.tt.Texts())
	}
	h.tt.Press(ui.Point{X: source.Bounds.X + source.Bounds.W/2, Y: source.Bounds.Y + source.Bounds.H/2}, 0)
	h.tt.MoveTo(ui.Point{X: target.X + target.W/2, Y: target.Y + target.H/2})
	h.tt.Release(ui.Point{X: target.X + target.W/2, Y: target.Y + target.H/2})
	h.tt.Frame()

	if h.a.rightNavigator != navOutline {
		t.Fatalf("moved navigator = %d, want outline", h.a.rightNavigator)
	}
	if h.a.navigator.Get() == navOutline {
		t.Fatal("moved navigator remained selected in the primary sidebar")
	}
	if !h.tt.HasText(outlineText("outlineTitle")) {
		t.Fatalf("right sidebar does not show Outline: %q", h.tt.Texts())
	}
}

func TestMovedNavigatorIsARightSidebarTab(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"file.txt": "file\n"}))
	h.a.cfg.Trust(h.a.root)
	h.open("file.txt")
	h.a.setRightSidebarOpen(true)
	h.tt.Frame()

	source, ok := h.tt.AccessByRole(ui.RoleRadio, outlineText("outlineTitle"))
	if !ok {
		t.Fatal("outline navigator segment is missing")
	}
	target, ok := h.tt.Find(rightSidebarText("inspectorEmpty"))
	if !ok {
		t.Fatalf("right sidebar drop target is missing: %q", h.tt.Texts())
	}
	h.tt.Press(ui.Point{X: source.Bounds.X + source.Bounds.W/2, Y: source.Bounds.Y + source.Bounds.H/2}, 0)
	h.tt.MoveTo(ui.Point{X: target.X + target.W/2, Y: target.Y + target.H/2})
	h.tt.Release(ui.Point{X: target.X + target.W/2, Y: target.Y + target.H/2})
	h.tt.Frame()

	if got := h.a.rightSidebarTab(); got != rightSidebarNavigatorTab {
		t.Fatalf("dropped navigator did not become the selected right-sidebar tab: %q", got)
	}
	for _, name := range []string{rightSidebarText("inspectorFileTip"), rightSidebarText("inspectorHistoryTip"), rightSidebarText("inspectorQuickHelpTip")} {
		if _, ok := h.tt.AccessByRole(ui.RoleRadio, name); !ok {
			t.Fatalf("moved navigator replaced right-sidebar tab %q: %v", name, h.tt.AccessAll())
		}
	}
	outlineSegments := func() (int, ui.AccessInfo, ui.AccessInfo) {
		count := 0
		var left, right ui.AccessInfo
		for _, access := range h.tt.AccessAll() {
			if access.Role != ui.RoleRadio || access.Name != outlineText("outlineTitle") {
				continue
			}
			count++
			if count == 1 || access.Bounds.X < left.Bounds.X {
				left = access
			}
			if count == 1 || access.Bounds.X > right.Bounds.X {
				right = access
			}
		}
		return count, left, right
	}
	count, moved, _ := outlineSegments()
	if count != 1 {
		t.Fatalf("moved Outline is still a primary segment too (%d segments): %v", count, h.tt.AccessAll())
	}
	if moved.Bounds.X < 500 {
		t.Fatalf("moved Outline still sits in the primary sidebar: %+v", moved.Bounds)
	}

	quick, ok := h.tt.AccessByRole(ui.RoleRadio, rightSidebarText("inspectorQuickHelpTip"))
	if !ok {
		t.Fatal("Quick Help segment is missing")
	}
	h.tt.ClickAt(ui.Point{X: quick.Bounds.X + quick.Bounds.W/2, Y: quick.Bounds.Y + quick.Bounds.H/2})
	h.tt.Frame()
	if got := h.a.rightSidebarTab(); got != "quickhelp" {
		t.Fatalf("clicking Quick Help selected %q", got)
	}
	if h.a.rightNavigator != navOutline {
		t.Fatal("switching right-sidebar tabs discarded the moved navigator")
	}
	if !h.tt.HasText(rightSidebarText("inspectorEmpty")) {
		t.Fatalf("Quick Help page did not return: %q", h.tt.Texts())
	}

	h.tt.ClickAt(ui.Point{X: moved.Bounds.X + moved.Bounds.W/2, Y: moved.Bounds.Y + moved.Bounds.H/2})
	h.tt.Frame()
	if got := h.a.rightSidebarTab(); got != rightSidebarNavigatorTab {
		t.Fatalf("clicking the moved navigator tab selected %q", got)
	}
	if h.tt.HasText(rightSidebarText("inspectorEmpty")) {
		t.Fatal("moved navigator tab still shows the Quick Help page")
	}

	// Dragging the moved tab back to the primary sidebar returns it there.
	dropAt := ui.Point{X: h.a.sidebarW.Peek() / 2, Y: 300}
	from := ui.Point{X: moved.Bounds.X + moved.Bounds.W/2, Y: moved.Bounds.Y + moved.Bounds.H/2}
	h.tt.Press(from, 0)
	h.tt.MoveTo(dropAt)
	h.tt.Release(dropAt)
	h.tt.Frame()
	if h.a.rightNavigator != navNone {
		t.Fatalf("dragging the moved navigator back left it right: %d", h.a.rightNavigator)
	}
	if got := h.a.rightSidebarTab(); got != "quickhelp" {
		t.Fatalf("moving the navigator back left the right sidebar on %q", got)
	}
	if h.a.navigator.Get() != navOutline {
		t.Fatalf("moving Outline back did not select it: %d", h.a.navigator.Get())
	}
	if count, back, _ := outlineSegments(); count != 1 || back.Bounds.X >= 500 {
		t.Fatalf("moved-back Outline segments=%d bounds=%+v", count, back.Bounds)
	}
}

func TestMovedNavigatorRightSidebarTabPersists(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"file.txt": "file\n"}))
	h.open("file.txt")
	h.a.moveNavigatorRight(navOutline)
	h.a.captureSession()

	saved := h.a.cfg.Workspaces[h.a.root]
	if saved.RightNavigator == nil || *saved.RightNavigator != navOutline {
		t.Fatalf("session did not save the moved navigator: %+v", saved.RightNavigator)
	}
	h.a.rightNavigator = navNone
	h.a.setRightSidebarOpen(false)
	h.a.restoreSession()
	if h.a.rightNavigator != navOutline || !h.a.rightSidebarOpen() {
		t.Fatalf("session did not restore the moved navigator: view=%d open=%v", h.a.rightNavigator, h.a.rightSidebarOpen())
	}
	if h.a.rightSidebarTab() != rightSidebarNavigatorTab {
		t.Fatalf("restored moved navigator is not its right-sidebar tab: %q", h.a.rightSidebarTab())
	}
	h.a.toggleRightSidebar()
	h.a.captureSession()
	h.a.setRightSidebarOpen(true)
	h.a.restoreSession()
	if h.a.rightNavigator != navOutline || h.a.rightSidebarOpen() {
		t.Fatalf("session reopened a closed right sidebar with a moved navigator: view=%d open=%v", h.a.rightNavigator, h.a.rightSidebarOpen())
	}
}

func TestNavigatorViewCanMoveToClosedRightSidebar(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"file.txt": "file\n"}))
	h.a.cfg.Trust(h.a.root)
	h.open("file.txt")
	h.tt.Frame()

	source, ok := h.tt.AccessByRole(ui.RoleRadio, outlineText("outlineTitle"))
	if !ok {
		t.Fatal("outline navigator segment is missing")
	}
	target, ok := h.tt.AccessByRole(ui.RoleToggleButton, rightSidebarText("rightSidebarPane"))
	if !ok {
		t.Fatalf("right-sidebar toolbar button is missing: %v", h.tt.AccessAll())
	}
	h.tt.Press(ui.Point{X: source.Bounds.X + source.Bounds.W/2, Y: source.Bounds.Y + source.Bounds.H/2}, 0)
	h.tt.MoveTo(ui.Point{X: target.Bounds.X + target.Bounds.W/2, Y: target.Bounds.Y + target.Bounds.H/2})
	h.tt.Release(ui.Point{X: target.Bounds.X + target.Bounds.W/2, Y: target.Bounds.Y + target.Bounds.H/2})
	h.tt.Frame()

	if h.a.rightNavigator != navOutline || !h.a.rightSidebarOpen() {
		t.Fatalf("closed right sidebar did not accept Outline: view=%d open=%v", h.a.rightNavigator, h.a.rightSidebarOpen())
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

// commandByID is the command of the window with id.
func commandByID(t *testing.T, id string) command {
	t.Helper()
	for _, c := range commands() {
		if c.id == id {
			return c
		}
	}
	t.Fatalf("no command %q", id)
	return command{}
}

// menuAccelerator is the key a context menu item shows, "" for none, and
// false when the showing menu does not hold the item.
func menuAccelerator(h *harness, label string) (string, bool) {
	menu := h.tt.SystemMenu()
	if menu == nil {
		return "", false
	}
	for _, it := range menu.Items {
		if it.Label == label {
			return it.Accelerator, true
		}
	}
	return "", false
}

// The project tree's context menu reads as the menus of a file browser:
// new items, openers, copies, rename and delete, then Git. Items a folder
// or a non-repository does not have leave no empty section behind.
func TestProjectTreeMenuSectionsAndShortcuts(t *testing.T) {
	fileSections := func(git bool) []string {
		want := []string{locales.MsgNewFile(), locales.MsgNewFolderEllipsis(), "-",
			locales.MsgOpen(), locales.MsgOpenWithDefaultApp()}
		if runtime.GOOS == "darwin" {
			want = append(want, locales.QuickLook())
		}
		want = append(want, showInFolderLabel(), commandLabel("terminal.openExternal"), "-",
			locales.Copy(), locales.MsgCopyPath(), locales.MsgCopyRelativePath(), locales.MsgCopyFileName(), "-",
			locales.MsgRenameEllipsis(), locales.MoveToTrash())
		if git {
			want = append(want, "-", locales.MsgGitNavigator())
		}
		return want
	}

	h := newHarness(t, gitRepo(t, map[string]string{"a.txt": "a\n", "dir/b.txt": "b\n"}))
	h.readGit()
	h.tt.Frame()
	if err := h.tt.RightClick("a.txt"); err != nil {
		t.Fatalf("right click a.txt: %v", err)
	}
	h.tt.Frame()
	if got, want := h.tt.Menu(), fileSections(true); !slices.Equal(got, want) {
		t.Fatalf("file menu = %q, want %q", got, want)
	}
	for _, label := range []string{
		locales.Copy(), locales.MsgCopyPath(), locales.MsgCopyRelativePath(),
		showInFolderLabel(), commandLabel("terminal.openExternal"),
		locales.MsgRenameEllipsis(), locales.MoveToTrash(),
	} {
		if acc, ok := menuAccelerator(h, label); !ok || acc == "" {
			t.Errorf("menu item %q shows no shortcut", label)
		}
	}
	for _, label := range []string{
		locales.MsgNewFile(), locales.MsgNewFolderEllipsis(), locales.MsgOpen(),
		locales.MsgOpenWithDefaultApp(), locales.MsgCopyFileName(),
	} {
		if acc, ok := menuAccelerator(h, label); !ok || acc != "" {
			t.Errorf("menu item %q shows shortcut %q", label, acc)
		}
	}

	if err := h.tt.RightClick("dir"); err != nil {
		t.Fatalf("right click dir: %v", err)
	}
	h.tt.Frame()
	wantDir := []string{
		locales.MsgNewFile(), locales.MsgNewFolderEllipsis(), "-",
		showInFolderLabel(), commandLabel("terminal.openExternal"), locales.MsgNewTerminalHere(), "-",
		locales.Copy(), locales.MsgCopyPath(), locales.MsgCopyRelativePath(), locales.MsgCopyFileName(), "-",
		locales.MsgRenameEllipsis(), locales.MoveToTrash(),
	}
	if got := h.tt.Menu(); !slices.Equal(got, wantDir) {
		t.Fatalf("folder menu = %q, want %q", got, wantDir)
	}

	// Without a repository the Git section is left out whole, and with it
	// the separator that would have led it: nothing trails the last item.
	plain := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	plain.tt.Frame()
	if err := plain.tt.RightClick("a.txt"); err != nil {
		t.Fatalf("right click in a folder: %v", err)
	}
	plain.tt.Frame()
	if got, want := plain.tt.Menu(), fileSections(false); !slices.Equal(got, want) {
		t.Fatalf("menu outside a repository = %q, want %q", got, want)
	}
}

// A workspace folder's row has no rename or delete, and its menu ends with
// the copies: the menu keeps no separator where the items it groups are
// absent.
func TestWorkspaceRootMenuEndsWithoutATrailingSeparator(t *testing.T) {
	base := t.TempDir()
	alpha, beta := filepath.Join(base, "alpha"), filepath.Join(base, "beta")
	for _, dir := range []string{alpha, beta, filepath.Join(base, "ws")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{alpha, beta} {
		if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	workspaceFile := filepath.Join(base, "ws", "roots.code-workspace")
	body := `{"folders":[{"name":"Alpha","path":"../alpha"},{"name":"Beta","path":"../beta"}]}`
	if err := os.WriteFile(workspaceFile, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newMultiRootHarness(t, workspaceFile)
	h.tt.Frame()
	if err := h.tt.RightClick("Alpha"); err != nil {
		t.Fatalf("right click workspace root: %v", err)
	}
	h.tt.Frame()
	got := h.tt.Menu()
	if len(got) == 0 || got[len(got)-1] == "-" {
		t.Fatalf("workspace root menu ends with a separator: %q", got)
	}
	for i := 1; i < len(got); i++ {
		if got[i] == "-" && got[i-1] == "-" {
			t.Fatalf("workspace root menu has a doubled separator: %q", got)
		}
	}
	for _, label := range []string{locales.MsgRenameEllipsis(), locales.MoveToTrash()} {
		if slices.Contains(got, label) {
			t.Errorf("workspace root menu offers %q: %q", label, got)
		}
	}
}

// The keys the project tree's menu shows work on the row chosen, and
// Escape leaves the tree for the document.
func TestProjectTreeKeysActOnChosenRow(t *testing.T) {
	root := writeTree(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	h := newHarness(t, root)
	h.open("a.txt")
	h.a.sidebarOff.Set(true)
	h.tt.Frame()

	focus := commandByID(t, "files.focus")
	h.tt.Key(focus.shortcutMods, focus.shortcutKey)
	h.tt.Frame()
	if h.a.sidebarOff.Get() || h.a.navigator.Get() != navFiles || !h.tt.Focused(locales.Files()) {
		t.Fatalf("focus project navigator: sidebarOff=%v navigator=%d focused=%v", h.a.sidebarOff.Get(), h.a.navigator.Get(), h.tt.Focused(locales.Files()))
	}
	h.tt.Key(0, ui.KeyDown)
	h.tt.Frame()
	sel := h.a.filter.selected.Peek()
	if sel == "" || isPlaceholder(sel) {
		t.Fatalf("Down chose %q in the tree", sel)
	}

	rename := func(key ui.Key, mods ui.Modifiers) {
		t.Helper()
		h.tt.Key(mods, key)
		h.tt.Frame()
		if h.a.renameEntry == nil || h.a.renameEntry.path != sel {
			t.Fatalf("key %v renamed %v, want %q", key, h.a.renameEntry, sel)
		}
		h.a.endRename()
		h.tt.Frame()
	}
	if runtime.GOOS == "darwin" {
		rename(ui.KeyEnter, 0)
	}
	rename(ui.KeyF2, 0)

	if runtime.GOOS == "darwin" {
		previewed := ""
		h.host.preview = func(path string) error { previewed = path; return nil }
		h.tt.Key(0, ui.KeySpace)
		h.tt.Frame()
		if previewed != sel {
			t.Fatalf("Space previewed %q, want %q", previewed, sel)
		}
	}

	trashMods, trashKey := trashShortcut()
	h.tt.Key(trashMods, trashKey)
	h.tt.Frame()
	if q := h.a.deleteConfirm.Get(); q == nil {
		t.Fatal("the trash shortcut did not ask to move the row to Trash")
	}
	h.a.deleteConfirm.Set(nil)
	h.tt.Frame()

	// The copies the menu shows as keys write the row's path, its path in
	// the workspace and its name.
	for _, c := range []struct {
		id   string
		want string
	}{
		{"files.copyPath", sel},
		{"files.copyRelativePath", h.a.workspacePath(sel)},
	} {
		cmd := commandByID(t, c.id)
		h.tt.Key(cmd.shortcutMods, cmd.shortcutKey)
		h.tt.Frame()
		if got := h.tt.Clipboard(); got != c.want {
			t.Fatalf("%s copied %q, want %q", c.id, got, c.want)
		}
	}
	commandByID(t, "files.copyFileName").run(h.a)
	if got := h.tt.Clipboard(); got != filepath.Base(sel) {
		t.Fatalf("files.copyFileName copied %q, want %q", got, filepath.Base(sel))
	}

	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if st := h.a.activeEditor(); st == nil || !st.Focused() {
		t.Fatal("Escape in the tree did not return the keyboard to the document")
	}
}

// The navigators have keys of their own: the project tree, Git, Outline
// and Bookmarks each come to the front from anywhere in the window.
func TestNavigatorSwitchingShortcuts(t *testing.T) {
	h := newHarness(t, gitRepo(t, map[string]string{"a.txt": "a\n"}))
	h.open("a.txt")
	h.tt.Frame()
	for _, c := range []struct {
		id        string
		navigator int
	}{
		{"outline.show", navOutline},
		{"bookmarks.show", navBookmarks},
		{"git.show", navGit},
		{"files.focus", navFiles},
	} {
		cmd := commandByID(t, c.id)
		if cmd.shortcutKey == 0 {
			t.Fatalf("%s has no shortcut", c.id)
		}
		h.tt.Key(cmd.shortcutMods, cmd.shortcutKey)
		h.tt.Frame()
		if h.a.navigator.Get() != c.navigator {
			t.Fatalf("%s chose navigator %d, want %d", c.id, h.a.navigator.Get(), c.navigator)
		}
	}
}

func TestProjectNavigatorFilterBarStaysAtFooterWhenEmpty(t *testing.T) {
	h := newHarness(t, t.TempDir())
	h.tt.Resize(900, 600)
	h.tt.Frame()

	if !h.tt.HasText(locales.MsgThisFolderIsEmpty()) {
		t.Fatalf("expected empty folder state, got %v", h.tt.Texts())
	}
	bounds, ok := h.tt.Find(commandLabel("files.filter"))
	if !ok {
		t.Fatalf("project filter search field not found: %v", h.tt.AccessAll())
	}
	bottom := bounds.Y + bounds.H
	if bottom < 560 {
		t.Fatalf("project filter bar floated away from footer when folder is empty: bounds=%+v (window height 600)", bounds)
	}
}
