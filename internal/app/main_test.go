package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"see/internal/ipc"
)

func TestSetGTKUsePortalDefault(t *testing.T) {
	t.Run("unset with available portal", func(t *testing.T) {
		unsetGTKUsePortal(t)
		if err := setGTKUsePortalDefault(func() bool { return true }); err != nil {
			t.Fatal(err)
		}
		if got, ok := os.LookupEnv(gtkUsePortalEnv); !ok || got != "1" {
			t.Fatalf("GTK_USE_PORTAL = %q, set = %v, want \"1\"", got, ok)
		}
	})

	t.Run("unset without portal", func(t *testing.T) {
		unsetGTKUsePortal(t)
		if err := setGTKUsePortalDefault(func() bool { return false }); err != nil {
			t.Fatal(err)
		}
		if _, ok := os.LookupEnv(gtkUsePortalEnv); ok {
			t.Fatalf("GTK_USE_PORTAL was set without an available portal")
		}
	})

	for _, tc := range []struct {
		name  string
		value string
	}{
		{name: "enabled", value: "1"},
		{name: "disabled", value: "0"},
		{name: "empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(gtkUsePortalEnv, tc.value)
			called := false
			if err := setGTKUsePortalDefault(func() bool { called = true; return true }); err != nil {
				t.Fatal(err)
			}
			if called {
				t.Fatal("portal availability was checked despite an explicit value")
			}
			if got, ok := os.LookupEnv(gtkUsePortalEnv); !ok || got != tc.value {
				t.Fatalf("GTK_USE_PORTAL = %q, set = %v, want %q", got, ok, tc.value)
			}
		})
	}
}

func unsetGTKUsePortal(t *testing.T) {
	t.Helper()
	previous, wasSet := os.LookupEnv(gtkUsePortalEnv)
	if err := os.Unsetenv(gtkUsePortalEnv); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if wasSet {
			_ = os.Setenv(gtkUsePortalEnv, previous)
		} else {
			_ = os.Unsetenv(gtkUsePortalEnv)
		}
	})
}

func TestStartIPCServerLogsAndNotesFailures(t *testing.T) {
	t.Run("endpoint resolution failure", func(t *testing.T) {
		h := newHarness(t, "")
		oldEndpoint := ipcEffectiveEndpoint
		oldListen := ipcListen
		t.Cleanup(func() {
			ipcEffectiveEndpoint = oldEndpoint
			ipcListen = oldListen
		})

		var mu sync.Mutex
		var logs []string
		h.a.logf = func(format string, args ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(format, args...))
			mu.Unlock()
		}

		wantErr := errors.New("cannot resolve locks dir")
		ipcEffectiveEndpoint = func() (string, error) {
			return "", wantErr
		}
		listenCalled := false
		ipcListen = func(string, ipc.Handler, ...ipc.ListenOption) (*ipc.Server, error) {
			listenCalled = true
			return nil, nil
		}

		h.a.startIPCServer(nil)

		if listenCalled {
			t.Fatal("ipcListen should not be called when endpoint resolution fails")
		}
		if h.a.ipcServer != nil || h.a.ipcEndpoint != "" {
			t.Fatalf("unexpected ipcServer=%v ipcEndpoint=%q", h.a.ipcServer, h.a.ipcEndpoint)
		}
		mu.Lock()
		gotLogs := append([]string(nil), logs...)
		mu.Unlock()
		if len(gotLogs) != 1 || !strings.Contains(gotLogs[0], wantErr.Error()) {
			t.Fatalf("logs = %v, want 1 log containing %q", gotLogs, wantErr.Error())
		}
		if len(h.feedback) != 1 || h.feedback[0].kind != feedbackNote || h.feedback[0].msg != ipcUnavailableNotice {
			t.Fatalf("feedback = %+v, want one feedbackNote %q", h.feedback, ipcUnavailableNotice)
		}
	})

	t.Run("listen failure", func(t *testing.T) {
		h := newHarness(t, "")
		oldEndpoint := ipcEffectiveEndpoint
		oldListen := ipcListen
		t.Cleanup(func() {
			ipcEffectiveEndpoint = oldEndpoint
			ipcListen = oldListen
		})

		var mu sync.Mutex
		var logs []string
		h.a.logf = func(format string, args ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(format, args...))
			mu.Unlock()
		}

		wantErr := errors.New("permission denied binding socket")
		ipcEffectiveEndpoint = func() (string, error) {
			return "/tmp/see-test.sock", nil
		}
		ipcListen = func(string, ipc.Handler, ...ipc.ListenOption) (*ipc.Server, error) {
			return nil, wantErr
		}

		h.a.startIPCServer(nil)

		if h.a.ipcServer != nil || h.a.ipcEndpoint != "" {
			t.Fatalf("unexpected ipcServer=%v ipcEndpoint=%q", h.a.ipcServer, h.a.ipcEndpoint)
		}
		mu.Lock()
		gotLogs := append([]string(nil), logs...)
		mu.Unlock()
		if len(gotLogs) != 1 || !strings.Contains(gotLogs[0], wantErr.Error()) {
			t.Fatalf("logs = %v, want 1 log containing %q", gotLogs, wantErr.Error())
		}
		if len(h.feedback) != 1 || h.feedback[0].kind != feedbackNote || h.feedback[0].msg != ipcUnavailableNotice {
			t.Fatalf("feedback = %+v, want one feedbackNote %q", h.feedback, ipcUnavailableNotice)
		}
	})

	t.Run("runtime accept error dispatches through post", func(t *testing.T) {
		h := newHarness(t, "")
		oldEndpoint := ipcEffectiveEndpoint
		oldListen := ipcListen
		t.Cleanup(func() {
			ipcEffectiveEndpoint = oldEndpoint
			ipcListen = oldListen
		})

		var mu sync.Mutex
		var logs []string
		h.a.logf = func(format string, args ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(format, args...))
			mu.Unlock()
		}

		ep := filepath.Join(t.TempDir(), "runtime.endpoint")
		if runtime.GOOS != "windows" {
			d, err := os.MkdirTemp("/tmp", "see-app-ipc-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(d) })
			ep = filepath.Join(d, "s.sock")
		}
		ipcEffectiveEndpoint = func() (string, error) {
			return ep, nil
		}
		var capturedOpts []ipc.ListenOption
		ipcListen = func(endpoint string, handler ipc.Handler, opts ...ipc.ListenOption) (*ipc.Server, error) {
			capturedOpts = append(capturedOpts, opts...)
			return ipc.Listen(endpoint, handler, opts...)
		}

		h.a.startIPCServer(nil)
		if h.a.ipcServer == nil {
			t.Fatal("expected ipcServer to start")
		}
		t.Cleanup(func() { _ = h.a.ipcServer.Close() })
		if len(capturedOpts) == 0 {
			t.Fatal("expected startIPCServer to pass an error handler ListenOption")
		}
	})
}
