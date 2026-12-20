package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"see/internal/datadir"
	"see/internal/ipc"
)

// startRawCLIEndpoint starts a raw listener compatible with ipc.Open on both Unix and Windows.
func startRawCLIEndpoint(t *testing.T, handle func(net.Conn)) string {
	t.Helper()
	var (
		ln net.Listener
		ep string
	)
	if runtime.GOOS == "windows" {
		var err error
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen tcp: %v", err)
		}
		ep = ln.Addr().String() + "#raw-cli-token"
	} else {
		ep = testCLIEndpoint(t)
		var err error
		ln, err = net.Listen("unix", ep)
		if err != nil {
			t.Fatalf("listen unix %s: %v", ep, err)
		}
		if err := os.Chmod(ep, 0o600); err != nil {
			_ = ln.Close()
			t.Fatalf("chmod %s: %v", ep, err)
		}
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(conn net.Conn) {
				defer wg.Done()
				defer conn.Close()
				handle(conn)
			}(c)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	return ep
}

func TestStdinPath(t *testing.T) {
	cacheDir := t.TempDir()
	t.Cleanup(datadir.SetForTest(&datadir.Root{Cache: cacheDir}))

	got, err := StdinPath()
	if err != nil {
		t.Fatalf("StdinPath(): %v", err)
	}
	want := filepath.Join(cacheDir, "stdin")
	if got != want {
		t.Fatalf("StdinPath() = %q, want %q", got, want)
	}

	t.Cleanup(datadir.SetForTest(&datadir.Root{Cache: ""}))
	if got, err := StdinPath(); err == nil || !strings.Contains(err.Error(), "cannot locate cache directory") {
		t.Fatalf("StdinPath() with empty cache = (%q, %v), want cache error", got, err)
	}
}

func TestHandoffArgsAndLaunchArgs(t *testing.T) {
	t.Run("handoffArgs", func(t *testing.T) {
		got := handoffArgs(Request{}, OpenArg, "/tmp/a.go")
		want := []string{OpenArg, "/tmp/a.go"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("handoffArgs(simple) = %q, want %q", got, want)
		}

		gotNW := handoffArgs(Request{NewWindow: true}, OpenStdinArg, "/tmp/stdin.txt")
		wantNW := []string{OpenStdinArg, "--new-window", "/tmp/stdin.txt"}
		if !reflect.DeepEqual(gotNW, wantNW) {
			t.Fatalf("handoffArgs(new-window) = %q, want %q", gotNW, wantNW)
		}
	})

	t.Run("launchArgs branches", func(t *testing.T) {
		wd := t.TempDir()
		f1 := filepath.Join(wd, "a.go")
		f2 := filepath.Join(wd, "b.go")

		// Diff without and with --new-window.
		diffReq := Request{Diff: [2]string{f1, f2}}
		if got := launchArgs(diffReq, diffReq.toIPCPayload(wd)); !reflect.DeepEqual(got, []string{OpenDiffArg, f1, f2}) {
			t.Fatalf("launchArgs(diff) = %q", got)
		}
		diffNW := Request{Diff: [2]string{f1, f2}, NewWindow: true}
		if got := launchArgs(diffNW, diffNW.toIPCPayload(wd)); !reflect.DeepEqual(got, []string{OpenDiffArg, "--new-window", f1, f2}) {
			t.Fatalf("launchArgs(diff --new-window) = %q", got)
		}

		// Stdin without --wait / --new-instance.
		stdinReq := Request{Stdin: true, Path: f1, NewWindow: true}
		if got := launchArgs(stdinReq, stdinReq.toIPCPayload(wd)); !reflect.DeepEqual(got, []string{OpenStdinArg, "--new-window", f1}) {
			t.Fatalf("launchArgs(stdin) = %q", got)
		}

		// Simple single target.
		singleReq := Request{Targets: []TargetSpec{{Path: f1}}, Path: f1}
		if got := launchArgs(singleReq, singleReq.toIPCPayload(wd)); !reflect.DeepEqual(got, []string{OpenArg, f1}) {
			t.Fatalf("launchArgs(single) = %q", got)
		}

		// Complex requests serialize to OpenPayloadArg.
		for _, tc := range []struct {
			name string
			req  Request
		}{
			{"with location", Request{Targets: []TargetSpec{{Path: f1, Line: 5, HasLocation: true}}}},
			{"create", Request{Targets: []TargetSpec{{Path: f1, Create: true}}}},
			{"add folder", Request{Targets: []TargetSpec{{Path: wd}}, AddFolder: true}},
			{"multi target", Request{Targets: []TargetSpec{{Path: f1}, {Path: f2}}}},
			{"merge", Request{Merge: [4]string{f1, f2, f1, f2}}},
		} {
			argv := launchArgs(tc.req, tc.req.toIPCPayload(wd))
			if len(argv) != 2 || argv[0] != OpenPayloadArg {
				t.Errorf("launchArgs(%s) = %q, want OpenPayloadArg", tc.name, argv)
			}
		}
	})
}

