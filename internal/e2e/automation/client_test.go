package automation

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"
)

func TestClientCallRoundTrip(t *testing.T) {
	serverConn, clientConn := net.Pipe()
	defer serverConn.Close()
	client := NewClient(clientConn)
	defer client.Close()

	go func() {
		line, err := bufio.NewReader(serverConn).ReadBytes('\n')
		if err != nil {
			return
		}
		var req map[string]any
		if json.Unmarshal(line, &req) != nil {
			return
		}
		if req["method"] != "windows" {
			serverConn.Write([]byte(`{"id":1,"error":{"code":"failed","message":"wrong method"}}` + "\n"))
			return
		}
		serverConn.Write([]byte(`{"id":1,"result":{"windows":[{"id":7,"title":"See","kind":"content","bounds":{"x":0,"y":0,"width":1,"height":1},"contentBounds":{"x":0,"y":0,"width":1,"height":1},"focused":true,"visible":true}]}}` + "\n"))
	}()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var out struct {
		Windows []Window `json:"windows"`
	}
	if err := client.Call(ctx, "windows", nil, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Windows) != 1 || out.Windows[0].ID != 7 || !out.Windows[0].Focused {
		t.Fatalf("windows = %+v", out.Windows)
	}
}

func TestClientCallReturnsRemoteError(t *testing.T) {
	serverConn, clientConn := net.Pipe()
	defer serverConn.Close()
	client := NewClient(clientConn)
	defer client.Close()

	go func() {
		reader := bufio.NewReader(serverConn)
		if _, err := reader.ReadBytes('\n'); err == nil {
			serverConn.Write([]byte(`{"id":1,"error":{"code":"no_window","message":"gone"}}` + "\n"))
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := client.Call(ctx, "tree", nil, nil)
	var remote *RemoteError
	if !errors.As(err, &remote) || remote.Code != "no_window" {
		t.Fatalf("error = %v", err)
	}
}
