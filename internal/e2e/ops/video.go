package ops

import (
	"context"
	"errors"
)

type VideoStartOp VideoSpec

func (VideoStartOp) Name() string { return "see.video.start" }

func (op VideoStartOp) Run(ctx context.Context, c *OperationContext) (VideoStartResult, error) {
	if c.Video == nil {
		return VideoStartResult{}, errors.New("e2e: operation needs a video recorder")
	}
	return c.Video.Start(VideoSpec(op))
}

// VideoStopOp stops run-level capture and encodes the MP4 artifact.
type VideoStopOp struct{}

func (VideoStopOp) Name() string { return "see.video.stop" }

func (op VideoStopOp) Run(ctx context.Context, c *OperationContext) (VideoResult, error) {
	if c.Video == nil {
		return VideoResult{}, errors.New("e2e: operation needs a video recorder")
	}
	return c.Video.Stop(ctx)
}
