package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"see/internal/git"
)

func TestGitBranchFingerprintZeroSubprocessesWithIndexPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake git shell wrapper requires POSIX sh")
	}
	root := gitRepo(t, map[string]string{"a.txt": "hello\n"})
	writeFile(t, root, "a.txt", "hello\nworld\n")

	ctx := context.Background()
	s, err := git.Sync(ctx, root, false)
	if err != nil {
		t.Fatal(err)
	}
	if s.IndexPath == "" {
		t.Fatal("expected git.Sync to populate IndexPath")
	}

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("look up real git: %v", err)
	}
	binDir := t.TempDir()
	logFile := filepath.Join(binDir, "calls.log")
	wrapper := filepath.Join(binDir, "git")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + strconv.Quote(logFile) + "\nexec " + strconv.Quote(realGit) + " \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	withIndex := gitBranchFingerprint(ctx, s.Root, s.Head, s.Refs, s.Changes, s.IndexPath)
	if raw, err := os.ReadFile(logFile); err == nil && len(strings.TrimSpace(string(raw))) > 0 {
		t.Fatalf("gitBranchFingerprint spawned git when IndexPath was populated:\n%s", string(raw))
	}

	fallback := gitBranchFingerprint(ctx, s.Root, s.Head, s.Refs, s.Changes)
	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("expected fallback gitBranchFingerprint to invoke git rev-parse --git-path index: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], "--git-path index") {
		t.Fatalf("unexpected fallback git invocations: %q", lines)
	}
	if withIndex != fallback {
		t.Fatalf("fingerprint mismatch:\nwithIndex: %q\nfallback:  %q", withIndex, fallback)
	}
}

func TestReadSelectedGitStateParity(t *testing.T) {
	ctx := context.Background()

	assertParity := func(t *testing.T, dir string, counting bool) {
		t.Helper()
		gotState, gotFP, gotStashes, gotErr := readSelectedGitState(ctx, dir, counting)

		// Sequential reference using public git.Sync, fallback gitBranchFingerprint, and git.Stashes.
		wantState, wantErr := git.Sync(ctx, dir, counting)
		wantFP := gitBranchFingerprint(ctx, wantState.Root, wantState.Head, wantState.Refs, wantState.Changes)
		var wantStashes []git.Stash
		if wantState.Root != "" {
			wantStashes, _ = git.Stashes(ctx, wantState.Root)
		}
		wantState.Stashes = wantStashes

		if (gotErr != nil) != (wantErr != nil) {
			t.Fatalf("error mismatch: got %v, want %v", gotErr, wantErr)
		}
		if !reflect.DeepEqual(gotState, wantState) {
			t.Fatalf("state mismatch:\ngot:  %+v\nwant: %+v", gotState, wantState)
		}
		if gotFP != wantFP {
			t.Fatalf("branchFingerprint mismatch:\ngot:  %q\nwant: %q", gotFP, wantFP)
		}
		if !reflect.DeepEqual(gotStashes, wantStashes) {
			t.Fatalf("stashes mismatch:\ngot:  %+v\nwant: %+v", gotStashes, wantStashes)
		}
	}

	t.Run("unborn", func(t *testing.T) {
		pinGitEnv(t)
		root := t.TempDir()
		gitRun(t, root, "init", "-q", "-b", "main")
		writeFile(t, root, "a.txt", "new\n")
		assertParity(t, root, true)
	})

	t.Run("clean", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"a.txt": "hello\n"})
		assertParity(t, root, true)
	})

	t.Run("dirty_with_stash", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"a.txt": "hello\n", "b.txt": "world\n"})
		writeFile(t, root, "a.txt", "stashed\n")
		if err := git.StashPush(ctx, root, "wip"); err != nil {
			t.Fatal(err)
		}
		writeFile(t, root, "a.txt", "hello\nstaged\n")
		gitRun(t, root, "add", "a.txt")
		writeFile(t, root, "b.txt", "world\nunstaged\n")
		assertParity(t, root, true)
	})

	t.Run("detached_head", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"a.txt": "hello\n"})
		gitRun(t, root, "checkout", "-q", "--detach", "HEAD")
		assertParity(t, root, false)
	})

	t.Run("merging", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"conflict.txt": "base\n"})
		gitRun(t, root, "checkout", "-qb", "side")
		writeFile(t, root, "conflict.txt", "side\n")
		gitRun(t, root, "add", "conflict.txt")
		gitRun(t, root, "-c", "user.name=See", "-c", "user.email=see@example.com", "-c", "commit.gpgsign=false", "commit", "-qm", "side")
		gitRun(t, root, "checkout", "-q", "main")
		writeFile(t, root, "conflict.txt", "main\n")
		gitRun(t, root, "add", "conflict.txt")
		gitRun(t, root, "-c", "user.name=See", "-c", "user.email=see@example.com", "-c", "commit.gpgsign=false", "commit", "-qm", "main")
		_, _ = git.Command(ctx, root, "merge", "side")
		assertParity(t, root, true)
	})

	t.Run("worktree", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"a.txt": "hello\n"})
		wt := filepath.Join(t.TempDir(), "wt")
		gitRun(t, root, "worktree", "add", "-q", "-b", "feature", wt)
		writeFile(t, wt, "a.txt", "hello\nworktree\n")
		assertParity(t, wt, true)
	})

	t.Run("multi_remote", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"a.txt": "hello\n"})
		gitRun(t, root, "remote", "add", "upstream", "https://gitlab.com/org/repo.git")
		gitRun(t, root, "remote", "add", "origin", "git@github.com:org/repo.git")
		gitRun(t, root, "update-ref", "refs/remotes/upstream/main", "HEAD")
		gitRun(t, root, "update-ref", "refs/remotes/origin/main", "HEAD")
		gitRun(t, root, "branch", "--set-upstream-to=upstream/main")
		assertParity(t, root, false)
	})
}

