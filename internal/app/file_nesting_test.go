package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo"

	"see/internal/config"
)

// listed returns the names a directory of the navigator lists, in order.
func listed(t *testing.T, a *App, dir string) []string {
	t.Helper()
	d := a.dirs[dir]
	if d == nil || !d.loaded {
		t.Fatalf("%s was not read", dir)
	}
	var names []string
	for _, p := range a.entryPaths(d) {
		names = append(names, filepath.Base(p))
	}
	return names
}

// sharing a folder must not cost a file its row: the default rules nest what
// a name derives — a component's test, a manifest's lockfile — and not what a
// project happens to keep beside it.
func TestFileNestingLeavesUnrelatedFilesListed(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"Dockerfile":         "FROM scratch\n",
		"docker-compose.yml": "services: {}\n",
		"package.json":       "{}\n",
		"tsconfig.json":      "{}\n",
		"index.tsx":          "export const a = 1\n",
		"index.test.tsx":     "export const b = 1\n",
	}))
	a := h.a
	got := listed(t, a, a.root)
	for _, name := range []string{"Dockerfile", "docker-compose.yml", "package.json", "tsconfig.json", "index.tsx"} {
		if !slices.Contains(got, name) {
			t.Errorf("the tree lists %v, without %s", got, name)
		}
	}
	if slices.Contains(got, "index.test.tsx") {
		t.Errorf("index.test.tsx took a row of its own: %v", got)
	}
	if kids := a.children(filepath.Join(a.root, "index.tsx")); len(kids) != 1 || filepath.Base(kids[0]) != "index.test.tsx" {
		t.Errorf("index.tsx hides %v", kids)
	}
}

// The full rules group by the role a file plays in the project, so the
// compose file that belongs to a Dockerfile hangs under it.
func TestFileNestingFullGroupsByRole(t *testing.T) {
	h := newHarnessWithConfig(t, writeTree(t, map[string]string{
		"Dockerfile":         "FROM scratch\n",
		"docker-compose.yml": "services: {}\n",
	}), &config.Config{ConfirmClose: true, FileNesting: "full"})
	a := h.a
	if got := listed(t, a, a.root); slices.Contains(got, "docker-compose.yml") {
		t.Fatalf("the full rules left docker-compose.yml at the top: %v", got)
	}
	if kids := a.children(filepath.Join(a.root, "Dockerfile")); len(kids) != 1 {
		t.Fatalf("Dockerfile hides %v", kids)
	}
}

func TestFileNestingOffListsEverything(t *testing.T) {
	h := newHarnessWithConfig(t, writeTree(t, map[string]string{
		"index.tsx":      "a\n",
		"index.test.tsx": "b\n",
	}), &config.Config{ConfirmClose: true, FileNesting: "off"})
	a := h.a
	if got := listed(t, a, a.root); !slices.Contains(got, "index.test.tsx") {
		t.Fatalf("off left index.test.tsx nested: %v", got)
	}
}

// A project carries its own say on nesting in .vscode, and See follows it.
func TestFolderSettingsTurnNestingOff(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		".vscode/settings.json": `{"explorer.fileNesting.enabled": false}`,
		"index.tsx":             "a\n",
		"index.test.tsx":        "b\n",
	}))
	a := h.a
	if got := listed(t, a, a.root); !slices.Contains(got, "index.test.tsx") {
		t.Fatalf("a project that turned nesting off still nests: %v", got)
	}
}

// A project's patterns replace the bundled rules rather than adding to them,
// as they replace VS Code's.
func TestFolderSettingsPatternsReplaceBundled(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		".vscode/settings.json": `{"explorer.fileNesting.patterns": {"*.tsx": "${capture}.test.tsx"}}`,
		"index.tsx":             "a\n",
		"index.module.css":      "b\n",
		"index.test.tsx":        "c\n",
	}))
	a := h.a
	got := listed(t, a, a.root)
	if slices.Contains(got, "index.test.tsx") {
		t.Errorf("the project's rule did not nest the test: %v", got)
	}
	if !slices.Contains(got, "index.module.css") {
		t.Errorf("the bundled rules still nested the stylesheet: %v", got)
	}
}

