package e2e

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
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
			"SEE_E2E_HELPER":        "1",
			"SEE_E2E_HELPER_SOCKET": socket,
			"SECRET_VALUE":          "secret-token",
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
