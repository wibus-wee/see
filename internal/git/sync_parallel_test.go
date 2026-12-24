package git

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// sequentialSyncBaseline mirrors the pre-parallelization Sync + Stashes flow
// for parity tests and before/after benchmarks.
func sequentialSyncBaseline(ctx context.Context, dir string, opts SyncOptions) (State, error) {
	var s State
	out, err := Command(ctx, dir, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-dir", "--git-common-dir", "--git-path", "index")
	if err == nil {
		if lines := strings.Split(strings.TrimSpace(string(out)), "\n"); len(lines) == 4 {
			s.Root = filepath.Clean(lines[0])
			s.GitDir = filepath.Clean(lines[1])
			s.CommonDir = filepath.Clean(lines[2])
			s.IndexPath = filepath.Clean(lines[3])
		} else {
			err = fmt.Errorf("unexpected rev-parse output: %s", strings.TrimSpace(string(out)))
		}
	}
	if s.Root == "" {
		return s, err
	}
	out, err = Command(ctx, s.Root, "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all")
	if err != nil {
		return s, err
	}
	s.Branch, s.Head, s.Changes = parseStatusV2(out)
	localBranch := s.Branch
	if s.Head != "" && s.Branch == "" {
		if b, err := Command(ctx, s.Root, "rev-parse", "--short", "HEAD"); err == nil {
			s.Branch = strings.TrimSpace(string(b))
		}
		if s.Branch == "" {
			s.Branch = shortHash(s.Head)
		}
	}
	s.Upstream, s.Ahead, s.Behind = parseBranchStatus(out)
	_, mergeErr := Command(ctx, s.Root, "rev-parse", "--verify", "--quiet", "MERGE_HEAD")
	s.Merging = mergeErr == nil
	s.Refs, s.RefsErr = Refs(ctx, s.Root)
	if opts.Counts && len(s.Changes) > 0 {
		readNumstat := func(args ...string) map[string]FileStat {
			flags := []string{"diff", "--numstat", "-z", "-M", "--no-color", "--no-ext-diff"}
			flags = noTextconvInUntrusted(ctx, flags...)
			diffOut, _, diffErr := commandSeparateOutput(ctx, s.Root, append(flags, args...)...)
			if diffErr != nil {
				return nil
			}
			m := map[string]FileStat{}
			for _, f := range ParseNumstat(diffOut) {
				m[f.Path] = f
			}
			return m
		}
		s.Staged = readNumstat("--cached")
		s.Unstaged = readNumstat()
	}
	s.Remotes, s.Web = remoteInfo(ctx, s.Root, s.Upstream)
	if s.RefsErr == nil {
		s.Repository = parseRepositoryRefs(s.Refs, localBranch, s.Remotes)
	}
	if opts.Stashes {
		s.Stashes, _ = Stashes(ctx, s.Root)
	}
	return s, nil
}

func TestSyncParallelParity(t *testing.T) {
	ctx := context.Background()

	assertParity := func(t *testing.T, dir string, opts SyncOptions) State {
		t.Helper()
		want, wantErr := sequentialSyncBaseline(ctx, dir, opts)
		got, gotErr := SyncWithOptions(ctx, dir, opts)
		if (gotErr != nil) != (wantErr != nil) {
			t.Fatalf("error mismatch: got %v, want %v", gotErr, wantErr)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("SyncWithOptions mismatch:\ngot:  %+v\nwant: %+v", got, want)
		}
		if got.IndexPath == "" || !filepath.IsAbs(got.IndexPath) {
			t.Fatalf("IndexPath = %q, want non-empty absolute path", got.IndexPath)
		}
		return got
	}

	t.Run("unborn", func(t *testing.T) {
		root, run := newRepo(t)
		write(t, root, "staged.txt", "a\n")
		run("add", "staged.txt")
		write(t, root, "untracked.txt", "b\n")
		s := assertParity(t, root, SyncOptions{Counts: true, Stashes: true})
		if s.Head != "" || s.Branch != "main" {
			t.Fatalf("unexpected unborn state: branch=%q head=%q", s.Branch, s.Head)
		}
	})

	t.Run("clean", func(t *testing.T) {
		root, run := newRepo(t)
		bare := t.TempDir()
		run("init", "-q", "--bare", bare)
		write(t, root, "a.txt", "hello\n")
		run("add", "a.txt")
		run("commit", "-qm", "initial")
		run("remote", "add", "origin", bare)
		run("push", "-qu", "origin", "main")
		s := assertParity(t, root, SyncOptions{Counts: true, Stashes: true})
		if len(s.Changes) != 0 {
			t.Fatalf("expected clean repo, got changes: %+v", s.Changes)
		}
		if s.Staged != nil || s.Unstaged != nil {
			t.Fatalf("clean repo counts should be nil: staged=%v unstaged=%v", s.Staged, s.Unstaged)
		}
	})

	t.Run("dirty_with_stash", func(t *testing.T) {
		root, run := newRepo(t)
		// Pin line-ending conversion so the numstat counts below are the same
		// on Windows runners, where core.autocrlf defaults to true.
		run("config", "core.autocrlf", "false")
		run("config", "core.eol", "lf")
		write(t, root, "a.txt", "one\n")
		write(t, root, "b.txt", "two\n")
		run("add", "a.txt", "b.txt")
		run("commit", "-qm", "initial")

		write(t, root, "a.txt", "stashed\n")
		if err := StashPush(ctx, root, "saved work"); err != nil {
			t.Fatal(err)
		}

		write(t, root, "a.txt", "one\nstaged\n")
		run("add", "a.txt")
		write(t, root, "a.txt", "one\nstaged\nunstaged\n")
		write(t, root, "c.txt", "untracked\n")
		s := assertParity(t, root, SyncOptions{Counts: true, Stashes: true})
		if len(s.Stashes) != 1 || s.Stashes[0].Message != "saved work" {
			t.Fatalf("unexpected stashes: %+v", s.Stashes)
		}
		if s.Staged["a.txt"].Added != 1 || s.Unstaged["a.txt"].Added != 1 {
			t.Fatalf("unexpected counts: staged=%+v unstaged=%+v", s.Staged, s.Unstaged)
		}
	})

	t.Run("detached_head", func(t *testing.T) {
		root, run := newRepo(t)
		write(t, root, "a.txt", "one\n")
		run("add", "a.txt")
		run("commit", "-qm", "initial")
		run("checkout", "-q", "--detach", "HEAD")
		write(t, root, "a.txt", "one\ntwo\n")
		s := assertParity(t, root, SyncOptions{Counts: true, Stashes: true})
		if s.Branch == "" || s.Branch == "main" || !strings.HasPrefix(s.Head, s.Branch) {
			t.Fatalf("unexpected detached branch=%q head=%q", s.Branch, s.Head)
		}
	})

	t.Run("merging", func(t *testing.T) {
		root, run := newRepo(t)
		write(t, root, "conflict.txt", "base\n")
		run("add", "conflict.txt")
		run("commit", "-qm", "base")
		run("checkout", "-qb", "side")
		write(t, root, "conflict.txt", "side\n")
		run("add", "conflict.txt")
		run("commit", "-qm", "side")
		run("checkout", "-q", "main")
		write(t, root, "conflict.txt", "main\n")
		run("add", "conflict.txt")
		run("commit", "-qm", "main")
		_, _ = Command(ctx, root, "merge", "side")
		s := assertParity(t, root, SyncOptions{Counts: true, Stashes: true})
		if !s.Merging {
			t.Fatalf("expected Merging=true during conflict")
		}
	})

	t.Run("worktree", func(t *testing.T) {
		root, run := newRepo(t)
		write(t, root, "a.txt", "one\n")
		run("add", "a.txt")
		run("commit", "-qm", "initial")
		wt := filepath.Join(t.TempDir(), "wt")
		run("worktree", "add", "-q", "-b", "feature", wt)
		write(t, wt, "a.txt", "one\nworktree\n")
		s := assertParity(t, wt, SyncOptions{Counts: true, Stashes: true})
		if s.GitDir == s.CommonDir {
			t.Fatalf("expected worktree GitDir (%q) != CommonDir (%q)", s.GitDir, s.CommonDir)
		}
		if !strings.HasPrefix(s.IndexPath, s.GitDir) {
			t.Fatalf("expected worktree IndexPath (%q) under GitDir (%q)", s.IndexPath, s.GitDir)
		}
	})

	t.Run("multi_remote", func(t *testing.T) {
		root, run := newRepo(t)
		write(t, root, "a.txt", "one\n")
		run("add", "a.txt")
		run("commit", "-qm", "initial")
		run("remote", "add", "upstream", "https://gitlab.com/org/repo.git")
		run("remote", "add", "origin", "git@github.com:org/repo.git")
		run("update-ref", "refs/remotes/upstream/main", "HEAD")
		run("update-ref", "refs/remotes/origin/main", "HEAD")
		run("branch", "--set-upstream-to=upstream/main")
		s := assertParity(t, root, SyncOptions{Counts: false, Stashes: true})
		if !reflect.DeepEqual(s.Remotes, []string{"origin", "upstream"}) {
			t.Fatalf("remotes = %v, want [origin upstream]", s.Remotes)
		}
		if s.Web != "https://gitlab.com/org/repo" {
			t.Fatalf("web = %q, want https://gitlab.com/org/repo", s.Web)
		}
	})
}

func TestSyncCleanLeavesCountsNil(t *testing.T) {
	root, run := newRepo(t)
	write(t, root, "a.txt", "hello\n")
	run("add", "a.txt")
	run("commit", "-qm", "initial")

	s, err := Sync(context.Background(), root, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Changes) != 0 {
		t.Fatalf("expected no changes, got %+v", s.Changes)
	}
	if s.Staged != nil || s.Unstaged != nil {
		t.Fatalf("expected nil Staged and Unstaged on clean repo, got staged=%v unstaged=%v", s.Staged, s.Unstaged)
	}
}

func TestLineCountsAndSyncWithAutoCRLF(t *testing.T) {
	ctx := context.Background()
	root, run := newRepo(t)
	run("config", "core.autocrlf", "true")

	write(t, root, "a.txt", "one\n")
	write(t, root, "b.txt", "two\n")
	run("add", "a.txt", "b.txt")
	run("commit", "-qm", "initial")

	write(t, root, "a.txt", "one\nstaged\n")
	run("add", "a.txt")
	write(t, root, "a.txt", "one\nstaged\nunstaged\n")
	write(t, root, "b.txt", "two\nunstaged\n")

	staged, unstaged := LineCounts(ctx, root)
	if staged["a.txt"].Added != 1 || staged["a.txt"].Deleted != 0 {
		t.Fatalf("unexpected staged counts with core.autocrlf=true: %+v", staged)
	}
	if unstaged["a.txt"].Added != 1 || unstaged["a.txt"].Deleted != 0 ||
		unstaged["b.txt"].Added != 1 || unstaged["b.txt"].Deleted != 0 {
		t.Fatalf("unexpected unstaged counts with core.autocrlf=true: %+v", unstaged)
	}

	s, err := SyncWithOptions(ctx, root, SyncOptions{Counts: true, Stashes: true})
	if err != nil {
		t.Fatalf("SyncWithOptions failed: %v", err)
	}
	if s.Staged["a.txt"].Added != 1 || s.Unstaged["a.txt"].Added != 1 || s.Unstaged["b.txt"].Added != 1 {
		t.Fatalf("unexpected SyncWithOptions counts with core.autocrlf=true: staged=%+v unstaged=%+v", s.Staged, s.Unstaged)
	}
}

func installFakeGitWrapper(t *testing.T, scriptBody string) (binDir, realGit string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake git shell wrapper requires POSIX sh")
	}
	var err error
	realGit, err = exec.LookPath("git")
	if err != nil {
		t.Fatalf("look up real git: %v", err)
	}
	binDir = t.TempDir()
	wrapper := filepath.Join(binDir, "git")
	content := "#!/bin/sh\nREAL_GIT=" + strconv.Quote(realGit) + "\n" + scriptBody + "\n"
	if err := os.WriteFile(wrapper, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return binDir, realGit
}

func TestSyncPostRevParseRunsConcurrently(t *testing.T) {
	root, run := newRepo(t)
	write(t, root, "a.txt", "one\n")
	run("add", "a.txt")
	run("commit", "-qm", "initial")
	write(t, root, "a.txt", "one\nstaged\n")
	run("add", "a.txt")
	write(t, root, "a.txt", "one\nstaged\nunstaged\n")

	trackDir := t.TempDir()
	logFile := filepath.Join(trackDir, "concurrency.log")

	installFakeGitWrapper(t, `
TRACK_DIR=`+strconv.Quote(trackDir)+`
LOG_FILE=`+strconv.Quote(logFile)+`
args="$*"
case "$args" in
  *"rev-parse --path-format=absolute"*|*"rev-parse --show-toplevel"*)
    exec "$REAL_GIT" "$@"
    ;;
  *"status --porcelain=v2"*|*"MERGE_HEAD"*|*"for-each-ref"*|*"remote -v"*|*"diff --numstat"*|*"stash list"*)
    marker="$TRACK_DIR/active.$$"
    : > "$marker"
    sleep 0.12
    count=$(ls -1 "$TRACK_DIR"/active.* 2>/dev/null | wc -l | tr -d ' ')
    printf '%s\n' "$count" >> "$LOG_FILE"
    rm -f "$marker"
    exec "$REAL_GIT" "$@"
    ;;
  *)
    exec "$REAL_GIT" "$@"
    ;;
esac
`)

	start := time.Now()
	s, err := SyncWithOptions(context.Background(), root, SyncOptions{Counts: true, Stashes: true})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("SyncWithOptions failed: %v", err)
	}
	if len(s.Changes) == 0 || s.Staged["a.txt"].Added != 1 || s.Unstaged["a.txt"].Added != 1 {
		t.Fatalf("unexpected sync state: changes=%+v staged=%+v unstaged=%+v", s.Changes, s.Staged, s.Unstaged)
	}

	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read concurrency log: %v", err)
	}
	maxConcurrent := 0
	samples := 0
	for _, line := range strings.Fields(string(raw)) {
		n, err := strconv.Atoi(line)
		if err == nil {
			samples++
			if n > maxConcurrent {
				maxConcurrent = n
			}
		}
	}
	if samples < 7 {
		t.Fatalf("expected at least 7 post-rev-parse git calls, saw %d", samples)
	}
	if maxConcurrent < 4 {
		t.Fatalf("post-rev-parse queries did not run concurrently: peak concurrency = %d (elapsed=%v)", maxConcurrent, elapsed)
	}
	// 7 sequential calls * 120ms = 840ms; parallel should finish far sooner.
	if elapsed > 600*time.Millisecond {
		t.Fatalf("post-rev-parse queries took %v, expected parallel execution well below sequential sum", elapsed)
	}
}

