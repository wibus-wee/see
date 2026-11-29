package remote

import (
	"reflect"
	"testing"

	"see/internal/workspace"
)

func TestParseRemotePathCompletion(t *testing.T) {
	cases := []struct {
		input, home string
		listDir     string
		displayDir  string
		prefix      string
	}{
		{"", "/home/alice", "/home/alice", "~/", ""},
		{"~", "/home/alice", "/home/alice", "~/", ""},
		{"~/", "/home/alice", "/home/alice", "~/", ""},
		{"~/co", "/home/alice", "/home/alice", "~/", "co"},
		{"~/code/", "/home/alice", "/home/alice/code", "~/code/", ""},
		{"~/code/se", "/home/alice", "/home/alice/code", "~/code/", "se"},
		{"/", "/home/alice", "/", "/", ""},
		{"/sr", "/home/alice", "/", "/", "sr"},
		{"/srv/", "/home/alice", "/srv", "/srv/", ""},
		{"/srv/my app/ba", "/home/alice", "/srv/my app", "/srv/my app/", "ba"},
		{"projects/se", "/home/alice", "/home/alice/projects", "~/projects/", "se"},
		{"", "", "/", "/", ""},
	}
	for _, tc := range cases {
		listDir, displayDir, prefix := ParseRemotePathCompletion(tc.input, tc.home)
		if listDir != tc.listDir || displayDir != tc.displayDir || prefix != tc.prefix {
			t.Errorf("ParseRemotePathCompletion(%q, %q) = (%q, %q, %q), want (%q, %q, %q)",
				tc.input, tc.home, listDir, displayDir, prefix, tc.listDir, tc.displayDir, tc.prefix)
		}
	}
}

func TestFilterRemotePathCompletionsAndCommonPrefix(t *testing.T) {
	entries := []workspace.Entry{
		{Name: ".git", Dir: true},
		{Name: ".config", Dir: true},
		{Name: "README.md", Dir: false},
		{Name: "service-api", Dir: true},
		{Name: "service-web", Dir: true},
		{Name: "Server", Dir: true},
		{Name: "other", Dir: true},
	}

	// Empty prefix hides dotfiles, includes both folders (first) and files.
	got := FilterRemotePathCompletions(entries, "~/", "")
	want := []RemotePathCandidate{
		{Name: "other", Path: "~/other/", IsDir: true},
		{Name: "Server", Path: "~/Server/", IsDir: true},
		{Name: "service-api", Path: "~/service-api/", IsDir: true},
		{Name: "service-web", Path: "~/service-web/", IsDir: true},
		{Name: "README.md", Path: "~/README.md", IsDir: false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("empty prefix mismatch:\n got: %+v\nwant: %+v", got, want)
	}

	// Prefix "ser" puts exact-case matches ahead of "Server".
	got = FilterRemotePathCompletions(entries, "~/code/", "ser")
	want = []RemotePathCandidate{
		{Name: "service-api", Path: "~/code/service-api/", IsDir: true},
		{Name: "service-web", Path: "~/code/service-web/", IsDir: true},
		{Name: "Server", Path: "~/code/Server/", IsDir: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("prefix 'ser' mismatch:\n got: %+v\nwant: %+v", got, want)
	}

	// Common prefix for service-api & service-web is "~/code/service-".
	if cp := CommonRemotePathPrefix(got[:2]); cp != "~/code/service-" {
		t.Fatalf("CommonRemotePathPrefix = %q, want ~/code/service-", cp)
	}

	// File prefix matches without trailing slash.
	gotFile := FilterRemotePathCompletions(entries, "~/code/", "READ")
	wantFile := []RemotePathCandidate{
		{Name: "README.md", Path: "~/code/README.md", IsDir: false},
	}
	if !reflect.DeepEqual(gotFile, wantFile) {
		t.Fatalf("file prefix mismatch:\n got: %+v\nwant: %+v", gotFile, wantFile)
	}

	// Prefix starting with "." reveals hidden entries.
	gotDot := FilterRemotePathCompletions(entries, "~/", ".")
	wantDot := []RemotePathCandidate{
		{Name: ".config", Path: "~/.config/", IsDir: true},
		{Name: ".git", Path: "~/.git/", IsDir: true},
	}
	if !reflect.DeepEqual(gotDot, wantDot) {
		t.Fatalf("dot prefix mismatch:\n got: %+v\nwant: %+v", gotDot, wantDot)
	}
}
