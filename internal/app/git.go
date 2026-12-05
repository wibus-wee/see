package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"see/locales"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
	"see/internal/workspace"
)

type gitState struct {
	root, branch, message  string
	repositories           []string
	repositoryLabels       map[string]string
	repositoriesLoaded     bool
	repositoryScanLoading  bool
	repositoryScanSeq      uint64
	workingCopies          map[string]*gitWorkingCopy
	metadataWatches        map[string]*gitMetadataWatch
	metadataDirs           map[string]gitMetadataDirs
	workingTreeWatches     map[string]*gitWorkingTreeWatch
	refreshTimers          map[string]*time.Timer
	refreshSeq             uint64
	scopeSeq               uint64
	head                   string // HEAD's commit, so committed versions are read again only when it moves
	refs                   string
	repository             git.RepositoryRefs
	repositoryView         repositoryNavigator
	worktrees              gitWorktrees
	changes                []git.Change
	changesFlat            bool            // list changes flat instead of as a tree
	foldedChanges          map[string]bool // folders folded in the changes tree, keyed by section:root:path
	selected               map[string]bool // multi-selected changes, keyed by staged:path
	selectionAnchor        string
	decor                  map[string]byte
	err                    string
	loading, pending, busy bool
	initializing           bool // the workspace's folder is becoming a repository
	merging                bool
	diffSeq                uint64
	resolvingPath          string
	peek                   *gitPeek
	picker                 branchPicker
	branchDiffMode         branchDiffMode
	branchPanel            *branchDiffView
	branchFingerprint      string
	// changesClosed, stashesClosed, and historyClosed are the navigator's
	// sections folded away; all show by default.
	changesClosed, stashesClosed, historyClosed bool
	// conflictedClosed, stagedClosed, and unstagedClosed fold the changes
	// groups of a repository shown on its own.
	conflictedClosed, stagedClosed, unstagedClosed bool
	split                                          float32 // the changes' share of the Git navigator, as a percentage
	conflictSplit                                  float32
	logSplit                                       float32 // the commits' share of the log's tab, as a percentage
	// upstream is the branch HEAD's tracks, and ahead and behind how
	// far apart they are; remotes are the repository's, origin first.
	upstream      string
	ahead, behind int
	remotes       []string
	web           string // the web page of the repository, or ""
	syncing       string // what talks to the remote now: Fetching, Pulling, Pushing
	autoFetching  bool
	lastFetch     time.Time
	fetchFailures int // background fetches in a row that could not reach a remote
	// offline is what the last network command's outcome proved: one that
	// could not reach its remote, whatever started it. While it holds,
	// auto-fetch stands down; the fetches the user asks for still run,
	// and theirs are the outcomes that lift it.
	offline bool
	// notifiedBehind is the incoming count a background fetch last
	// announced, so the next one tells only when it grew; fetchNotified
	// marks the status read following one.
	notifiedBehind int
	fetchNotified  bool
	// counts are the lines each change adds and deletes, staged and not,
	// read while the Git navigator shows.
	counts [2]map[string]git.FileStat
	// pendingTabs are the Git tabs of the last session, read once the
	// repository is known.
	pendingTabs  []pendingTab
	history      gitHistory
	stashes      []git.Stash
	stashing     bool // the stash message field shows under the commit field
	stashMessage string
}

type gitPeek struct {
	doc             *doc
	group           *group
	line            int
	diff            *editor.DiffState
	scroll          ui.ScrollState
	filtered        *editor.DiffState
	filteredVersion uint64
	filteredHunk    int
}

type gitDiffTab struct {
	state                *editor.DiffState // nil for a commit
	patch                editor.FilePatch
	partial              *gitPartialPatch
	search               *searchEditView
	oldBuffer, newBuffer *editor.Buffer // source buffers for a CLI file comparison
	name                 string
	root                 string
	changeRefreshSeq     uint64
	staged               bool
	cli                  bool        // `see --diff`'s: it compares paths, not repository changes
	rev                  string      // the commit's short hash, for a file of a commit
	commit               *commitView // a commit, which shows in place of a diff
	log                  *gitLogView // the log, which shows in place of a diff
	review               *pullRequestReview
	branch               *branchDiffView
	localHistory         *localHistoryView
	conflict             *gitConflictView
	revision             *revisionView
	// What the tab shows, to read it again in the next session: the
	// commit's full hash, a renamed file's old path, and whether the
	// change is of a file git does not track.
	hash      string
	oldPath   string
	untracked bool
	pending   bool // restored, and waiting to be read
	change    bool // compares a repository's working tree or index
	// lineSel is the last line range selected on the diff, in the
	// diff's own line numbers; lineFile is the file it is of when the
	// tab shows more than one, as a branch comparison's, "" otherwise.
	lineSel   editor.DiffLineRange
	lineSelOn bool
	lineFile  string
}

// label tells what a diff compares: the commit, the index or the
// working tree.
func (v *gitDiffTab) label() string {
	switch {
	case v.conflict != nil:
		return gitConflictText("gitConflictTab")
	case v.localHistory != nil:
		return localHistoryText("localHistoryTab")
	case v.cli:
		return locales.MsgDiffTab()
	case v.rev != "":
		return v.rev
	case v.staged:
		return locales.MsgStaged()
	}
	return locales.GitWorkingTree()
}

// page reports whether the tab shows a commit or the log, not a file's
// diff.
func (v *gitDiffTab) page() bool {
	return v.commit != nil || v.log != nil || v.branch != nil || v.search != nil || v.review != nil
}

// diffStates are the diffs the tab shows: its own, or the log's of the
// commit chosen.
func (v *gitDiffTab) diffStates() []*editor.DiffState {
	switch {
	case v.state != nil:
		return []*editor.DiffState{v.state}
	case v.commit != nil:
		var out []*editor.DiffState
		for _, f := range v.commit.files {
			if f.diff != nil {
				out = append(out, f.diff)
			}
		}
		return out
	case v.log != nil && v.log.detail != nil:
		var out []*editor.DiffState
		for _, f := range v.log.detail.files {
			if f.diff != nil {
				out = append(out, f.diff)
			}
		}
		return out
	case v.branch != nil:
		var out []*editor.DiffState
		for _, f := range v.branch.files {
			if f.diff != nil {
				out = append(out, f.diff)
			}
		}
		return out
	}
	return nil
}

func (a *App) newGitDiffTab(p editor.FilePatch, name string, staged bool) *gitDiffTab {
	d := &editor.DiffState{Theme: a.edTheme}
	a.setDiffPatch(d, p, true)
	a.applyDiffPrefs(d)
	d.GoToHunk(0)
	return &gitDiffTab{state: d, patch: p, name: name, staged: staged}
}

// setPatch shows p in d. A patch holding both of the files whole, as
// the ones made with --unified=max are, becomes a diff of them whose
// unchanged stretches collapse; any other is shown hunk by hunk.
func setPatch(d *editor.DiffState, p editor.FilePatch) {
	if old, nw, ok := patchFiles(p); ok && d.SetPatchFiles(p, old, nw) == nil {
		setPatchLanguage(d, p)
		return
	}
	d.SetPatch(p)
	setPatchLanguage(d, p)
}

func setPatchLanguage(d *editor.DiffState, p editor.FilePatch) {
	if d.New == nil {
		return
	}
	name := p.NewName
	if name == "" {
		name = p.OldName
	}
	if language := languageFor(name, d.New.Snapshot().Line(0)); language != nil {
		if d.Old != nil {
			d.Old.SetLanguage(language)
		}
		d.New.SetLanguage(language)
	}
}

