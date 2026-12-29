package prreview

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"see/internal/proc"
	"strings"
	"testing"
	"time"
)

func TestRejectUnanchoredDraft(t *testing.T) {
	r := Review{}
	if err := r.Submit(context.Background(), "COMMENT", "", []Draft{{Path: "a", Side: "RIGHT", Body: "x"}}); err == nil {
		t.Fatal("accepted line zero")
	}
}

func TestSubmissionPinnedAndErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	bin := t.TempDir()
	dir := t.TempDir()
	script := `#!/bin/sh
case "$*" in
*--jq*) echo "$HEAD_FIXTURE";;
*) cat > payload; if [ "$FAIL" = yes ]; then echo 'review rejected' >&2; exit 1; fi;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	r := Review{dir: dir, repo: "owner/repo", host: "github.com", HeadSHA: "abc", Number: 1}
	drafts := []Draft{{Path: "file", Side: "LEFT", Body: "deleted", Line: 3}, {Path: "file", Side: "RIGHT", Body: "added", Line: 4}}
	submit := func() error { return r.Submit(context.Background(), "COMMENT", "summary", drafts) }
	t.Setenv("HEAD_FIXTURE", "def")
	if err := submit(); err == nil {
		t.Fatal("submitted stale review")
	}
	path := filepath.Join(dir, "payload")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("stale mutation attempted")
	}
	t.Setenv("HEAD_FIXTURE", "abc")
	if err := submit(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Commit   string `json:"commit_id"`
		Comments []Draft
	}
	if err := json.Unmarshal(b, &payload); err != nil || payload.Commit != "abc" || !reflect.DeepEqual(payload.Comments, drafts) {
		t.Fatalf("unexpected payload %s", b)
	}
	t.Setenv("FAIL", "yes")
	if err := submit(); err == nil || !strings.Contains(err.Error(), "review rejected") {
		t.Fatal(err)
	}
	r.dir = bin
	if err := submit(); !errors.Is(err, proc.ErrUntrustedExecutable) {
		t.Fatal(err)
	}
}

func TestLoadOutdatedThreadAfterForcePush(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	bin := t.TempDir()
	script := `#!/bin/sh
