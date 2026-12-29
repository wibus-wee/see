package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
	"see/internal/workspace"
)

func TestOutsideWorktreeFileSyncEditsAtomicRenameAndRemove(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "initial\n"})
	worktree := filepath.Join(t.TempDir(), "linked")
	gitRun(t, root, "worktree", "add", "-q", "-b", "linked", worktree)

	watches := installControlledWatches(t)
	h := newHarness(t, root)
	t.Cleanup(h.a.wsCancel)
	h.settle(func() bool { return h.a.git.root != "" && !h.a.git.loading })
	h.a.markGitWorktreesStale()
	h.a.syncGitWorktrees()
	h.settle(func() bool { return !h.a.git.worktrees.loading && len(h.a.git.worktrees.list) > 0 })

	h.a.revealGitWorktreeChanges(worktree)
	h.settle(func() bool { return watches.at(worktree) != nil })
	wtWatch := watches.at(worktree)

	wtFile := filepath.Join(worktree, "a.txt")
	h.a.openIn(h.a.focus, wtFile, goTo{})
	h.settle(func() bool {
		d := h.a.docs[wtFile]
		return d != nil && !d.loading && d.buf != nil
	})
	d := h.a.docs[wtFile]

	// Seed Open Quickly cache and directory map to ensure outside worktree events
	// never pollute workspace folder trees or Open Quickly scans.
	h.a.quick.files = []string{filepath.Join(root, "a.txt")}
	scanGenBefore := h.a.quick.scanGen
	dirsBefore := len(h.a.dirs)

	// 1. External edit in outside linked worktree reloads clean tab automatically.
	writeFile(t, worktree, "a.txt", "edited externally\n")
	wtWatch.events <- []mygo.FileEvent{{Op: mygo.FileWrite, Path: "a.txt"}}
	h.settle(func() bool { return !d.loading && d.buf.String() == "edited externally\n" })

	if h.a.quick.scanGen != scanGenBefore || len(h.a.quick.files) != 1 {
		t.Fatalf("outside worktree event polluted Open Quickly cache: scanGen=%d (want %d), files=%v", h.a.quick.scanGen, scanGenBefore, h.a.quick.files)
	}
	if len(h.a.dirs) != dirsBefore {
		t.Fatalf("outside worktree event polluted workspace dirs: got %d, want %d", len(h.a.dirs), dirsBefore)
	}

	// 2. Atomic rename onto destination path reloads open document at destination.
	writeFile(t, worktree, "a.txt.tmp", "atomic save content\n")
	if err := os.Rename(filepath.Join(worktree, "a.txt.tmp"), wtFile); err != nil {
		t.Fatal(err)
	}
	wtWatch.events <- []mygo.FileEvent{{Op: mygo.FileRename, OldPath: "a.txt.tmp", Path: "a.txt"}}
	h.settle(func() bool { return !d.loading && d.buf.String() == "atomic save content\n" && !d.gone })

	// 3. Removing the file marks the open tab gone.
	if err := os.Remove(wtFile); err != nil {
		t.Fatal(err)
	}
	wtWatch.events <- []mygo.FileEvent{{Op: mygo.FileRemove, Path: "a.txt"}}
	h.settle(func() bool { return d.gone })
}

func TestSymlinkOverlapWorktreeDeduplicatesReloads(t *testing.T) {
	realDir := t.TempDir()
	writeFile(t, realDir, "shared.txt", "v1\n")
	linkDir := filepath.Join(t.TempDir(), "linked-alias")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	h := newHarness(t, realDir)
	d := h.open("shared.txt")

	var reads atomic.Int32
	origRead := readDocumentFile
	readDocumentFile = func(path string) (workspace.File, error) {
		reads.Add(1)
		return origRead(path)
	}
	t.Cleanup(func() { readDocumentFile = origRead })

	// Rewrite with different size so the stamp check triggers a full read.
	writeFile(t, realDir, "shared.txt", "v2-updated\n")

	// External worktree event through the symlinked alias is skipped because the
	// canonical target is already covered by the workspace watcher.
	h.a.applyGitWorkingTreeEvents(linkDir, []mygo.FileEvent{{Op: mygo.FileWrite, Path: "shared.txt"}})
	h.settle(func() bool { return !d.loading })
	if got := reads.Load(); got != 0 {
		t.Fatalf("overlapping external watcher triggered %d reload(s), want 0", got)
	}

	// Workspace watcher event reloads the document exactly once.
	h.a.applyEventsAt(realDir, []mygo.FileEvent{
		{Op: mygo.FileWrite, Path: "shared.txt"},
		{Op: mygo.FileWrite, Path: "shared.txt"},
	})
	h.settle(func() bool { return !d.loading && d.buf.String() == "v2-updated\n" })
	if got := reads.Load(); got != 1 {
		t.Fatalf("deduplicated workspace reload read %d times, want 1", got)
	}
}

