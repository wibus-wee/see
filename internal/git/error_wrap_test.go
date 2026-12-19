package git

import (
	"context"
	"errors"
	"os/exec"
	"testing"

	"see/internal/operr"
)

func TestGitErrorWrappingPreservesChain(t *testing.T) {
	nonRepo := t.TempDir()

	// Command: failing git command should preserve *exec.ExitError.
	_, err := Command(context.Background(), nonRepo, "rev-parse", "--verify", "HEAD")
	if err == nil {
		t.Fatal("expected Command error in non-repo")
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Errorf("Command error did not wrap *exec.ExitError: %v", err)
	}

	// Command with canceled context should preserve context.Canceled and classify as Cancelled.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Command(canceled, nonRepo, "status")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Command canceled error did not wrap context.Canceled: %v", err)
	}
	if got := operr.Classify(err); got == nil || got.Kind != operr.Cancelled {
		t.Errorf("Command canceled operr.Classify = %+v, want cancelled", got)
	}

	// Network: canceled context should preserve context.Canceled.
	_, err = Network(canceled, nonRepo, "status")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Network canceled error did not wrap context.Canceled: %v", err)
	}
	if got := operr.Classify(err); got == nil || got.Kind != operr.Cancelled {
		t.Errorf("Network canceled operr.Classify = %+v, want cancelled", got)
	}

	// HeadOID: failing rev-parse should preserve *exec.ExitError.
	_, err = HeadOID(context.Background(), nonRepo)
	if !errors.As(err, &exitErr) {
		t.Errorf("HeadOID error did not wrap *exec.ExitError: %v", err)
	}

	// UndoLastCommit: failing parent lookup should preserve *exec.ExitError.
	err = UndoLastCommit(context.Background(), nonRepo, "deadbeef")
	if !errors.As(err, &exitErr) {
		t.Errorf("UndoLastCommit error did not wrap *exec.ExitError: %v", err)
	}

	// CommitPatchSummary: failing git show should preserve *exec.ExitError.
	_, err = CommitPatchSummary(context.Background(), nonRepo, "deadbeef", 10)
	if !errors.As(err, &exitErr) {
		t.Errorf("CommitPatchSummary error did not wrap *exec.ExitError: %v", err)
	}

	// ChangePatch (tracked and untracked): failing git command should preserve *exec.ExitError.
	_, err = ChangePatch(context.Background(), nonRepo, "missing.txt", false, false)
	if !errors.As(err, &exitErr) {
		t.Errorf("ChangePatch tracked error did not wrap *exec.ExitError: %v", err)
	}
	_, err = ChangePatch(context.Background(), nonRepo, "missing.txt", false, true)
	if !errors.As(err, &exitErr) {
		t.Errorf("ChangePatch untracked error did not wrap *exec.ExitError: %v", err)
	}

	// noIndexDiff: failing diff (exit code != 1) with stderr output should preserve *exec.ExitError.
	_, err = noIndexDiff(context.Background(), nonRepo, "missing.txt", "--not-a-valid-git-diff-option")
	if err == nil {
		t.Fatal("expected noIndexDiff error for invalid option")
	}
	if !errors.As(err, &exitErr) {
		t.Errorf("noIndexDiff error did not wrap *exec.ExitError: %v", err)
	}
}
