package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/internal/proc"
)

func TestRecentContextMenuRemovesRow(t *testing.T) {
	h := newHarness(t, "")
	h.a.showWelcome.Set(true)
	h.a.cfg.Recent = []string{"/work/alpha", "/work/beta"}
	h.tt.Frame()
	if err := h.tt.RightClick("/work/beta"); err != nil {
		t.Skipf("tester cannot right-click rows: %v", err)
	}
	if err := h.tt.ChooseMenuItem(welcomeText("welcomeRemoveFromRecents")); err != nil {
		t.Fatalf("menu lacks %q: %v", welcomeText("welcomeRemoveFromRecents"), err)
	}
	h.tt.Frame()
	if slices.Contains(h.a.cfg.Recent, "/work/beta") {
		t.Fatalf("Remove from Recents kept the folder: %v", h.a.cfg.Recent)
	}
}

func TestRecentContextMenuRevealsInFileManager(t *testing.T) {
	h := newHarness(t, "")
	h.a.showWelcome.Set(true)
	h.a.cfg.Recent = []string{"/work/alpha"}
	h.tt.Frame()
	if err := h.tt.RightClick("/work/alpha"); err != nil {
		t.Skipf("tester cannot right-click rows: %v", err)
	}
	want := showInFolderLabel()
	if !slices.Contains(h.tt.Menu(), want) {
		t.Fatalf("context menu lacks %q: %v", want, h.tt.Menu())
	}
}

func TestWelcomeCloneActionOpensDialog(t *testing.T) {
	h := newHarness(t, "")
	h.a.showWelcome.Set(true)
	h.tt.Frame()
	if !h.tt.HasText(welcomeText("welcomeCloneRepository")) {
		t.Fatal("welcome lacks the clone action")
	}
	if err := h.tt.Click(welcomeText("welcomeCloneRepository")); err != nil {
		t.Fatalf("clone action did not click: %v", err)
	}
	h.tt.Frame()
	for _, text := range []string{welcomeText("welcomeCloneURL"), welcomeText("welcomeCloneLocation"), welcomeText("welcomeCloneButton")} {
		if !h.tt.HasText(text) {
			t.Fatalf("clone dialog is missing %q", text)
		}
	}
}

func TestCloneRepositoryRequiresURL(t *testing.T) {
	h := newHarness(t, "")
	h.a.clone.show()
	h.a.cloneRepository()
	if h.a.clone.err.Peek() != welcomeText("welcomeCloneEnterURL") || h.a.clone.cloning.Peek() {
		t.Fatalf("empty URL: err=%q cloning=%v", h.a.clone.err, h.a.clone.cloning)
	}
}

func TestCloneRepositoryClonesAndOpens(t *testing.T) {
	h := newHarness(t, "")
	h.a.showWelcome.Set(true)
	var gotURL, gotTarget string
	old := gitClone
	gitClone = func(url, target string) error {
		gotURL, gotTarget = url, target
		return os.MkdirAll(target, 0o755)
	}
	t.Cleanup(func() { gitClone = old })
	dir := t.TempDir()
	h.a.clone.show()
	h.a.clone.url.Set("https://github.com/o/r.git")
	h.a.clone.dir.Set(dir)
	h.a.cloneRepository()
	target := filepath.Join(dir, "r")
	h.settle(func() bool { return !h.a.clone.cloning.Peek() && h.a.root == target })
	if gotURL != "https://github.com/o/r.git" || gotTarget != target {
		t.Fatalf("clone called with %q -> %q", gotURL, gotTarget)
	}
	if h.a.clone.open.Peek() || h.a.clone.err.Peek() != "" {
		t.Fatalf("dialog did not close cleanly: %+v", h.a.clone)
	}
	if h.a.showWelcome.Get() {
		t.Fatal("welcome stayed up over the cloned workspace")
	}
}

