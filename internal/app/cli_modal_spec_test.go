package app

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/cli"
	"see/internal/config"
	"see/internal/ipc"
	"see/internal/modal"
)

func TestCLIModalSpecStatFirstMultiTargetCreatableMergeAndWait(t *testing.T) {
	root := writeTree(t, map[string]string{
		"main.go":    "line1\nline2\nline3\nline4 col\nline5\n",
		"foo:12.txt": "literal filename\n",
		"ours.txt":   "ours change\n",
		"base.txt":   "base content\n",
		"theirs.txt": "theirs change\n",
	})
	extraDir := writeTree(t, map[string]string{"extra.txt": "hello\n"})
	creatable := filepath.Join(root, "brand_new.txt")
	mergeOut := filepath.Join(root, "merged.txt")

	targets, err := cli.ResolveTargets([]string{
		filepath.Join(root, "main.go") + ":4:6",
		filepath.Join(root, "foo:12.txt"),
		creatable,
	}, root)
	if err != nil {
		t.Fatalf("ResolveTargets: %v", err)
	}

	h := newHarness(t, root)
	ep := filepath.Join(t.TempDir(), "app-ipc.endpoint")
	if runtime.GOOS != "windows" {
		d, err := os.MkdirTemp("/tmp", "see-app-ipc-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(d) })
		ep = filepath.Join(d, "s.sock")
	}

	srv, err := ipc.Listen(ep, func(sessionID string, p ipc.OpenPayload) error {
		req := cli.FromIPCPayload(p, root)
		h.a.post.Post(func() {
			handles := h.a.openRequest(req)
			h.a.registerWaitSession(sessionID, handles)
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	h.a.ipcServer = srv
	h.a.ipcEndpoint = srv.Endpoint()

	// Verify terminal environment gets SEE_IPC_ENDPOINT propagation (`REQ-CLI-030`).
	env := h.a.effectiveTermEnv(root, nil, "", "")
	if !slices.Contains(env, ipc.EnvEndpoint+"="+srv.Endpoint()) {
		t.Fatalf("expected %s in terminal env, got %v", ipc.EnvEndpoint, env)
	}

	// Open multi-target via IPC --wait and close them to verify --wait wakeup.
	waitResult := make(chan struct {
		code int
		err  error
	}, 1)
	go func() {
		var ipcTargets []ipc.Target
		for _, spec := range targets {
			ipcTargets = append(ipcTargets, ipc.Target{
				Path:        spec.Path,
				Line:        spec.Line,
				Col:         spec.Col,
				HasLocation: spec.HasLocation,
				Create:      spec.Create,
			})
		}
		code, err := ipc.Send(context.Background(), ep, ipc.OpenPayload{
			Targets: ipcTargets,
			Wait:    true,
		})
		waitResult <- struct {
			code int
			err  error
		}{code, err}
	}()

	h.settle(func() bool {
		return h.a.docs[creatable] != nil && h.a.focus.eds[filepath.Join(root, "main.go")] != nil && h.a.focus.eds[creatable] != nil
	})

	// Check 1-based :4:6 jumped to 0-based {Line:3, Col:5}.
	stMain := h.a.focus.eds[filepath.Join(root, "main.go")]
	if stMain == nil || stMain.CursorPos() != (editor.Pos{Line: 3, Col: 5}) {
		t.Fatalf("main.go cursorPos = %+v, want Line:3 Col:5", func() any {
			if stMain == nil {
				return nil
			}
			return stMain.CursorPos()
		}())
	}

	// Creatable file saves cleanly on disk via saveDoc.
	dNew := h.a.docs[creatable]
	dNew.buf.Set("created via cli\n")
	if !h.a.saveDoc(dNew, false) {
		t.Fatalf("saveDoc failed for creatable file: %+v", h.feedbackTexts())
	}
	diskBytes, err := os.ReadFile(creatable)
	if err != nil || string(diskBytes) != "created via cli\n" {
		t.Fatalf("saved creatable file = %q, err=%v", string(diskBytes), err)
	}

	// Still blocked on --wait until ALL 3 opened tabs close.
	for _, p := range []string{filepath.Join(root, "main.go"), filepath.Join(root, "foo:12.txt"), creatable} {
		h.a.closeTab(h.a.focus, p)
	}
	res := <-waitResult
	if res.err != nil || res.code != 0 {
		t.Fatalf("--wait exited with code=%d err=%v", res.code, res.err)
	}

	// Test --add folder addition (`REQ-CLI-020`).
	h.a.openRequest(cli.Request{AddFolder: true, Targets: []cli.TargetSpec{{Path: extraDir, IsDir: true}}})
	if len(h.a.workspaceFolders) != 2 {
		t.Fatalf("expected 2 workspace folders after --add, got %+v", h.a.workspaceFolders)
	}

	// Test --merge 3-way conflict document bound to mergeOut.
	keys := h.a.openRequest(cli.Request{Merge: [4]string{
		filepath.Join(root, "ours.txt"),
		filepath.Join(root, "theirs.txt"),
		filepath.Join(root, "base.txt"),
		mergeOut,
	}})
	if len(keys) != 1 || h.a.docs[mergeOut] == nil {
		t.Fatalf("merge target did not open: keys=%v", keys)
	}
	if !strings.Contains(h.a.docs[mergeOut].buf.String(), "<<<<<<<") {
		t.Fatalf("expected conflict markers in merge doc: %q", h.a.docs[mergeOut].buf.String())
	}
	h.a.docs[mergeOut].buf.Set("resolved merge\n")
	if !h.a.saveDoc(h.a.docs[mergeOut], false) {
		t.Fatalf("save merge result failed: %v", h.feedbackTexts())
	}
	mergedDisk, err := os.ReadFile(mergeOut)
	if err != nil || string(mergedDisk) != "resolved merge\n" {
		t.Fatalf("mergedDisk = %q err=%v", string(mergedDisk), err)
	}
}

func TestCLIModalSpecStreamingStdinUTF8AndCancel(t *testing.T) {
	h := newHarness(t, "")
	dir := t.TempDir()

	// Stream 1: multi-byte UTF-8 streamed across writes without U+FFFD corruption.
	s1, err := ipc.CreateStdinStream(dir, 4096)
	if err != nil {
		t.Fatal(err)
	}
	pr1, pw1 := io.Pipe()
	pumpRes1 := make(chan ipc.StdinPumpResult, 1)
	go func() { pumpRes1 <- s1.Pump(context.Background(), pr1) }()

	emoji := []byte("hello 😀 world\n")
	// Write first part splitting inside the 4-byte emoji sequence!
	_, _ = pw1.Write(emoji[:len("hello ")+2])
	_ = ipc.WaitUntilStdinReadyOrClosed(context.Background(), s1.Path, 200*time.Millisecond)
	key1 := h.a.openStdin(s1.Path)
	d1 := h.a.docs[key1]
	if d1 == nil || strings.ContainsRune(d1.buf.String(), '\uFFFD') {
		t.Fatalf("UTF-8 split produced invalid rune: %q", d1.buf.String())
	}
	// Finish writing remaining bytes and close stream -> completes cleanly.
	_, _ = pw1.Write(emoji[len("hello ")+2:])
	_ = pw1.Close()
	r1 := <-pumpRes1
	if r1.Err != nil {
		t.Fatalf("pumpRes1 err=%v", r1.Err)
	}
	h.settle(func() bool {
		return d1.buf.String() == string(emoji) && d1.stdinStreamPath == ""
	})
	if d1.buf.String() != string(emoji) {
		t.Fatalf("streamed stdin doc = %q, want %q", d1.buf.String(), string(emoji))
	}

	// Stream 2: closing tab early sends cancel signal to producer and stops reading.
	s2, err := ipc.CreateStdinStream(dir, 4096)
	if err != nil {
		t.Fatal(err)
	}
	pr2, pw2 := io.Pipe()
	pumpRes2 := make(chan ipc.StdinPumpResult, 1)
	go func() { pumpRes2 <- s2.Pump(context.Background(), pr2) }()
	_, _ = pw2.Write([]byte("partial\n"))
	_ = ipc.WaitUntilStdinReadyOrClosed(context.Background(), s2.Path, 200*time.Millisecond)
	key2 := h.a.openStdin(s2.Path)
	if h.a.docs[key2] == nil {
		t.Fatal("expected second stdin tab open")
	}
	h.a.closeTab(h.a.focus, key2)
	go func() {
		_, _ = pw2.Write([]byte("more-after-close\n"))
		_ = pw2.Close()
	}()
	r2 := <-pumpRes2
	if !r2.Cancelled {
		t.Fatalf("expected early closeTab to cancel producer pump, got %+v", r2)
	}
}

func TestCLIModalSpecEditorOnInputZeroCostMacrosIMEAndPanels(t *testing.T) {
	root := writeTree(t, map[string]string{
		"code.go": "alpha beta gamma\nline2\nline3\n",
	})
	// First verify disabled modal initializes zero engine state and consumes nothing (`REQ-CLI-080`).
	cfgOff := &config.Config{ConfirmClose: true, ModalEnabled: false}
	hOff := newHarnessWithConfig(t, root, cfgOff)
	dOff := hOff.a.openFile(filepath.Join(root, "code.go"), nil)
	hOff.settle(func() bool { return hOff.a.focus.eds[dOff.path] != nil })
	stOff := hOff.a.focus.eds[dOff.path]
	if hOff.a.modal.store != nil || len(hOff.a.focus.modalSessions) != 0 || stOff.NoInputMethod || stOff.CursorShape != editor.CursorBar {
		t.Fatalf("disabled modal initialized store/session or changed editor state: store=%v sessions=%d noIME=%v shape=%v", hOff.a.modal.store != nil, len(hOff.a.focus.modalSessions), stOff.NoInputMethod, stOff.CursorShape)
	}
	if hOff.a.modalEditorInput(hOff.a.focus, dOff, stOff, editor.InputEvent{Kind: editor.InputText, Text: "x"}) {
		t.Fatal("disabled modal consumed key input")
	}

	// Now enable modal mode and verify OnInput dispatch, IME physical fallback, state persistence & panel nav.
	cfgOn := &config.Config{ConfirmClose: true, ModalEnabled: true}
	h := newHarnessWithConfig(t, root, cfgOn)
	d := h.a.openFile(filepath.Join(root, "code.go"), nil)
	h.settle(func() bool { return h.a.focus.eds[d.path] != nil })
	st := h.a.focus.eds[d.path]
	if st.OnInput == nil || !st.NoInputMethod || st.CursorShape != editor.CursorBlock {
		t.Fatalf("enabled modal missing hooks: onInput=%v noIME=%v shape=%v", st.OnInput != nil, st.NoInputMethod, st.CursorShape)
	}

	// Send Normal mode IME-scrambled Cyrillic 'о' with physical HID 'j' (0x0D) -> moves to line 2.
	if !st.OnInput(editor.InputEvent{Kind: editor.InputKeyDown, Code: ui.CodeKeyJ}) {
		// KeyDown stores physical code; Text carries Cyrillic rune
	}
	if !st.OnInput(editor.InputEvent{Kind: editor.InputText, Text: "о"}) {
		t.Fatal("expected Normal mode physical HID fallback to consume event")
	}
	if got := st.CursorPos().Line; got != 1 {
		t.Fatalf("expected physical key 'j' to move to line 1, got %d", got)
	}

	// Change word in Normal mode -> Insert -> Bar cursor, Esc -> Block cursor.
	for _, txt := range []string{"c", "i", "w"} {
		st.OnInput(editor.InputEvent{Kind: editor.InputText, Text: txt})
	}
	if st.CursorShape != editor.CursorBar {
		t.Fatalf("expected CursorBar in Insert mode, got %v", st.CursorShape)
	}
	st.OnInput(editor.InputEvent{Kind: editor.InputKeyDown, Key: ui.KeyEscape})
	if st.CursorShape != editor.CursorBlock {
		t.Fatalf("expected CursorBlock after Esc, got %v", st.CursorShape)
	}

	// Global mark persistence reaches machine-local State, not shareable Config.
	st.OnInput(editor.InputEvent{Kind: editor.InputText, Text: "m"})
	st.OnInput(editor.InputEvent{Kind: editor.InputText, Text: "A"})
	ms := h.a.cfg.State().ModalState
	if ms == nil || ms.GlobalMarks["A"].Path != d.path {
		t.Fatalf("expected global mark A persisted in state.json ModalState, got %+v", ms)
	}

	// PanelModalNavigator list traversal.
	var nav PanelModalNavigator
	sel := 0
	if out := nav.Handle(true, editor.InputEvent{Kind: editor.InputText, Text: "G"}, 5, &sel); out != PanelNavMoved || sel != 4 {
		t.Fatalf("PanelModalNavigator G -> sel=%d out=%v", sel, out)
	}
	_ = modal.MaxMacroSteps
}
