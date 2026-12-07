package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func helperListener(path string) (net.Listener, error) {
	if addr, ok := strings.CutPrefix(path, "tcp:"); ok {
		return net.Listen("tcp", addr)
	}
	return net.Listen("unix", path)
}

func TestHelperProcess(t *testing.T) {
	if os.Getenv("SEE_E2E_HELPER") != "1" {
		return
	}
	fmt.Fprintln(os.Stdout, "helper stdout")
	fmt.Fprintln(os.Stderr, "helper stderr")
	if os.Getenv("SEE_E2E_HELPER_EXIT_BEFORE_LISTEN") == "1" {
		os.Exit(0)
	}
	if os.Getenv("SEE_E2E_HELPER_WITH_CHILD") == "1" {
		cmd := exec.Command(os.Args[0], "-test.run=TestHelperChildProcess")
		cmd.Env = append(os.Environ(), "SEE_E2E_HELPER_CHILD=1")
		if err := cmd.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	}
	listener, err := helperListener(os.Getenv("SEE_E2E_HELPER_SOCKET"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		if os.Getenv("SEE_E2E_HELPER_EXIT_AFTER_ACCEPT") == "1" {
			conn.Close()
			listener.Close()
			os.Exit(0)
		}
		go func() {
			defer conn.Close()
			_, _ = io.Copy(io.Discard, conn)
		}()
	}
}

func TestHelperChildProcess(t *testing.T) {
	if os.Getenv("SEE_E2E_HELPER_CHILD") != "1" {
		return
	}
	time.Sleep(2 * time.Second)
}

func tcpAutomationAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return "tcp:" + addr
}

