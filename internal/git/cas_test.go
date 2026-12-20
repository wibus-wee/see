package git

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func isolateGitHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
}

func TestIndexObjectOIDAndVerifyPreimage(t *testing.T) {
	isolateGitHome(t)
	root, run := newRepo(t)
	ctx := context.Background()

	if _, err := IndexObjectOID(ctx, "", "a.txt"); err == nil {
		t.Fatal("expected error for empty root")
	}
	if _, err := IndexObjectOID(ctx, root, ""); err == nil {
		t.Fatal("expected error for empty path")
	}

	// Untracked / absent path resolves to MISSING.
	write(t, root, "a.txt", "v1\n")
	oid, err := IndexObjectOID(ctx, root, "a.txt")
	if err != nil || oid != "MISSING" {
		t.Fatalf("untracked IndexObjectOID = (%q, %v), want (MISSING, nil)", oid, err)
	}
	if err := VerifyIndexPreimage(ctx, root, "a.txt", ""); err != nil {
		t.Fatalf("empty expectedOID should be no-op, got %v", err)
	}
	if err := VerifyIndexPreimage(ctx, root, "a.txt", "MISSING"); err != nil {
		t.Fatalf("VerifyIndexPreimage(MISSING) failed: %v", err)
	}

	// Staged file resolves to its 40-char blob OID.
	run("add", "a.txt")
	v1OID, err := IndexObjectOID(ctx, root, "a.txt")
	if err != nil || len(v1OID) < 40 || v1OID == "MISSING" {
		t.Fatalf("staged IndexObjectOID = (%q, %v)", v1OID, err)
	}
	if err := VerifyIndexPreimage(ctx, root, "a.txt", v1OID); err != nil {
		t.Fatalf("VerifyIndexPreimage(v1OID) failed: %v", err)
	}

	// Concurrent index edit triggers ErrPreimageMismatch.
	write(t, root, "a.txt", "v2\n")
	run("add", "a.txt")
	v2OID, err := IndexObjectOID(ctx, root, "a.txt")
	if err != nil || v2OID == v1OID {
		t.Fatalf("updated IndexObjectOID = (%q, %v), want different from %q", v2OID, err, v1OID)
	}
	if err := VerifyIndexPreimage(ctx, root, "a.txt", v1OID); !errors.Is(err, ErrPreimageMismatch) {
		t.Fatalf("VerifyIndexPreimage(stale) = %v, want ErrPreimageMismatch", err)
	}

	// Propagates IndexObjectOID errors (e.g. non-repository directory).
	notRepo := t.TempDir()
	if _, err := IndexObjectOID(ctx, notRepo, "a.txt"); err == nil {
		t.Fatal("expected error for non-repo directory")
	}
	if err := VerifyIndexPreimage(ctx, notRepo, "a.txt", v1OID); err == nil {
		t.Fatal("expected VerifyIndexPreimage error for non-repo directory")
	}
}

