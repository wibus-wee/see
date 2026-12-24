package ops

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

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
