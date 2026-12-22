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
	"time"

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
	task     tasks.DiscoveredTask
	digest   string
	root     string
	gen      int
	trustGen uint64
}

type taskRun struct {
	kind     tasks.Kind
	label    string
	root     string
	gen      int
	trustGen uint64
	output   *tasks.Output
	cancel   context.CancelFunc
	done     chan struct{}
	status   string
	err      error
}

func (r *taskRun) displayTitle() string {
	if r == nil {
		return ""
	}
	if r.label != "" {
		return r.label
	}
	return "go " + strings.Join(r.kind.Args(), " ")
}

// taskCoordinator owns active task runs, pending digest approvals, discovered
// tasks, and the reactive taskRev signal so every state transition and
// workspace/trust boundary stays synchronized.
type taskCoordinator struct {
	task                *taskRun
	pendingTaskApproval *taskApprovalPrompt
	discoveredTasks     tasks.DiscoveryResult
	taskRev             *ui.Signal[int]
	stopping            []*taskRun
}

func (c *taskCoordinator) rev() *ui.Signal[int] {
	if c.taskRev == nil {
		c.taskRev = ui.NewSignal(0)
	}
	return c.taskRev
}

func (c *taskCoordinator) bump() {
	sig := c.rev()
	sig.Set(sig.Peek() + 1)
}

func (c *taskCoordinator) current() *taskRun {
	return c.task
}

func (c *taskCoordinator) running() *taskRun {
	if c.task != nil && c.task.status == "taskRunning" {
		return c.task
	}
	return nil
}

func (c *taskCoordinator) isRunning() bool {
	return c.running() != nil
}

func (c *taskCoordinator) pendingApproval() *taskApprovalPrompt {
	return c.pendingTaskApproval
}

func (c *taskCoordinator) setDiscovered(res tasks.DiscoveryResult) {
	c.discoveredTasks = res
	c.bump()
}

func (c *taskCoordinator) setPendingApproval(p *taskApprovalPrompt) {
	c.pendingTaskApproval = p
	c.bump()
}

func (c *taskCoordinator) clearPendingApproval() {
	c.pendingTaskApproval = nil
	c.bump()
}

func (c *taskCoordinator) startRun(run *taskRun) {
	c.pruneStopping()
	c.task = run
	c.bump()
}

func (c *taskCoordinator) stop() {
	if run := c.running(); run != nil && run.cancel != nil {
		run.cancel()
	}
}

func (c *taskCoordinator) pruneStopping() {
	if len(c.stopping) == 0 {
		return
	}
	kept := c.stopping[:0]
	for _, run := range c.stopping {
		if run == nil || run.done == nil {
			continue
		}
		select {
		case <-run.done:
		default:
			kept = append(kept, run)
		}
	}
	c.stopping = kept
}

// resetForBoundary tears down task state across workspace switches and trust
// revocations: cancels any running task, clears pending approvals and
// discovered tasks, resets taskList selection, and bumps taskRev.
func (c *taskCoordinator) resetForBoundary(taskList *ui.Signal[int]) {
	if run := c.task; run != nil {
		if run.cancel != nil {
			run.cancel()
		}
		if run.done != nil {
			select {
			case <-run.done:
			default:
				c.stopping = append(c.stopping, run)
			}
		}
		c.task = nil
	}
	c.pruneStopping()
	c.pendingTaskApproval = nil
	c.discoveredTasks = tasks.DiscoveryResult{}
	if taskList != nil {
		taskList.Set(-1)
	}
	c.bump()
}

// stopAndWait cancels any active task and waits up to timeout for active or
// recently cancelled task goroutines to finish process-group termination.
func (c *taskCoordinator) stopAndWait(timeout time.Duration) {
	var runs []*taskRun
	if c.task != nil {
		runs = append(runs, c.task)
	}
	if len(c.stopping) > 0 {
		runs = append(runs, c.stopping...)
		c.stopping = nil
	}
	for _, run := range runs {
		if run != nil && run.cancel != nil {
			run.cancel()
		}
	}
	if len(runs) == 0 {
		return
	}
	if timeout <= 0 {
		for _, run := range runs {
			if run != nil && run.done != nil {
				select {
				case <-run.done:
				default:
				}
			}
		}
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for _, run := range runs {
		if run == nil || run.done == nil {
			continue
		}
		select {
		case <-run.done:
		case <-timer.C:
			return
		}
	}
}

func (a *App) ensureApprovalStore() *approval.Store {
	if a.approvalStore == nil {
		st, _ := approval.Load("")
		a.approvalStore = st
	}
	return a.approvalStore
}

func (a *App) ensureTaskRev() *ui.Signal[int] {
	return a.taskCoordinator.rev()
}

func (a *App) refreshDiscoveredTasks() {
	if a.root == "" {
		a.taskCoordinator.setDiscovered(tasks.DiscoveryResult{})
		return
	}
	res, err := tasks.Discover(a.root)
	if err == nil {
		a.taskCoordinator.setDiscovered(res)
		return
	}
	a.taskCoordinator.bump()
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
		a.requestTrust(func() { a.runGoTask(kind) })
		return
	}
	a.showTasks()
	a.ensureFiles()
	if a.taskCoordinator.isRunning() {
		return
	}
	wsCtx := a.wsCtx
	if wsCtx == nil {
		wsCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(wsCtx)
	done := make(chan struct{})
	gen, root, trustGen, post := a.gen, a.root, a.trustGeneration(), a.post
	run := &taskRun{
		kind:     kind,
		root:     root,
		gen:      gen,
		trustGen: trustGen,
		output:   &tasks.Output{},
		cancel:   cancel,
		done:     done,
		status:   "taskRunning",
	}
	var pending atomic.Bool
	run.output.Changed = func() {
		if pending.CompareAndSwap(false, true) {
			post.Post(func() {
				pending.Store(false)
				if a.gen != gen || a.trustGeneration() != trustGen || a.taskCoordinator.current() != run {
					return
				}
				a.taskCoordinator.bump()
			})
		}
	}
	a.taskCoordinator.startRun(run)
	roots := a.workspaceFolderPaths()
	a.safeGo("app/tasks/runGoTask", func() {
		defer close(done)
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
			if a.gen != gen || a.trustGeneration() != trustGen || a.taskCoordinator.current() != run {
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
			a.taskCoordinator.bump()
			a.notifyTaskDone(run)
		})
	})
}

