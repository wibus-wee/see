package app

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"see/internal/encoding"
	"see/locales"
)

func TestGuardDirtySaveUntitledCancelAndOverlap(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "alpha\n"}))
	h.a.newFile()
	draft := h.a.docs[h.a.activePath()]
	draft.buf.Set("unsaved draft")

	pickStarted := make(chan struct{})
	releasePick := make(chan struct{})
	var confirmCalls atomic.Int32
	h.host.confirm = func(string) (int, error) {
		confirmCalls.Add(1)
		return 0, nil // Save
	}
	h.host.newFile = func(string, string) (string, error) {
		close(pickStarted)
		<-releasePick
		return "", nil // Cancel Save-As
	}

	proceeded := false
	if !h.a.guardDirty([]*doc{draft}, func() { proceeded = true }) {
		t.Fatal("guardDirty did not block dirty untitled document")
	}

	// Drain confirm callback so saveUntitled begins and blocks in PickNewFile.
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case <-pickStarted:
			goto picking
		case fn := <-h.q:
			fn()
		case <-timeout.C:
			t.Fatal("saveUntitled did not invoke PickNewFile")
		}
	}

picking:
	// While saveDocs is actively running, a.confirm stays non-nil and blocks overlapping prompts.
	if h.a.confirm.Get() == nil {
		t.Fatal("a.confirm cleared while saveUntitled was still in flight")
	}
	if !h.a.guardDirty([]*doc{draft}, func() { proceeded = true }) {
		t.Fatal("overlapping guardDirty did not block while saveDocs was active")
	}
	if got := confirmCalls.Load(); got != 1 {
		t.Fatalf("overlapping guardDirty spawned duplicate dialog: confirmCalls=%d, want 1", got)
	}

	close(releasePick)
	h.settle(func() bool { return h.a.confirm.Get() == nil && !draft.saving })

	if proceeded {
		t.Fatal("cancelled Save-As unexpectedly ran proceed()")
	}
	if !draft.untitled || h.a.docs[draft.path] != draft || !draft.buf.Modified() {
		t.Fatalf("cancelled Save-As did not keep untitled doc open and dirty: untitled=%v modified=%v", draft.untitled, draft.buf.Modified())
	}

	// A subsequent close/quit prompt works normally after cancellation.
	h.host.confirm = func(string) (int, error) {
		confirmCalls.Add(1)
		return 1, nil // Discard
	}
	if !h.a.guardDirty([]*doc{draft}, func() { proceeded = true }) {
		t.Fatal("second guardDirty did not prompt after cancelled Save-As")
	}
	h.settle(func() bool { return proceeded && h.a.confirm.Get() == nil })
	if got := confirmCalls.Load(); got != 2 {
		t.Fatalf("expected second confirmation dialog, got confirmCalls=%d", got)
	}
}

