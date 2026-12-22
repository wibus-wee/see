package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo"

	"see/internal/config"
)

func TestStartConfigWatchReloadsStateLive(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.Load(cfgPath)
	h := newHarnessWithConfig(t, root, cfg)
	t.Cleanup(func() {
		if h.a.configWatchCancel != nil {
			h.a.configWatchCancel()
		}
	})
	if h.a.workspaceTrusted() {
		t.Fatal("workspace should start untrusted")
	}

	watches := installControlledWatches(t)
	h.a.startConfigWatch()
	w := watches.waitStarts(t, filepath.Dir(cfgPath), 1)

	// Simulate a second --new-instance process updating Trusted and ApprovedRuns
	// in state.json while this process is running.
	peer := config.Load(cfgPath)
	peer.Trust(h.a.root)
	if peer.State().ApprovedRuns == nil {
		peer.State().ApprovedRuns = map[string]string{}
	}
	peer.State().ApprovedRuns["build"] = "sha256:peer-build"
	if err := peer.Save(); err != nil {
		t.Fatalf("peer Save: %v", err)
	}

	w.events <- []mygo.FileEvent{{Path: filepath.Base(config.StatePath(cfgPath))}}
	h.settle(func() bool {
		return h.a.cfg.IsTrusted(h.a.root) && h.a.cfg.State().ApprovedRuns["build"] == "sha256:peer-build"
	})

	if !h.a.workspaceTrusted() {
		t.Fatal("running process did not hot-activate trust after live state.json reload")
	}

	// Next saveConfig() in this process must not overwrite the reloaded peer grants.
	h.a.openFile(filepath.Join(h.a.root, "main.go"), nil)
	h.a.saveConfig()

	reloaded := config.Load(cfgPath)
	if !reloaded.IsTrusted(h.a.root) {
		t.Fatalf("Trusted lost after subsequent saveConfig: %v", reloaded.Trusted)
	}
	if reloaded.State().ApprovedRuns["build"] != "sha256:peer-build" {
		t.Fatalf("ApprovedRuns lost after subsequent saveConfig: %+v", reloaded.State().ApprovedRuns)
	}
}

func TestDuplicateWorkspaceWindowsPersistAcrossCaptureAndOnWillQuit(t *testing.T) {
	root := t.TempDir()
	fileA := filepath.Join(root, "a.go")
	fileB := filepath.Join(root, "b.go")
	if err := os.WriteFile(fileA, []byte("package main\n// A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("package main\n// B\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.Load(cfgPath)

	// Open two windows on the same workspace sharing cfg (as forceNewWindow does).
	h1 := newHarnessWithConfig(t, root, cfg)
	h2 := newHarnessWithConfig(t, root, cfg)
	if h1.a.workspaceID != h2.a.workspaceID {
		t.Fatalf("expected matching workspaceID, got %q vs %q", h1.a.workspaceID, h2.a.workspaceID)
	}
	if h1.a.windowSessionID == "" || h2.a.windowSessionID == "" || h1.a.windowSessionID == h2.a.windowSessionID {
		t.Fatalf("expected distinct windowSessionIDs, got %q and %q", h1.a.windowSessionID, h2.a.windowSessionID)
	}

	h1.a.openFile(fileA, nil)
	h2.a.openFile(fileB, nil)

	// Persist via the OnWillQuit path.
	saveProjectsOnQuit([]*projectWindow{{app: h1.a}, {app: h2.a}})

	reloaded := config.Load(cfgPath)
	ws := reloaded.Workspaces[h1.a.workspaceID]
	if len(ws.Windows) != 2 {
		t.Fatalf("expected 2 saved window slots, got %d: %+v", len(ws.Windows), ws.Windows)
	}

	slotTabs := func(layout *config.Layout) []string {
		var paths []string
		walkSessionTabs(layout, func(tab config.Tab) { paths = append(paths, tab.Path) })
		return paths
	}
	slot1Tabs := slotTabs(ws.Windows[h1.a.windowSessionID].Layout)
	slot2Tabs := slotTabs(ws.Windows[h2.a.windowSessionID].Layout)
	if !slices.Contains(slot1Tabs, h1.a.docPath(fileA)) || slices.Contains(slot1Tabs, h1.a.docPath(fileB)) {
		t.Fatalf("window 1 slot tabs = %v, want only %s", slot1Tabs, fileA)
	}
	if !slices.Contains(slot2Tabs, h2.a.docPath(fileB)) || slices.Contains(slot2Tabs, h2.a.docPath(fileA)) {
		t.Fatalf("window 2 slot tabs = %v, want only %s", slot2Tabs, fileB)
	}

	// Simulate app restart: release old active slots and reopen two windows.
	releaseWindowSessionSlot(h1.a)
	releaseWindowSessionSlot(h2.a)

	r1 := newHarnessWithConfig(t, root, reloaded)
	r2 := newHarnessWithConfig(t, root, reloaded)
	if r1.a.windowSessionID == r2.a.windowSessionID {
		t.Fatalf("reopened windows claimed same slot %q", r1.a.windowSessionID)
	}
	r1Tabs := r1.a.groups()[0].order
	r2Tabs := r2.a.groups()[0].order
	combined := append(append([]string(nil), r1Tabs...), r2Tabs...)
	if !slices.Contains(combined, r1.a.docPath(fileA)) || !slices.Contains(combined, r2.a.docPath(fileB)) {
		t.Fatalf("reopened windows did not restore both layouts: r1=%v r2=%v", r1Tabs, r2Tabs)
	}
	if slices.Equal(r1Tabs, r2Tabs) {
		t.Fatalf("reopened windows restored identical layouts instead of distinct slots: %v", r1Tabs)
	}
}

func TestClosingDuplicateWorkspaceWindowRemovesOnlyClosedSlot(t *testing.T) {
	root := t.TempDir()
	fileA := filepath.Join(root, "a.go")
	fileB := filepath.Join(root, "b.go")
	if err := os.WriteFile(fileA, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.Load(cfgPath)

	h1 := newHarnessWithConfig(t, root, cfg)
	h2 := newHarnessWithConfig(t, root, cfg)
	slot1 := h1.a.windowSessionID
	slot2 := h2.a.windowSessionID
	wsID := h1.a.workspaceID

	h1.a.openFile(fileA, nil)
	h2.a.openFile(fileB, nil)
	h1.a.saveConfig()
	h2.a.saveConfig()

	// Closing h2 while h1 is still open must remove only slot2 and preserve slot1.
	h2.a.closeWorkspace()

	reloaded := config.Load(cfgPath)
	ws := reloaded.Workspaces[wsID]
	if _, exists := ws.Windows[slot2]; exists {
		t.Fatalf("closed window slot %q was not removed: %+v", slot2, ws.Windows)
	}
	surviving, exists := ws.Windows[slot1]
	if !exists {
		t.Fatalf("active sibling window slot %q was wiped: %+v", slot1, ws.Windows)
	}
	var paths []string
	walkSessionTabs(surviving.Layout, func(tab config.Tab) { paths = append(paths, tab.Path) })
	if !slices.Contains(paths, h1.a.docPath(fileA)) {
		t.Fatalf("active sibling window tabs lost: %v", paths)
	}
}
