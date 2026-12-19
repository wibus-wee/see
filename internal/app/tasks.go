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
	"see/internal/approval"
	"see/internal/proc"
	"see/internal/shellpath"
	"see/internal/tasks"
	"see/locales"
)

type taskApprovalPrompt struct {
	task   tasks.DiscoveredTask
	digest string
}

type taskRun struct {
	kind   tasks.Kind
	label  string
	output *tasks.Output
	cancel context.CancelFunc
	status string
	err    error
}

func (a *App) ensureApprovalStore() *approval.Store {
	if a.approvalStore == nil {
		st, _ := approval.Load("")
		a.approvalStore = st
	}
	return a.approvalStore
}

func (a *App) ensureTaskRev() *ui.Signal[int] {
	if a.taskRev == nil {
		a.taskRev = ui.NewSignal(0)
	}
	return a.taskRev
}

func (a *App) refreshDiscoveredTasks() {
	if a.root == "" {
		a.discoveredTasks = tasks.DiscoveryResult{}
		return
	}
	res, err := tasks.Discover(a.root)
	if err == nil {
		a.discoveredTasks = res
	}
	if a.taskRev != nil {
		a.taskRev.Set(a.taskRev.Peek() + 1)
	}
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
	roots := a.workspaceFolderPaths()
	a.safeGo("app/tasks/runGoTask", func() {
		defer cancel()
		err := shellpath.Wait(ctx)
		if err == nil {
			var executable string
			executable, err = exec.LookPath("go")
			if err == nil && !filepath.IsAbs(executable) {
				if abs, absErr := filepath.Abs(executable); absErr == nil {
					executable = abs
				}
			}
			if err == nil {
				err = proc.ValidateExecutableRoots(roots, executable)
			}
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
	})
}

func (a *App) stopGoTask() {
	if a.task != nil && a.task.status == "taskRunning" {
		a.task.cancel()
	}
}

func (a *App) runDiscoveredTask(t tasks.DiscoveredTask) {
	if a.root == "" || t.Command == "" {
		return
	}
	if !a.workspaceTrusted() {
		a.trustAsk = true
		a.afterTrust = func() { a.runDiscoveredTask(t) }
		return
	}
	digest, err := approval.ComputeDigest(approval.EntrySpec{
		Root:    a.root,
		Kind:    approval.KindRunTask,
		Command: t.Command,
		Args:    t.Args,
		Cwd:     t.Cwd,
		Env:     t.Env,
	})
	if err != nil {
		a.fail(err.Error())
		return
	}
	if t.RequiresApproval && !a.ensureApprovalStore().IsApproved(t.ID, digest) {
		a.pendingTaskApproval = &taskApprovalPrompt{task: t, digest: digest}
		a.showTasks()
		if a.taskRev != nil {
			a.taskRev.Set(a.taskRev.Peek() + 1)
		}
		return
	}
	a.executeDiscoveredTask(t)
}

func (a *App) approvePendingTask() {
	p := a.pendingTaskApproval
	if p == nil {
		return
	}
	_ = a.ensureApprovalStore().Approve(approval.Record{
		ID:      p.task.ID,
		Kind:    approval.KindRunTask,
		Root:    a.root,
		Digest:  p.digest,
		Summary: p.task.Command + " " + strings.Join(p.task.Args, " "),
	})
	t := p.task
	a.pendingTaskApproval = nil
	if a.taskRev != nil {
		a.taskRev.Set(a.taskRev.Peek() + 1)
	}
	a.executeDiscoveredTask(t)
}

func (a *App) cancelPendingTask() {
	a.pendingTaskApproval = nil
	if a.taskRev != nil {
		a.taskRev.Set(a.taskRev.Peek() + 1)
	}
}

func (a *App) executeDiscoveredTask(t tasks.DiscoveredTask) {
	a.showTasks()
	if a.task != nil && a.task.status == "taskRunning" {
		return
	}
	ctx, cancel := context.WithCancel(a.wsCtx)
	run := &taskRun{label: t.Name, output: &tasks.Output{}, cancel: cancel, status: "taskRunning"}
	a.task = run
	gen, post, roots := a.gen, a.post, a.workspaceFolderPaths()
	var envList []string
	if len(t.Env) > 0 {
		envList = os.Environ()
		for k, v := range t.Env {
			envList = append(envList, k+"="+v)
		}
	}
	a.safeGo("app/tasks/executeDiscoveredTask", func() {
		defer cancel()
		_ = shellpath.Wait(ctx)
		res, err := proc.RunBounded(ctx, proc.RunSpec{
			Executable: t.Command,
			Args:       t.Args,
			Dir:        t.Cwd,
			Env:        envList,
			DenyRoots:  roots,
		})
		if len(res.Stdout) > 0 {
			_, _ = run.output.Write(res.Stdout)
		}
		if len(res.Stderr) > 0 {
			_, _ = run.output.Write(res.Stderr)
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
			if a.taskRev != nil {
				a.taskRev.Set(a.taskRev.Peek() + 1)
			}
			a.notifyTaskDone(run)
		})
	})
}

var _ = regexp.MustCompile
var _ = strconv.Atoi

func taskLocation(root, line string) (string, editor.Pos, bool) {
	p, zeroLine, zeroCol, ok := tasks.ParseOutputLocation(root, line)
	if !ok {
		return "", editor.Pos{}, false
	}
	return p, editor.Pos{Line: zeroLine, Col: zeroCol}, true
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
		ui.Dynamic(func() {
			a.ensureTaskRev().Get()
			if p := a.pendingTaskApproval; p != nil {
				ui.Column().Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(4), s.Background(colors().WarnBg)).Children(func() {
					ui.Text("Approve Task Execution (SHA-256 Digest Bound)").Style(s.FontSize(12), s.FontWeight(s.Bold))
					ui.Text(fmt.Sprintf("%s: %s %s", p.task.Name, p.task.Command, strings.Join(p.task.Args, " "))).Style(s.FontSize(11))
					ui.Text("Cwd: "+p.task.Cwd+"  Digest: "+p.digest[:min(16, len(p.digest))]).Style(s.FontSize(10), s.TextColor(mutedColor))
					ui.Row().Style(s.Gap(8)).Children(func() {
						ui.PrimaryButton("Approve & Run").OnClick(a.approvePendingTask)
						ui.Button(locales.Cancel()).OnClick(a.cancelPendingTask)
					})
				})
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
		header := run.label
		if header == "" {
			header = "go " + strings.Join(run.kind.Args(), " ")
		}
		ui.Text(header+" — "+taskMessage(run.status)).Style(s.FontSize(12), s.Padding(4, 12))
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
