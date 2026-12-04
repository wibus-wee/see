package remote

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"see/internal/fileobs"
	"see/internal/git"
	"see/internal/rangeio"
	"see/internal/search"
	"see/internal/tasks"
	"see/internal/workspace"
)

type pipeRWC struct {
	r *io.PipeReader
	w *io.PipeWriter
}

func (p *pipeRWC) Read(b []byte) (int, error)  { return p.r.Read(b) }
func (p *pipeRWC) Write(b []byte) (int, error) { return p.w.Write(b) }
func (p *pipeRWC) Close() error {
	_ = p.w.Close()
	return p.r.Close()
}

func startTestPair(t *testing.T, motd string) (*Client, func()) {
	t.Helper()
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()

	ctx, cancel := context.WithCancel(context.Background())
	srvDone := make(chan error, 1)
	go func() {
		if motd != "" {
			_, _ = io.WriteString(s2cW, motd)
		}
		srvDone <- Serve(ctx, c2sR, s2cW)
		_ = s2cW.Close()
		_ = c2sR.Close()
	}()

	clientRWC := &pipeRWC{r: s2cR, w: c2sW}
	target := Target{User: "tester", Host: "localhost", Path: "/"}
	client, err := NewClient(ctx, target, clientRWC, DialOptions{})
	if err != nil {
		cancel()
		t.Fatalf("NewClient failed: %v", err)
	}
	cleanup := func() {
		_ = client.Close()
		cancel()
		<-srvDone
	}
	return client, cleanup
}

func TestHandshakeSkipsMOTDNoise(t *testing.T) {
	client, cleanup := startTestPair(t, "Welcome to Ubuntu 24.04 LTS\nLast login: Mon Jan 1\n")
	defer cleanup()

	if client.Info().ProtocolVersion != ProtocolVersion {
		t.Fatalf("unexpected protocol version %d", client.Info().ProtocolVersion)
	}
	if err := client.Ping(context.Background()); err != nil {
		t.Fatalf("Ping failed: %v", err)
	}
}

