package app

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"see/internal/approval"
	"see/internal/tasks"
)

func TestTaskPanelLinksAndStop(t *testing.T) {
	root := writeTree(t, map[string]string{"a.txt": "first\nsecond\nthird", "b.go": "package b\n\nfunc broken() {}"})
	h := newHarness(t, root)
	h.open("a.txt")
	h.a.activeEditor().GoTo(editor.Pos{Line: 1, Col: 2})
	ctx, cancel := context.WithCancel(context.Background())
	run := &taskRun{kind: tasks.Build, output: &tasks.Output{}, cancel: cancel, status: "taskRunning"}
	defer cancel()
	h.a.task = run
	run.output.Write([]byte("b.go:3:6: example compile error\n"))
	h.a.showTasks()
	h.tt.Frame()
	if !h.tt.HasText("go build ./... — Running") {
		t.Fatalf("task panel missing: %v", h.tt.Texts())
	}
	if err := h.tt.Click(filepath.Join(h.a.root, "b.go") + ":3:6"); err != nil {
		t.Fatal(err)
	}
	h.settle(func() bool { return h.a.activeEditor() != nil && h.a.activePath() == filepath.Join(h.a.root, "b.go") })
	if got := h.a.activeEditor().CursorPos(); got != (editor.Pos{Line: 2, Col: 5}) {
		t.Fatalf("location: %+v", got)
	}
	h.a.goBack()
	if h.a.activePath() != filepath.Join(h.a.root, "a.txt") || h.a.activeEditor().CursorPos() != (editor.Pos{Line: 1, Col: 2}) {
		t.Fatal("jump lost history")
	}
	h.tt.Frame()
	if err := h.tt.Click(commandLabel("tasks.stop")); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != context.Canceled {
		t.Fatal("Stop did not cancel run")
	}
	h.a.closeWorkspace()
	if h.a.task != nil {
		t.Fatal("workspace kept task")
	}
}

func TestGoBuildTrustAndExecution(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"go.mod": "module example.test/tasks\n\ngo 1.18\n", "a.go": "package tasks\n\nfunc Value() int { return 1 }\n"}))
	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyB)
	h.tt.Frame()
	if !h.a.trustAsk || h.a.task != nil {
		t.Fatal("untrusted workspace executed task")
	}
	h.a.cfg.Trust(h.a.root)
	h.a.setTrustAsk(false)
	h.a.afterTrust = nil
	h.a.runGoTask(tasks.Build)
	first := h.a.task
	h.a.runGoTask(tasks.Test)
	if h.a.task != first {
		t.Fatal("started concurrent task")
	}
	h.settle(func() bool { return first.status != "taskRunning" })
	if first.status != "taskSucceeded" {
		t.Fatalf("build: %s %v", first.status, first.err)
	}
	if h.a.term.view != panelTasks {
		t.Fatal("task output not shown")
	}
}

func TestTaskLocation(t *testing.T) {
	root := t.TempDir()
	for _, line := range []string{"a.go:2:3: error", "  a.go:2:3: error"} {
		path, pos, ok := taskLocation(root, line)
		if !ok || path != filepath.Join(root, "a.go") || pos != (editor.Pos{Line: 1, Col: 2}) {
			t.Fatalf("%q: %q %+v %v", line, path, pos, ok)
		}
	}
	for _, line := range []string{"error only", "a.go:0:1: error", "a.go:1:0: error"} {
		if _, _, ok := taskLocation(root, line); ok {
			t.Fatalf("accepted %q", line)
		}
	}
}

func TestWorkspaceCloseCancelsTask(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "hello"}))
	cancelled := false
	h.a.task = &taskRun{status: "taskRunning", cancel: func() { cancelled = true }, output: &tasks.Output{}}
	h.a.closeWorkspace()
	if !cancelled || h.a.task != nil {
		t.Fatal("workspace close retained task process")
	}
}

