package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/config"
	"see/internal/modal"
)

func sendModalText(st *editor.State, s string) {
	for _, r := range s {
		switch r {
		case '\x1b':
			st.OnInput(editor.InputEvent{Kind: editor.InputKeyDown, Key: ui.KeyEscape})
		case '\n':
			st.OnInput(editor.InputEvent{Kind: editor.InputKeyDown, Key: ui.KeyEnter})
		default:
			st.OnInput(editor.InputEvent{Kind: editor.InputText, Text: string(r)})
		}
	}
}

func TestModalSessionIsolationAcrossTabsAndSplitPanes(t *testing.T) {
	root := writeTree(t, map[string]string{
		"a.txt": "alpha beta gamma\nline two of a\n",
		"b.txt": "first line of b\nsecond line of b\n",
	})
	cfg := &config.Config{ConfirmClose: true, ModalEnabled: true}
	h := newHarnessWithConfig(t, root, cfg)

	dA := h.a.openFile(filepath.Join(root, "a.txt"), nil)
	dB := h.a.openFile(filepath.Join(root, "b.txt"), nil)
	h.settle(func() bool {
		return h.a.focus.eds[dA.path] != nil && h.a.focus.eds[dB.path] != nil
	})
	g := h.a.focus
	stA := g.eds[dA.path]
	stB := g.eds[dB.path]

	// Activate Tab A, move right and enter Visual mode.
	h.a.activateIn(g, dA.path)
	sendModalText(stA, "llllvll")
	if got := g.modalSessions[dA.path].Mode(); got != modal.ModeVisualChar {
		t.Fatalf("Tab A mode = %v, want ModeVisualChar", got)
	}

	// Switch to Tab B: must start in Normal mode, and pressing 'd' must NOT delete using Tab A's visualAnchor.
	h.a.activateIn(g, dB.path)
	if got := g.modalSessions[dB.path].Mode(); got != modal.ModeNormal {
		t.Fatalf("Tab B mode = %v, want ModeNormal", got)
	}
	if stB.CursorShape != editor.CursorBlock || !stB.NoInputMethod {
		t.Fatalf("Tab B visual state not synced: shape=%v noIME=%v", stB.CursorShape, stB.NoInputMethod)
	}
	sendModalText(stB, "d")
	if got := g.modalSessions[dB.path].Mode(); got != modal.ModeOperatorPending {
		t.Fatalf("Tab B mode after d = %v, want ModeOperatorPending", got)
	}
	if dB.buf.String() != "first line of b\nsecond line of b\n" {
		t.Fatalf("Tab B text corrupted by Tab A visual state: %q", dB.buf.String())
	}
	if stB.CursorShape != editor.CursorUnderline {
		t.Fatalf("Tab B cursor shape in OP-PENDING = %v, want CursorUnderline", stB.CursorShape)
	}

	// Switch back to Tab A: Tab A keeps its Visual mode and syncs CursorBlock.
	h.a.activateIn(g, dA.path)
	if got := g.modalSessions[dA.path].Mode(); got != modal.ModeVisualChar {
		t.Fatalf("Tab A lost its modal mode: %v", got)
	}
	if stA.CursorShape != editor.CursorBlock || !stA.NoInputMethod {
		t.Fatalf("Tab A visual state not synced on return: shape=%v noIME=%v", stA.CursorShape, stA.NoInputMethod)
	}
	sendModalText(stA, "\x1b")

	// Yank line in Tab A into register "a, switch to Tab B, cancel OP-PENDING and paste from shared store.
	sendModalText(stA, `0"ayy`)
	h.a.activateIn(g, dB.path)
	sendModalText(stB, "\x1b0\"ap")
	if !strings.Contains(dB.buf.String(), "alpha beta gamma\n") {
		t.Fatalf("Tab B failed to paste shared register a: %q", dB.buf.String())
	}
	if ms := h.a.cfg.State().ModalState; ms == nil || ms.Registers["a"] != "alpha beta gamma\n" {
		t.Fatalf("shared register not persisted to state.json ModalState: %+v", ms)
	}

	// Split Tab A into two panes viewing the same file: modal sessions must remain independent.
	h.a.activateIn(g, dA.path)
	h.a.splitActive(sideRight)
	right := h.a.focus
	h.settle(func() bool { return right.eds[dA.path] != nil })
	stLeft := g.eds[dA.path]
	stRight := right.eds[dA.path]

	// Put left pane in Insert mode; right pane must stay Normal.
	h.a.requestGroupFocus(g)
	sendModalText(stLeft, "i")
	if g.modalSessions[dA.path].Mode() != modal.ModeInsert || stLeft.CursorShape != editor.CursorBar || stLeft.NoInputMethod {
		t.Fatalf("left pane Insert state mismatch: mode=%v shape=%v noIME=%v", g.modalSessions[dA.path].Mode(), stLeft.CursorShape, stLeft.NoInputMethod)
	}
	if right.modalSessions[dA.path].Mode() != modal.ModeNormal {
		t.Fatalf("right pane mode leaked from left pane: %v", right.modalSessions[dA.path].Mode())
	}

	// Focus right pane and verify cursor/IME sync; focus back to left pane and verify Insert cursor/IME sync.
	h.a.requestGroupFocus(right)
	if stRight.CursorShape != editor.CursorBlock || !stRight.NoInputMethod {
		t.Fatalf("right pane visual state mismatch on focus: shape=%v noIME=%v", stRight.CursorShape, stRight.NoInputMethod)
	}
	h.a.requestGroupFocus(g)
	if stLeft.CursorShape != editor.CursorBar || stLeft.NoInputMethod {
		t.Fatalf("left pane visual state mismatch on focus return: shape=%v noIME=%v", stLeft.CursorShape, stLeft.NoInputMethod)
	}

	// Closing Tab B deletes its modal session entry from g.modalSessions.
	h.a.forceCloseTab(g, dB.path)
	if _, ok := g.modalSessions[dB.path]; ok {
		t.Fatal("expected closeTab to delete modalSessions entry for closed tab")
	}
}

