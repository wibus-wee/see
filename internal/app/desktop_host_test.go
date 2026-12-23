package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/cli"
	"see/internal/config"
	"see/internal/ipc"
	"see/internal/langserver"
	"see/internal/platform"
	"see/internal/workspace"
	"see/locales"
)

// fakeDesktopWindow implements projectWindowHost, window, welcomeWindow, and
// destroyableWindow for headless desktopHost tests.
type fakeDesktopWindow struct {
	shown     bool
	focused   int
	updates   int
	destroyed bool
	vibrancy  mygo.Vibrancy
	title     string
}

func (w *fakeDesktopWindow) Show()                       { w.shown = true }
func (w *fakeDesktopWindow) Hide()                       { w.shown = false }
func (w *fakeDesktopWindow) Focus()                      { w.focused++ }
func (w *fakeDesktopWindow) IsDestroyed() bool           { return w.destroyed }
func (w *fakeDesktopWindow) Destroy()                    { w.destroyed = true }
func (w *fakeDesktopWindow) SetVibrancy(v mygo.Vibrancy) { w.vibrancy = v }
func (w *fakeDesktopWindow) SetTitle(title string)       { w.title = title }
func (w *fakeDesktopWindow) Update(fn func()) {
	w.updates++
	if fn != nil {
		fn()
	}
}

type testDesktopHarness struct {
	dh        *desktopHost
	primary   *fakeDesktopWindow
	welcome   *fakeDesktopWindow
	children  []*fakeDesktopWindow
	allApps   []*App
	q         chan func()
	menuCalls int
	lastMenu  *projectWindow
	quitCalls int
}

func (th *testDesktopHarness) drainPosts() int {
	n := 0
	for {
		select {
		case fn := <-th.q:
			if fn != nil {
				fn()
			}
			n++
		default:
			return n
		}
	}
}

func (th *testDesktopHarness) pendingAsyncLoads() bool {
	for _, a := range th.allApps {
		for _, d := range a.docs {
			if d != nil && d.loading {
				return true
			}
		}
		for _, dir := range a.dirs {
			if dir != nil && dir.loading {
				return true
			}
		}
	}
	return false
}