func TestFromIPCPayloadAndOpenRequestPayloadDecoding(t *testing.T) {
	wd := t.TempDir()
	payload := ipc.OpenPayload{
		Targets: []ipc.Target{
			{Path: "sub/a.go", Line: 12, Col: 4, HasLocation: true, Create: true},
			{Path: "b.go"},
		},
		Diff:           [2]string{"/d1", "/d2"},
		Merge:          [4]string{"/o", "/t", "/b", "/r"},
		AddFolder:      true,
		NewWindow:      true,
		NewInstance:    true,
		StdinFile:      "stdin.txt",
		StdinStreaming: true,
		Wait:           true,
		WorkingDir:     wd,
	}

	// Empty wd falls back to payload.WorkingDir and resolves relative paths.
	got := FromIPCPayload(payload, "")
	if !got.Stdin || got.Path != filepath.Join(wd, "stdin.txt") {
		t.Fatalf("FromIPCPayload stdin = (Stdin=%v, Path=%q), want (true, %q)", got.Stdin, got.Path, filepath.Join(wd, "stdin.txt"))
	}
	if len(got.Targets) != 2 || got.Targets[0].Path != filepath.Join(wd, "sub", "a.go") ||
		got.Targets[0].Line != 12 || got.Targets[0].Col != 4 || !got.Targets[0].HasLocation || !got.Targets[0].Create {
		t.Fatalf("FromIPCPayload targets = %+v", got.Targets)
	}
	if !got.AddFolder || !got.NewWindow || !got.NewInstance || !got.Wait || got.Diff != payload.Diff || got.Merge != payload.Merge {
		t.Fatalf("FromIPCPayload flags/diff/merge = %+v", got)
	}

	// OpenRequest decodes valid OpenPayloadArg and rejects malformed JSON.
	raw, err := json.Marshal(ipc.OpenPayload{
		Targets:    []ipc.Target{{Path: "rel.go", Line: 3, HasLocation: true}},
		WorkingDir: wd,
	})
	if err != nil {
		t.Fatal(err)
	}
	decoded, ok := OpenRequest([]string{OpenPayloadArg, string(raw)}, "")
	if !ok || decoded.Path != filepath.Join(wd, "rel.go") || len(decoded.Targets) != 1 || decoded.Targets[0].Line != 3 {
		t.Fatalf("OpenRequest(OpenPayloadArg) = (%+v, %v)", decoded, ok)
	}
	if _, ok := OpenRequest([]string{OpenPayloadArg, "{not-json"}, wd); ok {
		t.Fatal("OpenRequest accepted malformed JSON payload")
	}

	// OpenMergeArg with --new-window and invalid arg count.
	mergeReq, ok := OpenRequest([]string{OpenMergeArg, "--new-window", "o", "t", "b", "r"}, wd)
	if !ok || !mergeReq.NewWindow || mergeReq.Merge[0] != filepath.Join(wd, "o") || mergeReq.Merge[3] != filepath.Join(wd, "r") {
		t.Fatalf("OpenRequest(OpenMergeArg) = (%+v, %v)", mergeReq, ok)
	}
	if _, ok := OpenRequest([]string{OpenMergeArg, "o", "t"}, wd); ok {
		t.Fatal("OpenRequest(OpenMergeArg) accepted fewer than 4 paths")
	}

	// OpenArg with --add and --wait flags.
	openReq, ok := OpenRequest([]string{OpenArg, "--add", "--wait", "dir"}, wd)
	if !ok || !openReq.AddFolder || !openReq.Wait || openReq.Path != filepath.Join(wd, "dir") {
		t.Fatalf("OpenRequest(OpenArg --add --wait) = (%+v, %v)", openReq, ok)
	}

	// OpenPath covers Diff[0] and Targets[0] fallbacks.
	if p, ok := OpenPath([]string{OpenDiffArg, "a", "b"}, wd); !ok || p != filepath.Join(wd, "a") {
		t.Fatalf("OpenPath(diff) = (%q, %v)", p, ok)
	}
}

