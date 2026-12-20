package app

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/diffview"
	"see/internal/git"
	"see/internal/preview"
	"see/locales"
)

const combinedDiffTabPrefix = diffTabPrefix + "combined:"

type combinedDiffView struct {
	root     string
	queue    *diffview.CombinedDiffQueue
	sections []diffview.CombinedSection
	scrollY  float64
	rev      *ui.Signal[uint64]
}

// openCombinedUncommittedDiff opens a single-tab collapsible view over all
// uncommitted workspace changes, backed by a bounded viewport-prioritized diff
// scheduler and scroll-anchor stability on expand/collapse (`REQ-VIEW-030`).
func (a *App) openCombinedUncommittedDiff(root string) *combinedDiffView {
	if root == "" {
		root = a.git.root
	}
	if root == "" || a.focus == nil {
		return nil
	}
	key := combinedDiffTabPrefix + root
	if existing := a.focus.diffs[key]; existing != nil && existing.combined != nil {
		a.activateIn(a.focus, key)
		return existing.combined
	}

	changes := a.git.changes
	sections := make([]diffview.CombinedSection, 0, len(changes))
	for i, ch := range changes {
		sections = append(sections, diffview.CombinedSection{
			Path:      ch.Path,
			Expanded:  i < 4, // keep initial viewport fast; others expand on demand
			EstHeight: 160,
		})
	}
	q := diffview.NewCombinedDiffQueue(diffview.DefaultCombinedQueueCap)
	q.SetViewport(0, min(3, max(len(sections)-1, 0)))
	q.SetSections(sections)

	cv := &combinedDiffView{
		root:     root,
		queue:    q,
		sections: sections,
		rev:      ui.NewSignal(uint64(1)),
	}
	v := &gitDiffTab{
		name:     "Uncommitted Changes",
		root:     root,
		combined: cv,
	}
	if a.focus.diffs == nil {
		a.focus.diffs = map[string]*gitDiffTab{}
	}
	a.focus.diffs[key] = v
	a.focus.addTab(key, len(a.focus.order))
	a.activateIn(a.focus, key)
	a.pumpCombinedDiffQueue(cv)
	return cv
}

func (a *App) pumpCombinedDiffQueue(cv *combinedDiffView) {
	if cv == nil || cv.queue == nil {
		return
	}
	ctx := a.gitCtx()
	if ctx == nil {
		ctx = context.Background()
		if !a.workspaceTrusted() {
			ctx = git.WithUntrusted(ctx)
		}
	}
	root := cv.root
	gen := a.gen
	a.safeGo("app/preview_diff_ext/pumpCombinedDiffQueue", func() {
		for {
			path, ok := cv.queue.Next()
			if !ok || ctx.Err() != nil {
				return
			}
			raw, err := git.ChangePatch(ctx, root, path, false, false)
			var res diffview.DiffResult
			estH := 120.0
			if err == nil && len(raw) > 0 {
				lines := strings.Split(string(raw), "\n")
				res = diffview.Compute(lines, lines, diffview.Options{MaxSteps: diffview.DefaultMaxMyersSteps})
				estH = float64(max(80, len(lines)*18))
			}
			cv.queue.Complete(path, res, estH)
			a.post.Post(func() {
				if a.gen != gen {
					return
				}
				for i := range cv.sections {
					if cv.sections[i].Path == path {
						cv.sections[i].Computed = true
						cv.sections[i].Result = res
						cv.sections[i].EstHeight = estH
						break
					}
				}
				bumpGitView(cv.rev)
			})
		}
	})
}

