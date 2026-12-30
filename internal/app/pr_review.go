package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
	"see/internal/github"
	"see/internal/reviewstate"
	"see/locales"
)

// prReviewLoad, prReviewSubmit, and prReviewSetResolved call the real GitHub
// client in production; tests swap them to avoid network/gh calls.
var (
	prReviewLoadTimeout     = 30 * time.Second
	prReviewMutationTimeout = 30 * time.Second
	prReviewLoad            func(context.Context, string, int) (*github.Review, error)
	prReviewLoadByRepo      = func(ctx context.Context, client *github.Client, repo github.RepoRef, number int) (*github.Review, error) {
		return client.LoadPullRequest(ctx, repo, number)
	}
	prReviewSubmit      func(context.Context, *github.Review, string, string, []github.Draft) error
	prReviewSetResolved func(context.Context, *github.Review, string, bool) error
	prReviewReply       func(context.Context, *github.Review, string, string) (github.Comment, error)
	prReviewCommitDiff  func(context.Context, *github.Review, string) (string, error)
)

func (a *App) allWorkspaceRoots() []string {
	seen := make(map[string]bool)
	var roots []string
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			roots = append(roots, p)
		}
	}
	add(a.root)
	add(a.git.root)
	for _, f := range a.workspaceFolders {
		add(f.Path)
	}
	return roots
}

func (a *App) githubClient() *github.Client {
	if a.github.client == nil {
		root := a.git.root
		if root == "" {
			root = a.root
		}
		a.github.client = github.NewClient(root, github.WithWorkspaceRootsFunc(a.allWorkspaceRoots))
	}
	return a.github.client
}

func (a *App) cancelAllPRReviewTabs() {
	for _, g := range a.groups() {
		for _, d := range g.diffs {
			if d != nil && d.review != nil {
				v := d.review
				v.loadSeq++
				v.mutationSeq++
				v.commitSeq++
				if v.cancel != nil {
					v.cancel()
					v.cancel = nil
				}
				v.busy = false
				v.mutating = false
				v.refreshView()
			}
		}
	}
}

func (a *App) clearGitHubClient() {
	if a.github.client != nil {
		a.github.client.ClearAll()
		a.github.client = nil
	}
	a.resetPRNavigator()
}

func (a *App) reclaimGitHubCaches() {
	if a.github.client != nil {
		a.github.client.ClearCaches()
	}
}

func loadWorkspacePullRequest(ctx context.Context, client *github.Client, dir string, number int) (*github.Review, error) {
	if client == nil {
		client = github.NewClient(dir)
	}
	repo, err := resolveGitHubRepoForDir(ctx, dir, "")
	if err != nil {
		return nil, err
	}
	if number == 0 {
		branch := ""
		if out, err := git.Command(ctx, dir, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
			branch = strings.TrimSpace(string(out))
		}
		number, err = client.FindPRNumberForBranch(ctx, repo, branch)
		if err != nil {
			return nil, err
		}
	}
	return client.LoadPullRequest(ctx, repo, number)
}

func resolveGitHubRepoForDir(ctx context.Context, dir, upstream string) (github.RepoRef, error) {
	targets := git.RemoteTargets(ctx, dir, upstream)
	for _, t := range targets {
		if ref, err := github.ParseRepoURL(t.FetchURL); err == nil && ref.Valid() {
			return ref, nil
		}
		if ref, err := github.ParseRepoURL(t.WebURL); err == nil && ref.Valid() {
			return ref, nil
		}
	}
	return github.RepoRef{}, fmt.Errorf("no GitHub remote found in repository")
}

func isRepoLocalToDir(ctx context.Context, dir string, target github.RepoRef) bool {
	if dir == "" || !target.Valid() {
		return false
	}
	for _, t := range git.RemoteTargets(ctx, dir, "") {
		if ref, err := github.ParseRepoURL(t.FetchURL); err == nil &&
			strings.EqualFold(ref.Host, target.Host) &&
			strings.EqualFold(ref.FullName(), target.FullName()) {
			return true
		}
	}
	return false
}

