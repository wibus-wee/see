package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"see/internal/config"
	"see/internal/datadir"
	"see/internal/ipc"
	"see/internal/lsp"
	"see/internal/platform"
	"see/internal/safego"
)

func waitForCrashLog(t *testing.T, cacheDir string, wantCount int) []string {
	t.Helper()
	crashDir := filepath.Join(cacheDir, "crashes")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		entries, err := os.ReadDir(crashDir)
		if err == nil {
			var files []string
			for _, e := range entries {
				if !e.IsDir() && strings.HasPrefix(e.Name(), "crash-") && strings.HasSuffix(e.Name(), ".log") {
					path := filepath.Join(crashDir, e.Name())
					if raw, err := os.ReadFile(path); err == nil && len(raw) > 0 && bytes.Contains(raw, []byte("Stack Trace:")) {
						files = append(files, path)
					}
				}
			}
			if len(files) >= wantCount {
				return files
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d crash log(s) in %s", wantCount, crashDir)
	return nil
}

func TestSafeGoWorkerPanicWritesScrubbedCrashLogAndPostsNotice(t *testing.T) {
	base := t.TempDir()
	cacheDir := filepath.Join(base, "cache")
	restoreDir := datadir.SetForTest(&datadir.Root{
		Portable: true,
		Base:     base,
		Config:   filepath.Join(base, "config"),
		Cache:    cacheDir,
	})
	defer restoreDir()

	rt, restoreCrash := initCrashLogging("0.4.5-test")
	defer restoreCrash()
	if !rt.portable {
		t.Fatal("expected initCrashLogging to honor portable mode from datadir.Resolve()")
	}

	a := newApp(config.Load(""))
	var (
		logMu   sync.Mutex
		logMsgs []string
	)
	a.logf = func(format string, args ...any) {
		logMu.Lock()
		logMsgs = append(logMsgs, fmt.Sprintf(format, args...))
		logMu.Unlock()
	}

	var recorded []feedbackEntry
	prevLog := feedbackLog
	feedbackLog = &recorded
	defer func() { feedbackLog = prevLog }()

	posted := make(chan func(), 1)
	a.post.set(platform.SchedulerFunc(func(fn func()) {
		posted <- fn
	}))

	done := make(chan struct{})
	a.safeGo("test/worker-panic", func() {
		defer close(done)
		panic("kaboom GITHUB_TOKEN=ghp_abcdefghijklmnopqrstuvwxyz123456 Authorization: Bearer topsecret.jwt.token")
	})
	<-done

	// Wait for the posted UI notice before reading the crash log: defer close(done)
	// runs inside the panicking fn before safego's deferred recovery finishes
	// CrashLogWriter.Write, whereas notifyWorkerPanic posts the UI notice only
	// after the crash log write completes. Execute the posted UI callback on the
	// test goroutine (mirroring the main UI thread in production) so
	// feedbackLog/recorded are never accessed concurrently.
	select {
	case fn := <-posted:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for posted UI notice")
	}

	files := waitForCrashLog(t, cacheDir, 1)
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("crash log perm = %o, want 0600", fi.Mode().Perm())
	}

	content := string(raw)
	for _, want := range []string{
		"Subsystem: test/worker-panic",
		"See Version: 0.4.5-test",
		"Portable Mode: true",
		"Stack Trace:",
		"<redacted>",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("crash log missing %q:\n%s", want, content)
		}
	}
	for _, leaked := range []string{"ghp_abcdefghijklmnopqrstuvwxyz123456", "topsecret.jwt.token"} {
		if strings.Contains(content, leaked) {
			t.Fatalf("crash log leaked secret %q:\n%s", leaked, content)
		}
	}

	logMu.Lock()
	defer logMu.Unlock()
	if len(logMsgs) == 0 {
		t.Fatal("expected a.logf to record worker panic")
	}
	if strings.Contains(logMsgs[0], "ghp_abcdefghijklmnopqrstuvwxyz123456") {
		t.Fatalf("a.logf leaked secret: %q", logMsgs[0])
	}
	if len(recorded) == 0 || recorded[0].kind != feedbackNote || !strings.Contains(recorded[0].msg, "test/worker-panic") {
		t.Fatalf("expected non-blocking feedbackNote for test/worker-panic, got %+v", recorded)
	}
}

type panickingLSPHandler struct{}

func (panickingLSPHandler) Handle(context.Context, string, json.RawMessage) (any, error) {
	panic("lsp handler crash API_SECRET=lsp_super_secret_123")
}

func (panickingLSPHandler) Notify(string, json.RawMessage) {}

