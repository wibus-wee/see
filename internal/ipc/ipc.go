// Package ipc provides user-private, versioned CLI-to-host IPC transport,
// cold-start serialization locks, --wait lifecycle tracking, and isolated
// bounded streaming for stdin (`SPEC-014` REQ-CLI-030..050).
package ipc

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"see/internal/safego"
)

const (
	// ProtocolVersion is incremented whenever the wire framing changes incompatibly.
	ProtocolVersion = 1
	// EnvEndpoint overrides the IPC endpoint and is propagated to embedded terminals.
	EnvEndpoint = "SEE_IPC_ENDPOINT"
)

var (
	// ErrVersionMismatch indicates the peer uses an incompatible IPC protocol version.
	ErrVersionMismatch = errors.New("ipc protocol version mismatch")
	// ErrHostDisconnected indicates the host exited or crashed while --wait was active.
	ErrHostDisconnected = errors.New("host disconnected before session closed")
	// ErrUnauthorized indicates a connection failed per-user authentication.
	ErrUnauthorized = errors.New("unauthorized ipc client")
)

// Target describes one file or folder target with optional 1-based cursor coordinates.
type Target struct {
	Path        string `json:"path"`
	Line        int    `json:"line,omitempty"`
	Col         int    `json:"col,omitempty"`
	HasLocation bool   `json:"hasLocation,omitempty"`
	Create      bool   `json:"create,omitempty"`
}

// OpenPayload is the versioned CLI request forwarded to a running See instance.
type OpenPayload struct {
	Targets        []Target  `json:"targets,omitempty"`
	Diff           [2]string `json:"diff,omitempty"`
	Merge          [4]string `json:"merge,omitempty"` // ours, theirs, base, result
	AddFolder      bool      `json:"addFolder,omitempty"`
	NewWindow      bool      `json:"newWindow,omitempty"`
	NewInstance    bool      `json:"newInstance,omitempty"`
	StdinFile      string    `json:"stdinFile,omitempty"`
	StdinStreaming bool      `json:"stdinStreaming,omitempty"`
	Wait           bool      `json:"wait,omitempty"`
	WorkingDir     string    `json:"workingDir,omitempty"`
}

// AckPayload is the immediate handshake reply sent by the running host.
type AckPayload struct {
	Accepted  bool   `json:"accepted"`
	SessionID string `json:"sessionId,omitempty"`
	Error     string `json:"error,omitempty"`
}

// ClosePayload is sent when all targets for a --wait session have been closed.
type ClosePayload struct {
	SessionID string `json:"sessionId"`
	ExitCode  int    `json:"exitCode"`
}

// Envelope frames every JSON-line message across the IPC transport.
type Envelope struct {
	Version   int           `json:"version"`
	Kind      string        `json:"kind"` // "open", "ack", "close"
	AuthToken string        `json:"authToken,omitempty"`
	Open      *OpenPayload  `json:"open,omitempty"`
	Ack       *AckPayload   `json:"ack,omitempty"`
	Close     *ClosePayload `json:"close,omitempty"`
}

// Handler handles an incoming OpenPayload in the host process.
// When OpenPayload.Wait is true and sessionID is non-empty, the host should
// call Server.CompleteSession(sessionID, exitCode) once all opened tabs/editors
// finish cleanly (or non-zero on failure).
type Handler func(sessionID string, req OpenPayload) error

type waitConn struct {
	ch   chan ClosePayload
	done chan struct{}
}

// ListenOption configures optional Server behavior.
type ListenOption func(*Server)

// WithErrorHandler registers a callback invoked if the listener's Accept loop
// exits due to an unexpected runtime error (never on intentional Server.Close).
func WithErrorHandler(fn func(error)) ListenOption {
	return func(s *Server) {
		s.onError = fn
	}
}

// Server listens on a user-private endpoint and coordinates --wait sessions.
type Server struct {
	ln        net.Listener
	endpoint  string
	authToken string
	handler   Handler
	onError   func(error)

	mu       sync.Mutex
	closed   bool
	waiters  map[string]*waitConn
	flushing map[string]chan struct{}
	conns    map[net.Conn]struct{}
	wg       sync.WaitGroup
	seq      atomic.Uint64
	cleanup  func()
}

