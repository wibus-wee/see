package app

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"see/internal/config"
)

func TestTermSessionCapturesTabsPanesAndPanel(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text"}))
	dir := filepath.Join(h.a.root, "sub")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p1 := &termPane{id: 1, title: "zsh"}
	p2 := &termPane{id: 2, title: "build"}
	p3 := &termPane{id: 3, title: "tests"}
	h.a.term = termPanel{
		open: true,
		view: panelTerminal,
		tabs: []*termTab{
			{id: 1, root: &termNode{id: 1, first: &termNode{id: 1, pane: p1}, second: &termNode{id: 2, pane: p2}, ratio: 50}, active: p2},
			{id: 3, root: &termNode{id: 3, pane: p3}, active: p3},
		},
		active: nil,
	}
	h.a.term.active = h.a.term.tabs[1]
	tabs, active, open := h.a.termSession()
	if !open || active != 1 || len(tabs) != 2 {
		t.Fatalf("open=%v active=%d tabs=%+v", open, active, tabs)
	}
	if len(tabs[0].Panes) != 2 || tabs[0].Active != 1 || tabs[0].Panes[0].Title != "zsh" || tabs[0].Panes[1].Title != "build" {
		t.Fatalf("first tab: %+v", tabs[0])
	}
	if tabs[1].Active != 0 || tabs[1].Panes[0].Title != "tests" {
		t.Fatalf("second tab: %+v", tabs[1])
	}
}

func TestTermSessionEmptyWhenNoTerminalsOrPanelNotTerminal(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text"}))
	tabs, active, open := h.a.termSession()
	if tabs != nil || active != 0 || open {
		t.Fatalf("empty panel kept %v %d %v", tabs, active, open)
	}
	h.a.term = termPanel{open: true, view: panelOutput}
	tabs, active, open = h.a.termSession()
	if tabs != nil || open {
		t.Fatalf("output view kept terminals %v %v", tabs, open)
	}
}

func TestTermDirFallsBackToWorkspaceRoot(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text"}))
	sub := filepath.Join(h.a.root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := h.a.termDir(sub); got != sub {
		t.Fatalf("existing dir: %q", got)
	}
	gone := filepath.Join(h.a.root, "gone")
	if got := h.a.termDir(gone); got != h.a.root {
		t.Fatalf("gone dir fell back to %q, want root", got)
	}
	outside := filepath.Dir(h.a.root)
	if got := h.a.termDir(outside); got != h.a.root {
		t.Fatalf("outside dir gave %q, want root", got)
	}
	if got := h.a.termDir(""); got != h.a.root {
		t.Fatalf("empty dir gave %q, want root", got)
	}
}

func TestOpenRestoredTerminalsWithoutRootDoesNothing(t *testing.T) {
	h := newHarness(t, "")
	s := config.Workspace{Terminals: []config.TermTab{{Panes: []config.TermPane{{Dir: "/tmp"}}}}, PanelOpen: true}
	h.a.openRestoredTerminals(s)
	if len(h.a.term.tabs) != 0 {
		t.Fatalf("restored terminals without a workspace: %+v", h.a.term.tabs)
	}
}

func TestSessionRoundTripKeepsTerminalLayout(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "text"}))
	h.open("a.txt")
	p := &termPane{id: 1, title: "work"}
	h.a.term = termPanel{open: true, view: panelTerminal, tabs: []*termTab{{id: 1, root: &termNode{id: 1, pane: p}, active: p}}}
	h.a.term.active = h.a.term.tabs[0]
	h.a.cfg.SetPath(filepath.Join(t.TempDir(), "config.json"))
	h.a.captureSession()
	s := h.a.cfg.Workspaces[h.a.root]
	if len(s.Terminals) != 1 || !s.PanelOpen || s.Terminals[0].Panes[0].Title != "work" {
		t.Fatalf("session kept %+v", s)
	}
	h.a.saveConfig()
	loaded := config.Load(h.a.cfg.Path())
	lw := loaded.Workspaces[h.a.root]
	if len(lw.Terminals) != 1 || !lw.PanelOpen || lw.Terminals[0].Panes[0].Title != "work" {
		t.Fatalf("reloaded session lost terminals: %+v", lw)
	}
}