// patchFiles rebuilds the texts of a patch holding one hunk starting
// at the files' first line — the shape a --unified=max diff has, and
// the only one that proves it leaves nothing out.
func patchFiles(p editor.FilePatch) (old, new string, ok bool) {
	if len(p.Hunks) != 1 || p.Binary {
		return "", "", false
	}
	h := p.Hunks[0]
	if h.OldStart > 1 || h.NewStart > 1 {
		return "", "", false
	}
	var oldB, newB strings.Builder
	oldLine, newLine := 0, 0
	prev := byte(0)
	oldEOL, newEOL := true, true
	for _, l := range h.Lines {
		if l != "" && l[0] == '\\' {
			oldEOL = oldEOL && prev != '-' && prev != ' '
			newEOL = newEOL && prev != '+' && prev != ' '
			continue
		}
		if l == "" {
			continue
		}
		prev = l[0]
		text := strings.TrimSuffix(l[1:], "\r")
		if l[0] != '+' {
			if oldLine > 0 {
				oldB.WriteByte('\n')
			}
			oldB.WriteString(text)
			oldLine++
		}
		if l[0] != '-' {
			if newLine > 0 {
				newB.WriteByte('\n')
			}
			newB.WriteString(text)
			newLine++
		}
	}
	if oldEOL && oldLine > 0 {
		oldB.WriteByte('\n')
	}
	if newEOL && newLine > 0 {
		newB.WriteByte('\n')
	}
	return oldB.String(), newB.String(), true
}

func (a *App) startGit() {
	if watchFiles == nil {
		return
	}
	if a.gitRepositorySelectionEnabled() {
		a.scanGitRepositories()
	} else {
		a.refreshGit()
	}
	a.startGitAutoFetch()
}

// startGitAutoFetch keeps the remote check itself periodic. Repository
// status is event-driven; this timer exists only because a remote can
// change without any local filesystem event.
func (a *App) startGitAutoFetch() {
	ctx, gen := a.wsCtx, a.gen
	go func() {
		t := time.NewTicker(gitFetchInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				a.post.Post(func() {
					if a.gen == gen {
						a.maybeFetchGit(time.Now())
					}
				})
			}
		}
	}()
}

// refreshGitForUser is what opening the Git panel or asking for a full
// refresh reads: repository membership again where discovery is on, then
// the status of what it finds.
func (a *App) refreshGitForUser() {
	if a.gitRepositorySelectionEnabled() {
		a.scanGitRepositories()
		return
	}
	a.refreshGit()
}

func (a *App) refreshGit() {
	if a.root == "" || a.wsCtx == nil {
		return
	}
	a.refreshGitWorkingCopies()
	a.refreshSelectedGit()
}

// refreshGitRepositoryCheckouts reads the selected repository and the
// worktrees sharing its refs, not unrelated repositories discovery shows
// beside it.
func (a *App) refreshGitRepositoryCheckouts() {
	a.refreshSelectedGit()
	for _, worktree := range a.git.worktrees.list {
		if !worktree.Bare && !worktree.Prunable && !sameDirectory(worktree.Path, a.git.root) {
			a.refreshGitWorkingCopy(worktree.Path)
		}
	}
}

func (a *App) refreshSelectedGit() {
	if a.root == "" || a.wsCtx == nil {
		return
	}
	root := a.root
	if a.gitRepositorySelectionEnabled() {
		if !a.git.repositoriesLoaded {
			a.scanGitRepositories()
			return
		}
		root = a.git.root
		if root == "" {
			return
		}
	}
	a.cancelScheduledGitRefresh(root)
	if a.git.loading || a.git.busy && !a.git.autoFetching {
		a.git.pending = true
		return
	}
	a.git.loading = true
	a.git.refreshSeq++
	ctx, gen, seq := a.wsCtx, a.gen, a.git.refreshSeq
	counting := a.navigator == navGit && !a.sidebarOff
	go func() {
		// One status --porcelain=v2 --branch names HEAD, the branch and
		// what it tracks as well as the changes; for-each-ref and remote
		// -v are the only other calls, plus the diffs the counts ask for.
		s, err := git.Sync(ctx, root, counting)
		branchFingerprint := gitBranchFingerprint(ctx, s.Root, s.Head, s.Refs, s.Changes)
		var stashes []git.Stash
		if s.Root != "" {
			stashes, _ = git.Stashes(ctx, s.Root)
		}
		a.post.Post(func() {
			if a.gen != gen || a.git.refreshSeq != seq {
				return
			}
			a.git.loading = false
			if a.git.root != s.Root || a.git.branch != s.Branch || a.git.head != s.Head || a.git.upstream != s.Upstream || s.RefsErr == nil && a.git.refs != s.Refs {
				a.git.history.stale = true
			}
			if s.RefsErr == nil {
				a.git.refs = s.Refs
				a.git.repository = s.Repository
			}
			if a.git.root != s.Root {
				// The selected repository changed under the group list:
				// its checkouts are read again with it.
				a.resetGitWorktrees()
			}
			a.git.root, a.git.branch, a.git.changes, a.git.head = s.Root, s.Branch, s.Changes, s.Head
			a.git.merging = s.Merging
			a.noteGitDirs(s.Root, s)
			a.updateGitWorkingCopy(s.Root, s, err, counting)
			a.git.branchFingerprint = branchFingerprint
			a.git.stashes = stashes
			if len(s.Changes) == 0 {
				a.endStash()
			}
			a.git.pruneSelection()
			a.git.upstream, a.git.ahead, a.git.behind = s.Upstream, s.Ahead, s.Behind
			if s.Behind < a.git.notifiedBehind {
				a.git.notifiedBehind = s.Behind
			}
			if a.git.fetchNotified {
				a.git.fetchNotified = false
				a.notifyIncoming(s.Behind)
			}
			if counting || len(s.Changes) == 0 {
				a.git.counts = [2]map[string]git.FileStat{s.Staged, s.Unstaged}
			}
			if err == nil {
				a.git.web, a.git.remotes = s.Web, s.Remotes
			}
			a.git.decor = git.Decorations(s.Root, s.Changes)
			for _, d := range a.docs {
				if d.buf != nil {
					a.loadGitBase(d)
					a.syncBlame(d)
				}
			}
			a.git.err = ""
			if err != nil {
				a.git.err = err.Error()
			}
			if len(a.git.pendingTabs) > 0 {
				a.loadPendingTabs(err == nil)
			}
			if a.git.pending {
				a.git.pending = false
				a.refreshSelectedGit()
			}
			a.maybeFetchGit(time.Now())
			a.refreshBranchDiffs()
		})
	}()
}

func (a *App) refreshGitDiscovery() {
	a.git.repositoryScanSeq++
	a.git.repositoryScanLoading = false
	a.git.scopeSeq++
	a.git.refreshSeq++
	a.git.loading, a.git.pending, a.git.busy = false, false, false
	a.git.autoFetching, a.git.syncing, a.git.stashing = false, "", false
	a.git.resolvingPath = ""
	if a.gitRepositorySelectionEnabled() {
		a.git.repositoriesLoaded = false
		a.git.repositoryLabels = nil
		a.git.err = ""
		a.scanGitRepositories()
		return
	}
	a.git.repositories = nil
	a.git.repositoryLabels = nil
	a.git.repositoriesLoaded = false
	a.git.workingCopies = nil
	a.selectGitRepository("")
	a.refreshGit()
}

type repositoryWorkspaceRoot struct {
	path, realPath, label string
}

