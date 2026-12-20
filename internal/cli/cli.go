// Package cli is See's command line: stat-first target and coordinate
// parsing, validation before IPC/spawn, user-private IPC reuse, --wait session
// tracking, isolated bounded stdin streaming, and launching the app process.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"see/internal/datadir"
	"see/internal/ipc"
	"see/internal/proc"
	"see/internal/safego"
)

// OpenArg is the argument the app process is started with to open a path,
// which tells it apart from a command line invocation.
const OpenArg = "--see-cli-open"

// OpenDiffArg starts the app process showing the diff of the two paths
// after it.
const OpenDiffArg = "--see-cli-open-diff"

// OpenMergeArg starts the app process showing a 3-way merge of
// <ours> <theirs> <base> <result>.
const OpenMergeArg = "--see-cli-open-merge"

// OpenStdinArg starts the app process with the file holding what the
// shell's standard input has, which it reads into an untitled document.
const OpenStdinArg = "--see-cli-stdin"

// OpenPayloadArg carries a JSON-encoded ipc.OpenPayload when multiple
// targets, coordinates, --add, or --merge flags are launched on cold start.
const OpenPayloadArg = "--see-cli-payload"

// RunArg selects CLI mode when a shell launcher starts the executable.
const RunArg = "--see-cli"

// StdinPath is where `see -` used to store stdin; kept for compatibility,
// while active CLI invocations use unique isolated files under datadir StdinDir.
func StdinPath() (string, error) {
	r, err := datadir.Resolve()
	if err != nil {
		return "", err
	}
	if r.Cache == "" {
		return "", fmt.Errorf("cannot locate cache directory")
	}
	return filepath.Join(r.Cache, "stdin"), nil
}

const usage = `Usage: see [options] [target...]
       see file[:line[:col]]       open file at 1-based line and column
       see file(line[,col])        open file at MSVC-style coordinates
       see file#L10C5              open file at GitHub-style fragment
       see file 42 [7]             open file at trailing line and column
       see -a, --add <dir>         add folder to current workspace window
       see --diff <a> <b>          show the diff of two files or directories
       see --merge <o> <t> <b> <r> open 3-way merge conflict editor bound to <r>
       see -                       stream standard input into an untitled buffer
       see -w, --wait              wait until opened targets/merge close
       see -n, --new-instance      start an isolated new app instance
       see --new-window [target]   open in a new window of its own`

var errHelp = fmt.Errorf("help")

// Request is what an invocation asks for: one or more targets, a diff of two
// paths, a 3-way merge, standard input, folder addition, wait, or new window/instance.
type Request struct {
	Diff        [2]string // the two paths compared; [0] == "" when none
	Merge       [4]string // ours, theirs, base, result; [0] == "" when none
	Stdin       bool
	NewWindow   bool
	NewInstance bool
	AddFolder   bool
	Wait        bool
	Path        string       // primary path (first target or stdin stream file)
	RawTargets  []string     // raw target tokens from argv before stat-first resolution
	Targets     []TargetSpec // resolved targets when parsed/expanded
}

// IsEmpty reports whether the request carries no targets, diff, merge, or stdin.
func (r Request) IsEmpty() bool {
	return r.Diff[0] == "" && r.Merge[0] == "" && !r.Stdin && len(r.Targets) == 0 && r.Path == ""
}

func (r Request) toIPCPayload(wd string) ipc.OpenPayload {
	var targets []ipc.Target
	for _, t := range r.Targets {
		targets = append(targets, ipc.Target{
			Path:        t.Path,
			Line:        t.Line,
			Col:         t.Col,
			HasLocation: t.HasLocation,
			Create:      t.Create,
		})
	}
	if len(targets) == 0 && r.Path != "" && !r.Stdin {
		targets = []ipc.Target{{Path: r.Path}}
	}
	return ipc.OpenPayload{
		Targets:        targets,
		Diff:           r.Diff,
		Merge:          r.Merge,
		AddFolder:      r.AddFolder,
		NewWindow:      r.NewWindow,
		NewInstance:    r.NewInstance,
		StdinFile:      map[bool]string{true: r.Path}[r.Stdin],
		StdinStreaming: r.Stdin,
		Wait:           r.Wait,
		WorkingDir:     wd,
	}
}

