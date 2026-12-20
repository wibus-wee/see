// Package git reads a repository's state with the git command: its root,
// branch and changes, and the status each changed path and folder shows.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"see/internal/proc"
)

// ErrUntrustedWorkspace is returned when a git operation that requires
// workspace trust (such as network access) is invoked with an untrusted
// context.
var ErrUntrustedWorkspace = errors.New("git operation disabled in untrusted workspace")

type untrustedContextKey struct{}

// WithUntrusted returns a copy of ctx marked as coming from an untrusted
// workspace. Commands executed with an untrusted context isolate or disable
// repository-controlled executable configuration (hooks, filters, external
// diff/textconv drivers, ssh/credential helpers, gpg programs, and ext
// transport).
func WithUntrusted(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, untrustedContextKey{}, true)
}

// IsUntrusted reports whether ctx is marked as coming from an untrusted
// workspace.
func IsUntrusted(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(untrustedContextKey{}).(bool)
	return v
}

// noTextconvInUntrusted disables configured textconv drivers only for an
// untrusted workspace, preserving textconv output for a trusted repository.
func noTextconvInUntrusted(ctx context.Context, flags ...string) []string {
	if IsUntrusted(ctx) {
		return append(flags, "--no-textconv")
	}
	return flags
}

func baseGitArgs() []string {
	return []string{
		"-c", "core.fsmonitor=false",
		"-c", "protocol.ext.allow=never",
	}
}

func untrustedStaticConfigArgs() []string {
	return []string{
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.sshCommand=false",
		"-c", "core.askPass=",
		"-c", "credential.helper=",
		"-c", "diff.external=",
		"-c", "core.pager=cat",
		"-c", "core.editor=false",
		"-c", "gpg.program=false",
		"-c", "gpg.openpgp.program=false",
		"-c", "gpg.x509.program=false",
		"-c", "gpg.ssh.program=false",
	}
}

type configOverride struct {
	key, value string
}

