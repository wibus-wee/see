package config

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestStateLockSubprocessHelper(t *testing.T) {
	role := os.Getenv("SEE_STATE_LOCK_HELPER_ROLE")
	statePath := os.Getenv("SEE_STATE_LOCK_HELPER_PATH")
	barrierDir := os.Getenv("SEE_STATE_LOCK_HELPER_BARRIER")
	if role == "" || statePath == "" {
		return
	}
	st, err := LoadState(statePath)
	if err != nil {
		t.Fatalf("helper %s LoadState: %v", role, err)
	}
	if barrierDir != "" {
		readyPath := filepath.Join(barrierDir, "ready-"+role)
		if err := os.WriteFile(readyPath, []byte("ok"), 0o600); err != nil {
			t.Fatalf("helper %s write ready marker: %v", role, err)
		}
		peer := "procB"
		if role == "procB" {
			peer = "procA"
		}
		peerPath := filepath.Join(barrierDir, "ready-"+peer)
		deadline := time.Now().Add(5 * time.Second)
		for {
			if _, err := os.Stat(peerPath); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("helper %s timed out waiting for peer %s", role, peer)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	ensureModal := func() *ModalPersistedState {
		if st.ModalState == nil {
			st.ModalState = &ModalPersistedState{}
		}
		if st.ModalState.Registers == nil {
			st.ModalState.Registers = map[string]string{}
		}
		if st.ModalState.GlobalMarks == nil {
			st.ModalState.GlobalMarks = map[string]FileMark{}
		}
		return st.ModalState
	}
	switch role {
	case "procA":
		st.Trusted = append(st.Trusted, "/ws/procA")
		if st.ApprovedRuns == nil {
			st.ApprovedRuns = map[string]string{}
		}
		st.ApprovedRuns["runA"] = "digestA"
		if st.ApprovedLSP == nil {
			st.ApprovedLSP = map[string]string{}
		}
		st.ApprovedLSP["lspA"] = "hashA"
		if st.ExtensionGrants == nil {
			st.ExtensionGrants = map[string]ExtensionGrant{}
		}
		st.ExtensionGrants["extA"] = ExtensionGrant{Version: "1.0.0", Digest: "dA", Capabilities: []string{"exec"}}
		if st.TermEnvConsent == nil {
			st.TermEnvConsent = map[string]string{}
		}
		st.TermEnvConsent["/ws/procA/.env"] = "envA"
		st.Recent = slices.Insert(st.Recent, 0, "/ws/procA")
		st.Pinned = append(st.Pinned, "/ws/procA/main.go")
		if st.PDFPositions == nil {
			st.PDFPositions = map[string]PDFPosition{}
		}
		st.PDFPositions["/docs/a.pdf"] = PDFPosition{Page: 3, Scroll: 0.25}
		ms := ensureModal()
		ms.Registers["a"] = "alpha"
		ms.GlobalMarks["A"] = FileMark{Path: "/ws/a.go", Line: 10, Col: 2}
		ms.CmdHistory = append(ms.CmdHistory, "w")
		ms.FindHistory = append(ms.FindHistory, "foo")
		if st.Workspaces == nil {
			st.Workspaces = map[string]Workspace{}
		}
		ws := st.Workspaces["/ws/shared"]
		if ws.Windows == nil {
			ws.Windows = map[string]WindowSession{}
		}
		ws.Windows["slot-procA"] = WindowSession{
			Layout: &Layout{Tabs: []Tab{{Path: "/ws/shared/a.go"}}, Active: "/ws/shared/a.go"},
		}
		st.Workspaces["/ws/shared"] = ws
	case "procB":
		st.Trusted = append(st.Trusted, "/ws/procB")
		if st.ApprovedRuns == nil {
			st.ApprovedRuns = map[string]string{}
		}
		st.ApprovedRuns["runB"] = "digestB"
		if st.ApprovedLSP == nil {
			st.ApprovedLSP = map[string]string{}
		}
		st.ApprovedLSP["lspB"] = "hashB"
		if st.ExtensionGrants == nil {
			st.ExtensionGrants = map[string]ExtensionGrant{}
		}
		st.ExtensionGrants["extB"] = ExtensionGrant{Version: "2.0.0", Digest: "dB", Capabilities: []string{"fs"}}
		if st.TermEnvConsent == nil {
			st.TermEnvConsent = map[string]string{}
		}
		st.TermEnvConsent["/ws/procB/.env"] = "envB"
		st.Recent = slices.Insert(st.Recent, 0, "/ws/procB")
		st.Pinned = append(st.Pinned, "/ws/procB/lib.go")
		if st.PDFPositions == nil {
			st.PDFPositions = map[string]PDFPosition{}
		}
		st.PDFPositions["/docs/b.pdf"] = PDFPosition{Page: 7, Scroll: 0.5}
		ms := ensureModal()
		ms.Registers["b"] = "beta"
		ms.GlobalMarks["B"] = FileMark{Path: "/ws/b.go", Line: 20, Col: 4}
		ms.CmdHistory = append(ms.CmdHistory, "q")
		ms.FindHistory = append(ms.FindHistory, "bar")
		if st.Workspaces == nil {
			st.Workspaces = map[string]Workspace{}
		}
		ws := st.Workspaces["/ws/shared"]
		if ws.Windows == nil {
			ws.Windows = map[string]WindowSession{}
		}
		ws.Windows["slot-procB"] = WindowSession{
			Layout: &Layout{Tabs: []Tab{{Path: "/ws/shared/b.go"}}, Active: "/ws/shared/b.go"},
		}
		st.Workspaces["/ws/shared"] = ws
	default:
		t.Fatalf("unknown helper role: %q", role)
	}
	if err := st.Save(); err != nil {
		t.Fatalf("helper %s Save: %v", role, err)
	}
}

func TestStateSaveConcurrentMultiProcessMerge(t *testing.T) {
	dir := t.TempDir()
	barrierDir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")

	seed := &State{
		Version: CurrentStateVersion,
		Trusted: []string{"/ws/base"},
		Recent:  []string{"/ws/base"},
		Pinned:  []string{"/ws/base/README.md"},
		Workspaces: map[string]Workspace{
			"/ws/shared": {
				Windows: map[string]WindowSession{
					"slot-base": {Layout: &Layout{Tabs: []Tab{{Path: "/ws/shared/base.go"}}}},
				},
			},
		},
		path: statePath,
	}
	if err := seed.Save(); err != nil {
		t.Fatalf("seed Save: %v", err)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	cmdA := exec.Command(exe, "-test.run=^TestStateLockSubprocessHelper$")
	cmdA.Env = append(os.Environ(),
		"SEE_STATE_LOCK_HELPER_ROLE=procA",
		"SEE_STATE_LOCK_HELPER_PATH="+statePath,
		"SEE_STATE_LOCK_HELPER_BARRIER="+barrierDir,
	)
	cmdB := exec.Command(exe, "-test.run=^TestStateLockSubprocessHelper$")
	cmdB.Env = append(os.Environ(),
		"SEE_STATE_LOCK_HELPER_ROLE=procB",
		"SEE_STATE_LOCK_HELPER_PATH="+statePath,
		"SEE_STATE_LOCK_HELPER_BARRIER="+barrierDir,
	)

	if err := cmdA.Start(); err != nil {
		t.Fatalf("start procA: %v", err)
	}
	if err := cmdB.Start(); err != nil {
		t.Fatalf("start procB: %v", err)
	}
	if err := cmdA.Wait(); err != nil {
		t.Fatalf("procA failed: %v", err)
	}
	if err := cmdB.Wait(); err != nil {
		t.Fatalf("procB failed: %v", err)
	}

	merged, err := LoadState(statePath)
	if err != nil {
		t.Fatalf("LoadState merged: %v", err)
	}
	for _, want := range []string{"/ws/base", "/ws/procA", "/ws/procB"} {
		if !slices.Contains(merged.Trusted, want) {
			t.Errorf("Trusted missing %q: %v", want, merged.Trusted)
		}
		if !slices.Contains(merged.Recent, want) {
			t.Errorf("Recent missing %q: %v", want, merged.Recent)
		}
	}
	for _, want := range []string{"/ws/base/README.md", "/ws/procA/main.go", "/ws/procB/lib.go"} {
		if !slices.Contains(merged.Pinned, want) {
			t.Errorf("Pinned missing %q: %v", want, merged.Pinned)
		}
	}
	if merged.ApprovedRuns["runA"] != "digestA" || merged.ApprovedRuns["runB"] != "digestB" {
		t.Errorf("ApprovedRuns lost concurrent update: %+v", merged.ApprovedRuns)
	}
	if merged.ApprovedLSP["lspA"] != "hashA" || merged.ApprovedLSP["lspB"] != "hashB" {
		t.Errorf("ApprovedLSP lost concurrent update: %+v", merged.ApprovedLSP)
	}
	if merged.ExtensionGrants["extA"].Digest != "dA" || merged.ExtensionGrants["extB"].Digest != "dB" {
		t.Errorf("ExtensionGrants lost concurrent update: %+v", merged.ExtensionGrants)
	}
	if merged.TermEnvConsent["/ws/procA/.env"] != "envA" || merged.TermEnvConsent["/ws/procB/.env"] != "envB" {
		t.Errorf("TermEnvConsent lost concurrent update: %+v", merged.TermEnvConsent)
	}
	if merged.PDFPositions["/docs/a.pdf"].Page != 3 || merged.PDFPositions["/docs/b.pdf"].Page != 7 {
		t.Errorf("PDFPositions lost concurrent update: %+v", merged.PDFPositions)
	}
	if merged.ModalState == nil || merged.ModalState.Registers["a"] != "alpha" || merged.ModalState.Registers["b"] != "beta" {
		t.Errorf("ModalState.Registers lost concurrent update: %+v", merged.ModalState)
	}
	if merged.ModalState.GlobalMarks["A"].Path != "/ws/a.go" || merged.ModalState.GlobalMarks["B"].Path != "/ws/b.go" {
		t.Errorf("ModalState.GlobalMarks lost concurrent update: %+v", merged.ModalState)
	}
	shared := merged.Workspaces["/ws/shared"]
	for _, slot := range []string{"slot-base", "slot-procA", "slot-procB"} {
		if _, ok := shared.Windows[slot]; !ok {
			t.Errorf("Workspaces[/ws/shared].Windows missing %q: %+v", slot, shared.Windows)
		}
	}
	if runtime.GOOS != "windows" {
		for _, p := range []string{statePath, StateLockPath(statePath)} {
			fi, err := os.Stat(p)
			if err != nil {
				t.Fatalf("stat %s: %v", p, err)
			}
			if perm := fi.Mode().Perm(); perm != 0o600 {
				t.Errorf("%s permissions = %o, want 0600", p, perm)
			}
		}
	}
}

func TestStateSaveDeletionTombstones(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	seed := Load(cfgPath)
	seed.Trust("/ws/a")
	seed.Trust("/ws/b")
	seed.AddRecent("/ws/b")
	seed.AddRecent("/ws/a")
	seed.State().ApprovedRuns = map[string]string{"r1": "d1", "r2": "d2"}
	seed.State().ExtensionGrants = map[string]ExtensionGrant{
		"ext1": {Version: "1.0", Digest: "x", Capabilities: []string{"exec"}},
		"ext2": {Version: "1.0", Digest: "y", Capabilities: []string{"fs"}},
	}
	seed.Workspaces = map[string]Workspace{
		"/ws/a": {
			Layout: &Layout{Tabs: []Tab{{Path: "/ws/a/1.go"}, {Path: "/ws/a/2.go"}}},
			Windows: map[string]WindowSession{
				"slot-1": {Layout: &Layout{Tabs: []Tab{{Path: "/ws/a/1.go"}, {Path: "/ws/a/2.go"}}}},
				"slot-2": {Layout: &Layout{Tabs: []Tab{{Path: "/ws/a/3.go"}}}},
			},
		},
	}
	if err := seed.Save(); err != nil {
		t.Fatalf("seed Save: %v", err)
	}

	// Load two concurrent instances from the same baseline.
	procA := Load(cfgPath)
	procB := Load(cfgPath)

	// procB adds unrelated entries and saves first.
	procB.Trust("/ws/c")
	procB.AddRecent("/ws/c")
	procB.State().ApprovedRuns["r3"] = "d3"
	if err := procB.Save(); err != nil {
		t.Fatalf("procB Save: %v", err)
	}

	// procA explicitly removes /ws/b from Recent & Trusted, deletes r1 & ext1,
	// closes 2.go in slot-1, and removes slot-2.
	procA.RemoveRecent("/ws/b")
	procA.RevokeTrust("/ws/b")
	delete(procA.State().ApprovedRuns, "r1")
	delete(procA.State().ExtensionGrants, "ext1")
	ws := procA.Workspaces["/ws/a"]
	ws.Layout = &Layout{Tabs: []Tab{{Path: "/ws/a/1.go"}}}
	ws.Windows = map[string]WindowSession{
		"slot-1": {Layout: &Layout{Tabs: []Tab{{Path: "/ws/a/1.go"}}}},
	}
	procA.Workspaces["/ws/a"] = ws
	if err := procA.Save(); err != nil {
		t.Fatalf("procA Save: %v", err)
	}

	final := Load(cfgPath)
	if slices.Contains(final.Recent, "/ws/b") {
		t.Errorf("removed recent /ws/b reappeared: %v", final.Recent)
	}
	if !slices.Contains(final.Recent, "/ws/c") || !slices.Contains(final.Recent, "/ws/a") {
		t.Errorf("concurrent recents lost: %v", final.Recent)
	}
	if slices.Contains(final.Trusted, "/ws/b") {
		t.Errorf("revoked trust /ws/b reappeared: %v", final.Trusted)
	}
	if !slices.Contains(final.Trusted, "/ws/c") || !slices.Contains(final.Trusted, "/ws/a") {
		t.Errorf("concurrent trust lost: %v", final.Trusted)
	}
	if _, ok := final.State().ApprovedRuns["r1"]; ok {
		t.Errorf("deleted ApprovedRuns[r1] reappeared: %+v", final.State().ApprovedRuns)
	}
	if final.State().ApprovedRuns["r2"] != "d2" || final.State().ApprovedRuns["r3"] != "d3" {
		t.Errorf("ApprovedRuns lost surviving entries: %+v", final.State().ApprovedRuns)
	}
	if _, ok := final.State().ExtensionGrants["ext1"]; ok {
		t.Errorf("deleted ExtensionGrants[ext1] reappeared: %+v", final.State().ExtensionGrants)
	}
	if _, ok := final.State().ExtensionGrants["ext2"]; !ok {
		t.Errorf("surviving ExtensionGrants[ext2] lost: %+v", final.State().ExtensionGrants)
	}
	finalWS := final.Workspaces["/ws/a"]
	if _, ok := finalWS.Windows["slot-2"]; ok {
		t.Errorf("deleted window slot-2 reappeared: %+v", finalWS.Windows)
	}
	if got := finalWS.Windows["slot-1"].Layout.Tabs; len(got) != 1 || got[0].Path != "/ws/a/1.go" {
		t.Errorf("closed tab 2.go reappeared in slot-1: %+v", got)
	}
}

func TestStateSaveLockTimeout(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	lockPath := StateLockPath(statePath)

	holder, err := acquireStateLock(context.Background(), lockPath)
	if err != nil {
		t.Fatalf("holder acquireStateLock: %v", err)
	}
	defer holder.Unlock()

	origTimeout := stateLockTimeout
	stateLockTimeout = 60 * time.Millisecond
	t.Cleanup(func() { stateLockTimeout = origTimeout })

	st := &State{Version: CurrentStateVersion, Trusted: []string{"/ws/blocked"}, path: statePath}
	err = st.Save()
	if err == nil {
		t.Fatal("expected lock timeout error while lock is held")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
}

func TestConfigSaveSkipsConfigRewriteOnStateOnlyChange(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	c := Load(cfgPath)
	c.SoftWrap = true
	if err := c.Save(); err != nil {
		t.Fatalf("initial Save: %v", err)
	}

	// Set config.json mtime in the past so any rewrite is detectable.
	past := time.Now().Add(-10 * time.Second).Truncate(time.Second)
	if err := os.Chtimes(cfgPath, past, past); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}
	beforeInfo, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("stat before: %v", err)
	}

	// State-only mutations must update state.json without rewriting config.json.
	c.Trust("/ws/state-only")
	c.AddRecent("/ws/state-only")
	c.LastWorkspace = "/ws/state-only"
	c.State().ApprovedRuns = map[string]string{"task": "sha256:abc"}
	if err := c.Save(); err != nil {
		t.Fatalf("state-only Save: %v", err)
	}

	afterInfo, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("stat after: %v", err)
	}
	if !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatalf("config.json was rewritten on state-only save: before=%v after=%v", beforeInfo.ModTime(), afterInfo.ModTime())
	}

	reloaded := Load(cfgPath)
	if !reloaded.IsTrusted("/ws/state-only") || reloaded.LastWorkspace != "/ws/state-only" || reloaded.State().ApprovedRuns["task"] != "sha256:abc" {
		t.Fatalf("state-only changes did not persist to state.json: %+v", reloaded.State())
	}

	// A human preference change MUST rewrite config.json.
	c.HideDocComments = true
	if err := c.Save(); err != nil {
		t.Fatalf("preference Save: %v", err)
	}
	if !Load(cfgPath).HideDocComments {
		t.Fatal("preference change was not written to config.json")
	}
}

