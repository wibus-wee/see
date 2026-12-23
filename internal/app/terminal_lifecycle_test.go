//go:build !ios

package app

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"see/internal/config"
	"see/locales"
)

func installMockTerminalFactory(h *harness, dir string) (*[]terminal.Options, *[]*mockTermEmulator) {
	var opts []terminal.Options
	var mocks []*mockTermEmulator
	h.a.setTerminalHooks(
		func() error { return nil },
		func(o terminal.Options) (terminalEmulator, error) {
			opts = append(opts, o)
			d := o.Dir
			if d == "" {
				d = dir
			}
			m := &mockTermEmulator{dir: d}
			mocks = append(mocks, m)
			return m, nil
		},
	)
	return &opts, &mocks
}

func TestWithTerminalQueuesConcurrentCallersAndCachesLoad(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "hi"}))

	loadStarted := make(chan struct{})
	releaseLoad := make(chan struct{})
	var loadCalls atomic.Int32
	h.a.setTerminalHooks(func() error {
		loadCalls.Add(1)
		close(loadStarted)
		<-releaseLoad
		return nil
	}, nil)

	var order []int
	h.a.withTerminal(func() { order = append(order, 1) })
	<-loadStarted
	if !h.a.term.loading {
		t.Fatal("expected tp.loading = true while loader is in flight")
	}

	// Concurrent callers while loading must be queued in FIFO order.
	h.a.withTerminal(func() { order = append(order, 2) })
	h.a.withTerminal(func() { order = append(order, 3) })

	close(releaseLoad)
	h.settle(func() bool { return !h.a.term.loading })

	if got := loadCalls.Load(); got != 1 {
		t.Fatalf("loader called %d times, want 1", got)
	}
	if !h.a.term.loaded {
		t.Fatal("expected tp.loaded = true after successful load")
	}
	if !slices.Equal(order, []int{1, 2, 3}) {
		t.Fatalf("callback order = %v, want [1 2 3]", order)
	}

	// Subsequent calls run synchronously without invoking the loader again.
	h.a.withTerminal(func() { order = append(order, 4) })
	if got := loadCalls.Load(); got != 1 {
		t.Fatalf("loader called %d times after cached load, want 1", got)
	}
	if !slices.Equal(order, []int{1, 2, 3, 4}) {
		t.Fatalf("callback order after cached call = %v, want [1 2 3 4]", order)
	}
}

func TestWithTerminalDropsStaleGenerationCallbacks(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "hi"}))

	loadStarted := make(chan struct{})
	releaseLoad := make(chan struct{})
	h.a.setTerminalHooks(func() error {
		close(loadStarted)
		<-releaseLoad
		return nil
	}, nil)

	var ran []string
	h.a.withTerminal(func() { ran = append(ran, "gen1-a") })
	<-loadStarted
	h.a.withTerminal(func() { ran = append(ran, "gen1-b") })

	// Simulate workspace switch bumping a.gen while the load is still in flight.
	h.a.gen++
	h.a.closeTerminals()
	h.a.withTerminal(func() { ran = append(ran, "gen2-a") })

	close(releaseLoad)
	h.settle(func() bool { return !h.a.term.loading })

	if !slices.Equal(ran, []string{"gen2-a"}) {
		t.Fatalf("ran = %v, want only [gen2-a]", ran)
	}
}

func TestWithTerminalLoadErrorDropsPendingAndPreventsRetry(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "hi"}))

	loadErr := errors.New("ghostty load failed")
	loadStarted := make(chan struct{})
	releaseLoad := make(chan struct{})
	var loadCalls atomic.Int32
	h.a.setTerminalHooks(func() error {
		loadCalls.Add(1)
		close(loadStarted)
		<-releaseLoad
		return loadErr
	}, nil)

	called := 0
	h.a.withTerminal(func() { called++ })
	<-loadStarted
	h.a.withTerminal(func() { called++ })

	close(releaseLoad)
	h.settle(func() bool { return !h.a.term.loading })

	if called != 0 {
		t.Fatalf("called = %d, want 0 after load failure", called)
	}
	if !errors.Is(h.a.term.loadErr, loadErr) {
		t.Fatalf("loadErr = %v, want %v", h.a.term.loadErr, loadErr)
	}
	if h.a.term.loaded {
		t.Fatal("expected tp.loaded = false on load failure")
	}

	// Further calls are no-ops once loadErr is set.
	h.a.withTerminal(func() { called++ })
	if loadCalls.Load() != 1 || called != 0 {
		t.Fatalf("subsequent call ran loader=%d called=%d, want 1/0", loadCalls.Load(), called)
	}
}

