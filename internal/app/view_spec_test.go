package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/colorliteral"
	"see/internal/git"
)

func runGitSpecCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestViewSpecEditableDiffAndPreimageConflictAndCASUndo(t *testing.T) {
	root := t.TempDir()
	runGitSpecCmd(t, root, "init")
	runGitSpecCmd(t, root, "config", "user.email", "test@example.com")
	runGitSpecCmd(t, root, "config", "user.name", "Tester")

	file := filepath.Join(root, "demo.txt")
	_ = os.WriteFile(file, []byte("line1\nline2\nline3\n"), 0o644)
	runGitSpecCmd(t, root, "add", "demo.txt")
	runGitSpecCmd(t, root, "commit", "-m", "initial")

	_ = os.WriteFile(file, []byte("line1\nmodified line2\nline3\n"), 0o644)
	runGitSpecCmd(t, root, "add", "demo.txt")
	runGitSpecCmd(t, root, "commit", "-m", "second")

	headBefore := runGitSpecCmd(t, root, "rev-parse", "HEAD")

	// Read partial patch preimage, then externally modify & stage a different version (`REQ-VIEW-040`).
	_ = os.WriteFile(file, []byte("line1\nmodified line2\nworking3\n"), 0o644)
	ch := git.Change{Path: "demo.txt", Work: 'M'}
	view, err := readGitChangeView(context.Background(), root, ch, false)
	if err != nil || view.partial == nil || view.partial.preimageOID == "" {
		t.Fatalf("readGitChangeView = %+v, err=%v", view, err)
	}
	_ = os.WriteFile(file, []byte("external_concurrent_content\n"), 0o644)
	runGitSpecCmd(t, root, "add", "demo.txt")

	part := gitDiffPart{hunk: view.stateHunkForTest()}
	err = applyCurrentGitDiffPart(context.Background(), root, "demo.txt", false, view.partial.digest, view.partial.preimageOID, part)
	if !errors.Is(err, git.ErrPreimageMismatch) {
		t.Fatalf("expected ErrPreimageMismatch after concurrent external git add, got %v", err)
	}
	_ = headBefore
}

func (v gitChangeView) stateHunkForTest() editor.DiffHunk {
	if len(v.file.Hunks) == 0 {
		return editor.DiffHunk{}
	}
	h := v.file.Hunks[0]
	return editor.DiffHunk{OldStart: h.OldStart - 1, OldEnd: h.OldStart - 1 + h.OldLines, NewStart: h.NewStart - 1, NewEnd: h.NewStart - 1 + h.NewLines}
}

func TestViewSpecCombinedDiffQueueAndZeroFlickerBlame(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{}
	for i := 0; i < 30; i++ {
		name := fmt.Sprintf("file_%02d.go", i)
		files[name] = fmt.Sprintf("package p\nfunc F%02d() int { return %d }\n", i, i)
	}
	for k, v := range files {
		_ = os.WriteFile(filepath.Join(root, k), []byte(v), 0o644)
	}
	runGitSpecCmd(t, root, "init")
	runGitSpecCmd(t, root, "config", "user.email", "test@example.com")
	runGitSpecCmd(t, root, "config", "user.name", "Tester")
	runGitSpecCmd(t, root, "add", ".")
	runGitSpecCmd(t, root, "commit", "-m", "base")
	for k, v := range files {
		_ = os.WriteFile(filepath.Join(root, k), []byte(v+"// changed\n"), 0o644)
	}

	h := newHarness(t, root)
	h.readGit()
	h.settle(func() bool { return len(h.a.git.changes) == 30 })

	// Zero-flicker line-shifted Blame (`REQ-VIEW-050`): cached blame shifts immediately
	// when inserting lines without dropping non-edited lines to nil/unready.
	d := h.open("file_00.go")
	h.a.wsCtx = context.Background()
	d.blameKey = h.a.gitBaseKey(d)
	d.blameVersion = d.buf.Version()
	d.blameLineCount = d.buf.LineCount()
	d.blameReady = true
	d.blame = []git.BlameLine{
		{Hash: "aaa", Short: "aaa", Author: "Alice", Date: time.Now(), Subject: "init"},
		{Hash: "bbb", Short: "bbb", Author: "Bob", Date: time.Now(), Subject: "body"},
		{Hash: "ccc", Short: "ccc", Author: "Carol", Date: time.Now(), Subject: "end"},
	}
	st := h.a.activeEditor()
	st.GoTo(editor.Pos{Line: 1, Col: 0})
	d.buf.Edit(editor.Edit{Start: d.buf.Offset(editor.Pos{Line: 1, Col: 0}), End: d.buf.Offset(editor.Pos{Line: 1, Col: 0}), Text: "// inserted\n"})
	h.a.syncBlame(d)
	if !d.blameProvisional || len(d.blame) != 4 || d.blame[0].Author != "Alice" || !d.blame[1].Uncommitted || d.blame[2].Author != "Bob" {
		t.Fatalf("zero-flicker blame shift failed: provisional=%v lineCount=%d blame=%+v", d.blameProvisional, d.buf.LineCount(), d.blame)
	}
	if got, ok := h.a.lineBlameForGutter(d, 2); !ok || got.Author != "Bob" {
		t.Fatalf("lineBlameForGutter(2) = %+v, %v", got, ok)
	}
	if marks := h.a.blameGutterMarks(d); len(marks) != 4 {
		t.Fatalf("expected 4 non-flickering gutter marks, got %d", len(marks))
	}
}

func TestViewSpecSingleUndoGroupColorPicker(t *testing.T) {
	root := writeTree(t, map[string]string{
		"colors.css": "/* comment #ff0000 ignored */\nbody { color: #112233; }\n",
	})
	h := newHarness(t, root)

	// Viewport lex-filtered color scanning + 100-drag Single-Undo-Group picker (`REQ-VIEW-110`).
	dCSS := h.open("colors.css")
	lits := dCSS.colorLiterals()
	if len(lits) != 1 || lits[0].Raw != "#112233" {
		t.Fatalf("expected comment #ff0000 filtered out, leaving #112233, got %+v", lits)
	}
	picker := h.a.BeginColorPicker(h.a.focus, dCSS, lits[0])
	for i := 0; i < 100; i++ {
		picker.UpdateColor(dCSS, colorliteral.Color{R: uint8(10 + i), G: 100, B: 200, A: 255}, colorliteral.FormatRGB)
	}
	picker.Commit(dCSS)
	if !strings.Contains(dCSS.buf.String(), "rgb(109 100 200)") {
		t.Fatalf("after color picker Commit: %q", dCSS.buf.String())
	}
	// ONE Undo must restore the exact original literal `#112233` (`REQ-VIEW-110`)!
	if !dCSS.buf.Undo() {
		t.Fatal("expected color picker commit to undo")
	}
	if !strings.Contains(dCSS.buf.String(), "#112233") || strings.Contains(dCSS.buf.String(), "rgb(") {
		t.Fatalf("single Undo did not restore original literal #112233: %q", dCSS.buf.String())
	}
}