func repositoryLabelsForWorkspace(repositories []string, roots []repositoryWorkspaceRoot) map[string]string {
	labels := make(map[string]string, len(repositories))
	for _, repository := range repositories {
		label := filepath.Base(repository)
		longest := -1
		for _, root := range roots {
			for _, prefix := range []string{root.path, root.realPath} {
				if prefix == "" {
					continue
				}
				relative, err := filepath.Rel(prefix, repository)
				if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) || len(prefix) <= longest {
					continue
				}
				switch {
				case relative == ".":
					label = root.label
				case len(roots) > 1:
					label = filepath.ToSlash(filepath.Join(root.label, relative))
				default:
					label = filepath.ToSlash(relative)
				}
				longest = len(prefix)
			}
		}
		labels[repository] = label
	}
	return labels
}

func (a *App) scanGitRepositories() {
	if !a.gitRepositorySelectionEnabled() || a.root == "" || a.wsCtx == nil || a.git.repositoryScanLoading {
		return
	}
	a.git.repositoryScanSeq++
	a.git.repositoryScanLoading = true
	seq, gen, scopeSeq, ctx, workspaceRoot := a.git.repositoryScanSeq, a.gen, a.git.scopeSeq, a.wsCtx, a.realRoot
	roots := a.workspaceFolderPaths()
	workspaceRoots := make([]repositoryWorkspaceRoot, 0, len(a.workspaceFolders))
	for _, folder := range a.workspaceFolders {
		workspaceRoots = append(workspaceRoots, repositoryWorkspaceRoot{path: folder.Path, label: a.workspaceFolderLabel(folder.Path)})
	}
	autoDiscover := a.cfg.GitAutoDiscover
	go func() {
		for i := range workspaceRoots {
			workspaceRoots[i].realPath = workspaceRoots[i].path
			if resolved, err := filepath.EvalSymlinks(workspaceRoots[i].path); err == nil {
				workspaceRoots[i].realPath = resolved
			}
		}
		var repositories []string
		var err error
		if len(roots) > 1 {
			seen := map[string]bool{}
			for _, folderRoot := range roots {
				if autoDiscover {
					found, discoverErr := git.DiscoverRepositories(ctx, folderRoot)
					if discoverErr != nil {
						if ctx.Err() != nil {
							err = ctx.Err()
							break
						}
						continue
					}
					for _, root := range found {
						if !seen[root] {
							seen[root] = true
							repositories = append(repositories, root)
						}
					}
				} else {
					s, syncErr := git.Sync(ctx, folderRoot, false)
					if syncErr != nil {
						if ctx.Err() != nil {
							err = ctx.Err()
							break
						}
						continue
					}
					if s.Root != "" && !seen[s.Root] {
						seen[s.Root] = true
						repositories = append(repositories, s.Root)
					}
				}
			}
			slices.Sort(repositories)
		} else {
			repositories, err = git.DiscoverRepositories(ctx, workspaceRoot)
		}
		labels := repositoryLabelsForWorkspace(repositories, workspaceRoots)
		a.post.Post(func() {
			if a.gen != gen || a.git.repositoryScanSeq != seq || a.git.scopeSeq != scopeSeq || !a.gitRepositorySelectionEnabled() {
				return
			}
			a.git.repositoryScanLoading = false
			a.git.repositoriesLoaded = true
			if err != nil {
				a.git.repositories = nil
				a.git.repositoryLabels = nil
				a.git.err = err.Error()
				a.reconcileGitWorkingCopies()
				return
			}
			a.git.repositories = repositories
			a.git.repositoryLabels = labels
			a.reconcileGitWorkingCopies()
			a.git.err = ""
			selected := a.git.root
			if !slices.Contains(repositories, selected) {
				selected = gitRepositoryContaining(workspaceRoot, repositories)
			}
			if selected != a.git.root {
				a.selectGitRepository(selected)
			} else {
				a.refreshGit()
			}
		})
	}()
}

func gitRepositoryContaining(path string, repositories []string) string {
	for _, root := range repositories {
		rel, err := filepath.Rel(root, path)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return root
		}
	}
	return ""
}

func gitBranchFingerprint(ctx context.Context, root, head, refs string, changes []git.Change) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\x00%s\x00%s", root, head, refs)
	if root == "" {
		return b.String()
	}
	appendStat := func(path string) {
		if st, err := os.Stat(path); err == nil {
			fmt.Fprintf(&b, "\x00%s:%d:%d", path, st.Size(), st.ModTime().UnixNano())
		} else {
			fmt.Fprintf(&b, "\x00%s:missing", path)
		}
	}
	index, err := git.Command(ctx, root, "rev-parse", "--git-path", "index")
	if err != nil {
		b.WriteString("\x00index:error")
	} else {
		indexPath := strings.TrimSpace(string(index))
		if !filepath.IsAbs(indexPath) {
			indexPath = filepath.Join(root, indexPath)
		}
		appendStat(indexPath)
	}
	for _, ch := range changes {
		fmt.Fprintf(&b, "\x00%c%c:%s:%s", ch.Index, ch.Work, ch.Path, ch.OldPath)
		for _, name := range []string{ch.Path, ch.OldPath} {
			if name != "" {
				appendStat(filepath.Join(root, filepath.FromSlash(name)))
			}
		}
	}
	return b.String()
}

func (a *App) clearGitBase(d *doc) {
	d.gitBaseSeq++
	d.gitBaseKey = ""
	d.gitBase, d.gitChanges = nil, nil
	for _, g := range a.groups() {
		if st := g.eds[d.path]; st != nil {
			st.DiffBase = nil
		}
	}
	if a.git.peek != nil && a.git.peek.doc == d {
		a.git.peek = nil
	}
}

// loadGitBase reads the committed version off the UI thread. A tracked file
// added to the index has an empty committed version. It is read again only
// when the repository, HEAD, the file's path or its status changed: git's
// status refreshes every few seconds, and reading every open file's
// committed version each time spawned two git processes a file.
func (a *App) loadGitBase(d *doc) {
	if key := a.gitBaseKey(d); key != "" && key == d.gitBaseKey {
		return
	}
	a.clearGitBase(d)
	seq, gen, scopeSeq, root, ctx, path := d.gitBaseSeq, a.gen, a.git.scopeSeq, a.git.root, a.wsCtx, d.path
	if root == "" || ctx == nil || d.untitled {
		return
	}
	key := a.gitBaseKey(d)
	gitPath := path
	if !workspace.Within(root, gitPath) && a.realRoot != "" && workspace.Within(a.root, path) {
		if sub, err := filepath.Rel(a.root, path); err == nil {
			gitPath = filepath.Join(a.realRoot, sub)
		}
	}
	if !workspace.Within(root, gitPath) {
		return
	}
	rel, err := filepath.Rel(root, gitPath)
	if err != nil {
		return
	}
	d.gitBaseKey = key
	go func() {
		_, trackedErr := git.Command(ctx, root, "ls-files", "--error-unmatch", "--", rel)
		var base []byte
		if trackedErr == nil {
			base, err = git.Command(ctx, root, "show", "HEAD:"+filepath.ToSlash(rel))
		}
		// A file newly added to the index has no committed contents.
		if err != nil {
			base = nil
		}
		valid := trackedErr == nil && len(base) <= 4<<20 && utf8.Valid(base) && !strings.ContainsRune(string(base), 0)
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq || a.docs[path] != d || d.gitBaseSeq != seq {
				return
			}
			if trackedErr != nil || err != nil {
				// Untracked, newly added or a failed read: ask again on
				// the next refresh rather than trusting it.
				d.gitBaseKey = ""
			}
			if valid && d.gitBase != nil && d.gitBase.String() == string(base) || !valid && d.gitBase == nil {
				return
			}
			d.gitBase = nil
			d.gitChanges = nil
			if valid {
				d.gitBase = editor.NewBuffer(string(base))
				d.gitChanges = &editor.DiffState{Old: d.gitBase, New: d.buf}
			}
			for _, g := range a.groups() {
				if st := g.eds[path]; st != nil {
					st.DiffBase = d.gitBase
				}
			}
			if a.git.peek != nil && a.git.peek.doc == d {
				a.git.peek = nil
			}
		})
	}()
}