func TestTaskSourceBasenameInSubpackage(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"sub/a_test.go": "package sub\n\nfunc example() {}"}))
	h.a.quick.files = []string{"sub/a_test.go"}
	path, pos, ok := taskLocation(h.a.root, "a_test.go:3:2: test failed")
	if !ok {
		t.Fatal("test location not recognized")
	}
	h.a.openTaskLocation(path, pos)
	h.settle(func() bool { return h.a.activeEditor() != nil })
	if h.a.activePath() != filepath.Join(h.a.root, "sub", "a_test.go") {
		t.Fatal("did not resolve unique subpackage filename")
	}
	h.a.quick.files = []string{"sub/a_test.go", "other/a_test.go"}
	before := h.a.activeEditor().Cursor()
	h.a.openTaskLocation(path, editor.Pos{})
	if _, isErr := h.feedbackError(); !isErr || h.a.activeEditor().Cursor() != before {
		t.Fatal("ambiguous source guessed a file")
	}
}

func TestTaskViewReactiveLifecycleUpdates(t *testing.T) {
	root := writeTree(t, map[string]string{
		"go.mod": "module example.test/reactivetasks\n\ngo 1.18\n",
		"a_test.go": `package reactivetasks

import "testing"

func TestStreamedFailure(t *testing.T) {
	t.Log("LIVE_STREAM_LINE")
	t.Fatal("boom")
}
`,
	})
	h := newHarness(t, root)
	h.a.cfg.Trust(h.a.root)

	// Mount taskView while empty — no panel switch happens afterwards.
	h.a.showTasks()
	h.tt.Frame()
	if !h.tt.HasText(taskMessage("tasksEmpty")) {
		t.Fatalf("expected empty task message on mount, got: %v", h.tt.Texts())
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, commandLabel("tasks.stop")); ok {
		t.Fatal("Stop button should not be rendered before a task starts")
	}

	h.a.runGoTask(tasks.Test)
	run := h.a.taskCoordinator.current()
	if run == nil {
		t.Fatal("expected taskRun to start")
	}
	h.tt.Frame()
	if _, ok := h.tt.AccessByRole(ui.RoleButton, commandLabel("tasks.stop")); !ok {
		t.Fatalf("Stop button did not appear reactively on task start: %v", h.tt.Texts())
	}
	if !h.tt.HasText("go test ./... — " + taskMessage("taskRunning")) {
		t.Fatalf("running header missing after task start: %v", h.tt.Texts())
	}

	// Stream an output line mid-run through output.Write and verify reactive update.
	_, _ = run.output.Write([]byte("MID_RUN_STREAM_CHUNK\n"))
	h.settle(func() bool {
		h.tt.Frame()
		return h.tt.HasText("MID_RUN_STREAM_CHUNK")
	})

	// Wait for go test to finish and verify status, output, error banner, and Stop button removal.
	h.settle(func() bool { return run.status != "taskRunning" })
	h.tt.Frame()
	if run.status != "taskFailed" || run.err == nil {
		t.Fatalf("expected failed go test, got status=%s err=%v", run.status, run.err)
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, commandLabel("tasks.stop")); ok {
		t.Fatal("Stop button remained visible after task completion")
	}
	if !h.tt.HasText("go test ./... — " + taskMessage("taskFailed")) {
		t.Fatalf("failed header missing after completion: %v", h.tt.Texts())
	}
	if !h.tt.HasText(run.err.Error()) {
		t.Fatalf("error banner missing after completion: %v", h.tt.Texts())
	}
	if !h.tt.HasText("LIVE_STREAM_LINE") {
		t.Fatalf("streamed test output missing after completion: %v", h.tt.Texts())
	}

	// Trigger truncation on the active run and verify reactive truncation notice.
	line := strings.Repeat("z", 79) + "\n"
	_, _ = run.output.Write([]byte(strings.Repeat(line, tasks.MaxOutput/len(line)+1)))
	h.settle(func() bool {
		h.tt.Frame()
		return h.tt.HasText(taskMessage("tasksTruncated"))
	})
}