func TestLSPHandlerPanicRecoversAndWritesCrashLog(t *testing.T) {
	cacheDir := t.TempDir()
	restoreDir := datadir.SetForTest(&datadir.Root{Cache: cacheDir})
	defer restoreDir()

	rt, restoreCrash := initCrashLogging("0.4.5-test")
	defer restoreCrash()

	notified := make(chan safego.Report, 1)
	rt.setUINotifier(func(rep safego.Report) {
		select {
		case notified <- rep:
		default:
		}
	})

	var out bytes.Buffer
	conn := lsp.NewConn(&out, panickingLSPHandler{}, nil)

	body := `{"jsonrpc":"2.0","id":1,"method":"workspace/applyEdit","params":{}}`
	frame := fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(body), body)
	if err := conn.Run(strings.NewReader(frame)); err != lsp.ErrClosed {
		t.Fatalf("conn.Run err = %v, want ErrClosed", err)
	}
	<-conn.Done()

	select {
	case rep := <-notified:
		if rep.Subsystem != "lsp/serve" {
			t.Fatalf("notified subsystem = %q, want lsp/serve", rep.Subsystem)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for UI notifier on LSP handler panic")
	}

	files := waitForCrashLog(t, cacheDir, 1)
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if !strings.Contains(content, "Subsystem: lsp/serve") {
		t.Fatalf("crash log missing lsp/serve subsystem:\n%s", content)
	}
	if strings.Contains(content, "lsp_super_secret_123") {
		t.Fatalf("crash log leaked LSP secret:\n%s", content)
	}
}

func testIPCEndpoint(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return filepath.Join(t.TempDir(), "test.endpoint")
	}
	dir, err := os.MkdirTemp("/tmp", "see-ipc-t-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "s.sock")
}

func TestIPCHandlerPanicRecoversAndWritesCrashLog(t *testing.T) {
	cacheDir := t.TempDir()
	restoreDir := datadir.SetForTest(&datadir.Root{Cache: cacheDir})
	defer restoreDir()

	_, restoreCrash := initCrashLogging("0.4.5-test")
	defer restoreCrash()

	endpoint := testIPCEndpoint(t)
	srv, err := ipc.Listen(endpoint, func(sessionID string, req ipc.OpenPayload) error {
		panic("ipc handler boom GITHUB_TOKEN=ghp_ipcsecretvalue1234567890")
	})
	if err != nil {
		t.Fatalf("ipc.Listen: %v", err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = ipc.Send(ctx, srv.Endpoint(), ipc.OpenPayload{
		Targets: []ipc.Target{{Path: "/tmp/example.go"}},
	})

	files := waitForCrashLog(t, cacheDir, 1)
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if !strings.Contains(content, "Subsystem: ipc/serve") {
		t.Fatalf("crash log missing ipc/serve subsystem:\n%s", content)
	}
	if strings.Contains(content, "ghp_ipcsecretvalue1234567890") {
		t.Fatalf("crash log leaked IPC secret:\n%s", content)
	}
}

func TestConfigWatcherPanicRecoversAndWritesCrashLog(t *testing.T) {
	cacheDir := t.TempDir()
	restoreDir := datadir.SetForTest(&datadir.Root{Cache: cacheDir})
	defer restoreDir()

	_, restoreCrash := initCrashLogging("0.4.5-test")
	defer restoreCrash()

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	a := newApp(config.Load(cfgPath))
	a.logf = func(string, ...any) {}
	prevWatch := watchFiles
	watchFiles = func(context.Context, string, mygo.FileWatchOptions) (fileWatcher, error) {
		panic("watcher boom PASSWORD=supersecretpassword")
	}
	defer func() { watchFiles = prevWatch }()
	a.startConfigWatch()
	defer func() {
		if a.configWatchCancel != nil {
			a.configWatchCancel()
		}
	}()

	files := waitForCrashLog(t, cacheDir, 1)
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if !strings.Contains(content, "config_watch") {
		t.Fatalf("crash log missing config_watch subsystem:\n%s", content)
	}
	if strings.Contains(content, "supersecretpassword") {
		t.Fatalf("crash log leaked watcher secret:\n%s", content)
	}
}

func TestHandleMainPanicWritesScrubbedCrashLog(t *testing.T) {
	cacheDir := t.TempDir()
	restoreDir := datadir.SetForTest(&datadir.Root{Cache: cacheDir})
	defer restoreDir()

	rt, restoreCrash := initCrashLogging("0.4.5-main")
	defer restoreCrash()

	// Silence stderr output during the test.
	origStderr := os.Stderr
	r, w, err := os.Pipe()
	if err == nil {
		os.Stderr = w
		defer func() {
			os.Stderr = origStderr
			_ = w.Close()
			_, _ = io.ReadAll(r)
			_ = r.Close()
		}()
	}

	path := handleMainPanic(rt, "main crash SECRET_KEY=topsecretmainvalue", []byte("goroutine 1 [running]:\nmain.main()\n"))
	if path == "" {
		t.Fatal("expected handleMainPanic to return crash log path")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	for _, want := range []string{
		"Subsystem: main",
		"See Version: 0.4.5-main",
		"Stack Trace:",
		"goroutine 1 [running]:",
		"<redacted>",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("main crash log missing %q:\n%s", want, content)
		}
	}
	if strings.Contains(content, "topsecretmainvalue") {
		t.Fatalf("main crash log leaked secret:\n%s", content)
	}
}