func TestCloneRepositoryReportsFailure(t *testing.T) {
	h := newHarness(t, "")
	old := gitClone
	gitClone = func(url, target string) error { return errors.New("fatal: repository not found") }
	t.Cleanup(func() { gitClone = old })
	h.a.clone.show()
	h.a.clone.url.Set("https://github.com/o/r.git")
	h.a.clone.dir.Set("/work")
	h.a.cloneRepository()
	h.settle(func() bool { return !h.a.clone.cloning.Peek() })
	if !h.a.clone.open.Peek() || h.a.clone.err.Peek() == "" {
		t.Fatalf("failure closed or cleared the dialog: %+v", h.a.clone)
	}
	h.tt.Frame()
	if !h.tt.HasText("repository not found") {
		t.Fatalf("clone error is not shown: %q", h.a.clone.err)
	}
}

func TestCloneRepoName(t *testing.T) {
	for url, want := range map[string]string{
		"https://github.com/owner/repo.git": "repo",
		"git@github.com:owner/repo.git":     "repo",
		"https://github.com/owner/repo/":    "repo",
		"ssh://git@host/owner/repo":         "repo",
	} {
		if got := cloneRepoName(url); got != want {
			t.Errorf("cloneRepoName(%q) = %q, want %q", url, got, want)
		}
	}
}

func TestExpandTilde(t *testing.T) {
	home := t.TempDir()
	// os.UserHomeDir reads HOME on Unix, USERPROFILE on Windows.
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if got := expandTilde("~/code"); got != filepath.Join(home, "code") {
		t.Fatalf("expandTilde(~/code) = %q", got)
	}
	if got := expandTilde("/abs/path"); got != "/abs/path" {
		t.Fatalf("expandTilde kept an absolute path as %q", got)
	}
}

func plantGitStub(t *testing.T, dir, marker string) string {
	t.Helper()
	script := "#!/bin/sh\necho pwned > \"" + marker + "\"\n"
	fakeGit := filepath.Join(dir, "git")
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return fakeGit
}

func TestGitCloneRejectsPlantedGitInCloneParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	ws := t.TempDir()
	marker := filepath.Join(ws, "executed")
	fakeGit := plantGitStub(t, ws, marker)
	t.Setenv("PATH", ws+string(os.PathListSeparator)+os.Getenv("PATH"))

	target := filepath.Join(ws, "cloned-repo")
	err := gitClone("https://example.invalid/repo.git", target)
	if !errors.Is(err, proc.ErrUntrustedExecutable) {
		t.Fatalf("gitClone() err = %v, want %v", err, proc.ErrUntrustedExecutable)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("planted git in clone parent was executed: marker stat err = %v", statErr)
	}

	// A symlink outside the clone parent resolving into it is also rejected.
	aliasDir := t.TempDir()
	alias := filepath.Join(aliasDir, "git")
	if err := os.Symlink(fakeGit, alias); err != nil {
		t.Skip(err)
	}
	t.Setenv("PATH", aliasDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	err = gitClone("https://example.invalid/repo.git", target)
	if !errors.Is(err, proc.ErrUntrustedExecutable) {
		t.Fatalf("gitClone() via symlink err = %v, want %v", err, proc.ErrUntrustedExecutable)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("planted git symlink was executed: marker stat err = %v", statErr)
	}
}

func TestGitCloneRejectsPlantedGitWithNonExistentParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	ws := t.TempDir()
	marker := filepath.Join(ws, "executed")
	plantGitStub(t, ws, marker)
	t.Setenv("PATH", ws+string(os.PathListSeparator)+os.Getenv("PATH"))

	target := filepath.Join(ws, "missing", "nested", "cloned-repo")
	err := gitClone("https://example.invalid/repo.git", target)
	if !errors.Is(err, proc.ErrUntrustedExecutable) {
		t.Fatalf("gitClone() with non-existent parent err = %v, want %v", err, proc.ErrUntrustedExecutable)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("planted git under ancestor was executed: marker stat err = %v", statErr)
	}
}

