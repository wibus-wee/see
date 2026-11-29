package app

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"see/internal/cli"
	"see/internal/config"
	"see/internal/fileobs"
	"see/internal/git"
	"see/internal/lsp"
	"see/internal/operr"
	"see/internal/remote"
	"see/internal/workspace"
)

type testPipeRWC struct {
	r *io.PipeReader
	w *io.PipeWriter
}

func (p *testPipeRWC) Read(b []byte) (int, error)  { return p.r.Read(b) }
func (p *testPipeRWC) Write(b []byte) (int, error) { return p.w.Write(b) }
func (p *testPipeRWC) Close() error {
	_ = p.w.Close()
	return p.r.Close()
}

func installInMemoryRemoteDialer(t *testing.T) (dropCurrent func()) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("in-memory remote.Serve tests require POSIX server paths")
	}
	prev := dialRemote
	var (
		mu         sync.Mutex
		cancelList []context.CancelFunc
		lastRWC    *testPipeRWC
	)
	dialRemote = func(ctx context.Context, target remote.Target, opts remote.DialOptions) (*remote.Client, error) {
		c2sR, c2sW := io.Pipe()
		s2cR, s2cW := io.Pipe()
		srvCtx, cancel := context.WithCancel(context.Background())
		go func() {
			_ = remote.Serve(srvCtx, c2sR, s2cW)
			_ = s2cW.Close()
			_ = c2sR.Close()
		}()
		rwc := &testPipeRWC{r: s2cR, w: c2sW}
		client, err := remote.NewClient(ctx, target, rwc, opts)
		if err != nil {
			cancel()
			_ = rwc.Close()
			return nil, err
		}
		mu.Lock()
		cancelList = append(cancelList, cancel)
		lastRWC = rwc
		mu.Unlock()
		return client, nil
	}
	t.Cleanup(func() {
		dialRemote = prev
		mu.Lock()
		for _, c := range cancelList {
			c()
		}
		mu.Unlock()
	})
	return func() {
		mu.Lock()
		r := lastRWC
		mu.Unlock()
		if r != nil {
			_ = r.Close()
		}
	}
}

