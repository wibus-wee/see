package lsp

import (
	"errors"
	"fmt"

	"see/internal/proc"
)

// stderrDigestMax bounds the server stderr kept for error reporting.
const stderrDigestMax = 4 << 10

// stderrError attaches a proc.Tail-redacted stderr digest to an error while
// keeping the underlying error chain intact for errors.Is / errors.As.
type stderrError struct {
	err    error
	digest string
}

func (e *stderrError) Error() string {
	return fmt.Sprintf("%s (server stderr: %s)", e.err.Error(), e.digest)
}

func (e *stderrError) Unwrap() error { return e.err }

// withStderr appends the redacted stderr tail to a non-nil exit error, so
// a crash report shows why the server died. The digest is bounded and
// secret-free, but it is still server-controlled text.
func withStderr(err error, stderr *proc.Tail) error {
	if err == nil {
		return nil
	}
	if digest := stderr.String(); digest != "" {
		return &stderrError{err: err, digest: digest}
	}
	return err
}

// ServerStderr returns the redacted stderr digest attached to a language server
// error by Start or process exit monitoring, or "" if none was captured.
func ServerStderr(err error) string {
	var se *stderrError
	if errors.As(err, &se) {
		return se.digest
	}
	return ""
}
