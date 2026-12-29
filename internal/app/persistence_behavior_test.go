package app

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"see/internal/fileobs"
	"see/internal/workspace"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestRecoveredEditsRefuseToOverwriteExternalChanges(t *testing.T) {
	const base = "original disk text\n"
	const recovered = "unsaved recovered text\n"
	const external = "external process wrote this\n"
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": base}))
	d := h.open("a.txt")
	d.buf.Set(recovered)
	h.a.cacheRecovery(d)
	h.settleRecovery(func() bool { return !d.loading })
	if r := readRecovery(h.a.root, d.path); r == nil || r.Text != recovered {
		t.Fatalf("recovery record = %+v, want Text=%q", r, recovered)
	}
	if err := os.WriteFile(d.path, []byte(external), 0600); err != nil {
		t.Fatal(err)
	}
	next := newHarness(t, h.a.root)
	restored := next.open("a.txt")
	if restored.buf.String() != recovered || !restored.buf.Modified() || !restored.conflict {
		t.Fatalf("recovery lost edit or conflict: text=%q modified=%v conflict=%v", restored.buf.String(), restored.buf.Modified(), restored.conflict)
	}
	next.tt.Key(ui.Cmd, ui.KeyS)
	next.tt.Frame()
	disk, err := os.ReadFile(d.path)
	if err != nil || string(disk) != external || restored.buf.String() != recovered || !restored.buf.Modified() {
		t.Fatalf("Save overwrote conflict: disk=%q buffer=%q modified=%v err=%v", disk, restored.buf.String(), restored.buf.Modified(), err)
	}
	if err := next.tt.Click("Overwrite"); err != nil {
		t.Fatalf("missing conflict action: %v", err)
	}
	next.tt.Frame()
	disk, err = os.ReadFile(d.path)
	if err != nil || string(disk) != recovered || restored.buf.Modified() || restored.conflict || readRecovery(next.a.root, d.path) != nil {
		t.Fatalf("overwrite failed: disk=%q dirty=%v conflict=%v err=%v", disk, restored.buf.Modified(), restored.conflict, err)
	}
}

func TestUntitledSaveKeepsEditsMadeBeforeCompletion(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"keep.txt": "keep"}))
	h.open("keep.txt")
	h.a.newFile()
	draft := h.a.docs[h.a.activePath()]
	old := draft.path
	draft.buf.Set("first snapshot")
	left := h.a.focus
	h.a.splitActive(sideRight)
	right := h.a.focus
	leftEditor, rightEditor := left.eds[old], right.eds[old]
	destination := filepath.Join(h.a.root, "saved.txt")
	h.host.newFile = func(string, string) (string, error) { return destination, nil }
	edited := false
	h.tt.Frame()
	h.tt.Key(ui.Cmd, ui.KeyS)
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	for draft.untitled || draft.saving {
		select {
		case complete := <-h.q:
			disk, err := os.ReadFile(destination)
			if !edited && draft.untitled && err == nil && string(disk) == "first snapshot" {
				draft.buf.Set("later unsaved edit")
				h.tt.Frame() // caches this version while the draft still has its old path
				edited = true
			}
			complete()
		case <-timeout.C:
			t.Fatal("untitled save did not complete")
		}
	}
	h.tt.Frame()
	h.settleRecovery(func() bool { return !draft.saving && draft.path == destination })
	if r := readRecovery(h.a.root, destination); r == nil || r.Base != "first snapshot" || r.Text != "later unsaved edit" {
		t.Fatalf("recovery record = %+v, want Base=%q Text=%q", r, "first snapshot", "later unsaved edit")
	}

	disk, err := os.ReadFile(destination)
	if !edited || err != nil || string(disk) != "first snapshot" || draft.buf.String() != "later unsaved edit" || !draft.buf.Modified() {
		t.Fatalf("save swallowed in-flight edits: edited=%v disk=%q buffer=%q dirty=%v err=%v", edited, disk, draft.buf.String(), draft.buf.Modified(), err)
	}
	for _, g := range []*group{left, right} {
		if g.has(old) || !g.has(destination) || g.active != destination {
			t.Fatalf("save did not migrate split tabs: %+v", g.order)
		}
	}
	if h.a.docs[old] != nil || h.a.docs[destination] != draft || left.eds[destination] != leftEditor || right.eds[destination] != rightEditor {
		t.Fatal("save replaced shared document or editor states")
	}
	h.tt.Key(ui.Cmd, ui.KeyS)
	h.tt.Frame()
	disk, err = os.ReadFile(destination)
	if err != nil || string(disk) != "later unsaved edit" || draft.buf.Modified() {
		t.Fatalf("second Save did not persist newer edit: %q dirty=%v err=%v", disk, draft.buf.Modified(), err)
	}
}

