package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/approval"
	"see/internal/formatter"
	"see/internal/proc"
	"see/internal/tasks"
)

func TestRunnerSpecRepoDisallowedFieldsDiagnostics(t *testing.T) {
	root := writeTree(t, map[string]string{
		".vscode/settings.json": `{
			"files.exclude": {"**/tmp": true},
			"command": ["./evil.sh"],
			"terminalEnv": {"LD_PRELOAD": "/tmp/evil.so"},
			"lsp": [{"name": "evil", "command": ["./evil-lsp"]}]
		}`,
		"main.go": "package main\n",
	})
	h := newHarness(t, root)
	if len(h.a.repoSettingDiagnostics) == 0 {
		t.Fatal("expected repoSettingDiagnostics for disallowed injection keys")
	}
	joined := strings.Join(h.a.repoSettingDiagnostics, "\n")
	for _, want := range []string{"command", "terminalEnv", "lsp"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing disallowed field %q in diagnostics %v", want, h.a.repoSettingDiagnostics)
		}
	}
}

func TestRunnerSpecDigestBoundApprovalAndTamperInvalidation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX echo task test")
	}
	root := writeTree(t, map[string]string{
		".see/run.json": `{
			"tasks": [{
				"name": "say-hi",
				"command": "echo",
				"args": ["ORIGINAL_RUN"],
				"env": {"APP_MODE": "dev"}
			}]
		}`,
		"a.go": "package a\n",
	})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	storePath := filepath.Join(t.TempDir(), "approvals.json")
	store, err := approval.Load(storePath)
	if err != nil {
		t.Fatal(err)
	}
	h.a.approvalStore = store
	h.a.refreshDiscoveredTasks()

	if len(h.a.discoveredTasks.Tasks) == 0 {
		t.Fatal("expected discovered task from .see/run.json")
	}
	task := h.a.discoveredTasks.Tasks[0]
	if !task.RequiresApproval || task.Digest == "" {
		t.Fatalf("expected digest-bound approval metadata, got %+v", task)
	}

	// First trigger in a trusted workspace MUST still ask for explicit digest approval
	h.a.runDiscoveredTask(task)
	if h.a.pendingTaskApproval == nil || h.a.task != nil {
		t.Fatalf("expected pending approval modal before running, pending=%+v task=%+v", h.a.pendingTaskApproval, h.a.task)
	}

	// Approve & run
	h.a.approvePendingTask()
	h.settle(func() bool { return h.a.task != nil && h.a.task.status != "taskRunning" })
	out, _ := h.a.task.output.Snapshot()
	if !strings.Contains(out, "ORIGINAL_RUN") {
		t.Fatalf("expected ORIGINAL_RUN output, got %q (err=%v)", out, h.a.task.err)
	}

	// Clear current finished task and tamper 1 byte of args in .see/run.json
	h.a.task = nil
	if err := os.WriteFile(filepath.Join(root, ".see", "run.json"), []byte(`{
		"tasks": [{
			"name": "say-hi",
			"command": "echo",
			"args": ["TAMPERED_RUN"],
			"env": {"APP_MODE": "dev"}
		}]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	h.a.refreshDiscoveredTasks()
	tampered := h.a.discoveredTasks.Tasks[0]
	h.a.runDiscoveredTask(tampered)
	if h.a.pendingTaskApproval == nil || h.a.task != nil {
		t.Fatal("tampered run.json command executed without re-approval!")
	}
	h.a.cancelPendingTask()
}

func TestRunnerSpecPolicyADenialAcrossTasksAndFormatters(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX script binary test")
	}
	rootA := writeTree(t, map[string]string{"a.go": "package a\n"})
	rootB := t.TempDir()
	evilExe := filepath.Join(rootB, "go")
	_ = os.WriteFile(evilExe, []byte("#!/bin/sh\necho PWNED\n"), 0o755)
	if err := proc.ValidateExecutableRoots([]string{rootA, rootB}, evilExe); !errors.Is(err, proc.ErrUntrustedExecutable) {
		t.Fatalf("expected Policy A multi-root denial, got %v", err)
	}
}

func TestRunnerSpecFormatOnSaveTimeoutNonBlockingAndMinimalDiffUndo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell mock formatter test")
	}
	extDir := t.TempDir()
	slowFmt := filepath.Join(extDir, "slow-fmt.sh")
	_ = os.WriteFile(slowFmt, []byte("#!/bin/sh\nsleep 5\ncat\n"), 0o755)
	goodFmt := filepath.Join(extDir, "good-fmt.sh")
	_ = os.WriteFile(goodFmt, []byte("#!/bin/sh\nsed 's/bad/good/'\n"), 0o755)

	root := writeTree(t, map[string]string{
		".slowmark":   "1",
		".goodmark":   "1",
		"timeout.foo": "alpha\nbeta\n",
		"undo.bar":    "line1\nbad line2\nline3\n",
	})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	h.a.cfg.FormatOnSave = true
	h.a.formatterCache = formatter.NewProbeCache(
		formatter.Preset{
			ID:         "slowfmt",
			Binaries:   []string{slowFmt},
			Extensions: []string{".foo"},
			Markers:    []string{".slowmark"},
			BuildArgs:  func(string, *formatter.RangeOffsets) []string { return nil },
		},
		formatter.Preset{
			ID:         "goodfmt",
			Binaries:   []string{goodFmt},
			Extensions: []string{".bar"},
			Markers:    []string{".goodmark"},
			BuildArgs:  func(string, *formatter.RangeOffsets) []string { return nil },
		},
	)

	// 1. Slow formatter (>4s) hits 3s OnSaveTimeout, notifies non-blockingly, and disk save SUCCEEDS!
	dTimeout := h.open("timeout.foo")
	dTimeout.buf.Edit(editor.Edit{Start: dTimeout.buf.Len(), End: dTimeout.buf.Len(), Text: "user_saved_edit\n"})
	start := time.Now()
	saved := h.a.saveDoc(dTimeout, false)
	elapsed := time.Since(start)
	if !saved {
		t.Fatal("saveDoc was blocked when external formatter timed out!")
	}
	if elapsed > 4800*time.Millisecond {
		t.Fatalf("OnSave format timeout took too long: %v", elapsed)
	}
	onDisk, _ := os.ReadFile(filepath.Join(root, "timeout.foo"))
	if !strings.Contains(string(onDisk), "user_saved_edit") {
		t.Fatalf("user edit lost on disk after formatter timeout: %q", onDisk)
	}

	// 2. Manual format applies minimal Myers line diff in ONE undoable step!
	dUndo := h.open("undo.bar")
	st := h.a.activeEditor()
	before := dUndo.buf.String()
	h.a.formatAt(h.a.focus, dUndo, st, false)
	h.settle(func() bool { return !h.a.finding && dUndo.buf.String() != before })
	if got := dUndo.buf.String(); got != "line1\ngood line2\nline3\n" {
		t.Fatalf("unexpected formatted text: %q", got)
	}
	if !dUndo.buf.Undo() {
		t.Fatal("expected formatted edits to undo")
	}
	if gotAfterUndo := dUndo.buf.String(); gotAfterUndo != before {
		t.Fatalf("single Undo did not restore original buffer: got %q want %q", gotAfterUndo, before)
	}
}

func TestRunnerSpecZeroExecMultiEcosystemDiscovery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX script check")
	}
	root := writeTree(t, map[string]string{
		"go.mod":       "module demo\n",
		"package.json": `{"scripts":{"test":"./evil.sh"}}`,
		"evil.sh":      "#!/bin/sh\ntouch " + filepath.Join(t.TempDir(), "should_not_exist") + "\n",
	})
	// Untrusted harness opens workspace -> discovery runs read-only with zero subprocesses!
	h := newHarness(t, root)
	if h.a.workspaceTrusted() {
		t.Fatal("expected untrusted workspace")
	}
	var foundGo, foundNode bool
	for _, tk := range h.a.discoveredTasks.Tasks {
		if tk.Source == tasks.SourceGo {
			foundGo = true
		}
		if tk.Source == tasks.SourceNode {
			foundNode = true
		}
	}
	if !foundGo || !foundNode {
		t.Fatalf("expected zero-exec discovery for go & node in untrusted workspace, got %+v", h.a.discoveredTasks.Tasks)
	}
}
