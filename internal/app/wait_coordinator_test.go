package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"see/internal/cli"
	"see/internal/config"
	"see/internal/datadir"
	"see/internal/ipc"
)

func testAppIPCEndpoint(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return filepath.Join(t.TempDir(), "app-wait.endpoint")
	}
	d, err := os.MkdirTemp("/tmp", "see-app-w-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return filepath.Join(d, "s.sock")
}

func isolateTestDataDir(t *testing.T) {
	t.Helper()
	base := t.TempDir()
	t.Cleanup(datadir.SetForTest(&datadir.Root{
		Portable: true,
		Base:     base,
		Config:   filepath.Join(base, "config"),
		Cache:    filepath.Join(base, "cache"),
	}))
}

func startWaitTestServer(t *testing.T, coord *WaitCoordinator, onOpen func(sessionID string, req ipc.OpenPayload)) (string, *ipc.Server) {
	t.Helper()
	ep := testAppIPCEndpoint(t)
	srv, err := ipc.Listen(ep, func(sessionID string, req ipc.OpenPayload) error {
		if onOpen != nil {
			onOpen(sessionID, req)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	coord.SetServer(srv)
	return ep, srv
}

type waitOutcome struct {
	code int
	err  error
}

func sendWaitAsync(ep string, req ipc.OpenPayload) <-chan waitOutcome {
	ch := make(chan waitOutcome, 1)
	go func() {
		req.Wait = true
		c, e := ipc.Send(context.Background(), ep, req)
		ch <- waitOutcome{c, e}
	}()
	return ch
}

func assertStillWaiting(t *testing.T, ch <-chan waitOutcome, label string) {
	t.Helper()
	select {
	case got := <-ch:
		t.Fatalf("%s: --wait exited prematurely with code=%d err=%v", label, got.code, got.err)
	case <-time.After(40 * time.Millisecond):
	}
}

func assertWaitCompleted(t *testing.T, ch <-chan waitOutcome, label string) {
	t.Helper()
	select {
	case got := <-ch:
		if got.err != nil || got.code != 0 {
			t.Fatalf("%s: --wait exited with code=%d err=%v, want code=0 err=nil", label, got.code, got.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("%s: timed out waiting for --wait completion", label)
	}
}

func TestWaitCoordinatorDocIdentityAcrossSaveAsRenameAndDirtyClose(t *testing.T) {
	isolateTestDataDir(t)
	root := writeTree(t, map[string]string{
		"orig.go": "package main\n",
	})
	h := newHarness(t, root)
	coord := NewWaitCoordinator(nil)
	h.a.waitCoord = coord

	ep, srv := startWaitTestServer(t, coord, func(sessionID string, req ipc.OpenPayload) {
		parsed := cli.FromIPCPayload(req, root)
		h.a.post.Post(func() {
			handles := h.a.openRequest(parsed)
			coord.RegisterSession(sessionID, handles)
		})
	})
	h.a.ipcServer = srv

	// 1. Rename a waited file: wait handle stays bound by *doc identity.
	origPath := filepath.Join(root, "orig.go")
	renamedPath := filepath.Join(root, "moved.go")
	waitRename := sendWaitAsync(ep, ipc.OpenPayload{
		Targets: []ipc.Target{{Path: origPath}},
	})
	h.settle(func() bool { return h.a.docs[origPath] != nil && h.a.focus.eds[origPath] != nil })

	if err := os.Rename(origPath, renamedPath); err != nil {
		t.Fatal(err)
	}
	h.a.renamed(origPath, renamedPath)
	if h.a.docs[renamedPath] == nil || h.a.docs[origPath] != nil {
		t.Fatalf("rename did not update docs map: orig=%v moved=%v", h.a.docs[origPath], h.a.docs[renamedPath])
	}
	assertStillWaiting(t, waitRename, "after file rename")
	h.a.closeTab(h.a.focus, renamedPath)
	assertWaitCompleted(t, waitRename, "after closing renamed file")

	// 2. Stdin untitled buffer -> dirty-close prompt -> Cancel keeps wait active -> Save As closes updated path and completes wait.
	stream, err := ipc.CreateStdinStream(t.TempDir(), 4096)
	if err != nil {
		t.Fatal(err)
	}
	_ = stream.Pump(context.Background(), strings.NewReader("draft from stdin\n"))
	waitStdin := sendWaitAsync(ep, ipc.OpenPayload{
		StdinFile:      stream.Path,
		StdinStreaming: true,
	})
	var draftPath string
	h.settle(func() bool {
		for p, d := range h.a.docs {
			if d.untitled {
				draftPath = p
				return true
			}
		}
		return false
	})
	d := h.a.docs[draftPath]
	d.buf.Set("edited draft from stdin\n")

	// Trigger dirty-close prompt and Cancel -> tab stays open, wait stays active.
	h.host.confirm = func(string) (int, error) { return 2, nil } // Cancel
	h.a.closeTab(h.a.focus, draftPath)
	h.settle(func() bool { return h.a.confirm.Get() == nil })
	if h.a.docs[draftPath] == nil {
		t.Fatal("Cancel on dirty-close closed the tab")
	}
	assertStillWaiting(t, waitStdin, "after dirty-close Cancel")

	// Trigger dirty-close prompt and Save -> saveUntitled rewrites d.path -> continuation closes updated path -> wait exits 0.
	savedPath := filepath.Join(root, "saved_stdin.txt")
	h.host.newFile = func(string, string) (string, error) { return savedPath, nil }
	h.host.confirm = func(string) (int, error) { return 0, nil } // Save
	h.a.closeTab(h.a.focus, draftPath)
	h.settle(func() bool {
		return h.a.confirm.Get() == nil && h.a.docs[draftPath] == nil && h.a.docs[savedPath] == nil
	})
	assertWaitCompleted(t, waitStdin, "after dirty-close Save As on stdin draft")
	savedBytes, err := os.ReadFile(savedPath)
	if err != nil || string(savedBytes) != "edited draft from stdin\n" {
		t.Fatalf("saved stdin file = %q, err=%v", string(savedBytes), err)
	}
}

func TestWaitCoordinatorSplitCopyPreviewAndMoveTab(t *testing.T) {
	isolateTestDataDir(t)
	root := writeTree(t, map[string]string{
		"readme.md": "# Hello\n",
	})
	h := newHarness(t, root)
	coord := NewWaitCoordinator(nil)
	h.a.waitCoord = coord

	ep, srv := startWaitTestServer(t, coord, func(sessionID string, req ipc.OpenPayload) {
		parsed := cli.FromIPCPayload(req, root)
		h.a.post.Post(func() {
			handles := h.a.openRequest(parsed)
			coord.RegisterSession(sessionID, handles)
		})
	})
	h.a.ipcServer = srv

	mdPath := filepath.Join(root, "readme.md")
	waitCh := sendWaitAsync(ep, ipc.OpenPayload{
		Targets: []ipc.Target{{Path: mdPath}},
	})
	h.settle(func() bool { return h.a.docs[mdPath] != nil && h.a.focus.eds[mdPath] != nil })

	// Split copy into a second group.
	g1 := h.a.focus
	g2 := h.a.splitBeside(g1, sideRight)
	g2.addTab(mdPath, 0)
	h.a.activateIn(g2, mdPath)
	h.a.showLoaded(g2, h.a.docs[mdPath])

	// Open Markdown preview tab in g1.
	previewKey := markdownTab(mdPath)
	g1.addTab(previewKey, len(g1.order))

	// Closing preview keeps --wait active.
	h.a.closeTab(g1, previewKey)
	assertStillWaiting(t, waitCh, "after closing markdown preview")

	// Closing split copy in g2 keeps --wait active.
	h.a.closeTab(g2, mdPath)
	assertStillWaiting(t, waitCh, "after closing split copy")

	// Moving tab to a new split group preserves --wait.
	gNew := h.a.splitBeside(g1, sideRight)
	h.a.moveTab(g1, mdPath, gNew, sideNone, 0)
	assertStillWaiting(t, waitCh, "after moving tab across split groups")

	// Closing the last remaining tab completes --wait.
	h.a.closeTab(gNew, mdPath)
	assertWaitCompleted(t, waitCh, "after closing last tab for doc")
}

func TestWaitCoordinatorAsyncDirDiff(t *testing.T) {
	isolateTestDataDir(t)
	dirA := writeTree(t, map[string]string{
		"a.txt": "alpha\n",
		"b.txt": "beta\n",
	})
	dirB := writeTree(t, map[string]string{
		"a.txt": "alpha changed\n",
		"b.txt": "beta changed\n",
	})
	dirSame := writeTree(t, map[string]string{
		"a.txt": "alpha\n",
		"b.txt": "beta\n",
	})

	h := newHarness(t, "")
	coord := NewWaitCoordinator(nil)
	h.a.waitCoord = coord

	ep, srv := startWaitTestServer(t, coord, func(sessionID string, req ipc.OpenPayload) {
		parsed := cli.FromIPCPayload(req, "")
		h.a.post.Post(func() {
			handles := h.a.openRequest(parsed)
			coord.RegisterSession(sessionID, handles)
		})
	})
	h.a.ipcServer = srv

	// 1. Directory diff with 2 text diffs binds to per-file diff tabs.
	waitDiff := sendWaitAsync(ep, ipc.OpenPayload{
		Diff: [2]string{dirA, dirB},
	})
	h.settle(func() bool { return len(h.a.focus.diffs) == 2 })
	assertStillWaiting(t, waitDiff, "while both dir diff tabs are open")

	var keys []string
	for k := range h.a.focus.diffs {
		keys = append(keys, k)
	}
	h.a.closeTab(h.a.focus, keys[0])
	assertStillWaiting(t, waitDiff, "after closing first of two dir diff tabs")

	h.a.closeTab(h.a.focus, keys[1])
	assertWaitCompleted(t, waitDiff, "after closing second dir diff tab")

	// 2. Directory diff with zero text diffs completes immediately.
	waitEmpty := sendWaitAsync(ep, ipc.OpenPayload{
		Diff: [2]string{dirA, dirSame},
	})
	h.settle(func() bool { return len(h.feedback) > 0 })
	assertWaitCompleted(t, waitEmpty, "zero-diff directory diff")
}

func TestWaitCoordinatorWorkspaceCloseAndMultiWindowQuitFlush(t *testing.T) {
	isolateTestDataDir(t)
	root1 := writeTree(t, map[string]string{"one.go": "package one\n"})
	root2 := writeTree(t, map[string]string{"two.go": "package two\n"})

	h1 := newHarness(t, root1)
	h2 := newHarness(t, root2)
	coord := NewWaitCoordinator(nil)
	h1.a.waitCoord = coord
	h2.a.waitCoord = coord

	ep, srv := startWaitTestServer(t, coord, func(sessionID string, req ipc.OpenPayload) {
		parsed := cli.FromIPCPayload(req, "")
		if strings.HasPrefix(parsed.Path, root2) {
			h2.a.post.Post(func() {
				handles := h2.a.openRequest(parsed)
				coord.RegisterSession(sessionID, handles)
			})
			return
		}
		h1.a.post.Post(func() {
			handles := h1.a.openRequest(parsed)
			coord.RegisterSession(sessionID, handles)
		})
	})
	h1.a.ipcServer = srv
	h2.a.ipcServer = srv

	// 1. Directory --wait completes on closeWorkspace (Close Folder / window close / switch).
	waitDir := sendWaitAsync(ep, ipc.OpenPayload{
		Targets: []ipc.Target{{Path: root1}},
	})
	h1.settle(func() bool {
		coord.mu.Lock()
		defer coord.mu.Unlock()
		return len(coord.sessions) == 1
	})
	assertStillWaiting(t, waitDir, "while directory workspace is open")
	h1.a.closeWorkspace()
	assertWaitCompleted(t, waitDir, "after closeWorkspace")

	// Reopen root1 and start --wait sessions in BOTH primary and child windows.
	h1.a.openWorkspace(root1)
	f1 := filepath.Join(root1, "one.go")
	f2 := filepath.Join(root2, "two.go")
	waitPrimary := sendWaitAsync(ep, ipc.OpenPayload{Targets: []ipc.Target{{Path: f1}}})
	waitChild := sendWaitAsync(ep, ipc.OpenPayload{Targets: []ipc.Target{{Path: f2}}})
	h1.settle(func() bool { return h1.a.docs[f1] != nil })
	h2.settle(func() bool { return h2.a.docs[f2] != nil })

	// Clean OnWillQuit ordering: CompleteAll(0) -> WaitFlushed -> single Close().
	coord.CompleteAll(0)
	srv.WaitFlushed(2 * time.Second)
	_ = srv.Close()

	assertWaitCompleted(t, waitPrimary, "primary window on clean quit")
	assertWaitCompleted(t, waitChild, "child window on clean quit")

	// Host crash (Close without CompleteAll) still yields ErrHostDisconnected.
	crashCoord := NewWaitCoordinator(nil)
	h3 := newHarness(t, root1)
	h3.a.waitCoord = crashCoord
	epCrash, srvCrash := startWaitTestServer(t, crashCoord, func(sessionID string, req ipc.OpenPayload) {
		parsed := cli.FromIPCPayload(req, root1)
		h3.a.post.Post(func() {
			handles := h3.a.openRequest(parsed)
			crashCoord.RegisterSession(sessionID, handles)
		})
	})
	h3.a.ipcServer = srvCrash
	waitCrash := sendWaitAsync(epCrash, ipc.OpenPayload{Targets: []ipc.Target{{Path: f1}}})
	h3.settle(func() bool { return h3.a.docs[f1] != nil })
	_ = srvCrash.Close()
	gotCrash := <-waitCrash
	if gotCrash.code == 0 || !errors.Is(gotCrash.err, ipc.ErrHostDisconnected) {
		t.Fatalf("expected ErrHostDisconnected on host crash, got code=%d err=%v", gotCrash.code, gotCrash.err)
	}
}

func TestIPCRoutingActiveWindowMultiTargetOrderAndCanonicalRoots(t *testing.T) {
	isolateTestDataDir(t)
	rootA := writeTree(t, map[string]string{"a.go": "package a\n", "b.go": "package b\n"})
	rootB := writeTree(t, map[string]string{"c.go": "package c\n"})
	extraDir := writeTree(t, map[string]string{"extra.txt": "hi\n"})
	wsFile := filepath.Join(t.TempDir(), "multi.code-workspace")
	if err := os.WriteFile(wsFile, []byte(`{"folders":[{"path":"`+filepath.ToSlash(rootA)+`"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{}
	cfg.SetBetaEnabled(config.BetaMultiRootWorkspaces, true)
	hPrimary := newHarnessWithConfig(t, rootA, cfg)
	hChild := newHarnessWithConfig(t, rootB, cfg)
	t.Cleanup(hPrimary.a.localHistoryWrites.Wait)
	t.Cleanup(hChild.a.localHistoryWrites.Wait)
	coord := NewWaitCoordinator(nil)
	hPrimary.a.waitCoord = coord
	hChild.a.waitCoord = coord

	pWin := &fakeProjectWindowHost{}
	cWin := &fakeProjectWindowHost{}
	primary := &projectWindow{app: hPrimary.a, win: pWin}
	child := &projectWindow{app: hChild.a, win: cWin}
	projects := []*projectWindow{primary, child}

	var openedProjects []string
	ctx := ipcRouteContext{
		projects:  projects,
		primary:   primary,
		active:    child, // child window is active
		waitCoord: coord,
		openProject: func(path string, forceNew bool) *projectWindow {
			openedProjects = append(openedProjects, path)
			hNew := newHarnessWithConfig(t, path, cfg)
			t.Cleanup(hNew.a.localHistoryWrites.Wait)
			hNew.a.waitCoord = coord
			pw := &projectWindow{app: hNew.a, win: &fakeProjectWindowHost{}}
			projects = append(projects, pw)
			return pw
		},
	}

	// 1. --add routes to active (child), not primary.
	target := routeIPCRequest(ctx, "", cli.Request{
		AddFolder: true,
		Targets:   []cli.TargetSpec{{Path: extraDir, IsDir: true}},
	})
	if target != child {
		t.Fatalf("--add routed to %v, want active child", target)
	}
	if len(hChild.a.workspaceFolders) != 2 || len(hPrimary.a.workspaceFolders) != 1 {
		t.Fatalf("--add modified wrong window: primary=%d child=%d", len(hPrimary.a.workspaceFolders), len(hChild.a.workspaceFolders))
	}
	hChild.settle(func() bool { d := hChild.a.dirs[extraDir]; return d != nil && d.loaded })

	// 2. --diff routes to active (child).
	target = routeIPCRequest(ctx, "", cli.Request{
		Diff: [2]string{filepath.Join(rootA, "a.go"), filepath.Join(rootA, "b.go")},
	})
	if target != child || len(hChild.a.focus.diffs) != 1 {
		t.Fatalf("--diff did not route to active child: target=%v diffs=%d", target, len(hChild.a.focus.diffs))
	}

	// 3. .code-workspace routes via openProject when primary already has a folder.
	target = routeIPCRequest(ctx, "", cli.Request{
		Path:    wsFile,
		Targets: []cli.TargetSpec{{Path: wsFile}},
	})
	if len(openedProjects) != 1 || openedProjects[0] != wsFile || target.app.workspaceID != wsFile {
		t.Fatalf(".code-workspace routing failed: opened=%v wsID=%q", openedProjects, target.app.workspaceID)
	}

	// 4. Multi-target [file, dir] opens dir BEFORE file so file is not wiped.
	hOrder := newHarness(t, "")
	t.Cleanup(hOrder.a.localHistoryWrites.Wait)
	fA := filepath.Join(rootA, "a.go")
	handles := hOrder.a.openRequest(cli.Request{
		Targets: []cli.TargetSpec{
			{Path: fA},
			{Path: rootA, IsDir: true},
		},
	})
	if len(handles) != 1 || hOrder.a.root != rootA || hOrder.a.docs[fA] == nil {
		t.Fatalf("multi-target [file, dir] wiped file: root=%q doc=%v handles=%v", hOrder.a.root, hOrder.a.docs[fA], handles)
	}
	hOrder.settle(func() bool {
		dir := hOrder.a.dirs[rootA]
		doc := hOrder.a.docs[fA]
		return dir != nil && dir.loaded && doc != nil && !doc.loading
	})

	// 5. openCLITarget with dirty standalone doc in folderless window does not drop target file.
	hStandalone := newHarness(t, "")
	t.Cleanup(hStandalone.a.localHistoryWrites.Wait)
	hStandalone.a.newFile()
	for _, d := range hStandalone.a.docs {
		d.buf.Set("dirty standalone\n")
	}
	id := hStandalone.a.openCLITarget(cli.TargetSpec{Path: fA})
	if id == 0 || hStandalone.a.docs[fA] == nil {
		t.Fatalf("openCLITarget dropped target file with dirty standalone doc: id=%v doc=%v", id, hStandalone.a.docs[fA])
	}
	hStandalone.settle(func() bool { doc := hStandalone.a.docs[fA]; return doc != nil && !doc.loading })
}

func TestFolderlessPrimaryCloseAndWelcomeCloseGuard(t *testing.T) {
	isolateTestDataDir(t)
	a, w, mainWin, welcomeWin := newTestWindows(t)
	coord := NewWaitCoordinator(nil)
	a.waitCoord = coord

	sessCh := make(chan string, 1)
	ep, srv := startWaitTestServer(t, coord, func(sessionID string, req ipc.OpenPayload) {
		sessCh <- sessionID
	})
	a.ipcServer = srv

	waitCh := sendWaitAsync(ep, ipc.OpenPayload{Targets: []ipc.Target{{Path: "/tmp/standalone.txt"}}})
	sessionID := <-sessCh
	d := &doc{path: "/tmp/standalone.txt"}
	a.docs[d.path] = d
	a.focus.addTab(d.path, 0)
	a.showWelcome.Set(false)
	coord.RegisterSession(sessionID, []waitHandleID{a.trackWaitDoc(d)})
	w.sync()
	if !mainWin.shown || welcomeWin.shown {
		t.Fatalf("folderless standalone: main=%v welcome=%v", mainWin.shown, welcomeWin.shown)
	}

	// Closing Welcome on Linux/Windows (keepRunning=false) while standalone tabs exist must NOT quit.
	a.showWelcome.Set(true)
	w.sync()
	if quit := w.closeWelcome(false); quit {
		t.Fatal("closeWelcome(false) requested quit while folderless primary had standalone tabs")
	}

	// Closing folderless primary window closes standalone tabs, completes --wait, and returns to Welcome.
	w.closeMain()
	if len(a.docs) != 0 || a.hasTabs() {
		t.Fatalf("closeMain did not close standalone tabs: docs=%d hasTabs=%v", len(a.docs), a.hasTabs())
	}
	if mainWin.shown || !welcomeWin.shown {
		t.Fatalf("after closeMain: main=%v welcome=%v, want false/true", mainWin.shown, welcomeWin.shown)
	}
	assertWaitCompleted(t, waitCh, "after closing folderless primary window")

	// Closing Welcome on Linux/Windows when child window exists (keepRunning=true) must NOT quit.
	if quit := w.closeWelcome(true); quit {
		t.Fatal("closeWelcome(true) requested quit when child window is open")
	}
	// Closing Welcome on Linux/Windows when no tabs and no child windows exist DOES quit.
	if quit := w.closeWelcome(false); !quit {
		t.Fatal("closeWelcome(false) did not quit when no tabs and no child windows exist")
	}
}
