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
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
	"see/internal/workspace"
)

type gitState struct {
	viewRevision *ui.Signal[uint64]
	// changesScroll keeps where the Changes list is scrolled across
	// its rebuilds: clicking a change bumps viewRevision, which redraws
	// the whole navigator, and a ScrollView redrawn without a tracked
	// state starts back at its top.
	changesScroll          *ui.ScrollState
	root, branch, message  string
	dirIndex               gitDirIndex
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
	peekRevision           *ui.Signal[uint64]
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
	partRevision         *ui.Signal[uint64]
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
	combined             *combinedDiffView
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
	if patchHunkLarge(p) {
		d.Inline = editor.DiffInlineNone
	}
	d.GoToHunk(0)
	return &gitDiffTab{state: d, patch: p, name: name, staged: staged}
}

// embeddedDiffViewportHeight is the height a large patch gets in a
// commit or branch comparison's scrolling document. Small patches fit
// their content; large ones scroll inside this viewport so that opening
// them stays bounded like opening a large file in an editor.
const embeddedDiffViewportHeight = 360

// largeDiffMaxLines and largeDiffMaxBytes bound the changed content whose
// measurement and word diff may run in one frame.
const (
	largeDiffMaxLines = 1200
	largeDiffMaxBytes = 128 << 10
)

func patchLarge(p editor.FilePatch) bool {
	lines, bytes := 0, 0
	for _, h := range p.Hunks {
		for _, line := range h.Lines {
			if len(line) == 0 || line[0] == ' ' || line[0] == '\\' {
				continue
			}
			lines++
			bytes += len(line)
		}
	}
	return lines > largeDiffMaxLines || bytes > largeDiffMaxBytes
}

func patchHunkLarge(p editor.FilePatch) bool {
	for _, h := range p.Hunks {
		lines, bytes := 0, 0
		for _, line := range h.Lines {
			if len(line) == 0 || line[0] == ' ' || line[0] == '\\' {
				continue
			}
			lines++
			bytes += len(line)
		}
		if lines > largeDiffMaxLines || bytes > largeDiffMaxBytes {
			return true
		}
	}
	return false
}

func disableInlineForLargeDiff(d *editor.DiffState) {
	for _, h := range d.Hunks() {
		lines, bytes := 0, 0
		for i := h.OldStart; i < h.OldEnd; i++ {
			lines++
			bytes += len(d.Old.Line(i))
		}
		for i := h.NewStart; i < h.NewEnd; i++ {
			lines++
			bytes += len(d.New.Line(i))
		}
		if lines > largeDiffMaxLines || bytes > largeDiffMaxBytes {
			d.Inline = editor.DiffInlineNone
			return
		}
	}
}

// newEmbeddedPatchDiff is the diff of a patch shown inside a scrolling
// list of files. Large patches get a bounded viewport without soft wrap;
// a huge hunk also loses its inline word diff. These are the costs that
// otherwise land in the frame that first shows them.
func (a *App) newEmbeddedPatchDiff(p editor.FilePatch, full bool) *editor.DiffState {
	d := &editor.DiffState{Theme: a.edTheme, FitContent: true}
	large := patchLarge(p)
	if large {
		d.FitContent = false
	}
	if patchHunkLarge(p) {
		d.Inline = editor.DiffInlineNone
	}
	a.setDiffPatch(d, p, full)
	a.applyDiffPrefs(d)
	if large {
		d.Wrap = false
	}
	return d
}

func embeddedPatchDiffView(d *editor.DiffState) {
	view := editor.DiffView(d).Style(style.Width(style.Fill))
	if !d.FitContent {
		view.Style(style.Height(embeddedDiffViewportHeight), style.NoShrink(true))
	}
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
	if mobileUI || watchFiles == nil || (a.cfg != nil && !a.cfg.Modules.GitEnabled()) {
		return
	}
	if a.gitRepositorySelectionEnabled() {
		a.scanGitRepositories()
	} else {
		a.refreshGit()
	}
	a.startGitAutoFetch()
}

// gitCtx returns a context for git commands, marked untrusted whenever the
// current workspace is not explicitly trusted.
func (a *App) gitCtx() context.Context {
	if a.wsCtx == nil {
		return nil
	}
	if !a.workspaceTrusted() {
		return git.WithUntrusted(a.wsCtx)
	}
	return a.wsCtx
}

