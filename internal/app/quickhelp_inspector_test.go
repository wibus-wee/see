package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"see/internal/config"
)

func TestInspectorFollowsCaret(t *testing.T) {
	h, d, offset := quickHelpHarness(t)
	h.a.setRightSidebarOpen(true)
	st := h.a.focus.eds[d.path]

	// Move the caret onto "helper" and let the debounce fire.
	st.GoTo(st.Buffer.Pos(offset))
	h.tt.Frame()

	// Wait for the inspector to show the hover content.
	deadline := time.After(5 * time.Second)
	for {
		h.tt.Frame()
		if h.tt.HasText("Returns the result.") {
			break
		}
		select {
		case fn := <-h.q:
			fn()
			h.ran++
		case <-time.After(10 * time.Millisecond):
		case <-deadline:
			t.Fatalf("inspector did not show documentation: texts=%q", h.tt.Texts())
		}
	}
	if !h.tt.HasText("Declaration") {
		t.Fatal("inspector did not show the declaration section")
	}
}

func TestInspectorPinHoldsSymbol(t *testing.T) {
	h, d, offset := quickHelpHarness(t)
	h.a.setRightSidebarOpen(true)
	st := h.a.focus.eds[d.path]

	st.GoTo(st.Buffer.Pos(offset))
	h.tt.Frame()
	waitForInspector(t, h, "Returns the result.")

	// Pin, then move the caret to another symbol on the same line; the
	// content should remain.
	h.a.pinInspector()
	st.GoTo(st.Buffer.Pos(strings.Index(d.buf.String(), "call")))
	h.tt.Frame()

	if !h.tt.HasText("Returns the result.") {
		t.Fatal("pinned inspector lost its documentation")
	}

	// Unpinning resumes following the caret; the next request lands after
	// the debounce, so pump until the content returns.
	h.a.pinInspector()
	h.tt.Frame()
	waitForInspector(t, h, "Returns the result.")
}

func TestInspectorKeepsContentWhileLoading(t *testing.T) {
	h, d, offset := quickHelpHarness(t)
	h.a.setRightSidebarOpen(true)
	st := h.a.focus.eds[d.path]

	st.GoTo(st.Buffer.Pos(offset))
	h.tt.Frame()
	waitForInspector(t, h, "Returns the result.")

	// Hold the next hover request; the old content should stay while the
	// new one is in flight.
	started, release := holdQuickHelpHover(h)
	st.GoTo(st.Buffer.Pos(strings.Index(d.buf.String(), "call")))
	h.tt.Frame()
	// Pump the queued debounce/post work until the request reaches the
	// held hover, with a deadline so a missed signal fails rather than hangs.
	waitForSignalOrTimeout(t, h, started, "the held hover request")

	if !h.tt.HasText("Returns the result.") {
		t.Fatal("inspector dropped content while a new request was in flight")
	}
	close(release)
	waitForInspector(t, h, "Returns the result.")
}

func TestInspectorWidthClamp(t *testing.T) {
	h := newHarness(t, "")
	h.a.rightSidebar.layout.Width = 0
	if got := h.a.rightSidebarW(); got != rightSidebarDefWidth {
		t.Fatalf("rightSidebarW with width 0 = %v, want %v", got, rightSidebarDefWidth)
	}
	h.a.rightSidebar.layout.Width = 50
	if got := h.a.rightSidebarW(); got != rightSidebarMinWidth {
		t.Fatalf("rightSidebarW below min = %v, want %v", got, rightSidebarMinWidth)
	}
	h.a.rightSidebar.layout.Width = 999
	if got := h.a.rightSidebarW(); got != rightSidebarMaxWidth {
		t.Fatalf("rightSidebarW above max = %v, want %v", got, rightSidebarMaxWidth)
	}
}

func TestInspectorFitsBesideSplitEditorsAndReferences(t *testing.T) {
	h := newHarness(t, writeTree(t, referencesFixture()))
	defer h.a.lsp.StopWait(5e9)
	d := h.open("a.go")
	h.a.splitActive(sideRight)
	findReferencesOf(t, h, d)
	h.a.pinReferences(h.a.choices)
	h.a.setRightSidebarOpen(true)

	for _, beta := range []bool{false, true} {
		h.a.cfg.SetBetaEnabled(config.BetaTerminalPanel, beta)
		const wide = 1280
		h.tt.Resize(wide, 600)
		wideTabs, ok := h.tt.Find(rightSidebarText("rightSidebarTabs"))
		if !ok || wideTabs.W <= 0 || wideTabs.X+wideTabs.W >= wide {
			t.Fatalf("beta panel=%v: Inspector tabs must fit at full width: %+v (found=%v)", beta, wideTabs, ok)
		}
		inset := wide - wideTabs.X - wideTabs.W
		for _, width := range []int{800, 680, 480} {
			h.tt.Resize(float32(width), 600)
			tabs, ok := h.tt.Find(rightSidebarText("rightSidebarTabs"))
			if !ok || tabs.W != wideTabs.W || tabs.X+tabs.W != float32(width)-inset {
				t.Errorf("beta panel=%v, width=%d: Inspector tabs must retain their width at the right edge: %+v (found=%v)", beta, width, tabs, ok)
			}
		}
	}
}