func TestModalExternalReloadResetsAllEditorSessionsForDoc(t *testing.T) {
	root := writeTree(t, map[string]string{
		"reload.txt": "0123456789abcdefghijklmnopqrstuvwxyz\nsecond line with lots of text\n",
	})
	cfg := &config.Config{ConfirmClose: true, ModalEnabled: true}
	h := newHarnessWithConfig(t, root, cfg)

	d := h.a.openFile(filepath.Join(root, "reload.txt"), nil)
	h.settle(func() bool { return h.a.focus.eds[d.path] != nil })
	left := h.a.focus
	h.a.splitActive(sideRight)
	right := h.a.focus
	h.settle(func() bool { return right.eds[d.path] != nil })

	// Put both panes into Visual mode near the end of the file.
	sendModalText(left.eds[d.path], "G$v")
	sendModalText(right.eds[d.path], "G$v")
	if left.modalSessions[d.path].Mode() != modal.ModeVisualChar || right.modalSessions[d.path].Mode() != modal.ModeVisualChar {
		t.Fatalf("expected both panes in Visual mode, got left=%v right=%v", left.modalSessions[d.path].Mode(), right.modalSessions[d.path].Mode())
	}

	// Externally shorten the file and reload.
	if err := os.WriteFile(d.path, []byte("tiny\n"), 0600); err != nil {
		t.Fatal(err)
	}
	h.a.reloadDoc(d)
	h.settle(func() bool { return d.buf.String() == "tiny\n" })

	for name, g := range map[string]*group{"left": left, "right": right} {
		sess := g.modalSessions[d.path]
		st := g.eds[d.path]
		if sess.Mode() != modal.ModeNormal {
			t.Fatalf("%s session mode after reload = %v, want ModeNormal", name, sess.Mode())
		}
		if st.CursorShape != editor.CursorBlock || !st.NoInputMethod {
			t.Fatalf("%s visual state after reload: shape=%v noIME=%v", name, st.CursorShape, st.NoInputMethod)
		}
	}

	// Pressing 'd' after reload enters OperatorPending rather than deleting with stale visualAnchor.
	sendModalText(left.eds[d.path], "d")
	if d.buf.String() != "tiny\n" {
		t.Fatalf("buffer corrupted after reload + d: %q", d.buf.String())
	}
}