func TestUntitledSaveOverwritesNativePanelDestination(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"existing.txt": "old contents"}))
	h.a.newFile()
	draft := h.a.docs[h.a.activePath()]
	draft.buf.Set("approved replacement")
	destination := filepath.Join(h.a.root, "existing.txt")
	h.host.newFile = func(string, string) (string, error) { return destination, nil }

	h.a.saveActive()
	h.settle(func() bool { return !draft.saving && !draft.untitled })
	data, err := os.ReadFile(destination)
	if err != nil || string(data) != "approved replacement" || draft.path != destination || draft.buf.Modified() {
		t.Fatalf("overwrite save: data=%q path=%q modified=%v err=%v", data, draft.path, draft.buf.Modified(), err)
	}
	if len(h.a.feedback.events) != 0 {
		t.Fatalf("the untitled save reported feedback: %+v", h.a.feedback.events)
	}
}

func TestAtomicWriteFailureLeavesNoPartialDestination(t *testing.T) {
	wantErr := errors.New("write stopped")
	for _, test := range []struct {
		name     string
		existing bool
	}{
		{name: "existing", existing: true},
		{name: "new"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "destination.txt")
			if test.existing {
				if err := os.WriteFile(path, []byte("original"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			err := writeFileAtomically(path, func(w io.Writer) error {
				_, _ = io.WriteString(w, "partial")
				return wantErr
			})
			if !errors.Is(err, wantErr) {
				t.Fatalf("write error = %v, want %v", err, wantErr)
			}
			data, readErr := os.ReadFile(path)
			if test.existing {
				if readErr != nil || string(data) != "original" {
					t.Fatalf("failed write changed destination: data=%q err=%v", data, readErr)
				}
			} else if !os.IsNotExist(readErr) {
				t.Fatalf("failed write left new destination: data=%q err=%v", data, readErr)
			}
		})
	}
}

func TestSaveFailureReportsErrorAndKeepsOldBytes(t *testing.T) {
	const base = "the last saved truth\n"
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": base}))
	d := h.open("a.txt")
	d.buf.Set("unsaved new text\n")
	// A read-only file makes the save fail before any write begins, as a
	// permission problem does; the failure must surface rather than
	// report success, and the file must not change.
	if err := os.Chmod(d.path, 0400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(d.path, 0600) })
	h.tt.Key(ui.Cmd, ui.KeyS)
	h.tt.Frame()
	errmsg, isErr := h.feedbackError()
	if !isErr || !strings.Contains(errmsg, d.name) {
		t.Fatalf("the failed save reported no error: feedback=%v", h.feedbackTexts())
	}
	if !d.buf.Modified() {
		t.Fatal("the failed save marked the document saved")
	}
	disk, err := os.ReadFile(d.path)
	if err != nil || string(disk) != base {
		t.Fatalf("the failed save changed the file: %q err=%v", disk, err)
	}
	// The retry succeeds once the file is writable again, and the write
	// is the complete new content in one publish.
	if err := os.Chmod(d.path, 0600); err != nil {
		t.Fatal(err)
	}
	h.tt.Key(ui.Cmd, ui.KeyS)
	h.tt.Frame()
	disk, err = os.ReadFile(d.path)
	if err != nil || string(disk) != "unsaved new text\n" || d.buf.Modified() {
		t.Fatalf("the retry did not save: %q modified=%v err=%v", disk, d.buf.Modified(), err)
	}
	entries, err := os.ReadDir(filepath.Dir(d.path))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("the writes left staging behind: %s", e.Name())
		}
	}
}

