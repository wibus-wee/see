package git

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
)

// Worktree is a checkout of a repository: its main one, or one added
// with git worktree add.
type Worktree struct {
	Path     string
	Head     string // HEAD's commit, "" in a bare repository
	Branch   string // short name, "" when detached
	Detached bool
	Locked   bool
	Prunable bool
	Bare     bool
	Main     bool // the checkout git lists first, the repository's own
}

// ShortHead is HEAD's commit shortened for a label, as a detached
// worktree shows it; "" without one.
func (w Worktree) ShortHead() string {
	if len(w.Head) > 7 {
		return w.Head[:7]
	}
	return w.Head
}

// Worktrees lists the checkouts of the repository at root, the main one
// first.
func Worktrees(ctx context.Context, root string) ([]Worktree, error) {
	out, err := Command(ctx, root, "worktree", "list", "--porcelain", "-z")
	if err == nil {
		return parseWorktrees(string(out), "\x00"), nil
	}
	// Git before 2.36 has no -z here: its records are the same fields,
	// one per line, ended by a blank one.
	out, err = Command(ctx, root, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	return parseWorktrees(string(out), "\n"), nil
}

// RemoveWorktree removes the checkout at path from the repository at
// root, leaving its branch. force removes one with modified or untracked
// files, and an unlocked lock, as git worktree remove -f -f does.
func RemoveWorktree(ctx context.Context, root, path string, force bool) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("a worktree needs a path")
	}
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "-f", "-f")
	}
	_, err := Command(ctx, root, append(args, "--", path)...)
	return err
}

// WorktreeRemoveNeedsForce reports whether err is git refusing to remove
// a worktree with modified or untracked files, or a locked one: the two
// refusals force overrides.
func WorktreeRemoveNeedsForce(err error) bool {
	return WorktreeRemoveDirty(err) || WorktreeRemoveLocked(err)
}

// WorktreeRemoveDirty reports whether err is git refusing to remove a
// worktree with modified or untracked files.
func WorktreeRemoveDirty(err error) bool {
	return err != nil && strings.Contains(err.Error(), "use --force to delete it")
}

// WorktreeRemoveLocked reports whether err is git refusing to remove a
// locked worktree, which -f -f unlocks as it removes.
func WorktreeRemoveLocked(err error) bool {
	return err != nil && strings.Contains(err.Error(), "use 'remove -f -f'")
}

// parseWorktrees reads worktree list --porcelain, whose records are
// fields separated by sep and ended by an empty field. A bare record is
// no checkout and is left out.
func parseWorktrees(out, sep string) []Worktree {
	var worktrees []Worktree
	var current *Worktree
	first := true
	flush := func() {
		if current == nil {
			return
		}
		current.Main = first && !current.Bare
		first = false
		if !current.Bare {
			worktrees = append(worktrees, *current)
		}
		current = nil
	}
	for field := range strings.SplitSeq(out, sep) {
		field = strings.TrimSuffix(field, "\r")
		if field == "" {
			flush()
			continue
		}
		switch {
		case strings.HasPrefix(field, "worktree "):
			flush()
			current = &Worktree{Path: filepath.Clean(strings.TrimPrefix(field, "worktree "))}
		case current == nil:
			// A field before any record names nothing to read it into.
		case field == "detached":
			current.Detached = true
		case field == "bare":
			current.Bare = true
		case field == "locked", strings.HasPrefix(field, "locked "):
			current.Locked = true
		case field == "prunable", strings.HasPrefix(field, "prunable "):
			current.Prunable = true
		case strings.HasPrefix(field, "HEAD "):
			current.Head = strings.TrimPrefix(field, "HEAD ")
		case strings.HasPrefix(field, "branch "):
			current.Branch = strings.TrimPrefix(strings.TrimPrefix(field, "branch "), "refs/heads/")
		}
	}
	flush()
	return worktrees
}