// gitBaseKey names what d's committed version depends on, or "" when it
// cannot be told.
func (a *App) gitBaseKey(d *doc) string {
	root := a.git.root
	if root == "" || a.git.head == "" || d.untitled {
		return ""
	}
	rel, ok := a.gitRelPath(d.path)
	if !ok {
		return ""
	}
	status := "  "
	for _, ch := range a.git.changes {
		if ch.Path == rel || ch.OldPath == rel {
			status = string([]byte{ch.Index, ch.Work})
			break
		}
	}
	return root + "\x00" + a.git.head + "\x00" + rel + "\x00" + status
}

func (a *App) showGitPeek(g *group, d *doc, st *editor.State, line int) {
	if st.DiffBase != nil {
		diff := &editor.DiffState{Old: st.DiffBase, New: d.buf, Layout: editor.DiffUnified, Theme: a.edTheme, FitContent: true}
		a.applyDiffPrefs(diff)
		if i := gitHunkAt(diff, line); i >= 0 {
			a.choices = nil
			a.peek = nil
			diff.GoToHunk(i)
			a.git.peek = &gitPeek{doc: d, group: g, line: line, diff: diff}
			a.git.peek.scroll.Y = diffHunkOffset(st, diff, i)
			return
		}
	}
	a.git.peek = nil
	start := d.buf.Offset(editor.Pos{Line: line})
	end := d.buf.Len()
	if line+1 < d.buf.LineCount() {
		end = d.buf.Offset(editor.Pos{Line: line + 1})
	}
	st.Select(start, end)
}

func gitHunkAtLine(diff *editor.DiffState, line int) int {
	for i, h := range diff.Hunks() {
		if line >= h.NewStart && line < max(h.NewEnd, h.NewStart+1) || h.NewStart >= diff.New.LineCount() && line == diff.New.LineCount()-1 {
			return i
		}
	}
	return -1
}

func (a *App) gitStatusColor(status byte) ui.Color {
	if a.edTheme == nil {
		return a.colors().Muted
	}
	switch status {
	case 'U', 'A':
		return a.edTheme.Added
	case 'D', '!':
		return a.edTheme.Deleted
	default:
		return a.edTheme.Modified
	}
}

func (a *App) gitAction(args ...string) {
	if a.git.busy || a.git.root == "" {
		return
	}
	a.git.busy = true
	ctx, root, gen, scopeSeq := a.wsCtx, a.git.root, a.gen, a.git.scopeSeq
	go func() {
		_, err := git.Command(ctx, root, args...)
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq {
				return
			}
			a.git.busy = false
			if err != nil {
				a.fail(locales.MsgGit() + err.Error())
			} else {
				a.git.diffSeq++
				if args[0] == "commit" {
					a.git.message = ""
					a.flash(locales.MsgCommittedStagedChanges())
				}
			}
			a.refreshGit()
		})
	}()
}

// gitFilePath joins the path git reports of a change into its root,
// false when the report is malformed. Git never reports a path out of
// its tree, but discarding a change writes or trashes what this joins,
// so the join is validated rather than trusted.
func gitFilePath(root, rel string) (string, bool) {
	if !workspace.ValidRel(rel) {
		return "", false
	}
	p, err := workspace.JoinRel(root, rel)
	return p, err == nil
}

func (a *App) openGitFile(ch git.Change) {
	a.openGitFileIn(a.git.root, ch)
}

func (a *App) openGitFileIn(root string, ch git.Change) {
	path, ok := gitFilePath(root, ch.Path)
	if !ok {
		return
	}
	a.term.maximized = false
	if root == a.git.root {
		a.git.diffSeq++
	}
	a.userOpen(path)
}

func (a *App) discardGitChange(ch git.Change) {
	if a.git.busy || a.git.root == "" || a.deleteConfirm != nil {
		return
	}
	joined, ok := gitFilePath(a.git.root, ch.Path)
	if !ok {
		return
	}
	path := workspace.DocPath(a.root, a.realRoot, joined)
	if d := a.docs[path]; d != nil && d.buf != nil && d.buf.Modified() {
		a.fail(locales.MsgSaveOrCloseTheFileSUnsavedEdits())
		return
	}
	message := locales.DiscardFileQuestion(ch.Path)
	if ch.Index == '?' {
		message = locales.TrashUntrackedQuestion(ch.Path)
	}
	q := &confirmation{message: message}
	q.actions = []action{
		{locales.DiscardChanges(), func() {
			if a.deleteConfirm != q || a.git.busy {
				return
			}
			a.deleteConfirm = nil
			if d := a.docs[path]; d != nil && d.buf != nil && d.buf.Modified() {
				a.fail(locales.MsgSaveOrCloseTheFileSUnsavedEdits())
				return
			}
			a.git.busy = true
			ctx, root, gen, scopeSeq, trash := a.wsCtx, a.git.root, a.gen, a.git.scopeSeq, a.host.TrashItem
			go func() {
				var err error
				if ch.Index == '?' {
					err = trash(path)
				} else {
					_, err = git.Command(ctx, root, "restore", "--worktree", "--", ch.Path)
				}
				a.post.Post(func() {
					if a.gen != gen || a.git.scopeSeq != scopeSeq {
						return
					}
					a.git.busy = false
					if err != nil {
						a.fail(locales.MsgCouldNotDiscardGitChanges() + err.Error())
					} else {
						a.git.diffSeq++
						if ch.Index == '?' {
							a.removed(path)
						} else if d := a.docs[path]; d != nil {
							a.reloadDoc(d)
						}
						a.refreshDir(filepath.Dir(path))
						a.quick.files, a.quick.err = nil, nil
						a.filter.forQuery = ""
					}
					a.refreshGit()
				})
			}()
		}},
		{locales.Cancel(), func() {
			if a.deleteConfirm == q {
				a.deleteConfirm = nil
			}
		}},
	}
	a.deleteConfirm = q
}

