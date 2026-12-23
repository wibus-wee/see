package app

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"see/internal/config"
	"see/internal/datadir"
	"see/internal/logs"
	"see/locales"
)

func drainPosts(h *harness) {
	h.settle(func() bool { return len(h.q) == 0 })
}

func TestLogViewUpdatesLiveAndClears(t *testing.T) {
	for _, tc := range []struct {
		name string
		beta bool
	}{
		{name: "legacy", beta: false},
		{name: "beta", beta: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{ConfirmClose: true}
			cfg.SetBetaEnabled(config.BetaTerminalPanel, tc.beta)
			root := writeTree(t, map[string]string{"a.txt": "text"})
			h := newHarnessWithConfig(t, root, cfg)
			h.a.logs.Clear()
			drainPosts(h)

			h.a.term.setLayout(true, false, panelOutput)
			h.tt.Frame()
			if !h.tt.HasText(locales.MsgNoOutputYet()) {
				t.Fatalf("expected empty output state before logs arrive")
			}

			// Add a log entry from a background goroutine while panelOutput is visible.
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				h.a.logs.Add(slog.LevelWarn, "gopls", "background-live-warning")
			}()
			wg.Wait()

			h.settle(func() bool { return h.a.logRev.Peek() == h.a.logs.Revision() })
			if !h.tt.HasText("WARN  gopls  background-live-warning") {
				t.Fatalf("expected live log line to render without switching tabs")
			}

			// Clicking Clear must empty the visible Output panel immediately.
			if err := h.tt.Click(locales.MsgClear()); err != nil {
				t.Fatalf("clicking Clear button: %v", err)
			}
			h.settle(func() bool { return h.a.logRev.Peek() == h.a.logs.Revision() })
			if !h.tt.HasText(locales.MsgNoOutputYet()) {
				t.Fatalf("expected empty state after clicking Clear")
			}
			if h.tt.HasText("background-live-warning") {
				t.Fatalf("cleared log entry still visible in Output panel")
			}
		})
	}
}

func TestLogBurstCoalescesUIPosts(t *testing.T) {
	h := newHarness(t, "")
	drainPosts(h)

	const burst = 200
	for range burst {
		h.a.logs.Add(slog.LevelInfo, "lsp", "burst-line")
	}

	queued := len(h.q)
	if queued == 0 {
		t.Fatal("expected at least one UI post for log burst")
	}
	if queued > 2 {
		t.Fatalf("expected log burst to coalesce UI posts, got %d queued posts for %d entries", queued, burst)
	}

	wantRev := h.a.logs.Revision()
	drainPosts(h)
	if got := h.a.logRev.Peek(); got != wantRev {
		t.Fatalf("logRev = %d, want %d", got, wantRev)
	}
}

func TestFailureToastsRecordToLogsAndDisk(t *testing.T) {
	h := newHarness(t, "")
	logDir := filepath.Join(t.TempDir(), "logs")
	sink, err := logs.NewFileSink(logs.FileSinkOptions{Dir: logDir})
	if err != nil {
		t.Fatalf("NewFileSink: %v", err)
	}
	h.a.closeLogs()
	h.a.logs.SetSink(sink)
	h.a.logs.Clear()
	drainPosts(h)

	h.a.fail("save failed: permission denied")
	h.a.failAction("push rejected", action{label: "Retry", fn: func() {}})
	h.a.note("informational note")
	h.a.flash("saved")

	entries := h.a.logs.Snapshot()
	if len(entries) != 2 {
		t.Fatalf("got %d log entries, want 2 (only failure toasts): %+v", len(entries), entries)
	}
	for i, wantMsg := range []string{"save failed: permission denied", "push rejected"} {
		if entries[i].Level != slog.LevelError || entries[i].Source != "ui" || entries[i].Message != wantMsg {
			t.Fatalf("entry[%d] = %+v, want ERROR ui %q", i, entries[i], wantMsg)
		}
	}

	// Close flushes the async disk sink cleanly.
	h.a.closeLogs()
	data, err := os.ReadFile(sink.Path())
	if err != nil {
		t.Fatalf("reading disk log: %v", err)
	}
	text := string(data)
	for _, want := range []string{"ERROR  ui  save failed: permission denied", "ERROR  ui  push rejected"} {
		if !strings.Contains(text, want) {
			t.Fatalf("disk log missing %q:\n%s", want, text)
		}
	}
}