func TestSplit(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "hello.go")
	if err := os.WriteFile(file, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "does-not-exist.go")

	if gotDir, gotFile := Split(file); gotDir != dir || gotFile != file {
		t.Fatalf("Split(file) = (%q, %q), want (%q, %q)", gotDir, gotFile, dir, file)
	}
	if gotDir, gotFile := Split(dir); gotDir != dir || gotFile != "" {
		t.Fatalf("Split(dir) = (%q, %q), want (%q, \"\")", gotDir, gotFile, dir)
	}
	if gotDir, gotFile := Split(missing); gotDir != dir || gotFile != missing {
		t.Fatalf("Split(missing) = (%q, %q), want (%q, %q)", gotDir, gotFile, dir, missing)
	}
}

func TestRunWithIOValidationErrorsBeforeIPC(t *testing.T) {
	// Ensure no IPC or spawn occurs on upfront validation failures.
	oldSpawn := spawnProcess
	t.Cleanup(func() { spawnProcess = oldSpawn })
	spawnCalled := false
	spawnProcess = func(argv []string, env []string) (spawnedProcess, error) {
		spawnCalled = true
		return nil, errors.New("spawn should not be called")
	}

	dir := t.TempDir()
	subDir := filepath.Join(dir, "sub")
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(dir, "f1.txt")
	f2 := filepath.Join(dir, "f2.txt")
	f3 := filepath.Join(dir, "f3.txt")
	for _, p := range []string{f1, f2, f3} {
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	missing := filepath.Join(dir, "missing.txt")

	cases := []struct {
		name    string
		args    []string
		wantSub string
	}{
		{"diff missing first", []string{"--diff", missing, f1}, "cannot open"},
		{"diff missing second", []string{"--diff", f1, missing}, "cannot open"},
		{"diff device", []string{"--diff", os.DevNull, f1}, "expected a file or folder"},
		{"merge missing input", []string{"--merge", missing, f2, f3, filepath.Join(dir, "out.txt")}, "cannot open merge input"},
		{"merge directory input", []string{"--merge", subDir, f2, f3, filepath.Join(dir, "out.txt")}, "cannot open merge input"},
		{"merge directory result", []string{"--merge", f1, f2, f3, subDir}, "cannot open merge output"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			err := runWithIO(tc.args, strings.NewReader(""), &stderr)
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("runWithIO(%q) = %v, want substring %q", tc.args, err, tc.wantSub)
			}
		})
	}
	if spawnCalled {
		t.Fatal("spawnProcess was called despite upfront validation errors")
	}
}

