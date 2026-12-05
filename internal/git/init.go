package git

import "context"

// Init makes dir the top level of a new repository, so a folder opened
// without version control can get it without leaving See. The initial
// branch is left to the user's Git configuration, as `git init` does.
func Init(ctx context.Context, dir string) error {
	_, err := Command(ctx, dir, "init", "-q")
	return err
}
