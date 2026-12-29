package app

import (
	"image"
	"image/color"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/internal/config"
	"see/internal/theme"
	"see/locales"
)

func enableTerminalPanelBeta(h *harness) {
	if h.a.cfg.SetBetaEnabled(config.BetaTerminalPanel, true) {
		h.a.betaSettingChanged(config.BetaTerminalPanel)
	}
}

func (h *harness) setTerminalPanel(panel termPanel) {
	panel.layoutRev = h.a.term.layoutRev
	h.a.term = panel
	h.a.term.refreshContent()
}

func termTabsHarness(t *testing.T) (*harness, *termTab, *termTab) {
	t.Helper()
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text"}))
	enableTerminalPanelBeta(h)
	h.open("a.txt")
	p1 := &termPane{id: 1, title: "zsh"}
	p2 := &termPane{id: 2, title: "zsh"}
	t1 := &termTab{id: 1, root: &termNode{id: 1, pane: p1}, active: p1}
	t2 := &termTab{id: 2, name: "build server", root: &termNode{id: 2, pane: p2}, active: p2}
	h.a.term.tabs, h.a.term.active, h.a.term.focus = []*termTab{t1, t2}, t1, p1
	h.a.term.setLayout(true, false, panelTerminal)
	return h, t1, t2
}

// The terminals are tabs of their own, in the row under the views, and
// a click shows one.
func TestTerminalTabsBarSelectsTabs(t *testing.T) {
	h, t1, t2 := termTabsHarness(t)
	h.tt.Frame()
	if !h.tt.HasText("build server") {
		t.Fatalf("terminal tab missing: %v", h.tt.Texts())
	}
	if err := h.tt.Click("build server"); err != nil {
		t.Fatal(err)
	}
	if h.a.term.active != t2 || h.a.term.focus != t2.active || h.a.term.focusSig.Get() != t2.active {
		t.Fatalf("click selected tab %p focus %p signal %p", h.a.term.active, h.a.term.focus, h.a.term.focusSig.Get())
	}
	_ = t1
}

// The tabs bar paints colors().TabBar, a theme color that resolves as it
// paints: a window appearance change recolors the bar the panel built
// once, with no rebuild of the bar's view.
func TestTerminalTabsBarFollowsAppearance(t *testing.T) {
	h, _, _ := termTabsHarness(t)
	h.tt.SetDark(false)
	h.tt.Frame()
	tab, ok := h.tt.Find("zsh")
	if !ok {
		t.Fatalf("terminal tab missing: %v", h.tt.Texts())
	}
	// The bar is termBarH tall around its termTabH tabs, so the band just
	// above a tab shows the bar's own color alone.
	at := image.Pt(int(tab.X+tab.W/2), int(tab.Y+tab.H/2)-termBarH/2+1)
	for _, dark := range []bool{false, true} {
		h.tt.SetDark(dark)
		h.tt.Frame()
		want := theme.For(dark).TabBar
		got := h.tt.Image().RGBAAt(at.X, at.Y)
		if got.R != want.R || got.G != want.G || got.B != want.B {
			t.Errorf("tabs bar at %v painted %v with dark=%v, want rgb(%d,%d,%d)", at, got, dark, want.R, want.G, want.B)
		}
	}
}

func TestTerminalTabLongTitleStaysInTab(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text"}))
	enableTerminalPanelBeta(h)
	h.open("a.txt")
	long := "devin: [Image #1: CleanShot 2026-12-08 at 22.20.00@2x.png, with a much longer suffix]"
	p := &termPane{id: 1, title: long}
	tab := &termTab{id: 1, root: &termNode{id: 1, pane: p}, active: p}
	h.setTerminalPanel(termPanel{open: true, view: panelTerminal, tabs: []*termTab{tab}, active: tab, focus: p})
	h.tt.Frame()

	name, detail := h.a.termTabLabel(tab)
	tabRect, ok := h.tt.Find(name + " " + detail)
	if !ok {
		t.Fatalf("terminal tab missing: %v", h.tt.Texts())
	}
	textRect, ok := h.tt.Find(name)
	if !ok {
		t.Fatalf("terminal tab title missing: %v", h.tt.Texts())
	}
	if textRect.X+textRect.W > tabRect.X+tabRect.W+0.5 {
		t.Fatalf("terminal tab title overflows: text %v, tab %v", textRect, tabRect)
	}
}