func TestSeverityHelpersRecordWarnAndError(t *testing.T) {
	h := newHarness(t, "")
	h.a.logs.Clear()

	h.a.logWarnf("git auto-fetch: %s", "timeout")
	h.a.logErrorf("theme reload: %s", "invalid json")

	entries := h.a.logs.Snapshot()
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2: %+v", len(entries), entries)
	}
	if entries[0].Level != slog.LevelWarn || entries[0].Source != "app" || entries[0].Message != "git auto-fetch: timeout" {
		t.Fatalf("warn entry = %+v", entries[0])
	}
	if entries[1].Level != slog.LevelError || entries[1].Source != "app" || entries[1].Message != "theme reload: invalid json" {
		t.Fatalf("error entry = %+v", entries[1])
	}
}

func TestDefaultDiskSinkConfinedToLogsDir(t *testing.T) {
	base := t.TempDir()
	r := datadir.Root{
		Portable: true,
		Base:     base,
		Config:   filepath.Join(base, "config"),
		Cache:    filepath.Join(base, "cache"),
	}
	t.Cleanup(datadir.SetForTest(&r))

	h := newHarness(t, "")
	h.a.logErrorf("memory-only-before-attach")
	logFile := filepath.Join(r.LogsDir(), "see.log")
	if _, err := os.Stat(logFile); !os.IsNotExist(err) {
		t.Fatalf("expected no disk log before attachDefaultLogSink, got err=%v", err)
	}

	h.a.attachDefaultLogSink()
	marker := "confined-disk-log-" + time.Now().Format("150405.000000000")
	h.a.logErrorf("%s", marker)
	h.a.closeLogs()

	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("expected log file in datadir.Root.LogsDir() (%s): %v", logFile, err)
	}
	if !strings.Contains(string(data), "ERROR  app  "+marker) {
		t.Fatalf("expected marker %q in %s", marker, logFile)
	}
}

func TestMultiWindowSharedLogSinkLifecycle(t *testing.T) {
	base := t.TempDir()
	r := datadir.Root{
		Portable: true,
		Base:     base,
		Config:   filepath.Join(base, "config"),
		Cache:    filepath.Join(base, "cache"),
	}
	t.Cleanup(datadir.SetForTest(&r))

	h1 := newHarness(t, "")
	h2 := newHarness(t, "")
	h1.a.attachDefaultLogSink()
	h2.a.attachDefaultLogSink()

	s1, ok := h1.a.logs.Sink().(*logs.SharedFileSink)
	if !ok {
		t.Fatalf("window 1 sink = %T, want *logs.SharedFileSink", h1.a.logs.Sink())
	}
	s2, ok := h2.a.logs.Sink().(*logs.SharedFileSink)
	if !ok {
		t.Fatalf("window 2 sink = %T, want *logs.SharedFileSink", h2.a.logs.Sink())
	}
	if s1.Underlying() != s2.Underlying() {
		t.Fatalf("expected both windows to share one FileSink instance")
	}

	h1.a.logErrorf("from-window-1")
	h1.a.closeLogs() // Child window closes; shared sink must remain active for window 2.
	h2.a.logErrorf("from-window-2-after-child-close")
	h2.a.closeLogs()

	data, err := os.ReadFile(filepath.Join(r.LogsDir(), "see.log"))
	if err != nil {
		t.Fatalf("reading shared see.log: %v", err)
	}
	text := string(data)
	for _, want := range []string{"ERROR  app  from-window-1", "ERROR  app  from-window-2-after-child-close"} {
		if !strings.Contains(text, want) {
			t.Fatalf("shared see.log missing %q:\n%s", want, text)
		}
	}
}