func TestHeadOIDAndUndoLastCommit(t *testing.T) {
	isolateGitHome(t)
	root, run := newRepo(t)
	ctx := context.Background()

	// Unborn HEAD returns an error.
	if _, err := HeadOID(ctx, root); err == nil {
		t.Fatal("expected HeadOID error on unborn repository")
	}

	// Empty inputs rejected.
	if err := UndoLastCommit(ctx, "", "abc"); err == nil {
		t.Fatal("expected error for empty root")
	}
	if err := UndoLastCommit(ctx, root, ""); err == nil {
		t.Fatal("expected error for empty expectedHeadOID")
	}

	// First (root) commit has no parent.
	write(t, root, "a.txt", "one\n")
	run("add", "a.txt")
	run("commit", "-qm", "root commit")
	c1, err := HeadOID(ctx, root)
	if err != nil || len(c1) < 40 || c1 != Head(ctx, root) {
		t.Fatalf("HeadOID after first commit = (%q, %v), Head() = %q", c1, err, Head(ctx, root))
	}
	if err := UndoLastCommit(ctx, root, c1); err == nil || !strings.Contains(err.Error(), "cannot resolve parent commit") {
		t.Fatalf("UndoLastCommit(root) = %v, want parent resolution error", err)
	}

	// Second commit can be undone cleanly via CAS.
	write(t, root, "a.txt", "two\n")
	run("add", "a.txt")
	run("commit", "-qm", "second commit")
	c2, err := HeadOID(ctx, root)
	if err != nil || c2 == c1 {
		t.Fatalf("HeadOID after second commit = (%q, %v)", c2, err)
	}
	if err := UndoLastCommit(ctx, root, c2); err != nil {
		t.Fatalf("UndoLastCommit(c2) failed: %v", err)
	}
	afterUndo, err := HeadOID(ctx, root)
	if err != nil || afterUndo != c1 {
		t.Fatalf("HEAD after undo = (%q, %v), want %q", afterUndo, err, c1)
	}

	// Concurrent HEAD move triggers ErrHeadMoved and leaves HEAD untouched.
	run("commit", "-qm", "recommit")
	c2New, err := HeadOID(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "a.txt", "three\n")
	run("add", "a.txt")
	run("commit", "-qm", "third commit")
	c3, err := HeadOID(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := UndoLastCommit(ctx, root, c2New); !errors.Is(err, ErrHeadMoved) {
		t.Fatalf("UndoLastCommit(stale) = %v, want ErrHeadMoved", err)
	}
	if cur, err := HeadOID(ctx, root); err != nil || cur != c3 {
		t.Fatalf("HEAD after failed CAS = (%q, %v), want %q", cur, err, c3)
	}
}

func TestCommitPatchSummary(t *testing.T) {
	isolateGitHome(t)
	root, run := newRepo(t)
	ctx := context.Background()

	// Empty inputs return empty string with nil error.
	if got, err := CommitPatchSummary(ctx, "", "HEAD", 10); err != nil || got != "" {
		t.Fatalf("empty root = (%q, %v), want (\"\", nil)", got, err)
	}
	if got, err := CommitPatchSummary(ctx, root, "", 10); err != nil || got != "" {
		t.Fatalf("empty hash = (%q, %v), want (\"\", nil)", got, err)
	}

	var b strings.Builder
	for range 50 {
		b.WriteString("line content\n")
	}
	write(t, root, "big.txt", b.String())
	run("add", "big.txt")
	run("commit", "-qm", "add big file")
	head, err := HeadOID(ctx, root)
	if err != nil {
		t.Fatal(err)
	}

	// Invalid hash returns an error.
	if _, err := CommitPatchSummary(ctx, root, "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef", 10); err == nil {
		t.Fatal("expected error for unknown commit hash")
	}

	// Truncation at explicit maxLines.
	short, err := CommitPatchSummary(ctx, root, head, 5)
	if err != nil {
		t.Fatalf("CommitPatchSummary(5) failed: %v", err)
	}
	lines := strings.Split(short, "\n")
	if len(lines) != 6 || lines[5] != "… (truncated)" {
		t.Fatalf("truncated lines = %d, last = %q; want 6 lines ending with truncation marker", len(lines), lines[len(lines)-1])
	}
	if !strings.Contains(short, "add big file") {
		t.Fatalf("expected commit subject in summary: %q", short)
	}

	// Non-positive maxLines defaults to 40 and truncates a 50+ line patch.
	def, err := CommitPatchSummary(ctx, root, head, 0)
	if err != nil {
		t.Fatalf("CommitPatchSummary(0) failed: %v", err)
	}
	defLines := strings.Split(def, "\n")
	if len(defLines) != 41 || defLines[40] != "… (truncated)" {
		t.Fatalf("default maxLines = %d lines, last = %q; want 41 lines ending with truncation marker", len(defLines), defLines[len(defLines)-1])
	}

	// Large maxLines returns full output without truncation marker, including in untrusted context.
	full, err := CommitPatchSummary(WithUntrusted(ctx), root, head, 500)
	if err != nil {
		t.Fatalf("untrusted CommitPatchSummary failed: %v", err)
	}
	if strings.Contains(full, "… (truncated)") || !strings.Contains(full, "+line content") {
		t.Fatalf("unexpected full summary: %q", full)
	}
}