// parse reads CLI flags and raw positional arguments cleanly.
func parse(args []string) (Request, error) {
	var req Request
	for i := 0; i < len(args); i++ {
		arg := args[i]
		take := func() (string, bool) {
			if i+1 >= len(args) {
				return "", false
			}
			i++
			return args[i], true
		}
		switch {
		case arg == "--":
			for i+1 < len(args) {
				i++
				req.RawTargets = append(req.RawTargets, args[i])
			}
		case arg == "--help" || arg == "-h":
			return req, errHelp
		case arg == "--diff":
			a, oka := take()
			b, okb := take()
			if !oka || !okb {
				return req, fmt.Errorf("usage: see --diff <file-or-dir> <file-or-dir>")
			}
			req.Diff = [2]string{a, b}
		case arg == "--merge":
			var m [4]string
			for k := range m {
				v, ok := take()
				if !ok {
					return req, fmt.Errorf("usage: see --merge <ours> <theirs> <base> <result>")
				}
				m[k] = v
			}
			req.Merge = m
		case arg == "--new-window":
			req.NewWindow = true
		case arg == "--new-instance" || arg == "-n":
			req.NewInstance = true
		case arg == "--add" || arg == "-a":
			req.AddFolder = true
		case arg == "--wait" || arg == "-w":
			req.Wait = true
		case arg == "--stdin":
			req.Stdin = true
		case strings.HasPrefix(arg, "-") && arg != "-":
			return req, fmt.Errorf("unknown flag %s\n%s", arg, usage)
		default:
			req.RawTargets = append(req.RawTargets, arg)
		}
	}
	if len(req.RawTargets) == 1 && req.RawTargets[0] == "-" {
		req.RawTargets = nil
		req.Stdin = true
	} else {
		for _, t := range req.RawTargets {
			if t == "-" {
				return req, fmt.Errorf("usage: see - reads standard input instead of file targets")
			}
		}
	}
	if len(req.RawTargets) == 1 {
		req.Path = req.RawTargets[0]
	}
	switch {
	case req.Diff[0] != "" && (len(req.RawTargets) > 0 || req.Stdin || req.Merge[0] != "" || req.AddFolder):
		return req, fmt.Errorf("usage: see --diff <file-or-dir> <file-or-dir>")
	case req.Merge[0] != "" && (len(req.RawTargets) > 0 || req.Stdin || req.AddFolder):
		return req, fmt.Errorf("usage: see --merge <ours> <theirs> <base> <result>")
	case req.Stdin && (len(req.RawTargets) > 0 || req.AddFolder):
		return req, fmt.Errorf("usage: see - reads standard input instead of file targets")
	}
	return req, nil
}

// Run parses, validates upfront, streams stdin when requested, reuses a running
// See instance via user-private IPC (supporting --wait), or launches a new process.
func Run(args []string, stderr io.Writer) error {
	return runWithIO(args, os.Stdin, stderr)
}