func TestReloadDocCoalescesConcurrentRequestsDuringLoading(t *testing.T) {
	root := writeTree(t, map[string]string{"rapid.txt": "v0\n"})
	h := newHarness(t, root)
	d := h.open("rapid.txt")

	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})
	var readCount atomic.Int32

	origRead := readDocumentFile
	readDocumentFile = func(path string) (workspace.File, error) {
		n := readCount.Add(1)
		f, err := origRead(path)
		if n == 1 {
			close(firstEntered)
			<-releaseFirst
		}
		return f, err
	}
	t.Cleanup(func() { readDocumentFile = origRead })

	writeFile(t, root, "rapid.txt", "v1-first\n")
	h.a.reloadDoc(d)
	<-firstEntered

	if !d.loading {
		t.Fatal("expected d.loading to be true while first reload is blocked")
	}

	// Fire two concurrent reloadDoc calls while d.loading is true.
	writeFile(t, root, "rapid.txt", "v2-intermediate\n")
	h.a.reloadDoc(d)
	writeFile(t, root, "rapid.txt", "v3-latest-bytes\n")
	h.a.reloadDoc(d)

	if !d.pendingReload {
		t.Fatal("expected d.pendingReload to be queued while d.loading is true")
	}

	close(releaseFirst)
	h.settle(func() bool { return !d.loading && !d.pendingReload && d.buf.String() == "v3-latest-bytes\n" })

	if got := readCount.Load(); got != 2 {
		t.Fatalf("readCount = %d, want 2 (initial in-flight load + 1 coalesced follow-up)", got)
	}
}

func TestRecreatedDeletedDirtyFileClearsGoneAndSupportsReloadOrOverwrite(t *testing.T) {
	t.Run("Reload", func(t *testing.T) {
		root := writeTree(t, map[string]string{"note.txt": "original\n"})
		h := newHarness(t, root)
		d := h.open("note.txt")
		d.buf.Set("unsaved local edits\n")
		h.tt.Frame()

		// Delete file on disk and notify watcher -> d.gone becomes true.
		if err := os.Remove(d.path); err != nil {
			t.Fatal(err)
		}
		h.a.applyEventsAt(root, []mygo.FileEvent{{Op: mygo.FileRemove, Path: "note.txt"}})
		h.settle(func() bool { return d.gone })

		// Recreate file on disk with new content -> clears d.gone, sets d.conflict.
		writeFile(t, root, "note.txt", "recreated on disk\n")
		h.a.applyEventsAt(root, []mygo.FileEvent{{Op: mygo.FileCreate, Path: "note.txt"}})
		h.settle(func() bool { return !d.loading && d.conflict && !d.gone })
		h.tt.Frame()

		if !h.tt.HasText("Reload") || !h.tt.HasText("Overwrite") {
			t.Fatalf("conflict banner missing Reload or Overwrite actions: %v", h.tt.Texts())
		}

		// Clicking Reload discards unsaved edits and loads recreated disk bytes.
		if err := h.tt.Click("Reload"); err != nil {
			t.Fatal(err)
		}
		h.settle(func() bool {
			return !d.loading && !d.conflict && !d.buf.Modified() && d.buf.String() == "recreated on disk\n"
		})
	})

	t.Run("Overwrite", func(t *testing.T) {
		root := writeTree(t, map[string]string{"note.txt": "original\n"})
		h := newHarness(t, root)
		d := h.open("note.txt")
		d.buf.Set("keep my local edits\n")
		h.tt.Frame()

		if err := os.Remove(d.path); err != nil {
			t.Fatal(err)
		}
		h.a.applyEventsAt(root, []mygo.FileEvent{{Op: mygo.FileRemove, Path: "note.txt"}})
		h.settle(func() bool { return d.gone })

		writeFile(t, root, "note.txt", "recreated on disk\n")
		h.a.applyEventsAt(root, []mygo.FileEvent{{Op: mygo.FileCreate, Path: "note.txt"}})
		h.settle(func() bool { return !d.loading && d.conflict && !d.gone })
		h.tt.Frame()

		if err := h.tt.Click("Overwrite"); err != nil {
			t.Fatal(err)
		}
		h.settle(func() bool { return !d.conflict && !d.buf.Modified() })
		got, err := os.ReadFile(d.path)
		if err != nil || string(got) != "keep my local edits\n" {
			t.Fatalf("disk after Overwrite = %q, %v", got, err)
		}
	})
}

