package remote

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"see/internal/tasks"
)

func TestReadHandshakeRangeAndMismatch(t *testing.T) {
	// Non-numeric SEE-REMOTE- lines in MOTD are ignored; valid version succeeds.
	r := bufio.NewReader(strings.NewReader("Welcome\nSEE-REMOTE-INFO: motd\nSEE-REMOTE-1\n"))
	ver, err := readHandshakeRange(r, 1, 2)
	if err != nil || ver != 1 {
		t.Fatalf("readHandshakeRange = (%d, %v), want (1, nil)", ver, err)
	}

	// Server wire version newer than client max -> ErrProtocolMismatch telling user to update local app.
	rNewer := bufio.NewReader(strings.NewReader("SEE-REMOTE-2\n"))
	_, err = readHandshakeRange(rNewer, 1, 1)
	if !errors.Is(err, ErrProtocolMismatch) || !strings.Contains(err.Error(), "update your local See app") {
		t.Fatalf("expected local-update ErrProtocolMismatch, got: %v", err)
	}

	// Server wire version older than client min -> ErrProtocolMismatch telling user to update remote see.
	rOlder := bufio.NewReader(strings.NewReader("SEE-REMOTE-1\n"))
	_, err = readHandshakeRange(rOlder, 2, 3)
	if !errors.Is(err, ErrProtocolMismatch) || !strings.Contains(err.Error(), "update see on the remote host") {
		t.Fatalf("expected remote-update ErrProtocolMismatch, got: %v", err)
	}
}

func TestProtocolVersionRangeNegotiation(t *testing.T) {
	cases := []struct {
		name      string
		clientMin int
		clientMax int
		serverMin int
		serverMax int
		wantVer   int
		wantErr   bool
	}{
		{name: "matching v1", clientMin: 1, clientMax: 1, serverMin: 1, serverMax: 1, wantVer: 1},
		{name: "newer client with older server", clientMin: 1, clientMax: 2, serverMin: 1, serverMax: 1, wantVer: 1},
		{name: "older client with newer server", clientMin: 1, clientMax: 1, serverMin: 1, serverMax: 2, wantVer: 1},
		{name: "both support v1..v2 picks v2", clientMin: 1, clientMax: 2, serverMin: 1, serverMax: 2, wantVer: 2},
		{name: "client requires newer than server", clientMin: 2, clientMax: 3, serverMin: 1, serverMax: 1, wantErr: true},
		{name: "server requires newer than client", clientMin: 1, clientMax: 1, serverMin: 2, serverMax: 3, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c2sR, c2sW := io.Pipe()
			s2cR, s2cW := io.Pipe()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			srvDone := make(chan error, 1)
			go func() {
				srvDone <- serveWithRange(ctx, c2sR, s2cW, tc.serverMin, tc.serverMax)
				_ = s2cW.Close()
				_ = c2sR.Close()
			}()

			rwc := &pipeRWC{r: s2cR, w: c2sW}
			client, err := newClientStreamWithRange(ctx, Target{Host: "devbox", Path: "/"}, rwc, nil, nil, tc.clientMin, tc.clientMax)
			if tc.wantErr {
				if !errors.Is(err, ErrProtocolMismatch) {
					t.Fatalf("expected ErrProtocolMismatch, got: %v", err)
				}
				cancel()
				<-srvDone
				return
			}
			if err != nil {
				cancel()
				<-srvDone
				t.Fatalf("unexpected negotiation failure: %v", err)
			}
			defer func() {
				_ = client.Close()
				cancel()
				<-srvDone
			}()

			if got := client.ProtocolVersion(); got != tc.wantVer {
				t.Fatalf("ProtocolVersion() = %d, want %d", got, tc.wantVer)
			}
			if !client.HasCapability(CapFS) || !client.HasCapability(CapResolveTarget) || client.HasCapability("nonexistent-cap") {
				t.Fatalf("unexpected capabilities: %v", client.Info().Capabilities)
			}
			if err := client.Ping(ctx); err != nil {
				t.Fatalf("Ping after negotiation failed: %v", err)
			}
		})
	}
}