// startGitAutoFetch keeps the remote check itself periodic. Repository
// status is event-driven; this timer exists only because a remote can
// change without any local filesystem event.
func (a *App) startGitAutoFetch() {
	a.stopGitAutoFetch()
	if a.wsCtx == nil || a.cfg == nil || !a.cfg.Modules.GitEnabled() || !a.cfg.GitAutoFetchEnabled() || !a.workspaceTrusted() {
		return
	}
	ctx, cancel := context.WithCancel(a.wsCtx)
	a.gitFetchCancel = cancel
	gen := a.gen
	a.safeGo("app/git/startGitAutoFetch", func() {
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
	})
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
	ctx, gen, seq := a.gitCtx(), a.gen, a.git.refreshSeq
	counting := a.navigator.Get() == navGit && !a.sidebarOff.Get()
	a.safeGo("app/git/refreshSelectedGit", func() {
		// One status --porcelain=v2 --branch names HEAD, the branch and
		// what it tracks as well as the changes; for-each-ref and remote
		// -v are the only other calls, plus the diffs the counts ask for.
		s, err := git.Sync(ctx, root, counting)
		rootID := resolveGitDirIdentity(s.Root)
		var inputRootID gitDirIdentity
		if root != "" && root != s.Root {
			inputRootID = resolveGitDirIdentity(root)
		}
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
			defer bumpGitView(a.git.viewRevision)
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
			a.setGitRoot(s.Root, rootID)
			if inputRootID.key != "" {
				a.noteGitDirIdentity(root, inputRootID)
			}
			a.git.branch, a.git.changes, a.git.head = s.Branch, s.Changes, s.Head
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
			a.filter.refreshView()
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
	})
}

func (a *App) refreshGitDiscovery() {
	a.git.repositoryScanSeq++
	a.git.repositoryScanLoading = false
	a.git.scopeSeq++
	a.git.refreshSeq++
	a.git.loading, a.git.pending = false, false
	a.setGitBusy(false)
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
	a.clearGitWorkingCopies()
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
	seq, gen, scopeSeq, ctx, workspaceRoot := a.git.repositoryScanSeq, a.gen, a.git.scopeSeq, a.gitCtx(), a.realRoot
	roots := a.workspaceFolderPaths()
	workspaceRoots := make([]repositoryWorkspaceRoot, 0, len(a.workspaceFolders))
	for _, folder := range a.workspaceFolders {
		workspaceRoots = append(workspaceRoots, repositoryWorkspaceRoot{path: folder.Path, label: a.workspaceFolderLabel(folder.Path)})
	}
	autoDiscover := a.cfg.GitAutoDiscover
	a.safeGo("app/git/scanGitRepositories", func() {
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
		repoIDs := resolveGitDirIdentities(repositories)
		a.post.Post(func() {
			if a.gen != gen || a.git.repositoryScanSeq != seq || a.git.scopeSeq != scopeSeq || !a.gitRepositorySelectionEnabled() {
				return
			}
			a.git.repositoryScanLoading = false
			a.git.repositoriesLoaded = true
			defer bumpGitView(a.git.viewRevision)
			if err != nil {
				a.git.repositories = nil
				a.git.repositoryLabels = nil
				a.git.err = err.Error()
				a.reconcileGitWorkingCopies()
				return
			}
			a.noteGitDirIdentities(repoIDs)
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
				a.refreshUnreadGitWorkingCopies()
			} else {
				a.refreshGit()
			}
		})
	})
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

// editorDiffGutterWidth is the room editor reserves for change bars once
// DiffBase is set. While Git is still reading that base, the same room is
// reserved as padding instead, so the text does not move when it arrives.
const editorDiffGutterWidth = 6

func gutterPaddingForDiffBase(base *editor.Buffer) float32 {
	if base == nil {
		return editorDiffGutterWidth + 4 // 4 is the editor's default padding after a gutter
	}
	return 0
}

func setEditorDiffBase(st *editor.State, base *editor.Buffer) {
	st.DiffBase = base
	st.GutterPadding = gutterPaddingForDiffBase(base)
}

