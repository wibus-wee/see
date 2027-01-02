package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"see/internal/git"
)

type repositoryWorkspaceRoot struct {
	path, realPath, label string
}

func repositoryLabelsForWorkspace(repositories []string, roots []repositoryWorkspaceRoot) map[string]string {
	labels := make(map[string]string, len(repositories))
	for _, repository := range repositories {
		label := filepath.Base(repository)
		longest := -1
		for _, root := range roots {
			for _, prefix := range []string{root.path, root.realPath} {
				if prefix == "" {
					continue
				}
				relative, err := filepath.Rel(prefix, repository)
				if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) || len(prefix) <= longest {
					continue
				}
				switch {
				case relative == ".":
					label = root.label
				case len(roots) > 1:
					label = filepath.ToSlash(filepath.Join(root.label, relative))
				default:
					label = filepath.ToSlash(relative)
				}
				longest = len(prefix)
			}
		}
		labels[repository] = label
	}
	return labels
}

func (a *App) scanGitRepositories() {
	if !a.gitRepositorySelectionEnabled() || a.root == "" || a.wsCtx == nil || a.git.repositoryScanLoading {
		return
	}
	a.git.repositoryScanSeq++
	a.git.repositoryScanLoading = true
	seq, gen, scopeSeq, ctx, workspaceRoot := a.git.repositoryScanSeq, a.gen, a.git.scopeSeq, a.gitCtx(), a.realRoot
	roots := a.workspaceFolderPaths()
	workspaceRoots := make([]repositoryWorkspaceRoot, 0, len(a.workspaceFolders))
	for _, folder := range a.workspaceFolders {
		workspaceRoots = append(workspaceRoots, repositoryWorkspaceRoot{path: folder.Path, label: a.workspaceFolderLabel(folder.Path)})
	}
	autoDiscover := a.cfg.GitAutoDiscover
	a.safeGo("app/git/scanGitRepositories", func() {
		for i := range workspaceRoots {
			workspaceRoots[i].realPath = workspaceRoots[i].path
			if resolved, err := filepath.EvalSymlinks(workspaceRoots[i].path); err == nil {
				workspaceRoots[i].realPath = resolved
			}
		}
		var repositories []string
		var err error
		if len(roots) > 1 {
			seen := map[string]bool{}
			for _, folderRoot := range roots {
				if autoDiscover {
					found, discoverErr := git.DiscoverRepositories(ctx, folderRoot)
					if discoverErr != nil {
						if ctx.Err() != nil {
							err = ctx.Err()
							break
						}
						continue
					}
					for _, root := range found {
						if !seen[root] {
							seen[root] = true
							repositories = append(repositories, root)
						}
					}
				} else {
					s, syncErr := git.Sync(ctx, folderRoot, false)
					if syncErr != nil {
						if ctx.Err() != nil {
							err = ctx.Err()
							break
						}
						continue
					}
					if s.Root != "" && !seen[s.Root] {
						seen[s.Root] = true
						repositories = append(repositories, s.Root)
					}
				}
			}
			slices.Sort(repositories)
		} else {
			repositories, err = git.DiscoverRepositories(ctx, workspaceRoot)
		}
		labels := repositoryLabelsForWorkspace(repositories, workspaceRoots)
		repoIDs := resolveGitDirIdentities(repositories)
		a.post.Post(func() {
			if a.gen != gen || a.git.repositoryScanSeq != seq || a.git.scopeSeq != scopeSeq || !a.gitRepositorySelectionEnabled() {
				return
			}
			a.git.repositoryScanLoading = false
			a.git.repositoriesLoaded = true
			defer bumpGitView(a.git.viewRevision)
			if err != nil {
				a.git.repositories = nil
				a.git.repositoryLabels = nil
				a.git.err = err.Error()
				a.reconcileGitWorkingCopies()
				return
			}
			a.noteGitDirIdentities(repoIDs)
			a.git.repositories = repositories
			a.git.repositoryLabels = labels
			a.reconcileGitWorkingCopies()
			a.git.err = ""
			selected := a.git.root
			if !slices.Contains(repositories, selected) {
				selected = gitRepositoryContaining(workspaceRoot, repositories)
			}
			if selected != a.git.root {
				a.selectGitRepository(selected)
				a.refreshUnreadGitWorkingCopies()
			} else {
				a.refreshGit()
			}
		})
	})
}

func readSelectedGitState(ctx context.Context, root string, counting bool) (git.State, string, []git.Stash, error) {
	s, err := git.SyncWithOptions(ctx, root, git.SyncOptions{Counts: counting, Stashes: true})
	branchFingerprint := gitBranchFingerprint(ctx, s.Root, s.Head, s.Refs, s.Changes, s.IndexPath)
	return s, branchFingerprint, s.Stashes, err
}

func gitBranchFingerprint(ctx context.Context, root, head, refs string, changes []git.Change, indexPaths ...string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\x00%s\x00%s", root, head, refs)
	if root == "" {
		return b.String()
	}
	appendStat := func(path string) {
		if st, err := os.Stat(path); err == nil {
			fmt.Fprintf(&b, "\x00%s:%d:%d", path, st.Size(), st.ModTime().UnixNano())
		} else {
			fmt.Fprintf(&b, "\x00%s:missing", path)
		}
	}
	var indexPath string
	if len(indexPaths) > 0 {
		indexPath = strings.TrimSpace(indexPaths[0])
	}
	if indexPath != "" {
		if !filepath.IsAbs(indexPath) {
			indexPath = filepath.Join(root, indexPath)
		}
		appendStat(filepath.Clean(indexPath))
	} else {
		index, err := git.Command(ctx, root, "rev-parse", "--git-path", "index")
		if err != nil {
			b.WriteString("\x00index:error")
		} else {
			indexPath = strings.TrimSpace(string(index))
			if !filepath.IsAbs(indexPath) {
				indexPath = filepath.Join(root, indexPath)
			}
			// git prints forward slashes on Windows; clean both paths so the
			// fingerprint matches the IndexPath fast path.
			appendStat(filepath.Clean(indexPath))
		}
	}
	for _, ch := range changes {
		fmt.Fprintf(&b, "\x00%c%c:%s:%s", ch.Index, ch.Work, ch.Path, ch.OldPath)
		for _, name := range []string{ch.Path, ch.OldPath} {
			if name != "" {
				appendStat(filepath.Join(root, filepath.FromSlash(name)))
			}
		}
	}
	return b.String()
}