func TestLocalHistoryRestoreUnmountedTriggersRecoveryLSPAndPinsPreview(t *testing.T) {
	root := writeTree(t, map[string]string{"app.txt": "line1\nnew line\nline3\n"})
	h := newHarness(t, root)
	d := h.open("app.txt")
	// Mark tab as preview so we can verify restore pins it while unmounted.
	h.a.focus.preview = d.path
	h.tt.Frame()

	// Seed a Local History snapshot with older content.
	now := time.Now().Add(-time.Minute)
	h.a.writeLocalHistory(d, "line1\nold line\nline3\n", now)
	h.a.localHistoryWrites.Wait()

	// Open Local History tab (unmounting the editor view for app.txt).
	h.a.showLocalHistory(h.a.focus, d)
	key := localHistoryTab(d.path)
	v := h.a.focus.diffs[key]
	if v == nil || v.localHistory == nil {
		t.Fatal("local history tab not opened")
	}
	h.settle(func() bool { return !v.localHistory.loading && len(v.localHistory.snapshots) > 0 })
	oldIdx := -1
	for i, snap := range v.localHistory.snapshots {
		if snap.Text == "line1\nold line\nline3\n" {
			oldIdx = i
			break
		}
	}
	if oldIdx < 0 {
		t.Fatalf("expected seeded old snapshot, got %+v", v.localHistory.snapshots)
	}
	h.a.selectLocalHistorySnapshot(v, oldIdx)
	h.settle(func() bool { return v.localHistory.state != nil })
	h.tt.Frame()

	// Confirm the editor view is unmounted (Local History tab is active).
	if h.a.focus.active != key {
		t.Fatalf("active tab = %q, want %q", h.a.focus.active, key)
	}

	// Select the changed line on the old side and restore without switching tabs.
	v.localHistory.state.SetSelectedLines(editor.DiffLineRange{Side: editor.DiffOld, Start: 1, End: 1}, true)
	h.a.restoreLocalHistorySelected(h.a.focus, key, v)

	if d.buf.String() != "line1\nold line\nline3\n" {
		t.Fatalf("buffer after restore = %q", d.buf.String())
	}
	if d.lspVersion != d.buf.Version() {
		t.Fatalf("d.lspVersion = %d, want %d (buffer-edit hook did not update LSP version)", d.lspVersion, d.buf.Version())
	}
	if h.a.focus.preview != "" {
		t.Fatalf("preview tab was not pinned on unmounted restore: preview = %q", h.a.focus.preview)
	}
	// Crash recovery must be written before switching back to the editor tab.
	h.settleRecovery(func() bool { return !d.loading })
	if r := readRecovery(h.a.root, d.path); r == nil || r.Text != "line1\nold line\nline3\n" {
		t.Fatalf("recovery record = %+v, want the restored text", r)
	}
}

func TestRunGitWorkingCopyActionsClearsBusyAcrossSymlinkedPaths(t *testing.T) {
	realRoot := gitRepo(t, map[string]string{"a.txt": "a\n"})
	writeFile(t, realRoot, "a.txt", "a\nmodified\n")
	symlinkRoot := filepath.Join(t.TempDir(), "repo-symlink")
	if err := os.Symlink(realRoot, symlinkRoot); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	h := newHarness(t, realRoot)
	h.readGit()
	wc := &gitWorkingCopy{}
	h.a.git.workingCopies = map[string]*gitWorkingCopy{symlinkRoot: wc}

	h.a.runGitCheckoutActions(symlinkRoot, wc, [][]string{{"add", "--", "a.txt"}})
	if !h.a.git.busy || !wc.busy {
		t.Fatalf("expected both a.git.busy (%v) and wc.busy (%v) to be set via canonical matching", h.a.git.busy, wc.busy)
	}
	h.settle(func() bool { return !wc.busy && !h.a.git.busy && !h.a.git.loading })
}

