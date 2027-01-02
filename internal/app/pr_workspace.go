package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"see/internal/github"
	"see/internal/reviewstate"
	"see/locales"
)

const prDiffFilesAtOnce = 20

type prReviewPresentation struct {
	readerScroll                                     *ui.ScrollState
	inspectorScroll                                  *ui.ScrollState
	inspectorTab                                     string
	inspectorHidden                                  bool
	flatFiles                                        bool
	fileFilter                                       string
	navTree                                          []*pathTreeNode[reviewFile]
	navFilter                                        string
	navScope                                         int
	navCommit                                        int
	navUnviewed                                      bool
	navRevision                                      *ui.Signal[uint64]
	folderClosed                                     map[string]bool
	selected, confirmThread, jumpThread, jumpDraft   string
	jumpHunkFile                                     string
	jumpHunkIdx                                      int
	editingDraftID                                   string
	replyDrafts                                      map[string]string
	replySigs                                        map[string]*ui.Signal[string]
	noteSig                                          *ui.Signal[string]
	expanded                                         map[string]bool
	shown                                            int
	singleFile                                       bool
	unviewedOnly                                     bool
	scopeOpen                                        *ui.Signal[bool]
	breadcrumbOpen                                   *ui.Signal[bool]
	choosing, submitting, draftsOpen, showNavigation bool
}

func (v *pullRequestReview) setSingleFile(on bool) {
	v.singleFile = on
	files := v.activeFiles()
	if on && v.selected == "" && len(files) > 0 {
		v.selected = files[0].path
	}
	v.refreshView()
}

func (v *pullRequestReview) revealPath(path string) {
	if path == "" {
		return
	}
	v.selected = path
	v.jump = path
	v.jumpThread = ""
	v.jumpDraft = ""
	v.jumpHunkFile = ""
	if v.expanded == nil {
		v.expanded = map[string]bool{}
	}
	v.expanded["\x00fold:"+path] = false
	for i, f := range v.activeFiles() {
		if f.path == path {
			if v.shown == 0 {
				v.shown = prDiffFilesAtOnce
			}
			v.shown = max(v.shown, i+1)
			break
		}
	}
}

func (a *App) jumpToPRFile(v *pullRequestReview, path string) {
	if v == nil || path == "" {
		return
	}
	v.mutate(func() {
		if v.unviewedOnly {
			for _, f := range v.activeFiles() {
				if f.path == path && v.isFileViewed(f) {
					v.unviewedOnly = false
					v.navTree = nil
					break
				}
			}
		}
		v.revealPath(path)
		if v.singleFile {
			files := v.activeFiles()
			for i := range files {
				if files[i].path == path && files[i].diff != nil {
					files[i].diff.SetScrollY(0)
					break
				}
			}
		}
	})
	v.refreshNav()
	a.recordWakaTime(a.reviewActivityPath(v, path), true, false)
}

func (a *App) jumpToPRThread(v *pullRequestReview, t github.Thread) {
	if v == nil || t.ID == "" {
		return
	}
	v.mutate(func() {
		if v.commitIndex > 0 {
			v.commitIndex = 0
			v.navTree = nil
		}
		if v.scope != 0 && t.DiffSide != "RIGHT" {
			v.scope = 0
			v.navTree = nil
		}
		if v.unviewedOnly {
			for _, f := range v.activeFiles() {
				if f.path == t.Path && v.isFileViewed(f) {
					v.unviewedOnly = false
					v.navTree = nil
					break
				}
			}
		}
		v.revealPath(t.Path)
		v.jump = ""
		v.jumpThread = t.ID
		v.expanded[t.ID] = true
	})
	v.refreshNav()
}

func (a *App) jumpToPRDraft(v *pullRequestReview, dr reviewstate.Draft) {
	if v == nil || dr.Path == "" {
		return
	}
	v.mutate(func() {
		if v.commitIndex > 0 {
			v.commitIndex = 0
			v.navTree = nil
		}
		if v.scope != 0 && dr.Side != "RIGHT" {
			v.scope = 0
			v.navTree = nil
		}
		if v.unviewedOnly {
			for _, f := range v.activeFiles() {
				if f.path == dr.Path && v.isFileViewed(f) {
					v.unviewedOnly = false
					v.navTree = nil
					break
				}
			}
		}
		v.revealPath(dr.Path)
		if v.review != nil && dr.HeadSHA == v.review.HeadSHA {
			v.jump = ""
			v.jumpDraft = dr.ID
		}
	})
	v.refreshNav()
}

func (a *App) editPRDraft(v *pullRequestReview, dr reviewstate.Draft) {
	if v == nil {
		return
	}
	a.jumpToPRDraft(v, dr)
	v.mutate(func() {
		v.editingDraftID = dr.ID
		v.anchor = github.Draft{Path: dr.Path, StartLine: dr.StartLine, Line: dr.Line, Side: dr.Side}
		v.setNote(dr.Body)
		v.draftsOpen = false
	})
}