type reviewFile struct {
	editor.FilePatch
	path, fingerprint string
	adds, dels        int
	diff              *editor.DiffState
}
type pullRequestReview struct {
	prReviewPresentation
	numberText                   string
	cancel                       context.CancelFunc
	loadSeq                      uint64
	mutationSeq                  uint64
	inspectSeq                   uint64
	root, key                    string
	repo                         github.RepoRef
	externalRepo                 bool
	stack                        prStackState
	review                       *github.Review
	state                        reviewstate.State
	stateCorrupt                 bool
	scopes                       [2][]reviewFile
	scope                        int
	commitIndex                  int // 0 = scope 0/1, 1..N = PR commit index-1
	commitFiles                  map[string][]reviewFile
	commitSeq                    uint64
	scroll                       ui.ScrollState
	jump, msg, event, body, note string
	anchor                       github.Draft
	busy, mutating               bool
	viewRevision                 *ui.Signal[uint64]
}

func (v *pullRequestReview) revisionSignal() *ui.Signal[uint64] {
	if v.viewRevision == nil {
		v.viewRevision = ui.NewSignal(uint64(0))
	}
	return v.viewRevision
}

func (v *pullRequestReview) navRevisionSignal() *ui.Signal[uint64] {
	if v.navRevision == nil {
		v.navRevision = ui.NewSignal(uint64(0))
	}
	return v.navRevision
}

func (v *pullRequestReview) refreshView() {
	bumpGitView(v.revisionSignal())
}

func (v *pullRequestReview) refreshNav() {
	bumpGitView(v.navRevisionSignal())
}

// mutate applies a UI or domain state change to the PR review container and
// notifies subscribed views automatically.
func (v *pullRequestReview) mutate(fn func()) {
	fn()
	v.refreshView()
}

// mutateNav applies a navigation-only change (filter or folder fold) without
// rebuilding the full PR review document.
func (v *pullRequestReview) mutateNav(fn func()) {
	fn()
	v.refreshNav()
}

func (v *pullRequestReview) setMessage(msg string) {
	v.mutate(func() { v.msg = msg })
}

func reviewFiles(scope, raw string) ([]reviewFile, error) {
	patches, e := editor.ParsePatch(raw)
	if e != nil {
		return nil, e
	}
	var files []reviewFile
	for _, p := range patches {
		path := p.NewName
		if path == "" {
			path = p.OldName
		}
		b, _ := json.Marshal(p)
		f := reviewFile{FilePatch: p, path: path, fingerprint: reviewstate.Fingerprint(scope, string(b))}
		for _, h := range p.Hunks {
			for _, l := range h.Lines {
				if strings.HasPrefix(l, "+") {
					f.adds++
				} else if strings.HasPrefix(l, "-") {
					f.dels++
				}
			}
		}
		files = append(files, f)
	}
	return files, nil
}
func (a *App) openPullRequestReview() {
	g := a.focus
	if g == nil || a.wsCtx == nil {
		return
	}
	if !a.workspaceTrusted() {
		a.requestTrust(a.openPullRequestReview)
		return
	}
	root := a.git.root
	if root == "" {
		root = a.root
	}
	key := diffTabPrefix + "pr-review:" + root
	for _, owner := range a.groups() {
		if owner.diffs[key] != nil {
			a.activateIn(owner, key)
			return
		}
	}
	v := &pullRequestReview{root: root, key: key}
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	g.diffs[key] = &gitDiffTab{name: locales.PrTabTitle(), review: v}
	g.addTab(key, len(g.order))
	a.activateIn(g, key)
	a.loadPullRequestReview(v)
}
func prTabKeyForRef(repo github.RepoRef, number int) string {
	return diffTabPrefix + "pr-review:" + repo.Host + "/" + repo.FullName() + "/pr:" + strconv.Itoa(number)
}

