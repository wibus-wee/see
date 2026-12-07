package e2e

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"see/internal/e2e/automation"
	"see/internal/e2e/process"
	"see/internal/e2e/video"
)

// Operation is one typed deterministic operation. R is the direct result the
// caller receives; Runner records either that result or its compact
// TraceResult form when the result type provides one. An operation whose
// params can contain secrets must provide TraceParams and redact them there.
type Operation[R any] interface {
	Name() string
	Run(ctx context.Context, c *OperationContext) (R, error)
}

// OperationContext is the operation's execution environment. Operations see
// driver capabilities, process lifecycle ownership, and artifact publication,
// not trace formatting or run-directory details.
type OperationContext struct {
	Driver    automation.Driver
	Processes *process.ProcessSupervisor
	Video     *video.VideoRecorder

	recorder  *Recorder
	seq       int
	artifacts []ArtifactRef
}

// WriteArtifact stores evidence bytes inside the run directory and links them
// to the current operation's finish record.
func (c *OperationContext) WriteArtifact(label, extension, mediaType string, data []byte) (ArtifactRef, error) {
	ref, err := c.recorder.writeArtifact(c.seq, label, extension, mediaType, data)
	if err == nil {
		c.artifacts = append(c.artifacts, ref)
	}
	return ref, err
}

// Runner executes operations in a strict sequence. Concurrent Do calls are
// serialized so the trace's sequence numbers are a total order rather than a
// data race artifact.
type Runner struct {
	Driver    automation.Driver
	Recorder  *Recorder
	Processes *process.ProcessSupervisor
	Video     *video.VideoRecorder
	// OperationTimeout bounds each operation's transport work. Zero leaves the
	// caller's context in control.
	OperationTimeout time.Duration

	mu sync.Mutex
}

// NewRunner returns a Runner whose operation transport cannot hang forever.
func NewRunner(driver automation.Driver, recorder *Recorder) *Runner {
	return &Runner{Driver: driver, Recorder: recorder, OperationTimeout: 30 * time.Second}
}

type traceParamsProvider interface {
	TraceParams() any
}

type traceResultProvider interface {
	TraceResult() any
}

type operationTimeoutProvider interface {
	OperationTimeout() time.Duration
}

// Do executes one operation and records start, finish, direct result or
// error, duration, and artifact references. Evidence-loss errors are joined
// with the operation error rather than hidden behind it.
func Do[R any](ctx context.Context, r *Runner, op Operation[R]) (R, error) {
	var zero R
	if r == nil || r.Driver == nil || r.Recorder == nil {
		return zero, errors.New("e2e: runner needs a driver and recorder")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	params := any(op)
	if redacted, ok := any(op).(traceParamsProvider); ok {
		params = redacted.TraceParams()
	}
	seq, err := r.Recorder.startOperation(op.Name(), params)
	if err != nil {
		return zero, err
	}
	start := time.Now()

	opCtx := ctx
	cancel := func() {}
	timeout := r.OperationTimeout
	if custom, ok := any(op).(operationTimeoutProvider); ok {
		timeout = custom.OperationTimeout()
	}
	if timeout > 0 {
		opCtx, cancel = context.WithTimeout(ctx, timeout)
	}
	oc := &OperationContext{Driver: r.Driver, Processes: r.Processes, Video: r.Video, recorder: r.Recorder, seq: seq}
	result, runErr := op.Run(opCtx, oc)
	cancel()

	traceResult := any(result)
	if compact, ok := any(result).(traceResultProvider); ok {
		traceResult = compact.TraceResult()
	}
	if recErr := r.Recorder.finishOperation(seq, op.Name(), traceResult, oc.artifacts, time.Since(start), runErr); recErr != nil {
		recordErr := fmt.Errorf("record %s: %w", op.Name(), recErr)
		if runErr == nil {
			runErr = recordErr
		} else {
			runErr = errors.Join(runErr, recordErr)
		}
	}
	if r.Video != nil {
		r.Video.NoteOperation()
	}
	if runErr != nil {
		return zero, runErr
	}
	return result, nil
}