func TestNewTermOptionMappingAndThemes(t *testing.T) {
	root := writeTree(t, map[string]string{"a.txt": "hi"})
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	// Verify terminalAppearanceThemes directly.
	if l, d := terminalAppearanceThemes("light"); l == nil || d == nil || l != d {
		t.Fatalf("light themes = (%v, %v), want identical non-nil light themes", l, d)
	}
	if l, d := terminalAppearanceThemes("dark"); l == nil || d == nil || l != d {
		t.Fatalf("dark themes = (%v, %v), want identical non-nil dark themes", l, d)
	}
	if l, d := terminalAppearanceThemes(""); l != nil || d != nil {
		t.Fatalf("default themes = (%v, %v), want (nil, nil)", l, d)
	}

	cases := []struct {
		name      string
		termOS    string
		configure func(*config.Config)
		dir       string
		check     func(*testing.T, terminal.Options)
	}{
		{
			name:   "defaults on linux",
			termOS: "linux",
			dir:    "",
			check: func(t *testing.T, o terminal.Options) {
				if o.Dir != root {
					t.Errorf("Dir = %q, want %q", o.Dir, root)
				}
				if o.Command != nil {
					t.Errorf("Command = %v, want nil", o.Command)
				}
				if o.Cursor != terminal.CursorBlock {
					t.Errorf("Cursor = %v, want CursorBlock", o.Cursor)
				}
				if o.RightClick != terminal.RightClickContextMenu {
					t.Errorf("RightClick = %v, want RightClickContextMenu", o.RightClick)
				}
				if o.ClipboardRead != terminal.ClipboardAsk {
					t.Errorf("ClipboardRead = %v, want ClipboardAsk", o.ClipboardRead)
				}
				if o.Scrollback != 4<<20 {
					t.Errorf("Scrollback = %d, want %d", o.Scrollback, 4<<20)
				}
				if o.Theme != nil || o.DarkTheme != nil {
					t.Errorf("Theme/DarkTheme = (%v, %v), want nil", o.Theme, o.DarkTheme)
				}
				if len(o.Keybinds) != 0 {
					t.Errorf("Keybinds = %v, want empty on linux", o.Keybinds)
				}
			},
		},
		{
			name:   "bar paste allow positive scrollback light theme windows keybind",
			termOS: "windows",
			dir:    sub,
			configure: func(c *config.Config) {
				c.TermShell = "/bin/zsh"
				c.TermCursor = "bar"
				c.TermCursorNoBlink = true
				c.TermOptionAsAlt = true
				c.TermCopyOnSelect = true
				c.TermRightClick = "paste"
				c.TermClipboard = "allow"
				c.TermScrollback = 10
				c.TermAppearance = "light"
				c.TermEnv = []string{"FOO=bar"}
			},
			check: func(t *testing.T, o terminal.Options) {
				if o.Dir != sub {
					t.Errorf("Dir = %q, want %q", o.Dir, sub)
				}
				if !slices.Equal(o.Command, []string{"/bin/zsh"}) {
					t.Errorf("Command = %v, want [/bin/zsh]", o.Command)
				}
				if o.Cursor != terminal.CursorBar || !o.NoBlink || !o.OptionAsAlt {
					t.Errorf("cursor/flags = (%v, %v, %v)", o.Cursor, o.NoBlink, o.OptionAsAlt)
				}
				if o.CopyOnSelect != terminal.CopyOnSelectClipboard {
					t.Errorf("CopyOnSelect = %v, want CopyOnSelectClipboard", o.CopyOnSelect)
				}
				if o.RightClick != terminal.RightClickPaste {
					t.Errorf("RightClick = %v, want RightClickPaste", o.RightClick)
				}
				if o.ClipboardRead != terminal.ClipboardAllow {
					t.Errorf("ClipboardRead = %v, want ClipboardAllow", o.ClipboardRead)
				}
				if o.Scrollback != 10<<20 {
					t.Errorf("Scrollback = %d, want %d", o.Scrollback, 10<<20)
				}
				if o.Theme == nil || o.DarkTheme == nil {
					t.Errorf("expected non-nil light themes")
				}
				if !slices.Contains(o.Env, "FOO=bar") {
					t.Errorf("Env = %v, missing FOO=bar", o.Env)
				}
				wantKB := []terminal.Keybind{{Mods: ui.Ctrl, Key: ui.KeyV, Action: terminal.ActionNone}}
				if !reflect.DeepEqual(o.Keybinds, wantKB) {
					t.Errorf("Keybinds = %+v, want %+v", o.Keybinds, wantKB)
				}
			},
		},
		{
			name:   "underline copyOrPaste deny negative scrollback dark theme",
			termOS: "darwin",
			dir:    root,
			configure: func(c *config.Config) {
				c.TermCursor = "underline"
				c.TermRightClick = "copyOrPaste"
				c.TermClipboard = "deny"
				c.TermScrollback = -5
				c.TermAppearance = "dark"
			},
			check: func(t *testing.T, o terminal.Options) {
				if o.Cursor != terminal.CursorUnderline {
					t.Errorf("Cursor = %v, want CursorUnderline", o.Cursor)
				}
				if o.RightClick != terminal.RightClickCopyOrPaste {
					t.Errorf("RightClick = %v, want RightClickCopyOrPaste", o.RightClick)
				}
				if o.ClipboardRead != terminal.ClipboardDeny {
					t.Errorf("ClipboardRead = %v, want ClipboardDeny", o.ClipboardRead)
				}
				if o.Scrollback != -1 {
					t.Errorf("Scrollback = %d, want -1", o.Scrollback)
				}
				if o.Theme == nil || o.DarkTheme == nil {
					t.Errorf("expected non-nil dark themes")
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{ConfirmClose: true}
			if tc.configure != nil {
				tc.configure(cfg)
			}
			h := newHarnessWithConfig(t, root, cfg)
			h.a.term.termOS = tc.termOS
			opts, _ := installMockTerminalFactory(h, root)

			p := &termPane{id: 1, title: "sh"}
			if err := h.a.newTerm(p, tc.dir); err != nil {
				t.Fatalf("newTerm error: %v", err)
			}
			if len(*opts) != 1 {
				t.Fatalf("captured %d options, want 1", len(*opts))
			}
			tc.check(t, (*opts)[0])
		})
	}
}

func TestNewTermPTYCallbacksAndGuards(t *testing.T) {
	root := writeTree(t, map[string]string{"hello.txt": "hello world\n"})
	cfg := &config.Config{ConfirmClose: true}
	cfg.NotifyWaiting = true
	h := newHarnessWithConfig(t, root, cfg)
	h.a.term.termOS = "darwin"
	optsList, mocks := installMockTerminalFactory(h, root)

	p := &termPane{id: 1, title: "zsh"}
	if err := h.a.newTerm(p, root); err != nil {
		t.Fatalf("newTerm: %v", err)
	}
	tab := &termTab{id: 1, root: &termNode{id: 1, pane: p}, active: p}
	h.a.term.tabs, h.a.term.active, h.a.term.focus = []*termTab{tab}, tab, p
	h.a.term.setLayout(true, false, panelTerminal)

	opts := (*optsList)[0]
	mock := (*mocks)[0]

	// 1. OnKey: macOS editing chord sends bytes; non-matching chord does not.
	if !opts.OnKey(ui.Cmd, ui.KeyLeft) {
		t.Fatal("expected Cmd+Left to be handled on darwin")
	}
	if len(mock.sent) != 1 || string(mock.sent[0]) != "\x1bOH" {
		t.Fatalf("sent = %q, want [\\x1bOH]", mock.sent)
	}
	if opts.OnKey(0, ui.KeyLeft) {
		t.Fatal("expected plain Left not to be handled")
	}
	if len(mock.sent) != 1 {
		t.Fatalf("plain Left sent unexpected bytes: %q", mock.sent)
	}

	// 2. OnTitle updates pane title asynchronously.
	go opts.OnTitle("vim main.go")
	h.settle(func() bool { return p.title == "vim main.go" })

	// 3. OnBell and OnNotify set attention and dispatch notifications.
	notifyFocusedOn = false
	go opts.OnBell()
	h.settle(func() bool { return p.attention })

	p.attention = false
	notifySent = nil
	go opts.OnNotify("Build", "Done")
	h.settle(func() bool { return p.attention && len(notifySent) > 0 })
	if notifySent[len(notifySent)-1].title != "Build" || notifySent[len(notifySent)-1].body != "Done" {
		t.Fatalf("notifySent = %+v", notifySent)
	}

	// 4. OpenLink opens existing workspace file and rejects missing file.
	if !opts.OpenLink("hello.txt") {
		t.Fatal("expected OpenLink(hello.txt) to return true")
	}
	if opts.OpenLink("does-not-exist.txt") {
		t.Fatal("expected OpenLink(does-not-exist.txt) to return false")
	}

	// 5. OnPaste: image+path sets pasteImage and calls PasteData; files-only calls Paste; plain text returns false.
	imgData := clipboardWithImageAndText("/tmp/shot.png")
	if !opts.OnPaste(imgData) {
		t.Fatal("expected OnPaste(image+path) to return true")
	}
	if !p.pasteImage || len(mock.pastedData) != 1 {
		t.Fatalf("pasteImage=%v pastedData=%d, want true/1", p.pasteImage, len(mock.pastedData))
	}

	// OnPasteStatus ignores intermediate progress statuses.
	opts.OnPasteStatus(terminal.PasteProgress{Status: terminal.PasteStatus(0)})
	if !p.pasteImage {
		t.Fatal("intermediate paste status should not clear pasteImage")
	}

	// OnPasteStatus(PasteSent) clears pasteImage and flashes success.
	h.clearFeedback()
	go opts.OnPasteStatus(terminal.PasteProgress{Status: terminal.PasteSent})
	h.settle(func() bool { return !p.pasteImage })
	if !h.hasFeedback(locales.MsgImagePasted()) {
		t.Fatalf("feedback = %v, want %q", h.feedbackTexts(), locales.MsgImagePasted())
	}

	// OnPasteStatus(PasteNotTaken) clears pasteImage and fails.
	p.pasteImage = true
	h.clearFeedback()
	go opts.OnPasteStatus(terminal.PasteProgress{Status: terminal.PasteNotTaken})
	h.settle(func() bool { return !p.pasteImage })
	if !h.hasFeedback(locales.MsgImagePasteNotTaken()) {
		t.Fatalf("feedback = %v, want %q", h.feedbackTexts(), locales.MsgImagePasteNotTaken())
	}

	// OnPasteStatus when pasteImage is false is suppressed.
	h.clearFeedback()
	donePasteGuard := make(chan struct{})
	go func() {
		opts.OnPasteStatus(terminal.PasteProgress{Status: terminal.PasteSent})
		h.a.post.Post(func() { close(donePasteGuard) })
	}()
	h.settle(func() bool {
		select {
		case <-donePasteGuard:
			return true
		default:
			return false
		}
	})
	if len(h.feedback) != 0 {
		t.Fatalf("unexpected feedback when pasteImage=false: %v", h.feedbackTexts())
	}

	// OnPaste with files-only calls Paste.
	filePath := filepath.Join(root, "hello.txt")
	fileData, err := transfer.FileData(filePath)
	if err != nil {
		t.Fatal(err)
	}
	if !opts.OnPaste(fileData) {
		t.Fatal("expected OnPaste(files) to return true")
	}
	if len(mock.pasted) != 1 || !strings.Contains(mock.pasted[0], "hello.txt") {
		t.Fatalf("pasted = %v, want path containing hello.txt", mock.pasted)
	}
	// OnPaste with plain text returns false.
	if opts.OnPaste(transfer.New(transfer.NewItem(transfer.Bytes(transfer.Text, []byte("hello"))))) {
		t.Fatal("expected OnPaste(plain text) to return false")
	}

	// 6. OnExit non-zero marks exited, exitCode, attention and keeps pane open.
	p.attention = false
	go opts.OnExit(130)
	h.settle(func() bool { return p.exited })
	if p.exitCode != 130 || !p.attention || len(h.a.term.tabs) != 1 {
		t.Fatalf("non-zero exit state: exited=%v code=%d attention=%v tabs=%d", p.exited, p.exitCode, p.attention, len(h.a.term.tabs))
	}

	// 7. OnExit zero closes the pane cleanly.
	go opts.OnExit(0)
	h.settle(func() bool { return p.closed })
	if !mock.closed || len(h.a.term.tabs) != 0 || h.a.term.open {
		t.Fatalf("zero exit did not close pane cleanly: closed=%v tabs=%d open=%v", mock.closed, len(h.a.term.tabs), h.a.term.open)
	}
}

func TestNewTermPTYCallbacksSuppressedByGenClosedAndReplacedTerm(t *testing.T) {
	root := writeTree(t, map[string]string{"a.txt": "hi"})
	h := newHarness(t, root)
	optsList, _ := installMockTerminalFactory(h, root)

	// Stale generation suppresses OnTitle, OnExit, OnBell, OnNotify, OnPasteStatus.
	p1 := &termPane{id: 1, title: "orig", pasteImage: true}
	if err := h.a.newTerm(p1, root); err != nil {
		t.Fatal(err)
	}
	o1 := (*optsList)[0]
	h.a.gen++
	h.clearFeedback()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		o1.OnTitle("stale")
		o1.OnExit(1)
		o1.OnBell()
		o1.OnNotify("t", "b")
		o1.OnPasteStatus(terminal.PasteProgress{Status: terminal.PasteSent})
		h.a.post.Post(func() {})
	}()
	wg.Wait()
	done := make(chan struct{})
	h.a.post.Post(func() { close(done) })
	h.settle(func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
	if p1.title != "orig" || p1.exited || p1.attention || !p1.pasteImage || len(h.feedback) != 0 {
		t.Fatalf("stale gen leaked state: title=%q exited=%v attention=%v pasteImage=%v feedback=%v",
			p1.title, p1.exited, p1.attention, p1.pasteImage, h.feedbackTexts())
	}

	// Replaced p.term or closed pane suppresses callbacks.
	p2 := &termPane{id: 2, title: "p2"}
	if err := h.a.newTerm(p2, root); err != nil {
		t.Fatal(err)
	}
	o2 := (*optsList)[1]
	p2.term = &mockTermEmulator{dir: root} // replaced emulator
	o2.OnTitle("replaced")
	o2.OnExit(2)
	o2.OnBell()
	o2.OnNotify("x", "y")
	done2 := make(chan struct{})
	h.a.post.Post(func() { close(done2) })
	h.settle(func() bool {
		select {
		case <-done2:
			return true
		default:
			return false
		}
	})
	if p2.title != "p2" || p2.exited || p2.attention {
		t.Fatalf("replaced emulator leaked state: title=%q exited=%v attention=%v", p2.title, p2.exited, p2.attention)
	}
}

func TestOpenRestoredTerminalsMultiTabZoomAndLegacyTree(t *testing.T) {
	root := writeTree(t, map[string]string{"a.txt": "hi"})
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, root)
	installMockTerminalFactory(h, root)

	ws := config.Workspace{
		PanelOpen:      true,
		ActiveTerminal: 1,
		Terminals: []config.TermTab{
			{
				Name: "empty-skipped",
			},
			{
				Name: "dev",
				Panes: []config.TermPane{
					{Title: "shell-1", Dir: root},
					{Title: "shell-2", Dir: sub},
				},
				Root: &config.TermLayout{
					Vertical: true,
					Ratio:    40,
					First:    &config.TermLayout{Leaf: true, Pane: 0},
					Second:   &config.TermLayout{Leaf: true, Pane: 1},
				},
				Active: 1,
				Zoom:   1, // 1-indexed -> pane 0
			},
			{
				Name: "legacy",
				Panes: []config.TermPane{
					{Title: "a", Dir: root},
					{Title: "b", Dir: root},
					{Title: "c", Dir: root},
				},
				Root:   nil, // triggers legacyTermTree fallback
				Active: 2,
			},
		},
	}

	h.a.openRestoredTerminals(ws)
	h.settle(func() bool { return !h.a.term.loading && len(h.a.term.tabs) == 2 })

	if !h.a.term.open || h.a.term.view != panelTerminal {
		t.Fatalf("panel layout open=%v view=%v", h.a.term.open, h.a.term.view)
	}
	// Tab 0 is "dev" (empty tab skipped), and ActiveTerminal=1 matched saved index 1 ("dev").
	devTab := h.a.term.tabs[0]
	if devTab.name != "dev" || h.a.term.active != devTab {
		t.Fatalf("active tab = %q, want dev", h.a.term.active.name)
	}
	devPanes := devTab.panes()
	if len(devPanes) != 2 || devTab.active != devPanes[1] || devTab.zoom != devPanes[0] {
		t.Fatalf("devTab panes=%d active=%v zoom=%v", len(devPanes), devTab.active, devTab.zoom)
	}
	if h.a.term.focus != devPanes[0] {
		t.Fatalf("focus = %v, want zoomed pane %v", h.a.term.focus, devPanes[0])
	}
	if !devTab.root.vertical || devTab.root.ratio != 40 {
		t.Fatalf("devTab split = (vertical=%v, ratio=%v), want (true, 40)", devTab.root.vertical, devTab.root.ratio)
	}

	// Tab 1 is "legacy" with legacyTermTree over 3 panes side by side.
	legTab := h.a.term.tabs[1]
	legPanes := legTab.panes()
	if len(legPanes) != 3 || legPanes[0].title != "a" || legPanes[1].title != "b" || legPanes[2].title != "c" {
		t.Fatalf("legacy panes = %+v", legPanes)
	}
	if legTab.active != legPanes[2] {
		t.Fatalf("legacy active = %q, want c", legTab.active.title)
	}
	if legTab.root.vertical || legTab.root.second.vertical {
		t.Fatalf("legacyTermTree should create horizontal splits")
	}
	if legTab.root.ratio < 33 || legTab.root.ratio > 34 || legTab.root.second.ratio != 50 {
		t.Fatalf("legacyTermTree ratios = (%v, %v), want (~33.33, 50)", legTab.root.ratio, legTab.root.second.ratio)
	}
}