func TestRunWithIONonZeroWaitExitAndDisconnectWithoutColdStartFallback(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "file.go")
	if err := os.WriteFile(f, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("non-zero wait exit propagation", func(t *testing.T) {
		ep := testCLIEndpoint(t)
		t.Setenv(ipc.EnvEndpoint, ep)

		var srv *ipc.Server
		var err error
		srv, err = ipc.Listen(ep, func(sessionID string, p ipc.OpenPayload) error {
			go srv.CompleteSession(sessionID, 7)
			return nil
		})
		if err != nil {
			t.Fatalf("Listen: %v", err)
		}
		defer srv.Close()

		var stderr bytes.Buffer
		err = runWithIO([]string{"--wait", f}, strings.NewReader(""), &stderr)
		if err == nil || !strings.Contains(err.Error(), "wait exited with status 7") {
			t.Fatalf("runWithIO non-zero wait = %v, want 'wait exited with status 7'", err)
		}
	})

	t.Run("ErrHostDisconnected during handshake does not fall back to cold start", func(t *testing.T) {
		ep := startRawCLIEndpoint(t, func(c net.Conn) {
			// Read open request, then close immediately without sending ack.
			_, _ = bufio.NewReader(c).ReadBytes('\n')
		})
		t.Setenv(ipc.EnvEndpoint, ep)

		oldSpawn := spawnProcess
		t.Cleanup(func() { spawnProcess = oldSpawn })
		spawnCalled := false
		spawnProcess = func(argv []string, env []string) (spawnedProcess, error) {
			spawnCalled = true
			return nil, errors.New("unexpected cold start")
		}

		var stderr bytes.Buffer
		err := runWithIO([]string{"--wait", f}, strings.NewReader(""), &stderr)
		if !errors.Is(err, ipc.ErrHostDisconnected) {
			t.Fatalf("runWithIO handshake disconnect = %v, want ErrHostDisconnected", err)
		}
		if spawnCalled {
			t.Fatal("cold-start spawnProcess was called after ErrHostDisconnected")
		}
	})

	t.Run("ErrHostDisconnected during active wait does not fall back to cold start", func(t *testing.T) {
		ep := testCLIEndpoint(t)
		t.Setenv(ipc.EnvEndpoint, ep)

		oldSpawn := spawnProcess
		t.Cleanup(func() { spawnProcess = oldSpawn })
		spawnCalled := false
		spawnProcess = func(argv []string, env []string) (spawnedProcess, error) {
			spawnCalled = true
			return nil, errors.New("unexpected cold start")
		}

		registered := make(chan struct{}, 1)
		srv, err := ipc.Listen(ep, func(sessionID string, p ipc.OpenPayload) error {
			registered <- struct{}{}
			return nil
		})
		if err != nil {
			t.Fatalf("Listen: %v", err)
		}

		done := make(chan error, 1)
		go func() {
			var stderr bytes.Buffer
			done <- runWithIO([]string{"--wait", f}, strings.NewReader(""), &stderr)
		}()

		select {
		case <-registered:
		case <-time.After(2 * time.Second):
			_ = srv.Close()
			t.Fatal("timed out waiting for wait session registration")
		}
		_ = srv.Close()

		err = <-done
		if !errors.Is(err, ipc.ErrHostDisconnected) {
			t.Fatalf("runWithIO active wait disconnect = %v, want ErrHostDisconnected", err)
		}
		if spawnCalled {
			t.Fatal("cold-start spawnProcess was called after active wait ErrHostDisconnected")
		}
	})

	t.Run("ErrVersionMismatch does not fall back to cold start", func(t *testing.T) {
		ep := startRawCLIEndpoint(t, func(c net.Conn) {
			_, _ = bufio.NewReader(c).ReadBytes('\n')
			_, _ = c.Write([]byte(`{"version":999,"kind":"ack","ack":{"accepted":true}}` + "\n"))
		})
		t.Setenv(ipc.EnvEndpoint, ep)

		oldSpawn := spawnProcess
		t.Cleanup(func() { spawnProcess = oldSpawn })
		spawnCalled := false
		spawnProcess = func(argv []string, env []string) (spawnedProcess, error) {
			spawnCalled = true
			return nil, errors.New("unexpected cold start")
		}

		var stderr bytes.Buffer
		err := runWithIO([]string{f}, strings.NewReader(""), &stderr)
		if !errors.Is(err, ipc.ErrVersionMismatch) {
			t.Fatalf("runWithIO version mismatch = %v, want ErrVersionMismatch", err)
		}
		if spawnCalled {
			t.Fatal("cold-start spawnProcess was called after ErrVersionMismatch")
		}
	})
}

