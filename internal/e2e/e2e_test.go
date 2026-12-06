package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeDriver struct {
	windows []Window
	tree    Tree
	image   Image
	err     error
	acts    []ActRequest
	inputs  []InputEvent
}

func (d *fakeDriver) Windows(context.Context) ([]Window, error) {
	if d.err != nil {
		return nil, d.err
	}
	return d.windows, nil
}

func (d *fakeDriver) Tree(context.Context, int) (Tree, error) {
	if d.err != nil {
		return Tree{}, d.err
	}
	return d.tree, nil
}

func (d *fakeDriver) Act(_ context.Context, action ActRequest) error {
	d.acts = append(d.acts, action)
	return d.err
}

func (d *fakeDriver) Input(_ context.Context, _ int, events []InputEvent) error {
	d.inputs = append(d.inputs, events...)
	return d.err
}

func (d *fakeDriver) Menu(context.Context, int, []string) error { return d.err }

func (d *fakeDriver) Capture(context.Context, int) (Image, error) {
	if d.err != nil {
		return Image{}, d.err
	}
	return d.image, nil
}

func (d *fakeDriver) Idle(context.Context, int, time.Duration) error { return d.err }

func readEvents(t *testing.T, dir string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var events []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		events = append(events, ev)
	}
	return events
}

func TestRunnerRecordsOperationsAndArtifacts(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "run")
	recorder, err := NewRecorder(dir)
	if err != nil {
		t.Fatal(err)
	}
	driver := &fakeDriver{
		tree: Tree{
			Window: 7,
			Focus:  "42",
			Nodes:  []Node{{ID: "42", Role: "button", Key: "save", Label: "Save"}},
		},
		image: Image{PNG: []byte("png bytes"), Width: 12, Height: 8},
	}
	runner := NewRunner(driver, recorder)
	runner.OperationTimeout = 0

	tree, err := Do(context.Background(), runner, TreeOp{Window: 7})
	if err != nil {
		t.Fatal(err)
	}
	capture, err := Do(context.Background(), runner, CaptureOp{Window: 7, Label: "Probe Image"})
	if err != nil {
		t.Fatal(err)
	}
	if capture.Width != 12 || capture.Height != 8 {
		t.Fatalf("capture metadata = %dx%d", capture.Width, capture.Height)
	}
	if err := recorder.Finish(nil); err != nil {
		t.Fatal(err)
	}

	treeData, err := os.ReadFile(filepath.Join(dir, tree.Artifact.Path))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(treeData), `"save"`) {
		t.Fatalf("tree artifact = %s", treeData)
	}
	png, err := os.ReadFile(filepath.Join(dir, capture.Artifact.Path))
	if err != nil {
		t.Fatal(err)
	}
	if string(png) != "png bytes" {
		t.Fatalf("capture artifact = %q", png)
	}

	events := readEvents(t, dir)
	wantTypes := []string{"run", "operation_start", "operation_finish", "operation_start", "operation_finish", "finish"}
	if len(events) != len(wantTypes) {
		t.Fatalf("events = %d, want %d: %v", len(events), len(wantTypes), events)
	}
	for i, want := range wantTypes {
		if events[i]["type"] != want {
			t.Fatalf("event %d type = %v, want %s", i, events[i]["type"], want)
		}
	}
	if events[1]["seq"] != float64(1) || events[2]["seq"] != float64(1) || events[3]["seq"] != float64(2) {
		t.Fatalf("bad sequence: %v", events)
	}
	finishTree := events[2]["result"].(map[string]any)
	if finishTree["nodeCount"] != float64(1) {
		t.Fatalf("tree summary = %v", finishTree)
	}
	if _, hasNodes := finishTree["nodes"]; hasNodes {
		t.Fatalf("trace embedded the full tree: %v", finishTree)
	}
	if events[4]["artifacts"] == nil {
		t.Fatalf("capture artifacts missing: %v", events[4])
	}
	if events[5]["ok"] != true {
		t.Fatalf("finish = %v", events[5])
	}

	report, err := os.ReadFile(filepath.Join(dir, "report.html"))
	if err != nil {
		t.Fatal(err)
	}
	page := string(report)
	for _, want := range []string{"mygo.tree", "mygo.capture", capture.Artifact.Path, "Operation timeline"} {
		if !strings.Contains(page, want) {
			t.Fatalf("report lacks %q", want)
		}
	}
}

func TestRunnerRecordsOperationFailure(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run")
	recorder, err := NewRecorder(dir)
	if err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	runner := NewRunner(&fakeDriver{err: boom}, recorder)
	runner.OperationTimeout = 0

	if _, err := Do(context.Background(), runner, WindowsOp{}); !errors.Is(err, boom) {
		t.Fatalf("operation error = %v", err)
	}
	if err := recorder.Finish(boom); err != nil {
		t.Fatal(err)
	}

	events := readEvents(t, dir)
	if len(events) != 4 {
		t.Fatalf("events = %v", events)
	}
	finishOp := events[2]
	if finishOp["type"] != "operation_finish" || finishOp["error"].(map[string]any)["message"] != "boom" {
		t.Fatalf("operation finish = %v", finishOp)
	}
	if events[3]["ok"] != false {
		t.Fatalf("run finish = %v", events[3])
	}
}

func TestActRequiresExactlyOneSelector(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run")
	recorder, err := NewRecorder(dir)
	if err != nil {
		t.Fatal(err)
	}
	driver := &fakeDriver{}
	runner := NewRunner(driver, recorder)
	runner.OperationTimeout = 0

	if _, err := Do(context.Background(), runner, ActOp{Action: "press"}); err == nil {
		t.Fatal("act without a selector succeeded")
	}
	if _, err := Do(context.Background(), runner, ActOp{ID: "1", Key: "save", Action: "press"}); err == nil {
		t.Fatal("act with two selectors succeeded")
	}
	if len(driver.acts) != 0 {
		t.Fatalf("invalid acts reached the driver: %v", driver.acts)
	}
	if err := recorder.Finish(nil); err != nil {
		t.Fatal(err)
	}
}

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

type secretOperation struct {
	Token string `json:"token"`
}

func (secretOperation) Name() string { return "test.secret" }

func (op secretOperation) TraceParams() any {
	return map[string]string{"token": "[redacted]"}
}

func (secretOperation) Run(context.Context, *OperationContext) (DoneResult, error) {
	return DoneResult{Done: true}, nil
}

func TestRunnerUsesRedactedTraceParams(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run")
	recorder, err := NewRecorder(dir)
	if err != nil {
		t.Fatal(err)
	}
	runner := NewRunner(&fakeDriver{}, recorder)
	runner.OperationTimeout = 0

	if _, err := Do(context.Background(), runner, secretOperation{Token: "secret-token"}); err != nil {
		t.Fatal(err)
	}
	if err := recorder.Finish(nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "secret-token") {
		t.Fatalf("trace contains the secret: %s", data)
	}
	if !strings.Contains(string(data), "[redacted]") {
		t.Fatalf("trace lacks the redacted params: %s", data)
	}
}