func TestOpenRestoredTerminalsPartialFailureClosesOpenedPanes(t *testing.T) {
	root := writeTree(t, map[string]string{"a.txt": "hi"})
	h := newHarness(t, root)

	var created []*mockTermEmulator
	h.a.setTerminalHooks(
		func() error { return nil },
		func(o terminal.Options) (terminalEmulator, error) {
			if len(created) == 2 {
				return nil, errors.New("pty exhausted")
			}
			m := &mockTermEmulator{dir: o.Dir}
			created = append(created, m)
			return m, nil
		},
	)

	// Tab 0 succeeds (1 pane), Tab 1 has 2 panes where the 2nd fails -> Tab 1's 1st pane must be closed.
	ws := config.Workspace{
		PanelOpen: true,
		Terminals: []config.TermTab{
			{Name: "ok", Panes: []config.TermPane{{Title: "t1", Dir: root}}},
			{Name: "failing", Panes: []config.TermPane{{Title: "t2a", Dir: root}, {Title: "t2b", Dir: root}}},
		},
	}
	h.a.openRestoredTerminals(ws)
	h.settle(func() bool { return !h.a.term.loading && h.a.term.loaded })

	if len(h.a.term.tabs) != 1 || h.a.term.tabs[0].name != "ok" {
		t.Fatalf("tabs = %d, want 1 surviving tab 'ok'", len(h.a.term.tabs))
	}
	if created[0].closed {
		t.Fatal("surviving tab's emulator should remain open")
	}
	if !created[1].closed || created[1].closeCount != 1 {
		t.Fatalf("partial-failure pane emulator was not closed: closed=%v count=%d", created[1].closed, created[1].closeCount)
	}
	if !h.a.term.open {
		t.Fatal("panel should remain open when earlier tabs succeeded")
	}

	// Failure on the very first tab closes the panel when 0 tabs restored.
	h2 := newHarness(t, root)
	var c2 []*mockTermEmulator
	h2.a.setTerminalHooks(
		func() error { return nil },
		func(o terminal.Options) (terminalEmulator, error) {
			if len(c2) == 1 {
				return nil, errors.New("boom")
			}
			m := &mockTermEmulator{dir: o.Dir}
			c2 = append(c2, m)
			return m, nil
		},
	)
	h2.a.openRestoredTerminals(config.Workspace{
		PanelOpen: true,
		Terminals: []config.TermTab{
			{Name: "fail-first", Panes: []config.TermPane{{Title: "p1"}, {Title: "p2"}}},
		},
	})
	h2.settle(func() bool { return !h2.a.term.loading && h2.a.term.loaded })
	if len(h2.a.term.tabs) != 0 || h2.a.term.open {
		t.Fatalf("expected 0 tabs and closed panel, got tabs=%d open=%v", len(h2.a.term.tabs), h2.a.term.open)
	}
	if !c2[0].closed {
		t.Fatal("expected already-opened pane in failed first tab to be closed")
	}
}