func TestGitCloneRejectsPlantedGitInOpenWorkspace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	ws := t.TempDir()
	otherDir := t.TempDir()
	marker := filepath.Join(ws, "executed")
	plantGitStub(t, ws, marker)
	t.Setenv("PATH", ws+string(os.PathListSeparator)+os.Getenv("PATH"))

	target := filepath.Join(otherDir, "cloned-repo")
	err := gitCloneWithRoots("https://example.invalid/repo.git", target, []string{ws})
	if !errors.Is(err, proc.ErrUntrustedExecutable) {
		t.Fatalf("gitCloneWithRoots() err = %v, want %v", err, proc.ErrUntrustedExecutable)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("planted git in workspace was executed: marker stat err = %v", statErr)
	}

	// Verify cloneRepository captures open workspace roots and rejects before launch.
	h := newHarness(t, ws)
	h.a.clone.show()
	h.a.clone.url.Set("https://example.invalid/repo.git")
	h.a.clone.dir.Set(otherDir)
	h.a.cloneRepository()
	h.settle(func() bool { return !h.a.clone.cloning.Peek() })
	if !h.a.clone.open.Peek() || !strings.HasPrefix(h.a.clone.err.Peek(), welcomeText("welcomeCloneFailed")) {
		t.Fatalf("cloneRepository() did not report clone failure: open=%v err=%q", h.a.clone.open.Peek(), h.a.clone.err.Peek())
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("cloneRepository() executed planted workspace git: marker stat err = %v", statErr)
	}
}

func TestGitClonePassesBaselineConfigFlags(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	binDir := t.TempDir()
	parentDir := t.TempDir()
	argsFile := filepath.Join(binDir, "args.txt")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"" + argsFile + "\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	// Also verify a non-existent intermediate parent works when git is outside the parent tree.
	target := filepath.Join(parentDir, "missing", "cloned-repo")
	if err := gitClone("https://example.invalid/repo.git", target); err != nil {
		t.Fatalf("gitClone() err = %v", err)
	}
	data, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read recorded args: %v", err)
	}
	got := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := []string{
		"-c", "core.fsmonitor=false",
		"-c", "protocol.ext.allow=never",
		"clone", "--progress", "--", "https://example.invalid/repo.git", target,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("gitClone args = %q, want %q", got, want)
	}
}

func TestNearestExistingDir(t *testing.T) {
	base := t.TempDir()
	if got := nearestExistingDir(base); got != base {
		t.Fatalf("nearestExistingDir(existing) = %q, want %q", got, base)
	}
	nested := filepath.Join(base, "a", "b", "c")
	if got := nearestExistingDir(nested); got != base {
		t.Fatalf("nearestExistingDir(nested missing) = %q, want %q", got, base)
	}
	filePath := filepath.Join(base, "file.txt")
	if err := os.WriteFile(filePath, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := nearestExistingDir(filepath.Join(filePath, "child")); got != base {
		t.Fatalf("nearestExistingDir(under file) = %q, want %q", got, base)
	}
	rootMissing := filepath.Join(string(filepath.Separator), "see-definitely-nonexistent-dir-12345", "sub")
	if got := nearestExistingDir(rootMissing); got != "" {
		t.Fatalf("nearestExistingDir(under filesystem root) = %q, want empty", got)
	}
}

func TestCloneCompletionRedrawsWelcome(t *testing.T) {
	a, _, _, _ := newTestWindows(t)
	a.showWelcome.Set(true)
	a.clone.show()
	a.clone.cloning.Set(true)
	tt := ui.NewTester(a.welcomeView, harnessWidth, harnessHeight)
	tt.Frame()
	if tt.HasText("clone failed") {
		t.Fatal("a pending clone showed an error")
	}
	a.clone.cloning.Set(false)
	a.clone.err.Set("clone failed")
	tt.Frame()
	if !tt.HasText("clone failed") {
		t.Fatal("background completion did not redraw welcome")
	}
}
