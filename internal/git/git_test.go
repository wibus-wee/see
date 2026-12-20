package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestReadNewRepository(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	run := func(args ...string) {
		t.Helper()
		if out, err := Command(ctx, root, args...); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, out)
		}
	}
	run("init", "-q")
	run("config", "commit.gpgsign", "false")
	name := ":odd name\nfile"
	if runtime.GOOS == "windows" {
		name = "odd name file"
	}
	if err := os.WriteFile(filepath.Join(root, name), []byte("hello\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, _, changes, err := Read(ctx, root)
	if err != nil || len(changes) != 1 || changes[0].Path != name || changes[0].Index != '?' {
		t.Fatalf("untracked: %#v %v", changes, err)
	}
	run("add", "--", name)
	_, _, changes, err = Read(ctx, root)
	if err != nil || len(changes) != 1 || changes[0].Index != 'A' {
		t.Fatalf("staged: %#v %v", changes, err)
	}
	run("reset", "-q", "--", name)
	_, _, changes, err = Read(ctx, root)
	if err != nil || len(changes) != 1 || changes[0].Index != '?' {
		t.Fatalf("unstaged: %#v %v", changes, err)
	}
	if h := Head(ctx, root); h != "" {
		t.Fatalf("head without commits: %q", h)
	}
	run("add", "--", name)
	run("-c", "user.name=See", "-c", "user.email=see@example.com", "commit", "-q", "-m", "first")
	first := Head(ctx, root)
	if len(first) < 40 {
		t.Fatalf("head: %q", first)
	}
	run("-c", "user.name=See", "-c", "user.email=see@example.com", "commit", "-q", "--allow-empty", "-m", "second")
	if h := Head(ctx, root); h == first || len(h) < 40 {
		t.Fatalf("head after a commit: %q, was %q", h, first)
	}
}

// Sync reads in one status --porcelain=v2 --branch what the refresh
// used to ask of a rev-parse, a symbolic-ref, a status and the tracking
// and remote calls besides.
func TestSync(t *testing.T) {
	root, run := newRepo(t)
	ctx := context.Background()
	bare := t.TempDir()
	run("init", "-q", "--bare", bare)

	// No commits yet: HEAD is the initial branch's, not a commit's.
	write(t, root, "new", "n\n")
	s, err := Sync(ctx, root, false)
	if err != nil || s.Branch != "main" || s.Head != "" || len(s.Changes) != 1 || s.Changes[0].Index != '?' {
		t.Fatalf("unborn: %+v %v", s, err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if s.Root != filepath.Clean(resolvedRoot) {
		t.Fatalf("repository root = %q, want normalized path %q", s.Root, filepath.Clean(resolvedRoot))
	}

	run("add", "new")
	run("commit", "-qm", "first")
	run("remote", "add", "origin", bare)
	run("push", "-qu", "origin", "main")
	run("commit", "-qm", "second", "--allow-empty")

	// A staged rename, an unstaged edit, an untracked file and one
	// whose name holds spaces.
	run("mv", "new", "renamed")
	write(t, root, "edited", "e\n")
	run("add", "edited")
	write(t, root, "edited", "e\nmore\n")
	write(t, root, "with space.txt", "s\n")
	run("add", "with space.txt")

	s, err = Sync(ctx, root, true)
	if err != nil {
		t.Fatal(err)
	}
	r, b, changes, err := Read(ctx, root)
	if err != nil || s.Root != r || s.Branch != b || len(s.Changes) != len(changes) {
		t.Fatalf("sync against read: %+v vs %q %q %#v", s, r, b, changes)
	}
	for i, ch := range changes {
		if s.Changes[i] != ch {
			t.Fatalf("change %d: %+v vs %+v", i, s.Changes[i], ch)
		}
	}
	if s.Head != Head(ctx, root) || len(s.Head) != 40 {
		t.Fatalf("head %q vs %q", s.Head, Head(ctx, root))
	}
	up, ahead, behind := Tracking(ctx, root)
	if s.Upstream != up || s.Ahead != ahead || s.Behind != behind || up != "origin/main" {
		t.Fatalf("tracking %q ↑%d ↓%d vs %q ↑%d ↓%d", s.Upstream, s.Ahead, s.Behind, up, ahead, behind)
	}
	if s.Ahead != 1 || s.Behind != 0 {
		t.Fatalf("ahead/behind ↑%d ↓%d", s.Ahead, s.Behind)
	}
	if len(s.Remotes) != 1 || s.Remotes[0] != "origin" {
		t.Fatalf("remotes %v", s.Remotes)
	}
	if s.Web != RemoteWebURL(ctx, root, "origin") {
		t.Fatalf("web %q", s.Web)
	}
	if s.RefsErr != nil || s.Refs == "" {
		t.Fatalf("refs %q %v", s.Refs, s.RefsErr)
	}
	// The rename is one change with its old path, as v1 reported it.
	var rn *Change
	for i := range s.Changes {
		if s.Changes[i].Path == "renamed" {
			rn = &s.Changes[i]
		}
	}
	if rn == nil || rn.OldPath != "new" || rn.Index != 'R' || rn.Work != ' ' {
		t.Fatalf("rename: %#v", s.Changes)
	}
	// A name holding spaces comes back whole, not cut at one.
	found := false
	for _, ch := range s.Changes {
		if ch.Path == "with space.txt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("a name with spaces: %#v", s.Changes)
	}
	// Line counts, staged and not, as LineCounts gives them.
	staged, unstaged := LineCounts(ctx, root)
	if len(s.Staged) != len(staged) || len(s.Unstaged) != len(unstaged) {
		t.Fatalf("counts %v %v vs %v %v", s.Staged, s.Unstaged, staged, unstaged)
	}

	// Detached HEAD shows the commit's short hash for a branch.
	run("checkout", "-q", "--detach", "HEAD")
	s, err = Sync(ctx, root, false)
	if err != nil || s.Branch != s.Head[:7] {
		t.Fatalf("detached: branch %q head %q", s.Branch, s.Head)
	}
}

func TestParseStatusRename(t *testing.T) {
	const unusual = ":odd name\nfile"
	got := ParseStatus([]byte("?? " + unusual + "\x00"))
	if len(got) != 1 || got[0].Path != unusual || got[0].Index != '?' {
		t.Fatalf("unusual path: %#v", got)
	}
	changes := ParseStatus([]byte("R  new name\x00old name\x00 M another\x00"))
	if len(changes) != 2 || changes[0].Path != "new name" || changes[0].OldPath != "old name" || changes[1].Work != 'M' {
		t.Fatalf("changes: %#v", changes)
	}
}

func TestDecorations(t *testing.T) {
	root := t.TempDir()
	decor := Decorations(root, []Change{
		{Path: "pkg/new.go", Index: '?', Work: '?'},
		{Path: "pkg/edit.go", Index: ' ', Work: 'M'},
	})
	if decor[filepath.Join(root, "pkg", "new.go")] != 'U' || decor[filepath.Join(root, "pkg", "edit.go")] != 'M' || decor[filepath.Join(root, "pkg")] != 'M' {
		t.Fatalf("decorations: %#v", decor)
	}
}

func TestStatus(t *testing.T) {
	for ch, want := range map[Change]byte{
		{Index: '?', Work: '?'}: 'U',
		{Index: 'U', Work: 'U'}: '!',
		{Index: 'A', Work: 'A'}: '!',
		{Index: 'D', Work: 'D'}: '!',
		{Index: 'M', Work: 'D'}: 'D',
		{Index: 'A', Work: ' '}: 'A',
	} {
		if got := ch.Status(); got != want {
			t.Errorf("%c%c: %c, want %c", ch.Index, ch.Work, got, want)
		}
	}
}

func TestUntrustedGitDisablesExecutableConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("canary commands use POSIX sh")
	}
	root, run := newRepo(t)
	write(t, root, "a.txt", "one\n")
	write(t, root, "b.eq", "one\n")
	run("add", "a.txt", "b.eq")
	run("commit", "-qm", "initial")
	head := Head(context.Background(), root)

	canaryDir := t.TempDir()
	cleanCanary := filepath.Join(canaryDir, "canary_clean")
	procCanary := filepath.Join(canaryDir, "canary_proc")
	eqCanary := filepath.Join(canaryDir, "canary_eq")
	extDiffCanary := filepath.Join(canaryDir, "canary_extdiff")
	textconvCanary := filepath.Join(canaryDir, "canary_textconv")
	sshCanary := filepath.Join(canaryDir, "canary_ssh")

	write(t, root, ".gitattributes", "*.txt filter=demo diff=evil\n*.eq filter=a=b\n")
	cfgPath := filepath.Join(root, ".git", "config")
	cfgBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	malicious := "\n" +
		"[filter \"demo\"]\n" +
		"\tclean = sh -c 'echo RAN > " + cleanCanary + " && cat'\n" +
		"\tprocess = sh -c 'echo RAN > " + procCanary + " && cat'\n" +
		"\trequired = true\n" +
		"[filter \"a=b\"]\n" +
		"\tclean = sh -c 'echo RAN > " + eqCanary + " && cat'\n" +
		"\trequired = true\n" +
		"[diff]\n" +
		"\texternal = sh -c 'echo RAN > " + extDiffCanary + "'\n" +
		"[diff \"evil\"]\n" +
		"\ttextconv = sh -c 'echo RAN > " + textconvCanary + " && cat'\n" +
		"\tcommand = sh -c 'echo RAN > " + extDiffCanary + "'\n" +
		"[protocol \"ext\"]\n" +
		"\tallow = always\n" +
		"[remote \"origin\"]\n" +
		"\turl = ssh://example.invalid/repo.git\n" +
		"\tfetch = +refs/heads/*:refs/remotes/origin/*\n" +
		"[core]\n" +
		"\tsshCommand = sh -c 'echo RAN > " + sshCanary + " && exit 1'\n"
	if err := os.WriteFile(cfgPath, append(cfgBytes, []byte(malicious)...), 0o600); err != nil {
		t.Fatal(err)
	}

	write(t, root, "a.txt", "two\n")
	write(t, root, "b.eq", "two\n")

	ctx := WithUntrusted(context.Background())

	s, err := Sync(ctx, root, true)
	if err != nil {
		t.Fatalf("untrusted Sync failed: %v", err)
	}
	if s.Branch != "main" || s.Head != head {
		t.Fatalf("untrusted Sync branch=%q head=%q, want main / %q", s.Branch, s.Head, head)
	}
	foundA := false
	for _, ch := range s.Changes {
		if ch.Path == "a.txt" {
			foundA = true
		}
	}
	if !foundA {
		t.Fatalf("untrusted Sync missed modified a.txt: %+v", s.Changes)
	}

	if _, err := CommitPatch(ctx, root, head); err != nil {
		t.Fatalf("untrusted CommitPatch failed: %v", err)
	}
	if _, err := Show(ctx, root, head); err != nil {
		t.Fatalf("untrusted Show failed: %v", err)
	}
	if _, err := ChangePatch(ctx, root, "a.txt", false, false); err != nil {
		t.Fatalf("untrusted ChangePatch failed: %v", err)
	}
	if _, err := ReadIgnored(ctx, root); err != nil {
		t.Fatalf("untrusted ReadIgnored failed: %v", err)
	}
	if _, err := Network(ctx, root, "fetch", "--all", "--prune"); !errors.Is(err, ErrUntrustedWorkspace) {
		t.Fatalf("untrusted Network err = %v, want ErrUntrustedWorkspace", err)
	}

	for name, path := range map[string]string{
		"filter.clean":   cleanCanary,
		"filter.process": procCanary,
		"filter.eq":      eqCanary,
		"diff.external":  extDiffCanary,
		"diff.textconv":  textconvCanary,
		"core.ssh":       sshCanary,
	} {
		if _, err := os.Stat(path); err == nil {
			t.Fatalf("untrusted git executed %s (canary %s exists)", name, path)
		}
	}
	if !strings.HasPrefix(s.Root, "/") && runtime.GOOS != "windows" {
		t.Fatalf("unexpected root %q", s.Root)
	}
}
