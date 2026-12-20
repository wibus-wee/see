package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPathChange(t *testing.T) {
	isolateGitHome(t)
	root, run := newRepo(t)
	ctx := context.Background()

	write(t, root, ".gitignore", "ignored.txt\n")
	write(t, root, "tracked.txt", "one\n")
	run("add", ".gitignore", "tracked.txt")
	run("commit", "-qm", "init")

	// Clean tracked file -> empty Change.
	ch, err := PathChange(ctx, root, "tracked.txt")
	if err != nil || ch != (Change{}) {
		t.Fatalf("clean PathChange = (%+v, %v), want empty", ch, err)
	}

	// Ignored file -> empty Change.
	write(t, root, "ignored.txt", "skip\n")
	ch, err = PathChange(ctx, root, "ignored.txt")
	if err != nil || ch != (Change{}) {
		t.Fatalf("ignored PathChange = (%+v, %v), want empty", ch, err)
	}

	// Untracked file -> ??.
	write(t, root, "new.txt", "hello\n")
	ch, err = PathChange(ctx, root, "new.txt")
	if err != nil || ch.Path != "new.txt" || ch.Index != '?' || ch.Work != '?' {
		t.Fatalf("untracked PathChange = (%+v, %v)", ch, err)
	}

	// Staged + unstaged modification -> MM.
	write(t, root, "tracked.txt", "two\n")
	run("add", "tracked.txt")
	write(t, root, "tracked.txt", "three\n")
	ch, err = PathChange(ctx, root, "tracked.txt")
	if err != nil || ch.Path != "tracked.txt" || ch.Index != 'M' || ch.Work != 'M' {
		t.Fatalf("modified PathChange = (%+v, %v)", ch, err)
	}

	// Non-repository returns error.
	if _, err := PathChange(ctx, t.TempDir(), "tracked.txt"); err == nil {
		t.Fatal("expected error for non-repo directory")
	}
}

func TestChangePatch(t *testing.T) {
	isolateGitHome(t)
	root, run := newRepo(t)
	ctx := context.Background()

	write(t, root, "file.txt", "a\nb\n")
	run("add", "file.txt")
	run("commit", "-qm", "init")

	// Staged edit vs unstaged edit.
	write(t, root, "file.txt", "a\nb-staged\n")
	run("add", "file.txt")
	write(t, root, "file.txt", "a\nb-work\n")

	stagedPatch, err := ChangePatch(ctx, root, "file.txt", true, false)
	if err != nil {
		t.Fatalf("staged ChangePatch failed: %v", err)
	}
	if !strings.Contains(string(stagedPatch), "-b\n+b-staged\n") {
		t.Fatalf("unexpected staged patch:\n%s", stagedPatch)
	}

	unstagedPatch, err := ChangePatch(ctx, root, "file.txt", false, false)
	if err != nil {
		t.Fatalf("unstaged ChangePatch failed: %v", err)
	}
	if !strings.Contains(string(unstagedPatch), "-b-staged\n+b-work\n") {
		t.Fatalf("unexpected unstaged patch:\n%s", unstagedPatch)
	}

	// Untracked file preview does not mutate the real index.
	write(t, root, "untracked.txt", "fresh\nline2\n")
	untrackedPatch, err := ChangePatch(ctx, root, "untracked.txt", false, true)
	if err != nil {
		t.Fatalf("untracked ChangePatch failed: %v", err)
	}
	if !strings.Contains(string(untrackedPatch), "+fresh\n+line2\n") {
		t.Fatalf("unexpected untracked patch:\n%s", untrackedPatch)
	}
	ch, err := PathChange(ctx, root, "untracked.txt")
	if err != nil || ch.Index != '?' || ch.Work != '?' {
		t.Fatalf("untracked ChangePatch mutated real index: %+v (%v)", ch, err)
	}

	// Missing untracked file fails cleanly.
	if _, err := ChangePatch(ctx, root, "does-not-exist.txt", false, true); err == nil {
		t.Fatal("expected error for missing untracked file")
	}
}