func TestEnforceTrustAndCloseWorkspaceResetTaskBoundary(t *testing.T) {
	root := writeTree(t, map[string]string{
		".see/run.json": `{
			"tasks": [{
				"name": "say-hi",
				"command": "echo",
				"args": ["hello"]
			}]
		}`,
		"a.go": "package a\n",
	})
	h := newHarness(t, root)
	h.a.cfg.Trust(h.a.root)
	store, err := approval.Load(filepath.Join(t.TempDir(), "approvals.json"))
	if err != nil {
		t.Fatal(err)
	}
	h.a.approvalStore = store
	h.a.refreshDiscoveredTasks()
	if len(h.a.discoveredTasks.Tasks) == 0 {
		t.Fatal("expected discovered tasks")
	}

	// Set up pending approval, running task, and selected task list row.
	h.a.runDiscoveredTask(h.a.discoveredTasks.Tasks[0])
	if h.a.taskCoordinator.pendingApproval() == nil {
		t.Fatal("expected pending task approval")
	}
	cancelled := false
	h.a.taskCoordinator.startRun(&taskRun{
		label:  "say-hi",
		status: "taskRunning",
		output: &tasks.Output{},
		cancel: func() { cancelled = true },
	})
	h.a.taskList.Set(2)
	h.a.showTasks()
	h.tt.Frame()
	if !h.tt.HasText("Approve Task Execution (SHA-256 Digest Bound)") {
		t.Fatalf("expected approval banner before trust revocation: %v", h.tt.Texts())
	}

	revBefore := h.a.taskCoordinator.rev().Peek()
	h.a.cfg.Trusted = nil
	h.a.enforceTrust()
	h.tt.Frame()

	if !cancelled {
		t.Fatal("enforceTrust did not cancel running task")
	}
	if h.a.taskCoordinator.current() != nil {
		t.Fatal("enforceTrust retained current task")
	}
	if h.a.taskCoordinator.pendingApproval() != nil {
		t.Fatal("enforceTrust retained pendingTaskApproval")
	}
	if len(h.a.discoveredTasks.Tasks) != 0 {
		t.Fatal("enforceTrust retained discoveredTasks")
	}
	if h.a.taskList.Peek() != -1 {
		t.Fatalf("enforceTrust did not reset taskList, got %d", h.a.taskList.Peek())
	}
	if h.a.taskCoordinator.rev().Peek() <= revBefore {
		t.Fatal("enforceTrust did not bump taskRev")
	}
	if h.tt.HasText("Approve Task Execution (SHA-256 Digest Bound)") {
		t.Fatal("approval banner remained visible after enforceTrust")
	}
	if !h.tt.HasText(taskMessage("tasksEmpty")) {
		t.Fatalf("taskView did not reset to empty state after enforceTrust: %v", h.tt.Texts())
	}

	// Re-trust, repopulate state, and verify closeWorkspace performs the same unified teardown.
	h.a.cfg.Trust(h.a.root)
	h.a.refreshDiscoveredTasks()
	h.a.runDiscoveredTask(h.a.discoveredTasks.Tasks[0])
	cancelled = false
	h.a.taskCoordinator.startRun(&taskRun{
		label:  "say-hi",
		status: "taskRunning",
		output: &tasks.Output{},
		cancel: func() { cancelled = true },
	})
	h.a.taskList.Set(1)
	revBefore = h.a.taskCoordinator.rev().Peek()

	h.a.closeWorkspace()
	h.tt.Frame()
	if !cancelled || h.a.taskCoordinator.current() != nil || h.a.taskCoordinator.pendingApproval() != nil || len(h.a.discoveredTasks.Tasks) != 0 || h.a.taskList.Peek() != -1 {
		t.Fatalf("closeWorkspace left stale task state: cancelled=%v task=%v pending=%v discovered=%d list=%d",
			cancelled, h.a.taskCoordinator.current(), h.a.taskCoordinator.pendingApproval(), len(h.a.discoveredTasks.Tasks), h.a.taskList.Peek())
	}
	if h.a.taskCoordinator.rev().Peek() <= revBefore {
		t.Fatal("closeWorkspace did not bump taskRev")
	}
}