func (a *App) openPullRequestByRef(repo github.RepoRef, number int) {
	g := a.focus
	if g == nil || a.wsCtx == nil || !repo.Valid() || number < 1 {
		return
	}
	if !a.workspaceTrusted() {
		a.requestTrust(func() { a.openPullRequestByRef(repo, number) })
		return
	}
	root := a.git.root
	if root == "" {
		root = a.root
	}
	key := prTabKeyForRef(repo, number)
	for _, owner := range a.groups() {
		if owner.diffs[key] != nil {
			a.activateIn(owner, key)
			a.bumpPRNavList()
			return
		}
	}
	v := &pullRequestReview{
		root:       root,
		key:        key,
		repo:       repo,
		numberText: strconv.Itoa(number),
	}
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	g.diffs[key] = &gitDiffTab{name: fmt.Sprintf("PR #%d", number), review: v}
	g.addTab(key, len(g.order))
	a.activateIn(g, key)
	a.bumpPRNavList()
	a.loadPullRequestReview(v)
}

func (a *App) openPullRequestByURL(raw string) error {
	repo, number, err := github.ParsePRURL(raw)
	if err != nil {
		return err
	}
	a.openPullRequestByRef(repo, number)
	return nil
}

func (a *App) loadPullRequestReview(v *pullRequestReview) {
	defer v.refreshView()
	if v.mutating {
		return
	}
	if !a.workspaceTrusted() {
		a.requestTrust(func() { a.loadPullRequestReview(v) })
		return
	}
	number := 0
	targetRepo := v.repo
	if raw := strings.TrimSpace(v.numberText); raw != "" {
		if strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://") {
			parsedRepo, parsedNum, err := github.ParsePRURL(raw)
			if err != nil {
				v.msg = err.Error()
				return
			}
			targetRepo = parsedRepo
			number = parsedNum
		} else {
			n, e := strconv.Atoi(strings.TrimPrefix(raw, "#"))
			if e != nil || n < 1 {
				v.msg = locales.PrPositiveNumber()
				return
			}
			number = n
		}
	}
	if v.cancel != nil {
		v.cancel()
	}
	v.loadSeq++
	seq, gen := v.loadSeq, a.gen
	hadTab := a.hasPRReviewTab(v)
	parent := a.wsCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, prReviewLoadTimeout)
	v.cancel = cancel
	v.busy = true
	v.msg = locales.PrLoading()
	loadHook := prReviewLoad
	loadByRepo := prReviewLoadByRepo
	client := a.githubClient()
	a.safeGo("app/pr_review/loadPullRequestReview", func() {
		defer cancel()
		var r *github.Review
		var e error
		switch {
		case targetRepo.Valid() && number > 0 && loadHook == nil:
			r, e = loadByRepo(ctx, client, targetRepo, number)
		case loadHook != nil:
			r, e = loadHook(ctx, v.root, number)
		default:
			r, e = loadWorkspacePullRequest(ctx, client, v.root, number)
		}
		external := false
		if e == nil && r != nil {
			if !r.Repo.Valid() && r.URL != "" {
				if parsed, _, perr := github.ParsePRURL(r.URL); perr == nil {
					r.Repo = parsed
				}
			}
			if targetRepo.Valid() && !r.Repo.Valid() {
				r.Repo = targetRepo
			}
			if r.Repo.Valid() && v.root != "" {
				external = !isRepoLocalToDir(ctx, v.root, r.Repo)
			}
		}
		var s reviewstate.State
		var stateErr error
		var scopes [2][]reviewFile
		if e == nil {
			s, stateErr = reviewstate.Load(r.URL, strconv.Itoa(r.Number))
			if stateErr != nil {
				s = reviewstate.State{Viewed: map[string]string{}}
			}
		}
		if e == nil {
			scopes[0], e = reviewFiles("full", r.Diff)
		}
		if e == nil {
			scopes[1], e = reviewFiles(r.PreviousSHA, r.IntervalDiff)
		}
		ctxErr := ctx.Err()
		a.post.Post(func() {
			if a.gen != gen || v.loadSeq != seq || !a.workspaceTrusted() || (hadTab && !a.hasPRReviewTab(v)) {
				return
			}
			v.cancel = nil
			defer v.refreshView()
			v.busy = false
			if errors.Is(ctxErr, context.DeadlineExceeded) || errors.Is(e, context.DeadlineExceeded) {
				if v.review != nil {
					v.choosing = true
				}
				v.msg = "Timed out loading pull request."
				return
			}
			if ctxErr != nil {
				return
			}
			if e != nil {
				v.msg = e.Error()
				return
			}
			v.prReviewPresentation = prReviewPresentation{}
			v.jump = ""
			v.scope = 0
			v.commitIndex = 0
			v.commitFiles = nil
			if r.PreviousSHA != "" && r.IntervalError == "" {
				v.scope = 1
			}
			v.scroll = ui.ScrollState{}
			v.anchor = github.Draft{}
			v.note, v.body, v.event = "", "", ""
			v.numberText = strconv.Itoa(r.Number)
			if r.Repo.Valid() {
				v.repo = r.Repo
			}
			v.externalRepo = external
			v.stateCorrupt = stateErr != nil
			msg := r.IntervalError
			if stateErr != nil {
				msg = stateErr.Error()
			}
			v.review, v.state, v.scopes, v.msg = r, s, scopes, msg
			if v.stack.hasStack() {
				v.snapshotCurrentLayer()
				v.applyPendingStackThreadJump()
			}
		})
	})
}