func runWithIO(args []string, stdin io.Reader, stderr io.Writer) error {
	req, err := parse(args)
	if err == errHelp {
		_, err := fmt.Fprintln(stderr, usage)
		return err
	}
	if err != nil {
		return err
	}

	wd, _ := os.Getwd()

	// Upfront validation MUST happen before IPC contact or process spawn (`REQ-CLI-010`, `REQ-CLI-020`).
	switch {
	case req.Diff[0] != "":
		for i, p := range req.Diff {
			if req.Diff[i], err = Openable(p); err != nil {
				return err
			}
		}
	case req.Merge[0] != "":
		for i := 0; i < 3; i++ {
			spec, err := ParseTarget(req.Merge[i], wd)
			if err != nil || spec.Create || spec.IsDir {
				return fmt.Errorf("cannot open merge input %s: expected existing regular file", req.Merge[i])
			}
			req.Merge[i] = spec.Path
		}
		resSpec, err := ParseTarget(req.Merge[3], wd)
		if err != nil || resSpec.IsDir {
			return fmt.Errorf("cannot open merge output %s: invalid result path", req.Merge[3])
		}
		req.Merge[3] = resSpec.Path
	case !req.Stdin:
		targets, err := ResolveTargets(req.RawTargets, wd)
		if err != nil {
			return err
		}
		if req.AddFolder {
			for _, t := range targets {
				if !t.IsDir {
					return fmt.Errorf("cannot add %s: --add expects a folder", t.Path)
				}
			}
		}
		req.Targets = targets
		if len(targets) > 0 {
			req.Path = targets[0].Path
		}
	}

	// Stream stdin via unique per-invocation isolated bounded file (`REQ-CLI-050`).
	var stream *ipc.StdinStream
	var pumpDone chan ipc.StdinPumpResult
	if req.Stdin {
		stream, err = ipc.CreateStdinStream("", ipc.DefaultMaxStdinBytes)
		if err != nil {
			return err
		}
		req.Path = stream.Path
		pumpDone = make(chan ipc.StdinPumpResult, 1)
		safego.Go("cli/stdin-pump", func() {
			pumpDone <- stream.Pump(context.Background(), stdin)
		})
		_ = ipc.WaitUntilStdinReadyOrClosed(context.Background(), stream.Path, 150*time.Millisecond)
	}

	payload := req.toIPCPayload(wd)
	endpoint, _ := ipc.EffectiveEndpoint()

	var lk *ipc.Lock
	unlock := func() {
		if lk != nil {
			lk.Unlock()
			lk = nil
		}
	}
	defer unlock()

	// Try connecting to running instance first unless --new-instance (`REQ-CLI-030`, `REQ-CLI-040`).
	// Scope the startup lock strictly to the dial-and-spawn handshake; never hold it across Wait().
	if !req.NewInstance && endpoint != "" {
		lockPath := ipc.DefaultLockPath(endpoint)
		lockCtx, cancelLock := context.WithTimeout(context.Background(), 3*time.Second)
		lk, _ = ipc.AcquireStartupLock(lockCtx, lockPath)
		cancelLock()

		dialCtx, cancelDial := context.WithTimeout(context.Background(), 2*time.Second)
		sess, openErr := ipc.Open(dialCtx, endpoint, payload)
		cancelDial()
		if openErr == nil {
			unlock()
			return finishWaitSession(sess, stream, pumpDone)
		}
		if errors.Is(openErr, ipc.ErrVersionMismatch) || errors.Is(openErr, ipc.ErrUnauthorized) || (req.Wait && errors.Is(openErr, ipc.ErrHostDisconnected)) {
			unlock()
			return openErr
		}
	}

	// Cold start: determine target IPC endpoint (isolated for -n / --new-instance).
	targetEndpoint := endpoint
	var env []string
	if req.NewInstance {
		if iso, isoErr := ipc.IsolatedEndpoint(); isoErr == nil && iso != "" {
			targetEndpoint = iso
			env = withEnv(os.Environ(), ipc.EnvEndpoint, targetEndpoint)
		} else {
			targetEndpoint = ""
		}
	} else if targetEndpoint != "" {
		env = withEnv(os.Environ(), ipc.EnvEndpoint, targetEndpoint)
	}

	// Unified cold-start --wait over IPC: spawn GUI in wait-bootstrap mode and connect
	// over IPC so closing the awaited tab/window exits with code 0 without full app quit.
	if req.Wait && targetEndpoint != "" {
		bootPayload := ipc.OpenPayload{
			NewInstance: req.NewInstance,
			Wait:        true,
		}
		b, _ := json.Marshal(bootPayload)
		child, startErr := spawnProcess([]string{OpenPayloadArg, string(b)}, env)
		if startErr != nil {
			unlock()
			if stream != nil {
				_ = ipc.CleanupStdinStream(stream.Path)
			}
			return fmt.Errorf("cannot start See: %w", startErr)
		}

		procDone := make(chan error, 1)
		safego.Go("cli/cold-wait-proc", func() {
			procDone <- child.Wait()
		})

		sess, openErr := dialColdStartIPC(targetEndpoint, payload, procDone, 15*time.Second)
		unlock()
		if openErr != nil {
			if stream != nil {
				_ = ipc.SignalStdinCancel(stream.Path)
				_ = ipc.CleanupStdinStream(stream.Path)
			}
			return openErr
		}
		return finishWaitSession(sess, stream, pumpDone)
	}

	// Cold start without --wait (or fallback when no IPC endpoint is available).
	argv := launchArgs(req, payload)
	child, startErr := spawnProcess(argv, env)
	unlock()
	if startErr != nil {
		if stream != nil {
			_ = ipc.CleanupStdinStream(stream.Path)
		}
		return fmt.Errorf("cannot start See: %w", startErr)
	}
	if !req.Wait && pumpDone == nil {
		return child.Release()
	}

	if pumpDone != nil && !req.Wait {
		res := <-pumpDone
		_ = child.Release()
		return res.Err
	}

	waitErr := child.Wait()
	if pumpDone != nil {
		select {
		case res := <-pumpDone:
			if waitErr == nil {
				waitErr = res.Err
			}
		default:
			if stream != nil {
				_ = ipc.SignalStdinCancel(stream.Path)
			}
		}
	}
	return waitErr
}

