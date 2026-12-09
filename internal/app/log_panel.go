package app

import (
	"fmt"
	"log"
	"log/slog"
	"see/locales"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/langserver"
	"see/internal/theme"
)

// serverLog is a logger for a language server: it keeps the line in the
// app's output log and draws the window again.
func (a *App) serverLog(source string) func(string, ...any) {
	return func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		a.logs.Add(slog.LevelInfo, source, msg)
		log.Printf("%s: %s", source, msg)
		a.post.Post(func() {})
	}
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
	case langserver.Failed:
		level = slog.LevelError
		msg = fmt.Sprintf("Failed: %v", err)
	}
	if msg != "" {
		a.logs.Add(level, source, msg)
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
		entries := a.logs.Snapshot()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(entries) == 0 {
			// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.MsgNoOutputYet()).Style(s.TextColor(theme.Of().Muted), s.Padding(12))
			return
		}
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(2, 12, 12, 12), s.Gap(3)).Children(func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for i, e := range entries {
					color := theme.Of().Muted
					if e.Level >= slog.LevelError {
						color = theme.Of().Err
					}
					// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(e.At.Format("15:04:05")+"  "+strings.ToUpper(e.Level.String())+"  "+e.Source+"  "+e.Message).Key(i).Style(s.FontSize(12), s.TextColor(color))
				}
			})
		})
	})
}