func TestGuardDirtySyncSaveDocFailuresClearConfirm(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, h *harness, d *doc)
	}{
		{
			name: "disk conflict",
			setup: func(t *testing.T, _ *harness, d *doc) {
				d.buf.Set("local edit\n")
				if err := os.WriteFile(d.path, []byte("external edit\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "encoding error",
			setup: func(_ *testing.T, _ *harness, d *doc) {
				d.charset = encoding.CharsetWin1252
				expectOnDisk(d)
				d.buf.Set("cannot encode 😀 in win1252\n")
			},
		},
		{
			name: "write error",
			setup: func(_ *testing.T, h *harness, d *doc) {
				missing := filepath.Join(h.a.root, "missing-dir", "a.txt")
				delete(h.a.docs, d.path)
				d.path = missing
				d.pendingCreate = true
				h.a.docs[missing] = d
				d.buf.Set("write will fail\n")
			},
		},
		{
			name: "lossy buffer",
			setup: func(_ *testing.T, _ *harness, d *doc) {
				d.lossy = true
				d.buf.Set("lossy edit\n")
			},
		},
		{
			name: "git conflict resolution",
			setup: func(_ *testing.T, h *harness, d *doc) {
				h.a.git.resolvingPath = d.path
				d.buf.Set("resolving edit\n")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, writeTree(t, map[string]string{"a.txt": "initial\n"}))
			d := h.open("a.txt")
			tc.setup(t, h, d)

			h.host.confirm = func(string) (int, error) { return 0, nil } // Save
			proceeded := false
			if !h.a.guardDirty([]*doc{d}, func() { proceeded = true }) {
				t.Fatal("guardDirty did not prompt for dirty doc")
			}
			h.settle(func() bool { return h.a.confirm.Get() == nil })
			if proceeded {
				t.Fatalf("%s: save failure unexpectedly ran proceed()", tc.name)
			}

			// Subsequent prompt must not be deadlocked.
			h.host.confirm = func(string) (int, error) { return 2, nil } // Cancel
			if !h.a.guardDirty([]*doc{d}, func() { proceeded = true }) {
				t.Fatalf("%s: subsequent guardDirty did not prompt", tc.name)
			}
			h.settle(func() bool { return h.a.confirm.Get() == nil })
		})
	}
}

func TestGuardDirtyAsyncSaveDocFailuresAndRetryDetached(t *testing.T) {
	t.Run("disk conflict", func(t *testing.T) {
		h := newHarness(t, writeTree(t, map[string]string{"big.txt": makeLargeUTF8("b0\n")}))
		d := h.open("big.txt")
		d.buf.Set(makeLargeUTF8("b1\n"))
		if err := os.WriteFile(d.path, []byte(makeLargeUTF8("ext\n")), 0o644); err != nil {
			t.Fatal(err)
		}

		h.host.confirm = func(string) (int, error) { return 0, nil }
		proceeded := false
		if !h.a.guardDirty([]*doc{d}, func() { proceeded = true }) {
			t.Fatal("guardDirty did not prompt")
		}
		h.settle(func() bool { return h.a.confirm.Get() == nil && !d.saving && d.conflict })
		if proceeded {
			t.Fatal("async disk conflict unexpectedly ran proceed()")
		}
	})

	t.Run("encoding error", func(t *testing.T) {
		h := newHarness(t, writeTree(t, map[string]string{"big.txt": makeLargeUTF8("e0\n")}))
		d := h.open("big.txt")
		d.charset = encoding.CharsetWin1252
		expectOnDisk(d)
		d.buf.Set(makeLargeUTF8("😀\n"))

		h.host.confirm = func(string) (int, error) { return 0, nil }
		proceeded := false
		if !h.a.guardDirty([]*doc{d}, func() { proceeded = true }) {
			t.Fatal("guardDirty did not prompt")
		}
		h.settle(func() bool { return h.a.confirm.Get() == nil && !d.saving })
		if proceeded {
			t.Fatal("async encoding error unexpectedly ran proceed()")
		}
	})

	t.Run("write error and detached retry", func(t *testing.T) {
		h := newHarness(t, writeTree(t, map[string]string{"big.txt": makeLargeUTF8("w0\n")}))
		d := h.open("big.txt")
		missing := filepath.Join(h.a.root, "missing-async-dir", "big.txt")
		delete(h.a.docs, d.path)
		d.path = missing
		d.pendingCreate = true
		h.a.docs[missing] = d
		edited := makeLargeUTF8("w1\n")
		d.buf.Set(edited)

		h.host.confirm = func(string) (int, error) { return 0, nil }
		proceeded := false
		if !h.a.guardDirty([]*doc{d}, func() { proceeded = true }) {
			t.Fatal("guardDirty did not prompt")
		}
		h.settle(func() bool { return h.a.confirm.Get() == nil && !d.saving })
		if proceeded {
			t.Fatal("async write error unexpectedly ran proceed()")
		}

		// Fix the directory and click Retry on the error banner.
		if err := os.MkdirAll(filepath.Dir(missing), 0o755); err != nil {
			t.Fatal(err)
		}
		h.tt.Frame()
		if err := h.tt.Click(locales.Retry()); err != nil {
			t.Fatalf("missing Retry action on async save failure banner: %v", err)
		}
		h.settle(func() bool { return !d.saving && !d.buf.Modified() })

		if proceeded {
			t.Fatal("Retry after async save failure unexpectedly ran settled guardDirty proceed()")
		}
		disk, err := os.ReadFile(missing)
		if err != nil || string(disk) != edited {
			t.Fatalf("Retry did not persist file cleanly: len=%d err=%v", len(disk), err)
		}
	})

	t.Run("concurrent edit during async save", func(t *testing.T) {
		h := newHarness(t, writeTree(t, map[string]string{"big.txt": makeLargeUTF8("c0\n")}))
		d := h.open("big.txt")
		d.buf.Set(makeLargeUTF8("c1\n"))

		h.host.confirm = func(string) (int, error) { return 0, nil }
		proceeded := false
		if !h.a.guardDirty([]*doc{d}, func() { proceeded = true }) {
			t.Fatal("guardDirty did not prompt")
		}

		// Wait for guardDirty's confirm callback to kick off saveDocAsync.
		h.settle(func() bool { return d.saving })

		laterEdit := makeLargeUTF8("c2-concurrent\n")
		edited := false
		timeout := time.NewTimer(10 * time.Second)
		defer timeout.Stop()
		for h.a.confirm.Get() != nil || d.saving {
			select {
			case fn := <-h.q:
				if !edited {
					d.buf.Set(laterEdit)
					edited = true
				}
				fn()
			case <-timeout.C:
				t.Fatal("async save did not settle after concurrent edit")
			}
		}

		if proceeded {
			t.Fatal("concurrent edit during saveDocAsync unexpectedly ran proceed()")
		}
		if h.a.confirm.Get() != nil {
			t.Fatal("a.confirm remained set after concurrent edit during saveDocAsync")
		}
		if !d.buf.Modified() || d.buf.String() != laterEdit {
			t.Fatalf("concurrent edit not preserved: modified=%v", d.buf.Modified())
		}
	})
}

func TestGuardDirtySaveUntitledWriteErrorRetryAndConcurrentEdit(t *testing.T) {
	t.Run("write error and detached retry", func(t *testing.T) {
		h := newHarness(t, writeTree(t, map[string]string{"a.txt": "alpha\n"}))
		h.a.newFile()
		draft := h.a.docs[h.a.activePath()]
		draft.buf.Set("untitled content")

		dest := filepath.Join(h.a.root, "missing-untitled-dir", "saved.txt")
		h.host.confirm = func(string) (int, error) { return 0, nil }
		h.host.newFile = func(string, string) (string, error) { return dest, nil }

		proceeded := false
		if !h.a.guardDirty([]*doc{draft}, func() { proceeded = true }) {
			t.Fatal("guardDirty did not prompt")
		}
		h.settle(func() bool { return h.a.confirm.Get() == nil && !draft.saving })
		if proceeded {
			t.Fatal("saveUntitled write error unexpectedly ran proceed()")
		}

		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			t.Fatal(err)
		}
		h.tt.Frame()
		if err := h.tt.Click(locales.Retry()); err != nil {
			t.Fatalf("missing Retry action on saveUntitled failure banner: %v", err)
		}
		h.settle(func() bool { return !draft.saving && !draft.untitled && !draft.buf.Modified() })

		if proceeded {
			t.Fatal("Retry after saveUntitled failure unexpectedly ran settled guardDirty proceed()")
		}
		data, err := os.ReadFile(dest)
		if err != nil || string(data) != "untitled content" {
			t.Fatalf("saveUntitled Retry did not write expected content: %q err=%v", data, err)
		}
	})

	t.Run("concurrent edit during saveUntitled write", func(t *testing.T) {
		h := newHarness(t, writeTree(t, map[string]string{"a.txt": "alpha\n"}))
		h.a.newFile()
		draft := h.a.docs[h.a.activePath()]
		draft.buf.Set("first draft")

		dest := filepath.Join(h.a.root, "concurrent-untitled.txt")
		pickDone := make(chan struct{})
		releasePick := make(chan struct{})
		h.host.confirm = func(string) (int, error) { return 0, nil }
		h.host.newFile = func(string, string) (string, error) {
			close(pickDone)
			<-releasePick
			return dest, nil
		}

		proceeded := false
		if !h.a.guardDirty([]*doc{draft}, func() { proceeded = true }) {
			t.Fatal("guardDirty did not prompt")
		}

		// Wait until PickNewFile is in flight (draining guardDirty's confirm post).
		// PickNewFile blocks until released, so the saveUntitled completion post
		// cannot queue yet and this loop only ever sees the confirm post.
		timeout := time.NewTimer(10 * time.Second)
		defer timeout.Stop()
		for {
			select {
			case <-pickDone:
				goto afterPick
			case fn := <-h.q:
				fn()
			case <-timeout.C:
				t.Fatal("PickNewFile was not called")
			}
		}

	afterPick:
		close(releasePick)
		// Run PickNewFile's completion post (which calls write() and snapshots d.buf),
		// then edit d.buf before writeFileAtomically's completion post runs.
		select {
		case fn := <-h.q:
			fn()
		case <-timeout.C:
			t.Fatal("PickNewFile completion post did not arrive")
		}
		draft.buf.Set("edited during write")
		h.settle(func() bool { return h.a.confirm.Get() == nil && !draft.saving })

		if proceeded {
			t.Fatal("concurrent edit during saveUntitled unexpectedly ran proceed()")
		}
		if h.a.confirm.Get() != nil {
			t.Fatal("a.confirm remained set after concurrent edit during saveUntitled")
		}
		if !draft.buf.Modified() || draft.buf.String() != "edited during write" {
			t.Fatalf("concurrent edit lost: modified=%v text=%q", draft.buf.Modified(), draft.buf.String())
		}
	})
}