func TestOpenRestoredTerminalsDisabledModuleSpawnsZeroShells(t *testing.T) {
	root := writeTree(t, map[string]string{"a.txt": "text"})

	// Case 1: Terminal module already disabled before openRestoredTerminals.
	disabled := false
	cfg := &config.Config{ConfirmClose: true, Modules: config.ModulesConfig{Terminal: &disabled}}
	h := newHarnessWithConfig(t, root, cfg)
	var loadCalls, spawnCalls atomic.Int32
	h.a.term.loadTerminal = func() error {
		loadCalls.Add(1)
		return nil
	}
	h.a.term.newTerminal = func(any) (terminalEmulator, error) {
		spawnCalls.Add(1)
		return &mockTermEmulator{dir: root}, nil
	}
	ws := config.Workspace{
		PanelOpen: true,
		Terminals: []config.TermTab{
			{Name: "dev", Panes: []config.TermPane{{Title: "zsh", Dir: root}}},
		},
	}
	h.a.openRestoredTerminals(ws)
	if loadCalls.Load() != 0 || spawnCalls.Load() != 0 || len(h.a.term.tabs) != 0 || h.a.term.open {
		t.Fatalf("disabled restore spawned shells: loads=%d spawns=%d tabs=%d open=%v",
			loadCalls.Load(), spawnCalls.Load(), len(h.a.term.tabs), h.a.term.open)
	}

	// Case 2: Terminal module disabled while async terminal library load is in flight.
	h2 := newHarness(t, root)
	loadStarted := make(chan struct{})
	releaseLoad := make(chan struct{})
	var spawnCalls2 atomic.Int32
	h2.a.term.loadTerminal = func() error {
		close(loadStarted)
		<-releaseLoad
		return nil
	}
	h2.a.term.newTerminal = func(any) (terminalEmulator, error) {
		spawnCalls2.Add(1)
		return &mockTermEmulator{dir: root}, nil
	}
	h2.a.openRestoredTerminals(ws)
	<-loadStarted
	prev := h2.a.cfg.Modules
	h2.a.cfg.Modules.Terminal = &disabled
	h2.a.applyModuleTogglesDiff(prev)
	close(releaseLoad)
	h2.settle(func() bool { return !h2.a.term.loading })
	if spawnCalls2.Load() != 0 || len(h2.a.term.tabs) != 0 || h2.a.term.open {
		t.Fatalf("mid-load disabled restore spawned shells: spawns=%d tabs=%d open=%v",
			spawnCalls2.Load(), len(h2.a.term.tabs), h2.a.term.open)
	}
}

func nestedTermLayout(depth, pane int) *config.TermLayout {
	n := &config.TermLayout{Leaf: true, Pane: pane}
	for range depth {
		n = &config.TermLayout{Ratio: 50, First: n}
	}
	return n
}

func TestRestoreTermLayoutDepthLimitAndDuplicatePrevention(t *testing.T) {
	panes := []*termPane{{id: 1}, {id: 2}}

	// Depth 32 is accepted; depth 33 is rejected.
	if got := restoreTermLayout(nestedTermLayout(32, 0), panes); got == nil || got.pane != panes[0] {
		t.Fatalf("depth 32 layout = %+v, want pane 0", got)
	}
	if got := restoreTermLayout(nestedTermLayout(33, 0), panes); got != nil {
		t.Fatalf("depth 33 layout = %+v, want nil", got)
	}

	// Duplicate pane indices do not alias one *termPane across multiple leaves.
	dup := &config.TermLayout{
		Ratio:  50,
		First:  &config.TermLayout{Leaf: true, Pane: 0},
		Second: &config.TermLayout{Leaf: true, Pane: 0},
	}
	gotDup := restoreTermLayout(dup, panes)
	if gotDup == nil || gotDup.pane != panes[0] {
		t.Fatalf("duplicate layout collapsed to %+v, want single leaf for pane 0", gotDup)
	}
	if list := (&termTab{root: gotDup}).panes(); len(list) != 1 || list[0] != panes[0] {
		t.Fatalf("duplicate layout panes = %+v, want [panes[0]]", list)
	}

	// Out-of-range pane indices are rejected.
	if got := restoreTermLayout(&config.TermLayout{Leaf: true, Pane: -1}, panes); got != nil {
		t.Fatalf("negative index = %+v, want nil", got)
	}
	if got := restoreTermLayout(&config.TermLayout{Leaf: true, Pane: 2}, panes); got != nil {
		t.Fatalf("out-of-range index = %+v, want nil", got)
	}
}

