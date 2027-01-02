package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
	"see/internal/workspace"
	"see/locales"
)

// gitCheckoutState holds the per-checkout working tree state shared by the
// single-repository navigator (gitState) and grouped working copies
// (gitWorkingCopy).
type gitCheckoutState struct {
	changes       []git.Change
	foldedChanges map[string]bool // folders folded in the changes tree, keyed by section:root:path
	// counts are the lines each change adds and deletes, staged and not,
	// read while the Git navigator shows.
	counts   [2]map[string]git.FileStat
	selected map[string]bool // multi-selected changes, keyed by staged:path
	// conflictedClosed, stagedClosed, and unstagedClosed fold the changes
	// groups of a checkout.
	conflictedClosed, stagedClosed, unstagedClosed bool
	selectionAnchor                                string
	message                                        string
	err                                            string
	loading, pending, busy                         bool
	merging                                        bool
	refreshSeq                                     uint64
	diffSeq                                        uint64
}

type gitState struct {
	gitCheckoutState
	viewRevision *ui.Signal[uint64]
	// changesScroll keeps where the Changes list is scrolled across
	// its rebuilds: clicking a change bumps viewRevision, which redraws
	// the whole navigator, and a ScrollView redrawn without a tracked
	// state starts back at its top.
	changesScroll         *ui.ScrollState
	root, branch          string
	dirIndex              gitDirIndex
	repositories          []string
	repositoryLabels      map[string]string
	repositoriesLoaded    bool
	repositoryScanLoading bool
	repositoryScanSeq     uint64
	workingCopies         map[string]*gitWorkingCopy
	metadataWatches       map[string]*gitMetadataWatch
	metadataDirs          map[string]gitMetadataDirs
	workingTreeWatches    map[string]*gitWorkingTreeWatch
	refreshTimers         map[string]*time.Timer
	scopeSeq              uint64
	head                  string // HEAD's commit, so committed versions are read again only when it moves
	refs                  string
	repository            git.RepositoryRefs
	repositoryView        repositoryNavigator
	worktrees             gitWorktrees
	changesFlat           bool // list changes flat instead of as a tree
	decor                 map[string]byte
	initializing          bool // the workspace's folder is becoming a repository
	resolvingPath         string
	resolvingPaths        map[string]int
	peek                  *gitPeek
	peekRevision          *ui.Signal[uint64]
	picker                branchPicker
	branchDiffMode        branchDiffMode
	branchPanel           *branchDiffView
	branchFingerprint     string
	// changesClosed, stashesClosed, and historyClosed are the navigator's
	// sections folded away; all show by default.
	changesClosed, stashesClosed, historyClosed bool
	split                                       float32 // the changes' share of the Git navigator, as a percentage
	conflictSplit                               float32
	logSplit                                    float32 // the commits' share of the log's tab, as a percentage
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
	oldBuffer, newBuffer *editor.Buffer // source buffers for buffer-backed diffs
	whitespaceSeq        uint64
	name                 string
	root                 string
	changeRefreshSeq     uint64
	staged               bool
	cli                  bool        // `see --diff`'s: it compares paths, not repository changes
	rev                  string      // the commit's short hash, for a file of a commit
	commit               *commitView // a commit, which shows in place of a diff
	log                  *gitLogView // the log, which shows in place of a diff
	review               *pullRequestReview
	prList               bool
	branch               *branchDiffView
	uncommitted          *uncommittedReviewView
	selectionHistory     *selectionHistoryView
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
	// diff's own line numbers.
	lineSel   editor.DiffLineRange
	lineSelOn bool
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
	return v.commit != nil || v.log != nil || v.branch != nil || v.uncommitted != nil || v.selectionHistory != nil || v.search != nil || v.review != nil || v.prList
}