func TestStateBackwardCompatibilityV1(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	legacy := `{
  "version": 1,
  "lastWorkspace": "/ws/legacy",
  "trustedWorkspaces": ["/ws/legacy"],
  "workspaceSessions": {
    "/ws/legacy": {
      "sidebarHidden": true,
      "layout": {
        "tabs": [{"path": "/ws/legacy/main.go", "folds": null}],
        "active": "/ws/legacy/main.go"
      }
    }
  }
}`
	if err := os.WriteFile(statePath, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := LoadState(statePath)
	if err != nil {
		t.Fatalf("LoadState legacy v1: %v", err)
	}
	if st.Version != CurrentStateVersion {
		t.Fatalf("Version = %d, want %d", st.Version, CurrentStateVersion)
	}
	ws := st.Workspaces["/ws/legacy"]
	if !ws.SidebarHidden || ws.Layout == nil || ws.Layout.Active != "/ws/legacy/main.go" {
		t.Fatalf("legacy workspace did not load cleanly: %+v", ws)
	}
	if ws.Windows != nil {
		t.Fatalf("expected nil Windows on legacy v1 state, got %+v", ws.Windows)
	}
	raw, err := json.Marshal(st)
	if err != nil || len(raw) == 0 {
		t.Fatalf("marshal legacy state: %v", err)
	}
}
