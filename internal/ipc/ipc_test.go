package ipc

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testEndpoint(t *testing.T) string {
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

func TestIPCRoundTripWaitAndHostCrashUnblock(t *testing.T) {
	ep := testEndpoint(t)
	var srv *Server
	var handled []OpenPayload
	var sessions []string
	var mu sync.Mutex
	registered := make(chan string, 8)
	var err error
	srv, err = Listen(ep, func(sessionID string, req OpenPayload) error {
		mu.Lock()
		handled = append(handled, req)
		sessions = append(sessions, sessionID)
		mu.Unlock()
		registered <- sessionID
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// Fire-and-forget request returns immediately.
	code, err := Send(context.Background(), ep, OpenPayload{
		Targets: []Target{{Path: "/tmp/a.go", Line: 10, Col: 2, HasLocation: true}},
	})
	if err != nil || code != 0 {
		t.Fatalf("fire-and-forget Send: code=%d err=%v", code, err)
	}
	select {
	case <-registered:
	case <-time.After(5 * time.Second):
		t.Fatal("fire-and-forget request never reached handler")
	}

	// --wait blocks until CompleteSession wakes it.
	waitDone := make(chan struct {
		code int
		err  error
	}, 1)
	go func() {
		c, e := Send(context.Background(), ep, OpenPayload{
			Targets: []Target{{Path: "/tmp/b.go"}},
			Wait:    true,
		})
		waitDone <- struct {
			code int
			err  error
		}{c, e}
	}()

	var waitID string
	select {
	case waitID = <-registered:
	case <-time.After(5 * time.Second):
		t.Fatal("server never registered wait session")
	}
	if waitID == "" {
		t.Fatal("server registered empty wait session ID")
	}
	select {
	case res := <-waitDone:
		t.Fatalf("wait returned prematurely: %+v", res)
	default:
	}
	srv.CompleteSession(waitID, 0)
	select {
	case res := <-waitDone:
		if res.err != nil || res.code != 0 {
			t.Fatalf("completed wait: code=%d err=%v", res.code, res.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for completed wait session")
	}

	// Host crash / unexpected disconnect MUST unblock --wait with non-zero status.
	crashWait := make(chan struct {
		code int
		err  error
	}, 1)
	go func() {
		c, e := Send(context.Background(), ep, OpenPayload{
			Targets: []Target{{Path: "/tmp/c.go"}},
			Wait:    true,
		})
		crashWait <- struct {
			code int
			err  error
		}{c, e}
	}()
	select {
	case crashID := <-registered:
		if crashID == "" {
			t.Fatal("server registered empty crash-wait session ID")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server never registered crash-wait session")
	}
	_ = srv.Close()
	select {
	case crashRes := <-crashWait:
		if crashRes.code == 0 || !errors.Is(crashRes.err, ErrHostDisconnected) {
			t.Fatalf("expected non-zero ErrHostDisconnected on host crash, got code=%d err=%v", crashRes.code, crashRes.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for crash-wait session to unblock")
	}
}

// TestWaitSessionSurvivesCancelAfterOpen pins the handshake boundary: the
// context of Open covers the dial and handshake only. Cancelling it once Open
// returned must not close the session the caller is about to wait on.
func TestWaitSessionSurvivesCancelAfterOpen(t *testing.T) {
	oldProcs := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(oldProcs)

	ep := testEndpoint(t)
	sessions := make(chan string, 1)
	srv, err := Listen(ep, func(sessionID string, _ OpenPayload) error {
		if sessionID == "" {
			return errors.New("wait request without a session")
		}
		sessions <- sessionID
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	for i := range 200 {
		ctx, cancel := context.WithCancel(context.Background())
		sess, err := Open(ctx, ep, OpenPayload{Wait: true})
		if err != nil {
			cancel()
			t.Fatalf("iteration %d: Open: %v", i, err)
		}
		var sid string
		select {
		case sid = <-sessions:
		case <-time.After(5 * time.Second):
			cancel()
			t.Fatalf("iteration %d: handler never registered a session", i)
		}
		cancel()
		runtime.Gosched() // let the handshake watcher observe the cancellation
		srv.CompleteSession(sid, 0)
		code, err := sess.Wait(context.Background())
		if err != nil || code != 0 {
			t.Fatalf("iteration %d: Wait after cancel = (code=%d, err=%v), want (0, nil)", i, code, err)
		}
	}
}

type closeSpyConn struct {
	net.Conn
	closed atomic.Bool
}

func (c *closeSpyConn) Close() error {
	c.closed.Store(true)
	return nil
}

// TestHandshakeCancelDoesNotCloseSessionAfterFinish pins the handshake
// boundary: canceling the context once the handshake finished must leave the
// connection open for the returned session.
func TestHandshakeCancelDoesNotCloseSessionAfterFinish(t *testing.T) {
	oldProcs := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(oldProcs)

	for i := range 200 {
		ctx, cancel := context.WithCancel(context.Background())
		conn := &closeSpyConn{}
		finish := watchHandshakeCancel(ctx, conn)
		finish()
		cancel()
		runtime.Gosched()
		if conn.closed.Load() {
			t.Fatalf("iteration %d: cancel after handshake closed the connection", i)
		}
	}
}

func TestStdinStreamConcurrentIsolationBoundsAndCancel(t *testing.T) {
	dir := t.TempDir()
	s1, err := CreateStdinStream(dir, 1024)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := CreateStdinStream(dir, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if s1.Path == s2.Path {
		t.Fatalf("concurrent stdin streams shared the same path: %s", s1.Path)
	}
	defer CleanupStdinStream(s1.Path)
	defer CleanupStdinStream(s2.Path)

	// Multibyte UTF-8 truncation boundary preservation: repeated '世' (3 bytes each)
	big := strings.Repeat("世", 500) // 1500 bytes > 1024 max
	res := s1.Pump(context.Background(), strings.NewReader(big))
	if res.Err != nil || !res.Truncated {
		t.Fatalf("expected bounded truncation, got %+v", res)
	}
	// Truncated file size must align to valid UTF-8 rune boundaries (<= 1024 and %3 == 0).
	if res.BytesWritten > 1024 || res.BytesWritten%3 != 0 {
		t.Fatalf("UTF-8 rune split during truncation: wrote %d bytes", res.BytesWritten)
	}

	// Tab close early cancels pumping immediately.
	pr, pw := io.Pipe()
	done := make(chan StdinPumpResult, 1)
	go func() { done <- s2.Pump(context.Background(), pr) }()
	_, _ = pw.Write([]byte("chunk-1\n"))
	_ = WaitUntilStdinReadyOrClosed(context.Background(), s2.Path, time.Second)
	if err := SignalStdinCancel(s2.Path); err != nil {
		t.Fatal(err)
	}
	go func() {
		_, _ = pw.Write([]byte("chunk-2\n"))
		_ = pw.Close()
	}()
	cancelRes := <-done
	if !cancelRes.Cancelled {
		t.Fatalf("expected Cancelled=true when tab closed early, got %+v", cancelRes)
	}

	// CompleteUTF8Prefix never splits multi-byte sequences across chunk boundaries.
	seq := []byte("hi😀")
	comp, carry := CompleteUTF8Prefix(seq[:len(seq)-1])
	if !bytes.Equal(comp, []byte("hi")) || len(carry) != 3 {
		t.Fatalf("CompleteUTF8Prefix = (%q, %d), want (\"hi\", 3)", comp, len(carry))
	}
}

type fakeAcceptListener struct {
	acceptErr chan error
	closed    chan struct{}
	once      sync.Once
}

func newFakeAcceptListener() *fakeAcceptListener {
	return &fakeAcceptListener{
		acceptErr: make(chan error, 1),
		closed:    make(chan struct{}),
	}
}

func (l *fakeAcceptListener) Accept() (net.Conn, error) {
	select {
	case err := <-l.acceptErr:
		return nil, err
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *fakeAcceptListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *fakeAcceptListener) Addr() net.Addr {
	return &net.UnixAddr{Name: "fake-ipc", Net: "unix"}
}

func TestServerAcceptLoopErrorCallbackAndCloseSilence(t *testing.T) {
	t.Run("silent on Server.Close", func(t *testing.T) {
		ep := testEndpoint(t)
		errCh := make(chan error, 1)
		srv, err := Listen(ep, nil, WithErrorHandler(func(err error) {
			errCh <- err
		}))
		if err != nil {
			t.Fatal(err)
		}
		if err := srv.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-errCh:
			t.Fatalf("expected no error callback on Server.Close, got %v", got)
		default:
		}
	})

	t.Run("invokes callback on unexpected Accept error", func(t *testing.T) {
		ln := newFakeAcceptListener()
		errCh := make(chan error, 1)
		srv := newServer(ln, "fake-ipc", "", nil, nil, WithErrorHandler(func(err error) {
			errCh <- err
		}))
		defer srv.Close()

		wantErr := errors.New("socket accept failed")
		ln.acceptErr <- wantErr

		select {
		case got := <-errCh:
			if !errors.Is(got, wantErr) {
				t.Fatalf("error callback got %v, want %v", got, wantErr)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for error callback")
		}
	})
}

func TestOpenHandshakeCompleteAllAndWaitFlushed(t *testing.T) {
	ep := testEndpoint(t)
	srv, err := Listen(ep, func(sessionID string, req OpenPayload) error {
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// Open two concurrent --wait sessions via Open() so handshake completes immediately.
	s1, err := Open(context.Background(), ep, OpenPayload{
		Targets: []Target{{Path: "/tmp/one.go"}},
		Wait:    true,
	})
	if err != nil || s1 == nil || s1.SessionID() == "" {
		t.Fatalf("Open s1: sess=%v err=%v", s1, err)
	}
	s2, err := Open(context.Background(), ep, OpenPayload{
		Targets:     []Target{{Path: "/tmp/two.go"}},
		Wait:        true,
		NewInstance: true,
	})
	if err != nil || s2 == nil || s2.SessionID() == "" {
		t.Fatalf("Open s2: sess=%v err=%v", s2, err)
	}

	type waitRes struct {
		code int
		err  error
	}
	r1 := make(chan waitRes, 1)
	r2 := make(chan waitRes, 1)
	go func() {
		c, e := s1.Wait(context.Background())
		r1 <- waitRes{c, e}
	}()
	go func() {
		c, e := s2.Wait(context.Background())
		r2 <- waitRes{c, e}
	}()

	// Clean quit ordering: CompleteAll(0) -> WaitFlushed -> Close().
	srv.CompleteAll(0)
	srv.WaitFlushed(2 * time.Second)
	if err := srv.Close(); err != nil {
		t.Fatalf("srv.Close: %v", err)
	}

	for i, ch := range []chan waitRes{r1, r2} {
		select {
		case got := <-ch:
			if got.err != nil || got.code != 0 {
				t.Fatalf("waiter %d got code=%d err=%v, want code=0 err=nil", i+1, got.code, got.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for waiter %d after clean quit flush", i+1)
		}
	}
}

func TestIsolatedEndpointDistinctAndUsable(t *testing.T) {
	ep1, err := IsolatedEndpoint()
	if err != nil {
		t.Fatalf("IsolatedEndpoint 1: %v", err)
	}
	ep2, err := IsolatedEndpoint()
	if err != nil {
		t.Fatalf("IsolatedEndpoint 2: %v", err)
	}
	if ep1 == "" || ep2 == "" || ep1 == ep2 {
		t.Fatalf("expected distinct non-empty endpoints, got %q and %q", ep1, ep2)
	}
	if runtime.GOOS != "windows" && len(ep1) > 96 {
		t.Fatalf("unix isolated endpoint %q exceeds 96-byte budget (%d)", ep1, len(ep1))
	}

	var got OpenPayload
	srv, err := Listen(ep1, func(sessionID string, req OpenPayload) error {
		got = req
		return nil
	})
	if err != nil {
		t.Fatalf("Listen(%q): %v", ep1, err)
	}
	defer srv.Close()

	code, err := Send(context.Background(), ep1, OpenPayload{
		Targets:     []Target{{Path: "/tmp/iso.go"}},
		NewInstance: true,
	})
	if err != nil || code != 0 {
		t.Fatalf("Send to isolated endpoint: code=%d err=%v", code, err)
	}
	if !got.NewInstance || len(got.Targets) != 1 || got.Targets[0].Path != "/tmp/iso.go" {
		t.Fatalf("unexpected payload at isolated endpoint: %+v", got)
	}
}