func (v *pullRequestReview) unresolvedThreadCount() int {
	if v == nil {
		return 0
	}
	if v.stack.overviewMode {
		if v.stack.overview != nil {
			return len(v.stack.overview.Threads)
		}
		return 0
	}
	if v.review == nil {
		return 0
	}
	n := 0
	for _, t := range v.review.Threads {
		if !t.IsResolved {
			n++
		}
	}
	return n
}

func (v *pullRequestReview) openThreadsForPath(path string) int {
	if v == nil || path == "" {
		return 0
	}
	if v.stack.overviewMode {
		if v.stack.overview == nil {
			return 0
		}
		n := 0
		for _, st := range v.stack.overview.Threads {
			if st.Thread.Path == path && !st.Thread.IsResolved {
				n++
			}
		}
		return n
	}
	if v.review == nil {
		return 0
	}
	n := 0
	for _, t := range v.review.Threads {
		if t.Path == path && !t.IsResolved {
			n++
		}
	}
	return n
}

func (v *pullRequestReview) noteSignal() *ui.Signal[string] {
	if v.noteSig == nil {
		v.noteSig = ui.NewSignal(v.note)
	}
	return v.noteSig
}

func (v *pullRequestReview) setNote(text string) {
	v.note = text
	if v.noteSig != nil {
		v.noteSig.Set(text)
	}
}

func (v *pullRequestReview) replySignal(threadID string) *ui.Signal[string] {
	if v.replySigs == nil {
		v.replySigs = map[string]*ui.Signal[string]{}
	}
	if sig := v.replySigs[threadID]; sig != nil {
		return sig
	}
	sig := ui.NewSignal(v.replyDrafts[threadID])
	v.replySigs[threadID] = sig
	return sig
}

func (v *pullRequestReview) visibleIndices() []int {
	files := v.activeFiles()
	if !v.unviewedOnly {
		idx := make([]int, len(files))
		for i := range files {
			idx[i] = i
		}
		return idx
	}
	var idx []int
	for i, f := range files {
		if !v.isFileViewed(f) {
			idx = append(idx, i)
		}
	}
	return idx
}

func (v *pullRequestReview) activeFileIndex() int {
	files := v.activeFiles()
	if len(files) == 0 {
		return -1
	}
	for i, f := range files {
		if f.path == v.selected {
			if !v.unviewedOnly || !v.isFileViewed(f) {
				return i
			}
			break
		}
	}
	if vis := v.visibleIndices(); len(vis) > 0 {
		return vis[0]
	}
	return 0
}

func (v *pullRequestReview) viewedCount() (int, int) {
	files := v.activeFiles()
	viewed := 0
	for _, f := range files {
		if v.isFileViewed(f) {
			viewed++
		}
	}
	return viewed, len(files)
}

func (v *pullRequestReview) nextUnviewedPath(after string) string {
	files := v.activeFiles()
	if len(files) == 0 {
		return ""
	}
	start := -1
	for i, f := range files {
		if f.path == after {
			start = i
			break
		}
	}
	for off := 1; off <= len(files); off++ {
		f := files[(start+off)%len(files)]
		if !v.isFileViewed(f) {
			return f.path
		}
	}
	return ""
}

func (a *App) setPRFileViewed(v *pullRequestReview, f reviewFile, on, advance bool) {
	if v.expanded == nil {
		v.expanded = map[string]bool{}
	}
	if v.stack.overviewMode {
		if on {
			if v.stack.overviewViewed == nil {
				v.stack.overviewViewed = map[string]string{}
			}
			v.stack.overviewViewed[f.path] = f.fingerprint
			v.expanded["\x00fold:"+f.path] = true
		} else {
			delete(v.stack.overviewViewed, f.path)
			v.expanded["\x00fold:"+f.path] = false
		}
		if on && advance {
			if next := v.nextUnviewedPath(f.path); next != "" {
				v.revealPath(next)
			}
		}
		v.navTree = nil
		v.refreshNav()
		v.refreshView()
		return
	}
	key := v.viewKey(f.path)
	if on {
		if v.state.Viewed == nil {
			v.state.Viewed = map[string]string{}
		}
		v.state.Viewed[key] = f.fingerprint
		v.expanded["\x00fold:"+f.path] = true
	} else {
		delete(v.state.Viewed, key)
		v.expanded["\x00fold:"+f.path] = false
	}
	a.savePRReviewState(v)
	if on && advance {
		if next := v.nextUnviewedPath(f.path); next != "" {
			v.revealPath(next)
		}
	}
	v.navTree = nil
	v.refreshNav()
	v.refreshView()
}

func prText(key string) string { return locales.Catalog.Format(i18n.Locale(), key, nil) }

func prCaption(text string) {
	ui.Text(text).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(mutedColor), s.SingleLine(true))
}

func (a *App) pullRequestReviewContent(g *group, v *pullRequestReview) {
	ui.DynamicOn(v.revisionSignal().Get, func(uint64) { a.pullRequestReviewPage(g, v) })
}

func (v *pullRequestReview) hasLoadedContent() bool {
	if v == nil {
		return false
	}
	if v.stack.overviewMode {
		return v.stack.overview != nil
	}
	return v.review != nil
}