func (a *App) discardGitChanges(chs []git.Change) {
	if a.git.busy || a.git.root == "" || a.deleteConfirm != nil {
		return
	}
	for _, ch := range chs {
		joined, ok := gitFilePath(a.git.root, ch.Path)
		if !ok {
			continue
		}
		path := workspace.DocPath(a.root, a.realRoot, joined)
		if d := a.docs[path]; d != nil && d.buf != nil && d.buf.Modified() {
			a.fail(locales.MsgSaveOrCloseTheFileSUnsavedEdits())
			return
		}
	}
	message := locales.DiscardFilesQuestion(len(chs))
	q := &confirmation{message: message}
	q.actions = []action{
		{locales.DiscardChanges(), func() {
			if a.deleteConfirm != q || a.git.busy {
				return
			}
			a.deleteConfirm = nil
			a.git.busy = true
			ctx, root, gen, scopeSeq, trash := a.wsCtx, a.git.root, a.gen, a.git.scopeSeq, a.host.TrashItem
			go func() {
				var firstErr error
				for _, ch := range chs {
					joined, ok := gitFilePath(root, ch.Path)
					if !ok {
						continue
					}
					path := workspace.DocPath(a.root, a.realRoot, joined)
					var err error
					if ch.Index == '?' {
						err = trash(path)
					} else {
						_, err = git.Command(ctx, root, "restore", "--worktree", "--", ch.Path)
					}
					if err != nil && firstErr == nil {
						firstErr = err
					}
					a.post.Post(func() {
						if ch.Index == '?' {
							if err == nil {
								a.removed(path)
							}
						} else if d := a.docs[path]; d != nil && err == nil {
							a.reloadDoc(d)
						}
						if err == nil {
							a.refreshDir(filepath.Dir(path))
						}
					})
				}
				a.post.Post(func() {
					if a.gen != gen || a.git.scopeSeq != scopeSeq {
						return
					}
					a.git.busy = false
					if firstErr != nil {
						a.fail(locales.MsgCouldNotDiscardGitChanges() + firstErr.Error())
					} else {
						a.git.diffSeq++
						a.quick.files, a.quick.err = nil, nil
						a.filter.forQuery = ""
					}
					a.refreshGit()
				})
			}()
		}},
		{locales.Cancel(), func() {
			if a.deleteConfirm == q {
				a.deleteConfirm = nil
			}
		}},
	}
	a.deleteConfirm = q
}

func gitChangeKey(staged bool, path string) string {
	return fmt.Sprintf("%t\x00%s", staged, path)
}

func (g *gitState) changeKeys() []string {
	var keys []string
	for _, staged := range []bool{true, false} {
		for _, ch := range g.changes {
			if gitChangeInSection(ch, staged) {
				keys = append(keys, gitChangeKey(staged, ch.Path))
			}
		}
	}
	return keys
}

func gitChangeInSection(ch git.Change, staged bool) bool {
	if ch.Conflicted() {
		return false
	}
	if staged {
		return ch.Index != ' ' && ch.Index != '?'
	}
	return ch.Work != ' ' || ch.Index == '?'
}

func (g *gitState) pruneSelection() {
	valid := make(map[string]bool)
	for _, key := range g.changeKeys() {
		valid[key] = true
	}
	for key := range g.selected {
		if !valid[key] {
			delete(g.selected, key)
		}
	}
	if !valid[g.selectionAnchor] {
		g.selectionAnchor = ""
	}
}

func (g *gitState) selectChange(key string, mods ui.Modifiers) {
	if mods&ui.Shift != 0 && g.selectionAnchor != "" {
		keys := g.changeKeys()
		start, end := -1, -1
		for i, item := range keys {
			if item == g.selectionAnchor {
				start = i
			}
			if item == key {
				end = i
			}
		}
		if start >= 0 && end >= 0 {
			if mods&(ui.Cmd|ui.Ctrl) == 0 {
				g.selected = make(map[string]bool)
			}
			if g.selected == nil {
				g.selected = make(map[string]bool)
			}
			if start > end {
				start, end = end, start
			}
			for _, item := range keys[start : end+1] {
				g.selected[item] = true
			}
			return
		}
	}
	if mods&(ui.Cmd|ui.Ctrl) == 0 {
		g.selected = make(map[string]bool)
	}
	if g.selected == nil {
		g.selected = make(map[string]bool)
	}
	if mods&(ui.Cmd|ui.Ctrl) != 0 && g.selected[key] {
		delete(g.selected, key)
	} else {
		g.selected[key] = true
	}
	g.selectionAnchor = key
}

func (a *App) stageGitChanges(staged bool, changes []git.Change) {
	var paths []string
	for _, ch := range changes {
		if ch.Conflicted() {
			continue
		}
		paths = append(paths, ch.Path)
		if ch.OldPath != "" {
			paths = append(paths, ch.OldPath)
		}
	}
	if len(paths) == 0 {
		return
	}
	if staged {
		a.gitAction(append([]string{"reset", "-q", "--"}, paths...)...)
	} else {
		a.gitAction(append([]string{"add", "--"}, paths...)...)
	}
}

// gitChangesInSection are the changes of a staged or unstaged section.
func gitChangesInSection(changes []git.Change, staged bool) []git.Change {
	var out []git.Change
	for _, ch := range changes {
		if gitChangeInSection(ch, staged) {
			out = append(out, ch)
		}
	}
	return out
}

func (a *App) stageAllGitChanges(staged bool) {
	a.stageGitChanges(staged, gitChangesInSection(a.git.changes, staged))
}

func (a *App) showGitDiff(ch git.Change, staged bool) {
	a.showGitDiffIn(ch, staged, a.focus, sideNone, len(a.focus.order))
}

func (a *App) showGitDiffIn(ch git.Change, staged bool, target *group, placement side, at int) {
	a.showGitDiffInRepository(a.git.root, ch, staged, target, placement, at, nil)
}

func (a *App) showGitWorkingCopyDiff(root string, ch git.Change, staged bool, target *group, placement side, at int, workingCopy *gitWorkingCopy) {
	a.showGitDiffInRepository(root, ch, staged, target, placement, at, workingCopy)
}

func (a *App) gitDiffRoot(v *gitDiffTab) string {
	if v.root != "" {
		return v.root
	}
	return a.git.root
}

func (a *App) showGitDiffInRepository(root string, ch git.Change, staged bool, target *group, placement side, at int, workingCopy *gitWorkingCopy) {
	if root == "" {
		return
	}
	a.term.maximized = false
	a.git.peek = nil
	if ch.Conflicted() {
		a.openGitConflictInRepository(root, ch, target, placement, at)
		return
	}
	var seq uint64
	if workingCopy != nil {
		workingCopy.diffSeq++
		seq = workingCopy.diffSeq
	} else {
		a.git.diffSeq++
		seq = a.git.diffSeq
	}
	gen, ctx := a.gen, a.wsCtx
	go func() {
		view, err := readGitChangeView(ctx, root, ch, staged)
		a.post.Post(func() {
			if a.gen != gen || a.layout.find(target) == nil {
				return
			}
			if workingCopy != nil {
				if a.workingCopyAt(root) != workingCopy || workingCopy.diffSeq != seq {
					return
				}
			} else if a.git.diffSeq != seq || a.git.root != root {
				return
			}
			if err != nil {
				a.fail(locales.MsgGitDiff() + err.Error())
				return
			}
			if view.file.OldName == "" && view.file.NewName == "" {
				a.fail(locales.MsgNoTextDiffAvailableFor() + ch.Path)
				return
			}
			v := &gitDiffTab{name: ch.Path, root: root, staged: staged, change: true}
			a.setGitChangeView(v, view, 0)
			key := a.gitChangeTabKey(root, ch, staged)
			if placement != sideNone {
				target = a.splitBeside(target, placement)
				at = 0
			}
			if target.diffs == nil {
				target.diffs = map[string]*gitDiffTab{}
			}
			target.diffs[key] = v
			target.addTab(key, at)
			a.activateIn(target, key)
			a.recordWakaTime(a.tabFile(target, key), true, false)
		})
	}()
}

