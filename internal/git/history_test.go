package git

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func newRepo(t *testing.T, initOpts ...string) (string, func(args ...string) string) {
	t.Helper()
	// GIT_AUTHOR_* and GIT_COMMITTER_* exported by the caller's shell
	// override the -c flags below, so the tests pin them too.
	for _, kv := range [][2]string{
		{"GIT_AUTHOR_NAME", "See"}, {"GIT_AUTHOR_EMAIL", "see@example.com"},
		{"GIT_COMMITTER_NAME", "See"}, {"GIT_COMMITTER_EMAIL", "see@example.com"},
	} {
		t.Setenv(kv[0], kv[1])
	}
	// A GIT_DIR or GIT_WORK_TREE the shell exported would send commands
	// elsewhere, and GIT_CONFIG_KEY_*/GIT_CONFIG_VALUE_* would inject
	// config; git has no way to empty them, so unset and restore.
	for _, v := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_CONFIG_COUNT"} {
		if old, ok := os.LookupEnv(v); ok {
			t.Cleanup(func() { os.Setenv(v, old) })
		}
		os.Unsetenv(v)
	}
	for _, v := range os.Environ() {
		if name, _, ok := strings.Cut(v, "="); ok && (strings.HasPrefix(name, "GIT_CONFIG_KEY_") || strings.HasPrefix(name, "GIT_CONFIG_VALUE_")) {
			if old, ok := os.LookupEnv(name); ok {
				t.Cleanup(func() { os.Setenv(name, old) })
			}
			os.Unsetenv(name)
		}
	}
	root := t.TempDir()
	ctx := context.Background()
	run := func(args ...string) string {
		t.Helper()
		args = append([]string{"-c", "user.name=See", "-c", "user.email=see@example.com", "-c", "commit.gpgsign=false", "-c", "tag.gpgSign=false", "-c", "init.defaultBranch=main"}, args...)
		out, err := Command(ctx, root, args...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return string(out)
	}
	run(append([]string{"init", "-q"}, initOpts...)...)
	return root, run
}

