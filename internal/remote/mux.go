package remote

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	// HandshakePrefix identifies the See remote server handshake line on stdout
	// ("SEE-REMOTE-<wireVersion>"), allowing clients to skip shell MOTD/banner
	// noise and detect incompatible wire versions immediately.
	HandshakePrefix = "SEE-REMOTE-"

	// HandshakeMagic is written by the server as its first line on stdout so
	// the client can skip any shell MOTD/banner lines emitted before exec.
	HandshakeMagic = "SEE-REMOTE-1"

	// MinProtocolVersion and MaxProtocolVersion define the inclusive range of
	// protocol versions this binary can negotiate. Additive methods and JSON
	// fields stay within the same protocol version and use capabilities.
	MinProtocolVersion = 1
	MaxProtocolVersion = 1

	// ProtocolVersion is the highest protocol version supported by this binary.
	ProtocolVersion = MaxProtocolVersion

	frameRPC         byte = 1
	frameStreamData  byte = 2
	frameStreamClose byte = 3

	maxFrameSize      = 64 << 20 // 64 MiB (comfortably above workspace.MaxSize 48 MiB)
	maxStreamBuffered = 16 << 20 // 16 MiB per stream before overflow-closing that stream
	maxBannerBytes    = 64 << 10 // 64 KiB of shell MOTD noise tolerated before handshake
)

var (
	// ErrClosed is returned when an operation is attempted on a closed session.
	ErrClosed = errors.New("remote session closed")

	// ErrProtocolMismatch is returned when client and server have no mutually
	// supported remote protocol version.
	ErrProtocolMismatch = errors.New("incompatible remote protocol version")
)

