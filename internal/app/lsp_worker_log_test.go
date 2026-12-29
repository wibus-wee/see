package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"see/internal/langserver"
	"see/internal/logs"
	"see/internal/lsp"
	"see/internal/operr"
)

func TestServerStateLogFailedAndDegraded(t *testing.T) {
	var a App

	failed := operr.New(operr.Unexpected, operr.Persistent, errors.New("raw-secret-stderr"))
	failed.Operation = "language-server session"
	failed.Finality = operr.Uncertain
	failed.Attempt = 3
	failed.Duration = 420 * time.Millisecond

	degraded := operr.New(operr.Timeout, operr.Temporary, errors.New("raw-rpc-error"))
	degraded.Operation = "textDocument/hover"
	degraded.Duration = 1500 * time.Millisecond

	a.serverStateLog("gopls", langserver.Degraded, degraded)
	a.serverStateLog("gopls", langserver.Failed, failed)

	entries := a.logs.Snapshot()
	if len(entries) != 2 {
		t.Fatalf("got %d log entries, want 2: %+v", len(entries), entries)
	}

	if entries[0].Level != slog.LevelWarn || entries[0].Source != "gopls" {
		t.Errorf("degraded entry = %+v, want WARN from gopls", entries[0])
	}
	for _, want := range []string{"Degraded:", "textDocument/hover", "timeout (temporary)", "duration=1.5s"} {
		if !strings.Contains(entries[0].Message, want) {
			t.Errorf("degraded message = %q, want substring %q", entries[0].Message, want)
		}
	}
	if strings.Contains(entries[0].Message, "raw-rpc-error") {
		t.Errorf("degraded message leaked raw cause: %q", entries[0].Message)
	}

	if entries[1].Level != slog.LevelError || entries[1].Source != "gopls" {
		t.Errorf("failed entry = %+v, want ERROR from gopls", entries[1])
	}
	for _, want := range []string{
		"Failed:",
		"language-server session",
		"unexpected (persistent)",
		"finality=uncertain",
		"attempt=3",
		"duration=420ms",
		"trace=[",
	} {
		if !strings.Contains(entries[1].Message, want) {
			t.Errorf("failed message = %q, want substring %q", entries[1].Message, want)
		}
	}
	if strings.Contains(entries[1].Message, "raw-secret-stderr") {
		t.Errorf("failed message leaked raw cause: %q", entries[1].Message)
	}
}

func TestLSPWorkerLoggerSkipsCancellation(t *testing.T) {
	var store logs.Store
	var logger lspWorkerLogger

	cases := []error{
		nil,
		context.Canceled,
		fmt.Errorf("wrapped: %w", context.Canceled),
		operr.New(operr.Cancelled, operr.Permanent, errors.New("cancelled by server")),
	}
	for _, err := range cases {
		if logger.log(&store, "gopls", "inlay-hints", err) {
			t.Errorf("expected cancellation/nil error %v to be skipped", err)
		}
	}
	if got := store.Snapshot(); len(got) != 0 {
		t.Fatalf("expected 0 log entries, got %+v", got)
	}
}

func TestLSPWorkerLoggerRateLimitsAndReportsSuppressed(t *testing.T) {
	var store logs.Store
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	logger := lspWorkerLogger{now: func() time.Time { return now }}

	timeoutErr := operr.New(operr.Timeout, operr.Temporary, context.DeadlineExceeded)
	timeoutErr.Operation = "textDocument/inlayHint"
	timeoutErr.Duration = 500 * time.Millisecond

	// First failure is logged immediately.
	if !logger.log(&store, "gopls", "inlay-hints", timeoutErr) {
		t.Fatal("expected first failure to be logged")
	}

	// Repeated failures for the same (server, feature, kind) within 30s are suppressed.
	now = now.Add(5 * time.Second)
	if logger.log(&store, "gopls", "inlay-hints", timeoutErr) {
		t.Fatal("expected second failure within cooldown to be suppressed")
	}
	now = now.Add(10 * time.Second)
	if logger.log(&store, "gopls", "inlay-hints", timeoutErr) {
		t.Fatal("expected third failure within cooldown to be suppressed")
	}

	// A different feature or kind is logged independently.
	if !logger.log(&store, "gopls", "semantic-tokens", timeoutErr) {
		t.Fatal("expected different feature to be logged independently")
	}

	// Once the 30s cooldown elapses, the next failure is logged with the suppressed count.
	now = now.Add(20 * time.Second) // 35s after initial log
	if !logger.log(&store, "gopls", "inlay-hints", timeoutErr) {
		t.Fatal("expected failure after cooldown to be logged")
	}

	entries := store.Snapshot()
	if len(entries) != 3 {
		t.Fatalf("got %d entries, want 3: %+v", len(entries), entries)
	}
	if entries[0].Level != slog.LevelWarn || entries[0].Source != "gopls" {
		t.Errorf("first entry = %+v, want WARN from gopls", entries[0])
	}
	if !strings.Contains(entries[0].Message, "inlay-hints:") || !strings.Contains(entries[0].Message, "timeout (temporary)") {
		t.Errorf("first entry message = %q", entries[0].Message)
	}
	if !strings.Contains(entries[2].Message, "(2 similar suppressed)") {
		t.Errorf("post-cooldown message = %q, want suppressed count", entries[2].Message)
	}
}