case "$*" in
'pr view 7 '*) echo '{"number":7,"url":"https://github.com/o/r/pull/7","baseRefOid":"base","headRefOid":"head","author":{"login":"author"}}';;
*base...head*) echo patch;;
*'user --jq'*) echo viewer;;
*reviews\?*) echo '[[{"user":{"login":"viewer"},"submitted_at":"today","commit_id":"old"}]]';;
*old...head*) echo diverged;;
*graphql*) echo '[{"data":{"repository":{"pullRequest":{"headRefOid":"head","reviewThreads":{"nodes":[{"id":"thread","isOutdated":true,"originalLine":19,"comments":{"nodes":[{"diffHunk":"@@ hunk","body":"note"}]}}]}}}}}]';;
*) exit 9;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	r, err := Load(context.Background(), t.TempDir(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if r.Diff != "patch\n" || r.IntervalError == "" || r.PreviousSHA != "old" || len(r.Threads) != 1 || !r.Threads[0].IsOutdated || r.Threads[0].Comments[0].OriginalDiffHunk != "@@ hunk" {
		t.Fatalf("unexpected review %+v", r)
	}
}

func TestLoadParallelSpeedup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	bin := t.TempDir()
	barrier := t.TempDir()
	// Each of the 4 independent gh calls records its arrival in BARRIER_DIR and
	// waits until all 4 are simultaneously in-flight before returning. If any of
	// the 4 calls were reverted to run sequentially, the barrier would never
	// complete and the context timeout would fail the test deterministically
	// without depending on tight wall-clock thresholds under -race CI load.
	script := `#!/bin/sh
if [ "$GH_PROMPT_DISABLED" != "1" ]; then
	echo "missing GH_PROMPT_DISABLED=1" >&2
	exit 8
fi
wait_barrier() {
	: > "$BARRIER_DIR/$1"
	while [ ! -f "$BARRIER_DIR/diff" ] || [ ! -f "$BARRIER_DIR/user" ] || [ ! -f "$BARRIER_DIR/reviews" ] || [ ! -f "$BARRIER_DIR/graphql" ]; do
		sleep 0.02
	done
}
case "$*" in
'pr view 42 '*) echo '{"number":42,"title":"Parallel load","url":"https://github.com/o/r/pull/42","baseRefOid":"base","headRefOid":"head","author":{"login":"author"},"baseRefName":"main","headRefName":"feat","state":"OPEN"}';;
*base...head*) wait_barrier diff; echo full-patch;;
*'user --jq'*) wait_barrier user; echo viewer;;
*reviews\?*) wait_barrier reviews; echo '[[{"user":{"login":"viewer"},"submitted_at":"2026-01-01T00:00:00Z","commit_id":"old"}]]';;
*old...head\?per_page=1*) echo ahead;;
*old...head*) echo interval-patch;;
*graphql*) wait_barrier graphql; echo '[{"data":{"repository":{"pullRequest":{"headRefOid":"head","reviewThreads":{"nodes":[{"id":"t1","path":"a.go","line":10,"diffSide":"RIGHT","comments":{"nodes":[{"author":{"login":"reviewer"},"diffHunk":"@@ h","body":"looks good"}]}}]}}}}}]';;
*) echo "unexpected args: $*" >&2; exit 9;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("BARRIER_DIR", barrier)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	start := time.Now()
	r, err := Load(ctx, t.TempDir(), 42)
	elapsed := time.Since(start)
	if err != nil {
		entries, _ := os.ReadDir(barrier)
		arrived := make([]string, 0, len(entries))
		for _, e := range entries {
			arrived = append(arrived, e.Name())
		}
		t.Fatalf("Load failed after %v (barrier arrivals: %v): %v", elapsed, arrived, err)
	}
	if r.Number != 42 || r.Title != "Parallel load" || r.Author != "author" ||
		r.Diff != "full-patch\n" || r.PreviousSHA != "old" ||
		r.IntervalDiff != "interval-patch\n" || r.IntervalError != "" ||
		len(r.Threads) != 1 || r.Threads[0].ID != "t1" {
		t.Fatalf("unexpected review %+v", r)
	}
	for _, name := range []string{"diff", "user", "reviews", "graphql"} {
		if _, err := os.Stat(filepath.Join(barrier, name)); err != nil {
			t.Fatalf("expected barrier marker %q: %v", name, err)
		}
	}
	t.Logf("parallel Load rendezvous completed in %v", elapsed)
}

func TestLoadFatalErrorCancelsSiblings(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	bin := t.TempDir()
	script := `#!/bin/sh
case "$*" in
'pr view 7 '*) echo '{"number":7,"url":"https://github.com/o/r/pull/7","baseRefOid":"base","headRefOid":"head","author":{"login":"author"}}';;
*reviews\?*) echo 'reviews failed' >&2; exit 1;;
*base...head*|*'user --jq'*|*graphql*) exec sleep 5;;
*) exit 9;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

	start := time.Now()
	_, err := Load(context.Background(), t.TempDir(), 7)
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "reviews failed") {
		t.Fatalf("expected reviews error, got %v", err)
	}
	if elapsed >= 2*time.Second {
		t.Fatalf("Load took %v after fatal error, sibling subprocesses were not cancelled promptly", elapsed)
	}
}

func TestLoadParentContextCancel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	bin := t.TempDir()
	script := `#!/bin/sh
case "$*" in
'pr view 7 '*) echo '{"number":7,"url":"https://github.com/o/r/pull/7","baseRefOid":"base","headRefOid":"head","author":{"login":"author"}}';;
*base...head*|*'user --jq'*|*reviews\?*|*graphql*) exec sleep 5;;
*) exit 9;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)

	start := time.Now()
	_, err := Load(ctx, t.TempDir(), 7)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected cancellation error, got nil")
	}
	if elapsed >= 2*time.Second {
		t.Fatalf("Load took %v after context cancellation, subprocesses were not terminated promptly", elapsed)
	}
}

func TestLoadIntervalDiffErrorNonFatal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	bin := t.TempDir()
	script := `#!/bin/sh