func TestTerminalLifecycleHelpersToggleSplitRestartCycleAndClear(t *testing.T) {
	root := writeTree(t, map[string]string{"a.txt": "hi"})
	h := newHarness(t, root)
	h.open("a.txt")
	_, mocks := installMockTerminalFactory(h, root)

	// 1. toggleTerminal opens panel and spawns first tab when empty.
	h.a.toggleTerminal()
	h.settle(func() bool { return len(h.a.term.tabs) == 1 })
	if !h.a.term.open || h.a.term.active == nil {
		t.Fatal("toggleTerminal did not open panel with a tab")
	}
	firstPane := h.a.term.active.active

	// clearTerminal calls ClearScreen and is nil-safe.
	h.a.clearTerminal(nil)
	h.a.clearTerminal(firstPane)
	if (*mocks)[0].cleared != 1 {
		t.Fatalf("cleared = %d, want 1", (*mocks)[0].cleared)
	}

	// 2. splitTerminal unzooms if zoomed and creates a split pane.
	h.a.term.active.zoom = firstPane
	h.a.splitTerminal(true)
	if h.a.term.active.zoom != nil {
		t.Fatal("splitTerminal should clear zoom")
	}
	if len(h.a.term.active.panes()) != 2 {
		t.Fatalf("expected 2 panes after split, got %d", len(h.a.term.active.panes()))
	}
	if !h.a.term.active.root.vertical {
		t.Fatal("expected vertical split")
	}

	// 3. restartTermPane closes old emulator, resets exit/attention flags, and starts a new one.
	secondPane := h.a.term.active.active
	oldMock := secondPane.term.(*mockTermEmulator)
	secondPane.exited = true
	secondPane.exitCode = 42
	secondPane.attention = true
	h.a.restartTermPane(secondPane)
	if !oldMock.closed {
		t.Fatal("restartTermPane did not close old emulator")
	}
	if secondPane.exited || secondPane.exitCode != 0 || secondPane.attention {
		t.Fatalf("restartTermPane did not reset pane state: exited=%v code=%d attention=%v",
			secondPane.exited, secondPane.exitCode, secondPane.attention)
	}
	if secondPane.term == oldMock || secondPane.term == nil {
		t.Fatal("restartTermPane did not attach a fresh emulator")
	}
	// Nil/closed restart is a no-op.
	h.a.restartTermPane(nil)
	h.a.restartTermPane(&termPane{closed: true})

	// 4. newTerminalTabAt adds a second tab; cycleTermTab and activateTermTabNumber switch between them.
	h.a.newTerminalTabAt(root)
	if len(h.a.term.tabs) != 2 {
		t.Fatalf("tabs = %d, want 2", len(h.a.term.tabs))
	}
	tab1, tab2 := h.a.term.tabs[0], h.a.term.tabs[1]
	if h.a.term.active != tab2 {
		t.Fatal("newTerminalTabAt should activate the new tab")
	}
	h.a.cycleTermTab(1)
	if h.a.term.active != tab1 {
		t.Fatal("cycleTermTab(+1) did not wrap to tab1")
	}
	h.a.cycleTermTab(-1)
	if h.a.term.active != tab2 {
		t.Fatal("cycleTermTab(-1) did not wrap to tab2")
	}
	h.a.activateTermTabNumber(1)
	if h.a.term.active != tab1 {
		t.Fatal("activateTermTabNumber(1) did not select tab1")
	}
	h.a.activateTermTabNumber(0)
	h.a.activateTermTabNumber(99)
	if h.a.term.active != tab1 {
		t.Fatal("out-of-range activateTermTabNumber changed active tab")
	}

	// 5. toggleTerminal closes panel and restores editor focus; toggling back focuses active/zoomed pane.
	h.a.toggleTerminal()
	if h.a.term.open || h.a.term.focus != nil || h.a.focusEditor == nil {
		t.Fatalf("toggleTerminal close: open=%v focus=%v focusEditor=%v", h.a.term.open, h.a.term.focus, h.a.focusEditor)
	}
	tab1.zoom = firstPane
	h.a.toggleTerminal()
	if !h.a.term.open || h.a.term.focus != firstPane {
		t.Fatalf("toggleTerminal reopen: open=%v focus=%v, want zoomed firstPane", h.a.term.open, h.a.term.focus)
	}

	// 6. Error paths: spawnTermPane and restartTermPane show failure toasts when newTerm fails.
	h.a.setTerminalHooks(func() error { return nil }, func(terminal.Options) (terminalEmulator, error) {
		return nil, errors.New("spawn boom")
	})
	h.clearFeedback()
	if p, ok := h.a.spawnTermPane(root, "zsh"); ok || p != nil {
		t.Fatalf("spawnTermPane expected failure, got (%v, %v)", p, ok)
	}
	if !h.feedbackContains("spawn boom") {
		t.Fatalf("expected failure toast for spawnTermPane, got %v", h.feedbackTexts())
	}
	h.clearFeedback()
	h.a.restartTermPane(firstPane)
	if !h.feedbackContains("spawn boom") {
		t.Fatalf("expected failure toast for restartTermPane, got %v", h.feedbackTexts())
	}

	// 7. Disabled terminal module gates toggleTerminal and newTerminalTabAt.
	h.a.setModuleEnabled("terminal", false)
	h.a.term.open = false
	h.a.toggleTerminal()
	h.a.newTerminalTabAt(root)
	if h.a.term.open {
		t.Fatal("disabled terminal module should block toggleTerminal and newTerminalTabAt")
	}
}