func TestLifecycleOperationsKillAndRelaunch(t *testing.T) {
	runDir := filepath.Join(t.TempDir(), "run")
	recorder, err := NewRecorder(runDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = recorder.Finish(nil) })
	processes, err := NewProcessSupervisor(runDir)
	if err != nil {
		t.Fatal(err)
	}
	defer processes.Close()

	runner := NewRunner(&fakeDriver{}, recorder)
	runner.Processes = processes
	runner.OperationTimeout = 0

	socket := tcpAutomationAddress(t)
	launch, err := Do(context.Background(), runner, LaunchOp{
		ProcessName: "app",
		Path:        os.Args[0],
		Args:        []string{"-test.run=TestHelperProcess"},
		Socket:      socket,
		Env: map[string]string{
			"SEE_E2E_HELPER":            "1",
			"SEE_E2E_HELPER_SOCKET":     socket,
			"SEE_E2E_HELPER_WITH_CHILD": "1",
			"SECRET_VALUE":              "secret-token",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if launch.PID == 0 || launch.Generation != 1 || launch.Home == "" {
		t.Fatalf("launch = %+v", launch)
	}
	if !strings.HasPrefix(launch.Home, runDir) {
		t.Fatalf("home %q is outside run dir %q", launch.Home, runDir)
	}

	time.Sleep(processResourceSampleInterval + 100*time.Millisecond)
	killed, err := Do(context.Background(), runner, KillOp{ProcessName: "app"})
	if err != nil {
		t.Fatal(err)
	}
	if killed.Generation != 1 {
		t.Fatalf("killed = %+v", killed)
	}
	stdout, err := os.ReadFile(filepath.Join(runDir, killed.Stdout.Path))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stdout), "helper stdout") {
		t.Fatalf("stdout log = %q", stdout)
	}
	stderr, err := os.ReadFile(filepath.Join(runDir, killed.Stderr.Path))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stderr), "helper stderr") {
		t.Fatalf("stderr log = %q", stderr)
	}
	resources, err := os.ReadFile(filepath.Join(runDir, killed.Resources.Path))
	if err != nil {
		t.Fatal(err)
	}
	var individual, aggregate, childSeen bool
	maxAggregateProcesses := 0
	for _, line := range strings.Split(strings.TrimSpace(string(resources)), "\n") {
		var row processResourceSample
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("resource row %q: %v", line, err)
		}
		if row.Aggregate {
			aggregate = true
			if row.Processes > maxAggregateProcesses {
				maxAggregateProcesses = row.Processes
			}
		} else {
			individual = true
			if row.PID != int32(launch.PID) {
				childSeen = true
			}
		}
	}
	if !individual || !aggregate || !childSeen || maxAggregateProcesses < 2 {
		t.Fatalf("resource rows individual=%v aggregate=%v child=%v maxProcesses=%d: %s", individual, aggregate, childSeen, maxAggregateProcesses, resources)
	}

	relaunched, err := Do(context.Background(), runner, RelaunchOp{ProcessName: "app"})
	if err != nil {
		t.Fatal(err)
	}
	if relaunched.Generation != 2 || relaunched.Home != launch.Home {
		t.Fatalf("relaunch = %+v, launch = %+v", relaunched, launch)
	}
	secondKill, err := Do(context.Background(), runner, KillOp{ProcessName: "app"})
	if err != nil {
		t.Fatal(err)
	}
	if secondKill.Generation != 2 {
		t.Fatalf("second kill = %+v", secondKill)
	}
	if err := recorder.Finish(nil); err != nil {
		t.Fatal(err)
	}

	trace, err := os.ReadFile(filepath.Join(runDir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(trace)
	if strings.Contains(text, "secret-token") {
		t.Fatalf("trace contains secret env value: %s", text)
	}
	for _, name := range []string{"see.launch", "see.kill", "see.relaunch"} {
		if !strings.Contains(text, `"name":"`+name+`"`) {
			t.Fatalf("trace lacks %s: %s", name, text)
		}
	}
	report, err := os.ReadFile(filepath.Join(runDir, "report.html"))
	if err != nil {
		t.Fatal(err)
	}
	page := string(report)
	for _, want := range []string{"Process resources", "Aggregate", "Per process", "generation 1", "<svg class=\"resource-svg\"", "ndjson"} {
		if !strings.Contains(page, want) {
			t.Fatalf("report lacks %q", want)
		}
	}
}

func TestRelaunchCollectsUnexpectedExit(t *testing.T) {
	runDir := filepath.Join(t.TempDir(), "run")
	recorder, err := NewRecorder(runDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = recorder.Finish(nil) })
	processes, err := NewProcessSupervisor(runDir)
	if err != nil {
		t.Fatal(err)
	}
	defer processes.Close()
	runner := NewRunner(&fakeDriver{}, recorder)
	runner.Processes = processes

	socket := tcpAutomationAddress(t)
	launch, err := Do(context.Background(), runner, LaunchOp{
		ProcessName: "app",
		Path:        os.Args[0],
		Args:        []string{"-test.run=TestHelperProcess"},
		Socket:      socket,
		Env: map[string]string{
			"SEE_E2E_HELPER":                   "1",
			"SEE_E2E_HELPER_SOCKET":            socket,
			"SEE_E2E_HELPER_EXIT_AFTER_ACCEPT": "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		processes.mu.Lock()
		entry := processes.entries["app"]
		exited := false
		if entry != nil && entry.active != nil {
			_, exited = entry.active.exited()
		}
		processes.mu.Unlock()
		if exited {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("helper process did not exit")
		}
		time.Sleep(10 * time.Millisecond)
	}

	relaunched, err := Do(context.Background(), runner, RelaunchOp{ProcessName: "app"})
	if err != nil {
		t.Fatal(err)
	}
	if relaunched.Generation != 2 || relaunched.Home != launch.Home {
		t.Fatalf("relaunch = %+v, launch = %+v", relaunched, launch)
	}
	if relaunched.PreviousExit == nil || relaunched.PreviousExit.Generation != 1 {
		t.Fatalf("relaunch previous exit = %+v", relaunched.PreviousExit)
	}
	if _, err := Do(context.Background(), runner, KillOp{ProcessName: "app"}); err != nil {
		t.Fatal(err)
	}
}

func TestLaunchReportsEarlyProcessExit(t *testing.T) {
	runDir := filepath.Join(t.TempDir(), "run")
	recorder, err := NewRecorder(runDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = recorder.Finish(nil) })
	processes, err := NewProcessSupervisor(runDir)
	if err != nil {
		t.Fatal(err)
	}
	defer processes.Close()
	runner := NewRunner(&fakeDriver{}, recorder)
	runner.Processes = processes

	socket := tcpAutomationAddress(t)
	_, err = Do(context.Background(), runner, LaunchOp{
		ProcessName:         "app",
		Path:                os.Args[0],
		Args:                []string{"-test.run=TestHelperProcess"},
		Socket:              socket,
		WaitSocketTimeoutMS: 10_000,
		Env: map[string]string{
			"SEE_E2E_HELPER":                    "1",
			"SEE_E2E_HELPER_SOCKET":             socket,
			"SEE_E2E_HELPER_EXIT_BEFORE_LISTEN": "1",
		},
	})
	if err == nil || !strings.Contains(err.Error(), "exited before automation socket") {
		t.Fatalf("launch error = %v", err)
	}
}