func (a *App) prCancelAction(v *pullRequestReview) {
	if v.mutating {
		a.cancelPullRequestReviewMutation(v)
		return
	}
	a.cancelPullRequestReviewLoad(v)
}

func (a *App) prProgressBar() {
	p := colors()
	ui.ProgressBar(-1.0).Key("pr-progress-bar").Style(
		s.Width(s.Fill), s.Height(2), s.Radius(0),
		s.Background(p.Hairline), s.TextColor(s.Palette.Accent), s.NoShrink(true),
	)
}

func (a *App) prSummaryForNumber(repo github.RepoRef, number int) (github.PullRequestSummary, bool) {
	if number < 1 {
		return github.PullRequestSummary{}, false
	}
	list := a.currentPRList()
	if list == nil || (repo.Valid() && list.Repo.Valid() && list.Repo != repo) {
		return github.PullRequestSummary{}, false
	}
	for _, pr := range list.Open {
		if pr.Number == number {
			return pr, true
		}
	}
	for _, pr := range list.Closed {
		if pr.Number == number {
			return pr, true
		}
	}
	return github.PullRequestSummary{}, false
}

func (a *App) prLoadingContext(v *pullRequestReview) (*ui.SVG, string, string) {
	repoLabel := ""
	if v.repo.Valid() {
		repoLabel = v.repo.FullName()
	} else if v.review != nil && v.review.Repo.Valid() {
		repoLabel = v.review.Repo.FullName()
	}
	joinMeta := func(branch string) string {
		switch {
		case repoLabel != "" && branch != "":
			return repoLabel + " · " + branch
		case repoLabel != "":
			return repoLabel
		default:
			return branch
		}
	}
	if v.stack.overviewMode && v.stack.hasStack() {
		rootPR := v.stack.path[0]
		tipPR := v.stack.path[len(v.stack.path)-1]
		title := fmt.Sprintf("Stack #%d (%d)", rootPR.Number, len(v.stack.path))
		branch := ""
		if tipPR.HeadRefName != "" && rootPR.BaseRefName != "" {
			branch = tipPR.HeadRefName + " → " + rootPR.BaseRefName
		}
		return icons.Worktree, title, joinMeta(branch)
	}

	num := 0
	if v.review != nil && v.review.Number > 0 {
		num = v.review.Number
	} else if raw := strings.TrimPrefix(strings.TrimSpace(v.numberText), "#"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			num = parsed
		}
	}
	if v.stack.hasStack() && num > 0 {
		for _, pr := range v.stack.path {
			if pr.Number == num {
				title := fmt.Sprintf("#%d · %s", pr.Number, pr.Title)
				branch := ""
				if pr.HeadRefName != "" && pr.BaseRefName != "" {
					branch = pr.HeadRefName + " → " + pr.BaseRefName
				}
				return icons.ReviewPR, title, joinMeta(branch)
			}
		}
	}
	if v.review != nil {
		title := fmt.Sprintf("#%d · %s", v.review.Number, v.review.Title)
		branch := ""
		if v.review.HeadRefName != "" && v.review.BaseRefName != "" {
			branch = v.review.HeadRefName + " → " + v.review.BaseRefName
		}
		return icons.ReviewPR, title, joinMeta(branch)
	}
	if num > 0 {
		if summary, ok := a.prSummaryForNumber(v.repo, num); ok {
			title := fmt.Sprintf("#%d · %s", summary.Number, summary.Title)
			branch := ""
			if summary.HeadRefName != "" && summary.BaseRefName != "" {
				branch = summary.HeadRefName + " → " + summary.BaseRefName
			}
			return icons.ReviewPR, title, joinMeta(branch)
		}
		return icons.ReviewPR, fmt.Sprintf("PR #%d", num), joinMeta("")
	}
	return icons.ReviewPR, locales.PrTabTitle(), joinMeta("")
}

func (a *App) prLoadingView(v *pullRequestReview) {
	p := colors()
	icon, title, meta := a.prLoadingContext(v)
	a.prProgressBar()
	ui.Column().Key("pr-loading-state").Style(
		s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center),
		s.Padding(0, 24, 64, 24), s.Gap(8),
	).Children(func() {
		symbolIcon(icon, 28, p.Dim)
		ui.Text(title).Style(
			s.FontSize(14), s.FontWeight(600), s.TextColor(p.Text),
			s.TextAlign(s.Center), s.MaxWidth(480), s.SingleLine(true), s.Ellipsis("…"),
		)
		ui.Row().Style(s.Gap(7), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Spinner().Style(s.FontSize(10))
			ui.Text(prText("prWorking")).Style(s.FontSize(12), s.TextColor(p.Muted), s.SingleLine(true))
		})
		if meta != "" {
			ui.Text(meta).Style(
				s.Font("monospace"), s.FontSize(11), s.TextColor(p.Dim),
				s.TextAlign(s.Center), s.MaxWidth(520), s.SingleLine(true), s.Ellipsis("…"),
			)
		}
		ui.Row().Style(s.Padding(8, 0, 0, 0), s.Justify(s.Center)).Children(func() {
			ui.Button(locales.Cancel()).Style(
				s.Height(26), s.FontSize(12), s.Padding(0, 14), s.Radius(6),
			).OnClick(func() { a.prCancelAction(v) })
		})
	})
}