func (a *App) clearGitBase(d *doc) {
	d.gitBaseSeq++
	d.gitBaseKey = ""
	d.gitBase, d.gitChanges = nil, nil
	for _, g := range a.groups() {
		if st := g.eds[d.path]; st != nil {
			setEditorDiffBase(st, nil)
			st.Refresh()
			g.touch()
		}
	}
	if a.git.peek != nil && a.git.peek.doc == d {
		a.setGitPeek(nil)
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
	seq, gen, scopeSeq, root, ctx, path := d.gitBaseSeq, a.gen, a.git.scopeSeq, a.git.root, a.gitCtx(), d.path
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
	a.safeGo("app/git/loadGitBase", func() {
		_, trackedErr := git.Command(ctx, root, "ls-files", "--error-unmatch", "--", rel)
		var base []byte
		if trackedErr == nil {
			base, err = git.Command(ctx, root, "show", "HEAD:"+filepath.ToSlash(rel))
		}
		// A file newly added to the index has no committed contents.
		if err != nil {
			base = nil
		}
		baseText := string(base)
		valid := trackedErr == nil && len(base) <= 4<<20 && utf8.Valid(base) && !strings.ContainsRune(baseText, 0)
		var gitBase *editor.Buffer
		if valid {
			gitBase = editor.NewBuffer(baseText)
		}
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq || a.docs[path] != d || d.gitBaseSeq != seq {
				return
			}
			if trackedErr != nil || err != nil {
				// Untracked, newly added or a failed read: ask again on
				// the next refresh rather than trusting it.
				d.gitBaseKey = ""
			}
			if valid && d.gitBase != nil && d.gitBase.String() == baseText || !valid && d.gitBase == nil {
				return
			}
			d.gitBase = nil
			d.gitChanges = nil
			if valid {
				d.gitBase = gitBase
				d.gitChanges = &editor.DiffState{Old: d.gitBase, New: d.buf}
			}
			for _, g := range a.groups() {
				if st := g.eds[path]; st != nil {
					setEditorDiffBase(st, d.gitBase)
					st.Refresh()
					g.touch()
				}
			}
			if a.git.peek != nil && a.git.peek.doc == d {
				a.setGitPeek(nil)
			}
		})
	})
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

func (a *App) gitPeekRevision() *ui.Signal[uint64] {
	if a.git.peekRevision == nil {
		a.git.peekRevision = ui.NewSignal(uint64(0))
	}
	return a.git.peekRevision
}

func (a *App) setGitPeek(peek *gitPeek) {
	if a.git.peek != peek {
		a.git.peek = peek
		bumpGitView(a.git.peekRevision)
	}
}

func (a *App) showGitPeek(g *group, d *doc, st *editor.State, line int) {
	if st.DiffBase != nil {
		diff := &editor.DiffState{Old: st.DiffBase, New: d.buf, Layout: editor.DiffUnified, Theme: a.edTheme, FitContent: true}
		a.applyDiffPrefs(diff)
		if i := gitHunkAt(diff, line); i >= 0 {
			a.setChoices(nil)
			a.setPeek(nil)
			diff.GoToHunk(i)
			peek := &gitPeek{doc: d, group: g, line: line, diff: diff, scroll: *ui.NewScrollState()}
			peek.scroll.ScrollTo(0, diffHunkOffset(st, diff, i))
			a.setGitPeek(peek)
			return
		}
	}
	a.setGitPeek(nil)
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

func (a *App) gitStatusColor(status byte) style.Color {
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
	a.gitActions([][]string{args})
}

// gitUncommittedCount is the changed files the navigator bar's badge
// shows: every checkout's when the list groups them, the selected
// repository's otherwise.
func (a *App) gitUncommittedCount() int {
	if !a.showsRepositoryChanges() {
		return len(a.git.changes)
	}
	count := 0
	for _, workingCopy := range a.git.workingCopies {
		count += len(workingCopy.changes)
	}
	return count
}

// gitActions runs git commands one after another in the repository,
// stopping at the first that fails: staging everything before a commit
// the composer asks for, for one. A commit among them clears the
// composer's draft and flashes; a failure keeps it.
func (a *App) gitActions(steps [][]string) {
	if a.git.busy || a.git.root == "" || len(steps) == 0 {
		return
	}
	a.setGitBusy(true)
	ctx, root, gen, scopeSeq := a.gitCtx(), a.git.root, a.gen, a.git.scopeSeq
	a.safeGo("app/git/gitActions", func() {
		var err error
		for _, args := range steps {
			if _, err = git.Command(ctx, root, args...); err != nil {
				break
			}
		}
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq {
				return
			}
			a.setGitBusy(false)
			if err != nil {
				a.fail(locales.MsgGit() + err.Error())
			} else {
				a.git.diffSeq++
				if steps[len(steps)-1][0] == "commit" {
					a.git.message = ""
					a.flash(locales.MsgCommitted(committedSubject(steps)))
				}
			}
			a.refreshGit()
		})
	})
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
	a.term.setLayout(a.term.open, false, a.term.view)
	if root == a.git.root {
		a.git.diffSeq++
	}
	a.userOpen(path)
}