func TestOpenRestoredTerminalsPreValidatesLayoutWithZeroLeakedPTYs(t *testing.T) {
	root := writeTree(t, map[string]string{"a.txt": "text"})
	h := newHarness(t, root)

	var created []*mockTermEmulator
	h.a.term.loadTerminal = func() error { return nil }
	h.a.term.newTerminal = func(any) (terminalEmulator, error) {
		m := &mockTermEmulator{dir: root}
		created = append(created, m)
		return m, nil
	}

	ws := config.Workspace{
		PanelOpen: true,
		Terminals: []config.TermTab{
			{
				// Pane 1 is omitted from Root -> only panes 0 and 2 should spawn.
				Name: "partial",
				Panes: []config.TermPane{
					{Title: "p0", Dir: root},
					{Title: "omitted", Dir: root},
					{Title: "p2", Dir: root},
				},
				Root: &config.TermLayout{
					Ratio:  50,
					First:  &config.TermLayout{Leaf: true, Pane: 0},
					Second: &config.TermLayout{Leaf: true, Pane: 2},
				},
			},
			{
				// Duplicate pane 0 and omitted pane 1 -> only 1 PTY spawns, no aliasing.
				Name: "duplicate",
				Panes: []config.TermPane{
					{Title: "dup0", Dir: root},
					{Title: "unused", Dir: root},
				},
				Root: &config.TermLayout{
					Ratio:  50,
					First:  &config.TermLayout{Leaf: true, Pane: 0},
					Second: &config.TermLayout{Leaf: true, Pane: 0},
				},
			},
			{
				// Depth 33 branch for pane 1 is pruned; depth 1 branch for pane 0 survives.
				Name: "deep-partial",
				Panes: []config.TermPane{
					{Title: "shallow", Dir: root},
					{Title: "too-deep", Dir: root},
				},
				Root: &config.TermLayout{
					Ratio:  50,
					First:  &config.TermLayout{Leaf: true, Pane: 0},
					Second: nestedTermLayout(32, 1), // child is at depth 33 -> rejected
				},
			},
			{
				// Completely invalid root (only out-of-range / too-deep leaves) -> tab skipped, 0 PTYs.
				Name: "all-invalid",
				Panes: []config.TermPane{
					{Title: "never-spawned", Dir: root},
				},
				Root: nestedTermLayout(33, 0),
			},
		},
	}

	h.a.openRestoredTerminals(ws)
	h.settle(func() bool { return !h.a.term.loading && h.a.term.loaded })

	// Expected tabs: "partial" (2 panes), "duplicate" (1 pane), "deep-partial" (1 pane).
	// Total live PTYs spawned must equal total panes referenced by live tabs (4), zero leaked.
	if len(h.a.term.tabs) != 3 {
		t.Fatalf("restored %d tabs, want 3", len(h.a.term.tabs))
	}
	if len(created) != 4 {
		t.Fatalf("spawned %d PTYs, want 4 (no unreferenced/duplicate/too-deep PTYs)", len(created))
	}
	referenced := map[terminalEmulator]bool{}
	for _, tab := range h.a.term.tabs {
		for _, p := range tab.panes() {
			if referenced[p.term] {
				t.Fatalf("aliased emulator %p across multiple panes", p.term)
			}
			referenced[p.term] = true
		}
	}
	for i, m := range created {
		if !referenced[m] && !m.closed {
			t.Fatalf("leaked unreferenced live PTY at index %d", i)
		}
	}
	if panes := h.a.term.tabs[0].panes(); len(panes) != 2 || panes[0].title != "p0" || panes[1].title != "p2" {
		t.Fatalf("partial tab panes = %+v, want [p0, p2]", panes)
	}
	if panes := h.a.term.tabs[1].panes(); len(panes) != 1 || panes[0].title != "dup0" {
		t.Fatalf("duplicate tab panes = %+v, want [dup0]", panes)
	}
	if panes := h.a.term.tabs[2].panes(); len(panes) != 1 || panes[0].title != "shallow" {
		t.Fatalf("deep-partial tab panes = %+v, want [shallow]", panes)
	}
}
