package operr

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestDiagnosticStringIncludesAllFieldsAndTrace(t *testing.T) {
	err := New(Unexpected, Persistent, errors.New("secret-cause-token"))
	err.Operation = "language-server session"
	err.Finality = Uncertain
	err.Attempt = 3
	err.Duration = 250 * time.Millisecond

	diag := err.DiagnosticString()
	for _, want := range []string{
		"language-server session",
		string(Unexpected),
		string(Persistent),
		"finality=uncertain",
		"attempt=3",
		"duration=250ms",
		"trace=[",
		"TestDiagnosticStringIncludesAllFieldsAndTrace",
		"error_test.go:",
	} {
		if !strings.Contains(diag, want) {
			t.Errorf("DiagnosticString() = %q, want substring %q", diag, want)
		}
	}
	if strings.Contains(diag, "secret-cause-token") {
		t.Errorf("DiagnosticString() leaked untrusted cause: %q", diag)
	}
	if strings.Contains(err.Error(), "secret-cause-token") {
		t.Errorf("Error() leaked untrusted cause: %q", err.Error())
	}
	if err.Error() != "unexpected (persistent)" {
		t.Errorf("Error() = %q, want %q", err.Error(), "unexpected (persistent)")
	}
}

func TestDiagnosticStringMinimalAndNil(t *testing.T) {
	var nilErr *Error
	if got := nilErr.DiagnosticString(); got != "" {
		t.Errorf("nil.DiagnosticString() = %q, want empty", got)
	}
	if got := nilErr.FormatTrace(); got != "" {
		t.Errorf("nil.FormatTrace() = %q, want empty", got)
	}

	err := New(Timeout, Temporary, errors.New("untrusted-timeout-detail"))
	diag := err.DiagnosticString()
	if diag != "timeout (temporary)" {
		t.Errorf("DiagnosticString() = %q, want %q", diag, "timeout (temporary)")
	}
	if strings.Contains(diag, "untrusted-timeout-detail") {
		t.Errorf("DiagnosticString() leaked cause: %q", diag)
	}
	if strings.Contains(err.Error(), "untrusted-timeout-detail") {
		t.Errorf("Error() leaked cause: %q", err.Error())
	}
}

func TestErrorUnwrapAndNewTraceCapture(t *testing.T) {
	cause := errors.New("underlying cause")

	eUnexpected := New(Unexpected, Temporary, cause)
	if !errors.Is(eUnexpected, cause) {
		t.Fatalf("Unwrap() did not expose cause")
	}
	if eUnexpected.Unwrap() != cause {
		t.Fatalf("Unwrap() = %v, want %v", eUnexpected.Unwrap(), cause)
	}
	if len(eUnexpected.Trace) == 0 {
		t.Fatalf("New(Unexpected, ...) did not capture stack trace")
	}
	if eUnexpected.Error() != "unexpected (temporary)" {
		t.Fatalf("Error() = %q, want %q", eUnexpected.Error(), "unexpected (temporary)")
	}

	for _, tc := range []struct {
		kind   Kind
		status Status
		want   string
	}{
		{Unsupported, Permanent, "unsupported (permanent)"},
		{InvalidInput, Permanent, "invalid-input (permanent)"},
		{NotFound, Permanent, "not-found (permanent)"},
		{PermissionDenied, Permanent, "permission-denied (permanent)"},
		{Conflict, Permanent, "conflict (permanent)"},
		{OutOfRange, Permanent, "out-of-range (permanent)"},
		{RateLimited, Temporary, "rate-limited (temporary)"},
		{ContentMismatch, Permanent, "content-mismatch (permanent)"},
		{Timeout, Temporary, "timeout (temporary)"},
		{Cancelled, Permanent, "cancelled (permanent)"},
	} {
		e := New(tc.kind, tc.status, nil)
		if e.Error() != tc.want {
			t.Errorf("New(%q, %q).Error() = %q, want %q", tc.kind, tc.status, e.Error(), tc.want)
		}
		if e.Unwrap() != nil {
			t.Errorf("New(%q, %q, nil).Unwrap() = %v, want nil", tc.kind, tc.status, e.Unwrap())
		}
		if len(e.Trace) != 0 {
			t.Errorf("New(%q, %q) unexpectedly captured trace: %v", tc.kind, tc.status, e.Trace)
		}
		if e.FormatTrace() != "" {
			t.Errorf("New(%q, %q).FormatTrace() = %q, want empty", tc.kind, tc.status, e.FormatTrace())
		}
	}
}

