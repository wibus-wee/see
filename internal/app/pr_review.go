package app

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/prreview"
	"see/internal/reviewstate"
	"see/locales"
)

// prReviewLoad, prReviewSubmit, and prReviewSetResolved call the real prreview
// methods in production; tests swap them to avoid spawning gh.
var (
	prReviewLoadTimeout     = 30 * time.Second
	prReviewMutationTimeout = 30 * time.Second
	prReviewLoad            = prreview.Load
	prReviewSubmit          = func(ctx context.Context, r *prreview.Review, event, body string, comments []prreview.Draft) error {
		return r.Submit(ctx, event, body, comments)
	}
	prReviewSetResolved = func(ctx context.Context, r *prreview.Review, id string, resolved bool) error {
		return r.SetResolved(ctx, id, resolved)
	}
	prReviewReply = func(ctx context.Context, r *prreview.Review, id, body string) (prreview.Comment, error) {
		return r.ReplyThread(ctx, id, body)
	}
	prReviewCommitDiff = func(ctx context.Context, r *prreview.Review, sha string) (string, error) {
		return r.CommitDiff(ctx, sha)
	}
)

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
	review                       *prreview.Review
	state                        reviewstate.State
	stateCorrupt                 bool
	scopes                       [2][]reviewFile
	scope                        int
	commitIndex                  int // 0 = scope 0/1, 1..N = PR commit index-1
	commitFiles                  map[string][]reviewFile
	commitSeq                    uint64
	scroll                       ui.ScrollState
	jump, msg, event, body, note string
	anchor                       prreview.Draft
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
	if raw := strings.TrimSpace(v.numberText); raw != "" {
		n, e := strconv.Atoi(strings.TrimPrefix(raw, "#"))
		if e != nil || n < 1 {
			v.msg = locales.PrPositiveNumber()
			return
		}
		number = n
	}
	if v.cancel != nil {
		v.cancel()
	}
	v.loadSeq++
	seq := v.loadSeq
	parent := a.wsCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, prReviewLoadTimeout)
	v.cancel = cancel
	v.busy = true
	v.msg = locales.PrLoading()
	load := prReviewLoad
	a.safeGo("app/pr_review/loadPullRequestReview", func() {
		defer cancel()
		r, e := load(ctx, v.root, number)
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
			if v.loadSeq != seq {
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
			v.anchor = prreview.Draft{}
			v.note, v.body, v.event = "", "", ""
			v.numberText = strconv.Itoa(r.Number)
			v.stateCorrupt = stateErr != nil
			msg := r.IntervalError
			if stateErr != nil {
				msg = stateErr.Error()
			}
			v.review, v.state, v.scopes, v.msg = r, s, scopes, msg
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
	var drafts []prreview.Draft
	for _, d := range v.state.Drafts {
		if d.HeadSHA != v.review.HeadSHA || !reviewAnchorExists(v.scopes[0], d) {
			v.msg = locales.PrStaleDraft()
			return
		}
		drafts = append(drafts, prreview.Draft{Path: d.Path, StartLine: d.StartLine, Line: d.Line, Side: d.Side, Body: d.Body})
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
	a.safeGo("app/pr_review/submitPullRequestReview", func() {
		defer cancel()
		e := submit(ctx, r, event, body, drafts)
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
		})
	})
}

func (a *App) setPRResolved(v *pullRequestReview, t prreview.Thread) {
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
	a.safeGo("app/pr_review/setPRResolved", func() {
		defer cancel()
		e := setResolved(ctx, r, t.ID, !t.IsResolved)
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

func (a *App) replyPRThread(v *pullRequestReview, t prreview.Thread, body string) {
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
	a.safeGo("app/pr_review/replyPRThread", func() {
		defer cancel()
		comment, e := reply(ctx, r, t.ID, body)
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
	parent := a.wsCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, prReviewLoadTimeout)
	v.refreshView()
	a.safeGo("app/pr_review/selectPRCommit", func() {
		defer cancel()
		raw, err := fetch(ctx, r, sha)
		var parsed []reviewFile
		if err == nil {
			parsed, err = reviewFiles("commit:"+sha, raw)
		}
		a.post.Post(func() {
			if a.gen != gen || v.commitSeq != seq || v.review != r {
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
	if v.review != nil && v.commitIndex > 0 && v.commitIndex <= len(v.review.Commits) {
		return "commit:" + v.review.Commits[v.commitIndex-1].SHA + "\x00" + path
	}
	if v.scope == 0 {
		return path
	}
	return "interval:" + v.review.PreviousSHA + "\x00" + path
}