func TestTerminalTabDragBackwardReordersAfterTheBuild(t *testing.T) {
	h, t1, t2 := termTabsHarness(t)
	p3 := &termPane{id: 3, title: "zsh"}
	t3 := &termTab{id: 3, name: "gamma", root: &termNode{id: 3, pane: p3}, active: p3}
	t1.name, t2.name = "alpha", "beta"
	h.a.term.tabs = append(h.a.term.tabs, t3)
	h.a.term.refreshContent()
	h.tt.Frame()

	source, ok := h.tt.Find("gamma")
	if !ok {
		t.Fatalf("dragged terminal tab missing: %v", h.tt.Texts())
	}
	target, ok := h.tt.Find("alpha")
	if !ok {
		t.Fatalf("target terminal tab missing: %v", h.tt.Texts())
	}
	h.tt.Press(ui.Point{X: source.X + source.W/2, Y: source.Y + source.H/2}, 0)
	h.tt.MoveTo(ui.Point{X: target.X + target.W/2, Y: target.Y + target.H/2})
	h.tt.Release(ui.Point{X: target.X + target.W/2, Y: target.Y + target.H/2})
	h.tt.Frame()

	want := []*termTab{t3, t1, t2}
	for i, tab := range want {
		if h.a.term.tabs[i] != tab {
			t.Fatalf("terminal tabs after drag: %v", h.a.term.tabs)
		}
	}
}

func TestMoveAndCloseOtherTermTabs(t *testing.T) {
	h, t1, t2 := termTabsHarness(t)
	h.a.moveTermTab(t2, 0)
	if h.a.term.tabs[0] != t2 || h.a.term.tabs[1] != t1 {
		t.Fatalf("move made %v", h.a.term.tabs)
	}
	h.a.closeOtherTermTabs(t2)
	if len(h.a.term.tabs) != 1 || h.a.term.tabs[0] != t2 {
		t.Fatalf("close others kept %v", h.a.term.tabs)
	}
	h.a.closeTermTab(t2)
	if len(h.a.term.tabs) != 0 || h.a.term.open {
		t.Fatalf("closing the last tab kept the panel: %+v", h.a.term)
	}
}

func TestRenameTermTab(t *testing.T) {
	h, t1, _ := termTabsHarness(t)
	h.a.startTermRename(t1)
	h.a.term.rename = "  logs  "
	h.a.finishTermRename(true)
	if t1.name != "logs" {
		t.Fatalf("rename kept %q", t1.name)
	}
	h.a.startTermRename(t1)
	h.a.term.rename = "gone"
	h.a.finishTermRename(false)
	if t1.name != "logs" {
		t.Fatalf("escape kept %q", t1.name)
	}
}

func TestTerminalPanelBetaGateSwitchesLegacyAndRebuiltUI(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text"}))
	h.open("a.txt")
	p := &termPane{id: 1, title: "zsh"}
	tab := &termTab{id: 1, name: "main", root: &termNode{id: 1, pane: p}, active: p}
	h.setTerminalPanel(termPanel{open: true, view: panelTerminal, tabs: []*termTab{tab}, active: tab, focus: p})
	h.tt.Frame()
	if _, ok := h.tt.AccessByRole(ui.RoleButton, locales.MsgKillTerminal()); !ok {
		t.Fatalf("legacy panel missing its right-strip actions: %v", h.tt.AccessAll())
	}
	if h.tt.HasText("main") {
		t.Fatal("legacy panel showed the experimental terminal tab strip")
	}

	enableTerminalPanelBeta(h)
	h.tt.Frame()
	if !h.tt.HasText("main") {
		t.Fatalf("beta panel missing its terminal tab: %v", h.tt.Texts())
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, locales.MsgKillTerminal()); ok {
		t.Fatal("beta panel kept the legacy right-strip actions")
	}
}