func (a *App) gitNavigator(c *ui.Context) {
	if a.git.root == "" && !a.gitRepositorySelectionEnabled() {
		msg := locales.GitLookingForRepository()
		if a.git.err != "" {
			msg = locales.GitNoRepositoryFound()
		}
		a.gitNavigatorEmpty(c, msg)
		return
	}
	// The checkouts decide whether Changes groups them; they are read
	// here too, off the UI thread, so a repository with worktrees shows
	// them without the Repositories section being opened first.
	if a.git.root != "" {
		a.syncGitWorktrees()
	}
	if a.showsRepositoryChanges() {
		a.gitWorkingCopiesNavigator(c)
		return
	}
	history := func() {
		a.gitHistoryHeader(c)
		if !a.git.historyClosed {
			a.historyNavigator(c)
		}
	}
	repositories := func() { a.gitRepositoriesSection(c) }
	if a.git.root == "" {
		msg := locales.GitLookingForRepository()
		switch {
		case a.git.err != "":
			msg = locales.GitNoRepositoryFound()
		case a.gitRepositorySelectionEnabled() && a.git.repositoriesLoaded && len(a.git.repositories) == 0:
			msg = locales.GitNoRepositoriesFound()
		case a.gitRepositorySelectionEnabled() && len(a.git.repositories) > 0:
			msg = locales.GitSelectRepositoryToSeeChanges()
		}
		changes := func() {
			ui.Column(c).Grow(1).FillWidth().Children(func() {
				a.gitChangesHeader(c)
				a.gitNavigatorEmpty(c, msg)
			})
		}
		a.layoutGitSections(c, &a.git.split, changes, history, repositories)
		return
	}
	staged, unstaged, conflicts := 0, 0, 0
	for _, ch := range a.git.changes {
		if ch.Conflicted() {
			conflicts++
		}
		if gitChangeInSection(ch, true) {
			staged++
		}
		if gitChangeInSection(ch, false) {
			unstaged++
		}
	}
	changes := func() {
		ui.Column(c).Grow(1).FillWidth().Children(func() {
			a.gitChangesHeader(c)
			ui.Scroll(c.Key("git-changes-tree")).Grow(1).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Children(func() {
					if !a.git.changesClosed {
						if a.git.stashing {
							a.stashBar(c, 0)
						}
						if a.git.branchDiffMode == compareBaseMode {
							if conflicts > 0 {
								label := fmt.Sprintf("%s (%d)", gitConflictText("gitConflictedFiles"), conflicts)
								ui.Row(c).FillWidth().Height(gitSidebarGroupHeaderHeight).Padding(0, sidebarInset+gitSidebarTreeIndent).Children(func() {
									ui.Button(c, label).FontSize(gitSidebarGroupLabelSize).MinWidth(0).Shrink(1).
										OnClick(func() { a.git.branchDiffMode = uncommittedMode })
								})
							}
							a.branchDiffNavigator(c)
						} else {
							if len(a.git.changes) == 0 {
								ui.Text(c, locales.MsgNoChanges()).FontSize(gitSidebarRowLabelSize).TextColor(colors(c).Muted).
									Padding(gitSidebarEmptyInset, gitSidebarTextInset).SingleLine().Ellipsis("…").MinWidth(0)
							}
							if conflicts > 0 {
								a.gitSection(c, "git-section:conflicted", gitConflictText("gitConflictedFiles"), conflicts, &a.git.conflictedClosed, 1, nil)
								if !a.git.conflictedClosed {
									a.gitChangeRows(c, a.git.root, nil, a.git.changes, gitChangeTreeSection{conflicted: true}, gitChangesInset)
								}
							}
							if staged > 0 {
								a.gitSection(c, "git-section:staged", locales.MsgStagedChanges(), staged, &a.git.stagedClosed, 1, func() {
									a.gitSectionActions(c, a.git.root, nil, a.git.changes, true, a.git.busy)
								})
							}
							if !a.git.stagedClosed {
								a.gitRows(c, true)
							}
							if unstaged > 0 {
								a.gitSection(c, "git-section:unstaged", locales.MsgUnstagedChanges(), unstaged, &a.git.unstagedClosed, 1, func() {
									a.gitSectionActions(c, a.git.root, nil, a.git.changes, false, a.git.busy)
								})
							}
							if !a.git.unstagedClosed {
								a.gitRows(c, false)
							}
						}
					}
					a.stashRows(c, 1)
				})
			})
			if !a.git.changesClosed && a.git.branchDiffMode == uncommittedMode &&
				(staged > 0 || a.git.message != "" || a.git.merging || conflicts > 0) {
				a.commitBar(c, staged, conflicts > 0)
			}
		})
	}
	if conflicts == 0 {
		a.git.conflictSplit = 0
	}
	split := &a.git.split
	if conflicts > 0 {
		if a.git.conflictSplit <= 0 {
			a.git.conflictSplit = max(a.git.split, 62)
		}
		split = &a.git.conflictSplit
	}
	a.layoutGitSections(c, split, changes, history, repositories)
}

// layoutGitSections stacks Changes, History and Repositories as folds:
// the open one shares the navigator's height with Changes, and the
// closed ones keep their heads at the foot of the section above. The
// repository tree takes the place of History while it is open, so the
// two long lists never squeeze each other into a strip.
func (a *App) layoutGitSections(c *ui.Context, split *float32, changes, history, repositories func()) {
	v := &a.git.repositoryView
	if v.open {
		a.git.historyClosed = true
	}
	pane := func(draw func()) {
		ui.Column(c).Fill().Children(draw)
	}
	if !a.git.historyClosed && *split <= 0 {
		*split = 40
	}
	switch {
	case !a.git.historyClosed:
		ui.SplitVerticalPercent(c, split,
			func() { pane(changes) },
			func() {
				pane(func() {
					history()
					a.gitRepositoriesHeader(c)
				})
			}).Grow(1).FillWidth()
	case v.open:
		ui.SplitVerticalPercent(c, split,
			func() { pane(changes) },
			func() {
				pane(func() {
					history()
					repositories()
				})
			}).Grow(1).FillWidth()
	default:
		ui.Column(c).Grow(1).FillWidth().Children(func() {
			changes()
			history()
			a.gitRepositoriesHeader(c)
		})
	}
}

// gitRows lists the staged or unstaged changes as a tree of files and
// folders, folders first and each level in name order.
func (a *App) gitRows(c *ui.Context, staged bool) {
	a.gitChangeRows(c, a.git.root, nil, a.git.changes, gitChangeTreeSection{staged: staged}, gitChangesInset)
}

// gitChangeTreeSection is the section of changes a tree shows: staged,
// unstaged, or the conflicted files.
type gitChangeTreeSection struct {
	staged, conflicted bool
}

func (s gitChangeTreeSection) name() string {
	switch {
	case s.conflicted:
		return "conflicted"
	case s.staged:
		return "staged"
	}
	return "unstaged"
}

func (s gitChangeTreeSection) includes(ch git.Change) bool {
	if s.conflicted {
		return ch.Conflicted()
	}
	return gitChangeInSection(ch, s.staged)
}

func (a *App) gitChangeRows(c *ui.Context, root string, workingCopy *gitWorkingCopy, changes []git.Change, section gitChangeTreeSection, rowInset float32) {
	if a.git.changesFlat {
		a.gitChangeListRows(c, root, workingCopy, changes, section, rowInset)
		return
	}
	a.gitChangeTreeRows(c, root, workingCopy, changes, section, rowInset)
}

func (a *App) gitChangeListRows(c *ui.Context, root string, workingCopy *gitWorkingCopy, changes []git.Change, section gitChangeTreeSection, rowInset float32) {
	for _, change := range changes {
		if !section.includes(change) {
			continue
		}
		name := filepath.Base(change.Path)
		if section.conflicted {
			a.gitConflictRowIn(c, root, workingCopy, change, rowInset, 0, name, true)
		} else {
			a.gitRowIn(c, root, workingCopy, change, section.staged, rowInset, 0, name, true)
		}
	}
}