func TestClassifyAllBranches(t *testing.T) {
	if got := Classify(nil); got != nil {
		t.Fatalf("Classify(nil) = %+v, want nil", got)
	}

	// Existing *Error (direct and wrapped) returns a shallow copy.
	orig := New(RateLimited, Temporary, errors.New("429"))
	orig.Operation = "fetch"
	orig.Finality = NoEffect
	orig.Attempt = 2
	orig.Duration = 50 * time.Millisecond

	directCopy := Classify(orig)
	if directCopy == orig {
		t.Fatalf("Classify(existing) returned same pointer; want shallow copy")
	}
	if directCopy.Kind != RateLimited || directCopy.Status != Temporary || directCopy.Operation != "fetch" || directCopy.Attempt != 2 {
		t.Fatalf("Classify(existing) = %+v, want copy of %+v", directCopy, orig)
	}
	directCopy.Operation = "mutated"
	if orig.Operation != "fetch" {
		t.Fatalf("mutating Classify copy mutated original: %q", orig.Operation)
	}

	wrappedExisting := fmt.Errorf("outer: %w", orig)
	wrappedCopy := Classify(wrappedExisting)
	if wrappedCopy == nil || wrappedCopy.Kind != RateLimited || wrappedCopy.Finality != NoEffect {
		t.Fatalf("Classify(wrapped existing) = %+v, want RateLimited/NoEffect", wrappedCopy)
	}

	cases := []struct {
		name       string
		err        error
		wantKind   Kind
		wantStatus Status
		wantTrace  bool
	}{
		{"context.Canceled", context.Canceled, Cancelled, Permanent, false},
		{"wrapped context.Canceled", fmt.Errorf("op: %w", context.Canceled), Cancelled, Permanent, false},
		{"context.DeadlineExceeded", context.DeadlineExceeded, Timeout, Temporary, false},
		{"wrapped context.DeadlineExceeded", fmt.Errorf("op: %w", context.DeadlineExceeded), Timeout, Temporary, false},
		{"fs.ErrNotExist", fs.ErrNotExist, NotFound, Permanent, false},
		{"wrapped fs.ErrNotExist", fmt.Errorf("open: %w", fs.ErrNotExist), NotFound, Permanent, false},
		{"exec.ErrNotFound", exec.ErrNotFound, NotFound, Permanent, false},
		{"wrapped exec.ErrNotFound", fmt.Errorf("lookpath: %w", exec.ErrNotFound), NotFound, Permanent, false},
		{"fs.ErrPermission", fs.ErrPermission, PermissionDenied, Permanent, false},
		{"wrapped fs.ErrPermission", fmt.Errorf("chmod: %w", fs.ErrPermission), PermissionDenied, Permanent, false},
		{"fs.ErrExist", fs.ErrExist, Conflict, Permanent, false},
		{"wrapped fs.ErrExist", fmt.Errorf("create: %w", fs.ErrExist), Conflict, Permanent, false},
		{"fs.ErrInvalid", fs.ErrInvalid, InvalidInput, Permanent, false},
		{"wrapped fs.ErrInvalid", fmt.Errorf("stat: %w", fs.ErrInvalid), InvalidInput, Permanent, false},
		{"generic unknown error", errors.New("boom"), Unexpected, Temporary, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Classify(tc.err)
			if got == nil {
				t.Fatalf("Classify(%v) = nil", tc.err)
			}
			if got.Kind != tc.wantKind || got.Status != tc.wantStatus {
				t.Errorf("Classify(%v) = (%q, %q), want (%q, %q)", tc.err, got.Kind, got.Status, tc.wantKind, tc.wantStatus)
			}
			if !errors.Is(got, tc.err) {
				t.Errorf("Classify(%v) does not unwrap to original error", tc.err)
			}
			if tc.wantTrace && len(got.Trace) == 0 {
				t.Errorf("Classify(%v) expected non-empty stack trace", tc.err)
			}
			if !tc.wantTrace && len(got.Trace) != 0 {
				t.Errorf("Classify(%v) unexpected stack trace: %v", tc.err, got.Trace)
			}
		})
	}
}