func TestInspectorToggle(t *testing.T) {
	h := newHarness(t, "")
	if h.a.rightSidebarOpen() {
		t.Fatal("inspector opened by default")
	}
	h.a.toggleRightSidebar()
	if !h.a.rightSidebarOpen() {
		t.Fatal("inspector did not open on toggle")
	}
	h.a.toggleRightSidebar()
	if h.a.rightSidebarOpen() {
		t.Fatal("inspector did not close on toggle")
	}
}

func TestRightSidebarShortcutTogglesIt(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text\n"}))
	h.open("a.txt")
	h.tt.Key(ui.Cmd|ui.Alt, ui.KeyB)
	if !h.a.rightSidebarOpen() {
		t.Fatal("Cmd+Alt+B did not open the right sidebar")
	}
	h.tt.Key(ui.Cmd|ui.Alt, ui.KeyB)
	if h.a.rightSidebarOpen() {
		t.Fatal("Cmd+Alt+B did not close the right sidebar")
	}
}

func TestInspectorStateIsPerWindowAndWorkspace(t *testing.T) {
	cfg := &config.Config{}
	leftRoot := t.TempDir()
	rightRoot := t.TempDir()
	left := newHarnessWithConfig(t, leftRoot, cfg).a
	right := newHarnessWithConfig(t, rightRoot, cfg).a

	left.toggleRightSidebar()
	left.setRightSidebarTab("history")
	left.rightSidebar.layout.Width = 350
	left.saveConfig()
	if !left.rightSidebarOpen() || right.rightSidebarOpen() || right.rightSidebarTab() != "quickhelp" || right.rightSidebarW() != rightSidebarDefWidth {
		t.Fatalf("left window changed right Inspector: left open=%v right open=%v tab=%q width=%v",
			left.rightSidebarOpen(), right.rightSidebarOpen(), right.rightSidebarTab(), right.rightSidebarW())
	}

	left.openWorkspace(rightRoot)
	if left.rightSidebarOpen() || left.rightSidebarTab() != "quickhelp" || left.rightSidebarW() != rightSidebarDefWidth {
		t.Fatalf("Inspector carried over to another workspace: open=%v tab=%q width=%v",
			left.rightSidebarOpen(), left.rightSidebarTab(), left.rightSidebarW())
	}
	left.openWorkspace(leftRoot)
	if !left.rightSidebarOpen() || left.rightSidebarTab() != "history" || left.rightSidebarW() != 350 {
		t.Fatalf("Inspector state not restored: open=%v tab=%q width=%v",
			left.rightSidebarOpen(), left.rightSidebarTab(), left.rightSidebarW())
	}
}

// waitForSignalOrTimeout pumps the harness's queued work until signal
// closes, as a debounced request that must reach the language server.
func waitForSignalOrTimeout(t *testing.T, h *harness, signal <-chan struct{}, what string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case <-signal:
			return
		case fn := <-h.q:
			fn()
			h.ran++
		case <-time.After(10 * time.Millisecond):
		case <-deadline:
			t.Fatalf("timed out waiting for %s: calls=%v", what, h.fc.calls())
		}
	}
}

func waitForInspector(t *testing.T, h *harness, text string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		h.tt.Frame()
		if h.tt.HasText(text) {
			return
		}
		select {
		case fn := <-h.q:
			fn()
			h.ran++
		case <-time.After(10 * time.Millisecond):
		case <-deadline:
			t.Fatalf("inspector did not show %q: calls=%v texts=%q", text, h.fc.calls(), h.tt.Texts())
		}
	}
}

// The File and History inspectors follow the focused file, and the History
// page stops loading once its commits arrive.
func TestInspectorFileAndHistoryFollowTheFocusedFile(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.go": "package a\n"})
	writeFile(t, root, "b.go", "package a\n\nfunc B() {}\n")
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-qm", "Add b")
	aText := "package a\n\nfunc A() { return 1 }\n"
	writeFile(t, root, "a.go", aText)
	gitRun(t, root, "commit", "-qam", "Change a")

	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	h.readGit()
	h.a.loadHistory(true)
	h.settle(func() bool { return !h.a.git.history.loading })
	h.open("a.go")
	h.a.setRightSidebarOpen(true)
	h.a.setRightSidebarTab("history")
	h.tt.Frame()
	h.settle(func() bool {
		return !h.a.rightSidebar.history.loading && len(h.a.rightSidebar.history.commits) > 0
	})
	h.tt.Frame()
	h.tt.Frame()
	if !h.tt.HasText("Change a") || !h.tt.HasText("first") {
		t.Fatalf("history of a.go missing: %q", h.tt.Texts())
	}

	h.open("b.go")
	h.tt.Frame()
	h.settle(func() bool {
		return h.a.rightSidebar.history.path == "b.go" && !h.a.rightSidebar.history.loading
	})
	h.tt.Frame()
	h.tt.Frame()
	if !h.tt.HasText("Add b") || h.tt.HasText("Change a") {
		t.Fatalf("history did not follow to b.go: %q", h.tt.Texts())
	}

	h.a.setRightSidebarTab("file")
	h.tt.Frame()
	h.tt.Frame()
	if !h.tt.HasText("23 bytes") || !h.tt.HasText("Go source") {
		t.Fatalf("file inspector did not show b.go: %q", h.tt.Texts())
	}
	h.open("a.go")
	h.tt.Frame()
	h.tt.Frame()
	if want := fmt.Sprintf("%d bytes", len(aText)); !h.tt.HasText(want) {
		t.Fatalf("file inspector did not follow to a.go (%s): %q", want, h.tt.Texts())
	}
}