type rpcEnvelope struct {
	ID     uint64          `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RPCError       `json:"error,omitempty"`
}

// RPCError is a structured error transmitted across the remote boundary.
type RPCError struct {
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

type rpcHandler func(ctx context.Context, method string, params json.RawMessage) (any, error)
type notifyHandler func(method string, params json.RawMessage)

type mux struct {
	r      *bufio.Reader
	w      io.Writer
	closer io.Closer

	writeMu sync.Mutex

	nextID     atomic.Uint64
	nextStream atomic.Uint32

	mu       sync.Mutex
	pending  map[uint64]chan rpcEnvelope
	inflight map[uint64]context.CancelFunc
	streams  map[uint32]*muxStream
	closed   bool
	closeErr error

	onRequest rpcHandler
	onNotify  notifyHandler
	onClose   func(error)

	done chan struct{}
}

func newMux(r io.Reader, w io.Writer, closer io.Closer, streamStart uint32, onReq rpcHandler, onNotify notifyHandler, onClose func(error)) *mux {
	m := &mux{
		r:         bufio.NewReaderSize(r, 64<<10),
		w:         w,
		closer:    closer,
		pending:   make(map[uint64]chan rpcEnvelope),
		inflight:  make(map[uint64]context.CancelFunc),
		streams:   make(map[uint32]*muxStream),
		onRequest: onReq,
		onNotify:  onNotify,
		onClose:   onClose,
		done:      make(chan struct{}),
	}
	m.nextStream.Store(streamStart)
	return m
}

func writeHandshakeVersion(w io.Writer, wireVersion int) error {
	_, err := fmt.Fprintf(w, "%s%d\n", HandshakePrefix, wireVersion)
	return err
}

func parseHandshakeVersion(line []byte) (int, bool) {
	s := string(bytes.TrimRight(line, "\r\n"))
	if !strings.HasPrefix(s, HandshakePrefix) {
		return 0, false
	}
	suffix := s[len(HandshakePrefix):]
	if suffix == "" {
		return 0, false
	}
	for i := 0; i < len(suffix); i++ {
		if suffix[i] < '0' || suffix[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.Atoi(suffix)
	if err != nil || v < 1 {
		return 0, false
	}
	return v, true
}

func readHandshakeRange(r *bufio.Reader, minVer, maxVer int) (int, error) {
	var readBytes int
	for readBytes < maxBannerBytes {
		line, err := r.ReadBytes('\n')
		readBytes += len(line)
		if ver, ok := parseHandshakeVersion(line); ok {
			if ver < minVer {
				return 0, fmt.Errorf("%w: remote server uses wire protocol v%d, local client requires v%d+; update see on the remote host", ErrProtocolMismatch, ver, minVer)
			}
			if ver > maxVer {
				return 0, fmt.Errorf("%w: remote server uses wire protocol v%d, local client supports up to v%d; update your local See app", ErrProtocolMismatch, ver, maxVer)
			}
			return ver, nil
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return 0, fmt.Errorf("remote server exited before handshake")
			}
			return 0, fmt.Errorf("reading remote handshake: %w", err)
		}
	}
	return 0, fmt.Errorf("remote handshake %q not seen within %d bytes of stdout", HandshakeMagic, maxBannerBytes)
}

func (m *mux) start() {
	go m.readLoop()
}

func (m *mux) Done() <-chan struct{} { return m.done }

func (m *mux) Err() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closeErr != nil {
		return m.closeErr
	}
	if m.closed {
		return ErrClosed
	}
	return nil
}

func (m *mux) Close(cause error) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	if cause == nil {
		cause = ErrClosed
	}
	m.closeErr = cause
	pending := m.pending
	m.pending = nil
	inflight := m.inflight
	m.inflight = nil
	streams := m.streams
	m.streams = nil
	onClose := m.onClose
	m.mu.Unlock()

	for _, cancel := range inflight {
		cancel()
	}
	for _, ch := range pending {
		close(ch)
	}
	for _, st := range streams {
		st.closeLocal(cause)
	}
	var err error
	if m.closer != nil {
		err = m.closer.Close()
	}
	if onClose != nil {
		onClose(cause)
	}
	return err
}

func (m *mux) writeFrame(kind byte, payload []byte) error {
	if len(payload) > maxFrameSize {
		return fmt.Errorf("frame too large: %d bytes", len(payload))
	}
	var hdr [5]byte
	binary.BigEndian.PutUint32(hdr[0:4], uint32(len(payload)))
	hdr[4] = kind

	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	if _, err := m.w.Write(hdr[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := m.w.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

func (m *mux) writeStreamData(id uint32, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	// Chunk large writes so individual frames stay responsive.
	const chunkMax = 256 << 10
	for len(data) > 0 {
		n := min(len(data), chunkMax)
		buf := make([]byte, 4+n)
		binary.BigEndian.PutUint32(buf[0:4], id)
		copy(buf[4:], data[:n])
		if err := m.writeFrame(frameStreamData, buf); err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

func (m *mux) writeStreamClose(id uint32, errMsg string) error {
	buf := make([]byte, 4+len(errMsg))
	binary.BigEndian.PutUint32(buf[0:4], id)
	copy(buf[4:], errMsg)
	return m.writeFrame(frameStreamClose, buf)
}

func (m *mux) sendEnvelope(env rpcEnvelope) error {
	data, err := json.Marshal(env)
	if err != nil {
		return err
	}
	return m.writeFrame(frameRPC, data)
}

func (m *mux) Notify(method string, params any) error {
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		raw = b
	}
	return m.sendEnvelope(rpcEnvelope{Method: method, Params: raw})
}

func (m *mux) Call(ctx context.Context, method string, params any, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		raw = b
	}
	id := m.nextID.Add(1)
	ch := make(chan rpcEnvelope, 1)

	m.mu.Lock()
	if m.closed {
		err := m.closeErr
		m.mu.Unlock()
		if err == nil {
			err = ErrClosed
		}
		return err
	}
	m.pending[id] = ch
	m.mu.Unlock()

	if err := m.sendEnvelope(rpcEnvelope{ID: id, Method: method, Params: raw}); err != nil {
		m.mu.Lock()
		if m.pending != nil {
			delete(m.pending, id)
		}
		m.mu.Unlock()
		return err
	}

	select {
	case env, ok := <-ch:
		if !ok {
			if err := m.Err(); err != nil {
				return err
			}
			return ErrClosed
		}
		if env.Error != nil {
			return decodeRPCError(env.Error)
		}
		if out != nil && len(env.Result) > 0 && string(env.Result) != "null" {
			if err := json.Unmarshal(env.Result, out); err != nil {
				return fmt.Errorf("decoding %s response: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		m.mu.Lock()
		if m.pending != nil {
			delete(m.pending, id)
		}
		m.mu.Unlock()
		_ = m.Notify(methodCancel, cancelParams{ID: id})
		return ctx.Err()
	}
}

func (m *mux) allocStream() *muxStream {
	id := m.nextStream.Add(2) // even/odd partitioning prevents client/server ID collisions
	return m.registerStream(id)
}

func (m *mux) registerStream(id uint32) *muxStream {
	st := newMuxStream(m, id)
	m.mu.Lock()
	if m.closed {
		err := m.closeErr
		m.mu.Unlock()
		st.closeLocal(err)
		return st
	}
	m.streams[id] = st
	m.mu.Unlock()
	return st
}

func (m *mux) getStream(id uint32) *muxStream {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.streams == nil {
		return nil
	}
	return m.streams[id]
}

func (m *mux) dropStream(id uint32) {
	m.mu.Lock()
	if m.streams != nil {
		delete(m.streams, id)
	}
	m.mu.Unlock()
}

func (m *mux) readLoop() {
	defer close(m.done)
	var hdr [5]byte
	for {
		if _, err := io.ReadFull(m.r, hdr[:]); err != nil {
			_ = m.Close(err)
			return
		}
		n := binary.BigEndian.Uint32(hdr[0:4])
		kind := hdr[4]
		if n > maxFrameSize {
			_ = m.Close(fmt.Errorf("remote frame exceeded max size (%d > %d)", n, maxFrameSize))
			return
		}
		payload := make([]byte, n)
		if n > 0 {
			if _, err := io.ReadFull(m.r, payload); err != nil {
				_ = m.Close(err)
				return
			}
		}
		switch kind {
		case frameRPC:
			m.handleRPCFrame(payload)
		case frameStreamData:
			if len(payload) < 4 {
				continue
			}
			id := binary.BigEndian.Uint32(payload[0:4])
			if st := m.getStream(id); st != nil {
				st.deliver(payload[4:])
			}
		case frameStreamClose:
			if len(payload) < 4 {
				continue
			}
			id := binary.BigEndian.Uint32(payload[0:4])
			msg := string(payload[4:])
			var err error
			if msg != "" {
				err = errors.New(msg)
			}
			if st := m.getStream(id); st != nil {
				st.closeRemote(err)
				m.dropStream(id)
			}
		default:
			_ = m.Close(fmt.Errorf("unknown remote frame kind %d", kind))
			return
		}
	}
}

func (m *mux) handleRPCFrame(payload []byte) {
	var env rpcEnvelope
	if err := json.Unmarshal(payload, &env); err != nil {
		_ = m.Close(fmt.Errorf("invalid remote RPC frame: %w", err))
		return
	}
	// Response to a local Call.
	if env.Method == "" {
		m.mu.Lock()
		ch := m.pending[env.ID]
		if m.pending != nil {
			delete(m.pending, env.ID)
		}
		m.mu.Unlock()
		if ch != nil {
			ch <- env
		}
		return
	}
	// Built-in cancellation notification.
	if env.ID == 0 && env.Method == methodCancel {
		var p cancelParams
		if json.Unmarshal(env.Params, &p) == nil {
			m.mu.Lock()
			cancel := m.inflight[p.ID]
			m.mu.Unlock()
			if cancel != nil {
				cancel()
			}
		}
		return
	}
	// Server/client notification: deliver inline so notifications sent before
	// an RPC response (such as search.match batches before search.run returns)
	// are guaranteed to be observed in strict FIFO order.
	if env.ID == 0 {
		if m.onNotify != nil {
			m.onNotify(env.Method, env.Params)
		}
		return
	}
	// Inbound RPC request.
	if m.onRequest == nil {
		_ = m.sendEnvelope(rpcEnvelope{
			ID:    env.ID,
			Error: &RPCError{Code: errCodeUnsupported, Message: "unsupported method: " + env.Method},
		})
		return
	}
	reqCtx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		cancel()
		return
	}
	m.inflight[env.ID] = cancel
	m.mu.Unlock()

	go func(id uint64, method string, params json.RawMessage) {
		defer func() {
			cancel()
			m.mu.Lock()
			if m.inflight != nil {
				delete(m.inflight, id)
			}
			m.mu.Unlock()
		}()
		res, err := m.onRequest(reqCtx, method, params)
		reply := rpcEnvelope{ID: id}
		if err != nil {
			reply.Error = encodeRPCError(err)
		} else if res != nil {
			b, merr := json.Marshal(res)
			if merr != nil {
				reply.Error = &RPCError{Message: merr.Error()}
			} else {
				reply.Result = b
			}
		}
		_ = m.sendEnvelope(reply)
	}(env.ID, env.Method, env.Params)
}

// muxStream is a bidirectional byte stream multiplexed over a mux without
// ever blocking the mux read loop.
type muxStream struct {
	m  *mux
	id uint32

	mu          sync.Mutex
	cond        *sync.Cond
	buf         bytes.Buffer
	remoteEOF   bool
	remoteErr   error
	localClosed bool
	writeClosed bool
}

func newMuxStream(m *mux, id uint32) *muxStream {
	st := &muxStream{m: m, id: id}
	st.cond = sync.NewCond(&st.mu)
	return st
}

func (s *muxStream) ID() uint32 { return s.id }

func (s *muxStream) deliver(p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.localClosed || s.remoteEOF {
		return
	}
	if s.buf.Len()+len(p) > maxStreamBuffered {
		s.remoteEOF = true
		s.remoteErr = errors.New("remote stream buffer overflow")
		s.cond.Broadcast()
		return
	}
	_, _ = s.buf.Write(p)
	s.cond.Signal()
}

func (s *muxStream) closeRemote(err error) {
	s.mu.Lock()
	if !s.remoteEOF {
		s.remoteEOF = true
		s.remoteErr = err
	}
	s.cond.Broadcast()
	s.mu.Unlock()
}

func (s *muxStream) closeLocal(err error) {
	s.mu.Lock()
	s.localClosed = true
	if !s.remoteEOF {
		s.remoteEOF = true
		if err != nil {
			s.remoteErr = err
		}
	}
	s.cond.Broadcast()
	s.mu.Unlock()
}

func (s *muxStream) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.buf.Len() == 0 && !s.remoteEOF && !s.localClosed {
		s.cond.Wait()
	}
	if s.buf.Len() > 0 {
		return s.buf.Read(p)
	}
	if s.remoteErr != nil {
		return 0, s.remoteErr
	}
	return 0, io.EOF
}

func (s *muxStream) Write(p []byte) (int, error) {
	s.mu.Lock()
	closed := s.localClosed || s.writeClosed
	s.mu.Unlock()
	if closed {
		return 0, io.ErrClosedPipe
	}
	if err := s.m.writeStreamData(s.id, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

// CloseWrite sends a stream close frame to the peer while still allowing
// buffered reads to drain.
func (s *muxStream) CloseWrite(errMsg string) error {
	s.mu.Lock()
	if s.writeClosed {
		s.mu.Unlock()
		return nil
	}
	s.writeClosed = true
	s.mu.Unlock()
	return s.m.writeStreamClose(s.id, errMsg)
}

func (s *muxStream) Close() error {
	_ = s.CloseWrite("")
	s.closeLocal(nil)
	s.m.dropStream(s.id)
	return nil
}
