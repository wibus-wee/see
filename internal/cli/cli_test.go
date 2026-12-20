package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"see/internal/ipc"
)

func TestRunExplainsItsUsage(t *testing.T) {
	var out bytes.Buffer
	if err := Run([]string{"--help"}, &out); err != nil {
		t.Fatalf("help: %v", err)
	}
	if !strings.Contains(out.String(), "see [options] [target...]") {
		t.Fatalf("help = %q", out.String())
	}
}

func TestRunRejectsWhatItCannotOpenBeforeIPC(t *testing.T) {
	var out bytes.Buffer
	missingNested := filepath.Join(t.TempDir(), "missing-parent", "missing.go")
	err := Run([]string{missingNested}, &out)
	if err == nil || !strings.Contains(err.Error(), "cannot open") {
		t.Fatalf("missing parent path: %v", err)
	}
	if err := Run([]string{os.DevNull}, &out); err == nil || !strings.Contains(err.Error(), "expected a file or folder") {
		t.Fatalf("device %s: %v", os.DevNull, err)
	}
	f := filepath.Join(t.TempDir(), "file.go")
	_ = os.WriteFile(f, []byte("package main\n"), 0o644)
	if err := Run([]string{"--add", f}, &out); err == nil || !strings.Contains(err.Error(), "--add") {
		t.Fatalf("--add file: %v", err)
	}
}

func TestStatFirstLocationAndMultiTargetParsing(t *testing.T) {
	dir := t.TempDir()
	literalColon := filepath.Join(dir, "foo:12.txt")
	literalParen := filepath.Join(dir, "bar(1,2).go")
	normal := filepath.Join(dir, "main.go")
	literalNum := filepath.Join(dir, "42")
	for _, p := range []string{literalColon, literalParen, normal, literalNum} {
		if err := os.WriteFile(p, []byte("ok\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if got, err := ParseTarget(literalColon, dir); err != nil || got.Path != literalColon || got.HasLocation {
		t.Fatalf("stat-first colon file: %+v err=%v", got, err)
	}
	if got, err := ParseTarget(literalParen, dir); err != nil || got.Path != literalParen || got.HasLocation {
		t.Fatalf("stat-first paren file: %+v err=%v", got, err)
	}

	for _, tc := range []struct {
		raw       string
		line, col int
	}{
		{"main.go:10:5", 10, 5},
		{"main.go:10", 10, 0},
		{"main.go(12,3)", 12, 3},
		{"main.go#L14C9", 14, 9},
		{"main.go#L14", 14, 0},
	} {
		got, err := ParseTarget(tc.raw, dir)
		if err != nil || got.Path != normal || !got.HasLocation || got.Line != tc.line || got.Col != tc.col {
			t.Fatalf("ParseTarget(%q) = %+v, err=%v", tc.raw, got, err)
		}
	}

	targets, err := ResolveTargets([]string{"main.go", "99", "8"}, dir)
	if err != nil || len(targets) != 1 || targets[0].Line != 99 || targets[0].Col != 8 {
		t.Fatalf("ResolveTargets trailing line/col = %+v, err=%v", targets, err)
	}
	targetsLiteral, err := ResolveTargets([]string{"main.go", "42"}, dir)
	if err != nil || len(targetsLiteral) != 2 || targetsLiteral[1].Path != literalNum {
		t.Fatalf("stat-first multi-target with '42' file = %+v, err=%v", targetsLiteral, err)
	}

	newFile := filepath.Join(dir, "new_file.txt")
	spec, err := ParseTarget(newFile+":3", dir)
	if err != nil || spec.Path != newFile || !spec.Create || spec.Line != 3 {
		t.Fatalf("new creatable target: %+v, err=%v", spec, err)
	}
}

func TestOpenableResolves(t *testing.T) {
	dir := t.TempDir()
	got, err := Openable(dir)
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := filepath.Abs(dir); got != want {
		t.Fatalf("Openable(%q) = %q, want %q", dir, got, want)
	}
}

func TestInvocationRecognizesTheCommand(t *testing.T) {
	for _, name := range []string{"see", filepath.Join(".local", "bin", "see")} {
		if _, ok := Invocation(name, nil); !ok {
			t.Errorf("Invocation(%q) = false", name)
		}
	}
	for _, name := range []string{"See", "/Applications/See.app/Contents/MacOS/See", "other", "See.exe", "see.exe", "SEE.EXE", filepath.Join("Program Files", "See", "See.exe")} {
		if _, ok := Invocation(name, nil); ok {
			t.Errorf("Invocation(%q) = true", name)
		}
	}
}

func TestInvocationDistinguishesDesktopLaunchFromLinuxShellCommand(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux desktop entry")
	}
	dir := t.TempDir()
	desktopExecutable := filepath.Join(dir, "see")
	if err := os.WriteFile(desktopExecutable, nil, 0755); err != nil {
		t.Fatal(err)
	}
	if _, ok := Invocation(desktopExecutable, nil); ok {
		t.Fatal("desktop launch was treated as a CLI invocation")
	}
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"explicit path", []string{"/project"}, []string{"/project"}},
		{"RunArg without path", []string{RunArg}, nil},
		{"RunArg with path", []string{RunArg, "/project"}, []string{"/project"}},
	} {
		got, ok := Invocation(desktopExecutable, tc.args)
		if !ok || !slices.Equal(got, tc.want) {
			t.Errorf("Invocation(%q, %q) = %q, %v; want %q, true", desktopExecutable, tc.args, got, ok, tc.want)
		}
	}
	cliExecutable := filepath.Join(dir, "see-cli")
	if err := os.WriteFile(cliExecutable, nil, 0755); err != nil {
		t.Fatal(err)
	}
	cliLink := filepath.Join(dir, "see")
	if err := os.Remove(cliLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cliExecutable, cliLink); err != nil {
		t.Fatal(err)
	}
	if _, ok := Invocation(cliLink, nil); !ok {
		t.Fatal("the installed CLI symlink was not treated as a CLI invocation")
	}
}

