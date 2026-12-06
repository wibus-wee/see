package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"
)

type automationTestServer struct {
	listener net.Listener
	mu       sync.Mutex
	accepted int
}

func startAutomationTestServer(t *testing.T) *automationTestServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &automationTestServer{listener: listener}
	go server.serve()
	t.Cleanup(func() { server.listener.Close() })
	return server
}

func (s *automationTestServer) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.accepted++
		s.mu.Unlock()
		go handleAutomationTestConn(conn)
	}
}

func handleAutomationTestConn(conn net.Conn) {
	defer conn.Close()
	reader := bufio.NewReader(conn)
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return
		}
		var req struct {
			ID json.RawMessage `json:"id"`
		}
		if json.Unmarshal(line, &req) != nil {
			return
		}
		_, _ = fmt.Fprintf(conn, `{"id":%s,"result":{"windows":[]}}`+"\n", req.ID)
	}
}

func (s *automationTestServer) addr() string {
	return "tcp:" + s.listener.Addr().String()
}

func (s *automationTestServer) connections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accepted
}

func TestSocketDriverReconnectsAfterReset(t *testing.T) {
	server := startAutomationTestServer(t)
	driver := NewSocketDriver(server.addr())

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := driver.Windows(ctx); err != nil {
		t.Fatal(err)
	}
	driver.Reset()
	if _, err := driver.Windows(ctx); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(time.Second)
	for server.connections() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if server.connections() != 2 {
		t.Fatalf("server accepted %d connections, want 2", server.connections())
	}
}
