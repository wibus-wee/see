package app

import (
	"errors"
	"fmt"
	"log"
	"log/slog"
	"reflect"
	"see/locales"
	"strings"
	"sync/atomic"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/datadir"
	"see/internal/langserver"
	"see/internal/logs"
	"see/internal/operr"
)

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
	if r, err := datadir.Resolve(); err == nil && r.LogsDir() != "" {
		if sink, err := logs.NewFileSink(logs.FileSinkOptions{Dir: r.LogsDir()}); err == nil {
			a.logs.SetSink(sink)
		}
	}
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
	_ = a.logs.Close()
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
		return oe.DiagnosticString()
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
		ui.Row().Style(s.Width(s.Fill), s.Padding(6, 12), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Grow(1))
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
