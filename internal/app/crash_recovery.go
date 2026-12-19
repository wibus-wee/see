package app

import (
	"fmt"
	"log"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"see/internal/datadir"
	"see/internal/safego"
	seeupdater "see/internal/updater"
)

// crashRuntime holds the shared CrashLogWriter and diagnostic metadata wired at
// startup in Main().
type crashRuntime struct {
	writer   *seeupdater.CrashLogWriter
	portable bool

	mu         sync.RWMutex
	version    string
	uiNotifier func(safego.Report)
}

func (c *crashRuntime) setVersion(v string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.version = strings.TrimSpace(v)
	c.mu.Unlock()
}

func (c *crashRuntime) setUINotifier(fn func(safego.Report)) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.uiNotifier = fn
	c.mu.Unlock()
}

func (c *crashRuntime) diagnosticInfo() seeupdater.DiagnosticInfo {
	var ver string
	var portable bool
	if c != nil {
		c.mu.RLock()
		ver = c.version
		c.mu.RUnlock()
		portable = c.portable
	}
	ctx := seeupdater.ChannelContext{Portable: portable}
	if exe, err := os.Executable(); err == nil {
		ctx.Executable = exe
	}
	ch := seeupdater.DetectChannel(ctx)
	return seeupdater.CurrentDiagnosticInfo(ver, ch, portable)
}

func (c *crashRuntime) formatReport(subsystem string, recovered any, stack []byte, ts time.Time) string {
	if subsystem == "" {
		subsystem = "unknown"
	}
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	if len(stack) == 0 {
		stack = debug.Stack()
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Timestamp: %s\n", ts.UTC().Format(time.RFC3339Nano))
	fmt.Fprintf(&b, "Subsystem: %s\n", subsystem)
	fmt.Fprintf(&b, "Panic: %v\n\n", recovered)
	b.WriteString(c.diagnosticInfo().FormatIssueSummary())
	b.WriteString("\n\nStack Trace:\n")
	b.Write(stack)
	if len(stack) > 0 && stack[len(stack)-1] != '\n' {
		b.WriteByte('\n')
	}
	return b.String()
}

func (c *crashRuntime) writeReport(subsystem string, recovered any, stack []byte, ts time.Time) (string, error) {
	report := c.formatReport(subsystem, recovered, stack, ts)
	if c == nil || c.writer == nil {
		return "", fmt.Errorf("crashlog: writer not initialized")
	}
	return c.writer.Write(ts, report)
}

// initCrashLogging resolves the active cache directory via datadir.Resolve(),
// initializes a shared CrashLogWriter, and registers the global safego panic
// handler. The returned restore function reinstates the previous safego handler.
func initCrashLogging(version string) (*crashRuntime, func()) {
	var (
		cacheDir string
		portable bool
	)
	if r, err := datadir.Resolve(); err == nil {
		cacheDir = r.Cache
		portable = r.Portable
	}
	rt := &crashRuntime{
		writer:   seeupdater.NewCrashLogWriter(cacheDir, seeupdater.DefaultMaxCrashFiles, seeupdater.DefaultMaxCrashBytes),
		portable: portable,
		version:  strings.TrimSpace(version),
	}
	restore := safego.SetHandler(func(rep safego.Report) {
		path, err := rt.writeReport(rep.Subsystem, rep.Recovered, rep.Stack, rep.Time)
		scrubbedVal := seeupdater.ScrubCrashReport(fmt.Sprint(rep.Recovered))
		if err != nil {
			log.Printf("see: recovered panic in %s: %s (crash log write failed: %v)", rep.Subsystem, scrubbedVal, err)
		} else {
			log.Printf("see: recovered panic in %s: %s (crash log: %s)", rep.Subsystem, scrubbedVal, path)
		}
		if !rep.HasCallback {
			rt.mu.RLock()
			notify := rt.uiNotifier
			rt.mu.RUnlock()
			if notify != nil {
				notify(rep)
			}
		}
	})
	return rt, restore
}

// handleMainPanic persists a redacted crash report for a top-level Main() panic
// and writes a concise scrubbed message to stderr before the process exits.
func handleMainPanic(rt *crashRuntime, recovered any, stack []byte) string {
	ts := time.Now().UTC()
	path, err := rt.writeReport("main", recovered, stack, ts)
	scrubbedVal := seeupdater.ScrubCrashReport(fmt.Sprint(recovered))
	if err != nil {
		fmt.Fprintf(os.Stderr, "see: fatal panic: %s (failed to write crash log: %v)\n", scrubbedVal, err)
		return ""
	}
	fmt.Fprintf(os.Stderr, "see: fatal panic: %s (crash log written to %s)\n", scrubbedVal, path)
	return path
}

// safeGo runs fn in a panic-recovered background goroutine attributed to
// subsystem. If fn panics, a redacted crash log is written and a non-blocking
// UI notice is posted to the app.
func (a *App) safeGo(subsystem string, fn func()) {
	if a == nil {
		safego.Go(subsystem, fn)
		return
	}
	safego.GoWithCallback(subsystem, fn, a.notifyWorkerPanic)
}

func (a *App) notifyWorkerPanic(rep safego.Report) {
	if a == nil {
		return
	}
	scrubbedVal := seeupdater.ScrubCrashReport(fmt.Sprint(rep.Recovered))
	if a.logf != nil {
		a.logf("background worker %q stopped after panic: %s", rep.Subsystem, scrubbedVal)
	}
	if a.post != nil {
		subsystem := rep.Subsystem
		a.post.Post(func() {
			a.note(fmt.Sprintf("Background task (%s) stopped unexpectedly. A crash report was saved.", subsystem))
		})
	}
}