func TestTerminalPanelShortcutsActOnTheTerminal(t *testing.T) {
	for _, tc := range []struct {
		name string
		beta bool
	}{
		{"legacy", false},
		{"beta", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text"}))
			d := h.open("a.txt")
			if tc.beta {
				enableTerminalPanelBeta(h)
			}
			p := &termPane{id: 1, title: "zsh"}
			tab := &termTab{id: 1, root: &termNode{id: 1, pane: p}, active: p}
			h.setTerminalPanel(termPanel{open: true, view: panelTerminal, tabs: []*termTab{tab}, active: tab, focus: p})
			h.tt.Frame()
			if err := h.tt.Focus(locales.MsgHideThePanel()); err != nil {
				t.Fatal(err)
			}
			h.tt.Key(ui.Cmd, ui.KeyW)
			if len(h.a.term.tabs) != 0 || h.a.term.open {
				t.Fatalf("Cmd+W did not close the terminal pane: %+v", h.a.term)
			}
			if h.a.focus == nil || h.a.focus.active != d.path {
				t.Fatal("Cmd+W in the terminal closed the editor")
			}
		})
	}
}

// In a focused terminal Cmd+Shift+W closes the terminal tab, not the
// workspace window.
func TestTerminalShiftCmdWClosesTabNotWindow(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text"}))
	d := h.open("a.txt")
	p := &termPane{id: 1, title: "zsh"}
	tab := &termTab{id: 1, root: &termNode{id: 1, pane: p}, active: p}
	h.setTerminalPanel(termPanel{open: true, view: panelTerminal, tabs: []*termTab{tab}, active: tab, focus: p})
	h.tt.Frame()
	if err := h.tt.Focus(locales.MsgHideThePanel()); err != nil {
		t.Fatal(err)
	}
	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyW)
	if len(h.a.term.tabs) != 0 {
		t.Fatalf("Cmd+Shift+W in the terminal left %d tabs", len(h.a.term.tabs))
	}
	if h.host.closed != 0 {
		t.Fatalf("Cmd+Shift+W in the terminal closed the window %d times", h.host.closed)
	}
	if h.a.focus == nil || h.a.focus.active != d.path {
		t.Fatal("Cmd+Shift+W in the terminal closed the editor")
	}
}

func TestEditorShortcutsReturnAfterTerminalFocus(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text"}))
	h.open("a.txt")
	p := &termPane{id: 1, title: "zsh"}
	tab := &termTab{id: 1, root: &termNode{id: 1, pane: p}, active: p}
	h.setTerminalPanel(termPanel{open: true, view: panelTerminal, tabs: []*termTab{tab}, active: tab, focus: p})
	h.tt.Frame()
	if err := h.tt.Focus(locales.MsgHideThePanel()); err != nil {
		t.Fatal(err)
	}
	if !h.a.terminalFocused() {
		t.Fatal("the panel did not have the keyboard")
	}
	h.a.requestGroupFocus(h.a.focus)
	h.tt.Frame()
	if h.a.terminalFocused() {
		t.Fatal("the terminal kept the keyboard after the editor took it")
	}
	h.tt.Key(ui.Cmd, ui.KeyW)
	if h.a.focus.active != "" {
		t.Fatalf("Cmd+W in the editor left %q open", h.a.focus.active)
	}
	if !h.a.term.open {
		t.Fatal("Cmd+W in the editor closed the terminal panel")
	}
}

// A tab with one terminal does not repeat the tab in a pane header;
// headers are for choosing among splits.
func TestSingleTerminalPaneHasNoRepeatedHeader(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text"}))
	h.open("a.txt")
	p := &termPane{id: 1, title: "zsh"}
	tab := &termTab{id: 1, name: "main", root: &termNode{id: 1, pane: p}, active: p}
	h.setTerminalPanel(termPanel{open: true, view: panelTerminal, tabs: []*termTab{tab}, active: tab, focus: p})
	enableTerminalPanelBeta(h)
	h.tt.Frame()
	if !h.tt.HasText("main") {
		t.Fatalf("terminal tab missing: %v", h.tt.Texts())
	}
	if h.tt.HasText("zsh") {
		t.Fatalf("single pane repeated its header: %v", h.tt.Texts())
	}
}

func TestZoomTermPaneToggles(t *testing.T) {
	h, t1, _ := termTabsHarness(t)
	h.a.toggleTermZoom()
	if t1.zoom != t1.active || h.a.term.focusSig.Get() != t1.zoom {
		t.Fatalf("zoom %p want %p", t1.zoom, t1.active)
	}
	h.a.toggleTermZoom()
	if t1.zoom != nil || h.a.term.focusSig.Get() != t1.active {
		t.Fatalf("unzoom kept %p, focus signal %p", t1.zoom, h.a.term.focusSig.Get())
	}
}

