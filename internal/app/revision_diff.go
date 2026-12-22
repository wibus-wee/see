package app

import (
	"context"

	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"see/internal/git"
)

const revisionPrefix = diffTabPrefix + "revision:"

type revisionView struct {
	viewRevision        *ui.Signal[uint64]
	path, root, current string
	commits             []git.Commit
	selected            int
	seq                 uint64
	loading             bool
	pickerOpen          *ui.Signal[bool]
	err                 error
}

func (a *App) showActiveRevision() {
	if a.focus != nil {
		a.showRevision(a.focus, a.docs[a.activePath()], "")
	}
}

func (a *App) showRevision(g *group, d *doc, hash string) {
	if g == nil || d == nil || d.buf == nil || d.untitled {
		return
	}
	key := revisionPrefix + d.path
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	v := g.diffs[key]
	if v == nil {
		v = &gitDiffTab{name: d.name, revision: &revisionView{path: d.path, root: a.git.root, selected: -1}}
		g.diffs[key] = v
		g.addTab(key, len(g.order))
	}
	v.revision.current = d.buf.Snapshot().String()
	a.activateIn(g, key)
	a.loadRevision(v, hash)
}

func (a *App) compareInspectorRevision(hash string) {
	a.showRevision(a.focus, a.inspectorFileDoc(), hash)
}

func (a *App) hasRevision(v *gitDiffTab) bool {
	for _, g := range a.groups() {
		if g.diffs[revisionPrefix+v.revision.path] == v {
			return true
		}
	}
	return false
}

func (a *App) loadRevision(v *gitDiffTab, hash string) {
	r := v.revision
	r.seq++
	seq := r.seq
	r.loading, r.err = true, nil
	defer bumpGitView(r.viewRevision)
	if r.root == "" {
		r.loading = false
		return
	}
	root, path, post := r.root, r.path, a.post.Post
	ctx := a.gitCtx()
	if ctx == nil {
		ctx = context.Background()
		if !a.workspaceTrusted() {
			ctx = git.WithUntrusted(ctx)
		}
	}
	a.safeGo("app/revision_diff/loadRevision", func() {
		rel, err := filepath.Rel(standalonePathKey(root), standalonePathKey(path))
		var commits []git.Commit
		if err == nil {
			commits, err = git.LogFile(ctx, root, false, 0, 50, filepath.ToSlash(rel))
		}
		post(func() {
			if r.seq != seq || !a.hasRevision(v) {
				return
			}
			r.loading, r.err, r.commits = false, err, commits
			defer bumpGitView(r.viewRevision)
			if err != nil || len(commits) == 0 {
				v.state = nil
				v.oldBuffer, v.newBuffer = nil, nil
				return
			}
			index := 0
			for i, cm := range commits {
				if cm.Hash == hash {
					index = i
					break
				}
			}
			a.selectRevision(v, index)
		})
	})
}

func (a *App) selectRevision(v *gitDiffTab, index int) {
	r := v.revision
	if index < 0 || index >= len(r.commits) {
		return
	}
	r.selected = index
	r.seq++
	seq := r.seq
	r.loading, r.err = true, nil
	defer bumpGitView(r.viewRevision)
	root, path, hash, current, hideWhitespace, theme, post := r.root, r.path, r.commits[index].Hash, r.current, a.cfg.HideWhitespaceChanges, a.edTheme, a.post.Post
	ctx := a.gitCtx()
	if ctx == nil {
		ctx = context.Background()
		if !a.workspaceTrusted() {
			ctx = git.WithUntrusted(ctx)
		}
	}
	a.safeGo("app/revision_diff/selectRevision", func() {
		rel, err := filepath.Rel(standalonePathKey(root), standalonePathKey(path))
		var old []byte
		if err == nil {
			old, err = git.FileAtCommit(ctx, root, rel, hash)
		}
		var before, after *editor.Buffer
		var d *editor.DiffState
		if err == nil {
			before, after = editor.NewBuffer(string(old)), editor.NewBuffer(current)
			lang := languageFor(filepath.Base(path), string(old))
			before.SetLanguage(lang)
			after.SetLanguage(lang)
			d = &editor.DiffState{Theme: theme, LineSelection: !hideWhitespace}
			setBufferDiffWhitespace(d, before, after, hideWhitespace)
		}
		post(func() {
			if r.seq != seq || !a.hasRevision(v) {
				return
			}
			r.loading, r.err = false, err
			defer bumpGitView(r.viewRevision)
			if err != nil {
				v.state = nil
				v.oldBuffer, v.newBuffer = nil, nil
				return
			}
			v.oldBuffer, v.newBuffer = before, after
			if a.cfg.HideWhitespaceChanges != hideWhitespace {
				d = a.newBufferDiffState(v, before, after, a.cfg.HideWhitespaceChanges)
			} else {
				d.OnLineSelection = func(r editor.DiffLineRange) {
					v.lineSel, v.lineSelOn = r, true
				}
				a.applyDiffPrefs(d)
				disableInlineForLargeDiff(d)
			}
			v.lineSelOn = false
			v.state = d
		})
	})
}

