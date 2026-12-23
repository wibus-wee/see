package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"see/internal/git"
	"see/internal/prreview"
	"see/internal/workspace"
	"see/locales"
)

func TestReviewSourceRequiresExactLocalBlob(t *testing.T) {
	root := gitRepo(t, map[string]string{
		"a.go":    "package a\n\nfunc A() {}\n",
		"bin.dat": "abc\x00def",
	})
	ctx := t.Context()
	head := git.Head(ctx, root)
	for _, tc := range []struct {
		name      string
		path, sha string
		line      int
		want      reviewSourceReason
	}{
		{"valid", "a.go", head, 3, reviewSourceOK},
		{"line-out-of-range", "a.go", head, 4, reviewSourceLineOutOfRange},
		{"line-zero", "a.go", head, 0, reviewSourceLineOutOfRange},
		{"invalid-path", "../a.go", head, 1, reviewSourceInvalidPath},
		{"head-mismatch", "a.go", "deadbeef", 1, reviewSourceHeadMismatch},
		{"missing-blob", "missing.go", head, 1, reviewSourceMissingBlob},
		{"binary", "bin.dat", head, 1, reviewSourceBinary},
	} {
		_, _, got := matchingReviewSource(ctx, root, tc.sha, tc.path, tc.line)
		if got != tc.want {
			t.Fatalf("%s (%+v): got reason %v, want %v", tc.name, tc, got, tc.want)
		}
		if got != reviewSourceOK && reviewSourceMessage(got) == locales.PrSourceUnavailable() {
			t.Fatalf("%s: expected specific diagnostic message, got generic PrSourceUnavailable", tc.name)
		}
	}

	// File size limit check.
	origLimit := reviewSourceSizeLimit
	reviewSourceSizeLimit = 5
	_, _, got := matchingReviewSource(ctx, root, head, "a.go", 1)
	reviewSourceSizeLimit = origLimit
	if got != reviewSourceTooLarge {
		t.Fatalf("oversized file: got %v, want %v", got, reviewSourceTooLarge)
	}

	// Worktree content mismatch.
	writeFile(t, root, "a.go", "package b\n\nfunc B() {}\n")
	if _, _, got := matchingReviewSource(ctx, root, head, "a.go", 3); got != reviewSourceWorktreeMismatch {
		t.Fatalf("different worktree bytes: got %v, want %v", got, reviewSourceWorktreeMismatch)
	}

	// Symlink check (skip on platforms where os.Symlink is unsupported).
	if runtime.GOOS != "windows" {
		linkTarget := filepath.Join(root, "target.go")
		if err := os.WriteFile(linkTarget, []byte("package a\n\nfunc A() {}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(root, "a.go")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(linkTarget, filepath.Join(root, "a.go")); err != nil {
			t.Fatal(err)
		}
		if _, _, got := matchingReviewSource(ctx, root, head, "a.go", 1); got != reviewSourceSymlink {
			t.Fatalf("symlink replacement: got %v, want %v", got, reviewSourceSymlink)
		}
	}
}

func TestInspectReviewSourceRetainsReviewAndProtectsDirtyBuffer(t *testing.T) {
	isolatePRStateHome(t)
	root := gitRepo(t, map[string]string{"a.txt": "first\nsecond\n", "b.txt": "alpha\nbeta\n"})
	h := newHarness(t, root)
	g := h.a.focus
	head := git.Head(t.Context(), root)
	v := &pullRequestReview{root: root, key: diffTabPrefix + "pr-review:" + root, review: &prreview.Review{HeadSHA: head}}
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	g.diffs[v.key] = &gitDiffTab{review: v}
	g.addTab(v.key, len(g.order))
	h.a.activateIn(g, v.key)

	// Untrusted workspace reports specific diagnostic synchronously.
	h.a.inspectPRCallers(g, v, "a.txt", 2)
	if v.msg != reviewSourceMessage(reviewSourceUntrusted) {
		t.Fatalf("untrusted msg = %q, want %q", v.msg, reviewSourceMessage(reviewSourceUntrusted))
	}

	h.a.cfg.Trust(root)
	source := workspace.DiskSpelling(h.a.docPath(filepath.Join(root, "a.txt")))
	h.a.inspectPRCallers(g, v, "a.txt", 2)
	h.settle(func() bool {
		return g.active == source || (v.msg != "" && v.msg != reviewSourceMessage(reviewSourceUntrusted))
	})
	if g.active != source || h.a.activeEditor().CursorPos().Line != 1 || !g.has(v.key) {
		t.Fatalf("source not reached from retained review: %q %q", g.active, v.msg)
	}

	// Dirty open buffer reports reviewSourceDirtyBuffer.
	d := h.a.docs[source]
	d.buf.Set("edited")
	h.a.activateIn(g, v.key)
	h.a.inspectPRCallers(g, v, "a.txt", 2)
	h.settle(func() bool { return v.msg != "" })
	if g.active != v.key || d.buf.String() != "edited" {
		t.Fatal("dirty source opened or overwritten")
	}
	if v.msg != reviewSourceMessage(reviewSourceDirtyBuffer) {
		t.Fatalf("dirty buffer msg = %q, want %q", v.msg, reviewSourceMessage(reviewSourceDirtyBuffer))
	}

	// Pending recovery draft reports reviewSourcePendingRecovery.
	bSource := workspace.DiskSpelling(h.a.docPath(filepath.Join(root, "b.txt")))
	recPath, err := recoveryPath(h.a.root, bSource)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(recPath), 0o700); err != nil {
		t.Fatal(err)
	}
	recBytes, err := json.Marshal(recoveryRecord{Root: h.a.root, Path: bSource, Text: "recovered"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(recPath, recBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	v.msg = ""
	h.a.inspectPRCallers(g, v, "b.txt", 1)
	h.settle(func() bool { return v.msg != "" })
	if g.active != v.key {
		t.Fatalf("pending recovery file should not have opened: active=%q", g.active)
	}
	if v.msg != reviewSourceMessage(reviewSourcePendingRecovery) {
		t.Fatalf("pending recovery msg = %q, want %q", v.msg, reviewSourceMessage(reviewSourcePendingRecovery))
	}
}

func TestInspectPRCallersIgnoresStaleConcurrentRequests(t *testing.T) {
	isolatePRStateHome(t)
	root := t.TempDir()
	h := newHarness(t, root)
	h.a.trust()
	g := h.a.focus
	v := &pullRequestReview{
		root:   root,
		key:    diffTabPrefix + "pr-review:" + root,
		review: &prreview.Review{HeadSHA: "headsha"},
	}
	g.diffs = map[string]*gitDiffTab{v.key: {review: v}}
	g.addTab(v.key, len(g.order))
	h.a.activateIn(g, v.key)

	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	origMatcher := reviewSourceMatcher
	t.Cleanup(func() { reviewSourceMatcher = origMatcher })
	reviewSourceMatcher = func(_ context.Context, _, _, path string, _ int) (string, workspace.File, reviewSourceReason) {
		if path == "first.go" {
			close(firstStarted)
			<-releaseFirst
			return "", workspace.File{}, reviewSourceHeadMismatch
		}
		return "", workspace.File{}, reviewSourceMissingBlob
	}

	h.a.inspectPRCallers(g, v, "first.go", 1)
	<-firstStarted
	h.a.inspectPRCallers(g, v, "second.go", 1)
	h.settle(func() bool { return v.msg == reviewSourceMessage(reviewSourceMissingBlob) })

	// Unblock stale first request and ensure it does not overwrite v.msg.
	close(releaseFirst)
	h.tt.Frame()
	if v.msg != reviewSourceMessage(reviewSourceMissingBlob) {
		t.Fatalf("stale inspectPRCallers overwrote latest result: msg=%q", v.msg)
	}
}