func TestApplyIndexTextLifecycle(t *testing.T) {
	isolateGitHome(t)
	root, run := newRepo(t)
	ctx := context.Background()

	// Create a new file in the index.
	if err := ApplyIndexText(ctx, root, "dir/new.txt", "", "100644", nil, []string{"first\n", "second\n"}); err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if got := run("show", ":dir/new.txt"); got != "first\nsecond\n" {
		t.Fatalf("created index content = %q", got)
	}

	// Edit the file in the index.
	if err := ApplyIndexText(ctx, root, "dir/new.txt", "100644", "100644", []string{"first\n", "second\n"}, []string{"first\n", "updated\n"}); err != nil {
		t.Fatalf("edit failed: %v", err)
	}
	if got := run("show", ":dir/new.txt"); got != "first\nupdated\n" {
		t.Fatalf("edited index content = %q", got)
	}

	// Stale preimage is rejected rather than rebased.
	if err := ApplyIndexText(ctx, root, "dir/new.txt", "100644", "100644", []string{"first\n", "second\n"}, []string{"first\n", "conflict\n"}); err == nil {
		t.Fatal("expected stale preimage edit to fail")
	}

	// Delete the file from the index.
	if err := ApplyIndexText(ctx, root, "dir/new.txt", "100644", "", []string{"first\n", "updated\n"}, nil); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	oid, err := IndexObjectOID(ctx, root, "dir/new.txt")
	if err != nil || oid != "MISSING" {
		t.Fatalf("after delete IndexObjectOID = (%q, %v), want MISSING", oid, err)
	}

	// Create and edit a file with no trailing newline.
	if err := ApplyIndexText(ctx, root, "nonewline.txt", "", "100644", nil, []string{"line1\n", "tail"}); err != nil {
		t.Fatalf("create no-newline failed: %v", err)
	}
	if got := run("show", ":nonewline.txt"); got != "line1\ntail" {
		t.Fatalf("no-newline created content = %q", got)
	}
	if err := ApplyIndexText(ctx, root, "nonewline.txt", "100644", "100644", []string{"line1\n", "tail"}, []string{"line1\n", "tail2"}); err != nil {
		t.Fatalf("edit no-newline failed: %v", err)
	}
	if got := run("show", ":nonewline.txt"); got != "line1\ntail2" {
		t.Fatalf("no-newline edited content = %q", got)
	}

	// Create an empty executable file in the index.
	if err := ApplyIndexText(ctx, root, "empty.sh", "", "100755", nil, nil); err != nil {
		t.Fatalf("create empty executable failed: %v", err)
	}
	if got := run("ls-files", "--stage", "--", "empty.sh"); !strings.HasPrefix(got, "100755 ") {
		t.Fatalf("empty.sh stage entry = %q, want 100755", got)
	}

	// Ensure working tree was not touched by index-only operations.
	if _, err := os.Stat(filepath.Join(root, "nonewline.txt")); !os.IsNotExist(err) {
		t.Fatalf("ApplyIndexText should only touch index, found worktree file: %v", err)
	}
}

func TestApplyIndexTextRejections(t *testing.T) {
	isolateGitHome(t)
	root, _ := newRepo(t)
	ctx := context.Background()

	cases := []struct {
		desc             string
		name             string
		oldMode, newMode string
	}{
		{desc: "empty path", name: "", oldMode: "", newMode: "100644"},
		{desc: "dot path", name: ".", oldMode: "", newMode: "100644"},
		{desc: "dotdot path", name: "..", oldMode: "", newMode: "100644"},
		{desc: "absolute path", name: "/etc/passwd", oldMode: "", newMode: "100644"},
		{desc: "leading traversal", name: "../escape.txt", oldMode: "", newMode: "100644"},
		{desc: "nested traversal", name: "a/../../escape.txt", oldMode: "", newMode: "100644"},
		{desc: "uncleaned double slash", name: "a//b.txt", oldMode: "", newMode: "100644"},
		{desc: "uncleaned dot prefix", name: "./a.txt", oldMode: "", newMode: "100644"},
		{desc: "uncleaned inner dot", name: "a/./b.txt", oldMode: "", newMode: "100644"},
		{desc: "uncleaned trailing slash", name: "a/", oldMode: "", newMode: "100644"},
		{desc: "both modes empty", name: "a.txt", oldMode: "", newMode: ""},
		{desc: "invalid old mode", name: "a.txt", oldMode: "120000", newMode: ""},
		{desc: "invalid new mode", name: "a.txt", oldMode: "", newMode: "100600"},
		{desc: "mode mismatch", name: "a.txt", oldMode: "100644", newMode: "100755"},
	}
	for _, tc := range cases {
		t.Run(tc.desc, func(t *testing.T) {
			err := ApplyIndexText(ctx, root, tc.name, tc.oldMode, tc.newMode, nil, []string{"x\n"})
			if err == nil || !strings.Contains(err.Error(), "cannot apply a text patch") {
				t.Fatalf("ApplyIndexText(%q, %q, %q) = %v, want rejection", tc.name, tc.oldMode, tc.newMode, err)
			}
		})
	}
}

func TestIndexPatchPathEscaping(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{in: "a/plain.txt", want: `"a/plain.txt"`},
		{in: `a/quote"and\slash.txt`, want: `"a/quote\"and\\slash.txt"`},
		{in: "a/ctrl\t\n\x1f\x7f.txt", want: `"a/ctrl\011\012\037\177.txt"`},
		{in: "a/caf\u00e9.txt", want: `"a/caf\303\251.txt"`},
	}
	for _, tc := range cases {
		if got := indexPatchPath(tc.in); got != tc.want {
			t.Errorf("indexPatchPath(%q) = %s, want %s", tc.in, got, tc.want)
		}
	}
}