func TestSplitTerminalWithoutActiveTabSpawnsNewTab(t *testing.T) {
	root := writeTree(t, map[string]string{"a.txt": "hi"})
	h := newHarness(t, root)
	installMockTerminalFactory(h, root)

	h.a.splitTerminal(false)
	h.settle(func() bool { return len(h.a.term.tabs) == 1 })
	if h.a.term.active == nil || len(h.a.term.active.panes()) != 1 {
		t.Fatalf("splitTerminal without active tab did not open a tab: tabs=%d", len(h.a.term.tabs))
	}
}

func TestLatePTYCallbacksSuppressedAfterDisposal(t *testing.T) {
	cases := []struct {
		name      string
		dispose   func(h *harness, tab *termTab, p *termPane)
		restarted bool
	}{
		{
			name:    "closePane",
			dispose: func(h *harness, _ *termTab, p *termPane) { h.a.closePane(p) },
		},
		{
			name:    "closeTermTab",
			dispose: func(h *harness, tab *termTab, _ *termPane) { h.a.closeTermTab(tab) },
		},
		{
			name:      "restartTermPane",
			dispose:   func(h *harness, _ *termTab, p *termPane) { h.a.restartTermPane(p) },
			restarted: true,
		},
		{
			name:    "closeTerminals",
			dispose: func(h *harness, _ *termTab, _ *termPane) { h.a.closeTerminals() },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := writeTree(t, map[string]string{"a.txt": "hi"})
			cfg := &config.Config{ConfirmClose: true, NotifyWaiting: true}
			h := newHarnessWithConfig(t, root, cfg)
			optsList, mocks := installMockTerminalFactory(h, root)

			h.a.newTerminalTabAt(root)
			h.settle(func() bool { return len(h.a.term.tabs) == 1 })
			tab := h.a.term.tabs[0]
			p := tab.active
			p.title = "initial"
			p.pasteImage = true

			oldOpts := (*optsList)[0]
			oldMock := (*mocks)[0]

			tc.dispose(h, tab, p)

			if !oldMock.closed {
				t.Fatalf("%s did not close old emulator", tc.name)
			}
			if p.pasteImage {
				t.Fatalf("%s left pasteImage=true", tc.name)
			}
			if tc.restarted {
				if p.closed || p.term == nil || p.term == oldMock {
					t.Fatalf("restartTermPane state: closed=%v sameTerm=%v", p.closed, p.term == oldMock)
				}
				// Even if the restarted pane has a new paste in flight, old emulator callbacks must not fire.
				p.pasteImage = true
			} else {
				if !p.closed || p.term != nil {
					t.Fatalf("%s left closed=%v term=%v, want true/nil", tc.name, p.closed, p.term)
				}
			}

			notifyFocusedOn = false
			notifySent = nil
			h.clearFeedback()
			revBefore := h.a.term.contentRev
			titleBefore := p.title

			oldOpts.OnTitle("ghost-title")
			oldOpts.OnExit(42)
			oldOpts.OnBell()
			oldOpts.OnNotify("Ghost", "Alert")
			oldOpts.OnPasteStatus(terminal.PasteProgress{Status: terminal.PasteSent})
			oldOpts.OnPasteStatus(terminal.PasteProgress{Status: terminal.PasteNotTaken})

			done := make(chan struct{})
			h.a.post.Post(func() { close(done) })
			h.settle(func() bool {
				select {
				case <-done:
					return true
				default:
					return false
				}
			})

			if p.title != titleBefore {
				t.Fatalf("late OnTitle mutated title to %q, want %q", p.title, titleBefore)
			}
			if p.exited || p.exitCode != 0 {
				t.Fatalf("late OnExit mutated exited=%v code=%d", p.exited, p.exitCode)
			}
			if p.attention {
				t.Fatal("late OnBell/OnNotify set attention=true")
			}
			if len(notifySent) != 0 {
				t.Fatalf("late callbacks sent ghost notifications: %+v", notifySent)
			}
			if len(h.feedback) != 0 {
				t.Fatalf("late OnPasteStatus emitted ghost feedback: %v", h.feedbackTexts())
			}
			if h.a.term.contentRev != revBefore {
				t.Fatalf("late callbacks bumped contentRev from %d to %d", revBefore, h.a.term.contentRev)
			}
			if h.a.term.titleRefreshTimer != nil {
				t.Fatal("late OnTitle scheduled a title refresh timer")
			}
		})
	}
}