func TestInvocationWindowsLauncher(t *testing.T) {
	for _, args := range [][]string{nil, {"path with spaces"}} {
		got, ok := Invocation("See.exe", append([]string{RunArg}, args...))
		if !ok || !slices.Equal(got, args) {
			t.Errorf("CLI invocation = %q, %v; want %q, true", got, ok, args)
		}
	}
	for _, name := range []string{"See.exe", "see"} {
		if _, ok := Invocation(name, []string{OpenArg, "project"}); ok {
			t.Errorf("Invocation(%q) matched an app handoff", name)
		}
	}
}

func TestOpenPath(t *testing.T) {
	wd := t.TempDir()
	absolute := filepath.Join(wd, "absolute")
	for _, tc := range []struct {
		args []string
		want string
		ok   bool
	}{
		{[]string{OpenArg, absolute}, absolute, true},
		{[]string{"rel"}, filepath.Join(wd, "rel"), true},
		{[]string{"-psn_0_1"}, "", false},
		{nil, "", false},
	} {
		got, ok := OpenPath(tc.args, wd)
		if got != tc.want || ok != tc.ok {
			t.Errorf("OpenPath(%q) = %q, %v; want %q, %v", tc.args, got, ok, tc.want, tc.ok)
		}
	}
}

func TestParseFlags(t *testing.T) {
	for _, tc := range []struct {
		args  []string
		want  Request
		fails bool
	}{
		{[]string{"--diff", "a", "b"}, Request{Diff: [2]string{"a", "b"}}, false},
		{[]string{"--diff", "a"}, Request{}, true},
		{[]string{"--diff", "a", "b", "c"}, Request{}, true},
		{[]string{"--merge", "o", "t", "b", "r"}, Request{Merge: [4]string{"o", "t", "b", "r"}}, false},
		{[]string{"--merge", "o", "t", "b"}, Request{}, true},
		{[]string{"-"}, Request{Stdin: true}, false},
		{[]string{"--stdin"}, Request{Stdin: true}, false},
		{[]string{"--stdin", "file"}, Request{}, true},
		{[]string{"--diff", "a", "b", "-"}, Request{}, true},
		{[]string{"--new-window", "p"}, Request{Path: "p", RawTargets: []string{"p"}, NewWindow: true}, false},
		{[]string{"--new-window"}, Request{NewWindow: true}, false},
		{[]string{"-w", "-n", "-a", "dir"}, Request{Wait: true, NewInstance: true, AddFolder: true, Path: "dir", RawTargets: []string{"dir"}}, false},
		{[]string{"--diff", "a", "b", "--new-window"}, Request{Diff: [2]string{"a", "b"}, NewWindow: true}, false},
		{[]string{"--bogus"}, Request{}, true},
		{[]string{"--", "p"}, Request{Path: "p", RawTargets: []string{"p"}}, false},
		{[]string{"a", "b"}, Request{RawTargets: []string{"a", "b"}}, false},
	} {
		got, err := parse(tc.args)
		if tc.fails != (err != nil) || (!tc.fails && !reflect.DeepEqual(got, tc.want)) {
			t.Errorf("parse(%q) = %+v, %v; want %+v, fails=%v", tc.args, got, err, tc.want, tc.fails)
		}
	}
}