func (a *App) gitChangeTreeRows(c *ui.Context, root string, workingCopy *gitWorkingCopy, changes []git.Change, section gitChangeTreeSection, rowInset float32) {
	folded := a.git.foldedChanges
	if workingCopy != nil {
		folded = workingCopy.foldedChanges
	}
	shown := make([]git.Change, 0, len(changes))
	for _, change := range changes {
		if section.includes(change) {
			shown = append(shown, change)
		}
	}
	key := func(path string) string {
		return section.name() + "\x00" + root + "\x00" + path
	}
	busy := a.git.busy
	if workingCopy != nil {
		busy = workingCopy.busy || root == a.git.root && a.git.busy
	}
	walkPathTree(buildPathTree(shown, func(ch git.Change) string { return ch.Path }), func(path string) bool {
		return folded[key(path)]
	}, func(node *pathTreeNode[git.Change], depth int) {
		if node.leaf {
			if section.conflicted {
				a.gitConflictRowIn(c, root, workingCopy, node.item, rowInset, depth, node.name, false)
			} else {
				a.gitRowIn(c, root, workingCopy, node.item, section.staged, rowInset, depth, node.name, false)
			}
			return
		}
		foldedKey := key(node.path)
		closed := folded[foldedKey]
		var discard func()
		if !section.staged && !section.conflicted {
			if targets := pathTreeItems(node); len(targets) > 0 {
				discard = func() {
					if workingCopy != nil {
						a.discardGitWorkingCopyChanges(root, targets)
					} else {
						a.discardGitChanges(targets)
					}
				}
			}
		}
		a.gitFolderRow(c, "git-folder:"+foldedKey, node.name, node.path, rowInset, depth, closed, busy, discard, func() {
			a.toggleGitChangeFolder(workingCopy, foldedKey)
		})
	})
}

func (a *App) toggleGitChangeFolder(workingCopy *gitWorkingCopy, key string) {
	folded := &a.git.foldedChanges
	if workingCopy != nil {
		folded = &workingCopy.foldedChanges
	}
	if *folded == nil {
		*folded = map[string]bool{}
	}
	if (*folded)[key] {
		delete(*folded, key)
	} else {
		(*folded)[key] = true
	}
}

func (a *App) gitFolderRow(c *ui.Context, key, name, path string, rowInset float32, depth int, closed, busy bool, discard, toggle func()) {
	gitInsetRow(c, treeInset(rowInset, depth), func() {
		row := ui.Row(c.Key(key)).FillWidth().Height(gitSidebarRowHeight).
			Gap(4).Radius(4).AlignItems(ui.Center)
		if row.Hovered() {
			row.Background(colors(c).Pill)
		}
		row.Children(func() {
			// The tree item is the button, so its actions are siblings and stay
			// in the accessibility tree; a tree item's children are tree rows.
			b := ui.ButtonBase(c).Label(name).Description(filepath.ToSlash(path)).
				Role(ui.RoleTreeItem).Level(depth + 1).Expanded(!closed).
				Grow(1).MinWidth(0).AlignItems(ui.Center).Justify(ui.Start).
				Gap(4).Padding(0).KeepFocus().OnClick(toggle)
			b.Children(func() {
				treeChevron(c, !closed)
				treeLabel(c, treeLabelOptions{Name: name, Dir: true, Open: !closed, IconSize: 15, FontSize: gitSidebarRowLabelSize})
			})
			if row.Hovered() && discard != nil {
				if glyphButton(c, icons.GitDiscard, locales.Catalog.Format(i18n.Locale(), "msgDiscardChangesS", map[string]any{"path": path}), locales.DiscardChanges(), false, busy).Clicked() {
					discard()
				}
			}
		})
	})
}

func gitFileNameAndPath(c *ui.Context, path, oldPath string, fontSize float32) {
	ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
		if oldPath != "" {
			ui.Text(c, filepath.Base(oldPath)).FontSize(fontSize).TextColor(colors(c).Muted).SingleLine().Ellipsis("…").
				TruncateMiddle().MinWidth(0).Shrink(1)
			ui.Text(c, " → ").FontSize(fontSize).TextColor(colors(c).Muted).SingleLine().MinWidth(0).Shrink(1)
		}
		ui.Text(c, filepath.Base(path)).FontSize(fontSize).SingleLine().Ellipsis("…").TruncateMiddle().
			MinWidth(0).MaxWidthPercent(100).Shrink(0)
		if dir := filepath.Dir(path); dir != "." {
			ui.Text(c, "\u00a0"+filepath.ToSlash(dir)).FontSize(11).TextColor(colors(c).Dim).SingleLine().Ellipsis("…").
				TruncateMiddle().MinWidth(0).Shrink(1)
		}
	})
}

func (a *App) gitSection(c *ui.Context, key, name string, count int, closed *bool, level int, actions func()) {
	a.gitFoldRow(c.Key(key), gitFoldRowOptions{level: level, title: name, count: count, closed: *closed, actions: actions, toggle: func() { *closed = !*closed }})
}

// gitChangesViewButton switches the changes between a tree of folders
// and a flat list.
func (a *App) gitChangesViewButton(c *ui.Context) {
	icon, label := icons.List, locales.MsgListView()
	if a.git.changesFlat {
		icon, label = icons.Outline, locales.MsgTreeView()
	}
	if glyphButton(c, icon, label, label, false, false).Clicked() {
		a.git.changesFlat = !a.git.changesFlat
	}
}

// gitSectionActions holds a changes section's bulk actions: stage or
// unstage all of its changes, and discard all the unstaged ones.
func (a *App) gitSectionActions(c *ui.Context, root string, workingCopy *gitWorkingCopy, changes []git.Change, staged, busy bool) {
	stage := func(staged bool) {
		if workingCopy != nil {
			a.stageAllGitWorkingCopyChanges(root, staged)
		} else {
			a.stageAllGitChanges(staged)
		}
	}
	if staged {
		if glyphButton(c, icons.Minus, locales.MsgUnstageAllChanges(), locales.MsgUnstageAllChanges(), false, busy).Clicked() {
			stage(true)
		}
		return
	}
	if glyphButton(c, icons.Plus, locales.MsgStageAllChanges(), locales.MsgStageAllChanges(), false, busy).Clicked() {
		stage(false)
	}
	if glyphButton(c, icons.GitDiscard, locales.MsgDiscardAllChanges(), locales.MsgDiscardAllChanges(), false, busy).Clicked() {
		targets := gitChangesInSection(changes, false)
		if workingCopy != nil {
			a.discardGitWorkingCopyChanges(root, targets)
		} else {
			a.discardGitChanges(targets)
		}
	}
}