func setupAppGitBenchRepo(b *testing.B, dirty bool) string {
	b.Helper()
	ctx := context.Background()
	root := b.TempDir()
	run := func(args ...string) {
		b.Helper()
		full := append([]string{"-c", "user.name=See", "-c", "user.email=see@example.com", "-c", "commit.gpgsign=false"}, args...)
		if out, err := git.Command(ctx, root, full...); err != nil {
			b.Fatalf("git %v: %v (%s)", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("line1\nline2\n"), 0o600); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("hello\nworld\n"), 0o600); err != nil {
		b.Fatal(err)
	}
	run("add", ".")
	run("commit", "-qm", "initial")
	run("remote", "add", "origin", "https://github.com/wibus-wee/see.git")
	run("update-ref", "refs/remotes/origin/main", "HEAD")
	run("branch", "--set-upstream-to=origin/main")
	if dirty {
		if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("line1\nline2\nstaged\n"), 0o600); err != nil {
			b.Fatal(err)
		}
		run("add", "a.txt")
		if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("hello\nworld\nunstaged\n"), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	return root
}

func sequentialSelectedGitRefreshBaseline(ctx context.Context, root string, counting bool) error {
	out, err := git.Command(ctx, root, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-dir", "--git-common-dir")
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	repoRoot := filepath.Clean(lines[0])
	if _, err := git.Command(ctx, repoRoot, "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all"); err != nil {
		return err
	}
	_, _ = git.Command(ctx, repoRoot, "rev-parse", "--verify", "--quiet", "MERGE_HEAD")
	refs, _ := git.Refs(ctx, repoRoot)
	if counting {
		_, _ = git.Command(ctx, repoRoot, "diff", "--numstat", "-z", "-M", "--no-color", "--no-ext-diff", "--cached")
		_, _ = git.Command(ctx, repoRoot, "diff", "--numstat", "-z", "-M", "--no-color", "--no-ext-diff")
	}
	_, _ = git.Command(ctx, repoRoot, "remote", "-v")
	_ = gitBranchFingerprint(ctx, repoRoot, "", refs, nil)
	_, _ = git.Stashes(ctx, repoRoot)
	return nil
}

func BenchmarkRefreshSelectedGitClean(b *testing.B) {
	root := setupAppGitBenchRepo(b, false)
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		if _, _, _, err := readSelectedGitState(ctx, root, false); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRefreshSelectedGitDirty(b *testing.B) {
	root := setupAppGitBenchRepo(b, true)
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		if _, _, _, err := readSelectedGitState(ctx, root, true); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRefreshSelectedGitSequentialBaselineClean(b *testing.B) {
	root := setupAppGitBenchRepo(b, false)
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		if err := sequentialSelectedGitRefreshBaseline(ctx, root, false); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRefreshSelectedGitSequentialBaselineDirty(b *testing.B) {
	root := setupAppGitBenchRepo(b, true)
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		if err := sequentialSelectedGitRefreshBaseline(ctx, root, true); err != nil {
			b.Fatal(err)
		}
	}
}