case "$*" in
'pr view 7 '*) echo '{"number":7,"url":"https://github.com/o/r/pull/7","baseRefOid":"base","headRefOid":"head","author":{"login":"author"}}';;
*base...head*) echo full-patch;;
*'user --jq'*) echo viewer;;
*reviews\?*) echo '[[{"user":{"login":"viewer"},"submitted_at":"2026-01-01T00:00:00Z","commit_id":"old"}]]';;
*old...head\?per_page=1*) echo ahead;;
*old...head*) echo 'compare too large' >&2; exit 1;;
*graphql*) echo '[{"data":{"repository":{"pullRequest":{"headRefOid":"head","reviewThreads":{"nodes":[]}}}}}]';;
*) exit 9;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

	r, err := Load(context.Background(), t.TempDir(), 7)
	if err != nil {
		t.Fatalf("expected non-fatal interval error, got %v", err)
	}
	if r.Diff != "full-patch\n" || r.PreviousSHA != "old" || r.IntervalDiff != "" || !strings.Contains(r.IntervalError, "compare too large") {
		t.Fatalf("unexpected review %+v", r)
	}
}

func TestLoadRejectsUntrustedExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	if _, err := Load(context.Background(), bin, 7); !errors.Is(err, proc.ErrUntrustedExecutable) {
		t.Fatalf("expected ErrUntrustedExecutable, got %v", err)
	}
}

func TestSetResolved(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)

	bin := t.TempDir()
	dir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "gh.log")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$GH_LOG"
if [ "$FAIL" = yes ]; then
	echo 'mutation denied' >&2
	exit 1
fi
echo '{"data":{}}'
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("GH_LOG", logPath)

	r := Review{
		dir:     dir,
		repo:    "owner/repo",
		host:    "github.com",
		Number:  12,
		Threads: []Thread{{ID: "PRRT_1", Path: "a.go", Line: 4}},
	}

	// Unknown thread ID fails before invoking gh.
	if err := r.SetResolved(context.Background(), "PRRT_missing", true); err == nil || !strings.Contains(err.Error(), "thread not found") {
		t.Fatalf("SetResolved(unknown) = %v, want thread not found", err)
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("unknown thread ID should not invoke gh, log stat err = %v", err)
	}

	// Resolve mutation.
	if err := r.SetResolved(context.Background(), "PRRT_1", true); err != nil {
		t.Fatalf("SetResolved(true) failed: %v", err)
	}
	// Reopen (unresolve) mutation.
	if err := r.SetResolved(context.Background(), "PRRT_1", false); err != nil {
		t.Fatalf("SetResolved(false) failed: %v", err)
	}

	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(logBytes)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 gh invocations, got %d:\n%s", len(lines), string(logBytes))
	}
	if !strings.Contains(lines[0], "resolveReviewThread") || !strings.Contains(lines[0], "id=PRRT_1") {
		t.Fatalf("resolve call args = %q", lines[0])
	}
	if !strings.Contains(lines[1], "unresolveReviewThread") || !strings.Contains(lines[1], "id=PRRT_1") {
		t.Fatalf("unresolve call args = %q", lines[1])
	}

	// gh command failure propagates stderr.
	t.Setenv("FAIL", "yes")
	if err := r.SetResolved(context.Background(), "PRRT_1", true); err == nil || !strings.Contains(err.Error(), "mutation denied") {
		t.Fatalf("SetResolved(fail) = %v, want mutation denied", err)
	}

	// Untrusted executable inside repo dir is rejected.
	r.dir = bin
	if err := r.SetResolved(context.Background(), "PRRT_1", true); !errors.Is(err, proc.ErrUntrustedExecutable) {
		t.Fatalf("SetResolved(untrusted) = %v, want ErrUntrustedExecutable", err)
	}
}