// Listen starts a user-private IPC server on endpoint (empty uses DefaultEndpoint()).
func Listen(endpoint string, handler Handler, opts ...ListenOption) (*Server, error) {
	if endpoint == "" {
		var err error
		endpoint, err = DefaultEndpoint()
		if err != nil {
			return nil, err
		}
	}
	ln, actualEndpoint, token, cleanup, err := listenPlatform(endpoint)
	if err != nil {
		return nil, err
	}
	return newServer(ln, actualEndpoint, token, handler, cleanup, opts...), nil
}

// Serve starts an IPC Server on an existing net.Listener.
func Serve(ln net.Listener, endpoint string, handler Handler, opts ...ListenOption) *Server {
	return newServer(ln, endpoint, "", handler, nil, opts...)
}

func newServer(ln net.Listener, endpoint, token string, handler Handler, cleanup func(), opts ...ListenOption) *Server {
	s := &Server{
		ln:        ln,
		endpoint:  endpoint,
		authToken: token,
		handler:   handler,
		waiters:   make(map[string]*waitConn),
		flushing:  make(map[string]chan struct{}),
		conns:     make(map[net.Conn]struct{}),
		cleanup:   cleanup,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	s.wg.Add(1)
	safego.Go("ipc/accept", s.acceptLoop)
	return s
}

// Endpoint returns the active IPC endpoint string suitable for SEE_IPC_ENDPOINT.
func (s *Server) Endpoint() string {
	if s == nil {
		return ""
	}
	return s.endpoint
}

func (s *Server) nextSessionID() string {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	return fmt.Sprintf("wait-%d-%s", s.seq.Add(1), hex.EncodeToString(raw[:]))
}

func (s *Server) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			onError := s.onError
			s.mu.Unlock()
			if !closed && onError != nil {
				onError(err)
			}
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.conns[conn] = struct{}{}
		s.mu.Unlock()

		s.wg.Add(1)
		safego.Go("ipc/serve", func() {
			s.serveConn(conn)
		})
	}
}

func (s *Server) serveConn(conn net.Conn) {
	defer s.wg.Done()
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		_ = conn.Close()
	}()

	reader := bufio.NewReaderSize(conn, 64<<10)
	line, err := reader.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return
	}
	var env Envelope
	if err := json.Unmarshal(line, &env); err != nil {
		_ = writeEnvelope(conn, Envelope{
			Version: ProtocolVersion,
			Kind:    "ack",
			Ack:     &AckPayload{Accepted: false, Error: "invalid ipc payload"},
		})
		return
	}
	if env.Version != ProtocolVersion {
		_ = writeEnvelope(conn, Envelope{
			Version: ProtocolVersion,
			Kind:    "ack",
			Ack:     &AckPayload{Accepted: false, Error: ErrVersionMismatch.Error()},
		})
		return
	}
	if s.authToken != "" && !constantTimeEqual(env.AuthToken, s.authToken) {
		_ = writeEnvelope(conn, Envelope{
			Version: ProtocolVersion,
			Kind:    "ack",
			Ack:     &AckPayload{Accepted: false, Error: ErrUnauthorized.Error()},
		})
		return
	}
	if env.Kind != "open" || env.Open == nil {
		_ = writeEnvelope(conn, Envelope{
			Version: ProtocolVersion,
			Kind:    "ack",
			Ack:     &AckPayload{Accepted: false, Error: "unsupported ipc request kind"},
		})
		return
	}

	req := *env.Open
	var sessionID string
	var wc *waitConn
	if req.Wait {
		sessionID = s.nextSessionID()
		wc = &waitConn{
			ch:   make(chan ClosePayload, 1),
			done: make(chan struct{}),
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return
		}
		s.waiters[sessionID] = wc
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			delete(s.waiters, sessionID)
			delete(s.flushing, sessionID)
			s.mu.Unlock()
			close(wc.done)
		}()
	}

	if s.handler != nil {
		if err := s.handler(sessionID, req); err != nil {
			if sessionID != "" {
				s.mu.Lock()
				delete(s.waiters, sessionID)
				delete(s.flushing, sessionID)
				s.mu.Unlock()
			}
			_ = writeEnvelope(conn, Envelope{
				Version: ProtocolVersion,
				Kind:    "ack",
				Ack:     &AckPayload{Accepted: false, Error: err.Error()},
			})
			return
		}
	}

	if err := writeEnvelope(conn, Envelope{
		Version: ProtocolVersion,
		Kind:    "ack",
		Ack:     &AckPayload{Accepted: true, SessionID: sessionID},
	}); err != nil {
		if sessionID != "" {
			s.mu.Lock()
			delete(s.waiters, sessionID)
			delete(s.flushing, sessionID)
			s.mu.Unlock()
		}
		return
	}

	if wc == nil {
		return
	}

	// Keep the socket/pipe open until all awaited targets close, Server.Close runs,
	// or the client hangs up early.
	clientGone := make(chan struct{})
	safego.Go("ipc/wait-disconnect", func() {
		defer close(clientGone)
		var buf [1]byte
		_, _ = reader.Read(buf[:])
	})

	select {
	case msg, ok := <-wc.ch:
		if ok {
			_ = writeEnvelope(conn, Envelope{
				Version: ProtocolVersion,
				Kind:    "close",
				Close:   &msg,
			})
		}
	case <-clientGone:
		s.mu.Lock()
		delete(s.waiters, sessionID)
		s.mu.Unlock()
	}
}