func (a *App) cancelPullRequestReviewLoad(v *pullRequestReview) {
	if v == nil || !v.busy || v.mutating {
		return
	}
	v.loadSeq++
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
	v.busy = false
	v.msg = ""
	if v.review != nil {
		v.choosing = true
	}
	v.refreshView()
}

func (a *App) cancelPullRequestReviewMutation(v *pullRequestReview) {
	if v == nil || !v.busy || !v.mutating {
		return
	}
	v.mutationSeq++
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
	v.busy = false
	v.mutating = false
	v.msg = "Request canceled. The update may still have reached GitHub; refresh to verify before retrying."
	v.refreshView()
}

func (a *App) hasPRReviewTab(v *pullRequestReview) bool {
	if v == nil || v.key == "" {
		return false
	}
	for _, g := range a.groups() {
		if d := g.diffs[v.key]; d != nil && d.review == v {
			return true
		}
	}
	return false
}

func (a *App) savePRReviewState(v *pullRequestReview) {
	if v == nil || v.review == nil {
		return
	}
	a.saveReviewStateAsync(v.review.URL, strconv.Itoa(v.review.Number), v.state, v.stateCorrupt, func(msg string) {
		v.msg = msg
		v.refreshView()
	})
	v.refreshView()
}
func (a *App) submitPullRequestReview(v *pullRequestReview) {
	if !a.workspaceTrusted() || v.busy || v.review == nil {
		return
	}
	defer v.refreshView()
	if v.event == "REQUEST_CHANGES" && strings.TrimSpace(v.body) == "" {
		v.msg = locales.PrDescribeChanges()
		return
	}
	if v.event == "COMMENT" && strings.TrimSpace(v.body) == "" && len(v.state.Drafts) == 0 {
		v.msg = locales.PrMissingComment()
		return
	}
	var drafts []github.Draft
	for _, d := range v.state.Drafts {
		if d.HeadSHA != v.review.HeadSHA || !reviewAnchorExists(v.scopes[0], d) {
			v.msg = locales.PrStaleDraft()
			return
		}
		drafts = append(drafts, github.Draft{Path: d.Path, StartLine: d.StartLine, Line: d.Line, Side: d.Side, Body: d.Body})
	}
	if v.cancel != nil {
		v.cancel()
	}
	v.mutationSeq++
	seq, gen := v.mutationSeq, a.gen
	hadTab := a.hasPRReviewTab(v)
	event, body, r := v.event, v.body, v.review
	v.busy, v.mutating = true, true
	parent := a.wsCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, prReviewMutationTimeout)
	v.cancel = cancel
	submit := prReviewSubmit
	client := a.githubClient()
	a.safeGo("app/pr_review/submitPullRequestReview", func() {
		defer cancel()
		var e error
		if submit != nil {
			e = submit(ctx, r, event, body, drafts)
		} else {
			e = client.SubmitReview(ctx, r, event, body, drafts)
		}
		ctxErr := ctx.Err()
		a.post.Post(func() {
			if a.gen != gen || v.mutationSeq != seq || (hadTab && !a.hasPRReviewTab(v)) {
				return
			}
			v.cancel = nil
			defer v.refreshView()
			v.busy, v.mutating = false, false
			if errors.Is(ctxErr, context.DeadlineExceeded) || errors.Is(e, context.DeadlineExceeded) {
				v.msg = "Timed out submitting pull request review. Check GitHub before retrying."
				return
			}
			if ctxErr != nil {
				return
			}
			if e != nil {
				v.msg = e.Error()
				return
			}
			v.state.Drafts = nil
			v.event = ""
			v.body = ""
			v.submitting = false
			v.msg = locales.PrSubmitted()
			a.savePRReviewState(v)
			a.invalidatePRNavAfterMutation(r.Repo)
		})
	})
}