func (a *App) stopGoTask() {
	a.taskCoordinator.stop()
}

func (a *App) runDiscoveredTask(t tasks.DiscoveredTask) {
	if a.root == "" || t.Command == "" {
		return
	}
	if !a.workspaceTrusted() {
		a.requestTrust(func() { a.runDiscoveredTask(t) })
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
		a.taskCoordinator.setPendingApproval(&taskApprovalPrompt{
			task:     t,
			digest:   digest,
			root:     a.root,
			gen:      a.gen,
			trustGen: a.trustGeneration(),
		})
		a.showTasks()
		return
	}
	a.executeDiscoveredTaskBound(t, a.root, a.gen, a.trustGeneration())
}

func (a *App) approvePendingTask() {
	p := a.taskCoordinator.pendingApproval()
	if p == nil {
		return
	}
	if !a.workspaceTrusted() || a.root == "" || p.root != a.root || p.gen != a.gen || p.trustGen != a.trustGeneration() {
		a.taskCoordinator.clearPendingApproval()
		return
	}
	_ = a.ensureApprovalStore().Approve(approval.Record{
		ID:      p.task.ID,
		Kind:    approval.KindRunTask,
		Root:    p.root,
		Digest:  p.digest,
		Summary: p.task.Command + " " + strings.Join(p.task.Args, " "),
	})
	a.taskCoordinator.clearPendingApproval()
	a.executeDiscoveredTaskBound(p.task, p.root, p.gen, p.trustGen)
}

func (a *App) cancelPendingTask() {
	a.taskCoordinator.clearPendingApproval()
}

func pathWithinRoot(root, candidate string) bool {
	if root == "" || candidate == "" {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(candidate))
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func (a *App) executeDiscoveredTask(t tasks.DiscoveredTask) {
	if t.Cwd != "" && !pathWithinRoot(a.root, t.Cwd) {
		return
	}
	a.executeDiscoveredTaskBound(t, a.root, a.gen, a.trustGeneration())
}

func (a *App) executeDiscoveredTaskBound(t tasks.DiscoveredTask, originRoot string, originGen int, originTrustGen uint64) {
	if t.Command == "" || a.root == "" || !a.workspaceTrusted() {
		return
	}
	if originRoot == "" || originRoot != a.root || originGen != a.gen || originTrustGen != a.trustGeneration() {
		return
	}
	a.showTasks()
	if a.taskCoordinator.isRunning() {
		return
	}
	wsCtx := a.wsCtx
	if wsCtx == nil {
		wsCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(wsCtx)
	done := make(chan struct{})
	gen, root, trustGen, post, roots := a.gen, a.root, a.trustGeneration(), a.post, a.workspaceFolderPaths()
	run := &taskRun{
		label:    t.Name,
		root:     root,
		gen:      gen,
		trustGen: trustGen,
		output:   &tasks.Output{},
		cancel:   cancel,
		done:     done,
		status:   "taskRunning",
	}
	a.taskCoordinator.startRun(run)
	var envList []string
	if len(t.Env) > 0 {
		envList = os.Environ()
		for k, v := range t.Env {
			envList = append(envList, k+"="+v)
		}
	}
	a.safeGo("app/tasks/executeDiscoveredTask", func() {
		defer close(done)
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
			if a.gen != gen || a.trustGeneration() != trustGen || a.taskCoordinator.current() != run {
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
			a.taskCoordinator.bump()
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
			ui.Dynamic(func() {
				a.taskCoordinator.rev().Get()
				if a.taskCoordinator.isRunning() {
					ui.Button(taskMessage("tasksStop")).Label(commandLabel("tasks.stop")).OnClick(a.stopGoTask)
				}
			})
		})
		ui.Dynamic(func() {
			a.taskCoordinator.rev().Get()
			if p := a.taskCoordinator.pendingApproval(); p != nil {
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
		ui.Text(taskMessage("tasksDiskHint")).Style(s.FontSize(11), s.TextColor(mutedColor), s.Padding(0, 12))
		ui.Dynamic(func() {
			a.taskCoordinator.rev().Get()
			run := a.taskCoordinator.current()
			if run == nil {
				ui.Text(taskMessage("tasksEmpty")).Style(s.TextColor(mutedColor), s.Padding(12))
				return
			}
			ui.Text(run.displayTitle()+" — "+taskMessage(run.status)).Style(s.FontSize(12), s.Padding(4, 12))
			if run.err != nil && run.status == "taskFailed" {
				ui.Text(run.err.Error()).Style(s.TextColor(func() s.Color { return colors().Err }), s.Padding(4, 12))
			}
			text, truncated := run.output.Snapshot()
			if truncated {
				ui.Text(taskMessage("tasksTruncated")).Style(s.TextColor(mutedColor), s.Padding(4, 12))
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
	})
}