func TestToolsFetchPreservesConciseTextAndUnwrap(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	_, err := fetch(ctx, srv.URL, 1024)
	if err == nil {
		t.Fatal("expected error from canceled fetch")
	}
	if !strings.HasPrefix(err.Error(), "download failed: ") {
		t.Errorf("fetch error text = %q, want prefix %q", err.Error(), "download failed: ")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("errors.Is(err, context.Canceled) = false for %v", err)
	}
	if got := operr.Classify(err); got == nil || got.Kind != operr.Cancelled {
		t.Errorf("operr.Classify(err) = %+v, want kind=%s", got, operr.Cancelled)
	}

	wrapped := wrapDownloadError(io.ErrUnexpectedEOF)
	if !errors.Is(wrapped, io.ErrUnexpectedEOF) {
		t.Errorf("errors.Is(wrapped, io.ErrUnexpectedEOF) = false")
	}
	if !strings.HasPrefix(wrapped.Error(), "download failed: ") {
		t.Errorf("wrapped.Error() = %q, want prefix %q", wrapped.Error(), "download failed: ")
	}
}

func TestWelcomeGitClonePreservesErrorChain(t *testing.T) {
	badSrc := filepath.Join(t.TempDir(), "does-not-exist")
	dst := filepath.Join(t.TempDir(), "clone-target")
	err := gitClone(badSrc, dst)
	if err == nil {
		t.Fatal("expected gitClone to fail for nonexistent source")
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Errorf("expected errors.As(err, *exec.ExitError) to succeed, got %T (%v)", err, err)
	}
	if got := operr.Classify(err); got == nil || got.Kind != operr.Unexpected {
		t.Errorf("operr.Classify(err) = %+v, want kind=%s", got, operr.Unexpected)
	}
}

func TestLSPWorkerPathsLogToAppStore(t *testing.T) {
	var a App

	// diagnosticsHandler logs invalid URI conversion errors instead of returning silently.
	h := a.diagnosticsHandler(a.gen)
	h(nil, langserver.DiagnosticReport{URI: "http://example.com/not-a-file"})

	// followDocLink logs invalid URL parse errors instead of returning silently.
	a.followDocLink(&doc{path: "a.go"}, "http://[::1]:namedport")

	entries := a.logs.Snapshot()
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2: %+v", len(entries), entries)
	}
	if entries[0].Level != slog.LevelWarn || !strings.Contains(entries[0].Message, "diagnostics:") {
		t.Errorf("diagnostics entry = %+v, want WARN with diagnostics:", entries[0])
	}
	if entries[1].Level != slog.LevelWarn || !strings.Contains(entries[1].Message, "document-links/follow:") {
		t.Errorf("followDocLink entry = %+v, want WARN with document-links/follow:", entries[1])
	}
}

func TestServerStateLogAndShortErrPreserveStartupStderr(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatalf("look up go binary: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	_, startErr := lsp.Start(ctx, goBin, []string{"not-a-real-subcommand"}, lsp.Options{
		RootPath: t.TempDir(),
	})
	if startErr == nil {
		t.Fatal("expected lsp.Start to fail for invalid go subcommand")
	}

	var a App
	a.serverStateLog("gopls", langserver.Failed, startErr)
	entries := a.logs.Snapshot()
	if len(entries) != 1 {
		t.Fatalf("got %d log entries, want 1: %+v", len(entries), entries)
	}
	msg := entries[0].Message
	if !strings.Contains(msg, "unexpected (temporary)") {
		t.Errorf("log entry lost structured operr diagnostic: %q", msg)
	}
	if !strings.Contains(msg, "server stderr:") || !strings.Contains(msg, "unknown command") {
		t.Errorf("log entry dropped redacted server stderr: %q", msg)
	}

	gotShort := shortErr(startErr)
	if !strings.Contains(gotShort, "unknown command") {
		t.Errorf("shortErr = %q, want redacted stderr excerpt containing %q", gotShort, "unknown command")
	}
	if strings.Contains(gotShort, "unexpected (temporary)") {
		t.Errorf("shortErr = %q, should not show raw operr enum when stderr is available", gotShort)
	}

	// Non-Unexpected structured failures (e.g. protocol/config rejections)
	// should not be masked by an incidental startup stderr banner.
	invalidInput := operr.New(operr.InvalidInput, operr.Permanent, startErr)
	if got := shortErr(invalidInput); strings.Contains(got, "unknown command") {
		t.Errorf("shortErr(InvalidInput) = %q, should not overwrite structured protocol error with stderr", got)
	}
}