func (a *App) setPRResolved(v *pullRequestReview, t github.Thread) {
	if !a.workspaceTrusted() || v.busy || v.review == nil {
		return
	}
	defer v.refreshView()
	if v.cancel != nil {
		v.cancel()
	}
	v.mutationSeq++
	seq, gen := v.mutationSeq, a.gen
	hadTab := a.hasPRReviewTab(v)
	v.busy, v.mutating = true, true
	r := v.review
	parent := a.wsCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, prReviewMutationTimeout)
	v.cancel = cancel
	setResolved := prReviewSetResolved
	client := a.githubClient()
	a.safeGo("app/pr_review/setPRResolved", func() {
		defer cancel()
		var e error
		if setResolved != nil {
			e = setResolved(ctx, r, t.ID, !t.IsResolved)
		} else {
			e = client.SetThreadResolved(ctx, r, t.ID, !t.IsResolved)
		}
		ctxErr := ctx.Err()
		a.post.Post(func() {
			if a.gen != gen || v.mutationSeq != seq || (hadTab && !a.hasPRReviewTab(v)) {
				return
			}
			v.cancel = nil
			defer v.refreshView()
			v.busy, v.mutating = false, false
			if errors.Is(ctxErr, context.DeadlineExceeded) || errors.Is(e, context.DeadlineExceeded) {
				v.msg = "Timed out updating pull request thread. Check GitHub before retrying."
				return
			}
			if ctxErr != nil {
				return
			}
			if e != nil {
				v.msg = e.Error()
				return
			}
			if v.review != r {
				return
			}
			for i := range r.Threads {
				if r.Threads[i].ID == t.ID {
					r.Threads[i].IsResolved = !t.IsResolved
					break
				}
			}
		})
	})
}

func (a *App) replyPRThread(v *pullRequestReview, t github.Thread, body string) {
	if !a.workspaceTrusted() || v == nil || v.busy || v.review == nil || strings.TrimSpace(body) == "" {
		return
	}
	if v.cancel != nil {
		v.cancel()
	}
	v.mutationSeq++
	seq, gen := v.mutationSeq, a.gen
	hadTab := a.hasPRReviewTab(v)
	r := v.review
	v.busy, v.mutating = true, true
	v.refreshView()
	parent := a.wsCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, prReviewMutationTimeout)
	v.cancel = cancel
	reply := prReviewReply
	client := a.githubClient()
	a.safeGo("app/pr_review/replyPRThread", func() {
		defer cancel()
		var comment github.Comment
		var e error
		if reply != nil {
			comment, e = reply(ctx, r, t.ID, body)
		} else {
			comment, e = client.ReplyThread(ctx, r, t.ID, body)
		}
		ctxErr := ctx.Err()
		a.post.Post(func() {
			if a.gen != gen || v.mutationSeq != seq || (hadTab && !a.hasPRReviewTab(v)) {
				return
			}
			v.cancel = nil
			defer v.refreshView()
			v.busy, v.mutating = false, false
			if errors.Is(ctxErr, context.DeadlineExceeded) || errors.Is(e, context.DeadlineExceeded) {
				v.msg = "Timed out replying to discussion. Refresh to verify."
				return
			}
			if ctxErr != nil {
				return
			}
			if e != nil {
				v.msg = e.Error()
				return
			}
			for i := range r.Threads {
				if r.Threads[i].ID == t.ID {
					r.Threads[i].Comments = append(r.Threads[i].Comments, comment)
					break
				}
			}
			if v.replyDrafts != nil {
				delete(v.replyDrafts, t.ID)
			}
			if v.replySigs != nil {
				if sig := v.replySigs[t.ID]; sig != nil {
					sig.Set("")
				}
			}
		})
	})
}

