package git

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Branch is a local or remote-tracking branch.
type Branch struct {
	Name    string // short: main, origin/main
	Remote  bool
	Current bool
	// Upstream is the branch a local one tracks, and Track how far apart
	// they are, as git writes it: "ahead 2, behind 1", "gone" or "".
	Upstream, Track string
	Date            time.Time // of its last commit
	Subject         string
}

// Branches lists the repository's branches, as Xcode's branch picker:
// the current one, the other local ones, then remote ones, each kind
// newest first. Remote HEADs are left out.
func Branches(ctx context.Context, root string) ([]Branch, error) {
	out, err := Command(ctx, root, "for-each-ref", "--sort=-committerdate",
		"--format=%(refname)%00%(HEAD)%00%(upstream:short)%00%(upstream:track,nobracket)%00%(committerdate:unix)%00%(subject)",
		"refs/heads", "refs/remotes")
	if err != nil {
		return nil, err
	}
	var local, remote []Branch
	for line := range strings.SplitSeq(string(out), "\n") {
		f := strings.Split(line, "\x00")
		if len(f) < 6 {
			continue
		}
		b := Branch{Current: f[1] == "*", Upstream: f[2], Track: f[3], Subject: f[5]}
		if sec, err := strconv.ParseInt(f[4], 10, 64); err == nil {
			b.Date = time.Unix(sec, 0)
		}
		switch {
		case strings.HasPrefix(f[0], "refs/heads/"):
			b.Name = strings.TrimPrefix(f[0], "refs/heads/")
			local = append(local, b)
		case strings.HasPrefix(f[0], "refs/remotes/"):
			b.Name, b.Remote = strings.TrimPrefix(f[0], "refs/remotes/"), true
			if strings.HasSuffix(b.Name, "/HEAD") {
				continue
			}
			remote = append(remote, b)
		}
	}
	slices.SortStableFunc(local, func(a, b Branch) int {
		switch {
		case a.Current == b.Current:
			return 0
		case a.Current:
			return -1
		}
		return 1
	})
	return append(local, remote...), nil
}

// LocalName is the local branch a remote one checks out as: origin/feat/x
// is feat/x.
func (b Branch) LocalName() string {
	if !b.Remote {
		return b.Name
	}
	if _, rest, ok := strings.Cut(b.Name, "/"); ok {
		return rest
	}
	return b.Name
}

// Switch checks out branch b: a remote one through the local branch of
// its name, made to track it when there is none yet.
func Switch(ctx context.Context, root string, b Branch, branches []Branch) error {
	name := b.LocalName()
	if b.Remote && !slices.ContainsFunc(branches, func(o Branch) bool { return !o.Remote && o.Name == name }) {
		_, err := Command(ctx, root, "switch", "--track", "-c", name, b.Name)
		return err
	}
	_, err := Command(ctx, root, "switch", name)
	return err
}

// CreateBranch makes a branch at HEAD and checks it out.
func CreateBranch(ctx context.Context, root, name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("a branch needs a name")
	}
	if _, err := Command(ctx, root, "check-ref-format", "--branch", name); err != nil {
		return errors.New("“" + name + "” is not a valid branch name")
	}
	_, err := Command(ctx, root, "switch", "-c", name)
	return err
}

// DeleteBranch deletes a local branch, as the user confirmed its commits
// may be lost.
func DeleteBranch(ctx context.Context, root, name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("a branch needs a name")
	}
	if _, err := Command(ctx, root, "check-ref-format", "--branch", name); err != nil {
		return errors.New("“" + name + "” is not a valid branch name")
	}
	_, err := Command(ctx, root, "branch", "-D", "--", name)
	return err
}

// DeleteRemoteBranch deletes a branch on a remote, which removes it for
// everyone using that remote. The name is checked as a full ref, so a
// branch that starts with a dash cannot become a push option.
func DeleteRemoteBranch(ctx context.Context, root, remote, branch string) error {
	if strings.TrimSpace(remote) == "" || strings.TrimSpace(branch) == "" {
		return errors.New("a remote and a branch are needed")
	}
	if _, err := Command(ctx, root, "check-ref-format", "refs/heads/"+branch); err != nil {
		return errors.New("“" + branch + "” is not a valid branch name")
	}
	_, err := Network(ctx, root, "push", "--delete", "--", remote, branch)
	return err
}