func TestDisableTerminalModuleWhileLoadingDropsPendingCallbacks(t *testing.T) {
	root := writeTree(t, map[string]string{"a.txt": "hi"})
	h := newHarness(t, root)

	loadStarted := make(chan struct{})
	releaseLoad := make(chan struct{})
	var spawns atomic.Int32
	h.a.setTerminalHooks(
		func() error {
			close(loadStarted)
			<-releaseLoad
			return nil
		},
		func(o terminal.Options) (terminalEmulator, error) {
			spawns.Add(1)
			return &mockTermEmulator{dir: o.Dir}, nil
		},
	)

	h.a.newTerminalTabAt(root)
	<-loadStarted
	if !h.a.term.loading || len(h.a.term.pending) != 1 {
		t.Fatalf("loading=%v pending=%d, want true/1", h.a.term.loading, len(h.a.term.pending))
	}

	prev := h.a.cfg.Modules
	disabled := false
	h.a.cfg.Modules.Terminal = &disabled
	h.a.applyModuleTogglesDiff(prev)

	if len(h.a.term.pending) != 0 {
		t.Fatalf("applyModuleTogglesDiff left %d pending callbacks after closeTerminals", len(h.a.term.pending))
	}

	close(releaseLoad)
	h.settle(func() bool { return !h.a.term.loading })

	if got := spawns.Load(); got != 0 {
		t.Fatalf("spawns = %d, want 0 after disabling Terminal module while loading", got)
	}
	if len(h.a.term.tabs) != 0 || h.a.term.open {
		t.Fatalf("tabs=%d open=%v, want 0/false", len(h.a.term.tabs), h.a.term.open)
	}

	// splitTerminal must also be gated when Terminal module is disabled even if an active tab exists.
	p := &termPane{id: 99, title: "sh"}
	tab := &termTab{id: 99, root: &termNode{id: 99, pane: p}, active: p, zoom: p}
	h.a.term.tabs = []*termTab{tab}
	h.a.term.active = tab
	h.a.splitTerminal(true)
	if got := spawns.Load(); got != 0 || len(tab.panes()) != 1 || tab.zoom != p {
		t.Fatalf("disabled splitTerminal mutated state: spawns=%d panes=%d zoom=%v", spawns.Load(), len(tab.panes()), tab.zoom)
	}
}

