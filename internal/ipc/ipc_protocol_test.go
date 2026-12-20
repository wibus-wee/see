package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"see/internal/datadir"
)

// pipeListener is an in-memory net.Listener backed by net.Pipe connections,
// allowing deterministic cross-platform testing of Serve and serveConn without OS sockets.
type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{
		conns:  make(chan net.Conn, 8),
		closed: make(chan struct{}),
	}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pipeListener) Addr() net.Addr {
	return &net.UnixAddr{Name: "pipe-ipc", Net: "unix"}
}

func (l *pipeListener) dial(t *testing.T) net.Conn {
	t.Helper()
	client, server := net.Pipe()
	select {
	case l.conns <- server:
		return client
	case <-l.closed:
		_ = client.Close()
		_ = server.Close()
		t.Fatal("pipeListener already closed")
		return nil
	}
}

// startRawEndpointListener starts a raw listener compatible with dialPlatform on
// both Unix (domain socket) and Windows (loopback TCP with inline token).
func startRawEndpointListener(t *testing.T, handle func(net.Conn)) string {
	t.Helper()
	var (
		ln net.Listener
		ep string
	)
	if runtime.GOOS == "windows" {
		var err error
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen tcp: %v", err)
		}
		ep = ln.Addr().String() + "#raw-test-token"
	} else {
		ep = testEndpoint(t)
		var err error
		ln, err = net.Listen("unix", ep)
		if err != nil {
			t.Fatalf("listen unix %s: %v", ep, err)
		}
		if err := os.Chmod(ep, 0o600); err != nil {
			_ = ln.Close()
			t.Fatalf("chmod %s: %v", ep, err)
		}
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(conn net.Conn) {
				defer wg.Done()
				defer conn.Close()
				handle(conn)
			}(c)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	return ep
}

func readEnvelope(t *testing.T, conn net.Conn) Envelope {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		t.Fatalf("readEnvelope: %v", err)
	}
	var env Envelope
	if err := json.Unmarshal(line, &env); err != nil {
		t.Fatalf("unmarshal envelope %q: %v", string(line), err)
	}
	return env
}

func TestServerEndpointEffectiveEndpointDefaultLockPathAndProbe(t *testing.T) {
	var nilSrv *Server
	if got := nilSrv.Endpoint(); got != "" {
		t.Fatalf("nil Server.Endpoint() = %q, want empty", got)
	}
	nilSrv.CompleteSession("x", 0)
	nilSrv.CompleteAll(0)
	nilSrv.WaitFlushed(time.Millisecond)
	if err := nilSrv.Close(); err != nil {
		t.Fatalf("nil Server.Close() = %v, want nil", err)
	}

	ep := testEndpoint(t)
	if got := DefaultLockPath(ep); got != ep+".lock" {
		t.Fatalf("DefaultLockPath(%q) = %q, want %q", ep, got, ep+".lock")
	}

	// Probe returns false before any server is listening.
	if Probe(context.Background(), ep) {
		t.Fatalf("Probe(%q) = true before Listen, want false", ep)
	}

	srv, err := Listen(ep, nil)
	if err != nil {
		t.Fatalf("Listen(%q): %v", ep, err)
	}
	if got := srv.Endpoint(); got != ep {
		t.Fatalf("Server.Endpoint() = %q, want %q", got, ep)
	}
	if !Probe(context.Background(), ep) {
		t.Fatalf("Probe(%q) = false while server active, want true", ep)
	}

	// EffectiveEndpoint respects SEE_IPC_ENDPOINT, and Probe("") uses DefaultEndpoint().
	t.Setenv(EnvEndpoint, ep)
	eff, err := EffectiveEndpoint()
	if err != nil || eff != ep {
		t.Fatalf("EffectiveEndpoint() with env = (%q, %v), want (%q, nil)", eff, err, ep)
	}
	if !Probe(context.Background(), "") {
		t.Fatalf("Probe(\"\") = false with SEE_IPC_ENDPOINT=%q, want true", ep)
	}

	if err := srv.Close(); err != nil {
		t.Fatalf("srv.Close: %v", err)
	}
	// Double Close is a safe no-op.
	if err := srv.Close(); err != nil {
		t.Fatalf("second srv.Close: %v", err)
	}
	if Probe(context.Background(), ep) {
		t.Fatalf("Probe(%q) = true after Close, want false", ep)
	}

	// EffectiveEndpoint falls back to DefaultEndpoint() when SEE_IPC_ENDPOINT is empty.
	t.Setenv(EnvEndpoint, "")
	t.Cleanup(datadir.SetForTest(&datadir.Root{Cache: t.TempDir()}))
	fallbackEP, err := EffectiveEndpoint()
	if err != nil || fallbackEP == "" {
		t.Fatalf("EffectiveEndpoint() fallback = (%q, %v), want non-empty path", fallbackEP, err)
	}
}