func TestGuardDirtyEarlyAbortsAndReplacedConfirmation(t *testing.T) {
	t.Run("saveUntitled d.saving already true", func(t *testing.T) {
		h := newHarness(t, writeTree(t, map[string]string{"a.txt": "alpha\n"}))
		h.a.newFile()
		draft := h.a.docs[h.a.activePath()]
		draft.buf.Set("draft")
		draft.saving = true

		h.host.confirm = func(string) (int, error) { return 0, nil }
		proceeded := false
		if !h.a.guardDirty([]*doc{draft}, func() { proceeded = true }) {
			t.Fatal("guardDirty did not prompt")
		}
		h.settle(func() bool { return h.a.confirm.Get() == nil })
		if proceeded {
			t.Fatal("saveUntitled early abort on d.saving ran proceed()")
		}
	})

	t.Run("saveDocAsync d.saving already true", func(t *testing.T) {
		h := newHarness(t, writeTree(t, map[string]string{"big.txt": makeLargeUTF8("s0\n")}))
		d := h.open("big.txt")
		d.buf.Set(makeLargeUTF8("s1\n"))
		d.saving = true

		h.host.confirm = func(string) (int, error) { return 0, nil }
		proceeded := false
		if !h.a.guardDirty([]*doc{d}, func() { proceeded = true }) {
			t.Fatal("guardDirty did not prompt")
		}
		h.settle(func() bool { return h.a.confirm.Get() == nil })
		if proceeded {
			t.Fatal("saveDocAsync early abort on d.saving ran proceed()")
		}
	})

	t.Run("stale workspace generation during saveUntitled", func(t *testing.T) {
		h := newHarness(t, writeTree(t, map[string]string{"a.txt": "alpha\n"}))
		h.a.newFile()
		draft := h.a.docs[h.a.activePath()]
		draft.buf.Set("draft")

		pickStarted := make(chan struct{})
		releasePick := make(chan struct{})
		h.host.confirm = func(string) (int, error) { return 0, nil }
		h.host.newFile = func(string, string) (string, error) {
			close(pickStarted)
			<-releasePick
			return filepath.Join(h.a.root, "late.txt"), nil
		}

		proceeded := false
		if !h.a.guardDirty([]*doc{draft}, func() { proceeded = true }) {
			t.Fatal("guardDirty did not prompt")
		}
		timeout := time.NewTimer(10 * time.Second)
		defer timeout.Stop()
		for {
			select {
			case <-pickStarted:
				goto bumpGen
			case fn := <-h.q:
				fn()
			case <-timeout.C:
				t.Fatal("PickNewFile was not called")
			}
		}

	bumpGen:
		h.a.gen++
		close(releasePick)
		h.settle(func() bool { return h.a.confirm.Get() == nil })
		if proceeded {
			t.Fatal("stale generation in saveUntitled ran proceed()")
		}
	})

	t.Run("stale workspace generation during saveDocAsync", func(t *testing.T) {
		h := newHarness(t, writeTree(t, map[string]string{"big.txt": makeLargeUTF8("g0\n")}))
		d := h.open("big.txt")
		d.buf.Set(makeLargeUTF8("g1\n"))

		h.host.confirm = func(string) (int, error) { return 0, nil }
		proceeded := false
		if !h.a.guardDirty([]*doc{d}, func() { proceeded = true }) {
			t.Fatal("guardDirty did not prompt")
		}
		h.settle(func() bool { return d.saving })
		h.a.gen++
		h.settle(func() bool { return h.a.confirm.Get() == nil })
		if proceeded {
			t.Fatal("stale generation in saveDocAsync ran proceed()")
		}
	})

	t.Run("replaced confirmation is not cleared", func(t *testing.T) {
		h := newHarness(t, writeTree(t, map[string]string{"a.txt": "alpha\n"}))
		h.a.newFile()
		draft := h.a.docs[h.a.activePath()]
		draft.buf.Set("draft")

		pickStarted := make(chan struct{})
		releasePick := make(chan struct{})
		h.host.confirm = func(string) (int, error) { return 0, nil }
		h.host.newFile = func(string, string) (string, error) {
			close(pickStarted)
			<-releasePick
			return "", errors.New("cancelled")
		}

		proceeded := false
		if !h.a.guardDirty([]*doc{draft}, func() { proceeded = true }) {
			t.Fatal("guardDirty did not prompt")
		}
		timeout := time.NewTimer(10 * time.Second)
		defer timeout.Stop()
		for {
			select {
			case <-pickStarted:
				goto replaceConfirm
			case fn := <-h.q:
				fn()
			case <-timeout.C:
				t.Fatal("PickNewFile was not called")
			}
		}

	replaceConfirm:
		replacement := &confirmation{message: "newer prompt"}
		h.a.confirm.Set(replacement)
		close(releasePick)
		h.settle(func() bool { return !draft.saving })

		if proceeded {
			t.Fatal("failed saveUntitled ran proceed()")
		}
		if h.a.confirm.Get() != replacement {
			t.Fatal("settled saveDocs cleared a replacement confirmation instance")
		}
	})
}