func (a *App) refreshRevision(v *gitDiffTab) {
	r := v.revision
	if d := a.docs[r.path]; d != nil && d.buf != nil {
		r.current = d.buf.Snapshot().String()
	}
	hash := ""
	if r.selected >= 0 && r.selected < len(r.commits) {
		hash = r.commits[r.selected].Hash
	}
	a.loadRevision(v, hash)
}

func revisionLabel(cm git.Commit) string {
	return cm.Short + " · " + cm.Subject + " · " + cm.Date.Format("2006-01-02")
}

func (a *App) revisionContent(g *group, v *gitDiffTab) {
	r := v.revision
	if r.viewRevision == nil {
		r.viewRevision = ui.NewSignal(uint64(0))
	}
	ui.DynamicOn(r.viewRevision.Get, func(uint64) { a.revisionDocument(g, v) })
}

func (a *App) revisionDocument(g *group, v *gitDiffTab) {
	r, p := v.revision, colors()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(32), s.Padding(0, 8), s.Gap(6), s.Align(s.Center)).Children(func() {
			symbolIcon(icons.Clock, 14, s.Palette.Accent)
			ui.Text(localHistoryText("revisionTitle")).Style(s.FontSize(12), s.FontWeight(s.Bold))
			ui.Text("· "+filepath.Base(r.path)).Style(s.FontSize(12), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1))
			ui.Box().Style(s.Grow(1))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if r.selected >= 0 && r.selected < len(r.commits) {
				cm := r.commits[r.selected]
				ui.Text(cm.Short+" · "+cm.Author+" · "+cm.Date.Format("2006-01-02")).Style(s.FontSize(11), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1))
			}
		})
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case r.loading:
			ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() { ui.Spinner() })
		case r.err != nil:
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
				ui.Text(localHistoryText("localHistoryLoadError") + r.err.Error()).Style(s.TextColor(p.Err))
				ui.Button(localHistoryText("localHistoryRetry")).OnClick(func() {
					a.refreshRevision(v)
				})
			})
		case r.root == "":
			ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() { ui.Text(rightSidebarText("inspectorNotRepo")) })
		case len(r.commits) == 0:
			ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() { ui.Text(rightSidebarText("inspectorNoHistory")) })
		default:
			if v.state != nil {
				if a.diffChangesHidden(v.state) {
					a.hiddenWhitespaceDiff()
				} else {
					a.activityRegion(ui.Column(), r.path, true).Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
						editor.DiffView(v.state).Style(s.Grow(1), s.Width(s.Fill))
					})
				}
			} else {
				ui.Box().Style(s.Grow(1))
			}
		}
		a.revisionTimeline(v)
		ui.Row().Style(s.Width(s.Fill), s.Height(30), s.Padding(0, 8), s.Gap(6), s.Align(s.Center), s.BorderColor(p.Separator), s.BorderWidth(1, 0, 0, 0)).Children(func() {
			label := localHistoryText("revisionChoose")
			if r.selected >= 0 && r.selected < len(r.commits) {
				label = r.commits[r.selected].Short
			}
			picker := ui.ButtonBase().Label(label).Style(s.Height(22), s.Padding(0, 5))
			picker.Children(func() { ui.Text(label).Style(s.FontSize(11)) })
			if r.pickerOpen == nil {
				r.pickerOpen = ui.NewSignal(false)
			}
			picker.PopoverMenuButton(func(m *ui.Menu) {
				for i, cm := range r.commits {
					m.Item(revisionLabel(cm)).OnClick(func() {
						a.selectRevision(v, i)
					})
				}
			}, ui.PopoverMenuButtonOptions{Open: r.pickerOpen, Panel: popoverMenuPanel()})
			target := localHistoryText("localHistoryWorkingTree")
			if d := a.docs[r.path]; d != nil && d.buf != nil && d.buf.Modified() {
				target = localHistoryText("localHistoryCurrentUnsaved")
			}
			ui.Text("→ "+target).Style(s.FontSize(11), s.SingleLine(true))
			older := ui.ButtonBase().Label(localHistoryText("revisionOlder")).Tooltip(localHistoryText("revisionOlder")).Style(s.Width(24), s.Height(24), s.Align(s.Center), s.Justify(s.Center), s.Radius(5)).Disabled(r.selected+1 >= len(r.commits))
			older.Children(func() { symbolIcon(icons.Back, 14, colors().Muted) })
			older.OnClick(func() {
				a.selectRevision(v, r.selected+1)
			})
			newer := ui.ButtonBase().Label(localHistoryText("revisionNewer")).Tooltip(localHistoryText("revisionNewer")).Style(s.Width(24), s.Height(24), s.Align(s.Center), s.Justify(s.Center), s.Radius(5)).Disabled(r.selected <= 0)
			newer.Children(func() { symbolIcon(icons.Forward, 14, colors().Muted) })
			newer.OnClick(func() {
				a.selectRevision(v, r.selected-1)
			})
			ui.Box().Style(s.Grow(1))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if v.state != nil {
				add, del := v.state.Stats()
				ui.Textf("+%d −%d", add, del).Style(s.FontSize(11), s.TextColor(p.Muted))
			}
			a.diffLinkButton(v, a.revisionLinkTarget(v))
			ui.Button(localHistoryText("localHistoryRefresh")).Disabled(r.loading).OnClick(func() {
				a.refreshRevision(v)
			})
		})
	})
}