func (a *App) prInlineBusyChip(v *pullRequestReview) {
	p := colors()
	ui.Row().Key("pr-busy-chip").Style(
		s.Height(26), s.Padding(0, 4, 0, 9), s.Radius(6),
		s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Hairline),
		s.Gap(6), s.Align(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Spinner().Style(s.FontSize(9.5))
		ui.Text(prText("prWorking")).Style(s.FontSize(11.5), s.TextColor(p.Muted), s.SingleLine(true))
		ui.Box().Style(s.Width(1), s.Height(11), s.Background(p.Hairline))
		cancelBtn := ui.ButtonBase().Key("pr-busy-cancel").Style(
			s.Direction(s.Horizontal), s.Height(20), s.Padding(0, 6), s.Radius(4),
			s.Align(s.Center), s.Justify(s.Center), s.Hover(s.Background(p.Pill)),
		).Label(locales.Cancel())
		cancelBtn.Children(func() {
			ui.Text(locales.Cancel()).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(p.Text), s.SingleLine(true))
		})
		cancelBtn.OnClick(func() { a.prCancelAction(v) })
	})
}

func (a *App) prUnavailableView(v *pullRequestReview) {
	p := colors()
	icon, title, meta := a.prLoadingContext(v)
	hasErr := strings.TrimSpace(v.msg) != ""
	emblem, emblemTint := icon, p.Dim
	if hasErr {
		emblem, emblemTint = icons.Warning, prWarningColor()
	}
	ui.Column().Key("pr-unavailable-state").Style(
		s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center),
		s.Padding(0, 24, 64, 24), s.Gap(8),
	).Children(func() {
		symbolIcon(emblem, 28, emblemTint)
		ui.Text(title).Style(
			s.FontSize(14), s.FontWeight(600), s.TextColor(p.Text),
			s.TextAlign(s.Center), s.MaxWidth(480), s.SingleLine(true), s.Ellipsis("…"),
		)
		if hasErr {
			ui.Text(v.msg).Style(
				s.FontSize(12), s.TextColor(p.Muted),
				s.TextAlign(s.Center), s.Width(s.Fill), s.MaxWidth(380),
			)
		} else if meta != "" {
			ui.Text(meta).Style(
				s.Font("monospace"), s.FontSize(11), s.TextColor(p.Dim),
				s.TextAlign(s.Center), s.MaxWidth(480), s.SingleLine(true), s.Ellipsis("…"),
			)
		}

		if v.stack.overviewMode && v.stack.hasStack() {
			ui.Row().Style(s.Padding(8, 0, 0, 0), s.Gap(8), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.PrimaryButton(locales.Retry()).Style(
					s.Height(26), s.FontSize(12), s.Padding(0, 14), s.Radius(6),
				).OnClick(func() { a.loadStackOverview(v) })
				ui.Button(prText("prStackStaleAction")).Style(
					s.Height(26), s.FontSize(12), s.Padding(0, 14), s.Radius(6),
				).OnClick(func() { a.switchStackToPR(v, v.stack.path[0].Number) })
			})
			return
		}

		if v.stack.hasStack() && !v.stack.overviewMode {
			ui.Row().Style(s.Padding(8, 0, 0, 0), s.Gap(8), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.PrimaryButton(locales.Retry()).Style(
					s.Height(26), s.FontSize(12), s.Padding(0, 14), s.Radius(6),
				).OnClick(func() { a.loadPullRequestReview(v) })
				ui.Button(prText("prStackAllTab")).Style(
					s.Height(26), s.FontSize(12), s.Padding(0, 14), s.Radius(6),
				).OnClick(func() { a.switchStackToOverview(v) })
			})
			return
		}

		ui.Column().Style(s.Padding(8, 0, 0, 0), s.Gap(10), s.Align(s.Center)).Children(func() {
			if hasErr && (strings.TrimSpace(v.numberText) != "" || v.repo.Valid()) {
				ui.PrimaryButton(locales.Retry()).Style(
					s.Height(26), s.FontSize(12), s.Padding(0, 16), s.Radius(6),
				).OnClick(func() { v.choosing = false; a.loadPullRequestReview(v) })
			}
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				number := ui.NewSignal(v.numberText)
				openPR := func() {
					v.choosing = false
					a.loadPullRequestReview(v)
				}
				ui.TextInput(number).
					Placeholder(prText("prNumber")).
					OnChange(func() { v.numberText = number.Get() }).
					OnSubmit(openPR).
					Key("pr-empty-number").
					Label(prText("prNumber")).
					Style(s.Width(180), s.Height(28), s.FontSize(12), s.Radius(6))
				if hasErr {
					ui.Button(prText("prOpen")).Style(s.Height(28), s.FontSize(12), s.Padding(0, 14), s.Radius(6)).OnClick(openPR)
				} else {
					ui.PrimaryButton(prText("prOpen")).Style(s.Height(28), s.FontSize(12), s.Padding(0, 14), s.Radius(6)).OnClick(openPR)
				}
			})
		})
	})
}

