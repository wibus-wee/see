package git

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrPreimageMismatch indicates an external Git index edit happened between read and partial stage/unstage (`REQ-VIEW-040`).
	ErrPreimageMismatch = errors.New("git index preimage changed concurrently")
	// ErrHeadMoved indicates HEAD changed concurrently before an undo-commit CAS update (`REQ-VIEW-040`).
	ErrHeadMoved = errors.New("HEAD moved concurrently")
)

// IndexObjectOID resolves the current blob OID staged in the index for rel,
// or "MISSING" when untracked/absent from the index.
func IndexObjectOID(ctx context.Context, root, rel string) (string, error) {
	if root == "" || rel == "" {
		return "", errors.New("empty git root or path")
	}
	out, _, err := commandSeparateOutput(ctx, root, "rev-parse", "--verify", ":"+rel)
	if err != nil {
		// Check whether path exists in index at all vs repo error.
		lsOut, _, lsErr := commandSeparateOutput(ctx, root, "ls-files", "--stage", "--", rel)
		if lsErr != nil {
			return "", lsErr
		}
		if strings.TrimSpace(string(lsOut)) == "" {
			return "MISSING", nil
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// VerifyIndexPreimage verifies the index object OID for rel still matches expectedOID.
func VerifyIndexPreimage(ctx context.Context, root, rel, expectedOID string) error {
	if expectedOID == "" {
		return nil
	}
	cur, err := IndexObjectOID(ctx, root, rel)
	if err != nil {
		return err
	}
	if cur != expectedOID {
		return fmt.Errorf("%w: expected index object %s, got %s", ErrPreimageMismatch, expectedOID, cur)
	}
	return nil
}

// HeadOID returns the current commit hash at HEAD.
func HeadOID(ctx context.Context, root string) (string, error) {
	out, stderr, err := commandSeparateOutput(ctx, root, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", fmt.Errorf("%v: %s", err, strings.TrimSpace(string(stderr)))
	}
	return strings.TrimSpace(string(out)), nil
}

// UndoLastCommit atomically moves HEAD back to its first parent ONLY IF HEAD
// still equals expectedHeadOID (compare-and-swap via git update-ref) (`REQ-VIEW-040`).
func UndoLastCommit(ctx context.Context, root, expectedHeadOID string) error {
	if root == "" || expectedHeadOID == "" {
		return errors.New("expectedHeadOID required for CAS commit undo")
	}
	parentOut, stderr, err := commandSeparateOutput(ctx, root, "rev-parse", "--verify", expectedHeadOID+"^")
	if err != nil {
		return fmt.Errorf("cannot resolve parent commit: %v: %s", err, strings.TrimSpace(string(stderr)))
	}
	parentOID := strings.TrimSpace(string(parentOut))
	_, uStderr, uErr := commandSeparateOutput(ctx, root, "update-ref", "-m", "see: undo commit", "HEAD", parentOID, expectedHeadOID)
	if uErr != nil {
		msg := strings.TrimSpace(string(uStderr))
		if strings.Contains(strings.ToLower(msg), "but expected") || strings.Contains(strings.ToLower(msg), "is at") {
			return fmt.Errorf("%w: %s", ErrHeadMoved, msg)
		}
		return fmt.Errorf("undo last commit failed: %v: %s", uErr, msg)
	}
	return nil
}

// CommitPatchSummary fetches commit message + bounded diff preview lines for blame hover (`REQ-VIEW-050`).
func CommitPatchSummary(ctx context.Context, root, hash string, maxLines int) (string, error) {
	if root == "" || hash == "" {
		return "", nil
	}
	if maxLines <= 0 {
		maxLines = 40
	}
	args := []string{"show", "--stat", "--patch", "--no-color", "--format=medium"}
	if IsUntrusted(ctx) {
		args = append(args, "--no-ext-diff", "--no-textconv")
	}
	args = append(args, hash)
	out, stderr, err := commandSeparateOutput(ctx, root, args...)
	if err != nil {
		return "", fmt.Errorf("%v: %s", err, strings.TrimSpace(string(stderr)))
	}
	lines := strings.Split(string(out), "\n")
	if len(lines) > maxLines {
		lines = append(lines[:maxLines], "… (truncated)")
	}
	return strings.Join(lines, "\n"), nil
}
