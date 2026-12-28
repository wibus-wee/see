package app

import (
	"errors"
	"fmt"

	"see/internal/operr"
	"see/internal/proc"
	"see/locales"
)

func shortErr(err error) string {
	s := err.Error()
	var failure *operr.Error
	if errors.As(err, &failure) {
		switch failure.Kind {
		case operr.PermissionDenied:
			// Workspace binaries are never run, so this is almost always
			// a launch denied by the trust boundary rather than a file mode.
			s = "denied: executables inside the workspace are never run"
			if !errors.Is(err, proc.ErrUntrustedExecutable) {
				s = "permission denied"
			}
		case operr.NotFound:
			s = "not installed"
		case operr.Timeout:
			s = "timed out"
		case operr.Unexpected:
			// The bare "unexpected (persistent)" a spent restart budget
			// leaves says nothing: say what persistent means here, and
			// that Retry restarts the server.
			if failure.Status == operr.Persistent {
				s = locales.MsgServerCrashedRepeatedly()
			}
		}
	}
	if len(s) > 80 {
		s = s[:77] + "…"
	}
	return s
}

func size(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}
