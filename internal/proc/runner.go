package proc

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"see/internal/safego"
	"see/internal/uiguard"
)

const (
	// DefaultMaxOutputBytes caps combined stdout+stderr for bounded subprocesses.
	DefaultMaxOutputBytes int64 = 4 << 20
	// DefaultPipeGrace bounds how long a detached grandchild can hold stdio after main exits.
	DefaultPipeGrace = 200 * time.Millisecond
)

var (
	// ErrOutputLimitExceeded reports that subprocess stdout+stderr exceeded MaxOutput.
	ErrOutputLimitExceeded = errors.New("process output exceeded limit")
	// ErrPipeGraceExpired reports that stdio pipes remained open after main exit.
	ErrPipeGraceExpired = errors.New("grandchild held stdio past grace window")
)

// RunSpec configures bounded, process-group-isolated subprocess execution (`REQ-RUN-070`).
type RunSpec struct {
	Executable string
	Args       []string
	Dir        string
	Env        []string
	Stdin      io.Reader // nil defaults cleanly to os.DevNull
	Timeout    time.Duration
	PipeGrace  time.Duration // 0 uses DefaultPipeGrace; <0 disables post-exit grace deadline
	MaxOutput  int64         // 0 uses DefaultMaxOutputBytes
	DenyRoots  []string
}

// RunResult captures bounded execution outputs and lifecycle flags.
type RunResult struct {
	Stdout           []byte
	Stderr           []byte
	ExitCode         int
	OutputTruncated  bool
	PipeGraceExpired bool
}

type boundedWriter struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	shared  *atomic.Int64
	limit   int64
	hit     *atomic.Bool
	onLimit func()
}

func (w *boundedWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	cur := w.shared.Add(int64(len(p)))
	if cur > w.limit {
		remain := int(w.limit - (cur - int64(len(p))))
		if remain > 0 {
			w.mu.Lock()
			w.buf.Write(p[:remain])
			w.mu.Unlock()
		}
		if w.hit.CompareAndSwap(false, true) && w.onLimit != nil {
			w.onLimit()
		}
		return len(p), nil
	}
	w.mu.Lock()
	w.buf.Write(p)
	w.mu.Unlock()
	return len(p), nil
}

func (w *boundedWriter) Bytes() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slicesCloneBytes(w.buf.Bytes())
}

func slicesCloneBytes(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	cp := make([]byte, len(b))
	copy(cp, b)
	return cp
}