func TestReplyThreadValidationAndMultilineDraft(t *testing.T) {
	r := &Review{
		dir:     t.TempDir(),
		repo:    "o/r",
		host:    "github.com",
		Number:  3,
		HeadSHA: "abc",
		Threads: []Thread{{ID: "PRRT_1"}},
	}
	if _, err := r.ReplyThread(context.Background(), "PRRT_1", "   "); err == nil {
		t.Fatal("expected empty reply body error")
	}
	if _, err := r.ReplyThread(context.Background(), "PRRT_UNKNOWN", "hello"); err == nil {
		t.Fatal("expected unknown thread error")
	}
	if err := r.Submit(context.Background(), "COMMENT", "", []Draft{{Path: "a.go", Side: "RIGHT", StartLine: 10, Line: 5, Body: "bad range"}}); err == nil {
		t.Fatal("expected invalid StartLine > Line error")
	}
}

func TestReplyThreadUsesStdinJSONAndChecksGraphQLErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	bin := t.TempDir()
	dir := t.TempDir()
	argsLog := filepath.Join(t.TempDir(), "args.log")
	stdinLog := filepath.Join(t.TempDir(), "stdin.log")
	script := `#!/bin/sh
printf '%s\n' "$*" > "$GH_ARGS"
cat > "$GH_STDIN"
if [ "$GQL_ERR" = yes ]; then
	echo '{"errors":[{"message":"thread locked"}]}'
	exit 0
fi
if [ "$GQL_EMPTY" = yes ]; then
	echo '{"data":{"addPullRequestReviewThreadReply":{"comment":{}}}}'
	exit 0
fi
echo '{"data":{"addPullRequestReviewThreadReply":{"comment":{"body":"--flag body","author":{"login":"reviewer"}}}}}'
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("GH_ARGS", argsLog)
	t.Setenv("GH_STDIN", stdinLog)

	r := &Review{
		dir:     dir,
		repo:    "o/r",
		host:    "github.com",
		Number:  3,
		Threads: []Thread{{ID: "PRRT_1"}},
	}
	got, err := r.ReplyThread(context.Background(), "PRRT_1", "--flag body")
	if err != nil {
		t.Fatalf("ReplyThread failed: %v", err)
	}
	if got.Body != "--flag body" || got.Author.Login != "reviewer" {
		t.Fatalf("unexpected comment %+v", got)
	}
	argvBytes, _ := os.ReadFile(argsLog)
	stdinBytes, _ := os.ReadFile(stdinLog)
	if strings.Contains(string(argvBytes), "--flag body") {
		t.Fatalf("reply body leaked into argv: %s", string(argvBytes))
	}
	if !strings.Contains(string(stdinBytes), `"--flag body"`) || !strings.Contains(string(stdinBytes), `"PRRT_1"`) {
		t.Fatalf("stdin JSON missing variables: %s", string(stdinBytes))
	}

	t.Setenv("GQL_ERR", "yes")
	if _, err := r.ReplyThread(context.Background(), "PRRT_1", "reply"); err == nil || !strings.Contains(err.Error(), "thread locked") {
		t.Fatalf("expected GraphQL error, got %v", err)
	}
	t.Setenv("GQL_ERR", "")
	t.Setenv("GQL_EMPTY", "yes")
	if _, err := r.ReplyThread(context.Background(), "PRRT_1", "reply"); err == nil {
		t.Fatal("expected error when GraphQL comment is empty")
	}
}

func TestLoadPaginatesPRCommits(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	bin := t.TempDir()
	script := `#!/bin/sh
case "$*" in
'pr view 7 '*) echo '{"number":7,"url":"https://github.com/o/r/pull/7","baseRefOid":"base","headRefOid":"head","author":{"login":"author"}}';;
*base...head*) echo full-patch;;
*'user --jq'*) echo viewer;;
*reviews\?*) echo '[]';;
*commits\?*) printf '%s\n' '[[{"sha":"aaa1111","commit":{"message":"first\nbody","author":{"name":"A"}}}],[{"sha":"bbb2222","commit":{"message":"second","author":{"name":"B"}}}]]';;
*graphql*) echo '[{"data":{"repository":{"pullRequest":{"headRefOid":"head","reviewThreads":{"nodes":[]}}}}}]';;
*) exit 9;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	r, err := Load(context.Background(), t.TempDir(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Commits) != 2 || r.Commits[0].SHA != "aaa1111" || r.Commits[0].Subject != "first" || r.Commits[1].SHA != "bbb2222" {
		t.Fatalf("paginated commits = %+v", r.Commits)
	}
}