// The outline of a split pane follows the terminal that has the
// keyboard, not whichever pane was active when the cards were built,
// and clicking a pane's header moves the keyboard there.
func TestSplitPaneFocusMovesOutline(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text"}))
	h.open("a.txt")
	enableTerminalPanelBeta(h)
	left := &termPane{id: 1, title: "vim"}
	right := &termPane{id: 2, title: "node"}
	root := &termNode{id: 1, first: &termNode{id: 1, pane: left}, second: &termNode{id: 2, pane: right}, ratio: 50}
	tab := &termTab{id: 1, name: "main", root: root, active: right}
	focusSig := ui.NewSignal[*termPane](right)
	h.setTerminalPanel(termPanel{open: true, view: panelTerminal, tabs: []*termTab{tab}, active: tab, focus: right, focusSig: focusSig})
	h.tt.Frame()

	vimRect, ok := h.tt.Find("vim")
	if !ok {
		t.Fatalf("left pane header missing: %v", h.tt.Texts())
	}
	nodeRect, ok := h.tt.Find("node")
	if !ok {
		t.Fatalf("right pane header missing: %v", h.tt.Texts())
	}
	rightFocused := h.tt.Image()
	mid := int((vimRect.X + nodeRect.X + nodeRect.W) / 2)
	y0 := int(vimRect.Y) - 12
	y1 := int(vimRect.Y+vimRect.H) + 12

	focusSig.Set(left)
	h.tt.Frame()
	leftFocused := h.tt.Image()
	if n := changedPixels(rightFocused, leftFocused, 0, y0, mid, y1); n == 0 {
		t.Fatal("left pane outline stayed unfocused after its terminal took the keyboard")
	}
	if n := changedPixels(rightFocused, leftFocused, mid, y0, rightFocused.Bounds().Dx(), y1); n == 0 {
		t.Fatal("right pane outline stayed focused after its terminal lost the keyboard")
	}

	if err := h.tt.Click("node"); err != nil {
		t.Fatal(err)
	}
	if focusSig.Get() != right || tab.active != right {
		t.Fatalf("header click left focus %p active %p, want right pane %p", focusSig.Get(), tab.active, right)
	}
	afterClick := h.tt.Image()
	if n := changedPixels(leftFocused, afterClick, 0, y0, mid, y1); n == 0 {
		t.Fatal("left pane outline stayed focused after the right header was clicked")
	}
	if n := changedPixels(leftFocused, afterClick, mid, y0, afterClick.Bounds().Dx(), y1); n == 0 {
		t.Fatal("right pane outline did not light after its header was clicked")
	}
}

func changedPixels(a, b *image.RGBA, x0, y0, x1, y1 int) int {
	n := 0
	for y := max(y0, 0); y < min(y1, b.Bounds().Dy()); y++ {
		for x := max(x0, 0); x < min(x1, b.Bounds().Dx()); x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				n++
			}
		}
	}
	return n
}

// A zoomed pane says how many panes it hides, and the chip brings them
// back: the header's button alone was easy to miss.
func TestZoomedPaneShowsHiddenPanesChip(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text"}))
	h.open("a.txt")
	a := &termPane{id: 1, title: "zsh"}
	b := &termPane{id: 2, title: "zsh"}
	root := &termNode{id: 1, first: &termNode{id: 1, pane: a}, second: &termNode{id: 2, pane: b}, ratio: 50}
	tab := &termTab{id: 1, root: root, active: b, zoom: b}
	h.setTerminalPanel(termPanel{open: true, view: panelTerminal, maximized: true, tabs: []*termTab{tab}, active: tab, focus: b})
	enableTerminalPanelBeta(h)
	h.tt.Frame()
	if !h.tt.HasText(locales.MsgTerminalPanesHidden("1")) {
		t.Fatalf("hidden panes chip missing: %v", h.tt.Texts())
	}
	if err := h.tt.Click(locales.MsgTerminalPanesHidden("1")); err != nil {
		t.Fatal(err)
	}
	if tab.zoom != nil {
		t.Fatalf("chip kept the zoom %p", tab.zoom)
	}
}