func (a *App) prWorkspaceNotice(v *pullRequestReview, inset float32) {
	p := colors()
	lower := strings.ToLower(v.msg)
	isWarn := strings.Contains(lower, "timed out") || strings.Contains(lower, "fail") || strings.Contains(lower, "error") || strings.Contains(lower, "interrupted") || strings.Contains(lower, "cannot")
	bg, tint, icon := p.InfoBg, s.Palette.Accent, icons.Info
	if isWarn {
		bg, tint, icon = p.WarnBg, prWarningColor(), icons.Warning
	}
	ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(10, inset, 0, inset)).Children(func() {
		ui.Row().Key("pr-workspace-notice").Style(
			s.Width(s.Fill), s.Padding(8, 12), s.Radius(8),
			s.Background(bg), s.BorderWidth(1), s.BorderColor(p.Hairline), s.Gap(8), s.Align(s.Center),
		).Children(func() {
			symbolIcon(icon, 14, tint)
			ui.Text(v.msg).Style(s.FontSize(12), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0))
			glyphButton(icons.Close, locales.Close(), locales.Close(), false, false).OnClick(func() {
				v.setMessage("")
			})
		})
	})
}

func (a *App) pullRequestReviewPage(g *group, v *pullRequestReview) {
	p := colors()
	r := v.review
	if v.readerScroll == nil {
		v.readerScroll = ui.NewScrollState()
	}
	page := ui.Column().Style(
		s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Overflow(s.Clip), s.MinWidth(0), s.Background(p.Editor),
	)
	if tab := g.diffs[g.active]; tab != nil && tab.review == v {
		a.bindReadOnlyReviewShortcuts(page, g, tab)
	}
	page.Children(func() {
		if !v.hasLoadedContent() {
			if v.busy {
				a.prLoadingView(v)
			} else {
				a.prUnavailableView(v)
			}
			return
		}
		if v.expanded == nil {
			v.expanded = map[string]bool{}
		}
		if v.shown == 0 {
			v.shown = prDiffFilesAtOnce
		}
		width := g.focusHandle.Bounds().W
		compact := width > 0 && width < 640
		inset := float32(16)
		if compact {
			inset = 10
		}

		headerStyle := s.Of(
			s.Width(s.Fill), s.NoShrink(true),
			s.Padding(12, inset, 11, inset),
			s.Background(p.Editor),
		)
		if !v.busy {
			headerStyle = s.Of(headerStyle, s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Hairline))
		}
		ui.Column().Style(headerStyle).Children(func() {
			if v.stack.overviewMode {
				a.prStackOverviewHeading(v, compact)
			} else {
				a.prHeading(v, compact)
			}
		})
		if v.busy {
			a.prProgressBar()
		}
		if !v.busy && v.msg != "" {
			a.prWorkspaceNotice(v, inset)
		}

		readerStyle := s.Of(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Width(s.Fill))
		if v.busy && !v.mutating {
			readerStyle = s.Of(readerStyle, s.Opacity(0.65))
		}
		if v.singleFile {
			ui.Column().Style(readerStyle).Children(func() {
				a.prFiles(g, v)
			})
		} else {
			ui.ScrollView().Key("pr-reader").Style(readerStyle).TrackScroll(v.readerScroll).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(14, inset, 20, inset), s.Gap(14)).Children(func() {
					a.prFiles(g, v)
				})
			})
		}

		if v.anchor.Line > 0 {
			a.prDraftComposerDock(g, v)
		} else if v.draftsOpen {
			a.prDraftListDrawer(v)
		}

		if !v.busy && !v.stack.overviewMode && v.choosing && r != nil {
			a.prChooserSheet(v)
		}
		if v.submitting && r != nil {
			a.prSubmitSheet(v)
		}
		if v.stack.approving {
			a.prApproveStackSheet(v)
		}
	})
}

func (a *App) prStateDisplay(r *github.Review) (string, s.Color) {
	p := colors()
	if r == nil {
		return prText("prStateOpen"), a.gitStatusColor('A')
	}
	switch {
	case r.IsDraft:
		return prText("prStateDraft"), p.Muted
	case strings.EqualFold(r.State, "MERGED"):
		return prText("prStateMerged"), s.LightDark(s.RGB(0x82, 0x50, 0xdf), s.RGB(0xa3, 0x71, 0xf7))
	case strings.EqualFold(r.State, "CLOSED"):
		return prText("prStateClosed"), p.Err
	default:
		return prText("prStateOpen"), a.gitStatusColor('A')
	}
}

func (a *App) prDecisionDisplay(dec github.ReviewDecision) (string, s.Color, bool) {
	switch dec {
	case github.ReviewDecisionApproved:
		return prText("prDecisionApproved"), a.gitStatusColor('A'), true
	case github.ReviewDecisionChangesRequested:
		return prText("prDecisionChanges"), colors().Err, true
	case github.ReviewDecisionReviewRequired:
		return prText("prDecisionRequired"), prWarningColor(), true
	default:
		return "", s.Color{}, false
	}
}