func TestRunWithIOColdStartPaths(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "main.go")
	if err := os.WriteFile(f, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("cold-start non-wait spawns with launchArgs and releases", func(t *testing.T) {
		ep := testCLIEndpoint(t)
		t.Setenv(ipc.EnvEndpoint, ep)

		oldSpawn := spawnProcess
		t.Cleanup(func() { spawnProcess = oldSpawn })
		var gotArgv []string
		spawnProcess = func(argv []string, env []string) (spawnedProcess, error) {
			gotArgv = append([]string(nil), argv...)
			return &fakeSpawnedProcess{done: make(chan error, 1)}, nil
		}

		var stderr bytes.Buffer
		if err := runWithIO([]string{f}, strings.NewReader(""), &stderr); err != nil {
			t.Fatalf("cold-start non-wait: %v", err)
		}
		want := []string{OpenArg, f}
		if !reflect.DeepEqual(gotArgv, want) {
			t.Fatalf("spawn argv = %q, want %q", gotArgv, want)
		}
	})

	t.Run("cold-start spawn error returns wrapped error", func(t *testing.T) {
		ep := testCLIEndpoint(t)
		t.Setenv(ipc.EnvEndpoint, ep)

		oldSpawn := spawnProcess
		t.Cleanup(func() { spawnProcess = oldSpawn })
		spawnErr := errors.New("exec failed")
		spawnProcess = func(argv []string, env []string) (spawnedProcess, error) {
			return nil, spawnErr
		}

		var stderr bytes.Buffer
		err := runWithIO([]string{f}, strings.NewReader(""), &stderr)
		if !errors.Is(err, spawnErr) || !strings.Contains(err.Error(), "cannot start See") {
			t.Fatalf("cold-start spawn err = %v, want wrapped exec failed", err)
		}
	})

	t.Run("cold-start wait when child exits early returns child error or ErrHostDisconnected", func(t *testing.T) {
		ep := testCLIEndpoint(t)
		t.Setenv(ipc.EnvEndpoint, ep)

		oldSpawn := spawnProcess
		t.Cleanup(func() { spawnProcess = oldSpawn })

		childErr := errors.New("gui crashed on boot")
		spawnProcess = func(argv []string, env []string) (spawnedProcess, error) {
			ch := make(chan error, 1)
			ch <- childErr
			return &fakeSpawnedProcess{done: ch}, nil
		}

		var stderr bytes.Buffer
		err := runWithIO([]string{"--wait", f}, strings.NewReader(""), &stderr)
		if !errors.Is(err, childErr) {
			t.Fatalf("cold-start wait child error = %v, want %v", err, childErr)
		}

		spawnProcess = func(argv []string, env []string) (spawnedProcess, error) {
			ch := make(chan error, 1)
			ch <- nil
			return &fakeSpawnedProcess{done: ch}, nil
		}
		err = runWithIO([]string{"--wait", f}, strings.NewReader(""), &stderr)
		if !errors.Is(err, ipc.ErrHostDisconnected) {
			t.Fatalf("cold-start wait clean early exit = %v, want ErrHostDisconnected", err)
		}
	})

	t.Run("valid diff and merge forward via IPC", func(t *testing.T) {
		ep := testCLIEndpoint(t)
		t.Setenv(ipc.EnvEndpoint, ep)

		var got ipc.OpenPayload
		srv, err := ipc.Listen(ep, func(sessionID string, p ipc.OpenPayload) error {
			got = p
			return nil
		})
		if err != nil {
			t.Fatalf("Listen: %v", err)
		}
		defer srv.Close()

		f2 := filepath.Join(dir, "other.go")
		_ = os.WriteFile(f2, []byte("package other\n"), 0o644)
		outMerge := filepath.Join(dir, "merged.go")

		var stderr bytes.Buffer
		if err := runWithIO([]string{"--diff", f, f2}, strings.NewReader(""), &stderr); err != nil {
			t.Fatalf("runWithIO --diff: %v", err)
		}
		if got.Diff != [2]string{f, f2} {
			t.Fatalf("diff payload = %+v, want [%s %s]", got.Diff, f, f2)
		}

		if err := runWithIO([]string{"--merge", f, f2, f, outMerge}, strings.NewReader(""), &stderr); err != nil {
			t.Fatalf("runWithIO --merge: %v", err)
		}
		if got.Merge != [4]string{f, f2, f, outMerge} {
			t.Fatalf("merge payload = %+v", got.Merge)
		}
	})
}