func TestTaskApprovalAndExecutionRejectUntrustedOrCrossWorkspace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX echo task test")
	}
	rootA := writeTree(t, map[string]string{
		".see/run.json": `{
			"tasks": [{
				"name": "say-a",
				"command": "echo",
				"args": ["FROM_A"]
			}]
		}`,
		"a.go": "package a\n",
	})
	rootB := writeTree(t, map[string]string{
		".see/run.json": `{
			"tasks": [{
				"name": "say-b",
				"command": "echo",
				"args": ["FROM_B"]
			}]
		}`,
		"b.go": "package b\n",
	})
	h := newHarness(t, rootA)
	h.a.cfg.Trust(rootA)
	store, err := approval.Load(filepath.Join(t.TempDir(), "approvals.json"))
	if err != nil {
		t.Fatal(err)
	}
	h.a.approvalStore = store
	h.a.refreshDiscoveredTasks()
	taskA := h.a.discoveredTasks.Tasks[0]

	// 1. Trigger pending approval in trusted workspace A, then revoke trust before approving.
	h.a.runDiscoveredTask(taskA)
	promptA := h.a.taskCoordinator.pendingApproval()
	if promptA == nil || promptA.root != h.a.root || promptA.gen != h.a.gen || promptA.trustGen != h.a.trustGeneration() {
		t.Fatalf("approval prompt missing workspace/trust binding: %+v", promptA)
	}
	h.a.cfg.Trusted = nil
	h.a.approvePendingTask()
	if h.a.taskCoordinator.current() != nil || h.a.taskCoordinator.pendingApproval() != nil {
		t.Fatal("approvePendingTask ran or retained prompt in untrusted workspace")
	}
	if store.IsApproved(taskA.ID, promptA.digest) {
		t.Fatal("approvePendingTask persisted approval in untrusted workspace")
	}

	// 2. Switch to trusted workspace B and attempt to approve a stale prompt from workspace A.
	h.a.cfg.Trust(rootB)
	h.a.openWorkspace(rootB)
	h.a.taskCoordinator.setPendingApproval(promptA)
	h.a.approvePendingTask()
	if h.a.taskCoordinator.current() != nil || h.a.taskCoordinator.pendingApproval() != nil {
		t.Fatal("approvePendingTask accepted cross-workspace prompt")
	}
	if store.IsApproved(taskA.ID, promptA.digest) {
		t.Fatal("approvePendingTask persisted cross-workspace approval")
	}

	// 3. Direct executeDiscoveredTask rejects tasks from another workspace root.
	h.a.executeDiscoveredTask(taskA)
	if h.a.taskCoordinator.current() != nil {
		t.Fatal("executeDiscoveredTask ran task from another workspace")
	}

	// 4. Direct executeDiscoveredTask rejects tasks when current workspace is untrusted.
	h.a.refreshDiscoveredTasks()
	taskB := h.a.discoveredTasks.Tasks[0]
	h.a.cfg.Trusted = nil
	h.a.executeDiscoveredTask(taskB)
	if h.a.taskCoordinator.current() != nil {
		t.Fatal("executeDiscoveredTask ran in untrusted workspace")
	}
}

func TestTaskCoordinatorStopAndWait(t *testing.T) {
	t.Run("waits for active discovered task process group termination", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX sleep process group test")
		}
		root := writeTree(t, map[string]string{"a.go": "package a\n"})
		h := newHarness(t, root)
		h.a.cfg.Trust(h.a.root)

		h.a.executeDiscoveredTask(tasks.DiscoveredTask{
			ID:      "sleep-task",
			Name:    "sleep-task",
			Command: "sh",
			Args:    []string{"-c", "sleep 30"},
			Cwd:     h.a.root,
		})
		run := h.a.taskCoordinator.current()
		if run == nil || run.done == nil {
			t.Fatalf("expected running task with done channel, got %+v", run)
		}

		start := time.Now()
		h.a.taskCoordinator.stopAndWait(2 * time.Second)
		elapsed := time.Since(start)
		select {
		case <-run.done:
		default:
			t.Fatal("stopAndWait returned before task goroutine closed done channel")
		}
		if elapsed >= 2*time.Second {
			t.Fatalf("stopAndWait took too long: %v", elapsed)
		}
	})

	t.Run("bounds wait to timeout when done never closes", func(t *testing.T) {
		var c taskCoordinator
		cancelled := false
		c.startRun(&taskRun{
			status: "taskRunning",
			output: &tasks.Output{},
			cancel: func() { cancelled = true },
			done:   make(chan struct{}),
		})
		start := time.Now()
		c.stopAndWait(40 * time.Millisecond)
		elapsed := time.Since(start)
		if !cancelled {
			t.Fatal("stopAndWait did not cancel task")
		}
		if elapsed < 30*time.Millisecond || elapsed > 500*time.Millisecond {
			t.Fatalf("stopAndWait timeout bound unexpected: %v", elapsed)
		}
	})

	t.Run("waits for task cancelled by resetForBoundary", func(t *testing.T) {
		var c taskCoordinator
		done := make(chan struct{})
		var once sync.Once
		c.startRun(&taskRun{
			status: "taskRunning",
			output: &tasks.Output{},
			cancel: func() {
				once.Do(func() {
					go func() {
						time.Sleep(25 * time.Millisecond)
						close(done)
					}()
				})
			},
			done: done,
		})
		c.resetForBoundary(nil)
		c.stopAndWait(time.Second)
		select {
		case <-done:
		default:
			t.Fatal("stopAndWait did not wait for boundary-cancelled task")
		}
	})
}

