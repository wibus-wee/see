package app

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"see/internal/config"
	"see/internal/workspace"
)

func TestMultiRootWorkspaceRestorePreservesHealthyFoldersAndSavedList(t *testing.T) {
	t.Run("missing secondary folder", func(t *testing.T) {
		base := t.TempDir()
		root := filepath.Join(base, "primary")
		missing := filepath.Join(base, "missing")
		healthy := filepath.Join(base, "healthy")
		for _, dir := range []string{root, healthy} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		configPath := filepath.Join(t.TempDir(), "config.json")
		cfg := config.Load(configPath)
		cfg.SetBetaEnabled(config.BetaMultiRootWorkspaces, true)
		savedFolders := []config.WorkspaceFolder{
			{Path: root, Name: "Primary"},
			{Path: missing, Name: "Missing"},
			{Path: healthy, Name: "Healthy"},
		}
		cfg.Workspaces = map[string]config.Workspace{
			root: {Folders: slices.Clone(savedFolders)},
		}
		if err := cfg.Save(); err != nil {
			t.Fatal(err)
		}

		h := newHarnessWithConfig(t, "", config.Load(configPath))
		h.a.openWorkspace(root)
		h.settle(func() bool {
			return h.a.dirs[root] != nil && h.a.dirs[root].loaded &&
				h.a.dirs[healthy] != nil && h.a.dirs[healthy].loaded
		})

		gotPaths := h.a.workspaceFolderPaths()
		wantPaths := []string{root, healthy}
		if !slices.Equal(gotPaths, wantPaths) {
			t.Fatalf("loaded folders = %v, want %v", gotPaths, wantPaths)
		}
		if h.a.workspaceChanged {
			t.Fatal("expected workspaceChanged to stay false when a saved folder is missing")
		}
		errmsg, isErr := h.feedbackError()
		if !isErr || !strings.Contains(errmsg, missing) {
			t.Fatalf("expected warning mentioning missing folder %q, got feedback=%v", missing, h.feedbackTexts())
		}

		h.a.saveConfig()
		reloaded := config.Load(configPath)
		if !slices.Equal(reloaded.Workspaces[root].Folders, savedFolders) {
			t.Fatalf("saved folders overwritten: got %+v, want %+v", reloaded.Workspaces[root].Folders, savedFolders)
		}
	})

	t.Run("ensures primary root when omitted from saved list", func(t *testing.T) {
		base := t.TempDir()
		root := filepath.Join(base, "primary")
		missing := filepath.Join(base, "missing")
		healthy := filepath.Join(base, "healthy")
		for _, dir := range []string{root, healthy} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		configPath := filepath.Join(t.TempDir(), "config.json")
		cfg := config.Load(configPath)
		cfg.SetBetaEnabled(config.BetaMultiRootWorkspaces, true)
		savedFolders := []config.WorkspaceFolder{
			{Path: missing, Name: "Missing"},
			{Path: healthy, Name: "Healthy"},
		}
		cfg.Workspaces = map[string]config.Workspace{
			root: {Folders: slices.Clone(savedFolders)},
		}
		if err := cfg.Save(); err != nil {
			t.Fatal(err)
		}

		h := newHarnessWithConfig(t, "", config.Load(configPath))
		h.a.openWorkspace(root)
		h.settle(func() bool {
			return h.a.dirs[root] != nil && h.a.dirs[root].loaded &&
				h.a.dirs[healthy] != nil && h.a.dirs[healthy].loaded
		})

		gotPaths := h.a.workspaceFolderPaths()
		wantPaths := []string{root, healthy}
		if !slices.Equal(gotPaths, wantPaths) {
			t.Fatalf("loaded folders = %v, want %v", gotPaths, wantPaths)
		}
		if h.a.workspaceChanged {
			t.Fatal("expected workspaceChanged to stay false when a saved folder is missing")
		}
		h.a.saveConfig()
		reloaded := config.Load(configPath)
		if !slices.Equal(reloaded.Workspaces[root].Folders, savedFolders) {
			t.Fatalf("saved folders overwritten: got %+v, want %+v", reloaded.Workspaces[root].Folders, savedFolders)
		}
	})
}