func (a *App) discardGitChange(ch git.Change) {
	if a.git.busy || a.git.root == "" || a.deleteConfirm.Get() != nil {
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
			if a.deleteConfirm.Get() != q || a.git.busy {
				return
			}
			a.deleteConfirm.Set(nil)
			if d := a.docs[path]; d != nil && d.buf != nil && d.buf.Modified() {
				a.fail(locales.MsgSaveOrCloseTheFileSUnsavedEdits())
				return
			}
			a.setGitBusy(true)
			ctx, root, gen, scopeSeq, trash := a.gitCtx(), a.git.root, a.gen, a.git.scopeSeq, a.host.TrashItem
			a.safeGo("app/git/discardGitChange", func() {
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
					a.setGitBusy(false)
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
			})
		}},
		{locales.Cancel(), func() {
			if a.deleteConfirm.Get() == q {
				a.deleteConfirm.Set(nil)
			}
		}},
	}
	a.deleteConfirm.Set(q)
}

func (a *App) discardGitChanges(chs []git.Change) {
	if a.git.busy || a.git.root == "" || a.deleteConfirm.Get() != nil {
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
			if a.deleteConfirm.Get() != q || a.git.busy {
				return
			}
			a.deleteConfirm.Set(nil)
			a.setGitBusy(true)
			ctx, root, gen, scopeSeq, trash := a.gitCtx(), a.git.root, a.gen, a.git.scopeSeq, a.host.TrashItem
			a.safeGo("app/git/discardGitChanges", func() {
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
					a.setGitBusy(false)
					if firstErr != nil {
						a.fail(locales.MsgCouldNotDiscardGitChanges() + firstErr.Error())
					} else {
						a.git.diffSeq++
						a.quick.files, a.quick.err = nil, nil
						a.filter.forQuery = ""
					}
					a.refreshGit()
				})
			})
		}},
		{locales.Cancel(), func() {
			if a.deleteConfirm.Get() == q {
				a.deleteConfirm.Set(nil)
			}
		}},
	}
	a.deleteConfirm.Set(q)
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
	a.term.setLayout(a.term.open, false, a.term.view)
	a.setGitPeek(nil)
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
	gen, ctx := a.gen, a.gitCtx()
	a.safeGo("app/git/showGitDiffInRepository", func() {
		view, err := readGitChangeView(ctx, root, ch, staged)
		var state *editor.DiffState
		if err == nil {
			state = prepareGitChangeState(view)
		}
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
			a.setGitChangeViewState(v, view, state, 0)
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
	})
}

// gitChangesScroll is the Changes list's scroll state, made on first
// use so a repository switch (which nils it) starts at the top again.
func (a *App) gitChangesScroll() *ui.ScrollState {
	if a.git.changesScroll == nil {
		a.git.changesScroll = ui.NewScrollState()
	}
	return a.git.changesScroll
}

func (a *App) gitViewRevision() *ui.Signal[uint64] {
	if a.git.viewRevision == nil {
		a.git.viewRevision = ui.NewSignal(uint64(0))
	}
	return a.git.viewRevision
}

func bumpGitView(revision *ui.Signal[uint64]) {
	if revision != nil {
		revision.Set(revision.Peek() + 1)
	}
}

func (a *App) setGitBusy(busy bool) {
	if a.git.busy != busy {
		a.git.busy = busy
		bumpGitView(a.git.viewRevision)
	}
}

func (a *App) setGitWorkingCopyBusy(w *gitWorkingCopy, busy bool) {
	if w.busy != busy {
		w.busy = busy
		bumpGitView(a.git.viewRevision)
	}
}