func TestUnifiedGitCheckoutGuards(t *testing.T) {
	t.Run("single-repo bulk discard validates gitFilePath and post-confirm dirty check", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"a.txt": "base\n"})
		writeFile(t, root, "a.txt", "modified on disk\n")
		h := newHarness(t, root)
		h.readGit()
		d := h.open("a.txt")

		// Malformed path must be rejected before confirmation.
		h.a.discardGitChanges(root, nil, []git.Change{{Path: "../escape.txt", Work: 'M'}})
		if h.a.deleteConfirm.Get() != nil {
			t.Fatal("discardGitChanges accepted malformed ../ path")
		}

		// Open confirmation while buffer is clean, then dirty buffer before confirming.
		h.a.discardGitChanges(root, nil, []git.Change{{Path: "a.txt", Work: 'M'}})
		q := h.a.deleteConfirm.Get()
		if q == nil {
			t.Fatal("expected discard confirmation dialog")
		}
		d.buf.Set("dirty after confirm opened\n")
		q.actions[0].fn()
		if h.a.git.busy {
			t.Fatal("post-confirm dirty check did not block bulk discard")
		}
		got, err := os.ReadFile(filepath.Join(root, "a.txt"))
		if err != nil || string(got) != "modified on disk\n" {
			t.Fatalf("disk file was unexpectedly modified: %q, %v", got, err)
		}
	})

	t.Run("multi-worktree discard validates gitFilePath", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"a.txt": "base\n"})
		h := newHarness(t, root)
		h.readGit()
		h.a.git.workingCopies = map[string]*gitWorkingCopy{root: {}}

		h.a.discardGitChanges(root, h.a.workingCopyAt(root), []git.Change{{Path: "../escape.txt", Index: '?'}})
		if h.a.deleteConfirm.Get() != nil {
			t.Fatal("discardGitChanges accepted malformed ../ path")
		}
	})

	t.Run("chooseBranch checkout-scoped dirty check", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"a.txt": "base\n"})
		gitRun(t, root, "branch", "feature")
		unrelatedDir := writeTree(t, map[string]string{"other.txt": "other\n"})

		h := newHarness(t, root)
		h.readGit()

		// Dirty doc in target checkout blocks branch switch.
		d := h.open("a.txt")
		d.buf.Set("unsaved edit in target checkout\n")
		branch := git.Branch{Name: "feature"}
		h.a.chooseBranch(branchItem{branch: &branch})
		if h.a.git.busy {
			t.Fatal("chooseBranch did not block on dirty doc in target checkout")
		}
		if got := currentBranch(root); got != "main" {
			t.Fatalf("branch switched despite dirty doc in target checkout: got %q", got)
		}

		// Clean target doc, open an UNRELATED dirty doc -> branch switch succeeds.
		d.buf.Undo()
		otherPath := filepath.Join(unrelatedDir, "other.txt")
		h.a.openIn(h.a.focus, otherPath, goTo{})
		h.settle(func() bool {
			od := h.a.docs[otherPath]
			return od != nil && !od.loading && od.buf != nil
		})
		h.a.docs[otherPath].buf.Set("dirty unrelated file\n")

		h.a.chooseBranch(branchItem{branch: &branch})
		h.settle(func() bool { return !h.a.git.busy && currentBranch(root) == "feature" })
	})

	t.Run("confirmForceRemoveGitWorktree enforces pre-confirm and post-confirm dirty checks", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"a.txt": "base\n"})
		worktreePath := filepath.Join(t.TempDir(), "wt-force")
		gitRun(t, root, "worktree", "add", "-q", "-b", "wt-force", worktreePath)
		writeFile(t, worktreePath, "a.txt", "dirty on disk\n")

		h := newHarness(t, root)
		h.readGit()
		wt := git.Worktree{Path: worktreePath, Branch: "wt-force"}
		wtFile := filepath.Join(worktreePath, "a.txt")
		h.a.openIn(h.a.focus, wtFile, goTo{})
		h.settle(func() bool {
			d := h.a.docs[wtFile]
			return d != nil && !d.loading && d.buf != nil
		})
		d := h.a.docs[wtFile]

		// Pre-confirm dirty check blocks opening force removal dialog.
		d.buf.Set("unsaved in worktree\n")
		h.a.confirmForceRemoveGitWorktree(wt, errors.New("contains modified or untracked files"), 1)
		if h.a.deleteConfirm.Get() != nil {
			t.Fatal("confirmForceRemoveGitWorktree opened dialog despite dirty doc in worktree")
		}

		// Post-confirm dirty check blocks removal if edited while dialog is open.
		d.buf.Undo()
		h.a.confirmForceRemoveGitWorktree(wt, errors.New("contains modified or untracked files"), 1)
		q := h.a.deleteConfirm.Get()
		if q == nil {
			t.Fatal("expected force remove confirmation dialog when worktree doc is clean")
		}
		d.buf.Set("edited before clicking Remove Anyway\n")
		q.actions[0].fn()
		if h.a.git.busy {
			t.Fatal("post-confirm dirty check did not block force worktree removal")
		}
		if _, err := os.Stat(worktreePath); err != nil {
			t.Fatalf("worktree was unexpectedly removed: %v", err)
		}
	})
}

