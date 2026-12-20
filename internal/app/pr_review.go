package app

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/prreview"
	"see/internal/reviewstate"
	"see/locales"
)

type reviewFile struct {
	editor.FilePatch
	path, fingerprint string
	adds, dels        int
}
type pullRequestReview struct {
	prReviewPresentation
	numberText                   string
	cancel                       context.CancelFunc
	root, key                    string
	review                       *prreview.Review
	state                        reviewstate.State
	scopes                       [2][]reviewFile
	scope                        int
	scroll                       ui.ScrollState
	jump, msg, event, body, note string
	anchor                       prreview.Draft
	busy, mutating               bool
	viewRevision                 *ui.Signal[uint64]
}

func (v *pullRequestReview) refreshView() {
	bumpGitView(v.viewRevision)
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
		a.trustAsk = true
		a.afterTrust = a.openPullRequestReview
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
		a.trustAsk = true
		a.afterTrust = func() { a.loadPullRequestReview(v) }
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
	ctx, cancel := context.WithCancel(a.wsCtx)
	v.cancel = cancel
	v.busy = true
	v.msg = locales.PrLoading()
	a.safeGo("app/pr_review/loadPullRequestReview", func() {
		r, e := prreview.Load(ctx, v.root, number)
		var s reviewstate.State
		var scopes [2][]reviewFile
		if e == nil {
			s, e = reviewstate.Load(r.URL, strconv.Itoa(r.Number))
		}
		if e == nil {
			scopes[0], e = reviewFiles("full", r.Diff)
		}
		if e == nil {
			scopes[1], e = reviewFiles(r.PreviousSHA, r.IntervalDiff)
		}
		a.post.Post(func() {
			if ctx.Err() != nil {
				return
			}
			defer v.refreshView()
			v.busy = false
			if e != nil {
				v.msg = e.Error()
				return
			}
			v.prReviewPresentation = prReviewPresentation{}
			v.jump = ""
			v.scope = 0
			if r.PreviousSHA != "" && r.IntervalError == "" {
				v.scope = 1
			}
			v.scroll = ui.ScrollState{}
			v.anchor = prreview.Draft{}
			v.note, v.body, v.event = "", "", ""
			v.numberText = strconv.Itoa(r.Number)
			v.review, v.state, v.scopes, v.msg = r, s, scopes, r.IntervalError
		})
	})
}
func (v *pullRequestReview) save() {
	if e := reviewstate.Save(v.review.URL, strconv.Itoa(v.review.Number), v.state); e != nil {
		v.msg = e.Error()
	}
}
func (a *App) submitPullRequestReview(v *pullRequestReview) {
	if !a.workspaceTrusted() || v.busy || v.review == nil {
		return
	}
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
		drafts = append(drafts, prreview.Draft{Path: d.Path, Line: d.Line, Side: d.Side, Body: d.Body})
	}
	event, body, r := v.event, v.body, v.review
	v.busy, v.mutating = true, true
	v.event = ""
	ctx, cancel := context.WithCancel(a.wsCtx)
	v.cancel = cancel
	a.safeGo("app/pr_review/submitPullRequestReview", func() {
		e := r.Submit(ctx, event, body, drafts)
		a.post.Post(func() {
			v.busy, v.mutating = false, false
			if e != nil {
				v.msg = e.Error()
				return
			}
			v.state.Drafts = nil
			v.msg = locales.PrSubmitted()
			v.save()
			v.body = ""
		})
	})
}

func (a *App) setPRResolved(v *pullRequestReview, t prreview.Thread) {
	if !a.workspaceTrusted() || v.busy || v.review == nil {
		return
	}
	v.busy, v.mutating = true, true
	r := v.review
	ctx, cancel := context.WithCancel(a.wsCtx)
	v.cancel = cancel
	a.safeGo("app/pr_review/setPRResolved", func() {
		e := r.SetResolved(ctx, t.ID, !t.IsResolved)
		a.post.Post(func() {
			v.busy, v.mutating = false, false
			if e != nil {
				v.msg = e.Error()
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

func (v *pullRequestReview) viewKey(path string) string {
	if v.scope == 0 {
		return path
	}
	return "interval:" + v.review.PreviousSHA + "\x00" + path
}
