package updater

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"see/internal/proc"
)

const (
	DefaultMaxCrashFiles = 5
	DefaultMaxCrashBytes = 64 << 10
)

// CrashLogWriter persists rotated, secret-redacted, snippet-free panic/crash logs (`REQ-REL-090`).
type CrashLogWriter struct {
	mu       sync.Mutex
	dir      string
	maxFiles int
	maxBytes int
}

// NewCrashLogWriter creates a rotating crash log writer inside cacheDir/crashes.
func NewCrashLogWriter(cacheDir string, maxFiles, maxBytes int) *CrashLogWriter {
	if maxFiles <= 0 {
		maxFiles = DefaultMaxCrashFiles
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxCrashBytes
	}
	dir := ""
	if cacheDir != "" {
		dir = filepath.Join(cacheDir, "crashes")
	}
	return &CrashLogWriter{dir: dir, maxFiles: maxFiles, maxBytes: maxBytes}
}

var (
	reCrashEnvSecret = regexp.MustCompile(`(?im)\b([A-Z0-9_]*(?:TOKEN|SECRET|PASSWORD|PASSWD|KEY|AUTH|CREDENTIAL)[A-Z0-9_]*)\s*=\s*([^\s]+)`)
	reCrashBearer    = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9._\-+/=]+`)
	reCrashTokenLit  = regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr|github_pat)_[A-Za-z0-9_]+\b`)
)

// ScrubCrashReport redacts environment secrets and token patterns and strips source code
// snippets so crash reports retain only safe stack traces and diagnostic metadata.
func ScrubCrashReport(raw string) string {
	redacted := proc.RedactSecrets(raw, os.Environ())
	redacted = reCrashEnvSecret.ReplaceAllString(redacted, "$1=<redacted>")
	redacted = reCrashBearer.ReplaceAllString(redacted, "$1 <redacted>")
	redacted = reCrashTokenLit.ReplaceAllString(redacted, "<redacted>")
	lines := strings.Split(strings.ReplaceAll(redacted, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	inFence := false
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if strings.HasPrefix(trim, "SOURCE_SNIPPET:") || strings.HasPrefix(trim, "CODE:") {
			out = append(out, "[source snippet omitted]")
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// Write stores a bounded, redacted crash log and rotates older crash files.
func (w *CrashLogWriter) Write(now time.Time, report string) (string, error) {
	if w == nil || w.dir == "" {
		return "", fmt.Errorf("crashlog: missing cache dir")
	}
	safe := ScrubCrashReport(report)
	if len(safe) > w.maxBytes {
		safe = safe[:w.maxBytes]
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if err := os.MkdirAll(w.dir, 0o700); err != nil {
		return "", err
	}
	base := fmt.Sprintf("crash-%s-%09d", now.UTC().Format("20060102T150405"), now.Nanosecond())
	full := filepath.Join(w.dir, base+".log")
	for seq := 1; ; seq++ {
		if _, err := os.Stat(full); os.IsNotExist(err) {
			break
		}
		full = filepath.Join(w.dir, fmt.Sprintf("%s-%d.log", base, seq))
	}
	if err := os.WriteFile(full, []byte(safe), 0o600); err != nil {
		return "", err
	}
	w.pruneOldLocked()
	return full, nil
}

func (w *CrashLogWriter) pruneOldLocked() {
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return
	}
	var logs []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "crash-") && strings.HasSuffix(e.Name(), ".log") {
			logs = append(logs, e.Name())
		}
	}
	slices.Sort(logs)
	for len(logs) > w.maxFiles {
		_ = os.Remove(filepath.Join(w.dir, logs[0]))
		logs = logs[1:]
	}
}