// hasAttentionColorLeftOf reports whether the light-theme attention dot
// fills a pixel just left of r.
func hasAttentionColorLeftOf(h *harness, r ui.Rect) bool {
	want := color.RGBA{R: 0xf5, G: 0x9e, B: 0x0b, A: 0xff}
	img := h.tt.Image()
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X) - 24; x < int(r.X); x++ {
			if x < 0 || y < 0 || x >= img.Bounds().Dx() || y >= img.Bounds().Dy() {
				continue
			}
			if img.RGBAAt(x, y) == want {
				return true
			}
		}
	}
	return false
}

// findAttentionDot reports whether the light-theme attention dot sits
// between the prompt icon and the title, a few pixels left of where the
// title starts.
func findAttentionDot(t *testing.T, h *harness, text string) bool {
	t.Helper()
	title, ok := h.tt.Find(text)
	if !ok {
		t.Fatalf("%q not drawn: %v", text, h.tt.Texts())
	}
	return hasAttentionColorLeftOf(h, title)
}

// A pane whose program asked for the user keeps a dot in the legacy
// panel too: the tab strip's dot alone left the default panel silent.
func TestLegacyTerminalRowShowsAttention(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text"}))
	h.open("a.txt")
	p := &termPane{id: 1, title: "agent", attention: true}
	tab := &termTab{id: 1, root: &termNode{id: 1, pane: p}, active: p}
	h.setTerminalPanel(termPanel{open: true, view: panelTerminal, tabs: []*termTab{tab}, active: tab})
	h.tt.Frame()

	if !findAttentionDot(t, h, "agent") {
		t.Fatal("no attention dot in the legacy row")
	}
}

// The switch governs desktop notifications, not the pane's own state: a
// bell still leaves its dot while "Notify waiting" is off. An unfocused
// window stays quiet, while a focused one still gets its toast.
func TestAttentionDotIgnoresNotifySwitch(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text"}))
	h.a.cfg.NotifyWaiting = false
	h.open("a.txt")
	p := &termPane{id: 1, title: "agent", attention: true}
	tab := &termTab{id: 1, root: &termNode{id: 1, pane: p}, active: p}
	h.setTerminalPanel(termPanel{open: true, view: panelTerminal, tabs: []*termTab{tab}, active: tab})
	h.tt.Frame()

	if !findAttentionDot(t, h, "agent") {
		t.Fatal("the switch off hid the pane's attention dot")
	}
	h.host.focused = false
	h.a.notifyTerminal("agent", "needs you")
	if len(notifySent) != 0 || len(h.feedback) != 0 {
		t.Fatalf("the switch off still spoke: sent=%+v feedback=%v", notifySent, h.feedbackTexts())
	}
	h.host.focused = true
	h.a.notifyTerminal("agent", "needs you")
	if len(notifySent) != 0 || !h.hasFeedback("agent — needs you") {
		t.Fatalf("the switch off silenced a focused bell: sent=%+v feedback=%v", notifySent, h.feedbackTexts())
	}
}

// A pane the user closed ignores callbacks queued before the close: its
// shell's bell must not revive it with a badge or a notification.
func TestClosedPaneIgnoresLateTerminalEvents(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text"}))
	h.a.cfg.NotifyWaiting = true
	h.host.focused = true
	p := &termPane{id: 1, title: "agent"}
	tab := &termTab{id: 1, root: &termNode{id: 1, pane: p}, active: p}
	h.a.term = termPanel{open: true, view: panelTerminal, tabs: []*termTab{tab}, active: tab}
	h.a.closePane(p)
	if !p.closed || len(h.a.term.tabs) != 0 {
		t.Fatalf("close did not take: closed=%v tabs=%d", p.closed, len(h.a.term.tabs))
	}

	h.a.terminalEvent(p, "agent", "needs you")
	if p.attention || len(h.feedback) != 0 || len(notifySent) != 0 {
		t.Fatalf("late event revived the pane: attention=%v feedback=%v sent=%+v", p.attention, h.feedbackTexts(), notifySent)
	}

	// A live pane still reports.
	live := &termPane{id: 2, title: "agent"}
	liveTab := &termTab{id: 2, root: &termNode{id: 2, pane: live}, active: live}
	h.a.term.tabs, h.a.term.active = []*termTab{liveTab}, liveTab
	h.a.terminalEvent(live, "agent", "needs you")
	if !live.attention || !h.hasFeedback("agent — needs you") {
		t.Fatalf("live pane stayed quiet: attention=%v feedback=%v", live.attention, h.feedbackTexts())
	}
}