func (v *gitDiffTab) bumpView() {
	if v == nil {
		return
	}
	bumpGitView(v.partRevision)
	if v.commit != nil {
		bumpGitView(v.commit.viewRevision)
	}
	if v.log != nil {
		if v.log.detail != nil {
			bumpGitView(v.log.detail.viewRevision)
		}
		bumpGitView(v.log.viewRevision)
	}
	if v.branch != nil {
		bumpGitView(v.branch.viewRevision)
	}
	if v.uncommitted != nil {
		bumpGitView(v.uncommitted.viewRevision)
	}
	if v.selectionHistory != nil {
		bumpGitView(v.selectionHistory.viewRevision)
	}
	if v.revision != nil {
		bumpGitView(v.revision.viewRevision)
	}
	if v.localHistory != nil {
		bumpGitView(v.localHistory.viewRevision)
	}
	if v.review != nil {
		v.review.refreshView()
	}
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
	case v.uncommitted != nil:
		var out []*editor.DiffState
		for _, f := range v.uncommitted.files {
			if f.diff != nil {
				out = append(out, f.diff)
			}
		}
		return out
	case v.selectionHistory != nil && v.selectionHistory.diff != nil:
		return []*editor.DiffState{v.selectionHistory.diff}
	case v.review != nil:
		var out []*editor.DiffState
		for si := range v.review.scopes {
			for i := range v.review.scopes[si] {
				if v.review.scopes[si][i].diff != nil {
					out = append(out, v.review.scopes[si][i].diff)
				}
			}
		}
		for _, files := range v.review.commitFiles {
			for i := range files {
				if files[i].diff != nil {
					out = append(out, files[i].diff)
				}
			}
		}
		for i := range v.review.stack.overviewFiles {
			if v.review.stack.overviewFiles[i].diff != nil {
				out = append(out, v.review.stack.overviewFiles[i].diff)
			}
		}
		return out
	}
	return nil
}