func TestConstantTimeEqual(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"", "", true},
		{"secret-token", "secret-token", true},
		{"secret-token", "secret-tokeN", false},
		{"short", "longer-token", false},
		{"token", "", false},
	}
	for _, tc := range cases {
		if got := constantTimeEqual(tc.a, tc.b); got != tc.want {
			t.Errorf("constantTimeEqual(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestServeInMemoryListener(t *testing.T) {
	ln := newPipeListener()
	handled := make(chan OpenPayload, 1)
	srv := Serve(ln, "in-memory-ep", func(sessionID string, req OpenPayload) error {
		handled <- req
		return nil
	})
	defer srv.Close()

	if got := srv.Endpoint(); got != "in-memory-ep" {
		t.Fatalf("Serve.Endpoint() = %q, want %q", got, "in-memory-ep")
	}

	conn := ln.dial(t)
	defer conn.Close()
	if err := writeEnvelope(conn, Envelope{
		Version: ProtocolVersion,
		Kind:    "open",
		Open:    &OpenPayload{Targets: []Target{{Path: "/tmp/inmem.go"}}},
	}); err != nil {
		t.Fatalf("writeEnvelope: %v", err)
	}
	ack := readEnvelope(t, conn)
	if ack.Kind != "ack" || ack.Ack == nil || !ack.Ack.Accepted {
		t.Fatalf("unexpected ack: %+v", ack)
	}
	select {
	case got := <-handled:
		if len(got.Targets) != 1 || got.Targets[0].Path != "/tmp/inmem.go" {
			t.Fatalf("handler got %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for handler")
	}
}

func TestServeConnRejectionBranches(t *testing.T) {
	t.Run("empty disconnect", func(t *testing.T) {
		ln := newPipeListener()
		srv := Serve(ln, "pipe", nil)
		defer srv.Close()

		conn := ln.dial(t)
		_ = conn.Close()
		// Server.Close waits for all serveConn goroutines to exit cleanly.
		if err := srv.Close(); err != nil {
			t.Fatalf("srv.Close: %v", err)
		}
	})

	t.Run("malformed JSON", func(t *testing.T) {
		ln := newPipeListener()
		srv := Serve(ln, "pipe", nil)
		defer srv.Close()

		conn := ln.dial(t)
		defer conn.Close()
		if _, err := conn.Write([]byte("{not-json\n")); err != nil {
			t.Fatalf("write: %v", err)
		}
		ack := readEnvelope(t, conn)
		if ack.Kind != "ack" || ack.Ack == nil || ack.Ack.Accepted || ack.Ack.Error != "invalid ipc payload" {
			t.Fatalf("malformed JSON ack = %+v, want invalid ipc payload", ack)
		}
	})

	t.Run("version mismatch", func(t *testing.T) {
		ln := newPipeListener()
		srv := Serve(ln, "pipe", nil)
		defer srv.Close()

		conn := ln.dial(t)
		defer conn.Close()
		if err := writeEnvelope(conn, Envelope{
			Version: ProtocolVersion + 99,
			Kind:    "open",
			Open:    &OpenPayload{},
		}); err != nil {
			t.Fatalf("writeEnvelope: %v", err)
		}
		ack := readEnvelope(t, conn)
		if ack.Kind != "ack" || ack.Ack == nil || ack.Ack.Accepted || ack.Ack.Error != ErrVersionMismatch.Error() {
			t.Fatalf("version mismatch ack = %+v, want %q", ack, ErrVersionMismatch.Error())
		}
	})

	t.Run("unauthorized auth token", func(t *testing.T) {
		ln := newPipeListener()
		called := false
		srv := newServer(ln, "pipe", "expected-secret", func(sessionID string, req OpenPayload) error {
			called = true
			return nil
		}, nil)
		defer srv.Close()

		// Wrong token rejected.
		badConn := ln.dial(t)
		if err := writeEnvelope(badConn, Envelope{
			Version:   ProtocolVersion,
			Kind:      "open",
			AuthToken: "wrong-secret",
			Open:      &OpenPayload{},
		}); err != nil {
			t.Fatalf("writeEnvelope bad: %v", err)
		}
		ack := readEnvelope(t, badConn)
		_ = badConn.Close()
		if ack.Kind != "ack" || ack.Ack == nil || ack.Ack.Accepted || ack.Ack.Error != ErrUnauthorized.Error() {
			t.Fatalf("unauthorized ack = %+v, want %q", ack, ErrUnauthorized.Error())
		}
		if called {
			t.Fatal("handler was invoked despite unauthorized token")
		}

		// Correct token accepted.
		goodConn := ln.dial(t)
		defer goodConn.Close()
		if err := writeEnvelope(goodConn, Envelope{
			Version:   ProtocolVersion,
			Kind:      "open",
			AuthToken: "expected-secret",
			Open:      &OpenPayload{},
		}); err != nil {
			t.Fatalf("writeEnvelope good: %v", err)
		}
		goodAck := readEnvelope(t, goodConn)
		if goodAck.Kind != "ack" || goodAck.Ack == nil || !goodAck.Ack.Accepted {
			t.Fatalf("authorized ack = %+v, want accepted", goodAck)
		}
		if !called {
			t.Fatal("handler was not invoked for authorized token")
		}
	})

	t.Run("unsupported request kind and nil Open payload", func(t *testing.T) {
		ln := newPipeListener()
		srv := Serve(ln, "pipe", nil)
		defer srv.Close()

		for _, env := range []Envelope{
			{Version: ProtocolVersion, Kind: "ping"},
			{Version: ProtocolVersion, Kind: "open", Open: nil},
		} {
			conn := ln.dial(t)
			if err := writeEnvelope(conn, env); err != nil {
				t.Fatalf("writeEnvelope(%+v): %v", env, err)
			}
			ack := readEnvelope(t, conn)
			_ = conn.Close()
			if ack.Kind != "ack" || ack.Ack == nil || ack.Ack.Accepted || ack.Ack.Error != "unsupported ipc request kind" {
				t.Fatalf("unsupported kind (%+v) ack = %+v", env, ack)
			}
		}
	})

	t.Run("handler error cleans up waiter", func(t *testing.T) {
		ln := newPipeListener()
		wantErr := errors.New("cannot open target")
		srv := Serve(ln, "pipe", func(sessionID string, req OpenPayload) error {
			if sessionID == "" {
				t.Error("expected non-empty sessionID for Wait request")
			}
			return wantErr
		})
		defer srv.Close()

		conn := ln.dial(t)
		defer conn.Close()
		if err := writeEnvelope(conn, Envelope{
			Version: ProtocolVersion,
			Kind:    "open",
			Open:    &OpenPayload{Wait: true},
		}); err != nil {
			t.Fatalf("writeEnvelope: %v", err)
		}
		ack := readEnvelope(t, conn)
		if ack.Kind != "ack" || ack.Ack == nil || ack.Ack.Accepted || ack.Ack.Error != wantErr.Error() {
			t.Fatalf("handler error ack = %+v, want %q", ack, wantErr.Error())
		}

		srv.mu.Lock()
		waiters := len(srv.waiters)
		flushing := len(srv.flushing)
		srv.mu.Unlock()
		if waiters != 0 || flushing != 0 {
			t.Fatalf("leaked waiter state after handler error: waiters=%d flushing=%d", waiters, flushing)
		}
	})

	t.Run("early client hangup cleans up waiter", func(t *testing.T) {
		ln := newPipeListener()
		srv := Serve(ln, "pipe", func(sessionID string, req OpenPayload) error {
			return nil
		})
		defer srv.Close()

		conn := ln.dial(t)
		if err := writeEnvelope(conn, Envelope{
			Version: ProtocolVersion,
			Kind:    "open",
			Open:    &OpenPayload{Wait: true},
		}); err != nil {
			t.Fatalf("writeEnvelope: %v", err)
		}
		ack := readEnvelope(t, conn)
		if ack.Kind != "ack" || ack.Ack == nil || !ack.Ack.Accepted || ack.Ack.SessionID == "" {
			t.Fatalf("expected accepted wait ack, got %+v", ack)
		}

		// Client hangs up without waiting for ClosePayload.
		_ = conn.Close()

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			srv.mu.Lock()
			n := len(srv.waiters)
			srv.mu.Unlock()
			if n == 0 {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("waiter was not cleaned up after early client hangup")
	})
}

func TestSendClientErrorHandling(t *testing.T) {
	t.Run("context cancellation during wait", func(t *testing.T) {
		ep := testEndpoint(t)
		registered := make(chan string, 1)
		srv, err := Listen(ep, func(sessionID string, req OpenPayload) error {
			registered <- sessionID
			return nil
		})
		if err != nil {
			t.Fatalf("Listen: %v", err)
		}
		defer srv.Close()

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct {
			code int
			err  error
		}, 1)
		go func() {
			c, e := Send(ctx, ep, OpenPayload{Wait: true})
			done <- struct {
				code int
				err  error
			}{c, e}
		}()

		select {
		case <-registered:
		case <-time.After(2 * time.Second):
			cancel()
			t.Fatal("timed out waiting for wait session registration")
		}
		cancel()

		select {
		case res := <-done:
			if res.code == 0 || !errors.Is(res.err, context.Canceled) {
				t.Fatalf("canceled Send = (code=%d, err=%v), want non-zero context.Canceled", res.code, res.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for canceled Send to return")
		}
	})

	t.Run("non-zero ClosePayload exit code", func(t *testing.T) {
		ep := testEndpoint(t)
		var srv *Server
		var err error
		srv, err = Listen(ep, func(sessionID string, req OpenPayload) error {
			go srv.CompleteSession(sessionID, 42)
			return nil
		})
		if err != nil {
			t.Fatalf("Listen: %v", err)
		}
		defer srv.Close()

		code, err := Send(context.Background(), ep, OpenPayload{Wait: true})
		if err != nil || code != 42 {
			t.Fatalf("Send with exit 42 = (code=%d, err=%v), want (42, nil)", code, err)
		}
	})

	t.Run("malformed handshake replies", func(t *testing.T) {
		cases := []struct {
			name    string
			reply   string
			wantErr error
			wantSub string
		}{
			{
				name:    "invalid JSON ack",
				reply:   "{bad-json\n",
				wantSub: "invalid character",
			},
			{
				name:    "version mismatch ack",
				reply:   `{"version":999,"kind":"ack","ack":{"accepted":true}}` + "\n",
				wantErr: ErrVersionMismatch,
			},
			{
				name:    "unexpected kind",
				reply:   `{"version":1,"kind":"close"}` + "\n",
				wantSub: "unexpected ipc handshake reply",
			},
			{
				name:    "rejected ack with error",
				reply:   `{"version":1,"kind":"ack","ack":{"accepted":false,"error":"host busy"}}` + "\n",
				wantSub: "host busy",
			},
			{
				name:    "EOF before ack",
				reply:   "",
				wantErr: ErrHostDisconnected,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				ep := startRawEndpointListener(t, func(c net.Conn) {
					_, _ = bufio.NewReader(c).ReadBytes('\n')
					if tc.reply != "" {
						_, _ = c.Write([]byte(tc.reply))
					}
				})
				code, err := Send(context.Background(), ep, OpenPayload{})
				if code == 0 || err == nil {
					t.Fatalf("Send = (code=%d, err=%v), want error", code, err)
				}
				if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
					t.Fatalf("Send err = %v, want %v", err, tc.wantErr)
				}
				if tc.wantSub != "" && !strings.Contains(err.Error(), tc.wantSub) {
					t.Fatalf("Send err = %q, want substring %q", err.Error(), tc.wantSub)
				}
			})
		}
	})

	t.Run("truncated and malformed close frames", func(t *testing.T) {
		cases := []struct {
			name       string
			closeFrame string
		}{
			{"truncated without newline", `{"version":1,"kind":"close","close":{"sessionId":"s1"`},
			{"invalid JSON close frame", "{broken\n"},
			{"wrong kind in close frame", `{"version":1,"kind":"ack","ack":{"accepted":true}}` + "\n"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				ep := startRawEndpointListener(t, func(c net.Conn) {
					_, _ = bufio.NewReader(c).ReadBytes('\n')
					_ = writeEnvelope(c, Envelope{
						Version: ProtocolVersion,
						Kind:    "ack",
						Ack:     &AckPayload{Accepted: true, SessionID: "s1"},
					})
					_, _ = c.Write([]byte(tc.closeFrame))
				})
				code, err := Send(context.Background(), ep, OpenPayload{Wait: true})
				if code == 0 || !errors.Is(err, ErrHostDisconnected) {
					t.Fatalf("Send(%s) = (code=%d, err=%v), want non-zero ErrHostDisconnected", tc.name, code, err)
				}
			})
		}
	})

	t.Run("WaitSession nil receiver", func(t *testing.T) {
		var nilSess *WaitSession
		if got := nilSess.SessionID(); got != "" {
			t.Fatalf("nil WaitSession.SessionID() = %q, want empty", got)
		}
		if err := nilSess.Close(); err != nil {
			t.Fatalf("nil WaitSession.Close() = %v, want nil", err)
		}
		if code, err := nilSess.Wait(context.Background()); code != 0 || err != nil {
			t.Fatalf("nil WaitSession.Wait() = (%d, %v), want (0, nil)", code, err)
		}
	})
}

func TestWaitFlushedEdgeCases(t *testing.T) {
	ln := newPipeListener()
	srv := Serve(ln, "pipe", nil)
	defer srv.Close()

	// Empty flushing map returns immediately.
	srv.WaitFlushed(time.Second)

	// Timeout expires when flushing channel stays open.
	stuck := make(chan struct{})
	srv.mu.Lock()
	srv.flushing["stuck"] = stuck
	srv.mu.Unlock()
	srv.WaitFlushed(5 * time.Millisecond)

	// timeout <= 0 waits until channel closes.
	close(stuck)
	srv.WaitFlushed(0)
}
