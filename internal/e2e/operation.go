package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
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
	Driver    Driver
	Processes *ProcessSupervisor
	Video     *VideoRecorder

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
	Driver    Driver
	Recorder  *Recorder
	Processes *ProcessSupervisor
	Video     *VideoRecorder
	// OperationTimeout bounds each operation's transport work. Zero leaves the
	// caller's context in control.
	OperationTimeout time.Duration

	mu sync.Mutex
}

// NewRunner returns a Runner whose operation transport cannot hang forever.
func NewRunner(driver Driver, recorder *Recorder) *Runner {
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

// WindowsOp lists the live application's windows.
type WindowsOp struct{}

func (WindowsOp) Name() string { return "mygo.windows" }

type WindowsResult struct {
	Windows []Window `json:"windows"`
}

func (WindowsOp) Run(ctx context.Context, c *OperationContext) (WindowsResult, error) {
	windows, err := c.Driver.Windows(ctx)
	return WindowsResult{Windows: windows}, err
}

// TreeOp reads one window's accessibility tree. The full tree is evidence,
// not a compact result: it is stored as JSON and the trace records a summary.
type TreeOp struct {
	Window int `json:"window,omitempty"`
}

func (TreeOp) Name() string { return "mygo.tree" }

type TreeResult struct {
	Tree     Tree        `json:"tree"`
	Artifact ArtifactRef `json:"artifact"`
}

type TreeSummary struct {
	Window        int         `json:"window"`
	Focus         string      `json:"focus,omitempty"`
	NodeCount     int         `json:"nodeCount"`
	Announcements []string    `json:"announcements,omitempty"`
	Artifact      ArtifactRef `json:"artifact"`
}

func (r TreeResult) TraceResult() any {
	return TreeSummary{
		Window:        r.Tree.Window,
		Focus:         r.Tree.Focus,
		NodeCount:     len(r.Tree.Nodes),
		Announcements: r.Tree.Announcements,
		Artifact:      r.Artifact,
	}
}

func (op TreeOp) Run(ctx context.Context, c *OperationContext) (TreeResult, error) {
	tree, err := c.Driver.Tree(ctx, op.Window)
	if err != nil {
		return TreeResult{}, err
	}
	data, err := json.MarshalIndent(tree, "", "  ")
	if err != nil {
		return TreeResult{}, err
	}
	ref, err := c.WriteArtifact("tree", "json", "application/json", data)
	if err != nil {
		return TreeResult{}, err
	}
	return TreeResult{Tree: tree, Artifact: ref}, nil
}

// IdleOp waits until the window has no frames pending.
type IdleOp struct {
	Window    int `json:"window,omitempty"`
	TimeoutMS int `json:"timeoutMS,omitempty"`
}

func (IdleOp) Name() string { return "mygo.idle" }

type IdleResult struct {
	Settled bool `json:"settled"`
}

func (op IdleOp) Run(ctx context.Context, c *OperationContext) (IdleResult, error) {
	if op.TimeoutMS < 0 {
		return IdleResult{}, errors.New("idle timeout is negative")
	}
	if err := c.Driver.Idle(ctx, op.Window, time.Duration(op.TimeoutMS)*time.Millisecond); err != nil {
		return IdleResult{}, err
	}
	return IdleResult{Settled: true}, nil
}

// CaptureOp captures one window. The PNG is written as an artifact; the
// direct result is metadata, never pixel bytes.
type CaptureOp struct {
	Window int    `json:"window,omitempty"`
	Label  string `json:"label,omitempty"`
}

func (CaptureOp) Name() string { return "mygo.capture" }

type CaptureResult struct {
	Width    int         `json:"width"`
	Height   int         `json:"height"`
	Artifact ArtifactRef `json:"artifact"`
}

func (op CaptureOp) Run(ctx context.Context, c *OperationContext) (CaptureResult, error) {
	image, err := c.Driver.Capture(ctx, op.Window)
	if err != nil {
		return CaptureResult{}, err
	}
	label := op.Label
	if label == "" {
		label = "capture"
	}
	ref, err := c.WriteArtifact(label, "png", "image/png", image.PNG)
	if err != nil {
		return CaptureResult{}, err
	}
	return CaptureResult{Width: image.Width, Height: image.Height, Artifact: ref}, nil
}

// ActOp performs one assistive-technology action on an element selected by ID
// or by the app's stable key.
type ActOp struct {
	Window int    `json:"window,omitempty"`
	ID     string `json:"id,omitempty"`
	Key    any    `json:"key,omitempty"`
	Action string `json:"action"`
	Text   string `json:"text,omitempty"`
	From   int    `json:"from,omitempty"`
	To     int    `json:"to,omitempty"`
}

func (ActOp) Name() string { return "mygo.act" }

type DoneResult struct {
	Done bool `json:"done"`
}

func (op ActOp) Run(ctx context.Context, c *OperationContext) (DoneResult, error) {
	if (op.ID == "") == (op.Key == nil) {
		return DoneResult{}, errors.New("act needs exactly one of id or key")
	}
	if op.Action == "" {
		return DoneResult{}, errors.New("act needs an action")
	}
	err := c.Driver.Act(ctx, ActRequest{
		Window: op.Window,
		ID:     op.ID,
		Key:    op.Key,
		Action: op.Action,
		Text:   op.Text,
		From:   op.From,
		To:     op.To,
	})
	if err != nil {
		return DoneResult{}, err
	}
	return DoneResult{Done: true}, nil
}

// InputOp injects a deterministic sequence of raw input events.
type InputOp struct {
	Window int          `json:"window,omitempty"`
	Events []InputEvent `json:"events"`
}

func (InputOp) Name() string { return "mygo.input" }

type InputResult struct {
	Events int `json:"events"`
}

func (op InputOp) Run(ctx context.Context, c *OperationContext) (InputResult, error) {
	if len(op.Events) == 0 {
		return InputResult{}, errors.New("input needs at least one event")
	}
	if err := c.Driver.Input(ctx, op.Window, op.Events); err != nil {
		return InputResult{}, err
	}
	return InputResult{Events: len(op.Events)}, nil
}

// MenuOp chooses one item by its menu path.
type MenuOp struct {
	Window int      `json:"window,omitempty"`
	Path   []string `json:"path"`
}

func (MenuOp) Name() string { return "mygo.menu" }

func (op MenuOp) Run(ctx context.Context, c *OperationContext) (DoneResult, error) {
	if len(op.Path) == 0 {
		return DoneResult{}, errors.New("menu needs a path")
	}
	if err := c.Driver.Menu(ctx, op.Window, op.Path); err != nil {
		return DoneResult{}, err
	}
	return DoneResult{Done: true}, nil
}
