package remote

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"see/internal/fileobs"
	"see/internal/git"
	"see/internal/rangeio"
	"see/internal/search"
	"see/internal/workspace"
)

// TestDockerSSHRemoteEndToEnd verifies the full SSH remote stack against a
// live Linux container running sshd and the cross-compiled `see` binary.
// Set SEE_DOCKER_SSH_TARGET (e.g. ssh://tester@127.0.0.1:2222/workspace/demo)
// and optionally SEE_DOCKER_SSH_BIN (an ssh wrapper passing the test key).
func TestDockerSSHRemoteEndToEnd(t *testing.T) {
	rawTarget := os.Getenv("SEE_DOCKER_SSH_TARGET")
	if rawTarget == "" {
		t.Skip("set SEE_DOCKER_SSH_TARGET to run live Docker SSH end-to-end tests")
	}
	target, err := ParseTarget(rawTarget)
	if err != nil {
		t.Fatalf("ParseTarget(%q): %v", rawTarget, err)
	}
	sshBin := os.Getenv("SEE_DOCKER_SSH_BIN")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	client, err := DialSSH(ctx, target, DialOptions{SSHBinary: sshBin})
	if err != nil {
		t.Fatalf("DialSSH(%s): %v", target.URI(), err)
	}
	defer client.Close()

	// 1. Handshake & server capabilities on Linux container.
	info := client.Info()
	t.Logf("connected to remote host=%s os=%s/%s home=%s git=%v rg=%v", info.Hostname, info.GOOS, info.GOARCH, info.HomeDir, info.HasGit, info.HasRipgrep)
	if info.GOOS != "linux" {
		t.Fatalf("expected linux remote server, got %q", info.GOOS)
	}
	if !info.HasGit || !info.HasRipgrep {
		t.Fatalf("expected git and ripgrep in Docker host, got git=%v rg=%v", info.HasGit, info.HasRipgrep)
	}

	// 2. CanonicalRoot (absolute path and ~/ symlink expansion).
	root, realRoot, err := client.CanonicalRoot(ctx, target.Path)
	if err != nil {
		t.Fatalf("CanonicalRoot(%q): %v", target.Path, err)
	}
	t.Logf("CanonicalRoot(%q) -> root=%q realRoot=%q", target.Path, root, realRoot)
	homeRoot, homeReal, err := client.CanonicalRoot(ctx, "~/demo")
	if err != nil {
		t.Fatalf("CanonicalRoot(~/demo): %v", err)
	}
	if homeReal != realRoot {
		t.Fatalf("~/demo realRoot=%q, want %q (homeRoot=%q)", homeReal, realRoot, homeRoot)
	}

	// 3. ReadDir & ReadFile.
	entries, err := client.ReadDir(ctx, root)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name)
	}
	t.Logf("ReadDir entries: %v", names)
	if len(entries) < 3 {
		t.Fatalf("expected at least 3 files in %q, got %v", root, names)
	}

	mainPath := root + "/main.go"
	f, _, err := client.ReadFile(ctx, mainPath)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", mainPath, err)
	}
	if f.Kind != workspace.Text || !strings.Contains(f.Text, "hello from docker") {
		t.Fatalf("unexpected ReadFile content: %+v", f)
	}

	// 4. Optimistic save + conflict detection + overwrite.
	exp := fileobs.ExpectContent(fileobs.SourceRead, mainPath, []byte(f.Text))
	updated := strings.Replace(f.Text, "hello from docker", "edited over real ssh", 1)
	if _, _, err := client.WriteFileIfUnchanged(ctx, mainPath, []byte(updated), exp, false); err != nil {
		t.Fatalf("WriteFileIfUnchanged failed: %v", err)
	}
	// Stale expectation must fail with fileobs.ErrConditionMismatch.
	if _, _, err := client.WriteFileIfUnchanged(ctx, mainPath, []byte("stale write\n"), exp, false); !errors.Is(err, fileobs.ErrConditionMismatch) {
		t.Fatalf("expected ErrConditionMismatch on stale write, got %v", err)
	}

	// 5. File mutations + live remote Watch over SSH!
	w, err := client.Watch(ctx, root, nil, false)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	defer w.Close()

	watchedFile := root + "/watched_over_ssh.txt"
	if err := client.CreateFile(ctx, watchedFile, true); err != nil {
		t.Fatalf("CreateFile: %v", err)
	}
	watchCtx, watchCancel := context.WithTimeout(ctx, 5*time.Second)
	evs, err := w.Next(watchCtx)
	watchCancel()
	if err != nil {
		t.Fatalf("Watch.Next over SSH failed: %v", err)
	}
	sawCreate := false
	for _, ev := range evs {
		if ev.Path == "watched_over_ssh.txt" && ev.Kind == WatchCreate {
			sawCreate = true
		}
	}
	if !sawCreate {
		t.Fatalf("expected WatchCreate for watched_over_ssh.txt, got %+v", evs)
	}

	renamedFile := root + "/renamed_over_ssh.txt"
	if err := client.Rename(ctx, watchedFile, renamedFile); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if err := client.Remove(ctx, renamedFile, false); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	// 6. RangeIO (hex preview reads & scan + ErrChanged).
	readmePath := root + "/README.md"
	rs, err := client.OpenRange(ctx, readmePath)
	if err != nil {
		t.Fatalf("OpenRange: %v", err)
	}
	chunk, _, err := rs.ReadAt(ctx, 0, 14)
	if err != nil || string(chunk) != "# Demo Project" {
		t.Fatalf("RangeSession.ReadAt got (%q, %v)", string(chunk), err)
	}
	off, found, err := rs.Scan(ctx, 0, []byte("needle two"))
	if err != nil || !found || off <= 0 {
		t.Fatalf("RangeSession.Scan got (%d, %v, %v)", off, found, err)
	}

	// 7. Search, ListFiles, and ReplaceFile via remote ripgrep.
	files, _, err := client.ListFiles(ctx, root, 100, search.IgnoreFileOptions{}, nil)
	if err != nil || len(files) < 3 {
		t.Fatalf("ListFiles got (%v, %v)", files, err)
	}
	var matched []search.File
	stats, err := client.Search(ctx, root, search.Options{Query: "needle"}, nil, func(sf search.File) {
		matched = append(matched, sf)
	})
	if err != nil || stats.Matches != 2 || len(matched) != 1 {
		t.Fatalf("Search got stats=%+v matched=%+v err=%v", stats, matched, err)
	}
	relPath := strings.TrimPrefix(matched[0].Path, root+"/")
	n, err := client.ReplaceFile(ctx, root, relPath, matched[0].Matches, "REPLACED")
	if err != nil || n != 2 {
		t.Fatalf("ReplaceFile(%q) got (%d, %v)", relPath, n, err)
	}
	// Verify RangeSession now detects the change to README.md!
	if _, _, err := rs.ReadAt(ctx, 0, 8); !errors.Is(err, rangeio.ErrChanged) {
		t.Fatalf("expected rangeio.ErrChanged after ReplaceFile, got %v", err)
	}

	// 8. Git over SSH via git.WithRunner.
	gitCtx := git.WithRunner(ctx, client.GitRunner())
	repos, err := git.DiscoverRepositories(gitCtx, root)
	if err != nil || len(repos) != 1 || repos[0] != root {
		t.Fatalf("DiscoverRepositories got (%v, %v)", repos, err)
	}
	st, err := git.Sync(gitCtx, root, true)
	if err != nil {
		t.Fatalf("git.Sync over SSH: %v", err)
	}
	if len(st.Changes) < 2 {
		t.Fatalf("expected modified main.go and README.md in git status, got %+v", st.Changes)
	}
	patch, err := git.ChangePatch(gitCtx, root, "main.go", false, false)
	if err != nil || !strings.Contains(string(patch), "+	fmt.Println(\"edited over real ssh\")") {
		t.Fatalf("git.ChangePatch over SSH got (%q, %v)", string(patch), err)
	}
	if _, err := git.Command(gitCtx, root, "add", "main.go", "README.md"); err != nil {
		t.Fatalf("git add over SSH: %v", err)
	}
	if _, err := git.Command(gitCtx, root, "commit", "-m", "committed over ssh"); err != nil {
		t.Fatalf("git commit over SSH: %v", err)
	}
	stAfter, err := git.Sync(gitCtx, root, false)
	if err != nil || len(stAfter.Changes) != 0 {
		t.Fatalf("expected clean git repo after commit over SSH, got changes=%+v err=%v", stAfter.Changes, err)
	}
}