func TestRestoreSessionRecoversAcrossSpellingChange(t *testing.T) {
	const baseText = "original text\n"
	const recoveredText = "unsaved recovery edit\n"

	cases := []struct {
		name    string
		oldName string
		newName string
	}{
		{name: "case_rename", oldName: "Notes.md", newName: "notes.md"},
		{name: "unicode_rename", oldName: "caf\u00e9.md", newName: "cafe\u0301.md"},
	}

	for _, mode := range []string{"workspace", "standalone"} {
		for _, tc := range cases {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				dir := writeTree(t, map[string]string{tc.oldName: baseText})
				oldPath := filepath.Join(dir, tc.oldName)
				newPath := filepath.Join(dir, tc.newName)
				configPath := filepath.Join(t.TempDir(), "config.json")

				var root string
				if mode == "workspace" {
					root = dir
				}

				// Seed recovery under the old spelling as if the prior session crashed.
				seed := newHarnessWithConfig(t, root, config.Load(configPath))
				d := seed.a.openFile(oldPath, nil)
				seed.settle(func() bool { return !d.loading })
				d.buf.Set(recoveredText)
				seed.a.cacheRecovery(d)
				seed.settleRecovery(func() bool { return !d.loading })
				if r := readRecovery(root, oldPath); r == nil || r.Text != recoveredText {
					t.Fatalf("seeded recovery = %+v, want Text=%q", r, recoveredText)
				}
				seed.a.saveConfig()
				if mode == "standalone" {
					releaseStandalonePaths(seed.a)
				}

				// Rename the file on disk to the new spelling between sessions.
				if oldPath != newPath {
					tmpPath := filepath.Join(dir, "tmp-rename.md")
					if err := os.Rename(oldPath, tmpPath); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(tmpPath, newPath); err != nil {
						t.Fatal(err)
					}
				}

				// Simulate DiskSpelling resolving the prior tab spelling to the new on-disk spelling
				// on both case-sensitive and case-insensitive filesystems.
				prevDiskSpelling := diskSpelling
				diskSpelling = func(p string) string {
					if p == oldPath {
						return newPath
					}
					return workspace.DiskSpelling(p)
				}
				t.Cleanup(func() { diskSpelling = prevDiskSpelling })

				next := newHarnessWithConfig(t, "", config.Load(configPath))
				if mode == "workspace" {
					next.a.openWorkspace(root)
				} else {
					next.a.restoreSession()
				}
				next.settleRecovery(func() bool {
					doc := next.a.docs[newPath]
					return doc != nil && !doc.loading
				})

				restored := next.a.docs[newPath]
				if restored == nil || restored.buf == nil {
					t.Fatalf("normalized document %q was not restored", newPath)
				}
				if restored.buf.String() != recoveredText || !restored.buf.Modified() {
					t.Fatalf("restored buffer = %q modified=%v, want %q modified=true", restored.buf.String(), restored.buf.Modified(), recoveredText)
				}
				if r := readRecovery(root, newPath); r == nil || r.Text != recoveredText || r.Path != newPath {
					t.Fatalf("re-keyed recovery = %+v, want Path=%q Text=%q", r, newPath, recoveredText)
				}
				if r := readRecovery(root, oldPath); r != nil {
					t.Fatalf("stale recovery under %q was not removed: %+v", oldPath, r)
				}

				if mode == "standalone" {
					next.a.saveConfig()
					afterSave := config.Load(configPath)
					if !standaloneSessionHas(afterSave.Workspaces[""].Layout, newPath) {
						t.Fatalf("standalone session dropped normalized tab %q on save", newPath)
					}
					if standaloneSessionHas(afterSave.Workspaces[""].Layout, oldPath) {
						t.Fatalf("standalone session kept stale tab %q on save", oldPath)
					}
				}
			})
		}
	}
}