func (a *App) prCheckDisplay(chk github.CheckRollupState) (string, s.Color, bool) {
	switch chk {
	case github.CheckStateSuccess:
		return prText("prChecksSuccess"), a.gitStatusColor('A'), true
	case github.CheckStatePending:
		return prText("prChecksPending"), prWarningColor(), true
	case github.CheckStateFailure:
		return prText("prChecksFailure"), colors().Err, true
	default:
		return "", s.Color{}, false
	}
}

func (a *App) prStateBadge(r *github.Review) {
	label, tint := a.prStateDisplay(r)
	icon := icons.ReviewPR
	switch {
	case r != nil && r.IsDraft:
		icon = icons.DraftCircle
	case r != nil && strings.EqualFold(r.State, "MERGED"):
		icon = icons.Git
	case r != nil && strings.EqualFold(r.State, "CLOSED"):
		icon = icons.XCircle
	}
	ui.Row().Style(
		s.Height(22), s.Padding(0, 8, 0, 7), s.Radius(6), s.Gap(4),
		s.Align(s.Center), s.NoShrink(true),
		s.Background(tint.Alpha(0.14)),
	).Children(func() {
		symbolIcon(icon, 11, tint)
		ui.Text(label).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(tint), s.SingleLine(true))
	})
}

func (a *App) prHeading(v *pullRequestReview, compact bool) {
	r := v.review
	p := colors()
	files := v.activeFiles()
	var adds, dels int
	for _, f := range files {
		adds += f.adds
		dels += f.dels
	}
	repoLabel := filepath.Base(v.root)
	if r.Repo.Valid() {
		repoLabel = r.Repo.FullName()
	}

	ui.Column().Style(s.Width(s.Fill), s.Gap(9)).Children(func() {
		// Row 1: State badge + PR Title + #Number switcher + Primary & quick actions.
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			a.prStateBadge(r)

			ui.Text(r.Title).Tooltip(r.Title).Style(
				s.FontSize(15.5), s.FontWeight(600), s.TextColor(p.Text),
				s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.Shrink(1), s.MinWidth(0),
			)

			if !v.stack.hasStack() {
				numPill := ui.ButtonBase().Key("pr-switcher-trigger").
					Label(prText("prChoose")).
					Tooltip(fmt.Sprintf("%s · %s", repoLabel, prText("prChoose"))).
					Style(
						s.Direction(s.Horizontal), s.Height(24), s.Padding(0, 7, 0, 8), s.Radius(6),
						s.Gap(4), s.Align(s.Center), s.NoShrink(true),
						s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Hairline),
						s.Hover(s.Background(p.Pill)),
					)
				numPill.Children(func() {
					ui.Textf("#%d", r.Number).Style(s.FontSize(12), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(p.Muted), s.SingleLine(true))
					symbolIcon(icons.Chevron, 8, p.Dim).Style(s.Rotate(90))
				})
				numPill.OnClick(func() {
					v.mutate(func() { v.choosing = true; v.numberText = "" })
				})
			}

			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				if v.busy {
					a.prInlineBusyChip(v)
				}
				if strings.HasPrefix(r.URL, "https://") || strings.HasPrefix(r.URL, "http://") {
					glyphButton(icons.External, prText("prOpenInGitHub"), prText("prOpenInGitHub"), false, false).OnClick(func() {
						a.openDocLink(r.URL)
					})
				}
				glyphButton(icons.Refresh, locales.MsgRefresh(), locales.MsgRefresh(), false, v.busy).OnClick(func() {
					v.numberText = strconv.Itoa(r.Number)
					a.loadPullRequestReview(v)
				})
				if v.inspectorHidden {
					filesBtn := ui.ButtonBase().Key("pr-reopen-inspector").
						Label(prText("prChangedFiles")).Tooltip(rightSidebarText("rightSidebarShowTip")).
						Style(
							s.Direction(s.Horizontal), s.Height(25), s.Padding(0, 8), s.Radius(6),
							s.Gap(5), s.Align(s.Center), s.NoShrink(true),
							s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Hairline),
							s.Hover(s.Background(p.Pill)),
						)
					filesBtn.Children(func() {
						symbolIcon(icons.RightSidebar, 12, p.Muted)
						ui.Text(strconv.Itoa(len(files))).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(p.Text), s.SingleLine(true))
					})
					filesBtn.OnClick(func() {
						a.setPRInspectorTab(v, prInspectorTabFiles)
					})
				}
				ui.PrimaryButton(prText("prFinish")).
					Style(s.Height(27), s.FontSize(12), s.Padding(0, 13), s.Radius(6)).
					Disabled(v.busy || !strings.EqualFold(r.State, "OPEN")).
					OnClick(func() {
						v.mutate(func() { v.submitting = true; v.event = "COMMENT" })
					})
			})
		})

		// Row 2: Stack strip (when part of a stack) + Author + Branch pill + Status pills + Review pills & Scope control.
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			if v.stack.hasStack() {
				a.prStackBar(v)
			}
			if r.Author != "" {
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					a.personAvatar(r.Author, "", 16)
					ui.Text(r.Author).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(p.Text), s.SingleLine(true))
				})
			}
			if r.HeadRefName != "" && r.BaseRefName != "" {
				branchText := r.HeadRefName + " → " + r.BaseRefName
				branchChip := ui.ButtonBase().Key("pr-branch-chip").
					Label(branchText).
					Tooltip(prText("prCopyBranch")+": "+r.HeadRefName).
					Style(
						s.Direction(s.Horizontal), s.Height(22), s.Padding(0, 8), s.Radius(5),
						s.Gap(5), s.Align(s.Center), s.MinWidth(0), s.Shrink(1),
						s.Background(p.Card), s.Hover(s.Background(p.Pill)),
					)
				branchChip.Children(func() {
					symbolIcon(icons.Branches, 11, p.Muted).Style(s.NoShrink(true))
					ui.Text(branchText).Style(
						s.Font("monospace"), s.FontSize(11), s.TextColor(p.Muted),
						s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1),
					)
				})
				branchChip.OnClick(func() { a.copyText(r.HeadRefName) })
			}
			if !compact {
				if decLabel, decCol, ok := a.prDecisionDisplay(r.ReviewDecision); ok {
					decIcon := icons.PendingCircle
					switch r.ReviewDecision {
					case github.ReviewDecisionApproved:
						decIcon = icons.CheckCircle
					case github.ReviewDecisionChangesRequested:
						decIcon = icons.XCircle
					}
					ui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						symbolIcon(decIcon, 11, decCol)
						ui.Text(decLabel).Style(s.FontSize(11.5), s.TextColor(decCol), s.SingleLine(true))
					})
				}
				if chkLabel, chkCol, ok := a.prCheckDisplay(r.CheckState); ok {
					chkIcon := icons.PendingCircle
					switch r.CheckState {
					case github.CheckStateSuccess:
						chkIcon = icons.CheckCircle
					case github.CheckStateFailure:
						chkIcon = icons.XCircle
					}
					ui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Tooltip(chkLabel).Children(func() {
						symbolIcon(chkIcon, 11, chkCol)
						ui.Text(chkLabel).Style(s.FontSize(11.5), s.TextColor(p.Muted), s.SingleLine(true))
					})
				}
			}

			ui.Box().Style(s.Grow(1))

			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				if !compact {
					ui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						ui.Textf("+%d", adds).Style(s.FontSize(11.5), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(a.gitStatusColor('A')), s.SingleLine(true))
						ui.Textf("−%d", dels).Style(s.FontSize(11.5), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(a.gitStatusColor('D')), s.SingleLine(true))
					})
				}
				a.prThreadPicker(v)
				if len(v.state.Drafts) > 0 {
					draftsLabel := fmt.Sprintf("%s · %d", prText("prDrafts"), len(v.state.Drafts))
					draftsBtn := ui.ButtonBase().Key("pr-drafts-pill").
						Label(draftsLabel).Tooltip(draftsLabel).
						Disabled(v.busy).
						Style(
							s.Direction(s.Horizontal), s.Height(24), s.Padding(0, 9), s.Radius(6),
							s.Gap(5), s.Align(s.Center), s.NoShrink(true),
							s.Background(s.Palette.Accent.Alpha(0.14)),
							s.Hover(s.Background(s.Palette.Accent.Alpha(0.22))),
						)
					draftsBtn.Children(func() {
						ui.Text(draftsLabel).Style(s.FontSize(11.5), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(s.Palette.Accent), s.SingleLine(true))
					})
					draftsBtn.OnClick(func() {
						v.mutate(func() {
							v.draftsOpen = !v.draftsOpen
							v.submitting = false
							v.anchor = github.Draft{}
						})
					})
				}
				a.prScopePicker(v)
			})
		})
	})
}