func TestOSCTitleAndAttentionAvoidRedundantRebuildsAndCoalesceBursts(t *testing.T) {
	root := writeTree(t, map[string]string{"a.txt": "hi"})
	cfg := &config.Config{ConfirmClose: true, NotifyWaiting: true}
	h := newHarnessWithConfig(t, root, cfg)
	optsList, _ := installMockTerminalFactory(h, root)

	h.a.newTerminalTabAt(root)
	h.settle(func() bool { return len(h.a.term.tabs) == 1 })
	p := h.a.term.tabs[0].active
	opts := (*optsList)[0]

	// 1. Identical OnTitle does not schedule a refresh or bump contentRev.
	p.title = "zsh"
	revBefore := h.a.term.contentRev
	opts.OnTitle("zsh")
	doneSame := make(chan struct{})
	h.a.post.Post(func() { close(doneSame) })
	h.settle(func() bool {
		select {
		case <-doneSame:
			return true
		default:
			return false
		}
	})
	if h.a.term.contentRev != revBefore || h.a.term.titleRefreshTimer != nil {
		t.Fatalf("identical OnTitle triggered refresh: rev=%d->%d timer=%v", revBefore, h.a.term.contentRev, h.a.term.titleRefreshTimer)
	}

	// 2. Burst of distinct OnTitle updates coalesces into a single contentRev bump.
	revBeforeBurst := h.a.term.contentRev
	for i := 1; i <= 10; i++ {
		opts.OnTitle("step-" + string(rune('0'+i)))
	}
	h.settle(func() bool { return p.title == "step-:" })
	// Wait for the coalesced timer to fire.
	deadline := time.Now().Add(2 * time.Second)
	h.settle(func() bool {
		return h.a.term.contentRev > revBeforeBurst || time.Now().After(deadline)
	})
	if got := h.a.term.contentRev - revBeforeBurst; got != 1 {
		t.Fatalf("burst of 10 OnTitle updates bumped contentRev by %d, want 1", got)
	}

	// 3. Repeated terminalEvent calls do not bump contentRev after attention is already true,
	//    but still deliver desktop notifications.
	notifyFocusedOn = false
	notifySent = nil
	revBeforeBell := h.a.term.contentRev
	opts.OnBell()
	h.settle(func() bool { return p.attention && len(notifySent) == 1 })
	if got := h.a.term.contentRev - revBeforeBell; got != 1 {
		t.Fatalf("first terminalEvent bumped contentRev by %d, want 1", got)
	}

	revAfterFirst := h.a.term.contentRev
	opts.OnNotify("Build", "Completed")
	h.settle(func() bool { return len(notifySent) == 2 })
	if h.a.term.contentRev != revAfterFirst {
		t.Fatalf("repeated terminalEvent bumped contentRev from %d to %d", revAfterFirst, h.a.term.contentRev)
	}
	if last := notifySent[len(notifySent)-1]; last.title != "Build" || last.body != "Completed" {
		t.Fatalf("second notification = %+v, want Build/Completed", last)
	}
}