// Two panes that say the same thing get two toasts; the same pane
// repeating itself refreshes one. The toast id carries the pane, not the
// text.
func TestTerminalToastsKeepAPaneIdentity(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text"}))
	h.a.cfg.NotifyWaiting = true
	h.host.focused = true
	p1 := &termPane{id: 1, title: "agent"}
	p2 := &termPane{id: 2, title: "agent"}
	h.a.terminalEvent(p1, "agent", "needs you")
	h.a.terminalEvent(p2, "agent", "needs you")
	h.a.terminalEvent(p1, "agent", "needs you")

	ev := h.a.feedback.events
	if len(ev) != 3 {
		t.Fatalf("events = %d, want 3", len(ev))
	}
	if ev[0].id != "terminal:1" || ev[1].id != "terminal:2" {
		t.Fatalf("pane ids = %q, %q", ev[0].id, ev[1].id)
	}
	if ev[2].id != ev[0].id {
		t.Fatalf("same pane changed id: %q -> %q", ev[0].id, ev[2].id)
	}
	if ev[0].msg != "agent — needs you" || ev[1].msg != ev[0].msg {
		t.Fatalf("messages = %q, %q", ev[0].msg, ev[1].msg)
	}

	// Ordinary feedback keeps its text as the toast id, so it still
	// refreshes rather than stacks.
	h.a.flash("Saved")
	if last := h.a.feedback.events[len(h.a.feedback.events)-1]; last.id != "Saved" {
		t.Fatalf("flash id = %q, want its text", last.id)
	}
}

// A program waiting for the user keeps its dot when the pointer hovers
// the tab: the close button joins the dot instead of replacing it.
func TestTabAttentionDotSurvivesHover(t *testing.T) {
	h, t1, _ := termTabsHarness(t)
	t1.active.attention = true
	h.tt.Frame()

	title, ok := h.tt.Find("zsh")
	if !ok {
		t.Fatalf("tab label missing: %v", h.tt.Texts())
	}
	h.tt.MoveTo(ui.Point{X: title.X + title.W/2, Y: title.Y + title.H/2})
	h.tt.Frame()

	closeRect, ok := h.tt.Find(locales.MsgCloseTab())
	if !ok {
		t.Fatalf("hover showed no close button: %v", h.tt.Texts())
	}
	if !hasAttentionColorLeftOf(h, closeRect) {
		t.Fatal("hover replaced the attention dot with the close button")
	}
}

func termPaneResizeHarness(t *testing.T, beta, vertical bool) (*harness, *termNode) {
	t.Helper()
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text"}))
	h.open("a.txt")
	if beta {
		enableTerminalPanelBeta(h)
	}
	left := &termPane{id: 1, title: "left"}
	right := &termPane{id: 2, title: "right"}
	root := &termNode{
		id:       1,
		first:    &termNode{id: 1, pane: left},
		second:   &termNode{id: 2, pane: right},
		vertical: vertical,
		ratio:    50,
	}
	tab := &termTab{id: 1, name: "main", root: root, active: left}
	h.setTerminalPanel(termPanel{open: true, view: panelTerminal, maximized: true, tabs: []*termTab{tab}, active: tab, focus: left})
	h.tt.Frame()
	return h, root
}

func termPaneSplitter(t *testing.T, h *harness, vertical bool) ui.AccessInfo {
	t.Helper()
	var found []ui.AccessInfo
	for _, a := range h.tt.AccessAll() {
		if a.Role != ui.RoleSplitter || a.Name != locales.MsgResizePanes() {
			continue
		}
		if (vertical && a.Bounds.H == termDividerHit) || (!vertical && a.Bounds.W == termDividerHit) {
			found = append(found, a)
		}
	}
	if len(found) != 1 {
		t.Fatalf("wanted one %v pane divider, got %d: %+v", vertical, len(found), found)
	}
	return found[0]
}