func (a *App) revisionTimeline(v *gitDiffTab) {
	r, palette := v.revision, colors()
	ui.Box().Style(s.Width(s.Fill), s.Height(32)).Children(func() {
		ui.Box().Style(s.Position(s.Absolute), s.Left(10), s.Right(78), s.Top(16), s.Height(1), s.Background(palette.Dim))
		ui.Row().Style(s.Position(s.Absolute), s.Left(8), s.Right(8), s.Top(0), s.Bottom(0), s.Gap(0)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i := len(r.commits) - 1; i >= 0; i-- {
				cm, index := r.commits[i], i
				b := ui.ButtonBase().Key(struct {
					hash string
				}{cm.Hash}).Style(s.Grow(1), s.Basis(0), s.Height(32), s.Padding(0), s.Radius(3)).KeepFocus().
					Label(revisionLabel(cm)).Tooltip(revisionLabel(cm))
				hovered := ui.NewSignal(false)
				b.OnHover(hovered.Set).Style(hoverBackground(pillColor))
				b.Children(func() {
					height := float32(10)
					color := palette.Dim
					if index == r.selected {
						height, color = 18, s.Palette.Accent
					}
					ui.Box().Style(s.Width(3), s.Height(height), s.Radius(2), s.Background(color), s.When(func() bool { return index != r.selected && hovered.Get() }, s.Height(14), s.Background(palette.Text)))
				})
				b.OnClick(func() {
					a.selectRevision(v, index)
				})
			}
			working := ui.Row().Style(s.Width(70), s.Height(32), s.Gap(4), s.Align(s.Center), s.Justify(s.End))
			working.Children(func() {
				ui.Box().Style(s.Width(3), s.Height(16), s.Radius(2), s.Background(palette.Muted))
				ui.Text(localHistoryText("localHistoryWorkingTree")).Style(s.FontSize(9), s.TextColor(palette.Muted), s.SingleLine(true))
			})
		})
	})
}