func TestLineCountsRunsConcurrently(t *testing.T) {
	root, run := newRepo(t)
	write(t, root, "a.txt", "one\n")
	run("add", "a.txt")
	run("commit", "-qm", "initial")
	write(t, root, "a.txt", "one\nstaged\n")
	run("add", "a.txt")
	write(t, root, "a.txt", "one\nstaged\nunstaged\n")

	trackDir := t.TempDir()
	logFile := filepath.Join(trackDir, "linecounts.log")

	installFakeGitWrapper(t, `
TRACK_DIR=`+strconv.Quote(trackDir)+`
LOG_FILE=`+strconv.Quote(logFile)+`
case "$*" in
  *"diff --numstat"*)
    marker="$TRACK_DIR/active.$$"
    : > "$marker"
    sleep 0.12
    count=$(ls -1 "$TRACK_DIR"/active.* 2>/dev/null | wc -l | tr -d ' ')
    printf '%s\n' "$count" >> "$LOG_FILE"
    rm -f "$marker"
    exec "$REAL_GIT" "$@"
    ;;
  *)
    exec "$REAL_GIT" "$@"
    ;;
esac
`)

	staged, unstaged := LineCounts(context.Background(), root)
	if staged["a.txt"].Added != 1 || unstaged["a.txt"].Added != 1 {
		t.Fatalf("unexpected line counts: staged=%+v unstaged=%+v", staged, unstaged)
	}

	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read linecounts log: %v", err)
	}
	maxConcurrent := 0
	for _, line := range strings.Fields(string(raw)) {
		if n, err := strconv.Atoi(line); err == nil && n > maxConcurrent {
			maxConcurrent = n
		}
	}
	if maxConcurrent < 2 {
		t.Fatalf("LineCounts staged/unstaged did not overlap: peak concurrency = %d", maxConcurrent)
	}
}