func TestOpenRequestReadsTheHandoff(t *testing.T) {
	wd := t.TempDir()
	rel := func(parts ...string) string { return filepath.Join(append([]string{wd}, parts...)...) }
	for _, tc := range []struct {
		args []string
		want Request
		ok   bool
	}{
		{[]string{OpenArg, rel("p")}, Request{Path: rel("p")}, true},
		{[]string{OpenArg, "--new-window", rel("p")}, Request{Path: rel("p"), NewWindow: true}, true},
		{[]string{OpenStdinArg, rel("stdin")}, Request{Path: rel("stdin"), Stdin: true}, true},
		{[]string{OpenDiffArg, rel("a"), rel("b")}, Request{Diff: [2]string{rel("a"), rel("b")}}, true},
		{[]string{OpenDiffArg, "--new-window", rel("a"), rel("b")}, Request{Diff: [2]string{rel("a"), rel("b")}, NewWindow: true}, true},
		{[]string{OpenMergeArg, rel("o"), rel("t"), rel("b"), rel("r")}, Request{Merge: [4]string{rel("o"), rel("t"), rel("b"), rel("r")}}, true},
		{[]string{OpenDiffArg, rel("a")}, Request{}, false},
		{[]string{OpenDiffArg, rel("a"), rel("b"), rel("c")}, Request{}, false},
		{[]string{OpenArg}, Request{}, false},
		{nil, Request{}, false},
	} {
		got, ok := OpenRequest(tc.args, wd)
		if ok != tc.ok || (ok && !reflect.DeepEqual(got, tc.want)) {
			t.Errorf("OpenRequest(%q) = %+v, %v; want %+v, %v", tc.args, got, ok, tc.want, tc.ok)
		}
	}
}

func TestOpenRequestResolvesRelativePaths(t *testing.T) {
	wd := t.TempDir()
	got, ok := OpenRequest([]string{OpenDiffArg, "a", "b"}, wd)
	if !ok || got.Diff[0] != filepath.Join(wd, "a") || got.Diff[1] != filepath.Join(wd, "b") {
		t.Fatalf("OpenRequest = %+v, %v", got, ok)
	}
}

func TestOpenRequestReadsABarePath(t *testing.T) {
	wd := t.TempDir()
	absolute := filepath.Join(wd, "absolute")
	for _, tc := range []struct {
		args []string
		want Request
		ok   bool
	}{
		{[]string{absolute}, Request{Path: absolute}, true},
		{[]string{"rel"}, Request{Path: filepath.Join(wd, "rel")}, true},
		{[]string{"--new-window", absolute}, Request{Path: absolute, NewWindow: true}, true},
		{[]string{absolute, "--new-window"}, Request{Path: absolute, NewWindow: true}, true},
		{[]string{"-psn_0_1"}, Request{}, false},
		{[]string{"--bogus"}, Request{}, false},
		{[]string{absolute, filepath.Join(wd, "other")}, Request{}, false},
		{nil, Request{}, false},
	} {
		got, ok := OpenRequest(tc.args, wd)
		if ok != tc.ok || (ok && !reflect.DeepEqual(got, tc.want)) {
			t.Errorf("OpenRequest(%q) = %+v, %v; want %+v, %v", tc.args, got, ok, tc.want, tc.ok)
		}
	}
}