// untrustedDynamicConfigEnv queries git config for repository- or user-defined
// executable drivers (filter.<driver>.*, diff.<driver>.textconv/command,
// credential.<url>.helper, remote.<name>.uploadpack/receivepack) and returns
// GIT_CONFIG_COUNT / GIT_CONFIG_KEY_<i> / GIT_CONFIG_VALUE_<i> environment
// entries that neutralize them without executing any repository commands.
func untrustedDynamicConfigEnv(ctx context.Context, dir string) ([]string, error) {
	args := append(baseGitArgs(), untrustedStaticConfigArgs()...)
	args = append(args, "-C", dir, "config", "--name-only", "-z", "--get-regexp", `^(filter|diff|credential|remote)\.`)
	cmd := proc.CommandContext(ctx, "git", args...)
	if cmd.Err == nil && filepath.IsAbs(cmd.Path) {
		if err := proc.ValidateExecutable(dir, cmd.Path); err != nil {
			return nil, err
		}
	}
	cmd.Env = append(cmd.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_PAGER=cat")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return nil, nil
		}
		return nil, fmt.Errorf("read git config: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	overrides := untrustedOverridesForConfigKeys(stdout.Bytes())
	if len(overrides) == 0 {
		return nil, nil
	}
	env := make([]string, 0, 1+2*len(overrides))
	env = append(env, "GIT_CONFIG_COUNT="+strconv.Itoa(len(overrides)))
	for i, ov := range overrides {
		idx := strconv.Itoa(i)
		env = append(env, "GIT_CONFIG_KEY_"+idx+"="+ov.key)
		env = append(env, "GIT_CONFIG_VALUE_"+idx+"="+ov.value)
	}
	return env, nil
}

func untrustedOverridesForConfigKeys(raw []byte) []configOverride {
	seenFilter := map[string]bool{}
	seenDiff := map[string]bool{}
	seenCredential := map[string]bool{}
	seenRemote := map[string]bool{}
	var overrides []configOverride
	for _, entry := range bytes.Split(raw, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		key := string(entry)
		firstDot := strings.IndexByte(key, '.')
		lastDot := strings.LastIndexByte(key, '.')
		if firstDot <= 0 || lastDot <= firstDot+1 || lastDot >= len(key)-1 {
			continue
		}
		section := strings.ToLower(key[:firstDot])
		subsection := key[firstDot+1 : lastDot]
		variable := strings.ToLower(key[lastDot+1:])
		switch section {
		case "filter":
			if !seenFilter[subsection] {
				seenFilter[subsection] = true
				overrides = append(overrides,
					configOverride{"filter." + subsection + ".clean", ""},
					configOverride{"filter." + subsection + ".smudge", ""},
					configOverride{"filter." + subsection + ".process", ""},
					configOverride{"filter." + subsection + ".required", "false"},
				)
			}
		case "diff":
			if (variable == "textconv" || variable == "command" || variable == "cachetextconv") && !seenDiff[subsection] {
				seenDiff[subsection] = true
				overrides = append(overrides,
					configOverride{"diff." + subsection + ".textconv", ""},
					configOverride{"diff." + subsection + ".command", ""},
					configOverride{"diff." + subsection + ".cachetextconv", "false"},
				)
			}
		case "credential":
			if variable == "helper" && !seenCredential[subsection] {
				seenCredential[subsection] = true
				overrides = append(overrides,
					configOverride{"credential." + subsection + ".helper", ""},
				)
			}
		case "remote":
			if (variable == "uploadpack" || variable == "receivepack") && !seenRemote[subsection] {
				seenRemote[subsection] = true
				overrides = append(overrides,
					configOverride{"remote." + subsection + ".uploadpack", "false"},
					configOverride{"remote." + subsection + ".receivepack", "false"},
				)
			}
		}
	}
	return overrides
}

func stripGitConfigEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, "GIT_CONFIG_COUNT=") ||
			strings.HasPrefix(kv, "GIT_CONFIG_KEY_") ||
			strings.HasPrefix(kv, "GIT_CONFIG_VALUE_") ||
			strings.HasPrefix(kv, "GIT_CONFIG_PARAMETERS=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// Change is a path git status reports, with its status in the index and
// in the working tree as porcelain's two letters ('?' both for untracked).
// OldPath is where a renamed or copied path came from.
type Change struct {
	Path, OldPath string
	Index, Work   byte
}

// Command runs git in dir, without locks, prompts, pagers or pathspec
// magic, giving up after 30 seconds. Its error holds git's output.
func Command(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return commandInput(ctx, dir, nil, args...)
}

func commandInput(ctx context.Context, dir string, input []byte, args ...string) ([]byte, error) {
	return commandEnv(ctx, dir, input, nil, args...)
}

// commandEnv is commandInput with env added after, and so overriding, the
// variables every command runs with.
func commandEnv(ctx context.Context, dir string, input []byte, env []string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	gitArgs := baseGitArgs()
	var untrustedEnv []string
	if IsUntrusted(ctx) {
		gitArgs = append(gitArgs, untrustedStaticConfigArgs()...)
		var err error
		untrustedEnv, err = untrustedDynamicConfigEnv(ctx, dir)
		if err != nil {
			return nil, err
		}
	}
	gitArgs = append(gitArgs, "-C", dir)
	gitArgs = append(gitArgs, args...)
	cmd := proc.CommandContext(ctx, "git", gitArgs...)
	if cmd.Err == nil && filepath.IsAbs(cmd.Path) {
		if err := proc.ValidateExecutable(dir, cmd.Path); err != nil {
			return nil, err
		}
	}
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	baseEnv := cmd.Environ()
	if IsUntrusted(ctx) {
		baseEnv = stripGitConfigEnv(baseEnv)
	}
	cmd.Env = append(baseEnv, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_PAGER=cat", "GIT_LITERAL_PATHSPECS=1")
	cmd.Env = append(cmd.Env, untrustedEnv...)
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

func commandSeparateOutput(ctx context.Context, dir string, args ...string) ([]byte, []byte, error) {
	return commandOutputEnv(ctx, dir, nil, args...)
}

func commandOutputEnv(ctx context.Context, dir string, env []string, args ...string) ([]byte, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	gitArgs := baseGitArgs()
	var untrustedEnv []string
	if IsUntrusted(ctx) {
		gitArgs = append(gitArgs, untrustedStaticConfigArgs()...)
		var err error
		untrustedEnv, err = untrustedDynamicConfigEnv(ctx, dir)
		if err != nil {
			return nil, nil, err
		}
	}
	gitArgs = append(gitArgs, "-C", dir)
	gitArgs = append(gitArgs, args...)
	cmd := proc.CommandContext(ctx, "git", gitArgs...)
	if cmd.Err == nil && filepath.IsAbs(cmd.Path) {
		if err := proc.ValidateExecutable(dir, cmd.Path); err != nil {
			return nil, nil, err
		}
	}
	baseEnv := cmd.Environ()
	if IsUntrusted(ctx) {
		baseEnv = stripGitConfigEnv(baseEnv)
	}
	cmd.Env = append(baseEnv, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_PAGER=cat", "GIT_LITERAL_PATHSPECS=1")
	cmd.Env = append(cmd.Env, untrustedEnv...)
	cmd.Env = append(cmd.Env, env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

// State is what a refresh of a repository's status shows.
type State struct {
	// Root is the repository's top level; Branch the name HEAD names, or
	// HEAD's short hash detached. Head is HEAD's commit, "" without one.
	Root, Branch, Head string
	// GitDir is the checkout's metadata directory, CommonDir the metadata the
	// repository's worktrees share (differing in a linked worktree), and
	// IndexPath the checkout's index file.
	GitDir, CommonDir, IndexPath string
	Changes                      []Change
	Merging                      bool
	// Upstream is the branch HEAD's tracks, and Ahead and Behind how far
	// apart they are; "" without one.
	Upstream      string
	Ahead, Behind int
	Remotes       []string // the repository's remotes, origin first
	Web           string   // the web page of the remote Upstream names
	// Refs is a fingerprint of every ref and its target, for staleness:
	// a push, tag or branch switch can change history without moving
	// HEAD. RefsErr holds for-each-ref's error when it failed.
	Refs       string
	RefsErr    error
	Repository RepositoryRefs
	// Staged and Unstaged are each changed file's added and deleted
	// lines, read only when asked for.
	Staged, Unstaged map[string]FileStat
	// Stashes holds the repository's stash list when requested via SyncOptions.
	Stashes []Stash
}

// SyncOptions configures optional read-only queries run during SyncWithOptions.
type SyncOptions struct {
	Counts  bool
	Stashes bool
}

func runConcurrent(wg *sync.WaitGroup, fn func()) {
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer func() {
			_ = recover()
		}()
		fn()
	}()
}

// Read returns the root of the repository holding dir, its branch (or
// HEAD's short hash when detached) and its changes, untracked files among
// them.
func Read(ctx context.Context, dir string) (root, branch string, changes []Change, err error) {
	s, err := Sync(ctx, dir, false)
	return s.Root, s.Branch, s.Changes, err
}

// Sync reads everything a status refresh shows, in as few git calls as it
// can: the root, then one status --porcelain=v2 --branch that names HEAD's
// commit and the branch it tracks as well as the changes, one for-each-ref
// and one remote listing; counts asks for the lines each change adds and
// deletes besides.
func Sync(ctx context.Context, dir string, counts bool) (State, error) {
	return SyncWithOptions(ctx, dir, SyncOptions{Counts: counts})
}

// SyncWithOptions reads repository state like Sync and runs all independent
// post-rev-parse read-only queries concurrently, optionally including line
// counts and the stash list.
func SyncWithOptions(ctx context.Context, dir string, opts SyncOptions) (State, error) {
	var s State
	out, err := Command(ctx, dir, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-dir", "--git-common-dir", "--git-path", "index")
	if err == nil {
		if lines := strings.Split(strings.TrimSpace(string(out)), "\n"); len(lines) == 4 {
			s.Root = filepath.Clean(lines[0])
			s.GitDir = filepath.Clean(lines[1])
			s.CommonDir = filepath.Clean(lines[2])
			s.IndexPath = filepath.Clean(lines[3])
		} else {
			err = fmt.Errorf("unexpected rev-parse output: %s", strings.TrimSpace(string(out)))
		}
	}
	if err != nil {
		// Git before --path-format reports the same paths relatively.
		out, err = Command(ctx, dir, "rev-parse", "--show-toplevel")
		if err == nil {
			s.Root = filepath.Clean(strings.TrimSpace(string(out)))
			if dirs, dirsErr := Command(ctx, s.Root, "rev-parse", "--git-dir", "--git-common-dir", "--git-path", "index"); dirsErr == nil {
				if lines := strings.Split(strings.TrimSpace(string(dirs)), "\n"); len(lines) == 3 {
					s.GitDir = absoluteGitPath(s.Root, lines[0])
					s.CommonDir = absoluteGitPath(s.Root, lines[1])
					s.IndexPath = absoluteGitPath(s.Root, lines[2])
				}
			} else if dirs, dirsErr := Command(ctx, s.Root, "rev-parse", "--git-dir", "--git-common-dir"); dirsErr == nil {
				if lines := strings.Split(strings.TrimSpace(string(dirs)), "\n"); len(lines) == 2 {
					s.GitDir = absoluteGitPath(s.Root, lines[0])
					s.CommonDir = absoluteGitPath(s.Root, lines[1])
				}
			}
		}
	}
	if s.Root == "" {
		return s, err
	}

	qCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		statusOut []byte
		statusErr error
		mergeErr  error
		refs      string
		refsErr   error
		remoteOut []byte
		remoteErr error
		staged    map[string]FileStat
		unstaged  map[string]FileStat
		stashes   []Stash
		wg        sync.WaitGroup
	)

	runConcurrent(&wg, func() {
		statusOut, statusErr = Command(qCtx, s.Root, "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all")
		if statusErr != nil {
			cancel()
		}
	})
	runConcurrent(&wg, func() {
		_, mergeErr = Command(qCtx, s.Root, "rev-parse", "--verify", "--quiet", "MERGE_HEAD")
	})
	runConcurrent(&wg, func() {
		refs, refsErr = Refs(qCtx, s.Root)
	})
	runConcurrent(&wg, func() {
		remoteOut, remoteErr = readRemotesVerbose(qCtx, s.Root)
	})
	if opts.Counts {
		runConcurrent(&wg, func() {
			staged, unstaged = LineCounts(qCtx, s.Root)
		})
	}
	if opts.Stashes {
		runConcurrent(&wg, func() {
			stashes, _ = Stashes(qCtx, s.Root)
		})
	}

	wg.Wait()

	if statusErr != nil {
		return s, statusErr
	}

	s.Branch, s.Head, s.Changes = parseStatusV2(statusOut)
	localBranch := s.Branch
	if s.Head != "" && s.Branch == "" {
		// Detached: the branch shows as the commit's short hash, as
		// rev-parse --short HEAD gave it; its length scales with the
		// repository's size, so it is not the hash's first seven.
		if b, err := Command(ctx, s.Root, "rev-parse", "--short", "HEAD"); err == nil {
			s.Branch = strings.TrimSpace(string(b))
		}
		if s.Branch == "" {
			s.Branch = shortHash(s.Head)
		}
	}
	s.Upstream, s.Ahead, s.Behind = parseBranchStatus(statusOut)
	s.Merging = mergeErr == nil
	s.Refs, s.RefsErr = refs, refsErr
	if opts.Counts && len(s.Changes) > 0 {
		s.Staged, s.Unstaged = staged, unstaged
	}
	if remoteErr == nil {
		s.Remotes, s.Web = parseRemoteInfo(remoteOut, s.Upstream)
	}
	if s.RefsErr == nil {
		s.Repository = parseRepositoryRefs(s.Refs, localBranch, s.Remotes)
	}
	if opts.Stashes {
		s.Stashes = stashes
	}
	return s, nil
}

// parseStatusV2 reads the headers of git status --porcelain=v2 --branch
// -z for the branch and HEAD's commit, and the entries for the changes.
func parseStatusV2(out []byte) (branch, head string, changes []Change) {
	for _, p := range strings.Split(string(out), "\x00") {
		for _, line := range strings.Split(p, "\n") {
			switch {
			case strings.HasPrefix(line, "# branch.oid "):
				if oid := line[len("# branch.oid "):]; oid != "(initial)" {
					head = oid
				}
			case strings.HasPrefix(line, "# branch.head "):
				if b := line[len("# branch.head "):]; b != "(detached)" {
					branch = b
				}
			}
		}
	}
	return branch, head, parseEntriesV2(string(out))
}

// parseEntriesV2 reads the change entries of porcelain v2's -z output:
// 1 and 2 entries as v1's two letters, ? as untracked, u as a conflict.
func parseEntriesV2(out string) []Change {
	parts := strings.Split(out, "\x00")
	var changes []Change
	for i := 0; i < len(parts); i++ {
		p := parts[i]
		switch {
		case len(p) > 3 && p[0] == '1' && p[1] == ' ':
			// 1 <XY> <sub> <mH> <mI> <mW> <hH> <hI> <path>: the path,
			// spaces included, follows the 8th field's end.
			ch := Change{Index: v1Status(p[2]), Work: v1Status(p[3])}
			ch.Path = fieldAfter(p, 8)
			changes = append(changes, ch)
		case len(p) > 3 && p[0] == 'u' && p[1] == ' ':
			// u <XY> <sub> <m1> <m2> <m3> <mW> <h1> <h2> <h3> <path>.
			ch := Change{Index: v1Status(p[2]), Work: v1Status(p[3])}
			ch.Path = fieldAfter(p, 10)
			changes = append(changes, ch)
		case len(p) > 3 && p[0] == '2' && p[1] == ' ':
			// 2 <XY> <sub> <mH> <mI> <mW> <hH> <hI> <X><score> <path>,
			// then <origPath> in the field after.
			ch := Change{Index: v1Status(p[2]), Work: v1Status(p[3])}
			ch.Path = fieldAfter(p, 9)
			i++
			if i < len(parts) {
				ch.OldPath = parts[i]
			}
			changes = append(changes, ch)
		case len(p) > 2 && p[0] == '?':
			changes = append(changes, Change{Path: p[2:], Index: '?', Work: '?'})
		}
	}
	return changes
}

// parseBranchStatus reads the tracking headers of git status
// --porcelain=v2 --branch: the branch HEAD's tracks, and how many commits
// apart they are.
func parseBranchStatus(out []byte) (upstream string, ahead, behind int) {
	for _, p := range strings.Split(string(out), "\x00") {
		for _, line := range strings.Split(p, "\n") {
			switch {
			case strings.HasPrefix(line, "# branch.upstream "):
				upstream = line[len("# branch.upstream "):]
			case strings.HasPrefix(line, "# branch.ab "):
				fmt.Sscanf(line, "# branch.ab +%d -%d", &ahead, &behind)
			}
		}
	}
	return upstream, ahead, behind
}

// fieldAfter returns the rest of a porcelain record past its nth
// space-separated field, spaces and all: the path fields it ends with.
func fieldAfter(p string, n int) string {
	for i, j := 0, 0; i < len(p); i++ {
		if p[i] == ' ' {
			j++
			if j == n {
				return p[i+1:]
			}
		}
	}
	return ""
}

// v1Status turns porcelain v2's '.' (unchanged) into v1's ' ', which is
// what a Change's Index and Work hold for an unchanged side.
func v1Status(c byte) byte {
	if c == '.' {
		return ' '
	}
	return c
}

func absoluteGitPath(root, p string) string {
	p = strings.TrimSpace(p)
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(root, p))
}

func shortHash(head string) string {
	if len(head) > 7 {
		return head[:7]
	}
	return head
}

// Head returns the commit HEAD names, or "" in a repository without
// commits yet.
func Head(ctx context.Context, root string) string {
	out, err := Command(ctx, root, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// ParseStatus parses the output of git status --porcelain=v1 -z.
func ParseStatus(out []byte) []Change {
	parts := strings.Split(string(out), "\x00")
	var changes []Change
	for i := 0; i < len(parts); i++ {
		p := parts[i]
		if len(p) < 4 {
			continue
		}
		ch := Change{Path: p[3:], Index: p[0], Work: p[1]}
		if p[0] == 'R' || p[0] == 'C' || p[1] == 'R' || p[1] == 'C' {
			i++
			if i < len(parts) {
				ch.OldPath = parts[i]
			}
		}
		changes = append(changes, ch)
	}
	return changes
}

// Status is the one letter a file tree shows for the change: U for
// untracked, ! for a conflict, else the working tree's letter, or the
// index's when the working tree has none.
func (ch Change) Status() byte {
	if ch.Index == '?' {
		return 'U'
	}
	if ch.Conflicted() {
		return '!'
	}
	if ch.Work != ' ' {
		return ch.Work
	}
	return ch.Index
}

func (ch Change) Conflicted() bool {
	return ch.Index == 'U' || ch.Work == 'U' || ch.Index == 'A' && ch.Work == 'A' || ch.Index == 'D' && ch.Work == 'D'
}

// Decorations maps each changed path under root, absolute, to its status,
// and each folder holding changes to the most pressing status inside it.
func Decorations(root string, changes []Change) map[string]byte {
	out := make(map[string]byte)
	if root == "" {
		return out
	}
	for _, ch := range changes {
		status := ch.Status()
		p := filepath.Join(root, filepath.FromSlash(ch.Path))
		out[p] = status
		for dir := filepath.Dir(p); dir != root && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			if rel, err := filepath.Rel(root, dir); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				break
			}
			out[dir] = Worse(out[dir], status)
		}
	}
	return out
}

// Worse returns the status of two that a row showing both should show: a
// conflict over a deletion over a modification over anything else.
func Worse(a, b byte) byte {
	if priority(a) >= priority(b) {
		return a
	}
	return b
}

// priority orders statuses for a folder: a conflict over a deletion over
// a modification over anything else.
func priority(s byte) int {
	switch s {
	case '!':
		return 4
	case 'D':
		return 3
	case 'M', 'R', 'C':
		return 2
	default:
		return 1
	}
}
