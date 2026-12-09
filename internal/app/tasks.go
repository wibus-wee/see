package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"see/internal/shellpath"
	"see/internal/tasks"
	"see/locales"
)

type taskRun struct {
	kind   tasks.Kind
	output *tasks.Output
	cancel context.CancelFunc
	status string
	err    error
}

func taskMessage(key string) string { return locales.Catalog.Format(i18n.Locale(), key, nil) }

func (a *App) showTasks() {
	a.term.focus = nil
	a.term.setLayout(true, a.term.maximized, panelTasks)
}

func (a *App) runGoTask(kind tasks.Kind) {
	if a.root == "" || kind.Args() == nil {
		return
	}
	if !a.workspaceTrusted() {
		a.trustAsk = true
		a.afterTrust = func() { a.runGoTask(kind) }
		return
	}
	a.showTasks()
	a.ensureFiles()
	if a.task != nil && a.task.status == "taskRunning" {
		return
	}
	ctx, cancel := context.WithCancel(a.wsCtx)
	run := &taskRun{kind: kind, output: &tasks.Output{}, cancel: cancel, status: "taskRunning"}
	a.task = run
	gen, root, post := a.gen, a.root, a.post
	var pending atomic.Bool
	run.output.Changed = func() {
		if pending.CompareAndSwap(false, true) {
			post.Post(func() { pending.Store(false) })
		}
	}
	go func() {
		defer cancel()
		err := shellpath.Wait(ctx)
		if err == nil {
			var executable string
			executable, err = exec.LookPath("go")
			if err == nil {
				err = tasks.Run(ctx, executable, root, kind, run.output)
			}
		}
		post.Post(func() {
			if a.gen != gen || a.task != run {
				return
			}
			run.err = err
			switch {
			case errors.Is(err, context.Canceled):
				run.status = "taskCancelled"
			case err != nil:
				run.status = "taskFailed"
			default:
				run.status = "taskSucceeded"
			}
			a.notifyTaskDone(run)
		})
	}()
}

func (a *App) stopGoTask() {
	if a.task != nil && a.task.status == "taskRunning" {
		a.task.cancel()
	}
}

var goOutputLocation = regexp.MustCompile(`^\s*(.+?):([0-9]+)(?::([0-9]+))?:\s`)

func taskLocation(root, line string) (string, editor.Pos, bool) {
	m := goOutputLocation.FindStringSubmatch(line)
	if m == nil {
		return "", editor.Pos{}, false
	}
	n, err := strconv.Atoi(m[2])
	if err != nil || n < 1 {
		return "", editor.Pos{}, false
	}
	col := 1
	if m[3] != "" {
		col, err = strconv.Atoi(m[3])
		if err != nil || col < 1 {
			return "", editor.Pos{}, false
		}
	}
	path := m[1]
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	return filepath.Clean(path), editor.Pos{Line: n - 1, Col: col - 1}, true
}

func (a *App) openTaskLocation(path string, pos editor.Pos) {
	if fi, err := os.Stat(path); err != nil || fi.IsDir() {
		rel, _ := filepath.Rel(a.root, path)
		suffix := "/" + filepath.ToSlash(rel)
		matched := ""
		for _, candidate := range a.quick.files {
			if strings.HasSuffix("/"+filepath.ToSlash(candidate), suffix) {
				if matched != "" {
					a.fail(taskMessage("tasksAmbiguousSource"))
					return
				}
				matched = filepath.Join(a.root, filepath.FromSlash(candidate))
			}
		}
		if matched == "" {
			a.fail(taskMessage("tasksMissingSource"))
			return
		}
		path = matched
	}
	if from, ok := a.here(); ok {
		a.hist.Push(from)
	}
	a.cancelNav()
	a.openFile(path, &pos)
}

func (a *App) taskView() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(6, 12), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Grow(1))
			ui.Button(taskMessage("tasksBuild")).Label(commandLabel("go.build")).OnClick(func() { a.runGoTask(tasks.Build) })
			ui.Button(taskMessage("tasksTest")).Label(commandLabel("go.test")).OnClick(func() { a.runGoTask(tasks.Test) })
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if a.task != nil && a.task.status == "taskRunning" {
				ui.Button(taskMessage("tasksStop")).Label(commandLabel("tasks.stop")).OnClick(a.stopGoTask)
			}
		})
		run := a.task
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(taskMessage("tasksDiskHint")).Style(s.FontSize(11), s.TextColor(colors().Muted), s.Padding(0, 12))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if run == nil {
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(taskMessage("tasksEmpty")).Style(s.TextColor(colors().Muted), s.Padding(12))
			return
		}
		ui.Text("go "+strings.Join(run.kind.Args(), " ")+" — "+taskMessage(run.status)).Style(s.FontSize(12), s.Padding(4, 12))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if run.err != nil && run.status == "taskFailed" {
			// TODO(mygo 1.0): .TextColor(colors().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(run.err.Error()).Style(s.TextColor(colors().Err), s.Padding(4, 12))
		}
		text, truncated := run.output.Snapshot()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if truncated {
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(taskMessage("tasksTruncated")).Style(s.TextColor(colors().Muted), s.Padding(4, 12))
		}
		lines := strings.Split(text, "\n")
		type taskLine struct {
			index int
			text  string
		}
		items := make([]taskLine, len(lines))
		for i, line := range lines {
			items[i] = taskLine{index: i, text: line}
		}
		ui.List(items, func(it taskLine) int { return it.index }, func(it taskLine, _ ui.ListRow) {
			line := it.text
			path, pos, linked := taskLocation(a.root, line)
			if linked {
				row := ui.ButtonBase().Style(s.Justify(s.Start), s.Width(s.Fill), s.Height(24), s.Padding(2, 12), s.Radius(4), hoverBackground(pillColor)).Label(fmt.Sprintf("%s:%d:%d", path, pos.Line+1, pos.Col+1)).Tooltip(line)
				row.OnClick(func() { a.openTaskLocation(path, pos) })
				row.Children(func() {
					ui.Text(line).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.TextColor(s.Palette.Accent))
				})
			} else {
				ui.Text(line).Style(s.FontSize(12), s.Padding(2, 12)).Selectable()
			}
		}).Select(a.taskList).Style(s.Grow(1), s.Width(s.Fill)).Label(taskMessage("tasksTitle"))
	})
}