// Editing the project's settings applies them to the tree as it stands:
// nobody should have to reopen the folder to see a file again.
func TestFolderSettingsChangeRegroupsTheTree(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"index.tsx":      "a\\n",
		"index.test.tsx": "b\\n",
	}))
	a := h.a
	if got := listed(t, a, a.root); slices.Contains(got, "index.test.tsx") {
		t.Fatalf("index.test.tsx took a row of its own to begin with: %v", got)
	}
	dir := filepath.Join(a.root, ".vscode")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"explorer.fileNesting.enabled": false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a.applyEvents([]mygo.FileEvent{{Op: mygo.FileWrite, Path: ".vscode/settings.json"}})
	if got := listed(t, a, a.root); !slices.Contains(got, "index.test.tsx") {
		t.Fatalf("the project's new settings did not reach the tree: %v", got)
	}
}

// A row that hides changed files says so, the way a folder does, so a file
// written into a nest is not invisible.
func TestNestedStatusMarksHiddenChanges(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"index.tsx":        "a\n",
		"index.test.tsx":   "b\n",
		"index.module.css": "c\n",
	}))
	a := h.a
	parent := filepath.Join(a.root, "index.tsx")
	a.git.decor = map[string]byte{
		filepath.Join(a.root, "index.test.tsx"):   'M',
		filepath.Join(a.root, "index.module.css"): '!',
	}
	if got := a.nestedStatus(parent); got != '!' {
		t.Fatalf("nestedStatus = %q, want the conflict %q", got, '!')
	}
	a.git.decor = nil
	if got := a.nestedStatus(parent); got != 0 {
		t.Fatalf("nestedStatus without changes = %q, want 0", got)
	}
}

// A nest opens as it appears, so a nested file shows in the tree without
// anyone having to notice a chevron.
func TestNestingExpandsNewNests(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"index.tsx":      "a\n",
		"index.test.tsx": "b\n",
	}))
	a := h.a
	if parent := filepath.Join(a.root, "index.tsx"); !a.tree.Open.Has(parent) {
		t.Fatalf("%s stayed closed with expand on", parent)
	}
}

// A nest the user closed stays closed, however often the directory is read
// again.
func TestNestingKeepsAClosedNestClosed(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"index.tsx":      "a\n",
		"index.test.tsx": "b\n",
	}))
	a := h.a
	parent := filepath.Join(a.root, "index.tsx")
	a.tree.Open.Remove(parent)
	a.computeNested(a.dirs[a.root], a.root)
	if a.tree.Open.Has(parent) {
		t.Fatalf("%s opened again after the user closed it", parent)
	}
}

// A project that keeps its nests closed, or a user who turns the setting
// off, gets the tidy tree.
func TestNestingLeavesNestsClosed(t *testing.T) {
	for _, tc := range []struct {
		name string
		file string
		cfg  *config.Config
	}{
		{"module", ".vscode/settings.json", nil},
		{"setting", "index.tsx", &config.Config{ConfirmClose: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"index.tsx": "a\n", "index.test.tsx": "b\n"}
			if tc.name == "module" {
				files[tc.file] = `{"explorer.fileNesting.expand": false}`
			}
			if tc.cfg == nil {
				tc.cfg = &config.Config{ConfirmClose: true}
			} else {
				tc.cfg.SetFileNestingExpand(false)
			}
			h := newHarnessWithConfig(t, writeTree(t, files), tc.cfg)
			a := h.a
			if parent := filepath.Join(a.root, "index.tsx"); a.tree.Open.Has(parent) {
				t.Fatalf("%s opened although nests are told to stay closed", parent)
			}
		})
	}
}