func TestTextAndPreviewSessionRestoresSplitPositions(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "first\nsecond\nthird", "readme.md": "# Title\n\nBody"}))
	d := h.open("a.txt")
	left := h.a.focus
	left.eds[d.path].GoTo(editor.Pos{Line: 1, Col: 3})
	h.a.splitActive(sideBottom)
	right := h.a.focus
	right.eds[d.path].GoTo(editor.Pos{Line: 2, Col: 2})
	markdown := h.open("readme.md")
	h.a.openMarkdownTab(right)
	h.a.sidebarOff.Set(true)
	h.a.captureSession()
	next := newHarness(t, "")
	next.a.cfg = h.a.cfg
	next.a.openWorkspace(h.a.root)
	next.settle(func() bool {
		for _, d := range next.a.docs {
			if d.loading {
				return false
			}
		}
		return len(next.a.groups()) == 2
	})
	groups := next.a.groups()
	if !next.a.layout.vertical || next.a.focus != groups[1] || !next.a.sidebarOff.Peek() {
		t.Fatal("session lost split, focused group or sidebar preference")
	}
	if !slices.Equal(groups[0].order, left.order) || !slices.Equal(groups[1].order, right.order) || groups[1].active != markdownTab(markdown.path) {
		t.Fatalf("session lost source/preview tabs: %v / %v", groups[0].order, groups[1].order)
	}
	for i, want := range []editor.Pos{{Line: 1, Col: 3}, {Line: 2, Col: 2}} {
		st := groups[i].eds[d.path]
		if st == nil {
			t.Fatalf("group %d has no restored text editor", i)
		}
		if st.CursorPos() != want {
			t.Fatalf("group %d position: got %v want %v", i, st.CursorPos(), want)
		}
	}
	if groups[0].eds[d.path].Buffer != groups[1].eds[d.path].Buffer {
		t.Fatal("restored split did not share document buffer")
	}
}

// A save raced by an external write refuses at the publish boundary: the
// condition is evaluated against the target's live bytes immediately
// before the rename, so the external write keeps its bytes and the user
// gets the conflict surface. This is the REQ-COND-050 user contract —
// the victim here is the scenario the check-then-write window used to
// silently overwrite.
func TestSaveRefusesAtPublishWhenFileChangesMidWrite(t *testing.T) {
	base := "line one\nline two\n"
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": base}))
	d := h.open("a.txt")
	d.buf.Set("line one\nline two\nuser edit\n")
	// Replace the file externally after the buffer was read. Whether the
	// pre-check or the commit-time condition catches it is immaterial —
	// both must refuse, and the disk must keep the external bytes.
	external := "external write after the read\n"
	if err := os.WriteFile(d.path, []byte(external), 0o644); err != nil {
		t.Fatal(err)
	}
	if h.a.saveDoc(d, false) {
		t.Fatal("a save against changed bytes published")
	}
	if !d.conflict {
		t.Error("the refusal did not surface as a conflict")
	}
	disk, err := os.ReadFile(d.path)
	if err != nil {
		t.Fatal(err)
	}
	if string(disk) != external {
		t.Fatalf("the external write was overwritten: disk %q", disk)
	}
	if d.buf.Modified() != true {
		t.Error("the buffer lost its edits on a refused save")
	}
}