func TestTermPaneDividerDragResizesPanes(t *testing.T) {
	cases := []struct {
		name           string
		beta, vertical bool
	}{
		{"cards across", true, false},
		{"cards down", true, true},
		{"legacy across", false, false},
		{"legacy down", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, root := termPaneResizeHarness(t, tc.beta, tc.vertical)
			div := termPaneSplitter(t, h, tc.vertical)
			start := div.Bounds.Center()
			end := ui.Point{X: start.X + 100, Y: start.Y}
			if tc.vertical {
				end = ui.Point{X: start.X, Y: start.Y + 100}
			}
			var beforeHeader ui.Rect
			if tc.beta {
				var ok bool
				beforeHeader, ok = h.tt.Find("right")
				if !ok {
					t.Fatalf("right pane header missing: %v", h.tt.Texts())
				}
			}
			h.tt.Drag(start, end)
			if root.ratio < 58 || root.ratio > 85 {
				t.Fatalf("ratio after dragging 100px = %v, want a moderate increase from 50", root.ratio)
			}
			after := termPaneSplitter(t, h, tc.vertical)
			moved := after.Bounds.X - div.Bounds.X
			if tc.vertical {
				moved = after.Bounds.Y - div.Bounds.Y
			}
			if moved < 98 || moved > 102 {
				t.Fatalf("divider moved %v along its axis, want 100", moved)
			}
			if tc.beta {
				header, ok := h.tt.Find("right")
				if !ok {
					t.Fatalf("right pane header missing after drag: %v", h.tt.Texts())
				}
				shift := header.X - beforeHeader.X
				if tc.vertical {
					shift = header.Y - beforeHeader.Y
				}
				if shift < 98 || shift > 102 {
					t.Fatalf("right pane shifted %v along the split axis, want 100", shift)
				}
			}
		})
	}
}

func TestTermPaneDividerDoubleClickResets(t *testing.T) {
	h, root := termPaneResizeHarness(t, true, false)
	div := termPaneSplitter(t, h, false)
	before, ok := h.tt.Find("right")
	if !ok {
		t.Fatalf("right pane header missing: %v", h.tt.Texts())
	}
	start := div.Bounds.Center()
	h.tt.Drag(start, ui.Point{X: start.X + 120, Y: start.Y})
	if root.ratio <= 55 {
		t.Fatalf("drag left ratio at %v", root.ratio)
	}
	dragged := termPaneSplitter(t, h, false)
	h.tt.ClickCount(dragged.Bounds.Center(), 2)
	if root.ratio != 50 {
		t.Fatalf("double click left ratio at %v, want 50", root.ratio)
	}
	reset := termPaneSplitter(t, h, false)
	if moved := reset.Bounds.X - div.Bounds.X; moved < -1 || moved > 1 {
		t.Fatalf("double click left divider %v away from its half position", moved)
	}
	after, ok := h.tt.Find("right")
	if !ok {
		t.Fatalf("right pane header missing after reset: %v", h.tt.Texts())
	}
	if moved := after.X - before.X; moved < -1 || moved > 1 {
		t.Fatalf("double click left right header %v away from its half position", moved)
	}
}

func TestTermPaneDividerDragPersistsRatio(t *testing.T) {
	h, root := termPaneResizeHarness(t, true, false)
	h.a.cfg.SetPath(filepath.Join(t.TempDir(), "config.json"))
	h.a.saveConfig()
	div := termPaneSplitter(t, h, false)
	start := div.Bounds.Center()
	h.tt.Drag(start, ui.Point{X: start.X + 120, Y: start.Y})
	dragged := root.ratio
	if dragged <= 55 {
		t.Fatalf("drag left ratio at %v", dragged)
	}
	if h.a.saveTimer == nil {
		t.Fatal("dragging a pane divider did not schedule a config save")
	}
	h.a.saveConfig()
	loaded := config.Load(h.a.cfg.Path())
	ws := loaded.Workspaces[h.a.root]
	if len(ws.Terminals) != 1 || ws.Terminals[0].Root == nil {
		t.Fatalf("saved terminal layout missing: %+v", ws.Terminals)
	}
	saved := ws.Terminals[0].Root
	if diff := saved.Ratio - dragged; diff < -0.01 || diff > 0.01 {
		t.Fatalf("saved ratio = %v, dragged ratio = %v", saved.Ratio, dragged)
	}
	restored := restoreTermLayout(saved, []*termPane{{id: 1}, {id: 2}})
	if restored == nil || restored.ratio != saved.Ratio {
		t.Fatalf("restored split = %+v, want ratio %v", restored, saved.Ratio)
	}
}