// CompleteSession wakes the waiting CLI process for sessionID with exitCode.
func (s *Server) CompleteSession(sessionID string, exitCode int) {
	if s == nil || sessionID == "" {
		return
	}
	s.mu.Lock()
	wc := s.waiters[sessionID]
	delete(s.waiters, sessionID)
	if wc != nil {
		s.flushing[sessionID] = wc.done
	}
	s.mu.Unlock()
	if wc != nil {
		select {
		case wc.ch <- ClosePayload{SessionID: sessionID, ExitCode: exitCode}:
		default:
		}
		close(wc.ch)
	}
}

// CompleteAll wakes all active waiting CLI processes with exitCode without
// closing the listener or tearing down connections prematurely.
func (s *Server) CompleteAll(exitCode int) {
	if s == nil {
		return
	}
	type pending struct {
		id string
		wc *waitConn
	}
	s.mu.Lock()
	items := make([]pending, 0, len(s.waiters))
	for id, wc := range s.waiters {
		delete(s.waiters, id)
		s.flushing[id] = wc.done
		items = append(items, pending{id: id, wc: wc})
	}
	s.mu.Unlock()
	for _, it := range items {
		select {
		case it.wc.ch <- ClosePayload{SessionID: it.id, ExitCode: exitCode}:
		default:
		}
		close(it.wc.ch)
	}
}

// WaitFlushed waits up to timeout for all completed wait sessions to finish
// writing their ClosePayload envelopes before Server.Close tears down sockets.
func (s *Server) WaitFlushed(timeout time.Duration) {
	if s == nil {
		return
	}
	s.mu.Lock()
	chans := make([]chan struct{}, 0, len(s.flushing))
	for _, ch := range s.flushing {
		chans = append(chans, ch)
	}
	s.mu.Unlock()
	if len(chans) == 0 {
		return
	}
	if timeout <= 0 {
		for _, ch := range chans {
			<-ch
		}
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for _, ch := range chans {
		select {
		case <-ch:
		case <-timer.C:
			return
		}
	}
}

// Close shuts down the listener and tears down any open client connections.
func (s *Server) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	for id, wc := range s.waiters {
		close(wc.ch)
		delete(s.waiters, id)
	}
	for c := range s.conns {
		_ = c.Close()
	}
	s.mu.Unlock()

	err := s.ln.Close()
	s.wg.Wait()
	if s.cleanup != nil {
		s.cleanup()
	}
	return err
}

// WaitSession represents an accepted --wait IPC connection awaiting a ClosePayload.
type WaitSession struct {
	conn      net.Conn
	reader    *bufio.Reader
	sessionID string
	closeOnce sync.Once
}

// SessionID returns the host-assigned wait session identifier.
func (w *WaitSession) SessionID() string {
	if w == nil {
		return ""
	}
	return w.sessionID
}

// Close closes the underlying IPC connection.
func (w *WaitSession) Close() error {
	if w == nil || w.conn == nil {
		return nil
	}
	var err error
	w.closeOnce.Do(func() {
		err = w.conn.Close()
	})
	return err
}

// Wait blocks until the host sends a ClosePayload (returning its ExitCode),
// ctx is canceled, or the host disconnects unexpectedly (returning ErrHostDisconnected).
func (w *WaitSession) Wait(ctx context.Context) (int, error) {
	if w == nil {
		return 0, nil
	}
	defer w.Close()

	doneWatch := make(chan struct{})
	defer close(doneWatch)
	if ctx != nil {
		safego.Go("ipc/wait-cancel", func() {
			select {
			case <-ctx.Done():
				_ = w.Close()
			case <-doneWatch:
			}
		})
	}

	closeLine, err := w.reader.ReadBytes('\n')
	if err != nil {
		if ctx != nil && ctx.Err() != nil {
			return 1, ctx.Err()
		}
		return 1, ErrHostDisconnected
	}
	var closeEnv Envelope
	if err := json.Unmarshal(closeLine, &closeEnv); err != nil {
		return 1, ErrHostDisconnected
	}
	if closeEnv.Kind == "close" && closeEnv.Close != nil {
		return closeEnv.Close.ExitCode, nil
	}
	return 1, ErrHostDisconnected
}