func waitForGoroutines(t *testing.T, baseline int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= baseline+1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("goroutine count did not return to baseline: got %d, baseline %d", runtime.NumGoroutine(), baseline)
}

func TestSyncStatusFailureCancelsSiblingsAndNoGoroutineLeak(t *testing.T) {
	root, run := newRepo(t)
	write(t, root, "a.txt", "one\n")
	run("add", "a.txt")
	run("commit", "-qm", "initial")

	installFakeGitWrapper(t, `
case "$*" in
  *"rev-parse --path-format=absolute"*|*"rev-parse --show-toplevel"*)
    exec "$REAL_GIT" "$@"
    ;;
  *"status --porcelain=v2"*)
    echo "simulated status failure" >&2
    exit 1
    ;;
  *)
    exec sleep 15
    ;;
esac
`)

	runtime.Gosched()
	baseline := runtime.NumGoroutine()

	start := time.Now()
	s, err := SyncWithOptions(context.Background(), root, SyncOptions{Counts: true, Stashes: true})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected error from failing git status")
	}
	if s.Root == "" {
		t.Fatal("expected Root to be populated before status failure")
	}
	if elapsed > 3*time.Second {
		t.Fatalf("SyncWithOptions took %v after status failure; sibling subprocesses were not cancelled promptly", elapsed)
	}
	waitForGoroutines(t, baseline)
}