func TestRemoteFilesystemAndOptimisticSave(t *testing.T) {
	client, cleanup := startTestPair(t, "")
	defer cleanup()

	ctx := context.Background()
	dir := t.TempDir()
	filePath := filepath.Join(dir, "hello.txt")
	if err := os.WriteFile(filePath, []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	root, _, err := client.CanonicalRoot(ctx, dir)
	if err != nil {
		t.Fatalf("CanonicalRoot: %v", err)
	}
	entries, err := client.ReadDir(ctx, root)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "hello.txt" {
		t.Fatalf("unexpected entries: %+v", entries)
	}

	f, _, err := client.ReadFile(ctx, filepath.Join(root, "hello.txt"))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if f.Kind != workspace.Text || f.Text != "hello world\n" {
		t.Fatalf("unexpected ReadFile result: %+v", f)
	}

	// Optimistic save succeeds when disk content matches expectation.
	exp := fileobs.ExpectContent(fileobs.SourceRead, filePath, []byte("hello world\n"))
	if _, _, err := client.WriteFileIfUnchanged(ctx, filePath, []byte("updated\n"), exp, false); err != nil {
		t.Fatalf("WriteFileIfUnchanged expected success: %v", err)
	}

	// External modification triggers fileobs.ErrConditionMismatch.
	if _, _, err := client.WriteFileIfUnchanged(ctx, filePath, []byte("conflict\n"), exp, false); !errors.Is(err, fileobs.ErrConditionMismatch) {
		t.Fatalf("expected ErrConditionMismatch, got %v", err)
	}

	// Explicit overwrite succeeds.
	if _, _, err := client.WriteFileIfUnchanged(ctx, filePath, []byte("forced\n"), exp, true); err != nil {
		t.Fatalf("WriteFileIfUnchanged overwrite failed: %v", err)
	}

	// Create, rename, copy, remove.
	subDir := filepath.Join(root, "sub")
	if err := client.Mkdir(ctx, subDir, false); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	newFile := filepath.Join(subDir, "a.txt")
	if err := client.CreateFile(ctx, newFile, true); err != nil {
		t.Fatalf("CreateFile: %v", err)
	}
	renamed := filepath.Join(subDir, "b.txt")
	if err := client.Rename(ctx, newFile, renamed); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	copied, err := client.Copy(ctx, renamed, root)
	if err != nil {
		t.Fatalf("Copy: %v", err)
	}
	if filepath.Base(copied) != "b.txt" {
		t.Fatalf("unexpected copy destination %q", copied)
	}
	if err := client.Remove(ctx, subDir, true); err != nil {
		t.Fatalf("Remove: %v", err)
	}
}

func TestRemoteRangeIO(t *testing.T) {
	client, cleanup := startTestPair(t, "")
	defer cleanup()

	ctx := context.Background()
	p := filepath.Join(t.TempDir(), "bin.dat")
	payload := bytes.Repeat([]byte("0123456789ABCDEF"), 1024)
	if err := os.WriteFile(p, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	sess, err := client.OpenRange(ctx, p)
	if err != nil {
		t.Fatalf("OpenRange: %v", err)
	}
	buf, eof, err := sess.ReadAt(ctx, 16, 16)
	if err != nil || eof || string(buf) != "0123456789ABCDEF" {
		t.Fatalf("ReadAt got (%q, eof=%v, err=%v)", string(buf), eof, err)
	}
	off, found, err := sess.Scan(ctx, 10, []byte("ABCDEF"))
	if err != nil || !found || off != 10 {
		t.Fatalf("Scan got (%d, %v, %v)", off, found, err)
	}

	// Changing file size invalidates range session with rangeio.ErrChanged.
	if err := os.WriteFile(p, []byte("short"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := sess.ReadAt(ctx, 0, 16); !errors.Is(err, rangeio.ErrChanged) {
		t.Fatalf("expected rangeio.ErrChanged, got %v", err)
	}
}

func TestRemoteWatchDetectsChanges(t *testing.T) {
	client, cleanup := startTestPair(t, "")
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	dir := t.TempDir()
	w, err := client.Watch(ctx, dir, nil, false)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	defer w.Close()

	// Create a new file and verify watcher emits WatchCreate.
	if err := os.WriteFile(filepath.Join(dir, "created.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	evs, err := w.Next(ctx)
	if err != nil {
		t.Fatalf("Watch.Next: %v", err)
	}
	found := false
	for _, ev := range evs {
		if ev.Path == "created.txt" && ev.Kind == WatchCreate {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected WatchCreate for created.txt, got %+v", evs)
	}
}

func TestRemoteGitRunnerEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	client, cleanup := startTestPair(t, "")
	defer cleanup()

	dir := t.TempDir()
	runLocalGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	runLocalGit("init")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runLocalGit("add", "main.go")
	runLocalGit("commit", "-m", "initial commit")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n// edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := git.WithRunner(context.Background(), client.GitRunner())
	repos, err := git.DiscoverRepositories(ctx, dir)
	if err != nil || len(repos) != 1 {
		t.Fatalf("DiscoverRepositories = (%v, %v)", repos, err)
	}
	st, err := git.Sync(ctx, dir, true)
	if err != nil {
		t.Fatalf("git.Sync over remote failed: %v", err)
	}
	if len(st.Changes) != 1 || st.Changes[0].Path != "main.go" {
		t.Fatalf("unexpected changes: %+v", st.Changes)
	}
	patch, err := git.ChangePatch(ctx, dir, "main.go", false, false)
	if err != nil || !strings.Contains(string(patch), "+// edited") {
		t.Fatalf("ChangePatch got (%q, %v)", string(patch), err)
	}
}

func TestRemoteSearchAndReplace(t *testing.T) {
	if _, err := search.FindRipgrep(""); err != nil {
		t.Skip("ripgrep not installed")
	}
	client, cleanup := startTestPair(t, "")
	defer cleanup()

	ctx := context.Background()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("alpha needle beta\nsecond needle\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	files, truncated, err := client.ListFiles(ctx, dir, 100, search.IgnoreFileOptions{}, nil)
	if err != nil || truncated || len(files) != 1 || files[0] != "note.txt" {
		t.Fatalf("ListFiles got (%v, truncated=%v, err=%v)", files, truncated, err)
	}

	var matched []search.File
	stats, err := client.Search(ctx, dir, search.Options{Query: "needle"}, nil, func(f search.File) {
		matched = append(matched, f)
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if stats.Matches != 2 || len(matched) != 1 || len(matched[0].Matches) != 2 {
		t.Fatalf("unexpected search results: stats=%+v matched=%+v", stats, matched)
	}

	// ReplaceFile uses preserved SHA-256 lineHash across RPC!
	relPath, err := filepath.Rel(dir, matched[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	count, err := client.ReplaceFile(ctx, dir, filepath.ToSlash(relPath), matched[0].Matches, "FOUND")
	if err != nil || count != 2 {
		t.Fatalf("ReplaceFile got (%d, %v)", count, err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "alpha FOUND beta\nsecond FOUND\n" {
		t.Fatalf("unexpected replaced content: %q", string(got))
	}

	// Repeating replace with stale matches fails with search.ErrStaleMatches.
	if _, err := client.ReplaceFile(ctx, dir, filepath.ToSlash(relPath), matched[0].Matches, "AGAIN"); !errors.Is(err, search.ErrStaleMatches) {
		t.Fatalf("expected ErrStaleMatches, got %v", err)
	}
}

func TestRemoteTaskRunStreamsOutput(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not installed")
	}
	client, cleanup := startTestPair(t, "")
	defer cleanup()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/remotetest\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main_test.go"), []byte("package main\nimport \"testing\"\nfunc TestRemotePass(t *testing.T) { t.Log(\"remote-ok\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var out tasks.Output
	if err := client.RunTask(context.Background(), dir, tasks.Test, &out); err != nil {
		text, _ := out.Snapshot()
		t.Fatalf("RunTask failed: %v\noutput:\n%s", err, text)
	}
	text, _ := out.Snapshot()
	if !strings.Contains(text, "ok") {
		t.Fatalf("expected go test output, got %q", text)
	}
}

func TestDialSSHWithWrapperAndMissingBinaryError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell wrapper requires Unix")
	}
	// Verify DialSSH captures redacted stderr and produces an actionable error
	// when the remote host reports that `see` is not installed.
	dir := t.TempDir()
	fakeSSH := filepath.Join(dir, "fake-ssh")
	script := "#!/bin/sh\necho 'sh: see: command not found' >&2\nexit 127\n"
	if err := os.WriteFile(fakeSSH, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	target := Target{User: "alice", Host: "devbox", Path: "/srv/app"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := DialSSH(ctx, target, DialOptions{SSHBinary: fakeSSH})
	if err == nil {
		t.Fatal("expected DialSSH to fail when remote see is missing")
	}
	if !errors.Is(err, ErrRemoteBinaryNotFound) {
		t.Fatalf("expected ErrRemoteBinaryNotFound, got: %v", err)
	}
	if !strings.Contains(err.Error(), "alice@devbox") {
		t.Fatalf("unexpected error message: %v", err)
	}
}

func TestFormatSSHErrorClassification(t *testing.T) {
	target := Target{User: "alice", Host: "devbox", Path: "/srv/app"}
	cases := []struct {
		name   string
		target Target
		err    error
		stderr string
		want   error
	}{
		{
			name:   "missing see on PATH",
			target: target,
			err:    io.EOF,
			stderr: "sh: 1: see: not found",
			want:   ErrRemoteBinaryNotFound,
		},
		{
			name:   "missing custom binary",
			target: Target{User: "alice", Host: "devbox", Path: "/srv/app", Binary: "/opt/see"},
			err:    io.EOF,
			stderr: "sh: /opt/see: No such file or directory",
			want:   ErrRemoteBinaryNotFound,
		},
		{
			name:   "unreachable host DNS",
			target: target,
			err:    io.EOF,
			stderr: "ssh: Could not resolve hostname devbox: nodename nor servname provided, or not known",
			want:   ErrRemoteUnreachable,
		},
		{
			name:   "unreachable timeout",
			target: target,
			err:    context.DeadlineExceeded,
			stderr: "",
			want:   ErrRemoteUnreachable,
		},
		{
			name:   "connection refused",
			target: target,
			err:    io.EOF,
			stderr: "ssh: connect to host devbox port 22: Connection refused",
			want:   ErrRemoteUnreachable,
		},
		{
			name:   "auth failed",
			target: target,
			err:    io.EOF,
			stderr: "alice@devbox: Permission denied (publickey).",
			want:   ErrRemoteAuthFailed,
		},
	}
	for _, tc := range cases {
		got := formatSSHError(tc.target, tc.err, tc.stderr)
		if !errors.Is(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestRemoteWriteCheckedExpectMissingAndIncomparable(t *testing.T) {
	client, cleanup := startTestPair(t, "")
	defer cleanup()

	ctx := context.Background()
	dir := t.TempDir()
	target := filepath.Join(dir, "newfile.txt")

	// 1. Create-if-absent succeeds when the file does not exist yet.
	expectMissing := fileobs.Missing(fileobs.SourceRead, target, time.Now())
	if _, _, err := client.WriteFileIfUnchanged(ctx, target, []byte("created\n"), expectMissing, false); err != nil {
		t.Fatalf("create-if-absent failed: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "created\n" {
		t.Fatalf("created file content = (%q, %v)", string(got), err)
	}

	// 2. Repeating create-if-absent MUST fail with ErrConditionMismatch (never silently overwrite).
	if _, _, err := client.WriteFileIfUnchanged(ctx, target, []byte("clobbered\n"), expectMissing, false); !errors.Is(err, fileobs.ErrConditionMismatch) {
		t.Fatalf("expected ErrConditionMismatch for existing file under ExpectMissing, got %v", err)
	}
	got, _ = os.ReadFile(target)
	if string(got) != "created\n" {
		t.Fatalf("existing file was overwritten under ExpectMissing: %q", string(got))
	}

	// 3. Zero or stat-only observation (no content digest) MUST fail with ErrIncomparableIdentity.
	if _, _, err := client.WriteFileIfUnchanged(ctx, target, []byte("clobbered\n"), fileobs.Observation{}, false); !errors.Is(err, fileobs.ErrIncomparableIdentity) {
		t.Fatalf("expected ErrIncomparableIdentity for zero observation, got %v", err)
	}
	statOnly, err := fileobs.ObservePath(fileobs.SourceRead, target)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.WriteFileIfUnchanged(ctx, target, []byte("clobbered\n"), statOnly, false); !errors.Is(err, fileobs.ErrIncomparableIdentity) {
		t.Fatalf("expected ErrIncomparableIdentity for stat-only observation, got %v", err)
	}
	got, _ = os.ReadFile(target)
	if string(got) != "created\n" {
		t.Fatalf("existing file was overwritten under digest-less observation: %q", string(got))
	}

	// 4. Explicit overwrite still works even without an expectation digest.
	if _, _, err := client.WriteFileIfUnchanged(ctx, target, []byte("forced\n"), fileobs.Observation{}, true); err != nil {
		t.Fatalf("explicit overwrite failed: %v", err)
	}
	got, _ = os.ReadFile(target)
	if string(got) != "forced\n" {
		t.Fatalf("explicit overwrite content = %q", string(got))
	}
}

func TestRemoteCopyRejectsCollisionAndSelfCycle(t *testing.T) {
	client, cleanup := startTestPair(t, "")
	defer cleanup()

	ctx := context.Background()
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "folder")
	subDir := filepath.Join(srcDir, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	srcFile := filepath.Join(dir, "a.txt")
	dstDir := filepath.Join(dir, "dest")
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srcFile, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Copying a folder into itself or a descendant must fail instead of recursing forever.
	if _, err := client.Copy(ctx, srcDir, subDir); err == nil || !strings.Contains(err.Error(), "into itself") {
		t.Fatalf("expected self-copy cycle error, got %v", err)
	}
	if _, err := client.Copy(ctx, srcDir, srcDir); err == nil || !strings.Contains(err.Error(), "into itself") {
		t.Fatalf("expected direct self-copy error, got %v", err)
	}

	// First copy succeeds; second copy to same destination must fail with os.ErrExist (matching local copyEntry).
	copied, err := client.Copy(ctx, srcFile, dstDir)
	if err != nil || copied != filepath.Join(dstDir, "a.txt") {
		t.Fatalf("first Copy = (%q, %v)", copied, err)
	}
	if _, err := client.Copy(ctx, srcFile, dstDir); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected os.ErrExist on collision, got %v", err)
	}
}

func TestRemoteGitCompareBranchWithNonEmptyUntrackedFile(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	client, cleanup := startTestPair(t, "")
	defer cleanup()

	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init")
	if err := os.WriteFile(filepath.Join(dir, "tracked.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "tracked.txt")
	runGit("commit", "-m", "initial")

	// Add a non-empty untracked file: git diff --no-index exits 1 with diff output.
	if err := os.WriteFile(filepath.Join(dir, "untracked.txt"), []byte("hello untracked\nline 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := git.WithRunner(context.Background(), client.GitRunner())
	diff, err := git.CompareBranch(ctx, dir, "HEAD")
	if err != nil {
		t.Fatalf("CompareBranch over remote runner failed on non-empty untracked file: %v", err)
	}
	var found bool
	for _, f := range diff.Files {
		if f.Path == "untracked.txt" {
			found = true
			if f.Added != 2 {
				t.Fatalf("untracked.txt added = %d, want 2", f.Added)
			}
		}
	}
	if !found {
		t.Fatalf("untracked.txt missing from CompareBranch result: %+v", diff.Files)
	}
}

func TestRemoteListFilesHonorsExcludeAndIgnoreOptions(t *testing.T) {
	if _, err := search.FindRipgrep(""); err != nil {
		t.Skip("ripgrep not installed")
	}
	client, cleanup := startTestPair(t, "")
	defer cleanup()

	ctx := context.Background()
	dir := t.TempDir()
	// Ripgrep only applies .gitignore inside a Git repository.
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("ignored.txt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignored.txt"), []byte("ignored\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "generated"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "generated", "out.txt"), []byte("gen\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// ExcludePatterns filters out generated/** while honoring .gitignore by default.
	files, _, err := client.ListFiles(ctx, dir, 100, search.IgnoreFileOptions{}, map[string]bool{"**/generated": true})
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	if len(files) != 1 || files[0] != "keep.txt" {
		t.Fatalf("expected only [keep.txt] with exclude+gitignore, got %v", files)
	}

	// Setting All: true disables .gitignore while still honoring ExcludePatterns.
	files, _, err = client.ListFiles(ctx, dir, 100, search.IgnoreFileOptions{All: true}, map[string]bool{"**/generated": true})
	if err != nil {
		t.Fatalf("ListFiles(All:true): %v", err)
	}
	var sawIgnored, sawGenerated bool
	for _, f := range files {
		if f == "ignored.txt" {
			sawIgnored = true
		}
		if strings.Contains(f, "generated") {
			sawGenerated = true
		}
	}
	if !sawIgnored {
		t.Fatalf("expected ignored.txt when IgnoreFileOptions{All: true}, got %v", files)
	}
	if sawGenerated {
		t.Fatalf("expected generated/** to stay excluded, got %v", files)
	}
}

func TestRemoteResolveTargetDirAndFile(t *testing.T) {
	client, cleanup := startTestPair(t, "")
	defer cleanup()

	ctx := context.Background()
	dir := t.TempDir()
	file := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(file, []byte("# notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	resolvedDir, _, isDir, err := client.ResolveTarget(ctx, dir)
	if err != nil || !isDir || resolvedDir != filepath.Clean(dir) {
		t.Fatalf("ResolveTarget(dir) = (%q, isDir=%v, err=%v)", resolvedDir, isDir, err)
	}

	resolvedFile, _, isDir, err := client.ResolveTarget(ctx, file)
	if err != nil || isDir || resolvedFile != filepath.Clean(file) {
		t.Fatalf("ResolveTarget(file) = (%q, isDir=%v, err=%v)", resolvedFile, isDir, err)
	}

	if _, _, _, err := client.ResolveTarget(ctx, filepath.Join(dir, "missing.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ResolveTarget(missing) err = %v, want os.ErrNotExist", err)
	}
}
