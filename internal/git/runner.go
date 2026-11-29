package git

import (
	"context"
	"os"
)

// Runner executes Git commands and repository-confined filesystem operations
// on behalf of package git. When attached to a context via WithRunner, all
// Git operations using that context route through the runner (for example,
// over an SSH remote session) instead of running git locally.
type Runner interface {
	Exec(ctx context.Context, dir string, input []byte, env []string, args []string) (stdout, stderr []byte, exitCode int, err error)
	Network(ctx context.Context, dir string, args []string) ([]byte, error)
	DiscoverRepositories(ctx context.Context, workspaceRoot string) ([]string, error)
	ReadConflict(ctx context.Context, root, rel string) (text string, mode os.FileMode, err error)
	ResolveConflict(ctx context.Context, root, rel, expectIndex, expectText string, expectMode os.FileMode, resolvedText string) error
	ChangePatch(ctx context.Context, root, name string, staged, untracked bool) ([]byte, error)
}

type runnerKey struct{}

// WithRunner returns a child context that routes package git operations through r.
func WithRunner(ctx context.Context, r Runner) context.Context {
	if r == nil {
		return ctx
	}
	return context.WithValue(ctx, runnerKey{}, r)
}

func runnerFromContext(ctx context.Context) Runner {
	if ctx == nil {
		return nil
	}
	r, _ := ctx.Value(runnerKey{}).(Runner)
	return r
}

// ResolveConflictSnapshot re-verifies the conflict snapshot on disk and
// replaces + stages the file. Used by the remote server to execute Resolve
// locally on the remote host with full root confinement.
func ResolveConflictSnapshot(ctx context.Context, root, rel, expectIndex, expectText string, expectMode os.FileMode, resolvedText string) error {
	f := &ConflictFile{
		root:  root,
		path:  rel,
		index: expectIndex,
		text:  expectText,
		mode:  expectMode,
	}
	return f.resolveWithText(ctx, resolvedText)
}

// ReadConflictSnapshot reads a conflict file under root with the same
// confinement and size/encoding checks as LoadConflict.
func ReadConflictSnapshot(root, rel string) (string, os.FileMode, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return "", 0, err
	}
	defer dir.Close()
	return readConflictText(dir, rel)
}