func TestApproveProjectQuitRecoversAfterFailedOrCancelledSave(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "alpha\n"}))
	h.a.newFile()
	draft := h.a.docs[h.a.activePath()]
	draft.buf.Set("unsaved quit draft")

	win := &fakeProjectWindowHost{}
	projects := []*projectWindow{{app: h.a, win: win}}

	// First quit attempt: user clicks Save, then cancels Save-As.
	h.host.confirm = func(string) (int, error) { return 0, nil } // Save
	h.host.newFile = func(string, string) (string, error) { return "", nil }
	quitApproved := false
	approveProjectQuit(projects, func() { quitApproved = true })
	h.settle(func() bool { return h.a.confirm.Get() == nil && !draft.saving })
	if quitApproved {
		t.Fatal("approveProjectQuit succeeded despite cancelled Save-As")
	}

	// Second quit attempt: user clicks Save and picks a valid file -> quit succeeds.
	dest := filepath.Join(h.a.root, "quit-saved.txt")
	h.host.newFile = func(string, string) (string, error) { return dest, nil }
	approveProjectQuit(projects, func() { quitApproved = true })
	h.settle(func() bool { return quitApproved && h.a.confirm.Get() == nil })

	data, err := os.ReadFile(dest)
	if err != nil || string(data) != "unsaved quit draft" {
		t.Fatalf("quit save did not persist file: %q err=%v", data, err)
	}
}

