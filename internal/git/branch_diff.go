package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// BranchDiffFile is a file changed since the merge base; Untracked files
// are present in the working tree but not in Git's index.
type BranchDiffFile struct {
	FileStat
	Untracked bool
}

// BranchDiffResult compares a branch's merge base with the working tree.
type BranchDiffResult struct {
	BaseHash, MergeBase string
	Files               []BranchDiffFile
	Patch               []byte
}

// CompareBranch compares the working tree with the merge base of baseRef and
// HEAD. It resolves the ref before passing only commit hashes to diff.
func CompareBranch(ctx context.Context, root, baseRef string) (BranchDiffResult, error) {
	var result BranchDiffResult
	base, err := Command(ctx, root, "rev-parse", "--verify", "--end-of-options", baseRef+"^{commit}")
	if err != nil {
		return result, fmt.Errorf("resolve base %q: %w", baseRef, err)
	}
	head, err := Command(ctx, root, "rev-parse", "--verify", "--end-of-options", "HEAD^{commit}")
	if err != nil {
		return result, fmt.Errorf("resolve HEAD: %w", err)
	}
	baseHash, headHash := strings.TrimSpace(string(base)), strings.TrimSpace(string(head))
	mergeBase, err := Command(ctx, root, "merge-base", baseHash, headHash)
	if err != nil {
		return result, fmt.Errorf("find merge base for %q and HEAD: %w", baseRef, err)
	}
	mergeBaseHash := strings.TrimSpace(string(mergeBase))
	numstat, err := Command(ctx, root, "diff", "--numstat", "-z", "-M", "--no-ext-diff", "--no-textconv", "--no-color", mergeBaseHash, "--")
	if err != nil {
		return result, err
	}
	patch, err := Command(ctx, root, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "-M", "--unified=2147483647", mergeBaseHash, "--")
	if err != nil {
		return result, err
	}
	for _, f := range ParseNumstat(numstat) {
		result.Files = append(result.Files, BranchDiffFile{FileStat: f})
	}
	result.Patch = append(result.Patch, patch...)
	untracked, err := Command(ctx, root, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return result, err
	}
	for _, path := range strings.Split(string(untracked), "\x00") {
		if path == "" {
			continue
		}
		stat, err := noIndexDiff(ctx, root, path, "--numstat", "-z")
		if err != nil {
			return result, fmt.Errorf("read untracked file %q: %w", path, err)
		}
		files := ParseNumstat(stat)
		f := BranchDiffFile{FileStat: FileStat{Path: path}, Untracked: true}
		if len(files) > 0 {
			f.Added, f.Deleted = files[0].Added, files[0].Deleted
		}
		filePatch, err := noIndexDiff(ctx, root, path, "--unified=2147483647")
		if err != nil {
			return result, fmt.Errorf("read untracked file %q: %w", path, err)
		}
		result.Files = append(result.Files, f)
		result.Patch = append(result.Patch, filePatch...)
	}
	result.BaseHash, result.MergeBase = baseHash, mergeBaseHash
	return result, nil
}

// CompareBranchReversed compares the merge base against baseRef (what the base
// branch introduced since the two branches diverged).
func CompareBranchReversed(ctx context.Context, root, baseRef string) (BranchDiffResult, error) {
	var result BranchDiffResult
	base, err := Command(ctx, root, "rev-parse", "--verify", "--end-of-options", baseRef+"^{commit}")
	if err != nil {
		return result, fmt.Errorf("resolve base %q: %w", baseRef, err)
	}
	head, err := Command(ctx, root, "rev-parse", "--verify", "--end-of-options", "HEAD^{commit}")
	if err != nil {
		return result, fmt.Errorf("resolve HEAD: %w", err)
	}
	baseHash, headHash := strings.TrimSpace(string(base)), strings.TrimSpace(string(head))
	mergeBase, err := Command(ctx, root, "merge-base", baseHash, headHash)
	if err != nil {
		return result, fmt.Errorf("find merge base for %q and HEAD: %w", baseRef, err)
	}
	mergeBaseHash := strings.TrimSpace(string(mergeBase))
	numstat, err := Command(ctx, root, "diff", "--numstat", "-z", "-M", "--no-ext-diff", "--no-textconv", "--no-color", mergeBaseHash, baseHash, "--")
	if err != nil {
		return result, err
	}
	patch, err := Command(ctx, root, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "-M", "--unified=2147483647", mergeBaseHash, baseHash, "--")
	if err != nil {
		return result, err
	}
	for _, f := range ParseNumstat(numstat) {
		result.Files = append(result.Files, BranchDiffFile{FileStat: f})
	}
	result.Patch = patch
	result.BaseHash, result.MergeBase = baseHash, mergeBaseHash
	return result, nil
}

// BranchCommits returns the commits reachable from HEAD since diverging from baseRef.
func BranchCommits(ctx context.Context, root, baseRef string, limit int) ([]Commit, error) {
	if limit <= 0 {
		limit = 200
	}
	base, err := Command(ctx, root, "rev-parse", "--verify", "--end-of-options", baseRef+"^{commit}")
	if err != nil {
		return nil, fmt.Errorf("resolve base %q: %w", baseRef, err)
	}
	head, err := Command(ctx, root, "rev-parse", "--verify", "--end-of-options", "HEAD^{commit}")
	if err != nil {
		return nil, fmt.Errorf("resolve HEAD: %w", err)
	}
	baseHash, headHash := strings.TrimSpace(string(base)), strings.TrimSpace(string(head))
	mergeBase, err := Command(ctx, root, "merge-base", baseHash, headHash)
	if err != nil {
		return nil, fmt.Errorf("find merge base for %q and HEAD: %w", baseRef, err)
	}
	mergeBaseHash := strings.TrimSpace(string(mergeBase))
	if mergeBaseHash == headHash {
		return nil, nil
	}
	out, err := Command(ctx, root, "log", fmt.Sprintf("-n%d", limit), logFormat, mergeBaseHash+".."+headHash, "--")
	if err != nil {
		return nil, err
	}
	return ParseLog(out), nil
}

func noIndexDiff(ctx context.Context, root, path string, options ...string) ([]byte, error) {
	args := append([]string{"diff", "--no-index", "--no-ext-diff", "--no-textconv", "--no-color"}, options...)
	args = append(args, "--", os.DevNull, path)
	// --no-index exits 1 when it has produced the requested difference.
	out, stderr, err := commandSeparateOutput(ctx, root, args...)
	if err == nil {
		return out, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return out, nil
	}
	output := append(stderr, out...)
	if len(output) > 0 {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil, err
}
