// Package operr classifies operation failures without rendering external messages.
package operr

import (
	"context"
	"errors"
	"io/fs"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type Kind string
type Status string
type Finality string

const (
	Unexpected       Kind     = "unexpected"
	Unsupported      Kind     = "unsupported"
	InvalidInput     Kind     = "invalid-input"
	NotFound         Kind     = "not-found"
	PermissionDenied Kind     = "permission-denied"
	Conflict         Kind     = "conflict"
	OutOfRange       Kind     = "out-of-range"
	RateLimited      Kind     = "rate-limited"
	ContentMismatch  Kind     = "content-mismatch"
	Timeout          Kind     = "timeout"
	Cancelled        Kind     = "cancelled"
	Temporary        Status   = "temporary"
	Permanent        Status   = "permanent"
	Persistent       Status   = "persistent"
	NoEffect         Finality = "no-effect"
	Uncertain        Finality = "uncertain"
)

type Error struct {
	Kind      Kind
	Status    Status
	Finality  Finality
	Operation string
	Attempt   int
	Duration  time.Duration
	Trace     []uintptr
	cause     error
}

func (e *Error) Error() string { return string(e.Kind) + " (" + string(e.Status) + ")" }
func (e *Error) Unwrap() error { return e.cause }

// FormatTrace formats captured stack frames for diagnostic logs.
func (e *Error) FormatTrace() string {
	if e == nil || len(e.Trace) == 0 {
		return ""
	}
	frames := runtime.CallersFrames(e.Trace)
	var out []string
	for {
		frame, more := frames.Next()
		if frame.Function != "" || frame.File != "" {
			var fb strings.Builder
			if frame.Function != "" {
				fb.WriteString(frame.Function)
			} else {
				fb.WriteString("unknown")
			}
			if frame.File != "" {
				fb.WriteString(" (")
				fb.WriteString(filepath.Base(frame.File))
				if frame.Line > 0 {
					fb.WriteByte(':')
					fb.WriteString(strconv.Itoa(frame.Line))
				}
				fb.WriteByte(')')
			}
			out = append(out, fb.String())
		}
		if !more {
			break
		}
	}
	return strings.Join(out, "; ")
}

// DiagnosticString renders structured diagnostic metadata for output logs
// without including untrusted cause messages.
func (e *Error) DiagnosticString() string {
	if e == nil {
		return ""
	}
	var b strings.Builder
	if e.Operation != "" {
		b.WriteString(e.Operation)
		b.WriteString(": ")
	}
	b.WriteString(string(e.Kind))
	if e.Status != "" {
		b.WriteString(" (")
		b.WriteString(string(e.Status))
		b.WriteByte(')')
	}
	if e.Finality != "" {
		b.WriteString(" finality=")
		b.WriteString(string(e.Finality))
	}
	if e.Attempt > 0 {
		b.WriteString(" attempt=")
		b.WriteString(strconv.Itoa(e.Attempt))
	}
	if e.Duration > 0 {
		b.WriteString(" duration=")
		b.WriteString(e.Duration.String())
	}
	if trace := e.FormatTrace(); trace != "" {
		b.WriteString(" trace=[")
		b.WriteString(trace)
		b.WriteByte(']')
	}
	return b.String()
}

// New accepts trusted classification constants, never protocol messages.
func New(k Kind, s Status, cause error) *Error {
	e := &Error{Kind: k, Status: s, cause: cause}
	if k == Unexpected {
		pcs := make([]uintptr, 12)
		n := runtime.Callers(2, pcs)
		e.Trace = pcs[:n]
	}
	return e
}
func Classify(err error) *Error {
	if err == nil {
		return nil
	}
	var existing *Error
	if errors.As(err, &existing) {
		c := *existing
		return &c
	}
	switch {
	case errors.Is(err, context.Canceled):
		return New(Cancelled, Permanent, err)
	case errors.Is(err, context.DeadlineExceeded):
		return New(Timeout, Temporary, err)
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, exec.ErrNotFound):
		return New(NotFound, Permanent, err)
	case errors.Is(err, fs.ErrPermission):
		return New(PermissionDenied, Permanent, err)
	case errors.Is(err, fs.ErrExist):
		return New(Conflict, Permanent, err)
	case errors.Is(err, fs.ErrInvalid):
		return New(InvalidInput, Permanent, err)
	}
	return New(Unexpected, Temporary, err)
}