func TestModalExSaveAndSaveQuitUntitledAndCancel(t *testing.T) {
	root := writeTree(t, map[string]string{"keep.txt": "keep\n"})
	cfg := &config.Config{ConfirmClose: true, ModalEnabled: true}
	h := newHarnessWithConfig(t, root, cfg)
	h.open("keep.txt")

	// 1. :w on an untitled document opens Save As, migrates modal session, and does not write to draftDir.
	h.a.newFile()
	draft1 := h.a.docs[h.a.activePath()]
	oldPath1 := draft1.path
	draftCache1 := draft1.cache
	draft1.buf.Set("hello untitled\n")
	g := h.a.focus
	h.settle(func() bool { return g.eds[oldPath1] != nil })
	st1 := g.eds[oldPath1]
	sess1 := h.a.modalSessionFor(g, oldPath1)

	dest1 := filepath.Join(root, "saved_w.txt")
	pickCalled := 0
	h.host.newFile = func(string, string) (string, error) {
		pickCalled++
		return dest1, nil
	}
	sendModalText(st1, ":w\n")
	h.settle(func() bool { return !draft1.saving && !draft1.untitled })
	h.settleFrames(func() bool {
		draftCache1.mu.Lock()
		defer draftCache1.mu.Unlock()
		return draftCache1.removed
	})

	if pickCalled != 1 {
		t.Fatalf("expected Save As picker to be called once for :w, got %d", pickCalled)
	}
	if _, err := os.Stat(oldPath1); !os.IsNotExist(err) {
		t.Fatalf("expected :w not to leave untitled file written at draft path %q: err=%v", oldPath1, err)
	}
	disk1, err := os.ReadFile(dest1)
	if err != nil || string(disk1) != "hello untitled\n" {
		t.Fatalf("saved_w.txt = %q, err=%v", string(disk1), err)
	}
	if g.modalSessions[oldPath1] != nil || g.modalSessions[dest1] != sess1 {
		t.Fatalf("expected modal session migrated from %q to %q", oldPath1, dest1)
	}

	// 2. :wq on an untitled document when Save As is canceled leaves the tab open.
	h.a.newFile()
	draft2 := h.a.docs[h.a.activePath()]
	oldPath2 := draft2.path
	draft2.buf.Set("cancel then save\n")
	h.settle(func() bool { return g.eds[oldPath2] != nil })
	st2 := g.eds[oldPath2]

	h.host.newFile = func(string, string) (string, error) { return "", nil }
	sendModalText(st2, ":wq\n")
	h.settle(func() bool { return !draft2.saving })

	if !g.has(oldPath2) || !draft2.untitled {
		t.Fatalf("expected canceled :wq to keep untitled tab open: has=%v untitled=%v", g.has(oldPath2), draft2.untitled)
	}

	// 3. :wq on an untitled document when Save As succeeds saves to destination and closes the tab.
	dest2 := filepath.Join(root, "saved_wq.txt")
	h.host.newFile = func(string, string) (string, error) { return dest2, nil }
	sendModalText(st2, ":wq\n")
	h.settle(func() bool { return !g.has(dest2) && !g.has(oldPath2) && h.a.docs[dest2] == nil })

	disk2, err := os.ReadFile(dest2)
	if err != nil || string(disk2) != "cancel then save\n" {
		t.Fatalf("saved_wq.txt = %q, err=%v", string(disk2), err)
	}
	if _, ok := g.modalSessions[dest2]; ok {
		t.Fatal("expected :wq to clean up modalSessions entry after closing saved tab")
	}
}