func TestSyncContextCancellationNoGoroutineLeak(t *testing.T) {
	root, run := newRepo(t)
	write(t, root, "a.txt", "one\n")
	run("add", "a.txt")
	run("commit", "-qm", "initial")

	installFakeGitWrapper(t, `
case "$*" in
  *"rev-parse --path-format=absolute"*|*"rev-parse --show-toplevel"*)
    exec "$REAL_GIT" "$@"
    ;;
  *)
    exec sleep 15
    ;;
esac
`)

	runtime.Gosched()
	baseline := runtime.NumGoroutine()

	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := SyncWithOptions(ctx, root, SyncOptions{Counts: true, Stashes: true})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected cancellation error")
	}
	if elapsed > 3*time.Second {
		t.Fatalf("SyncWithOptions took %v after context cancellation", elapsed)
	}
	waitForGoroutines(t, baseline)
}

func setupBenchRepo(b *testing.B, dirty bool) string {
	b.Helper()
	ctx := context.Background()
	root := b.TempDir()
	run := func(args ...string) {
		b.Helper()
		full := append([]string{"-c", "user.name=See", "-c", "user.email=see@example.com", "-c", "commit.gpgsign=false"}, args...)
		if out, err := Command(ctx, root, full...); err != nil {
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

func BenchmarkSyncClean(b *testing.B) {
	root := setupBenchRepo(b, false)
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		if _, err := Sync(ctx, root, false); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSyncDirty(b *testing.B) {
	root := setupBenchRepo(b, true)
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		if _, err := Sync(ctx, root, true); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSyncWithOptionsClean(b *testing.B) {
	root := setupBenchRepo(b, false)
	ctx := context.Background()
	opts := SyncOptions{Counts: false, Stashes: true}
	b.ResetTimer()
	for b.Loop() {
		if _, err := SyncWithOptions(ctx, root, opts); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSyncWithOptionsDirty(b *testing.B) {
	root := setupBenchRepo(b, true)
	ctx := context.Background()
	opts := SyncOptions{Counts: true, Stashes: true}
	b.ResetTimer()
	for b.Loop() {
		if _, err := SyncWithOptions(ctx, root, opts); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSyncSequentialBaselineClean(b *testing.B) {
	root := setupBenchRepo(b, false)
	ctx := context.Background()
	opts := SyncOptions{Counts: false, Stashes: true}
	b.ResetTimer()
	for b.Loop() {
		if _, err := sequentialSyncBaseline(ctx, root, opts); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSyncSequentialBaselineDirty(b *testing.B) {
	root := setupBenchRepo(b, true)
	ctx := context.Background()
	opts := SyncOptions{Counts: true, Stashes: true}
	b.ResetTimer()
	for b.Loop() {
		if _, err := sequentialSyncBaseline(ctx, root, opts); err != nil {
			b.Fatal(err)
		}
	}
}