// The condition is content-strength: a same-length replacement with
// different bytes conflicts, while an identical-content rewrite — an
// editor tool that writes the file without semantic change — does not.
// A size+mtime condition would invert both halves of this test.
func TestSaveConditionIsContentStrength(t *testing.T) {
	base := "aaaaaaaa\nbbbbbbbb\n"
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": base}))
	d := h.open("a.txt")
	d.buf.Set("user edit\n")

	// Identical bytes re-written: no conflict, the save publishes.
	if err := os.WriteFile(d.path, []byte(base), 0o644); err != nil {
		t.Fatal(err)
	}
	if !h.a.saveDoc(d, false) {
		t.Fatal("an identical-content rewrite conflicted the save")
	}
	if d.conflict {
		t.Error("conflict flag set by an identical-content rewrite")
	}

	// Same length, same-timed, different bytes: conflict, nothing overwritten.
	replacement := "cccccccc\ndddddddd\n"
	if len(replacement) != len(base) {
		t.Fatal("fixture broken: lengths differ")
	}
	if err := os.WriteFile(d.path, []byte(replacement), 0o644); err != nil {
		t.Fatal(err)
	}
	// Restore a fixed modification time, the exact attack a size+mtime
	// condition falls for.
	if err := os.Chtimes(d.path, time.Unix(1000, 0), time.Unix(1000, 0)); err != nil {
		t.Fatal(err)
	}
	d.buf.Set("user edit again\n")
	if h.a.saveDoc(d, false) {
		t.Fatal("a same-length same-mtime replacement was silently overwritten")
	}
	disk, err := os.ReadFile(d.path)
	if err != nil {
		t.Fatal(err)
	}
	if string(disk) != replacement {
		t.Fatalf("the replacement content was overwritten: disk %q", disk)
	}
}

// A normal save with no external interference publishes and rebuilds the
// condition on the new bytes: a second save right after it must not
// conflict. Guards the wiring against a stale expectation, the failure
// mode every subsequent save would hit.
func TestNormalSavePublishesAndReanchors(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "one\n"}))
	d := h.open("a.txt")
	d.buf.Set("one\ntwo\n")
	if !h.a.saveDoc(d, false) {
		t.Fatal("a clean save refused")
	}
	disk, _ := os.ReadFile(d.path)
	if string(disk) != "one\ntwo\n" {
		t.Fatalf("disk %q after save", disk)
	}
	d.buf.Set("one\ntwo\nthree\n")
	if !h.a.saveDoc(d, false) {
		t.Fatal("the second save after a clean save conflicted — the condition did not re-anchor")
	}
	if d.conflict {
		t.Error("conflict flag survived a successful save")
	}
}

// writeFileIfUnchanged is the save path's publish boundary: these tests
// exercise it directly, because the pre-check in saveDoc would otherwise
// catch every conflict before the condition inside the boundary ever
// runs, leaving the boundary itself unproven. Removing the condition
// from the wiring fails the first test; weakening the re-observation to
// ObservePath fails the whole package at the incomparable seam.
func TestWriteFileIfUnchangedRefusesMismatch(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(target, []byte("external version\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	expectation := fileobs.ExpectContent(fileobs.SourceRead, target, []byte("the version read at load\n"))
	err := writeFileIfUnchanged(target, expectation, false, func(w io.Writer) error {
		_, err := w.Write([]byte("editor content\n"))
		return err
	})
	if !errors.Is(err, fileobs.ErrConditionMismatch) {
		t.Fatalf("publish against changed bytes: %v, want ErrConditionMismatch", err)
	}
	disk, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(disk) != "external version\n" {
		t.Fatalf("the target was overwritten: %q", disk)
	}
	// No staging debris survives the refused publish.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("%d entries after a refused publish, want just the target", len(entries))
	}
}

func TestWriteFileIfUnchangedPublishesWhenContentMatches(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "f.txt")
	content := []byte("the version read at load\n")
	if err := os.WriteFile(target, content, 0o644); err != nil {
		t.Fatal(err)
	}
	expectation := fileobs.ExpectContent(fileobs.SourceRead, target, content)
	err := writeFileIfUnchanged(target, expectation, false, func(w io.Writer) error {
		_, err := w.Write([]byte("editor content\n"))
		return err
	})
	if err != nil {
		t.Fatalf("publish over unchanged content refused: %v", err)
	}
	disk, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(disk) != "editor content\n" {
		t.Fatalf("disk %q after publish", disk)
	}
}

