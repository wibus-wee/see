package operr

import (
	"errors"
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
