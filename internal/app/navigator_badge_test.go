package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The Git segment badges the count of changed files, so they show while
// another navigator is up; a clean repository badges nothing.
func TestGitNavigatorBadgesItsChangedFiles(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "a\n"})
	writeFile(t, root, "a.txt", "changed\n")
	writeFile(t, root, "new.txt", "new\n")
	h := newHarness(t, root)
	h.readGit()
	h.tt.Frame()

	if count := h.a.gitUncommittedCount(); count != 2 {
		t.Fatalf("changed files = %d, want 2", count)
	}
	if !strings.Contains(accessNames(h.tt.AccessAll()), "2") {
		t.Fatalf("no count badge among %v", h.tt.AccessAll())
	}
}


func accessNames(all []ui.AccessInfo) string {
	var names strings.Builder
	for _, access := range all {
		names.WriteString(access.Name)
		names.WriteByte('\n')
	}
	return names.String()
}