func TestCloseWithoutConfirmationDiscards(t *testing.T) {
	for _, untitled := range []bool{false, true} {
		t.Run(map[bool]string{false: "existing", true: "untitled"}[untitled], func(t *testing.T) {
			h := newHarness(t, writeTree(t, map[string]string{"a.txt": "original"}))
			d := h.open("a.txt")
			if untitled {
				h.a.newFile()
				d = h.a.docs[h.a.activePath()]
			}
			d.buf.Set("unsaved")
			h.a.cfg.ConfirmClose = false
			h.host.confirm = func(string) (int, error) {
				t.Error("unexpected confirmation")
				return 2, nil
			}
			h.a.closeDoc(d.path)
			h.tt.Frame()
			if h.a.confirm.Get() != nil || h.a.docs[d.path] != nil {
				t.Fatal("dirty document was not closed")
			}
			if untitled {
				h.settleFrames(func() bool {
					d.cache.mu.Lock()
					defer d.cache.mu.Unlock()
					return d.cache.removed
				})
			}
			content, err := os.ReadFile(d.path)
			if untitled {
				if !os.IsNotExist(err) {
					t.Fatalf("discarded draft remains: %v", err)
				}
			} else if err != nil || string(content) != "original" {
				t.Fatalf("disk content changed: %q, %v", content, err)
			}
		})
	}
}
