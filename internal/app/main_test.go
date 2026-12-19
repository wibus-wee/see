package app

import (
	"errors"
	"fmt"
	"net"
	"os"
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

		ln := &fakeIPCListener{
			acceptErr: make(chan error, 1),
			closed:    make(chan struct{}),
		}
		ipcEffectiveEndpoint = func() (string, error) {
			return "fake-ipc-endpoint", nil
		}
		var capturedOpts []ipc.ListenOption
		var listenErr error
		ipcListen = func(endpoint string, handler ipc.Handler, opts ...ipc.ListenOption) (*ipc.Server, error) {
			capturedOpts = append(capturedOpts, opts...)
			srv := ipc.Serve(ln, endpoint, handler, opts...)
			return srv, listenErr
		}

		h.a.startIPCServer(nil)
		if h.a.ipcServer == nil {
			mu.Lock()
			gotLogs := append([]string(nil), logs...)
			mu.Unlock()
			t.Fatalf("expected ipcServer to start (listenErr=%v, logs=%v)", listenErr, gotLogs)
		}
		t.Cleanup(func() { _ = h.a.ipcServer.Close() })
		if len(capturedOpts) == 0 {
			t.Fatal("expected startIPCServer to pass an error handler ListenOption")
		}

		wantErr := errors.New("ipc accept loop broken")
		ln.acceptErr <- wantErr

		h.settle(func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(logs) > 0
		})

		mu.Lock()
		gotLogs := append([]string(nil), logs...)
		mu.Unlock()
		if len(gotLogs) != 1 || !strings.Contains(gotLogs[0], "ipc accept") || !strings.Contains(gotLogs[0], wantErr.Error()) {
			t.Fatalf("logs = %v, want 1 log containing \"ipc accept\" and %q", gotLogs, wantErr.Error())
		}
		if len(h.feedback) != 1 || h.feedback[0].kind != feedbackNote || h.feedback[0].msg != ipcUnavailableNotice {
			t.Fatalf("feedback = %+v, want one feedbackNote %q", h.feedback, ipcUnavailableNotice)
		}
	})
}

type fakeIPCListener struct {
	acceptErr chan error
	closed    chan struct{}
	once      sync.Once
}

func (l *fakeIPCListener) Accept() (net.Conn, error) {
	select {
	case err := <-l.acceptErr:
		return nil, err
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *fakeIPCListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *fakeIPCListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0}
}