func TestModalExForceQuitVsQuit(t *testing.T) {
	root := writeTree(t, map[string]string{
		"dirty.txt": "original\n",
	})
	cfg := &config.Config{ConfirmClose: true, ModalEnabled: true}
	h := newHarnessWithConfig(t, root, cfg)

	d := h.a.openFile(filepath.Join(root, "dirty.txt"), nil)
	h.settle(func() bool { return h.a.focus.eds[d.path] != nil })
	left := h.a.focus
	stLeft := left.eds[d.path]
	d.buf.Set("unsaved edit\n")

	// :q on a dirty tab must prompt via guardDirty and keep the tab open.
	sendModalText(stLeft, ":q\n")
	if h.a.confirm.Get() == nil || !left.has(d.path) {
		t.Fatalf("expected :q on dirty tab to trigger guardDirty and keep tab open: confirm=%v has=%v", h.a.confirm.Get() != nil, left.has(d.path))
	}
	h.a.confirm.Set(nil)

	// Open the same dirty document in a second split pane; :q! on one pane closes only that pane without discarding.
	h.a.splitActive(sideRight)
	right := h.a.focus
	h.settle(func() bool { return right.eds[d.path] != nil })
	stRight := right.eds[d.path]

	sendModalText(stRight, ":q!\n")
	if right.has(d.path) {
		t.Fatal("expected :q! to close right split tab")
	}
	if !left.has(d.path) || !d.buf.Modified() || d.buf.String() != "unsaved edit\n" {
		t.Fatalf("expected :q! on non-last split tab to preserve dirty doc in left pane: has=%v mod=%v text=%q", left.has(d.path), d.buf.Modified(), d.buf.String())
	}
	if _, discarded := h.a.discardedSessionDocs[d.path]; discarded {
		t.Fatal("expected :q! on non-last tab not to mark doc as discarded")
	}

	// :q! on the last open tab discards unsaved changes and closes without prompting.
	sendModalText(stLeft, ":q!\n")
	if h.a.confirm.Get() != nil {
		t.Fatal("expected :q! to skip guardDirty confirmation")
	}
	if left.has(d.path) || h.a.docs[d.path] != nil {
		t.Fatalf("expected :q! to close last dirty tab and release doc: has=%v doc=%v", left.has(d.path), h.a.docs[d.path] != nil)
	}
	if _, discarded := h.a.discardedSessionDocs[d.path]; !discarded {
		t.Fatal("expected :q! on last dirty tab to discard unsaved changes")
	}
}

func TestModalToggleOffAbortsMacroAndResetsSessions(t *testing.T) {
	root := writeTree(t, map[string]string{"macro.txt": "hello world\n"})
	cfg := &config.Config{ConfirmClose: true, ModalEnabled: true}
	h := newHarnessWithConfig(t, root, cfg)

	d := h.a.openFile(filepath.Join(root, "macro.txt"), nil)
	h.settle(func() bool { return h.a.focus.eds[d.path] != nil })
	g := h.a.focus
	st := g.eds[d.path]

	// Start macro recording and enter Insert mode.
	sendModalText(st, "qai")
	if h.a.modal.store.RecordingRegister() != 'a' || g.modalSessions[d.path].Mode() != modal.ModeInsert {
		t.Fatalf("unexpected pre-toggle state: rec=%q mode=%v", h.a.modal.store.RecordingRegister(), g.modalSessions[d.path].Mode())
	}

	// Toggle modal mode off in settings.
	h.a.cfg.ModalEnabled = false
	h.a.applyEditorPrefsAll()

	if h.a.modal.store.RecordingRegister() != 0 {
		t.Fatalf("expected macro recording aborted on disable, got %q", h.a.modal.store.RecordingRegister())
	}
	if g.modalSessions[d.path].Mode() != modal.ModeNormal {
		t.Fatalf("expected session reset to ModeNormal on disable, got %v", g.modalSessions[d.path].Mode())
	}
	if st.CursorShape != editor.CursorBar || st.NoInputMethod {
		t.Fatalf("expected editor reset to standard CursorBar/IME on disable: shape=%v noIME=%v", st.CursorShape, st.NoInputMethod)
	}
}
