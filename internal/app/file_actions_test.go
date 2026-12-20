package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/locales"
)

func runOneQueuedPost(t *testing.T, h *harness) {
	t.Helper()
	select {
	case fn := <-h.q:
		fn()
		h.ran++
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for queued UI callback")
	}
}

func TestRequestTrash(t *testing.T) {
	t.Run("refuses workspace root and out-of-workspace paths", func(t *testing.T) {
		root := writeTree(t, map[string]string{"a.txt": "hello\n"})
		h := newHarness(t, root)
		outside := filepath.Join(t.TempDir(), "outside.txt")
		if err := os.WriteFile(outside, []byte("out\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		h.a.requestTrash(h.a.root)
		if h.a.deleteConfirm.Get() != nil {
			t.Fatal("expected workspace root trash to be refused")
		}

		h.a.requestTrash(outside)
		if h.a.deleteConfirm.Get() != nil {
			t.Fatal("expected out-of-workspace trash to be refused")
		}
	})

	t.Run("guards duplicate confirmation and supports cancel", func(t *testing.T) {
		root := writeTree(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
		h := newHarness(t, root)
		trashCalls := 0
		h.host.trash = func(string) error {
			trashCalls++
			return nil
		}

		aPath := filepath.Join(h.a.root, "a.txt")
		bPath := filepath.Join(h.a.root, "b.txt")
		h.a.requestTrash(aPath)
		first := h.a.deleteConfirm.Get()
		if first == nil {
			t.Fatal("expected deleteConfirm to be set for a.txt")
		}

		// Duplicate request must not replace active confirmation.
		h.a.requestTrash(bPath)
		if h.a.deleteConfirm.Get() != first {
			t.Fatal("duplicate requestTrash replaced existing confirmation")
		}

		// Cancel action clears confirmation without calling TrashItem.
		if len(first.actions) < 2 {
			t.Fatalf("expected 2 confirmation actions, got %d", len(first.actions))
		}
		first.actions[1].fn()
		if h.a.deleteConfirm.Get() != nil {
			t.Fatal("cancel action did not clear deleteConfirm")
		}
		if trashCalls != 0 {
			t.Fatalf("trashCalls = %d, want 0 after cancel", trashCalls)
		}
	})

	t.Run("guards dirty buffer via guardDirty before showing delete confirmation", func(t *testing.T) {
		root := writeTree(t, map[string]string{"dirty.txt": "initial\n"})
		h := newHarness(t, root)
		d := h.open("dirty.txt")
		d.buf.Edit(editor.Edit{Start: 0, End: 0, Text: "edited "})
		if !d.buf.Modified() {
			t.Fatal("expected document to be dirty")
		}

		h.a.requestTrash(d.path)
		if h.a.deleteConfirm.Get() != nil {
			t.Fatal("expected deleteConfirm to wait for dirty confirmation")
		}
		dirtyConfirm := h.a.confirm.Get()
		if dirtyConfirm == nil {
			t.Fatal("expected guardDirty to open confirmation")
		}
		// Wait for NoDesktop ConfirmDirty post to settle in-window flag.
		h.settle(func() bool { return dirtyConfirm.inWindow })

		// Discard changes (action index 1) should re-enter requestTrash and open deleteConfirm.
		if len(dirtyConfirm.actions) < 2 {
			t.Fatalf("expected at least 2 dirty confirm actions, got %d", len(dirtyConfirm.actions))
		}
		dirtyConfirm.actions[1].fn()
		if h.a.confirm.Get() != nil {
			t.Fatal("expected dirty confirm to be cleared after discard")
		}
		if h.a.deleteConfirm.Get() == nil {
			t.Fatal("expected deleteConfirm to be shown after discarding dirty changes")
		}
	})

	t.Run("async trash success invalidates caches and removes doc", func(t *testing.T) {
		root := writeTree(t, map[string]string{"gone.txt": "bye\n"})
		h := newHarness(t, root)
		d := h.open("gone.txt")

		var trashed string
		h.host.trash = func(path string) error {
			trashed = path
			return os.Remove(path)
		}
		h.a.quick.files = []string{"stale.txt"}
		h.a.quick.err = errors.New("stale error")
		h.a.filter.forQuery = "stale"

		h.a.requestTrash(d.path)
		q := h.a.deleteConfirm.Get()
		if q == nil {
			t.Fatal("expected deleteConfirm")
		}
		q.actions[0].fn()
		if h.a.deleteConfirm.Get() != nil {
			t.Fatal("expected deleteConfirm to clear immediately on confirm")
		}

		h.settle(func() bool {
			return d.gone && h.a.quick.files == nil && h.a.quick.err == nil && h.a.filter.forQuery == ""
		})
		if trashed != d.path {
			t.Fatalf("trashed = %q, want %q", trashed, d.path)
		}
		if _, err := os.Stat(d.path); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be removed, stat err = %v", d.path, err)
		}
	})

	t.Run("async trash failure reports via a.fail", func(t *testing.T) {
		root := writeTree(t, map[string]string{"locked.txt": "nope\n"})
		h := newHarness(t, root)
		target := filepath.Join(h.a.root, "locked.txt")

		wantErr := errors.New("permission denied")
		h.host.trash = func(string) error { return wantErr }

		h.a.requestTrash(target)
		q := h.a.deleteConfirm.Get()
		if q == nil {
			t.Fatal("expected deleteConfirm")
		}
		q.actions[0].fn()

		wantMsg := locales.MsgCouldNotMoveToTrash() + wantErr.Error()
		h.settle(func() bool { return h.hasFeedback(wantMsg) })
		kind, ok := h.feedbackKind(wantMsg)
		if !ok || kind != feedbackFailure {
			t.Fatalf("feedbackKind(%q) = (%v, %v), want (feedbackFailure, true)", wantMsg, kind, ok)
		}
	})

	t.Run("discards stale generation callback", func(t *testing.T) {
		root := writeTree(t, map[string]string{"stale.txt": "keep\n"})
		h := newHarness(t, root)
		d := h.open("stale.txt")

		started := make(chan struct{})
		release := make(chan struct{})
		h.host.trash = func(string) error {
			close(started)
			<-release
			return errors.New("late failure")
		}
		h.a.quick.files = []string{"cached.txt"}
		h.a.filter.forQuery = "cached"

		h.a.requestTrash(d.path)
		q := h.a.deleteConfirm.Get()
		if q == nil {
			t.Fatal("expected deleteConfirm")
		}
		q.actions[0].fn()

		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for TrashItem call")
		}
		h.a.gen++
		close(release)
		runOneQueuedPost(t, h)

		if len(h.feedback) != 0 {
			t.Fatalf("expected stale trash callback to emit no feedback, got %+v", h.feedback)
		}
		if h.a.docs[d.path] == nil {
			t.Fatal("stale trash callback unexpectedly removed doc")
		}
		if len(h.a.quick.files) != 1 || h.a.filter.forQuery != "cached" {
			t.Fatalf("stale trash callback unexpectedly cleared caches: files=%v forQuery=%q", h.a.quick.files, h.a.filter.forQuery)
		}
	})
}

func TestEntryTargetAndPromptOrdering(t *testing.T) {
	root := writeTree(t, map[string]string{
		"dirA/nested.txt": "hello\n",
		"top.txt":         "top\n",
	})
	h := newHarness(t, root)
	dirA := filepath.Join(h.a.root, "dirA")
	nested := filepath.Join(dirA, "nested.txt")
	top := filepath.Join(h.a.root, "top.txt")

	// Empty selection falls back to workspace root.
	h.a.filter.selected.Set("")
	if got := h.a.entryTarget(); got != h.a.root {
		t.Fatalf("entryTarget(empty) = %q, want %q", got, h.a.root)
	}

	// Placeholder selection falls back to workspace root.
	h.a.filter.selected.Set(h.a.root + entrySuffix)
	if got := h.a.entryTarget(); got != h.a.root {
		t.Fatalf("entryTarget(placeholder) = %q, want %q", got, h.a.root)
	}

	// Directory selection resolves to the directory itself.
	h.a.filter.selected.Set(dirA)
	if got := h.a.entryTarget(); got != dirA {
		t.Fatalf("entryTarget(dir) = %q, want %q", got, dirA)
	}

	// File selection resolves to its parent directory.
	h.a.filter.selected.Set(nested)
	if got := h.a.entryTarget(); got != dirA {
		t.Fatalf("entryTarget(file) = %q, want %q", got, dirA)
	}

	// Nil selected signal falls back to root.
	savedSel := h.a.filter.selected
	h.a.filter.selected = nil
	if got := h.a.entryTarget(); got != h.a.root {
		t.Fatalf("entryTarget(nil signal) = %q, want %q", got, h.a.root)
	}
	h.a.filter.selected = savedSel

	// withEntryPrompt leaves entries unchanged when createEntry is nil or for another dir.
	entries := []string{dirA, top}
	if got := h.a.withEntryPrompt(h.a.root, entries); len(got) != 2 {
		t.Fatalf("withEntryPrompt(nil) = %v, want unchanged", got)
	}

	// beginEntry clears filter query, sets createEntry, and opens non-root target dir.
	h.a.filter.query = "abc"
	h.a.beginEntry(dirA, true)
	if h.a.filter.query != "" {
		t.Fatalf("beginEntry did not clear filter query: %q", h.a.filter.query)
	}
	if h.a.createEntry == nil || h.a.createEntry.dir != dirA || !h.a.createEntry.folder {
		t.Fatalf("unexpected createEntry: %+v", h.a.createEntry)
	}
	if !h.a.treeOpen.Has(dirA) {
		t.Fatalf("beginEntry did not add %q to treeOpen", dirA)
	}
	if got := h.a.withEntryPrompt(h.a.root, entries); len(got) != 2 {
		t.Fatalf("withEntryPrompt(wrong dir) = %v, want unchanged", got)
	}

	// Folder prompt is inserted at index 0 (before directories).
	h.a.beginEntry(h.a.root, true)
	gotFolder := h.a.withEntryPrompt(h.a.root, []string{dirA, top})
	wantFolder := []string{h.a.root + entrySuffix, dirA, top}
	if len(gotFolder) != len(wantFolder) || gotFolder[0] != wantFolder[0] || gotFolder[1] != wantFolder[1] || gotFolder[2] != wantFolder[2] {
		t.Fatalf("withEntryPrompt(folder) = %v, want %v", gotFolder, wantFolder)
	}

	// File prompt is inserted after directories and before files.
	h.a.beginEntry(h.a.root, false)
	gotFile := h.a.withEntryPrompt(h.a.root, []string{dirA, top})
	wantFile := []string{dirA, h.a.root + entrySuffix, top}
	if len(gotFile) != len(wantFile) || gotFile[0] != wantFile[0] || gotFile[1] != wantFile[1] || gotFile[2] != wantFile[2] {
		t.Fatalf("withEntryPrompt(file) = %v, want %v", gotFile, wantFile)
	}
}

func TestEntryPanelRenderAndEscape(t *testing.T) {
	root := writeTree(t, map[string]string{"a.txt": "a\n"})
	h := newHarness(t, root)

	// Render file entry prompt with an error message.
	h.a.beginEntry(h.a.root, false)
	h.a.createEntry.err = "boom error"
	h.tt.Frame()
	if _, ok := h.tt.Find("boom error"); !ok {
		t.Fatal("expected entryPanel to render error text")
	}

	// Render folder entry prompt and dismiss with Escape.
	h.a.beginEntry(h.a.root, true)
	h.tt.Frame()
	if h.a.createEntry == nil {
		t.Fatal("expected createEntry to be active before Escape")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.createEntry != nil {
		t.Fatalf("expected Escape to dismiss entryPanel, got %+v", h.a.createEntry)
	}
}

func TestSubmitEntryCallbacksAndErrors(t *testing.T) {
	t.Run("ignores mismatched prompt pointer", func(t *testing.T) {
		root := writeTree(t, map[string]string{"a.txt": "a\n"})
		h := newHarness(t, root)
		active := &entryPrompt{dir: h.a.root, name: "active.txt"}
		other := &entryPrompt{dir: h.a.root, name: "other.txt"}
		h.a.createEntry = active

		h.a.submitEntry(other)
		if h.a.createEntry != active {
			t.Fatal("submitEntry modified unrelated active prompt")
		}
		if _, err := os.Stat(filepath.Join(h.a.root, "other.txt")); !os.IsNotExist(err) {
			t.Fatalf("mismatched prompt unexpectedly created file: %v", err)
		}
	})

	t.Run("creates file and drains UI callback to refresh tree and open file", func(t *testing.T) {
		root := writeTree(t, map[string]string{"a.txt": "a\n"})
		h := newHarness(t, root)
		h.a.quick.files = []string{"stale"}
		h.a.quick.err = errors.New("stale")
		h.a.filter.forQuery = "stale"

		q := &entryPrompt{dir: h.a.root, name: "nested/created.txt", folder: false}
		h.a.createEntry = q
		h.a.submitEntry(q)
		if h.a.createEntry != nil {
			t.Fatal("expected submitEntry to clear createEntry while running")
		}

		wantPath := filepath.Join(h.a.root, "nested", "created.txt")
		h.settle(func() bool {
			d := h.a.docs[wantPath]
			return d != nil && !d.loading && h.a.quick.files == nil && h.a.quick.err == nil && h.a.filter.forQuery == ""
		})
		if _, err := os.Stat(wantPath); err != nil {
			t.Fatalf("expected created file on disk: %v", err)
		}
		if !h.a.treeOpen.Has(h.a.root) {
			t.Fatal("expected submitEntry callback to add dir to treeOpen")
		}
	})

	t.Run("creates folder via os.Mkdir without opening document", func(t *testing.T) {
		root := writeTree(t, map[string]string{"a.txt": "a\n"})
		h := newHarness(t, root)
		h.a.quick.files = []string{"stale"}
		h.a.filter.forQuery = "stale"

		q := &entryPrompt{dir: h.a.root, name: "sub/newfolder", folder: true}
		h.a.createEntry = q
		h.a.submitEntry(q)

		wantDir := filepath.Join(h.a.root, "sub", "newfolder")
		h.settle(func() bool {
			return h.a.quick.files == nil && h.a.filter.forQuery == ""
		})
		fi, err := os.Stat(wantDir)
		if err != nil || !fi.IsDir() {
			t.Fatalf("expected created directory %s, fi=%v err=%v", wantDir, fi, err)
		}
		if h.a.docs[wantDir] != nil {
			t.Fatal("folder creation unexpectedly opened document")
		}
	})

	t.Run("rolls back error into a.createEntry when no replacement prompt is open", func(t *testing.T) {
		root := writeTree(t, map[string]string{"exists.txt": "already here\n"})
		h := newHarness(t, root)

		q := &entryPrompt{dir: h.a.root, name: "exists.txt", folder: false}
		h.a.createEntry = q
		h.a.submitEntry(q)

		h.settle(func() bool { return h.a.createEntry == q })
		if q.err == "" {
			t.Fatal("expected q.err to be populated on O_EXCL failure")
		}
		if len(h.feedback) != 0 {
			t.Fatalf("expected rollback into createEntry rather than a.fail, got %+v", h.feedback)
		}
	})

	t.Run("reports error via a.fail when another createEntry is already active", func(t *testing.T) {
		root := writeTree(t, map[string]string{"exists.txt": "already here\n"})
		h := newHarness(t, root)

		q1 := &entryPrompt{dir: h.a.root, name: "exists.txt", folder: false}
		q2 := &entryPrompt{dir: h.a.root, name: "replacement.txt", folder: false}
		h.a.createEntry = q1
		h.a.submitEntry(q1)
		h.a.createEntry = q2

		h.settle(func() bool {
			_, ok := h.feedbackError()
			return ok
		})
		if h.a.createEntry != q2 {
			t.Fatal("failed submitEntry overwrote active replacement createEntry")
		}
		msg, ok := h.feedbackError()
		if !ok || msg != q1.err {
			t.Fatalf("feedbackError = (%q, %v), want %q", msg, ok, q1.err)
		}
	})

	t.Run("discards stale generation callback", func(t *testing.T) {
		root := writeTree(t, map[string]string{"a.txt": "a\n"})
		h := newHarness(t, root)
		h.a.quick.files = []string{"keep-me"}
		h.a.filter.forQuery = "keep-me"

		q := &entryPrompt{dir: h.a.root, name: "stale_created.txt", folder: false}
		h.a.createEntry = q
		h.a.submitEntry(q)
		h.a.gen++
		runOneQueuedPost(t, h)

		wantPath := filepath.Join(h.a.root, "stale_created.txt")
		if h.a.docs[wantPath] != nil {
			t.Fatal("stale submitEntry callback unexpectedly opened document")
		}
		if len(h.a.quick.files) != 1 || h.a.filter.forQuery != "keep-me" {
			t.Fatalf("stale submitEntry callback unexpectedly cleared caches: files=%v forQuery=%q", h.a.quick.files, h.a.filter.forQuery)
		}
	})
}

func TestOpenDropped(t *testing.T) {
	root := writeTree(t, map[string]string{
		"one.txt":     "one\n",
		"two.txt":     "two\n",
		"sub/dir.txt": "sub\n",
	})
	h := newHarness(t, root)
	one := filepath.Join(h.a.root, "one.txt")
	two := filepath.Join(h.a.root, "two.txt")
	subDir := filepath.Join(h.a.root, "sub")
	missing := filepath.Join(h.a.root, "missing.txt")

	// Drop regular file + non-regular directory + missing file into existing group.
	initialGroup := h.a.focus
	h.a.openDropped(initialGroup, sideNone, []string{subDir, missing, one})
	h.settle(func() bool { d := h.a.docs[one]; return d != nil && !d.loading })

	if !h.hasFeedback(locales.MsgCouldNotOpenDroppedFile() + subDir) {
		t.Fatalf("expected failure feedback for dropped directory, got %+v", h.feedback)
	}
	if !h.hasFeedback(locales.MsgCouldNotOpenDroppedFile() + missing) {
		t.Fatalf("expected failure feedback for missing dropped file, got %+v", h.feedback)
	}
	if len(h.a.groups()) != 1 {
		t.Fatalf("expected 1 group for sideNone drop, got %d", len(h.a.groups()))
	}

	// Drop two regular files with sideRight: must split once and open both in the new split group.
	h.clearFeedback()
	h.a.openDropped(initialGroup, sideRight, []string{one, two})
	h.settle(func() bool { d := h.a.docs[two]; return d != nil && !d.loading })

	groups := h.a.groups()
	if len(groups) != 2 {
		t.Fatalf("expected 2 groups after sideRight drop of 2 files, got %d", len(groups))
	}
	var splitGroup *group
	for _, g := range groups {
		if g != initialGroup {
			splitGroup = g
		}
	}
	if splitGroup == nil {
		t.Fatal("expected a new split group")
	}
	if !splitGroup.has(one) || !splitGroup.has(two) {
		t.Fatalf("expected both dropped files in split group, order=%v", splitGroup.order)
	}
}

func TestCopyEntry(t *testing.T) {
	t.Run("recursive directory copy, O_EXCL collision, and symlink preservation", func(t *testing.T) {
		tmp := t.TempDir()
		srcDir := filepath.Join(tmp, "src")
		if err := os.MkdirAll(filepath.Join(srcDir, "nested"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(srcDir, "nested", "hello.txt"), []byte("hello world"), 0o644); err != nil {
			t.Fatal(err)
		}
		symlinkCreated := false
		linkSrc := filepath.Join(srcDir, "rel.link")
		if err := os.Symlink("nested/hello.txt", linkSrc); err == nil {
			symlinkCreated = true
		} else if runtime.GOOS != "windows" {
			t.Fatalf("os.Symlink failed: %v", err)
		}

		dstDir := filepath.Join(tmp, "dst")
		if err := copyEntry(srcDir, dstDir); err != nil {
			t.Fatalf("copyEntry(dir) failed: %v", err)
		}
		got, err := os.ReadFile(filepath.Join(dstDir, "nested", "hello.txt"))
		if err != nil || string(got) != "hello world" {
			t.Fatalf("copied file = (%q, %v), want %q", got, err, "hello world")
		}
		if symlinkCreated {
			dstLink := filepath.Join(dstDir, "rel.link")
			fi, err := os.Lstat(dstLink)
			if err != nil || fi.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("expected symlink at %s, mode=%v err=%v", dstLink, fi, err)
			}
			target, err := os.Readlink(dstLink)
			// Windows recreates symlinks with backslash separators, so compare
			// the link target in slash form.
			if err != nil || filepath.ToSlash(target) != "nested/hello.txt" {
				t.Fatalf("readlink = (%q, %v), want %q", target, err, "nested/hello.txt")
			}
		}

		// O_EXCL collision on existing regular file must fail without overwriting.
		srcFile := filepath.Join(tmp, "new.txt")
		existingDst := filepath.Join(tmp, "existing.txt")
		if err := os.WriteFile(srcFile, []byte("new"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(existingDst, []byte("original"), 0o644); err != nil {
			t.Fatal(err)
		}
		err = copyEntry(srcFile, existingDst)
		if !errors.Is(err, os.ErrExist) {
			t.Fatalf("expected os.ErrExist on collision, got %v", err)
		}
		after, err := os.ReadFile(existingDst)
		if err != nil || string(after) != "original" {
			t.Fatalf("collision modified destination: %q err=%v", after, err)
		}
	})

	t.Run("rejects self-copy loop directly and through symlink", func(t *testing.T) {
		tmp := t.TempDir()
		dirA := filepath.Join(tmp, "dirA")
		sub := filepath.Join(dirA, "sub")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}

		if err := copyEntry(dirA, filepath.Join(sub, "dirA")); err == nil || !strings.Contains(err.Error(), "cannot copy a folder into itself") {
			t.Fatalf("expected self-copy error, got %v", err)
		}

		linkToSub := filepath.Join(tmp, "link-to-sub")
		if err := os.Symlink(sub, linkToSub); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlink creation unavailable on windows: %v", err)
			}
			t.Fatal(err)
		}
		if err := copyEntry(dirA, filepath.Join(linkToSub, "dirA")); err == nil || !strings.Contains(err.Error(), "cannot copy a folder into itself") {
			t.Fatalf("expected symlink-resolved self-copy error, got %v", err)
		}
	})

	t.Run("rejects non-regular files", func(t *testing.T) {
		tmp := t.TempDir()
		fifoPath := filepath.Join(tmp, "pipe")
		if !createUnsupportedTestFile(t, fifoPath) {
			t.Skip("non-regular FIFO test is unix-only")
		}
		err := copyEntry(fifoPath, filepath.Join(tmp, "pipe-copy"))
		if err == nil || !strings.Contains(err.Error(), "unsupported file type") {
			t.Fatalf("expected unsupported file type error, got %v", err)
		}
	})
}

func TestCopyInto(t *testing.T) {
	t.Run("copies files and reports partial failures", func(t *testing.T) {
		root := writeTree(t, map[string]string{"dest/keep.txt": "keep\n"})
		h := newHarness(t, root)
		srcDir := t.TempDir()
		goodSrc := filepath.Join(srcDir, "good.txt")
		if err := os.WriteFile(goodSrc, []byte("good content"), 0o644); err != nil {
			t.Fatal(err)
		}
		missingSrc := filepath.Join(srcDir, "missing.txt")
		destDir := filepath.Join(h.a.root, "dest")

		h.a.quick.files = []string{"stale"}
		h.a.quick.err = errors.New("stale")
		h.a.filter.forQuery = "stale"

		h.a.copyInto(destDir, []string{goodSrc, missingSrc})
		h.settle(func() bool {
			return h.a.quick.files == nil && h.a.quick.err == nil && h.a.filter.forQuery == "" && h.feedbackContains(locales.MsgCouldNotCopy())
		})

		copied, err := os.ReadFile(filepath.Join(destDir, "good.txt"))
		if err != nil || string(copied) != "good content" {
			t.Fatalf("expected good.txt copied, got (%q, %v)", copied, err)
		}
		if !h.a.treeOpen.Has(destDir) {
			t.Fatal("expected copyInto to expand destDir in treeOpen")
		}
		msg, ok := h.feedbackError()
		if !ok || !strings.Contains(msg, "missing.txt") {
			t.Fatalf("expected partial failure mentioning missing.txt, got (%q, %v)", msg, ok)
		}
	})

	t.Run("discards stale generation callback", func(t *testing.T) {
		root := writeTree(t, map[string]string{"dest/keep.txt": "keep\n"})
		h := newHarness(t, root)
		destDir := filepath.Join(h.a.root, "dest")
		missingSrc := filepath.Join(t.TempDir(), "nope.txt")

		h.a.quick.files = []string{"keep-me"}
		h.a.filter.forQuery = "keep-me"

		h.a.copyInto(destDir, []string{missingSrc})
		h.a.gen++
		runOneQueuedPost(t, h)

		if len(h.feedback) != 0 {
			t.Fatalf("expected stale copyInto callback to emit no feedback, got %+v", h.feedback)
		}
		if len(h.a.quick.files) != 1 || h.a.filter.forQuery != "keep-me" {
			t.Fatalf("stale copyInto callback unexpectedly cleared caches: files=%v forQuery=%q", h.a.quick.files, h.a.filter.forQuery)
		}
	})
}