// RunBounded executes spec.Executable in an isolated process group/job object
// with Policy A executable validation, empty stdin by default, ETXTBSY retry,
// combined output byte cap, 200ms grandchild pipe grace, and PID-reap guard.
func RunBounded(ctx context.Context, spec RunSpec) (RunResult, error) {
	if err := uiguard.CheckNonBlocking("proc.RunBounded"); err != nil {
		return RunResult{}, err
	}
	exe := spec.Executable
	if !filepath.IsAbs(exe) {
		found, err := exec.LookPath(exe)
		if err != nil {
			return RunResult{}, err
		}
		exe = found
	}
	roots := append([]string(nil), spec.DenyRoots...)
	if spec.Dir != "" && len(roots) == 0 {
		roots = []string{spec.Dir}
	}
	if err := ValidateExecutableRoots(roots, exe); err != nil {
		return RunResult{}, err
	}

	if spec.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, spec.Timeout)
		defer cancel()
	}

	maxOut := spec.MaxOutput
	if maxOut <= 0 {
		maxOut = DefaultMaxOutputBytes
	}
	pipeGrace := spec.PipeGrace
	if pipeGrace == 0 {
		pipeGrace = DefaultPipeGrace
	}

	var devNull *os.File
	stdin := spec.Stdin
	if stdin == nil {
		var err error
		devNull, err = os.Open(os.DevNull)
		if err == nil {
			stdin = devNull
			defer devNull.Close()
		}
	}

	outR, outW, err := os.Pipe()
	if err != nil {
		return RunResult{}, err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		_ = outR.Close()
		_ = outW.Close()
		return RunResult{}, err
	}
	defer func() {
		_ = outR.Close()
		_ = errR.Close()
	}()

	cmd := exec.Command(exe, spec.Args...)
	cmd.Dir = spec.Dir
	cmd.Env = spec.Env
	cmd.Stdin = stdin
	cmd.Stdout = outW
	cmd.Stderr = errW
	cleanupHandle := setupIsolation(cmd)
	defer cleanupHandle()

	if err := startWithETXTBSYRetry(ctx, cmd); err != nil {
		_ = outR.Close()
		_ = outW.Close()
		_ = errR.Close()
		_ = errW.Close()
		return RunResult{}, err
	}
	_ = outW.Close()
	_ = errW.Close()

	var (
		sharedBytes atomic.Int64
		limitHit    atomic.Bool
		reapMu      sync.Mutex
		reaped      atomic.Bool
		killed      bool
		overflowCh  = make(chan struct{})
	)

	killGroupSafe := func(forceAfterReap bool) {
		reapMu.Lock()
		if !killed && (!reaped.Load() || forceAfterReap) {
			killed = true
			_ = terminateIsolatedProcessTree(cmd)
		}
		reapMu.Unlock()
	}

	outBuf := &boundedWriter{
		shared: &sharedBytes, limit: maxOut, hit: &limitHit,
		onLimit: func() {
			close(overflowCh)
			killGroupSafe(false)
		},
	}
	errBuf := &boundedWriter{
		shared: &sharedBytes, limit: maxOut, hit: &limitHit,
		onLimit: func() {
			close(overflowCh)
			killGroupSafe(false)
		},
	}

	var pipeWG sync.WaitGroup
	pipeWG.Add(2)
	safego.Go("proc/stdout", func() {
		defer pipeWG.Done()
		_, _ = io.Copy(outBuf, outR)
	})
	safego.Go("proc/stderr", func() {
		defer pipeWG.Done()
		_, _ = io.Copy(errBuf, errR)
	})
	pipesDone := make(chan struct{})
	safego.Go("proc/pipes-done", func() {
		pipeWG.Wait()
		close(pipesDone)
	})

	waitCh := make(chan error, 1)
	safego.Go("proc/wait", func() {
		werr := cmd.Wait()
		reapMu.Lock()
		reaped.Store(true)
		reapMu.Unlock()
		waitCh <- werr
	})

	var (
		waitErr          error
		waitDone         bool
		pipeGraceExpired bool
		graceTimer       *time.Timer
		graceC           <-chan time.Time
	)

	for !waitDone {
		select {
		case waitErr = <-waitCh:
			waitDone = true
		case <-ctx.Done():
			killGroupSafe(false)
			waitErr = <-waitCh
			waitDone = true
		case <-overflowCh:
			killGroupSafe(false)
			waitErr = <-waitCh
			waitDone = true
		}
	}

	// Main process has exited. Give surviving grandchildren inheriting stdio up to PipeGrace to close.
	select {
	case <-pipesDone:
	default:
		if ctx.Err() != nil || limitHit.Load() {
			killGroupSafe(true)
			_ = outR.Close()
			_ = errR.Close()
			<-pipesDone
		} else if pipeGrace > 0 {
			graceTimer = time.NewTimer(pipeGrace)
			graceC = graceTimer.C
			select {
			case <-pipesDone:
				graceTimer.Stop()
			case <-ctx.Done():
				graceTimer.Stop()
				killGroupSafe(true)
				_ = outR.Close()
				_ = errR.Close()
				<-pipesDone
			case <-overflowCh:
				graceTimer.Stop()
				killGroupSafe(true)
				_ = outR.Close()
				_ = errR.Close()
				<-pipesDone
			case <-graceC:
				pipeGraceExpired = true
				// Only kill process group if stdio pipes are genuinely still held open.
				killGroupSafe(true)
				_ = outR.Close()
				_ = errR.Close()
				<-pipesDone
			}
		} else {
			<-pipesDone
		}
	}

	res := RunResult{
		Stdout:           outBuf.Bytes(),
		Stderr:           errBuf.Bytes(),
		OutputTruncated:  limitHit.Load(),
		PipeGraceExpired: pipeGraceExpired,
	}
	if cmd.ProcessState != nil {
		res.ExitCode = cmd.ProcessState.ExitCode()
	}

	switch {
	case limitHit.Load():
		return res, ErrOutputLimitExceeded
	case ctx.Err() != nil:
		return res, ctx.Err()
	case pipeGraceExpired:
		if waitErr != nil {
			return res, waitErr
		}
		return res, ErrPipeGraceExpired
	case waitErr != nil:
		return res, waitErr
	}
	return res, nil
}

func startWithETXTBSYRetry(ctx context.Context, cmd *exec.Cmd) error {
	backoff := 5 * time.Millisecond
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := cmd.Start()
		if err == nil || !errors.Is(err, syscall.ETXTBSY) || attempt >= 5 {
			return err
		}
		t := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
		backoff *= 2
	}
}