func (a *App) gitRowIn(c *ui.Context, root string, workingCopy *gitWorkingCopy, ch git.Change, staged bool, rowInset float32, depth int, name string, showPath bool) {
	label, action := locales.MsgUnstaged(), locales.MsgStage()
	if staged {
		label, action = locales.MsgStaged(), locales.MsgUnstage()
	}
	selected, changes, busy := a.git.selected, a.git.changes, a.git.busy
	if workingCopy != nil {
		selected, changes = workingCopy.selected, workingCopy.changes
		busy = workingCopy.busy || root == a.git.root && a.git.busy
	}
	changeKey := gitChangeKey(staged, ch.Path)
	tabKey := a.gitChangeTabKey(root, ch, staged)
	gitInsetRow(c, treeInset(rowInset, depth), func() {
		container := ui.Row(c.Key(fmt.Sprintf("%t:%s", staged, ch.Path))).FillWidth().Height(gitSidebarRowHeight).
			Gap(2).Radius(4).AlignItems(ui.Center)
		hovered := container.Hovered()
		if selected[changeKey] {
			container.Background(colors(c).SelectedRow)
		} else if len(selected) == 0 && a.focus.active == tabKey {
			container.Background(colors(c).SelectedRow)
		} else if hovered {
			container.Background(colors(c).Pill)
		}
		container.Children(func() {
			row := ui.ButtonBase(c).Label(label+locales.MsgDiff()+ch.Path).Tooltip(ch.Path).Grow(1).Shrink(1).MinWidth(0).Padding(2, 0).Radius(4)
			row.Drag(&tabDrag{change: &ch, staged: staged, root: root})
			row.Children(func() {
				ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
					if showPath {
						fileIcon(c, name, 15)
						gitFileNameAndPath(c, ch.Path, "", gitSidebarRowLabelSize)
					} else {
						treeArrowSpace(c)
						treeLabel(c, treeLabelOptions{Name: name, IconSize: 15, FontSize: gitSidebarRowLabelSize})
					}
				})
			})
			mods := row.ClickModifiers()
			row.OnClick(func() {
				if ch.Conflicted() {
					if workingCopy != nil {
						workingCopy.selected = nil
						workingCopy.selectionAnchor = ""
						a.showGitWorkingCopyDiff(root, ch, false, a.focus, sideNone, len(a.focus.order), workingCopy)
					} else {
						a.git.selected = nil
						a.git.selectionAnchor = ""
						a.showGitDiff(ch, false)
					}
					return
				}
				if workingCopy != nil {
					workingCopy.selectChange(changeKey, mods)
				} else {
					a.git.selectChange(changeKey, mods)
				}
				if mods&(ui.Cmd|ui.Ctrl|ui.Shift) == 0 {
					if workingCopy != nil {
						a.showGitWorkingCopyDiff(root, ch, staged, a.focus, sideNone, len(a.focus.order), workingCopy)
					} else {
						a.showGitDiff(ch, staged)
					}
				}
			})
			if hovered {
				if ch.Work != 'D' && !(ch.Index == 'D' && ch.Work == ' ') && glyphButton(c, icons.GitOpen, locales.Catalog.Format(i18n.Locale(), "msgOpenFileS", map[string]any{"path": ch.Path}), locales.MsgOpenFileAction(), false, false).Clicked() {
					a.openGitFileIn(root, ch)
				}
				if !staged && !ch.Conflicted() && glyphButton(c, icons.GitDiscard, locales.Catalog.Format(i18n.Locale(), "msgDiscardChangesS", map[string]any{"path": ch.Path}), locales.DiscardChanges(), false, busy).Clicked() {
					if selected[gitChangeKey(false, ch.Path)] {
						var targets []git.Change
						for _, c2 := range changes {
							if selected[gitChangeKey(false, c2.Path)] {
								targets = append(targets, c2)
							}
						}
						seen := map[string]bool{}
						var uniq []git.Change
						for _, t := range targets {
							if seen[t.Path] {
								continue
							}
							seen[t.Path] = true
							uniq = append(uniq, t)
						}
						if len(uniq) > 1 {
							if workingCopy != nil {
								a.discardGitWorkingCopyChanges(root, uniq)
							} else {
								a.discardGitChanges(uniq)
							}
							return
						}
					}
					if workingCopy != nil {
						a.discardGitWorkingCopyChange(root, ch)
					} else {
						a.discardGitChange(ch)
					}
				}
				if !ch.Conflicted() {
					icon := icons.Plus
					if staged {
						icon = icons.Minus
					}
					if glyphButton(c, icon, action+" "+ch.Path, action, false, busy).Clicked() {
						targets := []git.Change{ch}
						if selected[changeKey] {
							for _, c2 := range changes {
								if selected[gitChangeKey(staged, c2.Path)] {
									targets = append(targets, c2)
								}
							}
							// de-duplicate
							seen := map[string]bool{}
							var uniq []git.Change
							for _, t := range targets {
								if seen[t.Path] {
									continue
								}
								seen[t.Path] = true
								uniq = append(uniq, t)
							}
							targets = uniq
						}
						if workingCopy != nil {
							a.stageGitWorkingCopyChanges(root, staged, targets)
						} else {
							a.stageGitChanges(staged, targets)
						}
					}
				}
			}
			status := ch.Work
			if staged {
				status = ch.Index
			}
			if status == '?' {
				status = 'U'
			}
			if !hovered {
				if workingCopy != nil {
					a.lineCountsIn(c, ch.Path, staged, workingCopy.counts)
				} else {
					a.lineCounts(c, ch.Path, staged)
				}
			}
			ui.Text(c, string(status)).FontSize(11).TextColor(a.gitStatusColor(status)).Padding(0, 4).SingleLine().Shrink(0)
		})
	})
}

// lineCounts shows the lines a change adds and deletes, as Peek's list.
func (a *App) lineCounts(c *ui.Context, path string, staged bool) {
	a.lineCountsIn(c, path, staged, a.git.counts)
}

func (a *App) lineCountsIn(c *ui.Context, path string, staged bool, counts [2]map[string]git.FileStat) {
	m := counts[1]
	if staged {
		m = counts[0]
	}
	f, ok := m[path]
	if !ok || f.Added < 0 {
		return
	}
	ui.Row(c).Gap(4).Shrink(0).Children(func() {
		if f.Added > 0 {
			ui.Text(c, fmt.Sprintf("+%d", f.Added)).FontSize(11).TextColor(a.gitStatusColor('A')).SingleLine()
		}
		if f.Deleted > 0 {
			ui.Text(c, fmt.Sprintf("−%d", f.Deleted)).FontSize(11).TextColor(a.gitStatusColor('D')).SingleLine()
		}
	})
}

// commitBar is the fixed composer below the Git changes tree.
func (a *App) commitBar(c *ui.Context, staged int, conflicted bool) {
	if conflicted {
		return
	}
	can := !a.git.busy && (staged > 0 || a.git.merging) && strings.TrimSpace(a.git.message) != ""
	commit := func() {
		if can {
			a.gitAction("commit", "-m", a.git.message)
		}
	}
	placeholder := locales.MsgCommitMessage()
	if staged == 0 && !a.git.merging {
		placeholder = locales.MsgStageChangesToCommit()
	}
	tip := locales.Catalog.Format(i18n.Locale(), "msgCommitDStagedChanges", map[string]any{"count": staged})
	if a.git.merging {
		tip = gitConflictText("gitCommitMerge")
	}
	ui.Column(c).Shrink(0).FillWidth().Children(func() {
		ui.Box(c).FillWidth().Height(1).Background(colors(c).Separator)
		ui.Row(c).FillWidth().Height(34).Padding(0, sidebarInset).AlignItems(ui.Center).Children(func() {
			ui.Row(c).FillWidth().Height(28).Radius(14).Background(colors(c).Pill).
				Padding(0, 3, 0, 12).Gap(4).AlignItems(ui.Center).Children(func() {
				in := ui.TextInput(c.Key("git-commit-message"), &a.git.message).Placeholder(placeholder).Label(locales.MsgCommitMessage()).
					FontSize(12).Grow(1).Background(ui.Transparent).BorderWidth(0).Padding(0)
				if in.Submitted() {
					commit()
				}
				b := ui.ButtonBase(c).Label(locales.MsgCommit()).Tooltip(tip).Size(22, 22).Radius(11).Center().Disabled(!can).KeepFocus()
				color := colors(c).Dim
				if can {
					b.Background(c.Theme().Accent)
					color = ui.RGB(0xff, 0xff, 0xff)
				}
				b.Children(func() { symbolIcon(c, icons.CommitArrow, 12, color) })
				b.OnClick(commit)
			})
		})
	})
}