type spawnedProcess interface {
	Wait() error
	Release() error
}

type execSpawnedProcess struct {
	cmd *exec.Cmd
}

func (p *execSpawnedProcess) Wait() error {
	return p.cmd.Wait()
}

func (p *execSpawnedProcess) Release() error {
	return p.cmd.Process.Release()
}

var spawnProcess = defaultSpawnProcess

func defaultSpawnProcess(argv []string, env []string) (spawnedProcess, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return nil, err
	}
	cmd := proc.Command(exe, argv...)
	if len(env) > 0 {
		cmd.Env = env
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &execSpawnedProcess{cmd: cmd}, nil
}

func withEnv(base []string, key, val string) []string {
	prefix := key + "="
	out := make([]string, 0, len(base)+1)
	replaced := false
	for _, entry := range base {
		if strings.HasPrefix(entry, prefix) {
			if !replaced {
				out = append(out, prefix+val)
				replaced = true
			}
			continue
		}
		out = append(out, entry)
	}
	if !replaced {
		out = append(out, prefix+val)
	}
	return out
}

func dialColdStartIPC(endpoint string, payload ipc.OpenPayload, procDone <-chan error, timeout time.Duration) (*ipc.WaitSession, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		dialCtx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		sess, err := ipc.Open(dialCtx, endpoint, payload)
		cancel()
		if err == nil {
			return sess, nil
		}
		if errors.Is(err, ipc.ErrVersionMismatch) || errors.Is(err, ipc.ErrUnauthorized) {
			return nil, err
		}
		lastErr = err
		if time.Now().After(deadline) {
			if lastErr != nil {
				return nil, fmt.Errorf("timed out connecting to See IPC host: %w", lastErr)
			}
			return nil, fmt.Errorf("timed out connecting to See IPC host")
		}
		select {
		case perr := <-procDone:
			if perr != nil {
				return nil, perr
			}
			return nil, ipc.ErrHostDisconnected
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func finishWaitSession(sess *ipc.WaitSession, stream *ipc.StdinStream, pumpDone <-chan ipc.StdinPumpResult) error {
	var code int
	var waitErr error
	if sess != nil {
		code, waitErr = sess.Wait(context.Background())
	}
	if pumpDone != nil {
		if sess != nil && stream != nil {
			select {
			case <-pumpDone:
			default:
				_ = ipc.SignalStdinCancel(stream.Path)
			}
		} else {
			<-pumpDone
		}
	}
	if waitErr != nil {
		return waitErr
	}
	if code != 0 {
		return fmt.Errorf("wait exited with status %d", code)
	}
	return nil
}

func launchArgs(req Request, payload ipc.OpenPayload) []string {
	if req.Diff[0] != "" && !req.Wait && !req.NewInstance {
		argv := []string{OpenDiffArg}
		if req.NewWindow {
			argv = append(argv, "--new-window")
		}
		return append(argv, req.Diff[0], req.Diff[1])
	}
	if req.Stdin && !req.Wait && !req.NewInstance {
		return handoffArgs(req, OpenStdinArg, req.Path)
	}
	if len(req.Targets) == 1 && !req.Targets[0].HasLocation && !req.Targets[0].Create && !req.AddFolder && !req.Wait && !req.NewInstance && req.Merge[0] == "" {
		return handoffArgs(req, OpenArg, req.Targets[0].Path)
	}
	b, _ := json.Marshal(payload)
	return []string{OpenPayloadArg, string(b)}
}

// handoffArgs is the argument list the app process is started with for
// simple single-path handoffs.
func handoffArgs(req Request, marker, path string) []string {
	argv := []string{marker}
	if req.NewWindow {
		argv = append(argv, "--new-window")
	}
	return append(argv, path)
}

// writeStdin puts what the pipe holds at path, atomically; kept for helper tests.
func writeStdin(path string, r io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("cannot read stdin: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".stdin-")
	if err != nil {
		return fmt.Errorf("cannot read stdin: %w", err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := io.Copy(tmp, r); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("cannot read stdin: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("cannot read stdin: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("cannot read stdin: %w", err)
	}
	return nil
}

// Openable resolves a path the command line names, which must be a file or
// a folder that exists.
func Openable(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("cannot open %s: %w", path, err)
	}
	if !fi.IsDir() && !fi.Mode().IsRegular() {
		return "", fmt.Errorf("cannot open %s: expected a file or folder", path)
	}
	return abs, nil
}

// Invocation extracts the shell command's arguments, if this is a CLI launch.
func Invocation(arg0 string, args []string) ([]string, bool) {
	if len(args) != 0 {
		switch args[0] {
		case RunArg:
			return args[1:], true
		case OpenArg, OpenDiffArg, OpenStdinArg, OpenMergeArg, OpenPayloadArg:
			return nil, false
		}
	}
	command := filepath.Base(arg0) == "see"
	if command && runtime.GOOS == "linux" && len(args) == 0 && filepath.IsAbs(arg0) {
		info, err := os.Lstat(arg0)
		command = err == nil && info.Mode()&os.ModeSymlink != 0
	}
	return args, command
}

// OpenPath is the primary path an app process is asked to open by its arguments.
func OpenPath(args []string, wd string) (string, bool) {
	req, ok := OpenRequest(args, wd)
	if !ok {
		return "", false
	}
	if req.Path != "" {
		return req.Path, true
	}
	if req.Diff[0] != "" {
		return req.Diff[0], true
	}
	if len(req.Targets) > 0 {
		return req.Targets[0].Path, true
	}
	return "", false
}

func resolve(path, wd string) (string, bool) {
	if path == "" {
		return "", false
	}
	abs, err := resolvePath(path, wd)
	if err != nil {
		return "", false
	}
	return abs, true
}

// OpenRequest reads what the app process is asked to do by the handoff arguments
// it was started with (including serialized payloads, multi-targets, merge, diff, or bare paths).
func OpenRequest(args []string, wd string) (Request, bool) {
	var req Request
	switch {
	case len(args) > 1 && args[0] == OpenPayloadArg:
		var p ipc.OpenPayload
		if err := json.Unmarshal([]byte(args[1]), &p); err != nil {
			return req, false
		}
		return FromIPCPayload(p, wd), true
	case len(args) > 1 && args[0] == OpenDiffArg:
		var diff []string
		for _, arg := range args[1:] {
			switch {
			case arg == "--new-window":
				req.NewWindow = true
			case !strings.HasPrefix(arg, "-"):
				diff = append(diff, arg)
			}
		}
		if len(diff) != 2 {
			return req, false
		}
		for i := range diff {
			p, ok := resolve(diff[i], wd)
			if !ok {
				return req, false
			}
			req.Diff[i] = p
		}
	case len(args) > 1 && args[0] == OpenMergeArg:
		var merge []string
		for _, arg := range args[1:] {
			switch {
			case arg == "--new-window":
				req.NewWindow = true
			case !strings.HasPrefix(arg, "-"):
				merge = append(merge, arg)
			}
		}
		if len(merge) != 4 {
			return req, false
		}
		for i := range merge {
			p, ok := resolve(merge[i], wd)
			if !ok {
				return req, false
			}
			req.Merge[i] = p
		}
	case len(args) > 1 && (args[0] == OpenArg || args[0] == OpenStdinArg):
		stdin := args[0] == OpenStdinArg
		for _, arg := range args[1:] {
			switch {
			case arg == "--new-window":
				req.NewWindow = true
			case arg == "--add" || arg == "-a":
				req.AddFolder = true
			case arg == "--wait" || arg == "-w":
				req.Wait = true
			case !strings.HasPrefix(arg, "-"):
				req.Path = arg
			}
		}
		path, ok := resolve(req.Path, wd)
		if !ok {
			return req, false
		}
		req.Path, req.Stdin = path, stdin
	default:
		var positional []string
		for _, arg := range args {
			switch {
			case arg == "--new-window":
				req.NewWindow = true
			case !strings.HasPrefix(arg, "-"):
				positional = append(positional, arg)
			}
		}
		if len(positional) != 1 {
			return req, false
		}
		path, ok := resolve(positional[0], wd)
		if !ok {
			return req, false
		}
		req.Path = path
	}
	return req, true
}

// FromIPCPayload converts an IPC payload back into a CLI Request in the host process.
func FromIPCPayload(p ipc.OpenPayload, wd string) Request {
	if wd == "" {
		wd = p.WorkingDir
	}
	req := Request{
		Diff:        p.Diff,
		Merge:       p.Merge,
		AddFolder:   p.AddFolder,
		NewWindow:   p.NewWindow,
		NewInstance: p.NewInstance,
		Wait:        p.Wait,
		Stdin:       p.StdinFile != "" || p.StdinStreaming,
	}
	if p.StdinFile != "" {
		if abs, ok := resolve(p.StdinFile, wd); ok {
			req.Path = abs
		} else {
			req.Path = p.StdinFile
		}
	}
	for _, t := range p.Targets {
		abs, ok := resolve(t.Path, wd)
		if !ok {
			abs = t.Path
		}
		req.Targets = append(req.Targets, TargetSpec{
			Path:        abs,
			Line:        t.Line,
			Col:         t.Col,
			HasLocation: t.HasLocation,
			Create:      t.Create,
		})
	}
	if len(req.Targets) > 0 && req.Path == "" {
		req.Path = req.Targets[0].Path
	}
	return req
}

// Split is the folder to open for path, and the file in it to show, ""
// when path is a folder itself or is not there.
func Split(path string) (dir, file string) {
	if fi, err := os.Stat(path); err == nil && !fi.IsDir() {
		return filepath.Dir(path), path
	}
	if _, err := os.Stat(path); err != nil {
		return filepath.Dir(path), path
	}
	return path, ""
}