func TestConflictSaveLockBlocksSecondaryWorktreeSaves(t *testing.T) {
	root := gitRepo(t, map[string]string{"conflict.txt": "base\n"})
	gitRun(t, root, "switch", "-qc", "feature")
	writeFile(t, root, "conflict.txt", "incoming\n")
	gitRun(t, root, "commit", "-qam", "feature")
	gitRun(t, root, "switch", "-q", "main")
	writeFile(t, root, "conflict.txt", "current\n")
	gitRun(t, root, "commit", "-qam", "main")

	secondary := filepath.Join(t.TempDir(), "secondary")
	gitRun(t, root, "worktree", "add", "-q", "-b", "sec", secondary, "main")
	ctx := context.Background()
	if _, err := git.Command(ctx, secondary, "-c", "merge.conflictStyle=merge", "merge", "feature"); err == nil {
		t.Fatal("expected merge conflict in secondary worktree")
	}

	h := newHarness(t, root)
	h.readGit()
	h.a.git.workingCopies = map[string]*gitWorkingCopy{secondary: {}}

	secFile := filepath.Join(secondary, "conflict.txt")
	h.a.openIn(h.a.focus, secFile, goTo{})
	h.settle(func() bool {
		d := h.a.docs[secFile]
		return d != nil && !d.loading && d.buf != nil
	})
	d := h.a.docs[secFile]

	// Open and load conflict in secondary worktree.
	h.a.openGitConflictInRepository(secondary, git.Change{Path: "conflict.txt", Index: 'U', Work: 'U'}, h.a.focus, sideNone, len(h.a.focus.order))
	v := h.a.focus.diffs[h.a.focus.active]
	if v == nil || v.conflict == nil {
		t.Fatal("secondary worktree conflict tab not opened")
	}
	h.settle(func() bool { return !v.conflict.loading && v.conflict.file != nil })
	h.a.chooseGitConflict(v, git.KeepCurrent)

	// Start resolution in secondary worktree: conflict save lock must immediately
	// block both sync and async saves on the secondary worktree document.
	h.a.saveGitConflict(v)
	if !h.a.isConflictSaveLocked(d.path) {
		t.Fatal("expected secondary worktree conflict path to be save-locked during resolution")
	}
	d.buf.Set("concurrent editor edit\n")
	if h.a.saveDoc(d, true) {
		t.Fatal("saveDoc unexpectedly succeeded while secondary worktree conflict was resolving")
	}
	asyncDone := make(chan bool, 1)
	h.a.saveDocAsync(d, true, func(ok bool) { asyncDone <- ok })
	if <-asyncDone {
		t.Fatal("saveDocAsync unexpectedly succeeded while secondary worktree conflict was resolving")
	}
	d.buf.Undo()

	h.settle(func() bool { return !v.conflict.saving && !h.a.workingCopyAt(secondary).busy })
	if h.a.isConflictSaveLocked(d.path) {
		t.Fatal("secondary worktree conflict save lock was not released after resolution finished")
	}
	if !v.conflict.staged {
		t.Fatalf("expected secondary worktree conflict to be staged, err=%v", v.conflict.err)
	}
}

func TestDropStashSucceedsWithUnrelatedDirtyDocs(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "a\n"})
	writeFile(t, root, "a.txt", "a\nstashed\n")
	gitRun(t, root, "stash", "push", "-q", "-m", "drop-me")

	otherDir := writeTree(t, map[string]string{"unrelated.txt": "hello\n"})
	h := newHarness(t, root)
	h.readGit()
	if len(h.a.git.stashes) != 1 {
		t.Fatalf("expected 1 stash, got %d", len(h.a.git.stashes))
	}

	// Dirty both an unrelated doc and a doc inside the repo: dropping a stash
	// does not touch the working tree, so it must succeed.
	otherPath := filepath.Join(otherDir, "unrelated.txt")
	h.a.openIn(h.a.focus, otherPath, goTo{})
	h.settle(func() bool {
		od := h.a.docs[otherPath]
		return od != nil && !od.loading && od.buf != nil
	})
	h.a.docs[otherPath].buf.Set("dirty unrelated\n")

	d := h.open("a.txt")
	d.buf.Set("dirty local buffer\n")

	h.a.dropStash(h.a.git.stashes[0])
	q := h.a.deleteConfirm.Get()
	if q == nil || !strings.Contains(q.message, "drop-me") {
		t.Fatalf("expected drop stash confirmation, got %+v", q)
	}
	q.actions[0].fn()
	h.settle(func() bool { return !h.a.git.busy && !h.a.git.loading && len(h.a.git.stashes) == 0 })
}