func TestLegacyServerFallbackAndErrUnsupported(t *testing.T) {
	// Simulate an older v1 server that omits min/max protocol fields, does not
	// advertise resolve-target or tasks, and returns errCodeUnsupported for
	// methods it does not implement.
	dir := t.TempDir()
	file := filepath.Join(dir, "readme.txt")
	if err := os.WriteFile(file, []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		defer s2cW.Close()
		defer c2sR.Close()
		if err := writeHandshakeVersion(s2cW, 1); err != nil {
			return
		}
		m := newMux(c2sR, s2cW, nil, 2, func(_ context.Context, method string, raw json.RawMessage) (any, error) {
			switch method {
			case methodHello:
				// Legacy v1 hello response: only protocolVersion and coarse capabilities.
				return HelloResult{
					ProtocolVersion: 1,
					GOOS:            "linux",
					GOARCH:          "amd64",
					PathSep:         "/",
					Capabilities:    []string{CapFS, CapWatch},
				}, nil
			case methodCanonicalRoot:
				var p pathParams
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
				return (&Server{}).handleCanonicalRoot(p.Path)
			default:
				return nil, &RPCError{Code: errCodeUnsupported, Message: "unknown method: " + method}
			}
		}, nil, nil)
		m.start()
		select {
		case <-ctx.Done():
			_ = m.Close(ctx.Err())
		case <-m.Done():
		}
	}()

	rwc := &pipeRWC{r: s2cR, w: c2sW}
	client, err := newClientStreamWithRange(ctx, Target{User: "alice", Host: "oldbox", Path: dir}, rwc, nil, nil, 1, 2)
	if err != nil {
		cancel()
		<-srvDone
		t.Fatalf("newer client failed to connect to legacy v1 server: %v", err)
	}
	defer func() {
		_ = client.Close()
		cancel()
		<-srvDone
	}()

	if client.ProtocolVersion() != 1 {
		t.Fatalf("negotiated version = %d, want 1", client.ProtocolVersion())
	}
	if client.HasCapability(CapResolveTarget) {
		t.Fatal("legacy server should not have resolve-target capability")
	}

	// Opening a directory degrades cleanly to CanonicalRoot.
	resolved, _, isDir, err := client.ResolveTarget(ctx, dir)
	if err != nil || !isDir || resolved != filepath.Clean(dir) {
		t.Fatalf("ResolveTarget(dir) fallback = (%q, isDir=%v, err=%v)", resolved, isDir, err)
	}

	// Opening a single file on an older server reports ErrUnsupported with upgrade guidance.
	if _, _, _, err := client.ResolveTarget(ctx, file); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("ResolveTarget(file) on legacy server = %v, want errors.ErrUnsupported", err)
	}

	// Unsupported task RPC decodes to errors.ErrUnsupported with actionable message.
	var out tasks.Output
	if err := client.RunTask(ctx, dir, tasks.Test, &out); !errors.Is(err, errors.ErrUnsupported) || !strings.Contains(err.Error(), "alice@oldbox") {
		t.Fatalf("RunTask on legacy server = %v, want errors.ErrUnsupported mentioning host", err)
	}

	// Direct unknown method call decodes to errors.ErrUnsupported.
	if err := client.m.Call(ctx, "future.feature", nil, nil); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("unknown method error = %v, want errors.ErrUnsupported", err)
	}
}

func TestLegacyClientNilHelloParamsAcceptedByNewerServer(t *testing.T) {
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srvDone := make(chan error, 1)
	go func() {
		srvDone <- serveWithRange(ctx, c2sR, s2cW, 1, 2)
		_ = s2cW.Close()
		_ = c2sR.Close()
	}()

	rwc := &pipeRWC{r: s2cR, w: c2sW}
	m := newMux(rwc, rwc, rwc, 1, nil, nil, nil)
	if ver, err := readHandshakeRange(m.r, 1, 1); err != nil || ver != 1 {
		cancel()
		<-srvDone
		t.Fatalf("legacy client handshake = (%d, %v), want (1, nil)", ver, err)
	}
	m.start()
	defer func() {
		_ = m.Close(ErrClosed)
		cancel()
		<-srvDone
	}()

	var res HelloResult
	if err := m.Call(ctx, methodHello, nil, &res); err != nil {
		t.Fatalf("legacy client hello(nil) failed: %v", err)
	}
	if res.ProtocolVersion != 1 {
		t.Fatalf("legacy client negotiated v%d, want v1", res.ProtocolVersion)
	}
}