// Commit is a commit of the history, and where the graph draws it.
type Commit struct {
	Hash, Short   string
	Parents       []string
	Author, Email string
	Date          time.Time
	Refs          []string // branch and tag names pointing at it, HEAD's first
	Tags          []string // the tag names at it, in Refs too
	Subject       string
	CoAuthors     []Person // from its Co-authored-by trailers, each once
	Lane          int      // the column of its dot
	Before, After []string // the lanes' commits above and below its dot, "" for none
}

// logFormat is the log line Log and ReadCommit read: the fields of a
// commit after a record separator, its co-authors last, apart.
const logFormat = "--format=%x1e%H%x00%h%x00%P%x00%an%x00%ae%x00%at%x00%D%x00%s%x00%(trailers:key=Co-authored-by,valueonly,separator=%x1f)"

// Person is an author or a co-author of a commit.
type Person struct{ Name, Email string }

// emptyTree is git's tree with nothing in it, the parent a first commit
// is compared with.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// Log reads up to n commits of HEAD and its upstream, or of every branch with
// all, skipping the first skip, newest first and each before its parents,
// with the lanes of the graph laid out.
func Log(ctx context.Context, root string, all bool, skip, n int) ([]Commit, error) {
	return LogFile(ctx, root, all, skip, n, "")
}

// LogFile reads the history as Log does, of only the commits that
// changed path when it is not "": path names a file in the repository,
// whose renames git follows.
func LogFile(ctx context.Context, root string, all bool, skip, n int, path string) ([]Commit, error) {
	args := []string{"log", "--topo-order", "--decorate=short", "--no-color",
		logFormat,
		"--skip=" + strconv.Itoa(skip), "-n", strconv.Itoa(n)}
	if all {
		args = append(args, "--branches", "--remotes", "--tags", "HEAD")
	} else {
		args = append(args, "HEAD")
		if upstream, err := Command(ctx, root, "rev-parse", "--verify", "--quiet", "@{upstream}"); err == nil {
			args = append(args, strings.TrimSpace(string(upstream)))
		}
	}
	if path != "" {
		// --full-history keeps every parent in the walk, so a commit's
		// parents stay connected in the graph the page draws over it.
		args = append(args, "--full-history", "--follow", "--", filepath.ToSlash(path))
	}
	out, err := Command(ctx, root, args...)
	if err != nil {
		return nil, err
	}
	return ParseLog(out), nil
}

// CommitBefore is the hash of the newest commit at or before date, in
// the format time.DateOnly (2006-01-02), or "" when the date is not
// one or no commit is that old.
func CommitBefore(ctx context.Context, root, date string) (string, error) {
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		return "", fmt.Errorf("%q is not a date as 2006-01-02", date)
	}
	out, err := Command(ctx, root, "log", "-1", "--before="+date+" 23:59:59", "--format=%H")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// Resolve is the full hash revision names, or "" when it does not.
