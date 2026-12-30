package lsp

import (
	"context"
	"errors"
	"time"

	"see/internal/operr"
)

// ErrExitedBeforeReady marks a Start failure caused by the server process
// exiting on its own before LSP initialization completed.
var ErrExitedBeforeReady = errors.New("language server exited before initialize")

const startupNaturalExitWait = 250 * time.Millisecond

type startupExitError struct {
	err error
}

func (e *startupExitError) Error() string        { return e.err.Error() }
func (e *startupExitError) Unwrap() error        { return e.err }
func (e *startupExitError) Is(target error) bool { return target == ErrExitedBeforeReady }

// isProtocolOrContextInitError reports whether an initialize failure came from
// context cancellation/timeout or a protocol/RPC rejection rather than the
// child process terminating early.
func isProtocolOrContextInitError(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return true
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var rpcErr *Error
	if errors.As(err, &rpcErr) {
		return true
	}
	var oe *operr.Error
	if errors.As(err, &oe) {
		switch oe.Kind {
		case operr.InvalidInput, operr.Unsupported, operr.Cancelled, operr.Timeout, operr.RateLimited, operr.PermissionDenied, operr.NotFound:
			return true
		}
	}
	return false
}

// waitNaturalExit gives the monitor goroutine a brief window to reap a child
// that closed stdio while exiting before Start escalates to Kill.
func waitNaturalExit(ctx context.Context, exited <-chan struct{}) {
	timer := time.NewTimer(startupNaturalExitWait)
	defer timer.Stop()
	select {
	case <-exited:
	case <-ctx.Done():
	case <-timer.C:
	}
}

// reapOnConnClosed finishes waiting for a child whose protocol stream closed.
// During startup initialization (allowWait), it allows a brief window for the
// child's natural exit before killing so startup can distinguish self-exiting
// shims/wrappers (including those that print non-LSP text to stdout or crash
// mid-frame) from live processes aborted by Start. Once initialized, a broken
// stream kills immediately as before.
func reapOnConnClosed(allowWait bool, waited <-chan error, abort <-chan struct{}, killSafe func()) (error, bool) {
	if !allowWait {
		killSafe()
		return <-waited, false
	}
	timer := time.NewTimer(startupNaturalExitWait)
	select {
	case err := <-waited:
		timer.Stop()
		return err, true
	case <-timer.C:
		killSafe()
		return <-waited, false
	case <-abort:
		timer.Stop()
		killSafe()
		return <-waited, false
	}
}