func (v *gitDiffTab) hasDirtyEditableDiff() bool {
	if v == nil {
		return false
	}
	for _, d := range v.diffStates() {
		if d != nil && d.Editable && d.New != nil && d.New.Modified() {
			return true
		}
	}
	return false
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
		s, branchFingerprint, stashes, err := readSelectedGitState(ctx, root, counting)
		rootID := resolveGitDirIdentity(s.Root)
		var inputRootID gitDirIdentity
		if root != "" && root != s.Root {
			inputRootID = resolveGitDirIdentity(root)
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
			if prProactiveFetch() && a.workspaceTrusted() && a.prNavEnabled() && s.Root != "" {
				a.refreshPullRequestsIfStale(false)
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
			a.refreshUncommittedReviews(s.Root)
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
	a.clearConflictSaveLocks()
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

func (a *App) clearGitBase(d *doc) {
	d.gitBaseSeq++
	d.gitBaseKey = ""
	d.gitBase, d.gitChanges = nil, nil
	for _, g := range a.groups() {
		if st := g.eds[d.path]; st != nil {
			st.DiffBase = nil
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
					st.DiffBase = d.gitBase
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
	st.Refresh()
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

// runGitCheckoutActions runs git commands one after another in the target
// checkout (either the active repository when workingCopy is nil, or a grouped
// working copy), stopping at the first failure. A commit among them clears the
// composer's draft and flashes; a failure keeps it.
func (a *App) runGitCheckoutActions(root string, workingCopy *gitWorkingCopy, steps [][]string) {
	if root == "" || len(steps) == 0 {
		return
	}
	if workingCopy != nil && a.workingCopyAt(root) != workingCopy {
		return
	}
	lock, ok := a.beginGitCheckoutOp(root)
	if !ok {
		return
	}
	checkout := a.gitCheckout(workingCopy)
	ctx := a.gitCtx()
	a.safeGo("app/git/runGitCheckoutActions", func() {
		var err error
		for _, args := range steps {
			if _, err = git.Command(ctx, root, args...); err != nil {
				break
			}
		}
		a.post.Post(func() {
			if !a.gitCheckoutOpCurrent(lock) {
				return
			}
			a.endGitCheckoutOp(lock, err == nil || workingCopy != nil)
			if err != nil {
				a.fail(locales.MsgGit() + err.Error())
			} else if steps[len(steps)-1][0] == "commit" {
				checkout.message = ""
				a.flash(locales.MsgCommitted(committedSubject(steps)))
			}
			a.refreshGitCheckout(lock)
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

func (a *App) discardGitChanges(root string, workingCopy *gitWorkingCopy, changes []git.Change) {
	if root == "" || len(changes) == 0 || a.deleteConfirm.Get() != nil {
		return
	}
	if workingCopy != nil && (a.wsCtx == nil || a.workingCopyAt(root) != workingCopy) {
		return
	}
	if a.isGitCheckoutBusy(root) {
		return
	}
	validated, ok, dirty := a.validateDiscardChanges(root, changes)
	if dirty {
		a.fail(locales.MsgSaveOrCloseTheFileSUnsavedEdits())
		return
	}
	if !ok {
		return
	}
	message := locales.DiscardFilesQuestion(len(validated))
	if len(validated) == 1 {
		message = locales.DiscardFileQuestion(validated[0].change.Path)
		if validated[0].change.Index == '?' {
			message = locales.TrashUntrackedQuestion(validated[0].change.Path)
		}
	}
	confirmScopeSeq := a.git.scopeSeq
	q := &confirmation{message: message}
	q.actions = []action{
		{locales.DiscardChanges(), func() {
			if a.deleteConfirm.Get() != q {
				return
			}
			if workingCopy != nil {
				if a.workingCopyAt(root) != workingCopy {
					return
				}
			} else if a.git.scopeSeq != confirmScopeSeq || !a.gitRootMatchesSelected(root) {
				return
			}
			if a.isGitCheckoutBusy(root) {
				return
			}
			a.deleteConfirm.Set(nil)
			revalidated, ok, dirty := a.validateDiscardChanges(root, changes)
			if dirty {
				a.fail(locales.MsgSaveOrCloseTheFileSUnsavedEdits())
				return
			}
			if !ok {
				return
			}
			lock, ok := a.beginGitCheckoutOp(root)
			if !ok {
				return
			}
			ctx, trash := a.gitCtx(), a.host.TrashItem
			a.gitWorkers++
			a.safeGo("app/git/discardGitChanges", func() {
				defer func() {
					a.post.Post(func() { a.gitWorkers-- })
				}()
				var firstErr error
				for _, item := range revalidated {
					ch, path := item.change, item.docPath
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
						if !a.gitCheckoutOpCurrent(lock) || err != nil {
							return
						}
						if ch.Index == '?' {
							a.removed(path)
						} else if d := a.docs[path]; d != nil {
							a.reloadDoc(d)
						}
						a.refreshDir(filepath.Dir(path))
					})
				}
				a.post.Post(func() {
					if !a.gitCheckoutOpCurrent(lock) {
						return
					}
					a.endGitCheckoutOp(lock, firstErr == nil || workingCopy != nil)
					if firstErr != nil {
						a.fail(locales.MsgCouldNotDiscardGitChanges() + firstErr.Error())
					} else {
						a.quick.files, a.quick.err = nil, nil
						a.filter.forQuery = ""
					}
					a.refreshGitCheckout(lock)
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

func (g *gitCheckoutState) changeKeys() []string {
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

func (g *gitCheckoutState) pruneSelection() {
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

func (g *gitCheckoutState) selectChange(key string, mods ui.Modifiers) {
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

func (a *App) stageGitChanges(root string, workingCopy *gitWorkingCopy, staged bool, changes []git.Change) {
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
		a.runGitCheckoutActions(root, workingCopy, [][]string{append([]string{"reset", "-q", "--"}, paths...)})
	} else {
		a.runGitCheckoutActions(root, workingCopy, [][]string{append([]string{"add", "--"}, paths...)})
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
	checkout := a.gitCheckout(workingCopy)
	checkout.diffSeq++
	seq := checkout.diffSeq
	gen, ctx, hideWhitespace := a.gen, a.gitCtx(), a.cfg.HideWhitespaceChanges
	a.safeGo("app/git/showGitDiffInRepository", func() {
		view, err := readGitChangeView(ctx, root, ch, staged)
		var state *editor.DiffState
		if err == nil {
			state = prepareGitChangeState(view, hideWhitespace)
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

func (a *App) gitCheckout(workingCopy *gitWorkingCopy) *gitCheckoutState {
	if workingCopy != nil {
		return &workingCopy.gitCheckoutState
	}
	return &a.git.gitCheckoutState
}

func (a *App) gitCheckoutBusy(root string, workingCopy *gitWorkingCopy) bool {
	if workingCopy == nil {
		return a.git.busy
	}
	return workingCopy.busy || a.isSelectedGitRoot(root) && a.git.busy
}

func (a *App) setGitCheckoutBusy(checkout *gitCheckoutState, busy bool) {
	if checkout.busy != busy {
		checkout.busy = busy
		bumpGitView(a.git.viewRevision)
	}
}

func (a *App) setGitBusy(busy bool) {
	a.setGitCheckoutBusy(&a.git.gitCheckoutState, busy)
}

func (a *App) setGitWorkingCopyBusy(w *gitWorkingCopy, busy bool) {
	a.setGitCheckoutBusy(&w.gitCheckoutState, busy)
}