// gitNavigator shows the selected repository's source control views.
func (a *App) gitNavigator() {
	ui.DynamicOn(func() uint64 { return a.gitViewRevision().Get() }, func(uint64) {
		a.gitNavigatorContent()
	})
}

func (a *App) gitNavigatorContent() {
	if a.git.root == "" && !a.gitRepositorySelectionEnabled() {
		msg := locales.GitLookingForRepository()
		if a.git.err != "" {
			msg = locales.GitNoRepositoryFound()
		}
		a.gitNavigatorEmpty(msg)
		return
	}
	// The checkout list is read here too, off the UI thread, so the
	// Repositories section can name worktrees and choosing one can opt it
	// into Changes without that section being opened first.
	if a.git.root != "" {
		a.syncGitWorktrees()
	}
	if a.showsRepositoryChanges() {
		a.gitWorkingCopiesNavigator()
		return
	}
	history := func() {
		a.gitHistoryHeader()
		if !a.git.historyClosed {
			a.historyNavigator()
		}
	}
	repositories := func() { a.gitRepositoriesSection() }
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
			ui.Column().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
				a.gitChangesHeader()
				a.gitNavigatorEmpty(msg)
			})
		}
		a.layoutGitSections(&a.git.split, changes, history, repositories)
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
		ui.Column().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
			a.gitChangesHeader()
			ui.ScrollView().Key("git-changes-tree").Style(style.Grow(1), style.Width(style.Fill)).TrackScroll(a.gitChangesScroll()).Children(func() {
				ui.Column().Style(style.Width(style.Fill)).Children(func() {
					if !a.git.changesClosed {
						if a.git.stashing {
							a.stashBar(0)
						}
						if a.git.branchDiffMode == compareBaseMode {
							if conflicts > 0 {
								label := fmt.Sprintf("%s (%d)", gitConflictText("gitConflictedFiles"), conflicts)
								ui.Row().Style(style.Width(style.Fill), style.Height(gitSidebarGroupHeaderHeight), style.Padding(0, sidebarInset+gitSidebarTreeIndent)).Children(func() {
									ui.Button(label).Style(style.FontSize(gitSidebarGroupLabelSize), style.MinWidth(0), style.Shrink(1)).
										OnClick(func() { a.git.branchDiffMode = uncommittedMode; bumpGitView(a.git.viewRevision) })
								})
							}
							a.branchDiffNavigator()
						} else {
							if len(a.git.changes) == 0 {
								ui.Text(locales.MsgNoChanges()).Style(style.FontSize(a.sidebarFontSize), style.TextColor(mutedColor), style.Padding(gitSidebarEmptyInset, gitSidebarTextInset), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
							}
							if conflicts > 0 {
								a.gitSection("git-section:conflicted", gitConflictText("gitConflictedFiles"), conflicts, &a.git.conflictedClosed, 1, nil)
								if !a.git.conflictedClosed {
									a.gitChangeRows(a.git.root, nil, true, a.git.changes, gitChangeTreeSection{conflicted: true}, gitChangesInset)
								}
							}
							if staged > 0 {
								a.gitSection("git-section:staged", locales.MsgStagedChanges(), staged, &a.git.stagedClosed, 1, func() {
									a.gitSectionActions(a.git.root, nil, a.git.changes, true, a.git.busy)
								})
							}
							if !a.git.stagedClosed {
								a.gitRows(true)
							}
							if unstaged > 0 {
								a.gitSection("git-section:unstaged", locales.MsgUnstagedChanges(), unstaged, &a.git.unstagedClosed, 1, func() {
									a.gitSectionActions(a.git.root, nil, a.git.changes, false, a.git.busy)
								})
							}
							if !a.git.unstagedClosed {
								a.gitRows(false)
							}
						}
					}
					a.stashRows(1)
				})
			})
			if !a.git.changesClosed && a.git.branchDiffMode == uncommittedMode {
				a.commitBar(staged, conflicts > 0)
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
	a.layoutGitSections(split, changes, history, repositories)
}

// layoutGitSections stacks Changes, History and Repositories as folds:
// the open one shares the navigator's height with Changes, and the
// closed ones keep their heads at the foot of the section above. The
// repository tree takes the place of History while it is open, so the
// two long lists never squeeze each other into a strip.
func (a *App) layoutGitSections(split *float32, changes, history, repositories func()) {
	v := &a.git.repositoryView
	if v.open {
		a.git.historyClosed = true
	}
	pane := func(draw func()) {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(draw)
	}
	// The lower pane breathes under the divider, as the panes breathe
	// under the selector bar: without it the History head's row starts on
	// the divider's line.
	lowerPane := func(draw func()) {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(gitSidebarSectionTop, 0, 0, 0)).Children(draw)
	}
	if !a.git.historyClosed && *split <= 0 {
		*split = 40
	}
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	size := ui.NewSignal(*split)
	ui.Watch(size.Get, func(value, _ float32) { *split = value })
	switch {
	case !a.git.historyClosed:
		ui.SplitVerticalPercent(size,
			func() { pane(changes) },
			func() {
				lowerPane(func() {
					history()
					a.gitRepositoriesHeader()
				})
			}).Style(style.Grow(1), style.Width(style.Fill))
	case v.open:
		ui.SplitVerticalPercent(size,
			func() { pane(changes) },
			func() {
				lowerPane(func() {
					history()
					repositories()
				})
			}).Style(style.Grow(1), style.Width(style.Fill))
	default:
		ui.Column().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
			changes()
			history()
			a.gitRepositoriesHeader()
		})
	}
}