func write(t *testing.T, root, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBranchesSwitchAndCreate(t *testing.T) {
	root, run := newRepo(t)
	ctx := context.Background()
	write(t, root, "a", "a\n")
	run("add", "a")
	run("commit", "-qm", "first")
	run("branch", "feature")
	// A remote branch, as a fetch leaves it.
	run("remote", "add", "origin", "https://example.com/r.git")
	run("update-ref", "refs/remotes/origin/topic", "HEAD")
	run("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/topic")

	bs, err := Branches(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, b := range bs {
		names = append(names, b.Name)
	}
	if !slices.Equal(names, []string{"main", "feature", "origin/topic"}) {
		t.Fatalf("branches %v", names)
	}
	if i := slices.IndexFunc(bs, func(b Branch) bool { return b.Current }); i < 0 || bs[i].Name != "main" {
		t.Fatalf("current: %+v", bs)
	}

	if err := Switch(ctx, root, Branch{Name: "feature"}, bs); err != nil {
		t.Fatal(err)
	}
	if _, b, _, _ := Read(ctx, root); b != "feature" {
		t.Fatalf("on %q after switching to feature", b)
	}
	// A remote branch checks out as a local one tracking it.
	if err := Switch(ctx, root, Branch{Name: "origin/topic", Remote: true}, bs); err != nil {
		t.Fatal(err)
	}
	bs, _ = Branches(ctx, root)
	i := slices.IndexFunc(bs, func(b Branch) bool { return b.Name == "topic" })
	if i < 0 || !bs[i].Current || bs[i].Upstream != "origin/topic" {
		t.Fatalf("topic: %+v", bs)
	}

	if err := CreateBranch(ctx, root, "bad..name"); err == nil {
		t.Fatal("made a branch of an invalid name")
	}
	if err := CreateBranch(ctx, root, "new/one"); err != nil {
		t.Fatal(err)
	}
	if _, b, _, _ := Read(ctx, root); b != "new/one" {
		t.Fatalf("on %q after creating new/one", b)
	}
}

func TestLogIncludesDivergedUpstreamWithoutOtherBranches(t *testing.T) {
	root, run := newRepo(t)
	ctx := context.Background()
	run("commit", "--allow-empty", "-qm", "common")
	run("remote", "add", "origin", "https://example.com/repo.git")
	run("switch", "-qc", "upstream")
	run("commit", "--allow-empty", "-qm", "incoming")
	incoming := strings.TrimSpace(run("rev-parse", "HEAD"))
	run("update-ref", "refs/remotes/origin/main", incoming)
	run("switch", "-q", "main")
	run("branch", "--set-upstream-to=origin/main")
	run("commit", "--allow-empty", "-qm", "outgoing")
	outgoing := strings.TrimSpace(run("rev-parse", "HEAD"))
	run("switch", "-qc", "unrelated")
	run("commit", "--allow-empty", "-qm", "unrelated work")
	run("switch", "-q", "main")
	commits, err := Log(ctx, root, false, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var subjects []string
	for _, cm := range commits {
		subjects = append(subjects, cm.Subject)
	}
	slices.Sort(subjects)
	if !slices.Equal(subjects, []string{"common", "incoming", "outgoing"}) {
		t.Fatalf("current branch history = %v", subjects)
	}
	if got := Incoming(ctx, root); len(got) != 1 || !got[incoming] {
		t.Fatalf("incoming = %v", got)
	}
	if got := Unpushed(ctx, root); len(got) != 1 || !got[outgoing] {
		t.Fatalf("outgoing = %v", got)
	}
	run("branch", "--unset-upstream")
	commits, err = Log(ctx, root, false, 0, 100)
	if err != nil || len(commits) != 2 || len(Incoming(ctx, root)) != 0 {
		t.Fatalf("history without upstream = %+v, %v", commits, err)
	}
}

func TestLogGraphAndShow(t *testing.T) {
	root, run := newRepo(t)
	ctx := context.Background()
	write(t, root, "a", "a\n")
	run("add", "a")
	run("commit", "-qm", "first")
	run("switch", "-qc", "side")
	write(t, root, "b", "b\n")
	run("add", "b")
	run("commit", "-qm", "side work")
	run("switch", "-q", "main")
	write(t, root, "a", "a\nmore\n")
	run("commit", "-qam", "main work")
	run("merge", "-q", "--no-ff", "-m", "merge side", "side")

	commits, err := Log(ctx, root, false, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var subjects []string
	for _, c := range commits {
		subjects = append(subjects, c.Subject)
	}
	if len(commits) != 4 || subjects[0] != "merge side" || subjects[3] != "first" {
		t.Fatalf("subjects %q", subjects)
	}
	if !slices.Equal(commits[0].Refs, []string{"HEAD", "main"}) {
		t.Fatalf("refs %q", commits[0].Refs)
	}
	Graph(commits, nil)
	page1, err := Log(ctx, root, false, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	page2, err := Log(ctx, root, false, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	lanes := Graph(page1, nil)
	Graph(page2, lanes)
	paged := append(page1, page2...)
	for i, commit := range paged {
		want := commits[i]
		if commit.Hash != want.Hash || commit.Lane != want.Lane || !slices.Equal(commit.Before, want.Before) || !slices.Equal(commit.After, want.After) {
			t.Fatalf("page boundary changed topology for %s: %+v vs %+v", commit.Short, commit, want)
		}
	}
	// The merge opens a second lane. Side work's parent waits in it, so
	// the first commit ends there, with one line per parent and no hash
	// waiting in two lanes at once.
	if commits[0].Lane != 0 || len(commits[0].After) != 2 {
		t.Fatalf("merge: lane %d, after %q", commits[0].Lane, commits[0].After)
	}
	last := commits[3]
	if last.Lane != 1 || len(last.After) != 0 {
		t.Fatalf("first: lane %d, after %q", last.Lane, last.After)
	}

	d, err := Show(ctx, root, commits[3].Hash)
	if err != nil || d.Body != "first" || len(d.Files) != 1 || d.Files[0].Path != "a" || d.Files[0].Added != 1 {
		t.Fatalf("first: %+v %v", d, err)
	}
	main := commits[slices.IndexFunc(commits, func(c Commit) bool { return c.Subject == "main work" })]
	patch, err := CommitFileDiff(ctx, root, main.Hash, FileStat{Path: "a"})
	if err != nil || !slices.Contains(splitLines(string(patch)), "+more") {
		t.Fatalf("patch %q %v", patch, err)
	}
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := range len(s) {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return out
}

// LogFile reads the commits that changed a file, following its
// renames; Resolve names a revision's hash, CommitBefore the newest
// commit at or before a date.
func TestLogFileResolveAndCommitBefore(t *testing.T) {
	root, run := newRepo(t)
	ctx := context.Background()
	write(t, root, "old", "a\n")
	write(t, root, "other", "o\n")
	run("add", ".")
	run("commit", "-qm", "first")
	run("mv", "old", "new")
	run("commit", "-qm", "renamed")
	write(t, root, "new", "a\nb\n")
	run("commit", "-qam", "more")

	commits, err := LogFile(ctx, root, false, 0, 100, "new")
	if err != nil {
		t.Fatal(err)
	}
	var subjects []string
	for _, cm := range commits {
		subjects = append(subjects, cm.Subject)
	}
	if !slices.Equal(subjects, []string{"more", "renamed", "first"}) {
		t.Fatalf("the file's history, rename followed: %q", subjects)
	}
	commits, err = LogFile(ctx, root, false, 0, 100, "other")
	if err != nil || len(commits) != 1 || commits[0].Subject != "first" {
		t.Fatalf("other's history: %+v, %v", commits, err)
	}

	hash := strings.TrimSpace(run("rev-parse", "HEAD"))
	if got := Resolve(ctx, root, "HEAD"); got != hash {
		t.Fatalf("HEAD = %q, not %q", got, hash)
	}
	if got := Resolve(ctx, root, "no-such-ref"); got != "" {
		t.Fatalf("no-such-ref = %q", got)
	}
	today := time.Now().Format(time.DateOnly)
	if got, err := CommitBefore(ctx, root, today); err != nil || got != hash {
		t.Fatalf("before %s = %q, %v", today, got, err)
	}
	if got, err := CommitBefore(ctx, root, "2000-01-01"); err != nil || got != "" {
		t.Fatalf("before 2000 = %q, %v", got, err)
	}
	if _, err := CommitBefore(ctx, root, "not a date"); err == nil {
		t.Fatal("a bad date is an error")
	}
}

func TestParseNumstatRename(t *testing.T) {
	files := ParseNumstat([]byte("1\t2\ta.go\x00-\t-\t\x00old.png\x00new.png\x00"))
	if len(files) != 2 || files[0].Path != "a.go" || files[0].Deleted != 2 ||
		files[1].Path != "new.png" || files[1].OldPath != "old.png" || files[1].Added != -1 {
		t.Fatalf("%+v", files)
	}
}

func TestParseNumstatIgnoresLeadingWarningLines(t *testing.T) {
	out := []byte("warning: in the working copy of 'a.txt', LF will be replaced by CRLF the next time Git touches it\n1\t0\ta.txt\x00-\t-\tbin.dat\x00")
	files := ParseNumstat(out)
	if len(files) != 2 {
		t.Fatalf("got %d files, want 2: %+v", len(files), files)
	}
	if files[0].Path != "a.txt" || files[0].Added != 1 || files[0].Deleted != 0 {
		t.Fatalf("unexpected first file: %+v", files[0])
	}
	if files[1].Path != "bin.dat" || files[1].Added != -1 || files[1].Deleted != -1 {
		t.Fatalf("unexpected binary file: %+v", files[1])
	}
}

func TestCoAuthorsFromTheLog(t *testing.T) {
	root, run := newRepo(t)
	run("commit", "-q", "--allow-empty", "-m", "pair\n\nCo-authored-by: Ada <ada@x.org>\nCo-Authored-By: Bob <bob@x.org>\nco-authored-by: Ada again <ADA@x.org>\nCo-authored-by: See <see@example.com>")
	commits, err := Log(context.Background(), root, false, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	got := commits[0].CoAuthors
	if len(got) != 2 || got[0] != (Person{"Ada", "ada@x.org"}) || got[1] != (Person{"Bob", "bob@x.org"}) {
		t.Fatalf("co-authors %+v, subject %q", got, commits[0].Subject)
	}
}

// CommitPatch is the patch of every file of a commit, with a few lines
// of context, the first commit's against the empty tree.
func TestCommitPatch(t *testing.T) {
	root, run := newRepo(t)
	ctx := context.Background()
	write(t, root, "a", "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n")
	run("add", "a")
	run("commit", "-qm", "first")
	write(t, root, "a", "1\n2\n3\n4\n5\n6\n7\n8\n9\nten\n")
	write(t, root, "b", "b\n")
	run("add", ".")
	run("commit", "-qm", "second")
	out, err := CommitPatch(ctx, root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{"diff --git a/a b/a", "-10", "+ten", "diff --git a/b b/b", "+b"} {
		if !strings.Contains(s, want) {
			t.Fatalf("no %q in\n%s", want, s)
		}
	}
	if strings.Contains(s, " 2\n") {
		t.Fatalf("the whole file, not a few lines around the change:\n%s", s)
	}
	out, err = CommitPatch(ctx, root, "HEAD~1")
	if err != nil || !strings.Contains(string(out), "+1\n") {
		t.Fatalf("first commit: %v\n%s", err, out)
	}
}

func TestDeleteBranchAndTag(t *testing.T) {
	root, run := newRepo(t)
	ctx := context.Background()
	run("commit", "--allow-empty", "-qm", "first")
	run("branch", "feature")
	run("tag", "v1.0")

	if err := DeleteBranch(ctx, root, "main"); err == nil {
		t.Fatal("deleted the current branch")
	}
	if err := DeleteBranch(ctx, root, "feature"); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(run("branch", "--list", "feature")); got != "" {
		t.Fatalf("branch remains: %q", got)
	}
	if err := DeleteTag(ctx, root, "v1.0"); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(run("tag", "--list", "v1.0")); got != "" {
		t.Fatalf("tag remains: %q", got)
	}
}

func TestDeleteRemoteBranch(t *testing.T) {
	root, run := newRepo(t)
	ctx := context.Background()
	run("commit", "--allow-empty", "-qm", "first")
	run("branch", "feature")
	remote := t.TempDir()
	run("init", "--bare", "-q", remote)
	run("remote", "add", "origin", remote)
	run("push", "-q", "origin", "feature")

	if err := DeleteRemoteBranch(ctx, root, "origin", "feature"); err != nil {
		t.Fatal(err)
	}
	if out := run("ls-remote", "--heads", "origin"); strings.Contains(out, "feature") {
		t.Fatalf("remote branch remains:\n%s", out)
	}
}

// Trusted repositories keep configured textconv output; the no-textconv
// safeguard applies only when the context is marked untrusted.
func TestTrustedDiffKeepsConfiguredTextconv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("textconv driver is a POSIX script")
	}
	root, run := newRepo(t)
	ctx := context.Background()
	write(t, root, "a.txt", "one\n")
	write(t, root, ".gitattributes", "*.txt diff=upper\n")
	run("add", ".")
	run("commit", "-qm", "base")
	write(t, root, "a.txt", "two\n")
	run("commit", "-qam", "change")
	head := strings.TrimSpace(run("rev-parse", "HEAD"))

	script := filepath.Join(t.TempDir(), "upper.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsed 's/^/textconv: /' \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	run("config", "diff.upper.textconv", script)

	patch, err := CommitFileDiff(ctx, root, head, FileStat{Path: "a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(patch), "+textconv: two") {
		t.Fatalf("trusted CommitFileDiff lost configured textconv:\n%s", patch)
	}
	summary, err := CommitPatchSummary(ctx, root, head, 20)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "+textconv: two") {
		t.Fatalf("trusted CommitPatchSummary lost configured textconv:\n%s", summary)
	}
}
