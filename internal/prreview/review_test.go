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
	drafts := []Draft{{"file", "LEFT", "deleted", 3}, {"file", "RIGHT", "added", 4}}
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
