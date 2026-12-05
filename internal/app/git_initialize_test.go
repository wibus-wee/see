package app

import (
	"os"
	"path/filepath"
	"testing"

	"see/internal/config"
	"see/locales"
)

// openGitNavigatorWithoutRepository opens root in the Git navigator and
// waits for discovery to finish finding no repository there.
func openGitNavigatorWithoutRepository(t *testing.T, root string) *harness {
	t.Helper()
	h := newHarness(t, root)
	h.a.git.autoFetch = false
	h.a.navigator = navGit
	h.readGit()
	if h.a.git.root != "" || h.a.git.err == "" {
		t.Fatalf("folder is not without a repository: root = %q, err = %q", h.a.git.root, h.a.git.err)
	}
	h.tt.Frame()
	return h
}

func TestGitInitializesWorkspaceFromWorkingCopy(t *testing.T) {
	pinGitEnv(t)
	root := writeTree(t, map[string]string{"a.txt": "a\n"})
	h := openGitNavigatorWithoutRepository(t, root)
	if !h.tt.HasText(locales.GitInitializeRepository()) {
		t.Fatal("the Git navigator does not offer to initialize a folder without a repository")
	}
	if err := h.tt.Click(locales.GitInitializeRepository()); err != nil {
		t.Fatal(err)
	}
	h.settle(func() bool { return h.a.git.root != "" && !h.a.git.loading })
	repository, err := filepath.EvalSymlinks(h.a.root)
	if err != nil {
		t.Fatal(err)
	}
	if !sameDirectory(h.a.git.root, repository) {
		t.Fatalf("initialized repository is %q, want %q", h.a.git.root, repository)
	}
	if _, err := os.Stat(filepath.Join(h.a.root, ".git")); err != nil {
		t.Fatalf("no repository on disk: %v", err)
	}
	if h.tt.HasText(locales.GitInitializeRepository()) {
		t.Fatal("the offer remains after initializing")
	}
	if !h.hasFeedback(locales.GitInitializedRepository()) {
		t.Fatalf("no success reported: %v", h.feedbackTexts())
	}
	if len(h.a.git.changes) != 1 || h.a.git.changes[0].Path != "a.txt" {
		t.Fatalf("initialized repository changes = %+v", h.a.git.changes)
	}
}

func TestGitInitializesWorkspaceWithAutoDiscover(t *testing.T) {
	pinGitEnv(t)
	root := writeTree(t, map[string]string{"a.txt": "a\n"})
	h := newHarnessWithConfig(t, root, &config.Config{ConfirmClose: true, GitAutoDiscover: true})
	h.a.git.autoFetch = false
	h.a.navigator = navGit
	h.a.scanGitRepositories()
	h.settle(func() bool { return h.a.git.repositoriesLoaded && !h.a.git.repositoryScanLoading })
	if !h.tt.HasText(locales.GitNoRepositoriesFound()) {
		t.Fatal("discovery without a repository does not say it found none")
	}
	if !h.tt.HasText(locales.GitInitializeRepository()) {
		t.Fatal("discovery without a repository does not offer to initialize one")
	}
	if err := h.tt.Click(locales.GitInitializeRepository()); err != nil {
		t.Fatal(err)
	}
	h.settle(func() bool { return h.a.git.root != "" && !h.a.git.loading && len(h.a.git.repositories) == 1 })
	if !sameDirectory(h.a.git.repositories[0], h.a.git.root) {
		t.Fatalf("discovered repositories = %v, want %q", h.a.git.repositories, h.a.git.root)
	}
	if _, err := os.Stat(filepath.Join(h.a.root, ".git")); err != nil {
		t.Fatalf("no repository on disk: %v", err)
	}
	if h.tt.HasText(locales.GitInitializeRepository()) {
		t.Fatal("the offer remains after initializing")
	}
}