func (a *App) selectPRScope(v *pullRequestReview, scopeIdx int) {
	if v == nil || scopeIdx < 0 || scopeIdx > 1 {
		return
	}
	if scopeIdx == v.scope && v.commitIndex == 0 {
		return
	}
	v.scope = scopeIdx
	v.commitIndex = 0
	if v.readerScroll != nil {
		v.readerScroll.ScrollTo(0, 0)
	}
	v.anchor = github.Draft{}
	v.setNote("")
	v.selected = ""
	v.navTree = nil
	v.showNavigation = false
	v.refreshNav()
	v.refreshView()
}

func (a *App) prScopePicker(v *pullRequestReview) {
	r := v.review
	p := colors()
	keys := []string{"prFull", "prSince"}
	if v.scopeOpen == nil {
		v.scopeOpen = ui.NewSignal(false)
	}

	buildMenu := func(m *ui.Menu) {
		for i, k := range keys {
			idx := i
			m.Item(prText(k)).
				Checked(v.commitIndex == 0 && v.scope == idx).
				Disabled(idx == 1 && (r.PreviousSHA == "" || r.IntervalError != "")).
				OnClick(func() { a.selectPRScope(v, idx) })
		}
		if len(r.Commits) > 0 {
			m.Separator()
			for idx, cm := range r.Commits {
				ci := idx + 1
				short := cm.SHA
				if len(short) > 7 {
					short = short[:7]
				}
				subj := cm.Subject
				if runes := []rune(subj); len(runes) > 48 {
					subj = string(runes[:48]) + "…"
				}
				m.Item(fmt.Sprintf("%s  %s", short, subj)).
					Checked(v.commitIndex == ci).
					OnClick(func() { a.selectPRCommit(v, ci) })
			}
		}
	}

	// Only display commit prev/next steppers inside a connected capsule when
	// actively inspecting commit-by-commit (eliminating floating `< >` arrows next to "Full PR").
	if v.commitIndex > 0 && v.commitIndex <= len(r.Commits) {
		short := r.Commits[v.commitIndex-1].SHA
		if len(short) > 7 {
			short = short[:7]
		}
		label := fmt.Sprintf("%d/%d · %s", v.commitIndex, len(r.Commits), short)
		ui.Row().Style(
			s.Height(24), s.Radius(6), s.Align(s.Center), s.NoShrink(true),
			s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Hairline), s.Padding(0, 2), s.Gap(1),
		).Children(func() {
			glyphButton(icons.Back, locales.MsgPreviousCommit(), locales.MsgPreviousCommit(), false, v.commitIndex <= 1).OnClick(func() {
				a.selectPRCommit(v, v.commitIndex-1)
			})
			picker := ui.ButtonBase().Key("scope-picker").
				Label(prText("prScope")).Tooltip(prText("prScope")).
				Style(
					s.Direction(s.Horizontal), s.Align(s.Center), s.Height(20),
					s.Padding(0, 6, 0, 7), s.Gap(4), s.Radius(4), s.Hover(s.Background(p.Pill)),
				)
			picker.Children(func() {
				ui.Text(label).Style(s.Font("monospace"), s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(p.Text), s.SingleLine(true))
				symbolIcon(icons.Chevron, 8, p.Muted).Style(s.Rotate(90))
			})
			picker.PopoverMenuButton(buildMenu, ui.PopoverMenuButtonOptions{Open: v.scopeOpen, Panel: popoverMenuPanel()})
			glyphButton(icons.Forward, locales.MsgNextCommit(), locales.MsgNextCommit(), false, v.commitIndex >= len(r.Commits)).OnClick(func() {
				a.selectPRCommit(v, v.commitIndex+1)
			})
		})
		return
	}

	picker := ui.ButtonBase().Key("scope-picker").
		Label(prText("prScope")).Tooltip(prText("prScope")).
		Style(
			s.Direction(s.Horizontal), s.Justify(s.Start), s.Align(s.Center),
			s.Padding(0, 8, 0, 10), s.Gap(5), s.Height(24), s.Radius(6), s.NoShrink(true),
			s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Hairline),
			s.Hover(s.Background(p.Pill)),
		)
	picker.Children(func() {
		label := prText(keys[v.scope])
		if v.scope == 0 && len(r.Commits) > 1 {
			label = fmt.Sprintf("%s (%d)", label, len(r.Commits))
		}
		ui.Text(label).Style(s.FontSize(11.5), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(p.Text), s.SingleLine(true))
		symbolIcon(icons.Chevron, 8, p.Muted).Style(s.Rotate(90))
	})
	picker.PopoverMenuButton(buildMenu, ui.PopoverMenuButtonOptions{Open: v.scopeOpen, Panel: popoverMenuPanel()})
}