func Resolve(ctx context.Context, root, revision string) string {
	out, err := Command(ctx, root, "rev-parse", "--verify", "--quiet", revision)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// ReadCommit reads one commit's log line, without the graph.
func ReadCommit(ctx context.Context, root, hash string) (Commit, error) {
	out, err := Command(ctx, root, "log", "-1", "--decorate=short", "--no-color",
		logFormat, hash, "--")
	if err != nil {
		return Commit{}, err
	}
	if cs := ParseLog(out); len(cs) == 1 {
		return cs[0], nil
	}
	return Commit{}, errors.New("no commit " + hash)
}

// ParseLog parses Log's output, without the graph.
func ParseLog(out []byte) []Commit {
	var commits []Commit
	for rec := range strings.SplitSeq(string(out), "\x1e") {
		f := strings.Split(strings.TrimRight(rec, "\n"), "\x00")
		if len(f) < 8 {
			continue
		}
		c := Commit{Hash: f[0], Short: f[1], Author: f[3], Email: f[4], Subject: f[7]}
		if f[2] != "" {
			c.Parents = strings.Fields(f[2])
		}
		if sec, err := strconv.ParseInt(f[5], 10, 64); err == nil {
			c.Date = time.Unix(sec, 0)
		}
		for ref := range strings.SplitSeq(f[6], ", ") {
			switch {
			case ref == "":
			case strings.HasPrefix(ref, "HEAD -> "):
				c.Refs = append([]string{"HEAD", strings.TrimPrefix(ref, "HEAD -> ")}, c.Refs...)
			case ref == "HEAD":
				c.Refs = append([]string{"HEAD"}, c.Refs...)
			case strings.HasSuffix(ref, "/HEAD"):
			case strings.HasPrefix(ref, "tag: "):
				tag := strings.TrimPrefix(ref, "tag: ")
				c.Refs = append(c.Refs, tag)
				c.Tags = append(c.Tags, tag)
			default:
				c.Refs = append(c.Refs, ref)
			}
		}
		if len(f) > 8 {
			c.CoAuthors = ParseCoAuthors(strings.Split(strings.TrimSpace(f[8]), "\x1f"), c.Email)
		}
		commits = append(commits, c)
	}
	return commits
}

// ParseCoAuthors parses Co-authored-by trailers' values, as
// "Name <email>", each address once and the author's not at all.
func ParseCoAuthors(values []string, author string) []Person {
	var out []Person
	seen := map[string]bool{strings.ToLower(author): true}
	for _, v := range values {
		v = strings.TrimSpace(v)
		lt, gt := strings.LastIndex(v, "<"), strings.LastIndex(v, ">")
		if lt < 0 || gt < lt {
			continue
		}
		p := Person{Name: strings.TrimSpace(v[:lt]), Email: strings.TrimSpace(v[lt+1 : gt])}
		if p.Email == "" || seen[strings.ToLower(p.Email)] {
			continue
		}
		if p.Name == "" {
			p.Name = p.Email
		}
		seen[strings.ToLower(p.Email)] = true
		out = append(out, p)
	}
	return out
}

// Graph lays out the lanes of commits, newest first and each before its
// parents, as git log --graph does: a commit takes the lane that waits
// for it, its first parent goes on in that lane, and its other parents in
// lanes of their own. lanes are those the commits before them left, nil
// at the start, and the result is what they leave for the commits after.
//
// Three invariants the graph draws by, and every row keeps:
//   - a hash waits in at most one lane, so a line never forks into two
//     identical strands;
//   - a lane's hash either ends at this row's dot or is still waiting in
//     the same lane below it;
//   - every parent waits in exactly one lane below its child, so the
//     line leaving the dot has somewhere to land.
func Graph(commits []Commit, lanes []string) []string {
	lanes = slices.Clone(lanes)
	for i := range commits {
		c := &commits[i]
		c.Before = slices.Clone(lanes)
		c.Lane = commitLane(lanes, c.Hash)
		for j, h := range lanes {
			if h == c.Hash && j != c.Lane {
				lanes[j] = ""
			}
		}
		for len(lanes) <= c.Lane {
			lanes = append(lanes, "")
		}
		lanes[c.Lane] = ""
		lanes = placeParents(lanes, c.Lane, c.Parents)
		c.After = slices.Clone(lanes)
	}
	return lanes
}

// commitLane is where a commit's dot goes: the lane already waiting for
// it, else the first free lane, else a new one at the end.
func commitLane(lanes []string, hash string) int {
	if i := slices.Index(lanes, hash); i >= 0 {
		return i
	}
	if i := slices.Index(lanes, ""); i >= 0 {
		return i
	}
	return len(lanes)
}

// placeParents leaves the lanes waiting below a row. A parent already
// waiting in another lane is reused there rather than copied into this
// commit's lane: a copy would draw a second line into the dot from a
// lane that has no line above it. The rest take the first free lanes.
func placeParents(lanes []string, lane int, parents []string) []string {
	if len(parents) > 0 && !slices.Contains(lanes, parents[0]) {
		lanes[lane] = parents[0]
	}
	for _, p := range parents[min(1, len(parents)):] {
		if slices.Contains(lanes, p) {
			continue
		}
		if j := slices.Index(lanes, ""); j >= 0 {
			lanes[j] = p
		} else {
			lanes = append(lanes, p)
		}
	}
	for len(lanes) > 0 && lanes[len(lanes)-1] == "" {
		lanes = lanes[:len(lanes)-1]
	}
	return lanes
}

// Unpushed are the commits of HEAD the branch it tracks does not have,
// nil without one.
func Unpushed(ctx context.Context, root string) map[string]bool {
	return commitRange(ctx, root, "@{upstream}..HEAD")
}

// Incoming are the upstream's commits HEAD does not have, nil without one.
func Incoming(ctx context.Context, root string) map[string]bool {
	return commitRange(ctx, root, "HEAD..@{upstream}")
}

func commitRange(ctx context.Context, root, revision string) map[string]bool {
	out, err := Command(ctx, root, "rev-list", revision)
	if err != nil {
		return nil
	}
	m := map[string]bool{}
	for _, h := range strings.Fields(string(out)) {
		m[h] = true
	}
	return m
}

// CountCommits is how many commits the history walks: of HEAD and its
// upstream, or of every branch with all, as Log reads them. It answers
// -1 when the repository cannot say.
func CountCommits(ctx context.Context, root string, all bool) int {
	args := []string{"rev-list", "--count"}
	if all {
		args = append(args, "--branches", "--remotes", "--tags", "HEAD")
	} else {
		args = append(args, "HEAD")
		if upstream, err := Command(ctx, root, "rev-parse", "--verify", "--quiet", "@{upstream}"); err == nil {
			args = append(args, strings.TrimSpace(string(upstream)))
		}
	}
	out, err := Command(ctx, root, args...)
	if err != nil {
		return -1
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return -1
	}
	return n
}

// FileStat is a file a commit changed, with the lines added and deleted,
// -1 each for a binary file.
type FileStat struct {
	Path, OldPath  string
	Added, Deleted int
	// The commit the change is of when not the one listing it: of an
	// untracked file a stash saved, the commit holding those files.
	Commit string
}

// CommitSignature is the key a commit was signed with, as %GK names
// it. Key is empty for a commit without a signature, and reading it
// does not verify the signature or need the public key.
type CommitSignature struct {
	Key string
}

func (s CommitSignature) Present() bool { return s.Key != "" }

// CommitDetails is what Show tells of a commit beyond its log line.
type CommitDetails struct {
	Body                     string
	Committer, CommitterMail string
	CommitDate               time.Time
	Signature                CommitSignature
	Files                    []FileStat
}

// Show reads a commit's message and the files it changed against its
// first parent.
func Show(ctx context.Context, root, hash string) (CommitDetails, error) {
	var d CommitDetails
	out, err := Command(ctx, root, "show", "-s", "--format=%cn%x00%ce%x00%ct%x00%GK%x00%B", hash)
	if err != nil {
		return d, err
	}
	f := strings.SplitN(string(out), "\x00", 5)
	if len(f) == 5 {
		d.Committer, d.CommitterMail, d.Body = f[0], f[1], strings.TrimSpace(f[4])
		d.Signature = CommitSignature{Key: strings.TrimSpace(f[3])}
		if sec, err := strconv.ParseInt(f[2], 10, 64); err == nil {
			d.CommitDate = time.Unix(sec, 0)
		}
	}
	diffArgs := []string{"diff", "--numstat", "-z", "-M", "--no-color", "--no-ext-diff"}
	diffArgs = noTextconvInUntrusted(ctx, diffArgs...)
	out, err = Command(ctx, root, append(diffArgs, Parent(ctx, root, hash), hash)...)
	if err != nil {
		return d, err
	}
	d.Files = ParseNumstat(out)
	if u := stashUntracked(ctx, root, hash); u != "" {
		args := []string{"diff-tree", "--root", "-r", "--no-commit-id", "--numstat", "-z", "--no-ext-diff"}
		args = noTextconvInUntrusted(ctx, args...)
		if out, err = Command(ctx, root, append(args, u)...); err != nil {
			return d, err
		}
		for _, f := range ParseNumstat(out) {
			f.Commit = u
			d.Files = append(d.Files, f)
		}
	}
	return d, nil
}

// Parent is the commit hash is compared with: its first parent, or the
// empty tree for a first commit.
func Parent(ctx context.Context, root, hash string) string {
	out, err := Command(ctx, root, "rev-parse", "--verify", "--quiet", hash+"^1")
	if err != nil {
		return emptyTree
	}
	return strings.TrimSpace(string(out))
}

// ParseNumstat parses git diff --numstat -z.
func ParseNumstat(out []byte) []FileStat {
	parts := strings.Split(string(out), "\x00")
	var files []FileStat
	for i := 0; i < len(parts); i++ {
		f := strings.SplitN(parts[i], "\t", 3)
		if len(f) < 3 {
			continue
		}
		fs := FileStat{Path: f[2], Added: -1, Deleted: -1}
		added := f[0]
		if idx := strings.LastIndexByte(added, '\n'); idx >= 0 {
			added = added[idx+1:]
		}
		if n, err := strconv.Atoi(added); err == nil {
			fs.Added = n
		}
		if n, err := strconv.Atoi(f[1]); err == nil {
			fs.Deleted = n
		}
		if fs.Path == "" && i+2 < len(parts) {
			// A rename: the old path, then the new one.
			fs.OldPath, fs.Path = parts[i+1], parts[i+2]
			i += 2
		}
		files = append(files, fs)
	}
	return files
}

// CommitFileDiff is the patch of one file of a commit against its first
// parent, whole, for a diff view.
func CommitFileDiff(ctx context.Context, root, hash string, f FileStat) ([]byte, error) {
	flags := noTextconvInUntrusted(ctx, "--no-ext-diff", "--no-color", "-M", "--unified=2147483647")
	parent := Parent(ctx, root, hash)
	args := append([]string{"diff"}, flags...)
	if parent == emptyTree {
		args = append([]string{"diff-tree", "--root", "-r", "--no-commit-id", "-p"}, flags...)
	} else {
		args = append(args, parent)
	}
	args = append(args, hash, "--", f.Path)
	if f.OldPath != "" {
		args = append(args, f.OldPath)
	}
	return Command(ctx, root, args...)
}

// CommitPatch is the patch of every file of a commit against its first
// parent, with git's few lines of context, for the log to show at once.
func CommitPatch(ctx context.Context, root, hash string) ([]byte, error) {
	args := []string{"diff", "--no-ext-diff", "--no-color", "-M"}
	args = noTextconvInUntrusted(ctx, args...)
	return Command(ctx, root, append(args, Parent(ctx, root, hash), hash)...)
}

// CompareCommits returns the file stats and unified patch from fromRef to toRef.
func CompareCommits(ctx context.Context, root, fromRef, toRef string) ([]FileStat, []byte, error) {
	fromOut, err := Command(ctx, root, "rev-parse", "--verify", "--end-of-options", fromRef+"^{commit}")
	if err != nil {
		return nil, nil, fmt.Errorf("resolve commit %q: %w", fromRef, err)
	}
	toOut, err := Command(ctx, root, "rev-parse", "--verify", "--end-of-options", toRef+"^{commit}")
	if err != nil {
		return nil, nil, fmt.Errorf("resolve commit %q: %w", toRef, err)
	}
	fromHash, toHash := strings.TrimSpace(string(fromOut)), strings.TrimSpace(string(toOut))
	numArgs := noTextconvInUntrusted(ctx, "diff", "--numstat", "-z", "-M", "--no-ext-diff", "--no-color")
	numstat, err := Command(ctx, root, append(numArgs, fromHash, toHash, "--")...)
	if err != nil {
		return nil, nil, err
	}
	patchArgs := noTextconvInUntrusted(ctx, "diff", "--no-ext-diff", "--no-color", "-M")
	patch, err := Command(ctx, root, append(patchArgs, fromHash, toHash, "--")...)
	if err != nil {
		return nil, nil, err
	}
	return ParseNumstat(numstat), patch, nil
}

// MultiCommitPatch builds a combined diff for two or more selected commits.
// For two commits, it diffs from older to newer (or reversed when swapped).
// For three or more commits, it aggregates their diffs in chronological order.
func MultiCommitPatch(ctx context.Context, root string, hashes []string, reversed bool) ([]FileStat, []byte, error) {
	if len(hashes) == 0 {
		return nil, nil, nil
	}
	if len(hashes) == 1 {
		details, err := Show(ctx, root, hashes[0])
		if err != nil {
			return nil, nil, err
		}
		patch, err := CommitPatch(ctx, root, hashes[0])
		if err != nil {
			return nil, nil, err
		}
		return details.Files, patch, nil
	}
	if len(hashes) == 2 {
		from, to := hashes[1], hashes[0]
		if reversed {
			from, to = to, from
		}
		return CompareCommits(ctx, root, from, to)
	}
	// When 3+ selected commits form a contiguous chain (newest..oldest), diff
	// directly from oldest's parent to newest for an exact net diff without
	// per-commit duplicate hunks.
	contiguous := true
	for i := 0; i < len(hashes)-1; i++ {
		if Parent(ctx, root, hashes[i]) != hashes[i+1] {
			contiguous = false
			break
		}
	}
	if contiguous {
		base := Parent(ctx, root, hashes[len(hashes)-1])
		numArgs := noTextconvInUntrusted(ctx, "diff", "--numstat", "-z", "-M", "--no-ext-diff", "--no-color")
		numstat, err := Command(ctx, root, append(numArgs, base, hashes[0], "--")...)
		if err != nil {
			return nil, nil, err
		}
		patchArgs := noTextconvInUntrusted(ctx, "diff", "--no-ext-diff", "--no-color", "-M")
		patch, err := Command(ctx, root, append(patchArgs, base, hashes[0], "--")...)
		if err != nil {
			return nil, nil, err
		}
		return ParseNumstat(numstat), patch, nil
	}
	var allFiles []FileStat
	seen := map[string]int{}
	var patchBuf []byte
	for i := len(hashes) - 1; i >= 0; i-- {
		h := hashes[i]
		details, err := Show(ctx, root, h)
		if err != nil {
			return nil, nil, err
		}
		p, err := CommitPatch(ctx, root, h)
		if err != nil {
			return nil, nil, err
		}
		patchBuf = append(patchBuf, p...)
		for _, f := range details.Files {
			if idx, ok := seen[f.Path]; ok {
				if allFiles[idx].Added >= 0 && f.Added >= 0 {
					allFiles[idx].Added += f.Added
					allFiles[idx].Deleted += f.Deleted
				}
			} else {
				seen[f.Path] = len(allFiles)
				allFiles = append(allFiles, f)
			}
		}
	}
	return allFiles, patchBuf, nil
}

// SelectionHistoryEntry holds one commit and its line-range patch from git log -L.
type SelectionHistoryEntry struct {
	Commit Commit
	Patch  string
}

const selectionLogFormat = "--format=%x1e%H%x00%h%x00%P%x00%an%x00%ae%x00%at%x00%D%x00%s%x00%(trailers:key=Co-authored-by,valueonly,separator=%x1f)%x1d"

// LogSelection runs git log -L for 1-based inclusive line range [startLine, endLine]
// of relPath, bounded by limit commits and per-entry patch byte cap.
func LogSelection(ctx context.Context, root, relPath string, startLine, endLine, limit int) ([]SelectionHistoryEntry, error) {
	rel := filepath.ToSlash(strings.TrimSpace(relPath))
	if rel == "" || strings.HasPrefix(rel, "-") || strings.HasPrefix(rel, "/") || slices.Contains(strings.Split(rel, "/"), "..") {
		return nil, fmt.Errorf("invalid path %q", relPath)
	}
	if startLine < 1 || endLine < startLine {
		return nil, fmt.Errorf("invalid line range %d..%d", startLine, endLine)
	}
	if limit <= 0 || limit > 50 {
		limit = 30
	}
	args := []string{"log", fmt.Sprintf("-n%d", limit), "--no-ext-diff", "--no-color", selectionLogFormat}
	args = noTextconvInUntrusted(ctx, args...)
	args = append(args, fmt.Sprintf("-L%d,%d:%s", startLine, endLine, rel))
	out, err := Command(ctx, root, args...)
	if err != nil {
		return nil, err
	}
	const maxPatchBytes = 256 << 10
	records := strings.Split(string(out), "\x1e")
	entries := make([]SelectionHistoryEntry, 0, len(records))
	for _, rec := range records {
		if strings.TrimSpace(rec) == "" {
			continue
		}
		header, patch, ok := strings.Cut(rec, "\x1d")
		if !ok {
			continue
		}
		commits := ParseLog([]byte("\x1e" + header))
		if len(commits) == 0 {
			continue
		}
		patch = strings.TrimLeft(patch, "\r\n")
		if len(patch) > maxPatchBytes {
			patch = patch[:maxPatchBytes]
		}
		entries = append(entries, SelectionHistoryEntry{Commit: commits[0], Patch: patch})
	}
	return entries, nil
}

// LineCounts are the lines added and deleted of each changed file, by
// its path: those staged, and those of the working tree not staged.
// Untracked files have none.
func LineCounts(ctx context.Context, root string) (staged, unstaged map[string]FileStat) {
	read := func(args ...string) map[string]FileStat {
		flags := []string{"diff", "--numstat", "-z", "-M", "--no-color", "--no-ext-diff"}
		flags = noTextconvInUntrusted(ctx, flags...)
		out, _, err := commandSeparateOutput(ctx, root, append(flags, args...)...)
		if err != nil {
			return nil
		}
		m := map[string]FileStat{}
		for _, f := range ParseNumstat(out) {
			m[f.Path] = f
		}
		return m
	}
	var wg sync.WaitGroup
	runConcurrent(&wg, func() {
		staged = read("--cached")
	})
	unstaged = read()
	wg.Wait()
	return staged, unstaged
}