// GitHub accepts coordinates from the full PR patch, not a previous review's left side.
func reviewAnchorExists(files []reviewFile, d reviewstate.Draft) bool {
	for _, f := range files {
		if f.path != d.Path {
			continue
		}
		for _, h := range f.Hunks {
			old, newLine := h.OldStart, h.NewStart
			for _, line := range h.Lines {
				if len(line) == 0 {
					continue
				}
				switch line[0] {
				case ' ', '+', '-':
				default:
					continue
				}
				if line[0] != '+' {
					if d.Side == "LEFT" && old == d.Line {
						return true
					}
					old++
				}
				if line[0] != '-' {
					if d.Side == "RIGHT" && newLine == d.Line {
						return true
					}
					newLine++
				}
			}
		}
	}
	return false
}

func (v *pullRequestReview) activeFiles() []reviewFile {
	if v == nil {
		return nil
	}
	if v.stack.overviewMode {
		return v.stackFilteredOverviewFiles()
	}
	if v.review != nil && v.commitIndex > 0 && v.commitIndex <= len(v.review.Commits) {
		sha := v.review.Commits[v.commitIndex-1].SHA
		if v.commitFiles != nil {
			return v.commitFiles[sha]
		}
		return nil
	}
	return v.scopes[v.scope]
}

func (a *App) selectPRCommit(v *pullRequestReview, idx int) {
	if v == nil || v.review == nil {
		return
	}
	if idx <= 0 {
		v.commitIndex = 0
		v.selected = ""
		v.navTree = nil
		v.refreshNav()
		v.refreshView()
		return
	}
	if idx > len(v.review.Commits) {
		return
	}
	v.commitIndex = idx
	v.selected = ""
	v.navTree = nil
	sha := v.review.Commits[idx-1].SHA
	if v.commitFiles != nil {
		if _, ok := v.commitFiles[sha]; ok {
			v.refreshNav()
			v.refreshView()
			return
		}
	}
	v.commitSeq++
	seq, gen := v.commitSeq, a.gen
	r := v.review
	fetch := prReviewCommitDiff
	client := a.githubClient()
	parent := a.wsCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, prReviewLoadTimeout)
	v.refreshView()
	a.safeGo("app/pr_review/selectPRCommit", func() {
		defer cancel()
		var raw string
		var err error
		if fetch != nil {
			raw, err = fetch(ctx, r, sha)
		} else {
			raw, err = client.LoadCommitDiff(ctx, r.Repo, sha)
		}
		var parsed []reviewFile
		if err == nil {
			parsed, err = reviewFiles("commit:"+sha, raw)
		}
		a.post.Post(func() {
			if a.gen != gen || v.commitSeq != seq || v.review != r || !a.workspaceTrusted() {
				return
			}
			if err != nil {
				v.msg = err.Error()
				v.refreshView()
				return
			}
			if v.commitFiles == nil {
				v.commitFiles = map[string][]reviewFile{}
			}
			v.commitFiles[sha] = parsed
			v.navTree = nil
			v.refreshNav()
			v.refreshView()
		})
	})
}

func (v *pullRequestReview) viewKey(path string) string {
	if v.stack.overviewMode {
		return "stack\x00" + path
	}
	if v.review != nil && v.commitIndex > 0 && v.commitIndex <= len(v.review.Commits) {
		return "commit:" + v.review.Commits[v.commitIndex-1].SHA + "\x00" + path
	}
	if v.scope == 0 {
		return path
	}
	return "interval:" + v.review.PreviousSHA + "\x00" + path
}
