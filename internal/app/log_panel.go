package app

import (
	"errors"
	"fmt"
	"log"
	"log/slog"
	"os"
	"reflect"
	"see/locales"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/datadir"
	"see/internal/langserver"
	"see/internal/logs"
	"see/internal/lsp"
	"see/internal/operr"
)

var showLogsFolder = func(path string) {
	mygo.Shell.ShowItemInFolder(path)
}

type logState struct {
	defaultLogfPC    uintptr
	logRev           *ui.Signal[uint64]
	logNotifyPending atomic.Bool
}

func (a *App) initLogs() {
	if a.logRev == nil {
		a.logRev = ui.NewSignal(uint64(0))
	}
	defaultLogf := func(format string, args ...any) {
		message := fmt.Sprintf(format, args...)
		a.logs.Add(slog.LevelInfo, "app", message)
		log.Print(message)
	}
	a.logf = defaultLogf
	a.defaultLogfPC = reflect.ValueOf(defaultLogf).Pointer()
	a.logs.SetOnChange(func(uint64) { a.notifyLogsChanged() })
}

func (a *App) logWarnf(format string, args ...any)  { a.logLevel(slog.LevelWarn, format, args...) }
func (a *App) logErrorf(format string, args ...any) { a.logLevel(slog.LevelError, format, args...) }

func (a *App) attachDefaultLogSink() {
	if a.logs.Sink() != nil {
		a.closeLogs()
	}
	r, err := datadir.Resolve()
	if err != nil {
		msg := fmt.Sprintf("disk logging unavailable: failed to resolve data directory: %v", err)
		a.logs.Add(slog.LevelWarn, "app", msg)
		log.Printf("see: %s", msg)
		return
	}
	logsDir := r.LogsDir()
	if logsDir == "" {
		msg := "disk logging unavailable: logs directory is empty"
		a.logs.Add(slog.LevelWarn, "app", msg)
		log.Printf("see: %s", msg)
		return
	}
	sink, err := logs.AcquireFileSink(logs.FileSinkOptions{Dir: logsDir})
	if err != nil {
		msg := fmt.Sprintf("disk logging unavailable (%s): %v", logsDir, err)
		a.logs.Add(slog.LevelWarn, "app", msg)
		log.Printf("see: %s", msg)
		return
	}
	a.logs.SetSink(sink)
}

func (a *App) notifyLogsChanged() {
	if !a.logNotifyPending.CompareAndSwap(false, true) {
		return
	}
	a.post.Post(func() {
		a.logNotifyPending.Store(false)
		if a.logRev != nil {
			a.logRev.Set(a.logs.Revision())
		}
	})
}

func (a *App) closeLogs() {
	if err := a.logs.Close(); err != nil {
		msg := fmt.Sprintf("closing disk log sink failed: %v", err)
		a.logs.Add(slog.LevelWarn, "app", msg)
		log.Printf("see: %s", msg)
	}
}

func (a *App) copyOutputLogs() string {
	entries := a.logs.Snapshot()
	if len(entries) == 0 {
		a.note(locales.MsgNoOutputYet())
		return ""
	}
	var b strings.Builder
	for _, e := range entries {
		b.WriteString(logs.FormatEntryLine(e))
	}
	text := strings.TrimSuffix(b.String(), "\n")
	if a.ctx == nil {
		a.fail(locales.MsgClipboardUnavailable())
		return text
	}
	a.copyText(text)
	a.flash(locales.MsgCopiedOutput())
	return text
}

func (a *App) openLogsFolder() {
	r, err := datadir.Resolve()
	if err != nil || r.LogsDir() == "" {
		a.fail(locales.MsgLogsDirUnavailable())
		return
	}
	logsDir := r.LogsDir()
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		a.fail(fmt.Sprintf("%s (%v)", locales.MsgLogsDirUnavailable(), err))
		return
	}
	showLogsFolder(logsDir)
}

func (a *App) logLevel(level slog.Level, format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	a.logs.Add(level, "app", message)
	if a.logf != nil && reflect.ValueOf(a.logf).Pointer() != a.defaultLogfPC {
		a.logf("%s", message)
		return
	}
	log.Print(message)
}

// serverLog is a logger for a language server: it keeps the line in the
// app's output log and draws the window again.
func (a *App) serverLog(source string) func(string, ...any) {
	return func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		a.logs.Add(slog.LevelInfo, source, msg)
		log.Printf("%s: %s", source, msg)
	}
}

func formatLogError(err error) string {
	var oe *operr.Error
	if errors.As(err, &oe) {
		msg := oe.DiagnosticString()
		if digest := lsp.ServerStderr(err); digest != "" {
			msg += " (server stderr: " + digest + ")"
		}
		return msg
	}
	return err.Error()
}

// serverStateLog notes a language server's state in the output log.
func (a *App) serverStateLog(source string, state langserver.State, err error) {
	msg := ""
	level := slog.LevelInfo
	switch state {
	case langserver.Starting:
		msg = "Starting"
	case langserver.Ready:
		msg = "Ready"
	case langserver.Degraded:
		level = slog.LevelWarn
		if err != nil {
			msg = "Degraded: " + formatLogError(err)
		} else {
			msg = "Degraded"
		}
	case langserver.Failed:
		level = slog.LevelError
		if err != nil {
			msg = "Failed: " + formatLogError(err)
		} else {
			msg = "Failed"
		}
	}
	if msg != "" {
		a.logs.Add(level, source, msg)
	}
}

func logEntryColor(level slog.Level) func() s.Color {
	switch {
	case level >= slog.LevelError:
		return errColor
	case level >= slog.LevelWarn:
		return func() s.Color { return s.Palette.Warning }
	default:
		return mutedColor
	}
}

// logView draws the output panel.
func (a *App) logView() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(6, 12), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Box().Style(s.Grow(1))
			ui.Button(locales.Copy()).Label(locales.MsgCopyOutput()).OnClick(func() {
				a.copyOutputLogs()
			})
			ui.Button(locales.MsgOpenLogs()).Label(locales.MsgOpenLogsFolder()).OnClick(func() {
				a.openLogsFolder()
			})
			ui.Button(locales.MsgClear()).Label(locales.MsgClearOutput()).OnClick(func() {
				a.logs.Clear()
			})
		})
		ui.Dynamic(func() {
			if a.logRev != nil {
				a.logRev.Get()
			}
			entries := a.logs.Snapshot()
			if len(entries) == 0 {
				ui.Text(locales.MsgNoOutputYet()).Style(s.TextColor(mutedColor), s.Padding(12))
				return
			}
			ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(2, 12, 12, 12), s.Gap(3)).Children(func() {
					for i, e := range entries {
						ui.Text(e.At.Format("15:04:05")+"  "+strings.ToUpper(e.Level.String())+"  "+e.Source+"  "+e.Message).
							Key(i).
							Style(s.FontSize(12), s.TextColor(logEntryColor(e.Level)))
					}
				})
			})
		})
	})
}