func TestWriteStdinKeepsThePipe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "in")
	if err := writeStdin(path, strings.NewReader("piped\n")); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "piped\n" {
		t.Fatalf("stdin file = %q, %v", got, err)
	}
}

func TestRunForwardsViaIPCWithWaitAndStdinStream(t *testing.T) {
	ep := filepath.Join(t.TempDir(), "s.endpoint")
	if runtime.GOOS != "windows" {
		d, err := os.MkdirTemp("/tmp", "see-cli-ipc-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(d) })
		ep = filepath.Join(d, "s.sock")
	}
	t.Setenv(ipc.EnvEndpoint, ep)

	var srv *ipc.Server
	var gotPayload ipc.OpenPayload
	var err error
	srv, err = ipc.Listen(ep, func(sessionID string, p ipc.OpenPayload) error {
		gotPayload = p
		if sessionID != "" {
			srv.CompleteSession(sessionID, 0)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	dir := t.TempDir()
	aPath := filepath.Join(dir, "a.go")
	bPath := filepath.Join(dir, "b.go")
	_ = os.WriteFile(aPath, []byte("package a\n"), 0o644)
	_ = os.WriteFile(bPath, []byte("package b\n"), 0o644)

	var stderr bytes.Buffer
	if err := runWithIO([]string{"-w", aPath + ":5:2", bPath}, strings.NewReader(""), &stderr); err != nil {
		t.Fatalf("runWithIO multi-target wait: %v", err)
	}
	if !gotPayload.Wait || len(gotPayload.Targets) != 2 || gotPayload.Targets[0].Line != 5 || gotPayload.Targets[0].Col != 2 {
		t.Fatalf("unexpected IPC payload: %+v", gotPayload)
	}

	if err := runWithIO([]string{"-"}, strings.NewReader("streamed-line\n"), &stderr); err != nil {
		t.Fatalf("runWithIO stdin: %v", err)
	}
	if !gotPayload.StdinStreaming || gotPayload.StdinFile == "" {
		t.Fatalf("expected StdinStreaming payload, got %+v", gotPayload)
	}
	t.Cleanup(func() { _ = ipc.CleanupStdinStream(gotPayload.StdinFile) })
	_ = ipc.WaitUntilStdinReadyOrClosed(context.Background(), gotPayload.StdinFile, 0)
	b, err := os.ReadFile(gotPayload.StdinFile)
	if err != nil || string(b) != "streamed-line\n" {
		t.Fatalf("streamed stdin content = %q, err=%v", string(b), err)
	}
}

func testCLIEndpoint(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return filepath.Join(t.TempDir(), "s.endpoint")
	}
	d, err := os.MkdirTemp("/tmp", "see-cli-t-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return filepath.Join(d, "s.sock")
}

func TestNewInstancePropagatesThroughPayloadAndLaunchArgs(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "main.go")
	req := Request{
		NewInstance: true,
		Wait:        true,
		Targets:     []TargetSpec{{Path: f}},
		Path:        f,
	}
	payload := req.toIPCPayload(dir)
	if !payload.NewInstance || !payload.Wait {
		t.Fatalf("toIPCPayload dropped NewInstance/Wait: %+v", payload)
	}
	argv := launchArgs(req, payload)
	if len(argv) != 2 || argv[0] != OpenPayloadArg {
		t.Fatalf("launchArgs = %q, want OpenPayloadArg", argv)
	}
	parsed, ok := OpenRequest(argv, dir)
	if !ok || !parsed.NewInstance || !parsed.Wait || len(parsed.Targets) != 1 || parsed.Targets[0].Path != f {
		t.Fatalf("OpenRequest(launchArgs) = %+v, ok=%v", parsed, ok)
	}
}

func TestWarmWaitReleasesStartupLockImmediately(t *testing.T) {
	ep := testCLIEndpoint(t)
	t.Setenv(ipc.EnvEndpoint, ep)

	waitSessCh := make(chan string, 1)
	otherCh := make(chan ipc.OpenPayload, 1)
	var srv *ipc.Server
	var err error
	srv, err = ipc.Listen(ep, func(sessionID string, p ipc.OpenPayload) error {
		if p.Wait {
			waitSessCh <- sessionID
		} else {
			otherCh <- p
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	dir := t.TempDir()
	f1 := filepath.Join(dir, "first.go")
	f2 := filepath.Join(dir, "second.go")
	_ = os.WriteFile(f1, []byte("package a\n"), 0o644)
	_ = os.WriteFile(f2, []byte("package b\n"), 0o644)

	waitDone := make(chan error, 1)
	go func() {
		var stderr bytes.Buffer
		waitDone <- runWithIO([]string{"--wait", f1}, strings.NewReader(""), &stderr)
	}()

	var sid string
	select {
	case sid = <-waitSessCh:
	case err := <-waitDone:
		t.Fatalf("wait exited before registering session: %v", err)
	}

	// While --wait is still active, a concurrent non-wait invocation must complete
	// without stalling on the 3-second startup lock timeout.
	lockCheckDone := make(chan error, 1)
	go func() {
		var stderr bytes.Buffer
		lockCheckDone <- runWithIO([]string{f2}, strings.NewReader(""), &stderr)
	}()

	gotOther := <-otherCh
	if len(gotOther.Targets) != 1 || gotOther.Targets[0].Path != f2 {
		t.Fatalf("unexpected concurrent payload: %+v", gotOther)
	}
	if err := <-lockCheckDone; err != nil {
		t.Fatalf("concurrent see invocation failed: %v", err)
	}

	// Verify the first --wait is still blocked, then complete it cleanly.
	select {
	case err := <-waitDone:
		t.Fatalf("first --wait exited prematurely: %v", err)
	default:
	}
	srv.CompleteSession(sid, 0)
	if err := <-waitDone; err != nil {
		t.Fatalf("first --wait failed: %v", err)
	}
}

type fakeSpawnedProcess struct {
	done chan error
}

func (p *fakeSpawnedProcess) Wait() error    { return <-p.done }
func (p *fakeSpawnedProcess) Release() error { return nil }

func envValue(env []string, key string) string {
	prefix := key + "="
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			return strings.TrimPrefix(entry, prefix)
		}
	}
	return ""
}

func TestColdStartWaitUsesIPCAndExitsWithoutAppQuit(t *testing.T) {
	ep := testCLIEndpoint(t)
	t.Setenv(ipc.EnvEndpoint, ep)

	oldSpawn := spawnProcess
	t.Cleanup(func() { spawnProcess = oldSpawn })

	dir := t.TempDir()
	f := filepath.Join(dir, "commit.txt")
	_ = os.WriteFile(f, []byte("msg\n"), 0o644)

	var srv *ipc.Server
	var bootArgv []string
	sessCh := make(chan string, 1)
	payloadCh := make(chan ipc.OpenPayload, 1)
	procAlive := &fakeSpawnedProcess{done: make(chan error, 1)}
	t.Cleanup(func() {
		if srv != nil {
			_ = srv.Close()
		}
		procAlive.done <- nil
	})

	spawnProcess = func(argv []string, env []string) (spawnedProcess, error) {
		bootArgv = append([]string(nil), argv...)
		childEP := envValue(env, ipc.EnvEndpoint)
		var err error
		srv, err = ipc.Listen(childEP, func(sessionID string, p ipc.OpenPayload) error {
			payloadCh <- p
			sessCh <- sessionID
			return nil
		})
		if err != nil {
			return nil, err
		}
		return procAlive, nil
	}

	done := make(chan error, 1)
	go func() {
		var stderr bytes.Buffer
		done <- runWithIO([]string{"--wait", f}, strings.NewReader(""), &stderr)
	}()

	gotPayload := <-payloadCh
	sid := <-sessCh
	if !gotPayload.Wait || len(gotPayload.Targets) != 1 || gotPayload.Targets[0].Path != f {
		t.Fatalf("cold-start IPC payload = %+v", gotPayload)
	}
	bootReq, ok := OpenRequest(bootArgv, dir)
	if !ok || !bootReq.Wait || !bootReq.IsEmpty() {
		t.Fatalf("expected empty wait-bootstrap argv, got %q -> %+v (ok=%v)", bootArgv, bootReq, ok)
	}

	// Startup lock must be released once IPC handshake completes.
	lk, err := ipc.AcquireStartupLock(context.Background(), ipc.DefaultLockPath(ep))
	if err != nil {
		t.Fatalf("startup lock still held during cold-start wait: %v", err)
	}
	lk.Unlock()

	// Complete the wait session while the GUI process remains alive (procAlive.done not sent).
	srv.CompleteSession(sid, 0)
	if err := <-done; err != nil {
		t.Fatalf("cold-start --wait returned error: %v", err)
	}
}

func TestIsolatedNewInstanceWaitDoesNotCollideWithPrimary(t *testing.T) {
	primaryEP := testCLIEndpoint(t)
	t.Setenv(ipc.EnvEndpoint, primaryEP)

	primaryHits := 0
	primarySrv, err := ipc.Listen(primaryEP, func(sessionID string, p ipc.OpenPayload) error {
		primaryHits++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer primarySrv.Close()

	oldSpawn := spawnProcess
	t.Cleanup(func() { spawnProcess = oldSpawn })

	dir := t.TempDir()
	f := filepath.Join(dir, "isolated.go")
	_ = os.WriteFile(f, []byte("package iso\n"), 0o644)

	var isoSrv *ipc.Server
	var childEP string
	var bootArgv []string
	sessCh := make(chan string, 1)
	payloadCh := make(chan ipc.OpenPayload, 1)
	procAlive := &fakeSpawnedProcess{done: make(chan error, 1)}
	t.Cleanup(func() {
		if isoSrv != nil {
			_ = isoSrv.Close()
		}
		procAlive.done <- nil
	})

	spawnProcess = func(argv []string, env []string) (spawnedProcess, error) {
		bootArgv = append([]string(nil), argv...)
		childEP = envValue(env, ipc.EnvEndpoint)
		var lerr error
		isoSrv, lerr = ipc.Listen(childEP, func(sessionID string, p ipc.OpenPayload) error {
			payloadCh <- p
			sessCh <- sessionID
			return nil
		})
		if lerr != nil {
			return nil, lerr
		}
		return procAlive, nil
	}

	done := make(chan error, 1)
	go func() {
		var stderr bytes.Buffer
		done <- runWithIO([]string{"-n", "--wait", f}, strings.NewReader(""), &stderr)
	}()

	gotPayload := <-payloadCh
	sid := <-sessCh
	if primaryHits != 0 {
		t.Fatalf("primary IPC server received %d hits for -n launch, want 0", primaryHits)
	}
	if childEP == "" || childEP == primaryEP {
		t.Fatalf("isolated child endpoint = %q, must differ from primary %q", childEP, primaryEP)
	}
	bootReq, ok := OpenRequest(bootArgv, dir)
	if !ok || !bootReq.NewInstance || !bootReq.Wait || !bootReq.IsEmpty() {
		t.Fatalf("unexpected -n bootstrap argv %q -> %+v (ok=%v)", bootArgv, bootReq, ok)
	}
	if !gotPayload.NewInstance || !gotPayload.Wait || len(gotPayload.Targets) != 1 || gotPayload.Targets[0].Path != f {
		t.Fatalf("unexpected isolated IPC payload: %+v", gotPayload)
	}

	isoSrv.CompleteSession(sid, 0)
	if err := <-done; err != nil {
		t.Fatalf("-n --wait returned error: %v", err)
	}
}