// Open dials endpoint, sends req, and completes the immediate AckPayload handshake.
// When req.Wait is true, Open returns an active *WaitSession whose Wait method blocks
// until the host closes the awaited targets; callers can release startup locks before
// calling Wait. When req.Wait is false, the connection is closed before Open returns.
func Open(ctx context.Context, endpoint string, req OpenPayload) (*WaitSession, error) {
	if endpoint == "" {
		var err error
		endpoint, err = DefaultEndpoint()
		if err != nil {
			return nil, err
		}
	}
	conn, token, err := dialPlatform(ctx, endpoint)
	if err != nil {
		return nil, err
	}

	finishHandshake := watchHandshakeCancel(ctx, conn)

	if err := writeEnvelope(conn, Envelope{
		Version:   ProtocolVersion,
		Kind:      "open",
		AuthToken: token,
		Open:      &req,
	}); err != nil {
		finishHandshake()
		_ = conn.Close()
		return nil, err
	}

	reader := bufio.NewReaderSize(conn, 64<<10)
	ackLine, err := reader.ReadBytes('\n')
	finishHandshake()
	if ctx != nil && ctx.Err() != nil {
		_ = conn.Close()
		return nil, ctx.Err()
	}
	if err != nil {
		_ = conn.Close()
		return nil, ErrHostDisconnected
	}
	var ack Envelope
	if err := json.Unmarshal(ackLine, &ack); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if ack.Version != ProtocolVersion {
		_ = conn.Close()
		return nil, ErrVersionMismatch
	}
	if ack.Kind != "ack" || ack.Ack == nil {
		_ = conn.Close()
		return nil, errors.New("unexpected ipc handshake reply")
	}
	if !ack.Ack.Accepted {
		_ = conn.Close()
		return nil, errors.New(ack.Ack.Error)
	}
	if !req.Wait {
		_ = conn.Close()
		return nil, nil
	}
	return &WaitSession{
		conn:      conn,
		reader:    reader,
		sessionID: ack.Ack.SessionID,
	}, nil
}

// watchHandshakeCancel closes conn if ctx is canceled before the handshake
// finishes. finish ends the watch before returning the connection to a caller,
// so canceling the context after Open returned leaves the session usable.
func watchHandshakeCancel(ctx context.Context, conn net.Conn) (finish func()) {
	if ctx == nil {
		return func() {}
	}
	var mu sync.Mutex
	finished := false
	stop := context.AfterFunc(ctx, func() {
		mu.Lock()
		defer mu.Unlock()
		if !finished {
			_ = conn.Close()
		}
	})
	var once sync.Once
	return func() {
		once.Do(func() {
			mu.Lock()
			finished = true
			mu.Unlock()
			stop()
		})
	}
}

// Send dispatches an OpenPayload to an existing See instance on endpoint.
// If req.Wait is true, Send blocks until the host closes the session (returning its
// ExitCode) or disconnects unexpectedly (returning ErrHostDisconnected).
func Send(ctx context.Context, endpoint string, req OpenPayload) (exitCode int, err error) {
	sess, err := Open(ctx, endpoint, req)
	if err != nil {
		return 1, err
	}
	if sess == nil {
		return 0, nil
	}
	return sess.Wait(ctx)
}

// Probe checks whether a responsive See IPC host is listening on endpoint.
func Probe(ctx context.Context, endpoint string) bool {
	if endpoint == "" {
		var err error
		endpoint, err = DefaultEndpoint()
		if err != nil {
			return false
		}
	}
	conn, _, err := dialPlatform(ctx, endpoint)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// EffectiveEndpoint returns SEE_IPC_ENDPOINT if set, else DefaultEndpoint().
func EffectiveEndpoint() (string, error) {
	if env := os.Getenv(EnvEndpoint); env != "" {
		return env, nil
	}
	return DefaultEndpoint()
}

func writeEnvelope(w io.Writer, env Envelope) error {
	b, err := json.Marshal(env)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	_, err = w.Write(b)
	return err
}