// gitRows lists the staged or unstaged changes as a tree of files and
// folders, folders first and each level in name order.
func (a *App) gitRows(staged bool) {
	a.gitChangeRows(a.git.root, nil, true, a.git.changes, gitChangeTreeSection{staged: staged}, gitChangesInset)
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

func (a *App) gitChangeRows(root string, workingCopy *gitWorkingCopy, selectedCheckout bool, changes []git.Change, section gitChangeTreeSection, rowInset float32) {
	if a.git.changesFlat {
		a.gitChangeListRows(root, workingCopy, selectedCheckout, changes, section, rowInset)
		return
	}
	a.gitChangeTreeRows(root, workingCopy, selectedCheckout, changes, section, rowInset)
}

func (a *App) gitChangeListRows(root string, workingCopy *gitWorkingCopy, selectedCheckout bool, changes []git.Change, section gitChangeTreeSection, rowInset float32) {
	for _, change := range changes {
		if !section.includes(change) {
			continue
		}
		name := filepath.Base(change.Path)
		if section.conflicted {
			a.gitConflictRowIn(root, workingCopy, selectedCheckout, change, rowInset, 0, name, true)
		} else {
			a.gitRowIn(root, workingCopy, selectedCheckout, change, section.staged, rowInset, 0, name, true)
		}
	}
}

func (a *App) gitChangeTreeRows(root string, workingCopy *gitWorkingCopy, selectedCheckout bool, changes []git.Change, section gitChangeTreeSection, rowInset float32) {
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
		busy = workingCopy.busy || selectedCheckout && a.git.busy
	}
	walkPathTree(buildPathTree(shown, func(ch git.Change) string { return ch.Path }), func(path string) bool {
		return folded[key(path)]
	}, func(node *pathTreeNode[git.Change], depth int) {
		if node.leaf {
			if section.conflicted {
				a.gitConflictRowIn(root, workingCopy, selectedCheckout, node.item, rowInset, depth, node.name, false)
			} else {
				a.gitRowIn(root, workingCopy, selectedCheckout, node.item, section.staged, rowInset, depth, node.name, false)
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
		a.gitFolderRow("git-folder:"+foldedKey, node.name, node.path, rowInset, depth, closed, busy, discard, func() {
			a.toggleGitChangeFolder(workingCopy, foldedKey)
		})
	})
}

func (a *App) toggleGitChangeFolder(workingCopy *gitWorkingCopy, key string) {
	defer bumpGitView(a.git.viewRevision)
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

func (a *App) gitFolderRow(key, name, path string, rowInset float32, depth int, closed, busy bool, discard, toggle func()) {
	gitInsetRow(treeInset(rowInset, depth), func() {
		row := ui.Row().Key(key).Style(style.Width(style.Fill), style.Height(a.sidebarRowHeight), style.Gap(4), style.Radius(4), style.Align(style.Center))
		row.Style(hoverBackground(pillColor))
		hovered := ui.NewSignal(false)
		row.OnHover(hovered.Set)
		row.Children(func() {
			// The tree item is the button, so its actions are siblings and stay
			// in the accessibility tree; a tree item's children are tree rows.
			b := ui.ButtonBase().Label(name).Description(filepath.ToSlash(path)).
				Role(ui.RoleTreeItem).Level(depth+1).Expanded(!closed).
				Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Justify(style.Start), style.Gap(4), style.Padding(0)).KeepFocus().OnClick(toggle)
			b.Children(func() {
				treeChevron(!closed)
				ui.Dynamic(func() {
					treeLabel(treeLabelOptions{Name: name, Dir: true, Open: !closed, IconSize: a.sidebarIconSize(), FontSize: a.sidebarFontSize()})
				})
			})
			ui.Show(func() bool { return hovered.Get() && discard != nil }, func() {
				glyphButton(icons.GitDiscard, locales.Catalog.Format(i18n.Locale(), "msgDiscardChangesS", map[string]any{"path": path}), locales.DiscardChanges(), false, busy).OnClick(func() {
					discard()
				})
			})
		})
	})
}

func gitFileNameAndPath(path, oldPath string, fontSize func() float32) {
	ui.Row().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0)).Children(func() {
		if oldPath != "" {
			ui.Text(filepath.Base(oldPath)).Style(style.FontSize(fontSize), style.TextColor(mutedColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).TruncateMiddle()
			ui.Text(" → ").Style(style.FontSize(fontSize), style.TextColor(mutedColor), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
		}
		ui.Text(filepath.Base(path)).Style(style.FontSize(fontSize), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.MaxWidth(style.Percent(
			100)), style.NoShrink(true)).TruncateMiddle()

		if dir := filepath.Dir(path); dir != "." {
			ui.Text("\u00a0"+filepath.ToSlash(dir)).Style(style.FontSize(fontSize), style.TextColor(dimColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).TruncateMiddle()
		}
	})
}

func (a *App) gitSection(key, name string, count int, closed *bool, level int, actions func()) {
	// TODO(mygo 1.0): gitFoldRow no longer takes a context: give the key to the element it makes with .Key
	a.gitFoldRow(gitFoldRowOptions{level: level, title: name, count: count, closed: *closed, actions: actions, toggle: func() { *closed = !*closed }})
}

// gitChangesViewButton switches the changes between a tree of folders
// and a flat list.
func (a *App) gitChangesViewButton() {
	icon, label := icons.List, locales.MsgListView()
	if a.git.changesFlat {
		icon, label = icons.Outline, locales.MsgTreeView()
	}
	// TODO(mygo 1.0): this handler changes a.git.changesFlat, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	glyphButton(icon, label, label, false, false).OnClick(func() {
		a.git.changesFlat = !a.git.changesFlat
		bumpGitView(a.git.viewRevision)
	})
}

// gitSectionActions holds a changes section's bulk actions: stage or
// unstage all of its changes, and discard all the unstaged ones.
func (a *App) gitSectionActions(root string, workingCopy *gitWorkingCopy, changes []git.Change, staged, busy bool) {
	stage := func(staged bool) {
		if workingCopy != nil {
			a.stageAllGitWorkingCopyChanges(root, staged)
		} else {
			a.stageAllGitChanges(staged)
		}
	}
	if staged {
		glyphButton(icons.Minus, locales.MsgUnstageAllChanges(), locales.MsgUnstageAllChanges(), false, busy).OnClick(func() {
			stage(true)
		})
		return
	}
	glyphButton(icons.Plus, locales.MsgStageAllChanges(), locales.MsgStageAllChanges(), false, busy).OnClick(func() {
		stage(false)
	})
	glyphButton(icons.GitDiscard, locales.MsgDiscardAllChanges(), locales.MsgDiscardAllChanges(), false, busy).OnClick(func() {
		targets := gitChangesInSection(changes, false)
		if workingCopy != nil {
			a.discardGitWorkingCopyChanges(root, targets)
		} else {
			a.discardGitChanges(targets)
		}
	})
}

func (a *App) gitRowIn(root string, workingCopy *gitWorkingCopy, selectedCheckout bool, ch git.Change, staged bool, rowInset float32, depth int, name string, showPath bool) {
	label, action := locales.MsgUnstaged(), locales.MsgStage()
	if staged {
		label, action = locales.MsgStaged(), locales.MsgUnstage()
	}
	selected, changes, busy := a.git.selected, a.git.changes, a.git.busy
	if workingCopy != nil {
		selected, changes = workingCopy.selected, workingCopy.changes
		busy = workingCopy.busy || selectedCheckout && a.git.busy
	}
	changeKey := gitChangeKey(staged, ch.Path)
	tabKey := gitChangeTabKeyFor(root, ch, staged, workingCopy != nil && !selectedCheckout)
	gitInsetRow(treeInset(rowInset, depth), func() {
		container := ui.Row().Key(fmt.Sprintf("%t:%s", staged, ch.Path)).Style(style.Width(style.Fill), style.Height(a.sidebarRowHeight), style.Gap(2), style.Radius(4), style.Align(style.Center))
		hovered := ui.NewSignal(false)
		container.OnHover(hovered.Set)
		if selected[changeKey] {
			container.Style(style.Background(func() style.Color { return colors().SelectedRow }))
		} else if len(selected) == 0 && a.focus.active == tabKey {
			container.Style(style.Background(func() style.Color { return colors().SelectedRow }))
		} else {
			container.Style(hoverBackground(pillColor))
		}
		container.Children(func() {
			row := ui.ButtonBase().Label(label+locales.MsgDiff()+ch.Path).Tooltip(ch.Path).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Padding(2, 0), style.Radius(4))
			row.Drag(&tabDrag{change: &ch, staged: staged, root: root})
			row.Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(4), style.Align(style.Center)).Children(func() {
					if showPath {
						fileIcon(name, 15)
						gitFileNameAndPath(ch.Path, "", a.sidebarFontSize)
					} else {
						treeArrowSpace()
						ui.Dynamic(func() {
							treeLabel(treeLabelOptions{Name: name, IconSize: a.sidebarIconSize(), FontSize: a.sidebarFontSize()})
						})
					}
				})
			})
			row.OnClick(func() {
				defer bumpGitView(a.git.viewRevision)
				mods := ui.Current().Modifiers()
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
			ui.Show(hovered, func() {
				if ch.Work != 'D' && !(ch.Index == 'D' && ch.Work == ' ') {
					glyphButton(icons.GitOpen, locales.Catalog.Format(i18n.Locale(), "msgOpenFileS", map[string]any{"path": ch.Path}), locales.MsgOpenFileAction(), false, false).OnClick(func() {
						a.openGitFileIn(root, ch)
					})
				}
				if !staged && !ch.Conflicted() {
					glyphButton(icons.GitDiscard, locales.Catalog.Format(i18n.Locale(), "msgDiscardChangesS", map[string]any{"path": ch.Path}), locales.DiscardChanges(), false, busy).OnClick(func() {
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
					})
				}
				if !ch.Conflicted() {
					icon := icons.Plus
					if staged {
						icon = icons.Minus
					}
					glyphButton(icon, action+" "+ch.Path, action, false, busy).OnClick(func() {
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
					})
				}
			})
			status := ch.Work
			if staged {
				status = ch.Index
			}
			if status == '?' {
				status = 'U'
			}
			ui.Show(func() bool { return !hovered.Get() }, func() {
				if workingCopy != nil {
					a.lineCountsIn(ch.Path, staged, workingCopy.counts)
				} else {
					a.lineCounts(ch.Path, staged)
				}
			})
			ui.Text(string(status)).Style(style.FontSize(11), style.TextColor(a.gitStatusColor(status)), style.Padding(0, 4), style.SingleLine(true), style.NoShrink(true))
		})
	})
}

// lineCounts shows the lines a change adds and deletes, as Peek's list.
func (a *App) lineCounts(path string, staged bool) {
	a.lineCountsIn(path, staged, a.git.counts)
}

func (a *App) lineCountsIn(path string, staged bool, counts [2]map[string]git.FileStat) {
	m := counts[1]
	if staged {
		m = counts[0]
	}
	f, ok := m[path]
	if !ok || f.Added < 0 {
		return
	}
	ui.Row().Style(style.Gap(4), style.NoShrink(true)).Children(func() {
		if f.Added > 0 {
			ui.Textf("+%d", f.Added).Style(style.FontSize(11), style.TextColor(a.gitStatusColor('A')), style.SingleLine(true))
		}
		if f.Deleted > 0 {
			ui.Textf("−%d", f.Deleted).Style(style.FontSize(11), style.TextColor(a.gitStatusColor('D')), style.SingleLine(true))
		}
	})
}