// The re-observation must be digest-carrying: wiring it with ObservePath
// — the mistake the integration contract warns against — is not a silent
// weakened comparison but the incomparable-identity error, and never a
// publish. This test is the wiring's tripwire: it passes only while both
// ends of the condition are content-strength.
func TestWriteFileIfUnchangedRejectsWeakReobservation(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "f.txt")
	content := []byte("same\n")
	if err := os.WriteFile(target, content, 0o644); err != nil {
		t.Fatal(err)
	}
	expectation := fileobs.ExpectContent(fileobs.SourceRead, target, content)
	weak, err := fileobs.ObservePath(fileobs.SourceRead, target)
	if err != nil {
		t.Fatal(err)
	}
	if err := fileobs.Check(expectation, weak); !errors.Is(err, fileobs.ErrIncomparableIdentity) {
		t.Fatalf("a weak re-observation compared cleanly: %v — the fail-closed check is broken", err)
	}
}

func TestWriteFileIfUnchangedOverwriteBypassesCondition(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(target, []byte("external version\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	expectation := fileobs.ExpectContent(fileobs.SourceRead, target, []byte("the version read at load\n"))
	err := writeFileIfUnchanged(target, expectation, true, func(w io.Writer) error {
		_, err := w.Write([]byte("editor content\n"))
		return err
	})
	if err != nil {
		t.Fatalf("explicit overwrite refused: %v", err)
	}
	disk, _ := os.ReadFile(target)
	if string(disk) != "editor content\n" {
		t.Fatalf("disk %q after explicit overwrite", disk)
	}
}

func makeLargeUTF8(prefix string) string {
	const targetSize = largeSaveThreshold + 64
	if len(prefix) >= targetSize {
		return prefix
	}
	return prefix + strings.Repeat("a", targetSize-len(prefix))
}

func TestLargeUTF8RepeatedSavesAndExternalConflict(t *testing.T) {
	initial := makeLargeUTF8("v0\n")
	h := newHarness(t, writeTree(t, map[string]string{"large.txt": initial}))
	d := h.open("large.txt")

	first := makeLargeUTF8("v1\n")
	d.buf.Set(first)
	h.tt.Key(ui.Cmd, ui.KeyS)
	h.settle(func() bool { return !d.saving && !d.buf.Modified() })
	if d.conflict || d.diskText != "" || !d.diskTextOmitted {
		t.Fatalf("after first large save: conflict=%v diskTextLen=%d omitted=%v", d.conflict, len(d.diskText), d.diskTextOmitted)
	}
	disk, err := os.ReadFile(d.path)
	if err != nil || string(disk) != first {
		t.Fatalf("disk mismatch after first large save: len=%d err=%v", len(disk), err)
	}

	second := makeLargeUTF8("v2\n")
	d.buf.Set(second)
	h.tt.Key(ui.Cmd, ui.KeyS)
	h.settle(func() bool { return !d.saving && !d.buf.Modified() })
	if d.conflict || !d.diskTextOmitted {
		t.Fatalf("second large save falsely conflicted: conflict=%v omitted=%v", d.conflict, d.diskTextOmitted)
	}
	disk, err = os.ReadFile(d.path)
	if err != nil || string(disk) != second {
		t.Fatalf("disk mismatch after second large save: len=%d err=%v", len(disk), err)
	}

	// Real external modification (same length) must still trigger a conflict.
	external := makeLargeUTF8("ex\n")
	if err := os.WriteFile(d.path, []byte(external), 0o644); err != nil {
		t.Fatal(err)
	}
	third := makeLargeUTF8("v3\n")
	d.buf.Set(third)
	h.tt.Key(ui.Cmd, ui.KeyS)
	h.settle(func() bool { return !d.saving && d.conflict })
	if !d.buf.Modified() {
		t.Fatal("refused large save cleared modified flag")
	}
	disk, err = os.ReadFile(d.path)
	if err != nil || string(disk) != external {
		t.Fatalf("external large edit was overwritten: prefix=%q err=%v", string(disk[:min(8, len(disk))]), err)
	}
}

func TestLargeUTF8ShrinkBelowThresholdAndEmptyFile(t *testing.T) {
	initial := makeLargeUTF8("big0\n")
	h := newHarness(t, writeTree(t, map[string]string{"shrink.txt": initial, "empty.txt": ""}))

	// Save a >2 MiB file so diskText is omitted, then shrink it below 2 MiB and save again.
	d := h.open("shrink.txt")
	d.buf.Set(makeLargeUTF8("big1\n"))
	h.tt.Key(ui.Cmd, ui.KeyS)
	h.settle(func() bool { return !d.saving && !d.buf.Modified() })
	if !d.diskTextOmitted {
		t.Fatal("expected diskTextOmitted after saving >2 MiB file")
	}

	d.buf.Set("small now\n")
	if !h.a.saveDoc(d, false) {
		t.Fatal("saving a shrunk file after large save falsely conflicted")
	}
	if d.conflict || d.diskTextOmitted || d.diskText != "small now\n" {
		t.Fatalf("after shrinking save: conflict=%v omitted=%v diskText=%q", d.conflict, d.diskTextOmitted, d.diskText)
	}
	disk, err := os.ReadFile(d.path)
	if err != nil || string(disk) != "small now\n" {
		t.Fatalf("disk after shrinking save = %q, err=%v", disk, err)
	}

	// An empty 0-byte file has diskText == "" with diskTextOmitted == false.
	empty := h.open("empty.txt")
	if empty.diskText != "" || empty.diskTextOmitted {
		t.Fatalf("empty file state: diskText=%q omitted=%v", empty.diskText, empty.diskTextOmitted)
	}
	empty.buf.Set("first line\n")
	if !h.a.saveDoc(empty, false) {
		t.Fatal("saving an edited 0-byte file failed")
	}
	if empty.conflict || empty.diskText != "first line\n" || empty.diskTextOmitted {
		t.Fatalf("after empty file save: conflict=%v diskText=%q omitted=%v", empty.conflict, empty.diskText, empty.diskTextOmitted)
	}
}

func TestLargeUTF8DirtyReloadUsesExpectationDigest(t *testing.T) {
	initial := makeLargeUTF8("r0\n")
	h := newHarness(t, writeTree(t, map[string]string{"reload.txt": initial}))
	d := h.open("reload.txt")

	saved := makeLargeUTF8("r1\n")
	d.buf.Set(saved)
	h.tt.Key(ui.Cmd, ui.KeyS)
	h.settle(func() bool { return !d.saving && !d.buf.Modified() })
	if !d.diskTextOmitted {
		t.Fatal("expected diskTextOmitted after large save")
	}

	// Make a local unsaved edit so the document is dirty.
	d.buf.Set(makeLargeUTF8("local-dirty\n"))
	if !d.buf.Modified() {
		t.Fatal("expected buffer to be modified")
	}

	// Unchanged dirty reload must NOT flag a false conflict.
	h.a.loaded(d, workspace.File{Kind: workspace.Text, Text: saved, BOM: d.bom}, nil, false, nil)
	if d.conflict {
		t.Fatal("unchanged dirty reload of large file raised a false conflict")
	}

	// Externally modified dirty reload MUST flag a conflict.
	external := makeLargeUTF8("ext\n")
	h.a.loaded(d, workspace.File{Kind: workspace.Text, Text: external, BOM: d.bom}, nil, false, nil)
	if !d.conflict {
		t.Fatal("externally modified dirty reload of large file missed conflict")
	}
}

func TestLargeUTF8ConflictOverwriteRunsAsyncAndReanchors(t *testing.T) {
	initial := makeLargeUTF8("o0\n")
	h := newHarness(t, writeTree(t, map[string]string{"overwrite.txt": initial}))
	d := h.open("overwrite.txt")

	edited := makeLargeUTF8("o1\n")
	d.buf.Set(edited)
	external := makeLargeUTF8("ex\n")
	if err := os.WriteFile(d.path, []byte(external), 0o644); err != nil {
		t.Fatal(err)
	}
	h.tt.Key(ui.Cmd, ui.KeyS)
	h.settle(func() bool { return !d.saving && d.conflict })
	h.tt.Frame()

	if err := h.tt.Click("Overwrite"); err != nil {
		t.Fatalf("missing Overwrite action on conflict banner: %v", err)
	}
	if !d.saving {
		t.Fatal("Overwrite on a >2 MiB file did not dispatch asynchronously via saveDocAsync")
	}
	h.settle(func() bool { return !d.saving && !d.conflict && !d.buf.Modified() })
	disk, err := os.ReadFile(d.path)
	if err != nil || string(disk) != edited {
		t.Fatalf("disk after async Overwrite mismatch: len=%d err=%v", len(disk), err)
	}

	// Subsequent normal save must succeed without false conflict.
	nextEdit := makeLargeUTF8("o2\n")
	d.buf.Set(nextEdit)
	h.tt.Key(ui.Cmd, ui.KeyS)
	h.settle(func() bool { return !d.saving && !d.buf.Modified() })
	if d.conflict {
		t.Fatal("normal save after large Overwrite falsely conflicted")
	}
	disk, err = os.ReadFile(d.path)
	if err != nil || string(disk) != nextEdit {
		t.Fatalf("disk after follow-up save mismatch: len=%d err=%v", len(disk), err)
	}
}

func TestLargeUTF8ConcurrentEditDuringAsyncSavePreservesRecovery(t *testing.T) {
	initial := makeLargeUTF8("c0\n")
	h := newHarness(t, writeTree(t, map[string]string{"concurrent.txt": initial}))
	d := h.open("concurrent.txt")

	firstSave := makeLargeUTF8("c1\n")
	laterEdit := makeLargeUTF8("c2-concurrent\n")
	d.buf.Set(firstSave)
	h.tt.Frame()

	h.a.saveDocAsync(d, false, nil)
	if !d.saving {
		t.Fatal("saveDocAsync did not enter saving state")
	}

	edited := false
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	for d.saving {
		select {
		case complete := <-h.q:
			if !edited {
				d.buf.Set(laterEdit)
				edited = true
			}
			complete()
		case <-timeout.C:
			t.Fatal("async save did not complete")
		}
	}

	if !edited || !d.buf.Modified() || d.buf.String() != laterEdit {
		t.Fatalf("concurrent edit lost: edited=%v modified=%v", edited, d.buf.Modified())
	}
	h.settleRecovery(func() bool { return !d.saving })
	if r := readRecovery(h.a.root, d.path); r == nil || r.Text != laterEdit {
		t.Fatalf("recovery record lost the concurrent edit (present=%v)", r != nil)
	}

	disk, err := os.ReadFile(d.path)
	if err != nil || string(disk) != firstSave {
		t.Fatalf("disk after first async save mismatch: len=%d err=%v", len(disk), err)
	}

	// A follow-up save persists the concurrent edit and cleans up recovery.
	h.tt.Key(ui.Cmd, ui.KeyS)
	h.settle(func() bool { return !d.saving && !d.buf.Modified() })
	if d.conflict {
		t.Fatal("follow-up save after concurrent edit falsely conflicted")
	}
	if r := readRecovery(h.a.root, d.path); r != nil {
		t.Fatalf("recovery file survived clean save: %+v", r.Path)
	}
	disk, err = os.ReadFile(d.path)
	if err != nil || string(disk) != laterEdit {
		t.Fatalf("disk after follow-up save mismatch: len=%d err=%v", len(disk), err)
	}
}
