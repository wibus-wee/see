package ops

import (
	"context"
	"errors"
	"see/internal/e2e/process"
)

func operationProcesses(c *OperationContext) (*ProcessSupervisor, error) {
	if c.Processes == nil {
		return nil, errors.New("e2e: operation needs a process supervisor")
	}
	return c.Processes, nil
}

func resetOperationDriver(c *OperationContext) {
	if driver, ok := c.Driver.(interface{ Reset() }); ok {
		driver.Reset()
	}
}

// LaunchOp starts a named application process with an isolated home by
// default. The operation returns after its automation socket accepts a
// connection, not merely after fork/exec.
type LaunchOp process.ProcessSpec

func (LaunchOp) Name() string { return "see.launch" }

func (op LaunchOp) TraceParams() any {
	spec := process.CopySpec(process.ProcessSpec(op))
	for key := range spec.Env {
		spec.Env[key] = "[redacted]"
	}
	return spec
}

func (op LaunchOp) Run(ctx context.Context, c *OperationContext) (LaunchResult, error) {
	processes, err := operationProcesses(c)
	if err != nil {
		return LaunchResult{}, err
	}
	result, err := processes.Launch(ctx, ProcessSpec(op))
	if err == nil {
		resetOperationDriver(c)
	}
	return result, err
}

// KillOp force-kills one active named process generation. It is a crash
// boundary, not a graceful quit operation.
type KillOp struct {
	ProcessName string `json:"name"`
}

func (KillOp) Name() string { return "see.kill" }

func (op KillOp) Run(ctx context.Context, c *OperationContext) (KillResult, error) {
	processes, err := operationProcesses(c)
	if err != nil {
		return KillResult{}, err
	}
	result, err := processes.Kill(ctx, op.ProcessName)
	if err == nil {
		resetOperationDriver(c)
	}
	return result, err
}

// RelaunchOp starts the recorded launch spec of a process whose active
// generation has ended. The next driver use reconnects to its socket.
type RelaunchOp struct {
	ProcessName string `json:"name"`
}

func (RelaunchOp) Name() string { return "see.relaunch" }

func (op RelaunchOp) Run(ctx context.Context, c *OperationContext) (RelaunchResult, error) {
	processes, err := operationProcesses(c)
	if err != nil {
		return RelaunchResult{}, err
	}
	result, err := processes.Relaunch(ctx, op.ProcessName)
	if err == nil {
		resetOperationDriver(c)
	}
	return result, err
}