func (a *App) prThreadPicker(v *pullRequestReview) {
	unresolved := slices.DeleteFunc(slices.Clone(v.review.Threads), func(t github.Thread) bool { return t.IsResolved })
	if len(unresolved) == 0 {
		return
	}
	p := colors()
	title := prText("prUnresolved")
	b := ui.ButtonBase().Key("pr-discussions").
		Style(
			s.Direction(s.Horizontal), s.Height(25), s.Align(s.Center), s.Gap(5),
			s.Radius(6), s.Padding(0, 8), s.NoShrink(true),
			s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Hairline),
			s.Hover(s.Background(p.Pill)),
		).
		Label(title).Tooltip(title)
	b.Children(func() {
		symbolIcon(icons.ReviewDiscussion, 12.5, s.Palette.Accent)
		ui.Text(strconv.Itoa(len(unresolved))).Style(s.FontSize(11.5), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(p.Text), s.SingleLine(true))
	})
	b.PopoverMenuButton(func(m *ui.Menu) {
		for _, t := range unresolved {
			t := t
			label := fmt.Sprintf("%s:%d", t.Path, max(t.OriginalLine, t.Line))
			if len(t.Comments) > 0 {
				body := []rune(strings.Join(strings.Fields(t.Comments[0].Body), " "))
				if len(body) > 48 {
					body = append(body[:48], '…')
				}
				label += "  ·  " + string(body)
			}
			m.Item(label).OnClick(func() {
				a.jumpToPRThread(v, t)
			})
		}
	}, ui.PopoverMenuButtonOptions{Panel: popoverMenuPanel()})
}

func (v *pullRequestReview) inFullPatch(d github.Draft) bool {
	for _, f := range v.scopes[0] {
		if f.path == d.Path {
			for _, h := range f.Hunks {
				if d.Line >= h.NewStart && d.Line < h.NewStart+h.NewLines {
					return true
				}
			}
		}
	}
	return false
}
