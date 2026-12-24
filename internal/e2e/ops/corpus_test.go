package ops

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"see/internal/e2e"
	"see/internal/proc"
)

func TestFixtureRepoCloneMaterializesPinnedGitCorpus(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source")
	runGit(t, "init", source)
	if err := os.WriteFile(filepath.Join(source, "main.ts"), []byte("export const value = 1\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(source, "nested"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "nested", "README.md"), []byte("# fixture\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	runGit(t, "-C", source, "add", ".")
	runGit(t, "-C", source, "commit", "-m", "initial")
	commit := strings.TrimSpace(runGit(t, "-C", source, "rev-parse", "HEAD"))

	recorder, err := e2e.NewRecorder(filepath.Join(dir, "run"))
	if err != nil {
		t.Fatal(err)
	}
	finished := false
	defer func() {
		if !finished {
			_ = recorder.Finish(nil)
		}
	}()
	runner := e2e.NewRunner(&fakeDriver{}, recorder)
	target := filepath.Join(dir, "workspace")
	result, err := e2e.Do(context.Background(), runner, FixtureRepoCloneOp{URL: source, Commit: commit, Dir: target})
	if err != nil {
		t.Fatal(err)
	}
	if result.Commit != commit || result.Files != 2 || result.Bytes == 0 {
		t.Fatalf("clone result = %+v", result)
	}
	if data, err := os.ReadFile(filepath.Join(target, "main.ts")); err != nil || string(data) != "export const value = 1\n" {
		t.Fatalf("cloned main.ts = %q, %v", data, err)
	}
	if info, err := os.Stat(filepath.Join(target, ".git")); err != nil || !info.IsDir() {
		t.Fatalf("cloned .git = %v, %v", info, err)
	}
	if err := recorder.Finish(nil); err != nil {
		t.Fatal(err)
	}
	finished = true
	events := readEvents(t, filepath.Join(dir, "run"))
	params := events[1]["params"].(map[string]any)
	if params["url"] != source {
		t.Fatalf("local non-credential URL should remain readable: %v", params)
	}
	report, err := os.ReadFile(filepath.Join(dir, "run", "report.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(report), "fixture.repo.clone") {
		t.Fatalf("report lacks repository clone operation")
	}
}

func TestFixtureRepoCloneRedactsCredentialURL(t *testing.T) {
	op := FixtureRepoCloneOp{
		URL:    "https://user:secret@example.com/repo.git?token=abc",
		Commit: "0123456789abcdef0123456789abcdef01234567",
		Dir:    "workspace",
	}
	params := op.TraceParams().(fixtureRepoCloneTraceParams)
	if strings.Contains(params.URL, "secret") || strings.Contains(params.URL, "abc") {
		t.Fatalf("credential URL was not redacted: %q", params.URL)
	}
}

func runGit(t *testing.T, args ...string) string {
	t.Helper()
	cmd := proc.Command("git", args...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=fixture",
		"GIT_AUTHOR_EMAIL=fixture@example.com",
		"GIT_COMMITTER_NAME=fixture",
		"GIT_COMMITTER_EMAIL=fixture@example.com",
		"GIT_TERMINAL_PROMPT=0",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}