func TestDiscoveredTaskDisplayLabels(t *testing.T) {
	root := writeTree(t, map[string]string{"a.go": "package a\n"})
	h := newHarness(t, root)

	discovered := &taskRun{
		label:  "Run Lint",
		output: &tasks.Output{},
		status: "taskRunning",
		cancel: func() {},
	}
	goBuild := &taskRun{
		kind:   tasks.Build,
		output: &tasks.Output{},
		status: "taskRunning",
		cancel: func() {},
	}
	goTest := &taskRun{
		kind:   tasks.Test,
		output: &tasks.Output{},
		status: "taskFailed",
	}

	if got := discovered.displayTitle(); got != "Run Lint" {
		t.Fatalf("discovered displayTitle = %q, want %q", got, "Run Lint")
	}
	if got := goBuild.displayTitle(); got != "go build ./..." {
		t.Fatalf("goBuild displayTitle = %q, want %q", got, "go build ./...")
	}
	if got := goTest.displayTitle(); got != "go test ./..." {
		t.Fatalf("goTest displayTitle = %q, want %q", got, "go test ./...")
	}

	// Task view and toolbar activityView render discovered task name, not bare "go ".
	h.a.taskCoordinator.startRun(discovered)
	h.a.showTasks()
	h.tt.Frame()
	if !h.tt.HasText("Run Lint — " + taskMessage("taskRunning")) {
		t.Fatalf("taskView missing discovered task header: %v", h.tt.Texts())
	}
	if !h.tt.HasText("Run Lint") {
		t.Fatalf("toolbar activityView missing discovered task label: %v", h.tt.Texts())
	}
	for _, txt := range h.tt.Texts() {
		if txt == "go " {
			t.Fatalf("found bare %q label in UI for discovered task: %v", txt, h.tt.Texts())
		}
	}

	// Toolbar activityView renders built-in Go task command when running a Go task.
	h.a.taskCoordinator.startRun(goBuild)
	h.tt.Frame()
	if !h.tt.HasText("go build ./...") {
		t.Fatalf("toolbar activityView missing built-in Go task label: %v", h.tt.Texts())
	}

	// notifyTaskDone renders discovered task name and built-in Go task command.
	resetNotify()
	h.host.focused = false
	h.a.cfg.NotifyDone = true
	h.a.cfg.NotifyFailed = true
	discoveredDone := &taskRun{label: "Run Lint", output: &tasks.Output{}, status: "taskSucceeded"}
	h.a.notifyTaskDone(discoveredDone)
	if len(notifySent) != 1 || notifySent[0].body != "Run Lint — "+taskMessage("taskSucceeded") {
		t.Fatalf("notifyTaskDone for discovered task = %+v", notifySent)
	}
	resetNotify()
	h.host.focused = false
	h.a.notifyTaskDone(goTest)
	if len(notifySent) != 1 || notifySent[0].body != "go test ./... — "+taskMessage("taskFailed") {
		t.Fatalf("notifyTaskDone for go test = %+v", notifySent)
	}
}

func TestVerifyTaskTruncationIsVisible(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "hello"}))
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	run := &taskRun{kind: tasks.Build, output: &tasks.Output{}, cancel: cancel, status: "taskFailed"}
	h.a.task = run
	line := strings.Repeat("x", 79) + "\n"
	if _, err := run.output.Write([]byte(strings.Repeat(line, tasks.MaxOutput/len(line)+1))); err != nil {
		t.Fatal(err)
	}
	if _, truncated := run.output.Snapshot(); !truncated {
		t.Fatal("control failed: oversized output not flagged truncated")
	}
	h.a.showTasks()
	h.tt.Frame()
	if !h.tt.HasText("Earlier output was removed") {
		t.Fatalf("truncation invisible in the task panel: %v", h.tt.Texts())
	}
}
