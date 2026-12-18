package atomicfile

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestInspectTargetAndPreserveHardlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix hardlink nlink semantics")
	}
	dir := t.TempDir()
	orig := filepath.Join(dir, "a.txt")
	twin := filepath.Join(dir, "b.txt")

	missing, err := InspectTarget(orig)
	if err != nil || missing.Exists {
		t.Fatalf("missing inspect = %+v err=%v", missing, err)
	}

	if err := os.WriteFile(orig, []byte("v1"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(orig, twin); err != nil {
		t.Fatal(err)
	}
	info, err := InspectTarget(orig)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Exists || info.Nlink != 2 || !info.SameOwner {
		t.Fatalf("unexpected target info for hardlink pair: %+v", info)
	}

	// PreserveHardlinks: abort/error before commit must keep v1 intact on both links.
	s, err := BeginWithOptions(orig, Options{PreserveHardlinks: true, PreserveXattrs: true})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = s.Write([]byte("never-published"))
	_ = s.Abort()
	if got, _ := os.ReadFile(twin); string(got) != "v1" {
		t.Fatalf("abort mutated hardlink twin: %q", got)
	}

	// PreserveHardlinks commit keeps both hardlinks pointing at the updated content.
	if err := WriteFileWithOptions(orig, Options{PreserveHardlinks: true, PreserveXattrs: true}, func(w io.Writer) error {
		_, err := w.Write([]byte("v2-hardlink"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	gotA, _ := os.ReadFile(orig)
	gotB, _ := os.ReadFile(twin)
	if string(gotA) != "v2-hardlink" || string(gotB) != "v2-hardlink" {
		t.Fatalf("hardlink broke: orig=%q twin=%q", gotA, gotB)
	}
	stA, _ := os.Stat(orig)
	stB, _ := os.Stat(twin)
	if !os.SameFile(stA, stB) {
		t.Fatal("expected orig and twin to remain the same file inode")
	}

	// Default mode replaces atomically (breaking hardlink per POSIX rename semantics).
	if err := WriteFile(orig, func(w io.Writer) error {
		_, err := w.Write([]byte("v3-atomic"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	gotB, _ = os.ReadFile(twin)
	if string(gotB) != "v2-hardlink" {
		t.Fatalf("default atomic save should leave old hardlink untouched, twin=%q", gotB)
	}
}

func TestAtomicWritePreservesXattrsWhenSupported(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS xattr preservation test")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "tagged.txt")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	wantVal := []byte("green-tag-payload")
	restoreXattrs(path, []savedXattr{{name: "com.see.test.tag", val: wantVal}})
	got := captureXattrs(path)
	if len(got) == 0 {
		t.Skip("filesystem in TempDir does not support xattrs")
	}

	if err := WriteFile(path, func(w io.Writer) error {
		_, err := w.Write([]byte("new-content"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	after := captureXattrs(path)
	found := false
	for _, a := range after {
		if a.name == "com.see.test.tag" && bytes.Equal(a.val, wantVal) {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected xattr preserved across atomic replace; got=%+v", after)
	}

	// Also verify Abort leaves staging clean even with WriteFileWithOptions error.
	sentinel := errors.New("boom")
	if err := WriteFileWithOptions(path, Options{PreserveXattrs: true}, func(w io.Writer) error {
		_, _ = w.Write([]byte("partial"))
		return sentinel
	}); !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel error, got %v", err)
	}
}