func (th *testDesktopHarness) settle(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for {
		th.drainPosts()
		if !th.pendingAsyncLoads() || time.Now().After(deadline) {
			return
		}
		select {
		case fn := <-th.q:
			if fn != nil {
				fn()
			}
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func newTestDesktopHost(t *testing.T, cfg *config.Config) *testDesktopHarness {
	t.Helper()
	if cfg == nil {
		cfg = &config.Config{}
	}
	if cfg.GitAutoFetch == nil {
		cfg.SetGitAutoFetch(false)
	}
	a := newApp(cfg)
	a.hasWelcome = true
	a.host = &fakeHost{}
	waitCoord := NewWaitCoordinator(nil)
	a.waitCoord = waitCoord

	dh := newDesktopHost(a, cfg, "See", waitCoord, nil, false)
	primaryWin := &fakeDesktopWindow{}
	welcomeWin := &fakeDesktopWindow{}

	dh.wins.main = primaryWin
	dh.wins.welcome = welcomeWin
	dh.welcome = welcomeWin

	primary := &projectWindow{app: a, win: primaryWin}
	dh.primary = primary
	dh.projects = []*projectWindow{primary}
	dh.active = primary
	a.trustHub = dh.trustHub
	a.trustChanged = dh.refreshTrust
	dh.trustHub.register(a, func(fn func()) { primaryWin.Update(fn) }, func() bool { return !primaryWin.IsDestroyed() })

	th := &testDesktopHarness{
		dh:      dh,
		primary: primaryWin,
		welcome: welcomeWin,
		allApps: []*App{a},
		q:       make(chan func(), 1024),
	}
	a.post.set(platform.SchedulerFunc(func(fn func()) {
		select {
		case th.q <- func() { primaryWin.Update(func() { fn(); dh.wins.sync() }) }:
		default:
		}
	}))
	dh.createChildWindow = func(p *projectWindow, _ string) projectWindowHost {
		cw := &fakeDesktopWindow{}
		th.children = append(th.children, cw)
		th.allApps = append(th.allApps, p.app)
		p.app.host = &fakeHost{}
		p.app.post.set(platform.SchedulerFunc(func(fn func()) {
			select {
			case th.q <- func() { cw.Update(fn) }:
			default:
			}
		}))
		return cw
	}
	dh.applyMenu = func(current *projectWindow, _ bool) {
		th.menuCalls++
		th.lastMenu = current
	}
	dh.requestQuit = func() {
		th.quitCalls++
	}
	dh.menuReady = true

	t.Cleanup(func() {
		for _, appInst := range th.allApps {
			for _, d := range appInst.docs {
				if d != nil && d.stdinCancel != nil {
					d.stdinCancel()
					d.stdinCancel = nil
				}
			}
		}
		th.settle(2 * time.Second)
		for _, appInst := range th.allApps {
			if appInst.saveTimer != nil {
				appInst.saveTimer.Stop()
			}
			appInst.closeWorkspace()
			appInst.closeLogs()
		}
		th.drainPosts()
	})
	return th
}

func TestDesktopHostOnOpenFileQueuesAndDrainsInOrder(t *testing.T) {
	dir := t.TempDir()
	th := newTestDesktopHost(t, nil)
	fileA := filepath.Join(dir, "a.txt")
	fileB := filepath.Join(dir, "b.txt")
	fileC := filepath.Join(dir, "c.txt")
	for _, f := range []string{fileA, fileB, fileC} {
		if err := os.WriteFile(f, []byte("hello"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Before ready: paths are queued rather than opened.
	th.dh.onOpenFile(fileA)
	th.dh.onOpenFile(fileB)
	if len(th.dh.pendingOpen) != 2 {
		t.Fatalf("pendingOpen = %v, want 2 queued paths", th.dh.pendingOpen)
	}
	if len(th.dh.app.docs) != 0 {
		t.Fatalf("opened %d docs before ready, want 0", len(th.dh.app.docs))
	}

	// Drain opens queued paths in FIFO order and clears pendingOpen.
	th.dh.drainPendingOpen()
	if !th.dh.ready {
		t.Fatal("ready = false after drainPendingOpen")
	}
	if len(th.dh.pendingOpen) != 0 {
		t.Fatalf("pendingOpen = %v, want empty after drain", th.dh.pendingOpen)
	}
	docA := workspace.DiskSpelling(workspace.DocPath("", "", fileA))
	docB := workspace.DiskSpelling(workspace.DocPath("", "", fileB))
	if th.dh.app.docs[docA] == nil || th.dh.app.docs[docB] == nil {
		t.Fatalf("expected both %q and %q to be opened, got docs=%v", docA, docB, th.dh.app.docs)
	}
	// fileB was opened second, so it should be the active document.
	if got := th.dh.app.focus.active; got != docB {
		t.Fatalf("focus.active = %q, want %q (FIFO order)", got, docB)
	}

	// After ready: onOpenFile dispatches via primary.win.Update immediately.
	updatesBefore := th.primary.updates
	th.dh.onOpenFile(fileC)
	if th.primary.updates <= updatesBefore {
		t.Fatal("expected onOpenFile after ready to dispatch via primary.win.Update")
	}
	docC := workspace.DiskSpelling(workspace.DocPath("", "", fileC))
	if th.dh.app.docs[docC] == nil {
		t.Fatalf("expected %q to be opened after ready", docC)
	}
}

func TestDesktopHostOpenProjectReusesMatchingRootAndWorkspace(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	wsFile := filepath.Join(t.TempDir(), "demo.code-workspace")
	cfg := &config.Config{}
	cfg.SetBetaEnabled(config.BetaMultiRootWorkspaces, true)
	th := newTestDesktopHost(t, cfg)
	if err := os.WriteFile(wsFile, []byte(`{"folders":[{"path":"`+filepath.ToSlash(dirA)+`"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	pA := th.dh.openProject(dirA)
	if len(th.dh.projects) != 2 {
		t.Fatalf("projects = %d, want 2", len(th.dh.projects))
	}
	winA := pA.win.(*fakeDesktopWindow)
	focusedBefore := winA.focused

	// Re-opening the same canonical root reuses the existing project window.
	reused := th.dh.openProject(dirA)
	if reused != pA {
		t.Fatal("expected openProject to reuse existing window for same canonical root")
	}
	if len(th.dh.projects) != 2 {
		t.Fatalf("projects = %d after reuse, want 2", len(th.dh.projects))
	}
	if winA.focused <= focusedBefore {
		t.Fatal("expected reused project window to be focused")
	}

	// forceNewWindow bypasses reuse and creates a distinct window.
	th.dh.forceNewWindow = true
	forced := th.dh.openProject(dirA)
	th.dh.forceNewWindow = false
	if forced == pA {
		t.Fatal("expected forceNewWindow to open a new project window")
	}
	if len(th.dh.projects) != 3 {
		t.Fatalf("projects = %d after forced new window, want 3", len(th.dh.projects))
	}

	// Opening a .code-workspace file creates a window and reuses it on repeat.
	pWS := th.dh.openProject(wsFile)
	if len(th.dh.projects) != 4 {
		t.Fatalf("projects = %d after workspace open, want 4", len(th.dh.projects))
	}
	reusedWS := th.dh.openProject(wsFile)
	if reusedWS != pWS {
		t.Fatal("expected openProject to reuse existing .code-workspace window")
	}
	if len(th.dh.projects) != 4 {
		t.Fatalf("projects = %d after workspace reuse, want 4", len(th.dh.projects))
	}

	// Opening a distinct root creates a new child window.
	pB := th.dh.openProject(dirB)
	if pB == pA || pB == pWS {
		t.Fatal("expected distinct folder to open a new window")
	}
	if len(th.dh.projects) != 5 {
		t.Fatalf("projects = %d, want 5", len(th.dh.projects))
	}
}

func TestDesktopHostCloseChildWindow(t *testing.T) {
	dir := t.TempDir()
	th := newTestDesktopHost(t, nil)

	// Primary remains empty (root == ""), child opens dir.
	child := th.dh.openProject(dir)
	childWin := child.win.(*fakeDesktopWindow)
	if th.dh.active != child {
		t.Fatal("expected child to be active after openProject")
	}

	// Attach a wait handle owned by child to verify ReleaseApp runs on close.
	handleID := child.app.trackWaitWorkspace()
	th.dh.waitCoord.RegisterSession("sess-child", []waitHandleID{handleID})

	// Wait for initial async loadDir on child before closeWorkspace wipes child.dirs,
	// so no background ReadDir still holds a handle during t.TempDir() cleanup on Windows.
	th.settle(2 * time.Second)

	menuCallsBefore := th.menuCalls
	th.dh.closeChildWindow(child)

	if len(th.dh.projects) != 1 || th.dh.projects[0] != th.dh.primary {
		t.Fatalf("projects = %d, want only primary remaining", len(th.dh.projects))
	}
	if !childWin.destroyed {
		t.Fatal("expected child window to be destroyed on closeChildWindow")
	}
	if th.dh.active != th.dh.primary {
		t.Fatal("expected active to fall back to primary after closing active child")
	}
	if th.menuCalls <= menuCallsBefore {
		t.Fatal("expected menu refresh after closing child window")
	}
	// Primary has no folder, so welcome window should be reopened.
	if !th.dh.app.showWelcome.Get() || !th.welcome.shown {
		t.Fatalf("expected welcome window to reopen when only empty primary remains (showWelcome=%v, welcome.shown=%v)", th.dh.app.showWelcome.Get(), th.welcome.shown)
	}
	// Verify wait session was released.
	th.dh.waitCoord.mu.Lock()
	_, stillWaiting := th.dh.waitCoord.sessions["sess-child"]
	th.dh.waitCoord.mu.Unlock()
	if stillWaiting {
		t.Fatal("expected child wait session to be released on closeChildWindow")
	}
}

func TestDesktopHostClosePrimaryAndWelcomeWindow(t *testing.T) {
	t.Run("closePrimaryWindow with multiple projects activates projects[1]", func(t *testing.T) {
		dirA := t.TempDir()
		dirB := t.TempDir()
		th := newTestDesktopHost(t, nil)
		th.dh.app.openWorkspace(dirA)
		child := th.dh.openProject(dirB)
		th.dh.activate(th.dh.primary)
		th.settle(2 * time.Second)

		th.dh.closePrimaryWindow()
		if th.dh.app.root != "" {
			t.Fatalf("primary root = %q, want empty after closePrimaryWindow", th.dh.app.root)
		}
		if th.dh.active != child {
			t.Fatal("expected active to move to projects[1] after closing primary with child open")
		}
	})

	t.Run("closeWelcomeWindow quits on non-darwin when empty and single project", func(t *testing.T) {
		th := newTestDesktopHost(t, nil)
		th.dh.goos = "linux"
		th.dh.app.showWelcome.Set(true)
		th.dh.wins.sync()

		th.dh.closeWelcomeWindow()
		if th.quitCalls != 1 {
			t.Fatalf("quitCalls = %d, want 1 on linux with no open project", th.quitCalls)
		}
	})

	t.Run("closeWelcomeWindow keeps running on darwin", func(t *testing.T) {
		th := newTestDesktopHost(t, nil)
		th.dh.goos = "darwin"
		th.dh.app.showWelcome.Set(true)
		th.dh.wins.sync()

		th.dh.closeWelcomeWindow()
		if th.quitCalls != 0 {
			t.Fatalf("quitCalls = %d, want 0 on darwin", th.quitCalls)
		}
	})
}

func TestDesktopHostHandleSecondInstance(t *testing.T) {
	t.Run("empty args reopens welcome", func(t *testing.T) {
		th := newTestDesktopHost(t, nil)
		th.dh.app.showWelcome.Set(false)
		th.dh.wins.sync()

		th.dh.handleSecondInstance(nil, "")
		if !th.dh.app.showWelcome.Get() || !th.welcome.shown {
			t.Fatal("expected empty second-instance invocation to reopen welcome window")
		}
	})

	t.Run("existing root reused unless --new-window", func(t *testing.T) {
		dir := t.TempDir()
		th := newTestDesktopHost(t, nil)
		file := filepath.Join(dir, "main.go")
		if err := os.WriteFile(file, []byte("package main\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		// Empty primary opens the folder directly.
		th.dh.handleSecondInstance([]string{dir}, "")
		if len(th.dh.projects) != 1 {
			t.Fatalf("projects = %d, want 1", len(th.dh.projects))
		}
		if th.dh.app.root == "" {
			t.Fatal("expected primary app to open folder")
		}

		// Opening a file inside the same root reuses primary.
		th.dh.handleSecondInstance([]string{file}, "")
		if len(th.dh.projects) != 1 {
			t.Fatalf("projects = %d after file in existing root, want 1", len(th.dh.projects))
		}
		if th.dh.app.docs[workspace.DiskSpelling(workspace.DocPath("", "", file))] == nil {
			t.Fatalf("expected %q to be opened in primary", file)
		}

		// --new-window opens a new child window even for an existing root.
		th.dh.handleSecondInstance([]string{"--new-window", dir}, "")
		if len(th.dh.projects) != 2 {
			t.Fatalf("projects = %d after --new-window, want 2", len(th.dh.projects))
		}
	})

	t.Run("diff, multi-target, and add-folder routing", func(t *testing.T) {
		dirA := t.TempDir()
		dirB := t.TempDir()
		cfg := &config.Config{}
		cfg.SetBetaEnabled(config.BetaMultiRootWorkspaces, true)
		th := newTestDesktopHost(t, cfg)
		file1 := filepath.Join(dirA, "one.txt")
		file2 := filepath.Join(dirA, "two.txt")
		for _, f := range []string{file1, file2} {
			if err := os.WriteFile(f, []byte("x\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}

		// Diff opens in primary without spawning a new window.
		th.dh.handleSecondInstance([]string{cli.OpenDiffArg, file1, file2}, "")
		if len(th.dh.projects) != 1 || !th.dh.app.hasTabs() {
			t.Fatalf("expected diff tab in primary (projects=%d, hasTabs=%v)", len(th.dh.projects), th.dh.app.hasTabs())
		}

		// Open dirA in primary, then --add dirB adds folder to primary rather than opening a new window.
		th.dh.app.openWorkspace(dirA)
		addPayload, err := json.Marshal(ipc.OpenPayload{
			Targets:   []ipc.Target{{Path: dirB}},
			AddFolder: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		th.dh.handleSecondInstance([]string{cli.OpenPayloadArg, string(addPayload)}, "")
		if len(th.dh.projects) != 1 {
			t.Fatalf("projects = %d after AddFolder, want 1", len(th.dh.projects))
		}

		// Multi-target when primary already has a root spawns a new window.
		multiPayload, err := json.Marshal(ipc.OpenPayload{
			Targets: []ipc.Target{{Path: file1}, {Path: file2}},
		})
		if err != nil {
			t.Fatal(err)
		}
		th.dh.handleSecondInstance([]string{cli.OpenPayloadArg, string(multiPayload)}, "")
		if len(th.dh.projects) != 2 {
			t.Fatalf("projects = %d after multi-target with non-empty primary, want 2", len(th.dh.projects))
		}
	})

	t.Run("stdin and merge routing", func(t *testing.T) {
		dir := t.TempDir()
		th := newTestDesktopHost(t, nil)
		ours := filepath.Join(dir, "ours.txt")
		theirs := filepath.Join(dir, "theirs.txt")
		base := filepath.Join(dir, "base.txt")
		res := filepath.Join(dir, "res.txt")
		stdinFile := filepath.Join(dir, "stdin.txt")
		for _, f := range []string{ours, theirs, base, res, stdinFile} {
			if err := os.WriteFile(f, []byte("line\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(stdinFile+".done", nil, 0o644); err != nil {
			t.Fatal(err)
		}

		// OpenMergeArg routes to primary.
		th.dh.handleSecondInstance([]string{cli.OpenMergeArg, ours, theirs, base, res}, "")
		if len(th.dh.projects) != 1 || !th.dh.app.hasTabs() {
			t.Fatalf("expected merge tab in primary (projects=%d, hasTabs=%v)", len(th.dh.projects), th.dh.app.hasTabs())
		}

		// OpenStdinArg with --new-window opens a new project window.
		th.dh.handleSecondInstance([]string{cli.OpenStdinArg, "--new-window", stdinFile}, "")
		if len(th.dh.projects) != 2 {
			t.Fatalf("projects = %d after --new-window stdin, want 2", len(th.dh.projects))
		}
	})
}

func TestDesktopHostHandleIPCOpenAndWaitRegistration(t *testing.T) {
	dir := t.TempDir()
	th := newTestDesktopHost(t, nil)
	fileA := filepath.Join(dir, "a.txt")
	fileB := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(fileA, []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("beta\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Open fileA with wait sessionID via IPC.
	err := th.dh.handleIPCOpen("sess-file", ipc.OpenPayload{
		Targets: []ipc.Target{{Path: fileA}},
		Wait:    true,
	})
	if err != nil {
		t.Fatalf("handleIPCOpen returned error: %v", err)
	}
	docA := th.dh.app.docs[workspace.DiskSpelling(workspace.DocPath("", "", fileA))]
	if docA == nil {
		t.Fatalf("expected %q to be opened via IPC", fileA)
	}
	th.dh.waitCoord.mu.Lock()
	_, waitingFile := th.dh.waitCoord.sessions["sess-file"]
	th.dh.waitCoord.mu.Unlock()
	if !waitingFile {
		t.Fatal("expected wait session sess-file to be registered for opened document")
	}

	// Releasing docA completes sess-file.
	th.dh.waitCoord.ReleaseDoc(docA)
	th.dh.waitCoord.mu.Lock()
	_, stillWaitingFile := th.dh.waitCoord.sessions["sess-file"]
	th.dh.waitCoord.mu.Unlock()
	if stillWaitingFile {
		t.Fatal("expected wait session sess-file to complete after ReleaseDoc")
	}

	// IPC diff with NewWindow opens a child window and registers wait session.
	err = th.dh.handleIPCOpen("sess-diff", ipc.OpenPayload{
		Diff:      [2]string{fileA, fileB},
		NewWindow: true,
		Wait:      true,
	})
	if err != nil {
		t.Fatalf("handleIPCOpen diff returned error: %v", err)
	}
	if len(th.dh.projects) != 2 {
		t.Fatalf("projects = %d after NewWindow diff IPC, want 2", len(th.dh.projects))
	}
	th.dh.waitCoord.mu.Lock()
	_, waitingDiff := th.dh.waitCoord.sessions["sess-diff"]
	th.dh.waitCoord.mu.Unlock()
	if !waitingDiff {
		t.Fatal("expected wait session sess-diff to be registered for diff tab")
	}

	// IPC multi-target with NewWindow spawns another window.
	err = th.dh.handleIPCOpen("sess-multi", ipc.OpenPayload{
		Targets:   []ipc.Target{{Path: fileA}, {Path: fileB}},
		NewWindow: true,
		Wait:      true,
	})
	if err != nil {
		t.Fatalf("handleIPCOpen multi-target returned error: %v", err)
	}
	if len(th.dh.projects) != 3 {
		t.Fatalf("projects = %d after NewWindow multi-target IPC, want 3", len(th.dh.projects))
	}
}

func TestDesktopHostHandleBeforeQuit(t *testing.T) {
	t.Run("allows quit immediately when no dirty docs", func(t *testing.T) {
		th := newTestDesktopHost(t, nil)
		ev := &mygo.QuitEvent{}
		th.dh.handleBeforeQuit(ev)
		if ev.DefaultPrevented() {
			t.Fatal("expected clean app to allow quit")
		}
		if !th.dh.quitting {
			t.Fatal("expected quitting = true when quit is allowed")
		}
	})

	t.Run("prevents quit on dirty doc, approves, then allows quit", func(t *testing.T) {
		th := newTestDesktopHost(t, nil)
		// Create a dirty document in a child window.
		child := th.dh.openProject("")
		buf := editor.NewBuffer("initial")
		buf.Edit(editor.Edit{Start: 0, End: 0, Text: "edited "})
		child.app.docs["/tmp/dirty.txt"] = &doc{path: "/tmp/dirty.txt", buf: buf}

		var approveDone func()
		approveCalled := 0
		th.dh.approveQuit = func(projects []*projectWindow, done func()) {
			approveCalled++
			if len(projects) != 2 {
				t.Errorf("approveQuit got %d projects, want 2", len(projects))
			}
			approveDone = done
		}

		ev1 := &mygo.QuitEvent{}
		th.dh.handleBeforeQuit(ev1)
		if !ev1.DefaultPrevented() {
			t.Fatal("expected handleBeforeQuit to prevent default when child has dirty doc")
		}
		if approveCalled != 1 {
			t.Fatalf("approveCalled = %d, want 1", approveCalled)
		}
		if th.dh.quitting {
			t.Fatal("quitting should remain false while awaiting approval")
		}

		// User approves quit -> sets quitApproved and requests quit.
		approveDone()
		if !th.dh.quitApproved {
			t.Fatal("expected quitApproved = true after approval callback")
		}
		if th.quitCalls != 1 {
			t.Fatalf("quitCalls = %d, want 1", th.quitCalls)
		}

		// Second handleBeforeQuit succeeds and resets quitApproved.
		ev2 := &mygo.QuitEvent{}
		th.dh.handleBeforeQuit(ev2)
		if ev2.DefaultPrevented() {
			t.Fatal("expected second handleBeforeQuit to allow quit once quitApproved is set")
		}
		if th.dh.quitApproved {
			t.Fatal("expected quitApproved to be reset to false")
		}
		if !th.dh.quitting {
			t.Fatal("expected quitting = true after approved quit")
		}
	})
}

func TestDesktopHostHandleWillQuit(t *testing.T) {
	th := newTestDesktopHost(t, nil)
	child := th.dh.openProject("")

	// Attach a fake IPC server using fakeIPCListener (no OS socket).
	ln := &fakeIPCListener{
		acceptErr: make(chan error, 1),
		closed:    make(chan struct{}),
	}
	srv := ipc.Serve(ln, "fake-will-quit-endpoint", nil)
	th.dh.app.ipcServer = srv
	child.app.ipcServer = srv
	th.dh.waitCoord.SetServer(srv)

	// Register an active wait session to verify CompleteAll clears it.
	hid := th.dh.app.trackWaitWorkspace()
	th.dh.waitCoord.RegisterSession("sess-quit", []waitHandleID{hid})

	// Wire watcher cancel functions across primary and child.
	var configCanceled, themeCanceled, wsCanceled, childWsCanceled atomic.Int32
	th.dh.app.configWatchCancel = func() { configCanceled.Add(1) }
	th.dh.app.themeWatchCancel = func() { themeCanceled.Add(1) }
	th.dh.app.wsCancel = func() { wsCanceled.Add(1) }
	child.app.wsCancel = func() { childWsCanceled.Add(1) }

	// Attach unstarted LSP managers to confirm StopWait is safely invoked across all slots.
	th.dh.app.lsp = langserver.New(langserver.Options{Name: "gopls"})
	th.dh.app.cmakeLSP = langserver.New(langserver.Options{Name: "cmake"})
	th.dh.app.clangLSP = langserver.New(langserver.Options{Name: "clangd"})
	th.dh.app.swiftLSP = langserver.New(langserver.Options{Name: "sourcekit"})
	th.dh.app.tsLSP = langserver.New(langserver.Options{Name: "ts"})
	child.app.customLSPs = map[int]*langserver.Server{
		0: langserver.New(langserver.Options{Name: "custom"}),
	}
	th.dh.app.wakaTime = &wakaTimeIntegration{editorVersion: "test"}

	th.dh.handleWillQuit(&mygo.QuitEvent{})

	if configCanceled.Load() != 1 || themeCanceled.Load() != 1 || wsCanceled.Load() != 1 || childWsCanceled.Load() != 1 {
		t.Fatalf("watcher cancels = (config=%d, theme=%d, ws=%d, childWs=%d), want all 1",
			configCanceled.Load(), themeCanceled.Load(), wsCanceled.Load(), childWsCanceled.Load())
	}
	if th.dh.app.ipcServer != nil || child.app.ipcServer != nil {
		t.Fatal("expected ipcServer to be cleared on all projects after handleWillQuit")
	}
	select {
	case <-ln.closed:
	default:
		t.Fatal("expected IPC listener to be closed by handleWillQuit")
	}
	th.dh.waitCoord.mu.Lock()
	remainingSessions := len(th.dh.waitCoord.sessions)
	th.dh.waitCoord.mu.Unlock()
	if remainingSessions != 0 {
		t.Fatalf("waitCoord still has %d active sessions after handleWillQuit", remainingSessions)
	}
}

func TestDesktopHostBroadcastsRevealAndLocale(t *testing.T) {
	standaloneDir := t.TempDir()
	cfg := &config.Config{}
	cfg.SetBetaEnabled(config.BetaSidebarVibrancy, true)
	cfg.SetBetaSetting(config.BetaSidebarVibrancy, "material", string(mygo.VibrancySidebar))
	th := newTestDesktopHost(t, cfg)
	child := th.dh.openProject("")
	childWin := child.win.(*fakeDesktopWindow)

	// refreshVibrancy applies vibrancy to both primary and child.
	th.dh.refreshVibrancy()
	if th.primary.vibrancy != mygo.VibrancySidebar || childWin.vibrancy != mygo.VibrancySidebar {
		t.Fatalf("vibrancy = (primary=%v, child=%v), want %v", th.primary.vibrancy, childWin.vibrancy, mygo.VibrancySidebar)
	}

	// refreshEditorPrefs posts to all projects.
	th.drainPosts()
	primaryUpdates := th.primary.updates
	childUpdates := childWin.updates
	th.dh.refreshEditorPrefs()
	th.drainPosts()
	if th.primary.updates <= primaryUpdates || childWin.updates <= childUpdates {
		t.Fatal("expected refreshEditorPrefs to post updates to all project windows")
	}

	// refreshWakaTime posts through primary then to every project window.
	primaryUpdates = th.primary.updates
	childUpdates = childWin.updates
	th.dh.refreshWakaTime()
	th.drainPosts()
	if th.primary.updates <= primaryUpdates || childWin.updates <= childUpdates {
		t.Fatal("expected refreshWakaTime to post redraws to all project windows")
	}

	// revealOpenFile finds a standalone doc in another window and activates it.
	filePath := workspace.DocPath("", "", filepath.Join(standaloneDir, "standalone.txt"))
	child.app.docs[filePath] = &doc{path: filePath}
	th.dh.activate(th.dh.primary)
	if !th.dh.revealOpenFile(th.dh.app, filePath) {
		t.Fatal("expected revealOpenFile to find standalone doc in sibling window")
	}
	if th.dh.active != child {
		t.Fatal("expected revealOpenFile to activate the window holding the file")
	}

	// onLocaleChanged refreshes menu, updates welcome title, and invalidates quick rank cache.
	th.dh.app.quick.ranked = "cached"
	child.app.quick.ranked = "cached"
	menuBefore := th.menuCalls
	th.dh.onLocaleChanged("en")
	if th.menuCalls <= menuBefore {
		t.Fatal("expected onLocaleChanged to refresh menus")
	}
	if th.welcome.title != locales.MsgWelcomeToSee() {
		t.Fatalf("welcome.title = %q, want %q", th.welcome.title, locales.MsgWelcomeToSee())
	}
	if th.dh.app.quick.ranked != "\x00" || child.app.quick.ranked != "\x00" {
		t.Fatal("expected onLocaleChanged to invalidate quick.ranked across all projects")
	}
}

func TestDesktopHostCloseChildWindowUnregistersRecentHook(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Load("")
	th := newTestDesktopHost(t, cfg)

	child := th.dh.openProject(dir)
	th.settle(2 * time.Second)

	primaryBefore := th.dh.app.recentRev.Peek()
	childBefore := child.app.recentRev.Peek()
	cfg.NotifyRecentChanged()
	if th.dh.app.recentRev.Peek() != primaryBefore+1 {
		t.Fatalf("primary recentRev = %d, want %d", th.dh.app.recentRev.Peek(), primaryBefore+1)
	}
	if child.app.recentRev.Peek() != childBefore+1 {
		t.Fatalf("child recentRev = %d, want %d", child.app.recentRev.Peek(), childBefore+1)
	}

	th.dh.closeChildWindow(child)
	if child.app.removeRecentHook != nil {
		t.Fatal("expected child.removeRecentHook to be cleared on closeChildWindow")
	}

	primaryAfterClose := th.dh.app.recentRev.Peek()
	childAfterClose := child.app.recentRev.Peek()
	cfg.NotifyRecentChanged()
	if th.dh.app.recentRev.Peek() != primaryAfterClose+1 {
		t.Fatalf("primary recentRev after close = %d, want %d", th.dh.app.recentRev.Peek(), primaryAfterClose+1)
	}
	if child.app.recentRev.Peek() != childAfterClose {
		t.Fatalf("closed child recentRev advanced from %d to %d; recentHook leaked", childAfterClose, child.app.recentRev.Peek())
	}
}

func TestCloseWorkspaceStopsTimersAndCancelsAsyncSubsystems(t *testing.T) {
	a := newApp(config.Load(""))
	t.Cleanup(a.closeLogs)

	var gitFired, symFired atomic.Int32
	gitTimerA := time.AfterFunc(time.Hour, func() { gitFired.Add(1) })
	gitTimerB := time.AfterFunc(time.Hour, func() { gitFired.Add(1) })
	t.Cleanup(func() {
		gitTimerA.Stop()
		gitTimerB.Stop()
	})
	a.git.refreshTimers = map[string]*time.Timer{
		"/repo-a": gitTimerA,
		"/repo-b": gitTimerB,
	}

	symTimer := time.AfterFunc(time.Hour, func() { symFired.Add(1) })
	t.Cleanup(func() { symTimer.Stop() })
	symCtx, symCancel := context.WithCancel(context.Background())
	t.Cleanup(symCancel)
	a.symbolHighlights.timer = symTimer
	a.symbolHighlights.cancel = symCancel

	outlineCtx, outlineCancel := context.WithCancel(context.Background())
	t.Cleanup(outlineCancel)
	a.outline.cancel = outlineCancel
	a.outline.loading = true

	a.closeWorkspace()

	if gitTimerA.Stop() || gitTimerB.Stop() {
		t.Fatal("expected closeWorkspace to stop all pending git.refreshTimers")
	}
	if len(a.git.refreshTimers) != 0 {
		t.Fatalf("a.git.refreshTimers = %v, want empty", a.git.refreshTimers)
	}
	if symTimer.Stop() {
		t.Fatal("expected closeWorkspace to stop pending symbolHighlights.timer")
	}
	if a.symbolHighlights.timer != nil || a.symbolHighlights.cancel != nil {
		t.Fatalf("expected symbolHighlights timer/cancel cleared, got timer=%v cancel=%v", a.symbolHighlights.timer != nil, a.symbolHighlights.cancel != nil)
	}
	if symCtx.Err() == nil {
		t.Fatal("expected closeWorkspace to cancel symbolHighlights context")
	}
	if a.outline.cancel != nil || a.outline.loading {
		t.Fatalf("expected outline cancel cleared and loading=false, got cancel=%v loading=%v", a.outline.cancel != nil, a.outline.loading)
	}
	if outlineCtx.Err() == nil {
		t.Fatal("expected closeWorkspace to cancel outline context")
	}
	if gitFired.Load() != 0 || symFired.Load() != 0 {
		t.Fatalf("unexpected timer callbacks fired: git=%d sym=%d", gitFired.Load(), symFired.Load())
	}
}