func TestRestoreSessionRecoversWhenDiskEntryIsNonTextOrUnreadable(t *testing.T) {
	const baseText = "original text\n"
	const recoveredText = "unsaved recovery edit\n"

	replacements := []struct {
		name    string
		replace func(t *testing.T, path string)
	}{
		{
			name: "directory",
			replace: func(t *testing.T, path string) {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0o755); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "binary",
			replace: func(t *testing.T, path string) {
				if err := os.WriteFile(path, []byte{0x00, 0x01, 0x02, 0x03}, 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "bad_encoding",
			replace: func(t *testing.T, path string) {
				// Odd-length UTF-16LE BOM is invalid UTF-8 and non-writable by charset decoding,
				// keeping workspace.BadEncoding through readEncodedDocument.
				if err := os.WriteFile(path, []byte{0xff, 0xfe, 0x41}, 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "unreadable",
			replace: func(t *testing.T, path string) {
				if runtime.GOOS == "windows" || os.Geteuid() == 0 {
					t.Skip("chmod 0000 is not enforced on Windows or as root")
				}
				if err := os.Chmod(path, 0o000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
			},
		},
	}

	for _, mode := range []string{"workspace", "standalone"} {
		for _, tc := range replacements {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				dir := writeTree(t, map[string]string{"note.txt": baseText})
				path := filepath.Join(dir, "note.txt")
				configPath := filepath.Join(t.TempDir(), "config.json")

				var root string
				if mode == "workspace" {
					root = dir
				}

				seed := newHarnessWithConfig(t, root, config.Load(configPath))
				d := seed.a.openFile(path, nil)
				seed.settle(func() bool { return !d.loading })
				d.buf.Set(recoveredText)
				seed.a.cacheRecovery(d)
				seed.settleRecovery(func() bool { return !d.loading })
				if r := readRecovery(root, path); r == nil || r.Text != recoveredText {
					t.Fatalf("seeded recovery = %+v, want Text=%q", r, recoveredText)
				}
				seed.a.saveConfig()
				if mode == "standalone" {
					releaseStandalonePaths(seed.a)
				}

				tc.replace(t, path)

				next := newHarnessWithConfig(t, "", config.Load(configPath))
				if mode == "workspace" {
					next.a.openWorkspace(root)
				} else {
					next.a.restoreSession()
				}
				next.settleRecovery(func() bool {
					doc := next.a.docs[path]
					return doc != nil && !doc.loading
				})

				restored := next.a.docs[path]
				if restored == nil || restored.buf == nil {
					t.Fatalf("document %q was not restored from recovery", path)
				}
				if restored.buf.String() != recoveredText || !restored.buf.Modified() {
					t.Fatalf("restored buffer = %q modified=%v, want %q modified=true", restored.buf.String(), restored.buf.Modified(), recoveredText)
				}
				if !restored.conflict || restored.gone {
					t.Fatalf("disk status = conflict:%v gone:%v, want conflict:true gone:false", restored.conflict, restored.gone)
				}
				if errmsg, isErr := next.feedbackError(); !isErr || !strings.Contains(errmsg, restored.name) {
					t.Fatalf("expected disk warning for %q, got feedback=%v", restored.name, next.feedbackTexts())
				}
				if r := readRecovery(root, path); r == nil || r.Text != recoveredText {
					t.Fatalf("recovery file was unexpectedly removed or altered: %+v", r)
				}

				if mode == "standalone" {
					next.a.saveConfig()
					afterSave := config.Load(configPath)
					if !standaloneSessionHas(afterSave.Workspaces[""].Layout, path) {
						t.Fatalf("standalone session dropped conflicted recovered tab %q on save", path)
					}
				}
			})
		}
	}
}

func TestRestoreSessionDoesNotReopenCleanStandaloneFile(t *testing.T) {
	dir := writeTree(t, map[string]string{"clean.txt": "clean contents\n"})
	path := filepath.Join(dir, "clean.txt")
	configPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.Load(configPath)
	cfg.Workspaces = map[string]config.Workspace{
		"": {
			Layout: &config.Layout{
				Tabs:    []config.Tab{{Path: path}},
				Active:  path,
				Focused: true,
			},
		},
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}

	next := newHarnessWithConfig(t, "", config.Load(configPath))
	next.a.restoreSession()
	if len(next.a.docs) != 0 {
		t.Fatalf("clean standalone file with no recovery record was reopened: docs=%v", next.a.docs)
	}
}

func TestRestoreSessionMountsRestoredLayoutInEditorView(t *testing.T) {
	root := writeTree(t, map[string]string{
		"alpha.go": "package alpha\nfunc Alpha() {}\n",
		"beta.go":  "package beta\nfunc Beta() {}\n",
		"gamma.go": "package gamma\nfunc Gamma() {}\n",
	})
	configPath := filepath.Join(t.TempDir(), "config.json")

	// Seed a workspace session with two tabs and the first tab active.
	seed := newHarnessWithConfig(t, root, config.Load(configPath))
	alpha := seed.open("alpha.go")
	seed.settle(func() bool { return !alpha.loading })
	beta := seed.open("beta.go")
	seed.settle(func() bool { return !beta.loading })
	seed.a.activateIn(seed.a.focus, alpha.path)
	seed.tt.Frame()
	seed.a.saveConfig()

	// Reopen the workspace in a fresh window: the mounted editor view must
	// display the restored layout and active tab rather than staying stuck on
	// the empty pre-restore group.
	next := newHarnessWithConfig(t, root, config.Load(configPath))
	next.settle(func() bool {
		doc := next.a.docs[alpha.path]
		return doc != nil && !doc.loading
	})
	next.tt.Frame()

	if next.tt.HasText("No Editor") {
		t.Fatalf("editor stayed blank after session restore; texts=%q", next.tt.Texts())
	}
	if !next.tt.HasText("alpha.go") || !next.tt.HasText("beta.go") {
		t.Fatalf("restored tabs missing from rendered view; texts=%q", next.tt.Texts())
	}
	if b := next.a.focus.textFocusHandle.Bounds(); b.W <= 0 || b.H <= 0 {
		t.Fatalf("restored editor view was not mounted (textFocusHandle bounds=%+v)", b)
	}
	if got := next.a.focus.tabSel.Peek(); got != 0 {
		t.Fatalf("restored tab selection = %d, want 0 for active tab %q", got, next.a.focus.active)
	}

	// Opening another file after restore must also render in the mounted view.
	gamma := next.open("gamma.go")
	next.settle(func() bool { return !gamma.loading })
	next.tt.Frame()
	if !next.tt.HasText("gamma.go") {
		t.Fatalf("newly opened file missing from rendered view after restore; texts=%q", next.tt.Texts())
	}
	if b := next.a.focus.textFocusHandle.Bounds(); b.W <= 0 || b.H <= 0 {
		t.Fatalf("editor view unmounted after opening gamma.go (bounds=%+v)", b)
	}
}