// toggleCombinedSection collapses or expands section idx while keeping the visible
// anchor section stationary on screen (`REQ-VIEW-030`).
func (cv *combinedDiffView) toggleCombinedSection(idx, anchorIdx int) {
	if cv == nil || idx < 0 || idx >= len(cv.sections) {
		return
	}
	prevHeights := make([]float64, len(cv.sections))
	for i, sec := range cv.sections {
		if sec.Expanded {
			prevHeights[i] = sec.EstHeight
		} else {
			prevHeights[i] = 28
		}
	}
	cv.sections[idx].Expanded = !cv.sections[idx].Expanded
	nextHeights := slices.Clone(prevHeights)
	if cv.sections[idx].Expanded {
		nextHeights[idx] = cv.sections[idx].EstHeight
	} else {
		nextHeights[idx] = 28
	}
	cv.scrollY = diffview.AnchorPreservingScroll(cv.scrollY, anchorIdx, prevHeights, nextHeights)
	if cv.queue != nil {
		cv.queue.SetSections(cv.sections)
	}
	bumpGitView(cv.rev)
}

func (a *App) combinedDiffContent(g *group, v *gitDiffTab) {
	cv := v.combined
	if cv == nil {
		return
	}
	if cv.rev == nil {
		cv.rev = ui.NewSignal(uint64(1))
	}
	ui.Dynamic(func() {
		cv.rev.Get()
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Padding(8)).Children(func() {
			ui.Text(fmt.Sprintf("%s (%d files)", v.name, len(cv.sections))).Style(s.FontSize(13), s.FontWeight(600))
			for i, sec := range cv.sections {
				idx := i
				marker := "▸ "
				if sec.Expanded {
					marker = "▾ "
				}
				ui.Button(marker+sec.Path).Style(s.Justify(s.Start), s.Width(s.Fill)).OnClick(func() {
					cv.toggleCombinedSection(idx, idx+1)
				})
			}
		})
	})
}

// openEditableWorkspaceDiff opens a side-by-side diff whose right pane binds
// directly to the live editable workspace document buffer (`REQ-VIEW-020`),
// recomputing asynchronously on large edits and discarding stale seq/versions.
func (a *App) openEditableWorkspaceDiff(g *group, d *doc, oldText string) *gitDiffTab {
	if g == nil || d == nil || d.buf == nil {
		return nil
	}
	oldBuf := editor.NewBuffer(oldText)
	oldBuf.SetLanguage(d.buf.Language())
	state := &editor.DiffState{Old: oldBuf, New: d.buf, Theme: a.edTheme}
	a.applyDiffPrefs(state)
	if oldBuf.LineCount()+d.buf.LineCount() > largeDiffMaxLines || oldBuf.Len()+d.buf.Len() > largeDiffMaxBytes {
		state.Inline = editor.DiffInlineNone
	}
	v := &gitDiffTab{
		state:     state,
		oldBuffer: oldBuf,
		newBuffer: d.buf,
		name:      filepath.Base(d.path),
		root:      a.git.root,
	}
	key := diffTabPrefix + "editable:" + d.path
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	g.diffs[key] = v
	g.addTab(key, len(g.order))
	a.activateIn(g, key)
	return v
}

// undoLastGitCommit executes compare-and-swap commit undo via ExpectedHeadOID (`REQ-VIEW-040`).
func (a *App) undoLastGitCommit(root, expectedHeadOID string) error {
	if root == "" {
		root = a.git.root
	}
	ctx := a.gitCtx()
	if ctx == nil {
		ctx = context.Background()
		if !a.workspaceTrusted() {
			ctx = git.WithUntrusted(ctx)
		}
	}
	if err := git.UndoLastCommit(ctx, root, expectedHeadOID); err != nil {
		a.fail(locales.MsgGit() + err.Error())
		return err
	}
	a.refreshGit()
	return nil
}

// updateLiveSVGPreview demonstrates error-tolerant live preview for SVG/XML source
// buffers (`REQ-VIEW-070`, `REQ-VIEW-090`).
func (a *App) updateLiveSVGPreview(d *doc) *preview.LivePreviewState {
	if d == nil || d.buf == nil {
		return nil
	}
	if d.livePreview == nil {
		d.livePreview = &preview.LivePreviewState{}
	}
	ver := d.buf.Version()
	raw := d.buf.String()
	d.livePreview.Update(ver, func() (any, error) {
		if err := preview.CheckSVG([]byte(raw), preview.DefaultBudgets()); err != nil {
			return nil, err
		}
		return raw, nil
	})
	return d.livePreview
}
