package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNestedGitIgnoreAndUnifiedExcluder(t *testing.T) {
	root := t.TempDir()
	// Root .gitignore ignores *.log and /dist/
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("*.log\n/dist/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Nested subrepo overrides !keep.log locally and ignores *.tmp
	sub := filepath.Join(root, "subpkg")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, ".gitignore"), []byte("!keep.log\n*.tmp\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Sibling clause artifact: foo.js excluded only when foo.ts exists
	if err := os.WriteFile(filepath.Join(root, "foo.ts"), []byte("export const a = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "foo.js"), []byte("compiled\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Config dotfolder .github must stay visible/searchable unless explicitly excluded.
	if err := os.MkdirAll(filepath.Join(root, ".github", "workflows"), 0o755); err != nil {
		t.Fatal(err)
	}

	stack := &GitIgnoreStack{}
	stack.PushDir(root, "")
	subStack := stack.Clone()
	subStack.PushDir(sub, "subpkg")

	ex := NewUnifiedExcluder(root, nil, map[string]string{"**/*.js": "$(basename).ts"}, ".DS_Store", true)

	if !ex.ShouldSkip("app.log", false, stack) {
		t.Fatal("expected root .gitignore to exclude app.log")
	}
	if !ex.ShouldSkip("dist", true, stack) {
		t.Fatal("expected root .gitignore to exclude /dist/")
	}
	if ex.ShouldSkip("subpkg/keep.log", false, subStack) {
		t.Fatal("nested .gitignore !keep.log negation did not apply")
	}
	if !ex.ShouldSkip("subpkg/scratch.tmp", false, subStack) {
		t.Fatal("nested .gitignore *.tmp did not apply")
	}
	if !ex.ShouldSkip("foo.js", false, stack) {
		t.Fatal("expected sibling clause to exclude foo.js when foo.ts exists")
	}
	if ex.ShouldSkip(".github", true, stack) || ex.ShouldSkip(".editorconfig", false, stack) {
		t.Fatal("expected .github and .editorconfig config entries to remain visible")
	}
}