func TestAttachDefaultLogSinkSurfacesErrors(t *testing.T) {
	base := t.TempDir()
	blockingFile := filepath.Join(base, "cache-is-file")
	if err := os.WriteFile(blockingFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := datadir.Root{
		Portable: true,
		Base:     base,
		Config:   filepath.Join(base, "config"),
		Cache:    blockingFile,
	}
	t.Cleanup(datadir.SetForTest(&r))

	h := newHarness(t, "")
	h.a.logs.Clear()
	h.a.attachDefaultLogSink()

	entries := h.a.logs.Snapshot()
	found := false
	for _, e := range entries {
		if e.Level == slog.LevelWarn && strings.Contains(e.Message, "disk logging unavailable") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected warning entry for sink init failure, got %+v", entries)
	}
}

func TestOutputPanelCopyAndOpenLogsToolbar(t *testing.T) {
	base := t.TempDir()
	r := datadir.Root{
		Portable: true,
		Base:     base,
		Config:   filepath.Join(base, "config"),
		Cache:    filepath.Join(base, "cache"),
	}
	t.Cleanup(datadir.SetForTest(&r))

	var revealed string
	prevShow := showLogsFolder
	showLogsFolder = func(path string) { revealed = path }
	t.Cleanup(func() { showLogsFolder = prevShow })

	root := writeTree(t, map[string]string{"a.txt": "text"})
	h := newHarness(t, root)
	h.a.logs.Clear()
	drainPosts(h)
	h.clearFeedback()

	h.a.term.setLayout(true, false, panelOutput)
	h.a.logs.Add(slog.LevelWarn, "lsp", "API_KEY=super_secret_panel_key Authorization: Bearer secret_bearer_tok")
	h.settle(func() bool { return h.a.logRev.Peek() == h.a.logs.Revision() })

	// Click Open Logs button and verify it reveals datadir.Root.LogsDir().
	if err := h.tt.Click(locales.MsgOpenLogs()); err != nil {
		t.Fatalf("clicking Open Logs button: %v", err)
	}
	if revealed != r.LogsDir() {
		t.Fatalf("Open Logs revealed %q, want %q", revealed, r.LogsDir())
	}

	// Click Copy button and verify redacted output is copied while in-memory entry stays intact.
	if err := h.tt.Click(locales.Copy()); err != nil {
		t.Fatalf("clicking Copy button: %v", err)
	}
	copied := h.a.ctx.Clipboard().Text()
	if strings.Contains(copied, "super_secret_panel_key") || strings.Contains(copied, "secret_bearer_tok") {
		t.Fatalf("copied Output panel text leaked secret: %q", copied)
	}
	if !strings.Contains(copied, "API_KEY=<redacted>") || !strings.Contains(copied, "Bearer <redacted>") {
		t.Fatalf("copied Output panel text missing redaction markers: %q", copied)
	}
	snap := h.a.logs.Snapshot()
	if len(snap) == 0 || !strings.Contains(snap[0].Message, "super_secret_panel_key") {
		t.Fatalf("in-memory structured log entry should remain unaltered: %+v", snap)
	}
	if len(h.feedback) == 0 || h.feedback[len(h.feedback)-1].kind != feedbackSuccess || h.feedback[len(h.feedback)-1].msg != locales.MsgCopiedOutput() {
		t.Fatalf("expected success feedback %q, got %+v", locales.MsgCopiedOutput(), h.feedback)
	}

	// Verify nil-ctx copyOutputLogs reports a failure notice instead of panicking or claiming success.
	noCtxApp := newApp(&config.Config{})
	noCtxApp.logs.Add(slog.LevelInfo, "app", "hello")
	var fb []feedbackEntry
	noCtxApp.feedback.onRecord = func(e feedbackEntry) { fb = append(fb, e) }
	noCtxApp.copyOutputLogs()
	if len(fb) == 0 || fb[len(fb)-1].kind != feedbackFailure || fb[len(fb)-1].msg != locales.MsgClipboardUnavailable() {
		t.Fatalf("expected clipboard unavailable failure, got %+v", fb)
	}
}