func TestRemoteWorkspaceTrustAndEditing(t *testing.T) {
	dropConn := installInMemoryRemoteDialer(t)

	dir := t.TempDir()
	mainPath := filepath.Join(dir, "main.go")
	if err := os.WriteFile(mainPath, []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath("git"); err == nil {
		runGit := func(args ...string) {
			cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
			cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		runGit("init")
		runGit("add", "main.go")
		runGit("commit", "-m", "initial")
	}

	h := newHarness(t, "")
	remoteURI := "ssh://alice@devbox" + filepath.ToSlash(dir)
	h.a.openWorkspace(remoteURI)

	h.settle(func() bool {
		return h.a.remoteConnected() && h.a.root != "" && h.a.dirs[h.a.root] != nil && h.a.dirs[h.a.root].loaded
	})

	if !h.a.isRemote() {
		t.Fatal("expected remote workspace")
	}
	if !strings.HasPrefix(h.a.workspaceID, "ssh://alice@devbox/") {
		t.Fatalf("unexpected workspaceID %q", h.a.workspaceID)
	}
	if !strings.Contains(h.a.workspaceTitle(), "alice@devbox") {
		t.Fatalf("workspaceTitle %q does not identify remote host", h.a.workspaceTitle())
	}

	// Trust is scoped to the SSH URI: trusting the bare local path must NOT trust
	// the remote workspace, and trusting remote must NOT trust the bare local path.
	h.a.cfg.Trust(h.a.root)
	if h.a.workspaceTrusted() {
		t.Fatal("trusting bare local path erroneously trusted remote SSH workspace")
	}
	h.a.trust()
	if !h.a.workspaceTrusted() {
		t.Fatal("remote workspace should be trusted after trust()")
	}
	if !h.a.cfg.IsTrusted(h.a.workspaceID) {
		t.Fatalf("expected cfg.Trusted to store SSH URI %q, got %v", h.a.workspaceID, h.a.cfg.Trusted)
	}

	// Open file over remote RPC, edit it, and save cleanly.
	remoteMain := filepath.Join(h.a.root, "main.go")
	h.a.openFile(remoteMain, nil)
	h.settle(func() bool {
		d := h.a.docs[remoteMain]
		return d != nil && !d.loading && d.buf != nil
	})
	d := h.a.docs[remoteMain]
	d.buf.Set("package main\n\nfunc main() { println(\"remote\") }\n")
	if !h.a.saveDoc(d, false) {
		t.Fatalf("saveDoc failed over remote SSH")
	}
	diskBytes, err := os.ReadFile(mainPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(diskBytes), `println("remote")`) {
		t.Fatalf("remote save did not reach disk: %q", string(diskBytes))
	}

	// External remote modification triggers conflict detection rather than silent overwrite.
	if err := os.WriteFile(mainPath, []byte("package main\n// external change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.buf.Set("package main\n// conflicting local edit\n")
	if h.a.saveDoc(d, false) {
		t.Fatal("expected saveDoc to detect remote external conflict")
	}
	if !d.conflict {
		t.Fatal("expected doc.conflict to be set on remote mismatch")
	}
	// Explicit overwrite succeeds.
	if !h.a.saveDoc(d, true) {
		t.Fatal("explicit remote overwrite failed")
	}

	// Disconnect triggers disconnected status, and reconnect restores connection while keeping open tabs.
	dropConn()
	h.settle(func() bool {
		return h.a.remote != nil && h.a.remote.status == remoteDisconnected
	})
	h.a.reconnectRemote()
	h.settle(func() bool {
		return h.a.remoteConnected()
	})
	if h.a.docs[remoteMain] == nil {
		t.Fatal("open document was lost across reconnect")
	}

	h.a.closeWorkspace()
	if h.a.isRemote() {
		t.Fatal("closeWorkspace did not clear remote session")
	}
}

func TestRemoteDisconnectNeverFallsBackToLocalFS(t *testing.T) {
	dropConn := installInMemoryRemoteDialer(t)

	dir := t.TempDir()
	filePath := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(filePath, []byte("original-local-bytes\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, "")
	h.a.openWorkspace("ssh://alice@devbox" + filepath.ToSlash(dir))
	h.settle(func() bool {
		return h.a.remoteConnected() && h.a.dirs[h.a.root] != nil && h.a.dirs[h.a.root].loaded
	})

	remoteFile := h.a.pathJoin(h.a.root, "secret.txt")
	h.a.openFile(remoteFile, nil)
	h.settle(func() bool {
		d := h.a.docs[remoteFile]
		return d != nil && !d.loading && d.buf != nil
	})
	d := h.a.docs[remoteFile]

	// Drop connection so a.remote != nil && a.remote.client == nil.
	dropConn()
	h.settle(func() bool {
		return h.a.remote != nil && h.a.remote.status == remoteDisconnected && h.a.remote.client == nil
	})

	// Every fsBackend operation must fail with errRemoteDisconnected, never touching disk.
	b := h.a.fs()
	if !b.remote || b.client != nil {
		t.Fatalf("expected disconnected remote fsBackend, got %+v", b)
	}
	ctx := context.Background()
	if _, err := b.readDir(ctx, h.a.root); !errors.Is(err, errRemoteDisconnected) {
		t.Fatalf("readDir = %v, want errRemoteDisconnected", err)
	}
	if _, _, err := b.statStamp(ctx, remoteFile); !errors.Is(err, errRemoteDisconnected) {
		t.Fatalf("statStamp = %v, want errRemoteDisconnected", err)
	}
	if _, _, err := b.readDocument(ctx, remoteFile); !errors.Is(err, errRemoteDisconnected) {
		t.Fatalf("readDocument = %v, want errRemoteDisconnected", err)
	}
	if _, err := b.readRawBytes(ctx, remoteFile, 0); !errors.Is(err, errRemoteDisconnected) {
		t.Fatalf("readRawBytes = %v, want errRemoteDisconnected", err)
	}
	if _, err := b.writeChecked(ctx, remoteFile, []byte("clobbered"), d.expectation, true); !errors.Is(err, errRemoteDisconnected) {
		t.Fatalf("writeChecked = %v, want errRemoteDisconnected", err)
	}
	if _, err := b.writeAtomic(ctx, remoteFile, []byte("clobbered")); !errors.Is(err, errRemoteDisconnected) {
		t.Fatalf("writeAtomic = %v, want errRemoteDisconnected", err)
	}
	if err := b.removeOrTrash(ctx, remoteFile, func(string) error {
		t.Fatal("local trash must never be called for remote fsBackend")
		return nil
	}); !errors.Is(err, errRemoteDisconnected) {
		t.Fatalf("removeOrTrash = %v, want errRemoteDisconnected", err)
	}
	if _, err := h.a.openHexRange(remoteFile); !errors.Is(err, errRemoteDisconnected) {
		t.Fatalf("openHexRange = %v, want errRemoteDisconnected", err)
	}

	// Higher-level app actions while disconnected must also refuse to touch the local file.
	d.buf.Set("edited-while-disconnected\n")
	if h.a.saveDoc(d, true) {
		t.Fatal("saveDoc succeeded while remote was disconnected")
	}
	if err := h.a.applyEditsToFile(remoteFile, []lsp.TextEdit{{
		Range:   lsp.Range{Start: lsp.Position{Line: 0, Character: 0}, End: lsp.Position{Line: 0, Character: 8}},
		NewText: "clobber",
	}}, "utf-16"); !errors.Is(err, errRemoteDisconnected) {
		t.Fatalf("applyEditsToFile = %v, want errRemoteDisconnected", err)
	}

	// Verify local file at the matching path is untouched.
	got, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "original-local-bytes\n" {
		t.Fatalf("local file was modified while remote was disconnected: %q", string(got))
	}
}

func TestRemoteDiscardUntrackedDoesNotCallLocalTrash(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dropConn := installInMemoryRemoteDialer(t)

	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init")
	if err := os.WriteFile(filepath.Join(dir, "tracked.txt"), []byte("tracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "tracked.txt")
	runGit("commit", "-m", "initial")

	untracked1 := filepath.Join(dir, "untracked1.txt")
	untracked2 := filepath.Join(dir, "untracked2.txt")
	if err := os.WriteFile(untracked1, []byte("u1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(untracked2, []byte("u2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, "")
	trashCalled := false
	h.host.trash = func(p string) error {
		trashCalled = true
		return errors.New("unexpected local TrashItem: " + p)
	}
	h.a.openWorkspace("ssh://alice@devbox" + filepath.ToSlash(dir))
	h.settle(func() bool { return h.a.remoteConnected() })
	h.a.refreshGit()
	h.settle(func() bool { return h.a.git.root != "" })

	// 1. Single discard via discardGitChange removes remote file without local TrashItem.
	h.a.discardGitChange(git.Change{Index: '?', Work: '?', Path: "untracked1.txt"})
	if h.a.deleteConfirm == nil {
		t.Fatal("expected delete confirmation dialog")
	}
	if !strings.Contains(h.a.deleteConfirm.message, "Permanently delete") {
		t.Fatalf("expected permanent remote delete warning, got %q", h.a.deleteConfirm.message)
	}
	h.a.deleteConfirm.actions[0].fn()
	h.settle(func() bool { return !h.a.git.busy })
	if trashCalled {
		t.Fatal("local TrashItem was invoked during remote discardGitChange")
	}
	if _, err := os.Stat(untracked1); !os.IsNotExist(err) {
		t.Fatalf("expected untracked1.txt to be removed remotely, stat err=%v", err)
	}

	// 2. Discard via discardGitWorkingCopyChanges also routes through remote remove, not local TrashItem.
	untrackedWC := filepath.Join(dir, "untracked_wc.txt")
	if err := os.WriteFile(untrackedWC, []byte("wc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if h.a.git.workingCopies == nil {
		h.a.git.workingCopies = map[string]*gitWorkingCopy{}
	}
	wc := &gitWorkingCopy{}
	h.a.git.workingCopies[h.a.git.root] = wc
	h.a.discardGitWorkingCopyChanges(h.a.git.root, []git.Change{{Index: '?', Work: '?', Path: "untracked_wc.txt"}})
	if h.a.deleteConfirm == nil {
		t.Fatal("expected delete confirmation dialog for working copy discard")
	}
	if !strings.Contains(h.a.deleteConfirm.message, "Permanently delete") {
		t.Fatalf("expected permanent remote delete warning for working copy, got %q", h.a.deleteConfirm.message)
	}
	h.a.deleteConfirm.actions[0].fn()
	h.settle(func() bool { return !wc.busy && !h.a.git.busy })
	if trashCalled {
		t.Fatal("local TrashItem was invoked during remote discardGitWorkingCopyChanges")
	}
	if _, err := os.Stat(untrackedWC); !os.IsNotExist(err) {
		t.Fatalf("expected untracked_wc.txt to be removed remotely, stat err=%v", err)
	}

	// 3. While disconnected, discarding untracked2 must fail without deleting it or calling local TrashItem.
	dropConn()
	h.settle(func() bool { return h.a.remote != nil && h.a.remote.status == remoteDisconnected })
	h.a.discardGitChange(git.Change{Index: '?', Work: '?', Path: "untracked2.txt"})
	if h.a.deleteConfirm == nil {
		t.Fatal("expected delete confirmation dialog while disconnected")
	}
	h.a.deleteConfirm.actions[0].fn()
	h.settle(func() bool { return !h.a.git.busy })
	if trashCalled {
		t.Fatal("local TrashItem was invoked while remote disconnected")
	}
	if _, err := os.Stat(untracked2); err != nil {
		t.Fatalf("untracked2.txt should remain untouched when remote disconnected: %v", err)
	}
}

func TestRemoteRejectsLocalOSDrops(t *testing.T) {
	_ = installInMemoryRemoteDialer(t)

	remoteDir := t.TempDir()
	localDir := t.TempDir()
	localFile := filepath.Join(localDir, "local.txt")
	if err := os.WriteFile(localFile, []byte("from-local-finder"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, "")
	h.a.openWorkspace("ssh://alice@devbox" + filepath.ToSlash(remoteDir))
	h.settle(func() bool { return h.a.remoteConnected() })

	// Dropping local OS files onto editor or navigator tree in a remote workspace must be rejected.
	h.a.openDropped(h.a.focus, 0, []string{localFile})
	if len(h.a.docs) != 0 {
		t.Fatalf("openDropped should not open local OS paths in a remote workspace, got docs=%v", h.a.docs)
	}
	h.a.dropLocalFilesInto(h.a.root, []string{localFile})
	if _, err := os.Stat(filepath.Join(remoteDir, "local.txt")); !os.IsNotExist(err) {
		t.Fatalf("dropLocalFilesInto should not copy local path onto remote host: err=%v", err)
	}
}

func TestRemoteGitBranchFingerprintUsesRemoteStat(t *testing.T) {
	_ = installInMemoryRemoteDialer(t)

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "index"), []byte("idx1"), 0o644); err != nil {
		t.Fatal(err)
	}
	changedFile := filepath.Join(dir, "app.go")
	if err := os.WriteFile(changedFile, []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, "")
	h.a.openWorkspace("ssh://alice@devbox" + filepath.ToSlash(dir))
	h.settle(func() bool { return h.a.remoteConnected() })

	changes := []git.Change{{Index: ' ', Work: 'M', Path: "app.go"}}
	fp1 := gitBranchFingerprintWith(h.a.wsCtx, h.a.fs(), h.a.isRemotePOSIX(), h.a.root, "HEAD", "refs", changes)
	if strings.Contains(fp1, ":missing") {
		t.Fatalf("remote gitBranchFingerprintWith reported missing for existing remote files: %q", fp1)
	}

	if err := os.WriteFile(changedFile, []byte("v2-longer-content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fp2 := gitBranchFingerprintWith(h.a.wsCtx, h.a.fs(), h.a.isRemotePOSIX(), h.a.root, "HEAD", "refs", changes)
	if fp1 == fp2 {
		t.Fatalf("remote gitBranchFingerprintWith did not change after file edit: %q", fp1)
	}
}

func TestRemoteSaveUntitledWritesToRemoteWithoutLocalPicker(t *testing.T) {
	_ = installInMemoryRemoteDialer(t)

	dir := t.TempDir()
	existing := filepath.Join(dir, "exists.txt")
	if err := os.WriteFile(existing, []byte("do-not-clobber\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, "")
	h.host.newFile = func(root, name string) (string, error) {
		t.Fatal("local PickNewFile dialog must not be called in a remote workspace")
		return "", nil
	}
	h.a.openWorkspace("ssh://alice@devbox" + filepath.ToSlash(dir))
	h.settle(func() bool { return h.a.remoteConnected() })

	// Create an untitled buffer and type into it.
	h.a.newFile()
	g := h.a.focus
	if g == nil || g.active == "" {
		t.Fatal("newFile did not create an untitled document")
	}
	d := h.a.docs[g.active]
	if d == nil || !d.untitled {
		t.Fatalf("expected untitled doc, got %+v", d)
	}
	d.buf.Set("hello remote untitled\n")

	// Trigger saveUntitled -> opens remoteSave prompt instead of local picker.
	savedCh := make(chan bool, 1)
	h.a.saveUntitled(d, func(ok bool) { savedCh <- ok })
	if h.a.remoteSave == nil {
		t.Fatal("expected remoteSave prompt to open")
	}

	// Render panel frames to verify UI builds cleanly.
	h.tt.Frame()
	h.tt.Frame()

	// 1. Escaping workspace root is rejected.
	h.a.remoteSave.relPath = "../escape.txt"
	h.a.submitRemoteSave()
	if h.a.remoteSave == nil || h.a.remoteSave.err == "" {
		t.Fatal("expected path traversal in remoteSave to be rejected")
	}

	// 2. Submitting an already-existing remote file fails via ExpectMissing without overwriting.
	h.a.remoteSave.relPath = "exists.txt"
	h.a.submitRemoteSave()
	h.settle(func() bool { return h.a.remoteSave != nil && !h.a.remoteSave.saving && h.a.remoteSave.err != "" })
	gotExisting, _ := os.ReadFile(existing)
	if string(gotExisting) != "do-not-clobber\n" {
		t.Fatalf("existing remote file was overwritten: %q", string(gotExisting))
	}

	// 3. Submitting a new nested relative path creates parent dirs and writes the remote file.
	h.a.remoteSave.relPath = "nested/new_remote.txt"
	h.a.submitRemoteSave()
	h.settle(func() bool { return h.a.remoteSave == nil })

	select {
	case ok := <-savedCh:
		if !ok {
			t.Fatal("saveUntitled done callback reported false")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for saveUntitled done callback")
	}

	diskBytes, err := os.ReadFile(filepath.Join(dir, "nested", "new_remote.txt"))
	if err != nil || string(diskBytes) != "hello remote untitled\n" {
		t.Fatalf("saved remote file = (%q, %v)", string(diskBytes), err)
	}
	if d.untitled || !strings.HasSuffix(d.path, "/nested/new_remote.txt") {
		t.Fatalf("doc was not converted to remote file: untitled=%v path=%q", d.untitled, d.path)
	}
	if !strings.HasPrefix(d.uri, "file://") {
		t.Fatalf("unexpected remote doc uri %q", d.uri)
	}
}

func TestRemoteRestoreSessionUsesRemoteURIs(t *testing.T) {
	_ = installInMemoryRemoteDialer(t)

	dir := t.TempDir()
	readme := filepath.Join(dir, "README.md")
	if err := os.WriteFile(readme, []byte("# Title\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, "")
	// Pre-populate saved session for this remote workspace identity.
	h.a.openWorkspace("ssh://alice@devbox" + filepath.ToSlash(dir))
	h.settle(func() bool { return h.a.remoteConnected() })
	wsID := h.a.workspaceID
	remoteReadme := h.a.pathJoin(h.a.root, "README.md")
	h.a.closeWorkspace()

	h.a.cfg.Workspaces[wsID] = config.Workspace{
		Layout: &config.Layout{
			Tabs: []config.Tab{
				{Path: remoteReadme, PreviewTab: true},
			},
			Active:        remoteReadme,
			ActivePreview: true,
		},
	}
	h.a.openWorkspace("ssh://alice@devbox" + filepath.ToSlash(dir))
	h.settle(func() bool {
		d := h.a.docs[remoteReadme]
		return h.a.remoteConnected() && d != nil && !d.loading && h.a.focus != nil && h.a.focus.has(markdownTab(remoteReadme))
	})
	d := h.a.docs[remoteReadme]
	wantURI := remote.RemoteFileURI(remoteReadme)
	if d.uri != wantURI {
		t.Fatalf("restored preview doc uri = %q, want %q", d.uri, wantURI)
	}
	if h.a.focus.active != markdownTab(remoteReadme) {
		t.Fatalf("restored active tab = %q, want %q", h.a.focus.active, markdownTab(remoteReadme))
	}
}

func TestRemoteDeduplicationAndBinaryOverrideIdentity(t *testing.T) {
	_ = installInMemoryRemoteDialer(t)

	homeDir, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir")
	}
	dir := t.TempDir()

	h := newHarness(t, "")
	// Open with a ?bin= override and verify workspaceID + trust exclude ?bin= while Recent preserves it.
	rawWithBin := "ssh://alice@devbox" + filepath.ToSlash(dir) + "?bin=%2Fopt%2Fcustom-see"
	h.a.openWorkspace(rawWithBin)
	h.settle(func() bool { return h.a.remoteConnected() })

	if strings.Contains(h.a.workspaceID, "?bin=") {
		t.Fatalf("workspaceID should not contain ?bin= query: %q", h.a.workspaceID)
	}
	if !strings.Contains(h.a.cfg.LastWorkspace, "?bin=%2Fopt%2Fcustom-see") {
		t.Fatalf("LastWorkspace should preserve ?bin= for reconnecting: %q", h.a.cfg.LastWorkspace)
	}
	h.a.trust()
	if !h.a.workspaceTrusted() {
		t.Fatal("expected trusted remote workspace")
	}

	// Matching works across canonical path, different ?bin=, and requested target.
	sameNoBin, _ := remote.ParseTarget("ssh://alice@devbox" + filepath.ToSlash(h.a.root))
	sameOtherBin, _ := remote.ParseTarget("ssh://alice@devbox" + filepath.ToSlash(h.a.root) + "?bin=%2Fusr%2Fbin%2Fsee")
	otherHost, _ := remote.ParseTarget("ssh://bob@devbox" + filepath.ToSlash(h.a.root))
	if !h.a.matchesRemoteTarget(sameNoBin) {
		t.Fatal("matchesRemoteTarget failed for canonical target without ?bin=")
	}
	if !h.a.matchesRemoteTarget(sameOtherBin) {
		t.Fatal("matchesRemoteTarget failed for target with different ?bin=")
	}
	if h.a.matchesRemoteTarget(otherHost) {
		t.Fatal("matchesRemoteTarget matched a different SSH user")
	}

	// Simulate ~/... deduplication when HomeDir prefixes root.
	h.a.remote.info.HomeDir = homeDir
	if rel, err := filepath.Rel(homeDir, h.a.root); err == nil && !strings.HasPrefix(rel, "..") {
		tildeTarget, err := remote.ParseTarget("ssh://alice@devbox/~/" + filepath.ToSlash(rel))
		if err == nil && !h.a.matchesRemoteTarget(tildeTarget) {
			t.Fatalf("matchesRemoteTarget failed to match tilde target %v against root %q", tildeTarget, h.a.root)
		}
	} else {
		// Synthetic HomeDir prefix match check for POSIX remote paths.
		h.a.remote.info.HomeDir = filepath.Dir(h.a.root)
		tildeTarget, err := remote.ParseTarget("ssh://alice@devbox/~/" + filepath.Base(h.a.root))
		if err != nil {
			t.Fatal(err)
		}
		if !h.a.matchesRemoteTarget(tildeTarget) {
			t.Fatalf("matchesRemoteTarget failed to match tilde target %v against HomeDir=%q root=%q", tildeTarget, h.a.remote.info.HomeDir, h.a.root)
		}
	}
}

func TestRemoteWorkspaceEditRejectsPathsOutsideWorkspace(t *testing.T) {
	_ = installInMemoryRemoteDialer(t)

	wsDir := t.TempDir()
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "outside.go")
	if err := os.WriteFile(outsideFile, []byte("package outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, "")
	h.a.openWorkspace("ssh://alice@devbox" + filepath.ToSlash(wsDir))
	h.settle(func() bool { return h.a.remoteConnected() })

	edit := &lsp.WorkspaceEdit{
		Changes: map[string][]lsp.TextEdit{
			remote.RemoteFileURI(filepath.ToSlash(outsideFile)): {{
				Range:   lsp.Range{Start: lsp.Position{Line: 0, Character: 0}, End: lsp.Position{Line: 0, Character: 7}},
				NewText: "HACKED!",
			}},
		},
	}
	err := h.a.applyWorkspaceEdit(edit, nil)
	if err == nil || operr.Classify(err).Kind != operr.Unsupported {
		t.Fatalf("applyWorkspaceEdit outside remote workspace = %v, want operr.Unsupported", err)
	}
	got, err := os.ReadFile(outsideFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "package outside\n" {
		t.Fatalf("outside remote file was modified: %q", string(got))
	}
}

func TestRemoteDialogUI(t *testing.T) {
	_ = installInMemoryRemoteDialer(t)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "readme.md"), []byte("# Remote\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, "")
	h.a.showWelcome = true
	tt := ui.NewTester(h.a.welcomeView, welcomeWidth, welcomeHeight)
	tt.Frame()

	if !tt.HasText("Open Remote") {
		t.Fatalf("welcome screen missing Open Remote button: %v", tt.Texts())
	}

	// Open the remote dialog and verify validation error on invalid host.
	h.a.openRemoteDialog()
	tt.Frame()
	if !tt.HasText("SSH Host") {
		t.Fatalf("remote dialog did not render: %v", tt.Texts())
	}
	h.a.remoteDialog.host = "-oProxyCommand=evil"
	h.a.remoteDialog.path = dir
	h.a.submitRemoteDialog()
	tt.Frame()
	if h.a.remoteDialog.err == "" || !h.a.remoteDialog.open {
		t.Fatalf("expected injected host to fail validation and stay open, err=%q open=%v", h.a.remoteDialog.err, h.a.remoteDialog.open)
	}

	// Submit a valid target and verify the workspace view renders the SSH toolbar badge.
	h.a.remoteDialog.host = "alice@devbox"
	h.a.remoteDialog.path = filepath.ToSlash(dir)
	h.a.submitRemoteDialog()
	h.settle(func() bool { return h.a.remoteConnected() })

	// Render workspace frames (including extra frames to satisfy MyGo Tester rules).
	h.tt.Frame()
	h.tt.Frame()
	if !h.tt.HasText("SSH") {
		t.Fatalf("toolbar missing SSH badge for remote workspace: %v", h.tt.Texts())
	}
}

func TestRemoteDialogListsAndSelectsSSHConfigHosts(t *testing.T) {
	_ = installInMemoryRemoteDialer(t)
	prevDiscover := discoverSSHConfigHosts
	discoverSSHConfigHosts = func() []remote.SSHConfigHost {
		return []remote.SSHConfigHost{
			{Alias: "devbox", HostName: "10.0.0.10", User: "alice", Port: 2222},
			{Alias: "prod-web", HostName: "web.example.com", User: "deploy"},
		}
	}
	t.Cleanup(func() { discoverSSHConfigHosts = prevDiscover })

	dir := t.TempDir()
	h := newHarness(t, "")
	h.a.showWelcome = true
	tt := ui.NewTester(h.a.welcomeView, welcomeWidth, welcomeHeight)
	tt.Frame()

	h.a.openRemoteDialog()
	h.settle(func() bool { return h.a.remoteDialog.sshHostsLoaded })
	tt.Frame()
	tt.Frame()

	// SSH config hosts are a dropdown of the SSH Host input, not an always-visible separate section.
	if tt.HasText("devbox") || tt.HasText("prod-web") {
		t.Fatalf("expected SSH config hosts to stay inside dropdown until opened, texts=%v", tt.Texts())
	}

	// Clicking the SSH Host dropdown button reveals all SSH config hosts.
	if err := tt.Click("SSH Config (~/.ssh/config)"); err != nil {
		t.Fatalf("clicking SSH Host dropdown toggle: %v", err)
	}
	tt.Frame()
	if !tt.HasText("devbox") || !tt.HasText("alice@10.0.0.10:2222") {
		t.Fatalf("dropdown missing devbox SSH config entry: %v", tt.Texts())
	}
	if !tt.HasText("prod-web") || !tt.HasText("deploy@web.example.com") {
		t.Fatalf("dropdown missing prod-web SSH config entry: %v", tt.Texts())
	}

	// Typing a partial filter narrows the open dropdown to matching SSH config hosts.
	h.a.remoteDialog.host = "prod"
	tt.Frame()
	if tt.HasText("devbox") {
		t.Fatalf("expected filter 'prod' to hide devbox, texts=%v", tt.Texts())
	}
	if !tt.HasText("prod-web") {
		t.Fatalf("expected filter 'prod' to keep prod-web, texts=%v", tt.Texts())
	}

	// Clicking a dropdown item fills SSH Host, clears errors, and closes the dropdown.
	h.a.remoteDialog.err = "previous error"
	if err := tt.Click("prod-web"); err != nil {
		t.Fatalf("clicking prod-web dropdown item: %v", err)
	}
	tt.Frame()
	if h.a.remoteDialog.host != "prod-web" {
		t.Fatalf("remoteDialog.host = %q, want prod-web", h.a.remoteDialog.host)
	}
	if h.a.remoteDialog.err != "" {
		t.Fatalf("clicking host did not clear error: %q", h.a.remoteDialog.err)
	}
	if h.a.remoteDialog.hostMenuOpen {
		t.Fatal("expected dropdown to close after selecting a host")
	}

	// Reopening the dropdown after an exact selection still shows all hosts for quick switching,
	// and pressing Escape closes only the dropdown (keeping the dialog open).
	if err := tt.Click("SSH Config (~/.ssh/config)"); err != nil {
		t.Fatalf("reopening SSH Host dropdown: %v", err)
	}
	tt.Frame()
	if !tt.HasText("devbox") {
		t.Fatalf("expected other hosts to stay visible when reopening dropdown, texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if h.a.remoteDialog.hostMenuOpen || !h.a.remoteDialog.open {
		t.Fatalf("Escape should close only dropdown: hostMenuOpen=%v dialogOpen=%v", h.a.remoteDialog.hostMenuOpen, h.a.remoteDialog.open)
	}

	// Submitting connects to the chosen SSH config alias cleanly.
	h.a.remoteDialog.path = filepath.ToSlash(dir)
	h.a.submitRemoteDialog()
	h.settle(func() bool { return h.a.remoteConnected() })
	if h.a.remote.target.Host != "prod-web" {
		t.Fatalf("connected host = %q, want prod-web", h.a.remote.target.Host)
	}
}

func TestRemoteDialogHintsWhenUnreachableOrMissingSee(t *testing.T) {
	prevDial := dialRemote
	prevDiscover := discoverSSHConfigHosts
	discoverSSHConfigHosts = func() []remote.SSHConfigHost { return nil }
	t.Cleanup(func() {
		dialRemote = prevDial
		discoverSSHConfigHosts = prevDiscover
	})

	var (
		mu      sync.Mutex
		dialErr error
	)
	dialRemote = func(ctx context.Context, target remote.Target, opts remote.DialOptions) (*remote.Client, error) {
		mu.Lock()
		err := dialErr
		mu.Unlock()
		return nil, err
	}

	h := newHarness(t, "")
	h.a.showWelcome = true
	tt := ui.NewTester(h.a.welcomeView, welcomeWidth, welcomeHeight)
	tt.Frame()

	h.a.openRemoteDialog()
	h.a.remoteDialog.host = "alice@unreachable-box"

	// 1. Unreachable host shows clear reachability hint.
	mu.Lock()
	dialErr = remote.ErrRemoteUnreachable
	mu.Unlock()
	h.a.requestRemotePathCompletion(true)
	h.settle(func() bool { return !h.a.remoteDialog.pathLoading && h.a.remoteDialog.pathHint != "" })
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Could not reach alice@unreachable-box") {
		t.Fatalf("expected unreachable hint in dialog, hint=%q texts=%v", h.a.remoteDialog.pathHint, tt.Texts())
	}

	// 2. Missing remote `see` binary shows actionable install / binary-path hint.
	mu.Lock()
	dialErr = remote.ErrRemoteBinaryNotFound
	mu.Unlock()
	h.a.remoteDialog.host = "alice@no-see-box"
	h.a.syncRemoteDialogHostChange()
	h.a.requestRemotePathCompletion(true)
	h.settle(func() bool { return !h.a.remoteDialog.pathLoading && h.a.remoteDialog.pathHint != "" })
	tt.Frame()
	tt.Frame()
	if !tt.HasText("see was not found on alice@no-see-box") {
		t.Fatalf("expected missing-see hint in dialog, hint=%q texts=%v", h.a.remoteDialog.pathHint, tt.Texts())
	}

	// 3. SSH auth failure shows key/ssh-agent hint.
	mu.Lock()
	dialErr = remote.ErrRemoteAuthFailed
	mu.Unlock()
	h.a.remoteDialog.host = "alice@auth-box"
	h.a.syncRemoteDialogHostChange()
	h.a.requestRemotePathCompletion(true)
	h.settle(func() bool { return !h.a.remoteDialog.pathLoading && h.a.remoteDialog.pathHint != "" })
	tt.Frame()
	tt.Frame()
	if !tt.HasText("SSH authentication failed for alice@auth-box") {
		t.Fatalf("expected auth hint in dialog, hint=%q texts=%v", h.a.remoteDialog.pathHint, tt.Texts())
	}

	h.a.closeRemoteDialog()
}

// TestRemotePOSIXPathHandlingOnAllPlatforms exercises App's POSIX remote path,
// URI, Git, and standalone-key helpers without launching remote.Serve, so it
// runs natively on Windows CI to guard the Windows-client -> POSIX-server path
// contract.
func TestRemotePOSIXPathHandlingOnAllPlatforms(t *testing.T) {
	h := newHarness(t, "")
	target, err := remote.ParseTarget("ssh://alice@devbox/srv/link/proj")
	if err != nil {
		t.Fatal(err)
	}
	reqTarget, err := remote.ParseTarget("ssh://alice@devbox/~/proj?bin=%2Fopt%2Fsee")
	if err != nil {
		t.Fatal(err)
	}
	h.a.remote = &remoteSession{
		target:          target,
		requestedTarget: reqTarget,
		info:            remote.HelloResult{PathSep: "/", HomeDir: "/srv/link"},
		status:          remoteConnected,
	}
	h.a.root = "/srv/link/proj"
	h.a.realRoot = "/var/real/proj"
	h.a.workspaceID = target.IdentityURI()
	h.a.workspaceFolders = []workspace.Folder{{Path: "/srv/link/proj", Name: "proj"}}

	if !h.a.isRemotePOSIX() {
		t.Fatal("expected isRemotePOSIX() == true")
	}
	if got, err := h.a.pathFromURI("file:///srv/link/proj/my%20dir/main.go"); err != nil || got != "/srv/link/proj/my dir/main.go" {
		t.Fatalf("pathFromURI = (%q, %v)", got, err)
	}
	if !h.a.pathIsAbs("/srv/link/proj/main.go") || h.a.pathIsAbs("sub/main.go") {
		t.Fatal("pathIsAbs failed for POSIX remote paths")
	}
	if got := h.a.pathJoin("/srv/link/proj", "sub/a.go"); got != "/srv/link/proj/sub/a.go" {
		t.Fatalf("pathJoin = %q", got)
	}
	if got, err := h.a.pathJoinRel("/srv/link/proj", `sub\a.go`); err != nil || got != "/srv/link/proj/sub/a.go" {
		t.Fatalf("pathJoinRel(backslash) = (%q, %v)", got, err)
	}
	if _, err := h.a.pathJoinRel("/srv/link/proj", "../escape.go"); err == nil {
		t.Fatal("pathJoinRel accepted traversal outside root")
	}
	if got := h.a.pathDir("/srv/link/proj/sub/a.go"); got != "/srv/link/proj/sub" {
		t.Fatalf("pathDir = %q", got)
	}
	if got := h.a.pathBase("/srv/link/proj/sub/a.go"); got != "a.go" {
		t.Fatalf("pathBase = %q", got)
	}
	if !h.a.pathWithin("/srv/link/proj", "/srv/link/proj/sub/a.go") || h.a.pathWithin("/srv/link/proj", "/etc/passwd") {
		t.Fatal("pathWithin failed for POSIX remote paths")
	}
	if got := h.a.pathRel("/srv/link/proj", "/srv/link/proj/sub/a.go"); got != "sub/a.go" {
		t.Fatalf("pathRel = %q", got)
	}
	if got := h.a.docPath("/var/real/proj/dir/../main.go"); got != "/srv/link/proj/main.go" {
		t.Fatalf("docPath = %q, want /srv/link/proj/main.go", got)
	}
	if got, ok := h.a.gitFilePath("/srv/link/proj", "pkg/util.go"); !ok || got != "/srv/link/proj/pkg/util.go" {
		t.Fatalf("gitFilePath = (%q, %v)", got, ok)
	}
	if got := h.a.uriForDocPath("/srv/link/proj/sub/a.go"); got != "file:///srv/link/proj/sub/a.go" {
		t.Fatalf("uriForDocPath = %q", got)
	}
	if got := h.a.standaloneKey("/srv/link/proj/main.go"); got != "ssh://alice@devbox/srv/link/proj/main.go" {
		t.Fatalf("standaloneKey = %q", got)
	}
	for _, raw := range []string{
		"ssh://alice@devbox/~/proj",
		"ssh://alice@devbox/srv/link/proj",
		"ssh://alice@devbox/var/real/proj",
		"ssh://alice@devbox/srv/link/proj?bin=%2Fusr%2Fbin%2Fsee",
	} {
		cand, err := remote.ParseTarget(raw)
		if err != nil {
			t.Fatal(err)
		}
		if !h.a.matchesRemoteTarget(cand) {
			t.Errorf("matchesRemoteTarget(%q) = false, want true", raw)
		}
	}
}

func TestRemoteDialogPathCompletion(t *testing.T) {
	_ = installInMemoryRemoteDialer(t)
	baseDial := dialRemote
	var (
		dialMu    sync.Mutex
		dialCount int
	)
	dialRemote = func(ctx context.Context, target remote.Target, opts remote.DialOptions) (*remote.Client, error) {
		dialMu.Lock()
		dialCount++
		dialMu.Unlock()
		return baseDial(ctx, target, opts)
	}
	prevDiscover := discoverSSHConfigHosts
	discoverSSHConfigHosts = func() []remote.SSHConfigHost { return nil }
	t.Cleanup(func() { discoverSSHConfigHosts = prevDiscover })

	// Create a remote directory tree with sibling folders, nested folders, a hidden folder, and a plain file.
	root := t.TempDir()
	for _, sub := range []string{
		"service-api",
		"service-web/frontend",
		"service-web/backend",
		".hidden-dir",
	} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "service-file.txt"), []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}

	rootSlash := filepath.ToSlash(root)
	h := newHarness(t, "")
	h.a.showWelcome = true
	tt := ui.NewTester(h.a.welcomeView, welcomeWidth, welcomeHeight)
	tt.Frame()

	h.a.openRemoteDialog()
	h.a.remoteDialog.host = "alice@devbox"
	h.a.remoteDialog.path = rootSlash + "/ser"
	h.a.requestRemotePathCompletion(true)
	h.settle(func() bool {
		return !h.a.remoteDialog.pathLoading && len(h.a.remotePathCandidates()) == 3
	})
	tt.Frame()
	tt.Frame()

	// Both matching directories and files appear (folders first, hidden dirs excluded).
	if !tt.HasText("service-api/") || !tt.HasText("service-web/") || !tt.HasText("service-file.txt") {
		t.Fatalf("expected matching folder and file candidates in dialog, texts=%v", tt.Texts())
	}
	if tt.HasText(".hidden-dir/") {
		t.Fatalf("unexpected hidden dir in completions: %v", tt.Texts())
	}

	// Clicking a file candidate selects it without trailing slash and closes the list (no ReadDir on a file).
	wantFile := rootSlash + "/service-file.txt"
	if err := tt.Click(wantFile); err != nil {
		t.Fatalf("clicking file candidate %q: %v", wantFile, err)
	}
	if h.a.remoteDialog.path != wantFile {
		t.Fatalf("after clicking file candidate path = %q, want %q", h.a.remoteDialog.path, wantFile)
	}
	if cands := h.a.remotePathCandidates(); len(cands) != 0 {
		t.Fatalf("expected completion list to collapse after exact file selection, got %+v", cands)
	}

	// Reset to prefix "ser" to verify common-prefix Tab + folder drill-down.
	h.a.remoteDialog.path = rootSlash + "/ser"
	if !h.a.completeRemotePathWithTab() {
		t.Fatal("expected first Tab to extend common prefix")
	}
	if want := rootSlash + "/service-"; h.a.remoteDialog.path != want {
		t.Fatalf("after common-prefix Tab path = %q, want %q", h.a.remoteDialog.path, want)
	}

	// Down arrow selects service-web/, and second Tab accepts it and drills into its children using the SAME preview connection.
	h.a.moveRemotePathSel(1)
	if !h.a.completeRemotePathWithTab() {
		t.Fatal("expected second Tab to accept selected candidate")
	}
	wantWeb := rootSlash + "/service-web/"
	if h.a.remoteDialog.path != wantWeb {
		t.Fatalf("after second Tab path = %q, want %q", h.a.remoteDialog.path, wantWeb)
	}
	h.settle(func() bool {
		return !h.a.remoteDialog.pathLoading && len(h.a.remotePathCandidates()) == 2
	})
	tt.Frame()
	if !tt.HasText("backend/") || !tt.HasText("frontend/") {
		t.Fatalf("expected child folders of service-web/, texts=%v", tt.Texts())
	}

	// Verify the preview connection was reused (still only 1 SSH dial!).
	dialMu.Lock()
	dialsAfterDrill := dialCount
	dialMu.Unlock()
	if dialsAfterDrill != 1 {
		t.Fatalf("expected cached preview client to be reused (1 dial), got %d dials", dialsAfterDrill)
	}

	// Clicking a candidate row drills into that directory.
	wantFrontend := rootSlash + "/service-web/frontend/"
	if err := tt.Click(wantFrontend); err != nil {
		t.Fatalf("clicking completion candidate %q: %v", wantFrontend, err)
	}
	if h.a.remoteDialog.path != wantFrontend {
		t.Fatalf("after clicking candidate path = %q, want %q", h.a.remoteDialog.path, wantFrontend)
	}

	// Typing a dot prefix reveals hidden directories from the cached root listing.
	h.a.remoteDialog.path = rootSlash + "/."
	cands := h.a.remotePathCandidates()
	if len(cands) != 1 || cands[0].Name != ".hidden-dir" {
		t.Fatalf("dot prefix completions = %+v, want [.hidden-dir]", cands)
	}

	// Changing SSH Host invalidates the preview client and cached directory entries.
	h.a.remoteDialog.host = "bob@otherbox"
	h.a.syncRemoteDialogHostChange()
	if h.a.remoteDialog.previewClient != nil || len(h.a.remotePathCandidates()) != 0 {
		t.Fatalf("host change did not reset preview completion state")
	}

	// Closing the dialog cleanly tears down preview state.
	h.a.closeRemoteDialog()
	if h.a.remoteDialog.open || h.a.remoteDialog.previewClient != nil {
		t.Fatal("closeRemoteDialog did not close dialog and preview client")
	}
}

func TestRemoteSingleFileOpenEditReconnectAndClose(t *testing.T) {
	dropConn := installInMemoryRemoteDialer(t)

	dir := t.TempDir()
	fileA := filepath.Join(dir, "notes.md")
	fileB := filepath.Join(dir, "second.txt")
	if err := os.WriteFile(fileA, []byte("# Remote Notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("second remote file\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, "")
	h.a.openWorkspace("ssh://alice@devbox" + filepath.ToSlash(fileA))
	h.settle(func() bool {
		if !h.a.remoteConnected() || !h.a.remote.singleFile {
			return false
		}
		d := h.a.docs[h.a.remote.target.Path]
		return d != nil && !d.loading && d.buf != nil
	})

	// Folderless single-file remote mode: no root, no workspace folders, not added to Recent folders.
	if h.a.root != "" || len(h.a.workspaceFolders) != 0 {
		t.Fatalf("expected folderless remote file mode, root=%q folders=%v", h.a.root, h.a.workspaceFolders)
	}
	if len(h.a.cfg.Recent) != 0 {
		t.Fatalf("single remote file should not be added to Recent folders: %v", h.a.cfg.Recent)
	}
	if got := h.a.workspaceTitle(); got != "notes.md [alice@devbox]" {
		t.Fatalf("workspaceTitle = %q, want notes.md [alice@devbox]", got)
	}
	remoteA := h.a.remote.target.Path
	dA := h.a.docs[remoteA]
	if dA.buf.String() != "# Remote Notes\n" {
		t.Fatalf("unexpected remote single-file content: %q", dA.buf.String())
	}

	// Render frames to verify SSH toolbar badge and folderless editor area render cleanly.
	h.tt.Frame()
	h.tt.Frame()
	if !h.tt.HasText("SSH") {
		t.Fatalf("toolbar missing SSH badge for single remote file: %v", h.tt.Texts())
	}

	// Edit & save single remote file over SSH.
	dA.buf.Set("# Updated Remote Notes\n")
	if !h.a.saveDoc(dA, false) {
		t.Fatal("saveDoc failed on single remote file")
	}
	diskA, err := os.ReadFile(fileA)
	if err != nil || string(diskA) != "# Updated Remote Notes\n" {
		t.Fatalf("remote single file not saved: (%q, %v)", string(diskA), err)
	}

	// Capture session must NOT leak remote single-file paths into local standalone Workspaces[""].
	h.a.captureSession()
	if ws := h.a.cfg.Workspaces[""]; ws.Layout != nil && len(ws.Layout.Tabs) > 0 {
		t.Fatalf("remote single file leaked into local standalone session: %+v", ws.Layout.Tabs)
	}

	// Opening another file on the same host via the unified Open Remote dialog adds a tab in the same folderless window.
	h.a.openRemoteDialog()
	h.a.remoteDialog.host = "alice@devbox"
	h.a.remoteDialog.path = filepath.ToSlash(fileB)
	h.a.submitRemoteDialog()
	h.settle(func() bool {
		for _, d := range h.a.docs {
			if d.name == "second.txt" && !d.loading && d.buf != nil {
				return true
			}
		}
		return false
	})
	if len(h.a.docs) != 2 {
		t.Fatalf("expected 2 open remote tabs in folderless window, got %d", len(h.a.docs))
	}

	// Disconnect and reconnect preserves open tabs in single-file remote mode.
	dropConn()
	h.settle(func() bool { return h.a.remote != nil && h.a.remote.status == remoteDisconnected })
	h.a.reconnectRemote()
	h.settle(func() bool { return h.a.remoteConnected() })
	if len(h.a.docs) != 2 {
		t.Fatalf("lost open remote single-file tabs across reconnect: %d", len(h.a.docs))
	}

	// Closing all tabs closes the SSH session cleanly (matching local folderless single-file close).
	var openPaths []string
	for p := range h.a.docs {
		openPaths = append(openPaths, p)
	}
	for _, p := range openPaths {
		h.a.closeTab(h.a.focus, p)
	}
	if h.a.isRemote() {
		t.Fatal("closing last tab in single-file remote window did not close SSH session")
	}
}

var origTestEnv = map[string]string{
	"HOME":         os.Getenv("HOME"),
	"USERPROFILE":  os.Getenv("USERPROFILE"),
	"APPDATA":      os.Getenv("APPDATA"),
	"LOCALAPPDATA": os.Getenv("LOCALAPPDATA"),
}

func TestRealBinaryRemoteServerSubprocess(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping binary build in short mode")
	}
	binPath := filepath.Join(t.TempDir(), "see-bin")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}
	build := exec.Command("go", "build", "-o", binPath, "../..")
	env := append([]string(nil), os.Environ()...)
	for k, v := range origTestEnv {
		if v != "" {
			env = append(env, k+"="+v)
		}
	}
	build.Env = append(env, "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Start the compiled binary directly in headless remote server mode with no DISPLAY.
	cmd := exec.CommandContext(ctx, binPath, cli.RemoteServerArg)
	cmd.Env = append(os.Environ(), "DISPLAY=", "WAYLAND_DISPLAY=")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting see --remote-server: %v", err)
	}

	rwc := &procPipeRWC{r: stdout, w: stdin}
	target := remote.Target{Host: "subprocess", Path: "/"}
	client, err := remote.NewClient(ctx, target, rwc, remote.DialOptions{})
	if err != nil {
		_ = cmd.Process.Kill()
		t.Fatalf("connecting to real binary --remote-server failed: %v", err)
	}

	dir := t.TempDir()
	testFile := filepath.Join(dir, "hello.txt")
	if err := os.WriteFile(testFile, []byte("from-binary\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	root, _, err := client.CanonicalRoot(ctx, dir)
	if err != nil {
		t.Fatalf("CanonicalRoot over real binary: %v", err)
	}
	entries, err := client.ReadDir(ctx, root)
	if err != nil || len(entries) != 1 || entries[0].Name != "hello.txt" {
		t.Fatalf("ReadDir over real binary: (%+v, %v)", entries, err)
	}
	f, _, err := client.ReadFile(ctx, filepath.Join(root, "hello.txt"))
	if err != nil || f.Kind != workspace.Text || f.Text != "from-binary\n" {
		t.Fatalf("ReadFile over real binary: (%+v, %v)", f, err)
	}
	exp := fileobs.ExpectContent(fileobs.SourceRead, testFile, []byte("from-binary\n"))
	if _, _, err := client.WriteFileIfUnchanged(ctx, testFile, []byte("written-via-rpc\n"), exp, false); err != nil {
		t.Fatalf("WriteFileIfUnchanged over real binary: %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("client.Close: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("see --remote-server exited with error: %v", err)
	}
}

type procPipeRWC struct {
	r io.ReadCloser
	w io.WriteCloser
}

func (p *procPipeRWC) Read(b []byte) (int, error)  { return p.r.Read(b) }
func (p *procPipeRWC) Write(b []byte) (int, error) { return p.w.Write(b) }
func (p *procPipeRWC) Close() error {
	_ = p.w.Close()
	return p.r.Close()
}

func TestAppDockerSSHEndToEnd(t *testing.T) {
	rawTarget := os.Getenv("SEE_DOCKER_SSH_TARGET")
	if rawTarget == "" {
		t.Skip("set SEE_DOCKER_SSH_TARGET to run live Docker SSH App end-to-end tests")
	}
	sshBin := os.Getenv("SEE_DOCKER_SSH_BIN")
	prev := dialRemote
	dialRemote = func(ctx context.Context, target remote.Target, opts remote.DialOptions) (*remote.Client, error) {
		opts.SSHBinary = sshBin
		return remote.DialSSH(ctx, target, opts)
	}
	t.Cleanup(func() { dialRemote = prev })

	h := newHarness(t, "")
	h.a.openWorkspace(rawTarget)
	h.settle(func() bool {
		return h.a.remoteConnected() && h.a.root != "" && h.a.dirs[h.a.root] != nil && h.a.dirs[h.a.root].loaded
	})

	// Render frames and verify SSH toolbar badge and loaded remote directory.
	h.tt.Frame()
	h.tt.Frame()
	if !h.tt.HasText("SSH") {
		t.Fatalf("missing SSH badge in toolbar: %v", h.tt.Texts())
	}

	// Open remote main.go in editor.
	remoteMain := h.a.root + "/main.go"
	h.a.openFile(remoteMain, nil)
	h.settle(func() bool {
		d := h.a.docs[remoteMain]
		return d != nil && !d.loading && d.buf != nil
	})
	d := h.a.docs[remoteMain]
	if !strings.Contains(d.buf.String(), "package main") {
		t.Fatalf("unexpected remote main.go content: %q", d.buf.String())
	}

	// Run workspace Find over remote SSH ripgrep.
	h.a.find.opts.Query = "Demo Project"
	h.a.runFind()
	h.settle(func() bool { return !h.a.find.running && h.a.find.stats.Matches > 0 })
	if h.a.find.stats.Matches < 1 {
		t.Fatalf("expected remote find matches, got %+v (err=%v)", h.a.find.stats, h.a.find.err)
	}

	// Verify Git branch and root synced from Docker container (harness sets
	// watchFiles = nil, so trigger refreshGit explicitly as git_test.go does).
	h.a.refreshGit()
	h.settle(func() bool { return h.a.git.root != "" && h.a.git.branch != "" })
	if h.a.git.root != h.a.root {
		t.Fatalf("expected git.root %q, got %q", h.a.root, h.a.git.root)
	}

	// Edit & save over SSH, then verify Git detects the modification.
	d.buf.Set(d.buf.String() + "// app docker ssh test\n")
	if !h.a.saveDoc(d, false) {
		t.Fatal("App.saveDoc over live Docker SSH failed")
	}
	h.a.refreshGit()
	h.settle(func() bool {
		for _, ch := range h.a.git.changes {
			if ch.Path == "main.go" {
				return true
			}
		}
		return false
	})

	h.a.closeWorkspace()
	if h.a.isRemote() {
		t.Fatal("closeWorkspace did not clear remote session")
	}
}
