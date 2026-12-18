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
