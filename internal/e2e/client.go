// Package e2e contains See's deterministic live-UI operation backbone.
//
// The package separates three responsibilities: Client owns the newline-JSON
// automation connection, Driver exposes the automation protocol as typed
// capabilities, and Runner records operations and their evidence. Operations
// return direct results; semantic verification is a separate decision rather
// than something a click or capture proves by itself.
package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
)

// Client is one serialized connection to a MyGo automation socket. The
// server answers requests in order on a connection; Call keeps that order and
// therefore may be shared, but it does not pipeline requests.
type Client struct {
	conn   net.Conn
	reader *bufio.Reader
	mu     sync.Mutex
	nextID uint64
}

// Dial connects to the automation socket at path. MyGo uses a Unix domain
// socket on every desktop platform; a tcp:host:port path uses TCP, as the
// plugin does for devices that cannot share a filesystem socket.
func Dial(path string) (*Client, error) {
	conn, err := dialAutomation(path)
	if err != nil {
		return nil, err
	}
	return NewClient(conn), nil
}

func dialAutomation(path string) (net.Conn, error) {
	if addr, ok := strings.CutPrefix(path, "tcp:"); ok {
		return net.Dial("tcp", addr)
	}
	return net.Dial("unix", path)
}

// NewClient wraps conn in the automation protocol client.
func NewClient(conn net.Conn) *Client {
	return &Client{conn: conn, reader: bufio.NewReader(conn)}
}

// Close ends the connection. Calls after Close fail.
func (c *Client) Close() error { return c.conn.Close() }

type request struct {
	ID     uint64 `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params"`
}

type response struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *RemoteError    `json:"error"`
}

// RemoteError is the automation server's typed failure. Code is stable for
// callers; Message is for people.
type RemoteError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *RemoteError) Error() string { return e.Code + ": " + e.Message }

// Call invokes one protocol method and decodes its result into out. A nil out
// discards the result. Context deadlines become connection deadlines; because
// calls serialize, an expired deadline cannot contaminate a concurrent call.
func (c *Client) Call(ctx context.Context, method string, params any, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if params == nil {
		params = struct{}{}
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if deadline, ok := ctx.Deadline(); ok {
		if err := c.conn.SetDeadline(deadline); err != nil {
			return err
		}
		defer c.conn.SetDeadline(time.Time{})
	}

	c.nextID++
	id := c.nextID
	line, err := json.Marshal(request{ID: id, Method: method, Params: params})
	if err != nil {
		return err
	}
	if _, err := c.conn.Write(append(line, '\n')); err != nil {
		return err
	}

	for {
		line, err := c.reader.ReadBytes('\n')
		if err != nil {
			return err
		}
		var res response
		if err := json.Unmarshal(line, &res); err != nil {
			return fmt.Errorf("automation response: %w", err)
		}
		var got uint64
		if err := json.Unmarshal(res.ID, &got); err != nil || got != id {
			continue
		}
		if res.Error != nil {
			return res.Error
		}
		if out == nil || len(res.Result) == 0 {
			return nil
		}
		if err := json.Unmarshal(res.Result, out); err != nil {
			return fmt.Errorf("automation result of %s: %w", method, err)
		}
		return nil
	}
}
