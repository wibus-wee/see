package app

import (
	"errors"
	"fmt"
	"strings"

	"see/internal/lsp"
	"see/internal/operr"
	"see/internal/proc"
	"see/locales"
)

func shortErr(err error) string {
	s := err.Error()
	overridden := false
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
			overridden = true
		case operr.NotFound:
			s = "not installed"
			overridden = true
		case operr.Timeout:
			s = "timed out"
			overridden = true
		case operr.Unexpected:
			// The bare "unexpected (persistent)" a spent restart budget
			// leaves says nothing: say what persistent means here, and
			// that Retry restarts the server.
			if failure.Status == operr.Persistent {
				s = locales.MsgServerCrashedRepeatedly()
				overridden = true
			}
		}
	}
	if !overridden && (failure == nil || failure.Kind == operr.Unexpected) {
		if digest := firstStderrLine(lsp.ServerStderr(err)); digest != "" {
			s = digest
		}
	}
	if len(s) > 80 {
		s = truncateUTF8(s, 77) + "…"
	}
	return s
}

func firstStderrLine(digest string) string {
	for line := range strings.SplitSeq(digest, "\n") {
		if cleaned := strings.Join(strings.Fields(line), " "); cleaned != "" {
			return cleaned
		}
	}
	return ""
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := 0
	for i := range s {
		if i > maxBytes {
			break
		}
		n = i
	}
	return s[:n]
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
