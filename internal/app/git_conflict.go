package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
	"see/internal/workspace"
	"see/locales"
)

type gitConflictView struct {
	viewRevision            *ui.Signal[uint64]
	file                    *git.ConflictFile
	choices                 []git.ConflictChoice
	at, resolved            int
	current, incoming       *editor.State
	preview                 *editor.State
	err                     error
	loading, saving, staged bool
}

func gitConflictText(key string) string {
	return locales.Catalog.Format(i18n.Locale(), key, nil)
}

func conflictTab(path string) string { return diffTabPrefix + "conflict:" + path }

func gitConflictTabKeyFor(root, path string, scoped bool) string {
	if scoped {
		return conflictTab(root + "\x00" + path)
	}
	return conflictTab(path)
}

func (a *App) gitConflictTabKey(root, path string) string {
	return gitConflictTabKeyFor(root, path, a.workingCopyAt(root) != nil && !a.isSelectedGitRoot(root))
}

func (a *App) gitConflictRowIn(root string, workingCopy *gitWorkingCopy, selectedCheckout bool, ch git.Change, rowInset float32, depth int, name string, showPath bool) {
	label := fmt.Sprintf(gitConflictText("gitResolveFile"), ch.Path)
	tabKey := gitConflictTabKeyFor(root, ch.Path, workingCopy != nil && !selectedCheckout)
	gitInsetRow(treeInset(rowInset, depth), func() {
		row := ui.ButtonBase().Key(tabKey).Label(label).
			Style(s.Width(s.Fill), s.Height(a.sidebarRowHeight), s.Radius(4))
		if a.focus.active == tabKey {
			row.Style(s.Background(func() s.Color { return colors().SelectedRow }))
		} else {
			row.Style(hoverBackground(pillColor))
		}
		row.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
				if showPath {
					fileIcon(name, 15)
					gitFileNameAndPath(ch.Path, "", a.sidebarFontSize)
				} else {
					treeArrowSpace()
					ui.Dynamic(func() {
						treeLabel(treeLabelOptions{Name: name, IconSize: a.sidebarIconSize(), FontSize: a.sidebarFontSize()})
					})
				}
				ui.Box().Style(s.Grow(1))
				ui.Text("!").Style(s.FontSize(11), s.FontWeight(600), s.TextColor(a.gitStatusColor('!')), s.Padding(0, 3), s.NoShrink(true))
			})
		})
		row.OnClick(func() {
			if workingCopy != nil {
				workingCopy.selected = nil
				workingCopy.selectionAnchor = ""
				a.showGitWorkingCopyDiff(root, ch, false, a.focus, sideNone, len(a.focus.order), workingCopy)
			} else {
				a.git.selected = nil
				a.git.selectionAnchor = ""
				a.showGitDiff(ch, false)
			}
		})
	})
}

func (a *App) openGitConflictInRepository(root string, ch git.Change, g *group, placement side, at int) {
	if placement != sideNone {
		g = a.splitBeside(g, placement)
		at = 0
	}
	key := a.gitConflictTabKey(root, ch.Path)
	if v := g.diffs[key]; v != nil && v.conflict != nil && !v.conflict.staged {
		a.activateIn(g, key)
		return
	}
	v := &gitDiffTab{name: ch.Path, root: root, conflict: &gitConflictView{}}
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	g.diffs[key] = v
	g.addTab(key, at)
	a.activateIn(g, key)
	a.loadGitConflict(v)
}

func (a *App) loadGitConflict(v *gitDiffTab) {
	m := v.conflict
	root := v.root
	if root == "" {
		root = a.git.root
	}
	if m.loading || m.saving || root == "" {
		return
	}
	*m = gitConflictView{loading: true, viewRevision: m.viewRevision}
	bumpGitView(m.viewRevision)
	workingCopy := a.workingCopyAt(root)
	ctx, gen, scopeSeq, name := a.gitCtx(), a.gen, a.git.scopeSeq, v.name
	a.safeGo("app/git_conflict/loadGitConflict", func() {
		file, err := git.LoadConflict(ctx, root, name)
		a.post.Post(func() {
			if a.gen != gen || root == a.git.root && a.git.scopeSeq != scopeSeq ||
				root != a.git.root && (workingCopy == nil || a.workingCopyAt(root) != workingCopy) {
				return
			}
			m.loading, m.file, m.err = false, file, err
			defer bumpGitView(m.viewRevision)
			if file != nil {
				m.choices = make([]git.ConflictChoice, len(file.Hunks))
				if len(file.Hunks) > 0 {
					a.selectGitConflict(v, 0)
				}
			}
		})
	})
}

func (a *App) selectGitConflict(v *gitDiffTab, i int) {
	m := v.conflict
	if m.saving || i < 0 || i >= len(m.choices) {
		return
	}
	m.at = i
	h := m.file.Hunks[i]
	m.current = a.gitConflictEditor(v.name, gitConflictText("gitConflictCurrent"), h.Current)
	m.incoming = a.gitConflictEditor(v.name, gitConflictText("gitConflictIncoming"), h.Incoming)
	a.updateGitConflictPreview(v)
	bumpGitView(m.viewRevision)
}

func (a *App) chooseGitConflict(v *gitDiffTab, choice git.ConflictChoice) {
	m := v.conflict
	if m.saving {
		return
	}
	if m.choices[m.at] == 0 {
		m.resolved++
	}
	m.choices[m.at] = choice
	a.updateGitConflictPreview(v)
	bumpGitView(m.viewRevision)
}

func (a *App) updateGitConflictPreview(v *gitDiffTab) {
	m := v.conflict
	m.preview = a.gitConflictEditor(v.name, gitConflictText("gitConflictPreview"), m.file.Hunks[m.at].Result(m.choices[m.at]))
}

func (a *App) gitConflictEditor(path, label, text string) *editor.State {
	if text == "" {
		return nil
	}
	buf := editor.NewBuffer(strings.TrimSuffix(strings.TrimSuffix(text, "\n"), "\r"))
	if len(text) < workspace.PlainLimit {
		buf.SetLanguage(languageFor(path, buf.Line(0)))
	}
	return &editor.State{Buffer: buf, ReadOnly: true, Label: label, NoFolding: true}
}

func (a *App) saveGitConflict(v *gitDiffTab) {
	m := v.conflict
	root := v.root
	if root == "" {
		root = a.git.root
	}
	workingCopy := a.workingCopyAt(root)
	groupScoped := workingCopy != nil
	busy := a.git.busy
	if groupScoped {
		busy = workingCopy.busy || root == a.git.root && a.git.busy
	}
	if busy || m.file == nil || m.err != nil || len(m.choices) == 0 || m.resolved != len(m.choices) || root == "" {
		return
	}
	ctx, gen, scopeSeq := a.gitCtx(), a.gen, a.git.scopeSeq
	path := workspace.DocPath(a.root, a.realRoot, filepath.Join(root, filepath.FromSlash(v.name)))
	if d := a.docs[path]; d != nil && (d.saving || d.buf != nil && d.buf.Modified()) {
		a.fail(locales.MsgSaveOrCloseTheFileSUnsavedEdits())
		return
	}
	if groupScoped {
		a.setGitWorkingCopyBusy(workingCopy, true)
		if root == a.git.root {
			a.git.resolvingPath = path
			a.setGitBusy(true)
		}
	} else {
		a.git.resolvingPath = path
		a.setGitBusy(true)
	}
	if workingCopy != nil {
		workingCopy.refreshSeq++
		workingCopy.loading = false
		workingCopy.diffSeq++
	}
	m.saving = true
	bumpGitView(m.viewRevision)
	file, choices := m.file, slices.Clone(m.choices)
	a.safeGo("app/git_conflict/saveGitConflict", func() {
		err := file.Resolve(ctx, choices)
		a.post.Post(func() {
			if a.gen != gen || groupScoped && a.workingCopyAt(root) != workingCopy ||
				!groupScoped && (a.git.scopeSeq != scopeSeq || a.git.root != root) {
				return
			}
			if groupScoped {
				a.setGitWorkingCopyBusy(workingCopy, false)
				if root == a.git.root {
					a.git.resolvingPath = ""
					a.setGitBusy(false)
				}
			} else {
				a.git.resolvingPath = ""
				a.setGitBusy(false)
			}
			m.saving = false
			defer bumpGitView(m.viewRevision)
			m.staged, m.err = err == nil, err
			if err == nil {
				m.file, m.choices, m.current, m.incoming, m.preview = nil, nil, nil, nil, nil
				if groupScoped {
					workingCopy.diffSeq++
				} else {
					a.git.diffSeq++
				}
				a.flash(gitConflictText("gitConflictStaged"))
			}
			if d := a.docs[path]; d != nil {
				a.reloadDoc(d)
			}
			if root == a.git.root {
				a.refreshGit()
			} else {
				workingCopy.refreshSeq++
				workingCopy.loading = false
				a.refreshGitWorkingCopy(root)
			}
		})
	})
}

func gitConflictError(err error) string {
	switch {
	case errors.Is(err, git.ErrConflictResolved):
		return gitConflictText("gitConflictAlreadyResolved")
	case errors.Is(err, git.ErrConflictUnsupported):
		return gitConflictText("gitConflictUnsupported")
	case errors.Is(err, git.ErrConflictMarkers):
		return gitConflictText("gitConflictMalformed")
	case errors.Is(err, git.ErrConflictStale):
		return gitConflictText("gitConflictStale")
	default:
		return describeErr(err)
	}
}

func (a *App) gitConflictContent(g *group, v *gitDiffTab) {
	m := v.conflict
	if m.viewRevision == nil {
		m.viewRevision = ui.NewSignal(uint64(0))
	}
	ui.DynamicOn(m.viewRevision.Get, func(uint64) { a.gitConflictDocument(g, v) })
}

func (a *App) gitConflictDocument(g *group, v *gitDiffTab) {
	m := v.conflict
	panel := ui.Column().Key(v).Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Background(func() s.Color { return colors().Editor }))
	panel.Children(func() {
		openFile := func() {
			a.setFocusedGroup(g)
			a.openGitFileIn(a.gitDiffRoot(v), git.Change{Path: v.name})
		}
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case m.loading:
			ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
				ui.Spinner().Style(s.FontSize(12))
				ui.Text(gitConflictText("gitConflictReading")).Style(s.FontSize(12), s.TextColor(mutedColor))
			})
		case m.staged:
			a.message(gitConflictText("gitConflictStaged"), gitConflictText("gitConflictStagedDetail"), gitConflictText("gitConflictOpenFile"), openFile)
		case m.err != nil:
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(12), s.Gap(8)).Children(func() {
				ui.Text(gitConflictText("gitConflictUnavailable")).Style(s.FontSize(15), s.FontWeight(s.Bold))
				ui.Text(gitConflictError(m.err)).Style(s.FontSize(12), s.TextColor(mutedColor), s.MaxWidth(440), s.TextAlign(s.Center))
				ui.Row().Style(s.Gap(6)).Children(func() {
					if m.file != nil || errors.Is(m.err, git.ErrConflictMarkers) {
						ui.Button(gitConflictText("gitConflictOpenFile")).OnClick(openFile)
					}
					ui.Button(locales.Reload()).OnClick(func() { a.loadGitConflict(v) })
				})
			})
		default:
			a.gitConflictToolbar(v, openFile)
			if len(m.choices) == 0 {
				a.message(gitConflictText("gitConflictNoMarkers"), gitConflictText("gitConflictNoMarkersDetail"), "", nil)
				return
			}
			h := m.file.Hunks[m.at]
			ui.Row().Style(s.Grow(1), s.Basis(0), s.Width(s.Fill), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
				a.gitConflictPane(gitConflictText("gitConflictCurrent"), h.CurrentLabel, m.current, gitConflictText("gitConflictNoLines"), a.gitStatusColor('!'))
				ui.Box().Style(s.Width(1), s.Height(s.Fill), s.NoShrink(true), s.Background(separatorColor))
				a.gitConflictPane(gitConflictText("gitConflictIncoming"), h.IncomingLabel, m.incoming, gitConflictText("gitConflictNoLines"), s.Palette.Accent)
			})
			a.gitConflictChoices(v)
			empty := gitConflictText("gitConflictNoLines")
			if m.choices[m.at] == 0 {
				empty = gitConflictText("gitConflictChoose")
			}
			a.gitConflictPane(gitConflictText("gitConflictPreview"), "", m.preview, empty, a.gitStatusColor('A'))
		}
	})
	if a.focusGroupTarget == nil && panel.FocusWithin() {
		a.observeFocusedGroup(g)
	}
}

func (a *App) gitConflictToolbar(v *gitDiffTab, openFile func()) {
	m := v.conflict
	root := a.gitDiffRoot(v)
	busy := a.git.busy
	if workingCopy := a.workingCopyAt(root); workingCopy != nil {
		busy = workingCopy.busy || root == a.git.root && a.git.busy
	}
	ui.Row().Style(s.Width(s.Fill), s.Height(34), s.NoShrink(true), s.Padding(0, 8), s.Gap(5), s.Align(s.Center), s.BorderColor(separatorColor), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(m.choices) > 0 {
			prev, next := gitConflictText("gitConflictPrevious"), gitConflictText("gitConflictNext")
			glyphButton(icons.ChangeUp, prev, prev, false, m.saving || m.at == 0).
				OnClick(func() { a.selectGitConflict(v, m.at-1) })
			glyphButton(icons.ChangeDown, next, next, false, m.saving || m.at+1 == len(m.choices)).
				OnClick(func() { a.selectGitConflict(v, m.at+1) })
			ui.Textf(gitConflictText("gitConflictPosition"), m.at+1, len(m.choices)).Style(s.FontSize(12), s.FontWeight(s.Bold), s.SingleLine(true))
			ui.Textf(gitConflictText("gitConflictLine"), m.file.Hunks[m.at].Line).Style(s.FontSize(11), s.TextColor(mutedColor), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
		}
		ui.Box().Style(s.Grow(1))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(m.choices) > 0 {
			ui.Textf(gitConflictText("gitConflictProgress"), m.resolved, len(m.choices)).Style(s.FontSize(11), s.TextColor(mutedColor), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
		}
		open := gitConflictText("gitConflictOpenFile")
		glyphButton(icons.GitOpen, open, open, false, m.saving).OnClick(openFile)
		reload := gitConflictText("gitConflictReload")
		glyphButton(icons.Refresh, reload, reload, false, m.saving).OnClick(func() { a.loadGitConflict(v) })
		save := gitConflictText("gitConflictSave")
		if m.saving {
			save = gitConflictText("gitConflictSaving")
		}
		ui.PrimaryButton(save).Key("save-resolution").Style(s.FontSize(11), s.Height(24), s.Padding(0, 7)).
			Disabled(busy || len(m.choices) == 0 || m.resolved != len(m.choices)).OnClick(func() { a.saveGitConflict(v) })
	})
}

func (a *App) gitConflictChoices(v *gitDiffTab) {
	m := v.conflict
	ui.Row().Style(s.Width(s.Fill), s.Height(37), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Padding(0, 6), s.Gap(5), s.Background(pillColor), s.BorderColor(separatorColor), s.BorderWidth(1, 0, 1, 0)).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, option := range []struct {
			choice git.ConflictChoice
			label  string
		}{
			{git.KeepCurrent, gitConflictText("gitConflictKeepCurrent")},
			{git.KeepBoth, gitConflictText("gitConflictKeepBoth")},
			{git.KeepIncoming, gitConflictText("gitConflictKeepIncoming")},
		} {
			var b ui.Element
			if m.choices[m.at] == option.choice {
				b = ui.PrimaryButton(option.label).Key(option.choice)
			} else {
				b = ui.Button(option.label).Key(option.choice)
			}
			b.Style(s.FontSize(12), s.Height(25), s.Padding(0, 8)).Disabled(m.saving).OnClick(func() {
				a.chooseGitConflict(v, option.choice)
			})
			if option.choice == git.KeepBoth {
				b.Tooltip(gitConflictText("gitConflictBothOrder"))
			}
		}
	})
}

func (a *App) gitConflictPane(title, label string, st *editor.State, empty string, tint s.Color) {
	ui.Column().Key(title).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Height(26), s.Padding(0, 8), s.Gap(6), s.Align(s.Center), s.Background(pillColor), s.BorderColor(separatorColor), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true), s.Background(tint))
			ui.Text(title).Style(s.FontSize(11), s.FontWeight(s.Bold), s.SingleLine(true))
			if label != "" {
				ui.Text(label).Style(s.FontSize(11), s.TextColor(mutedColor), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st != nil {
			st.Theme = a.edTheme
			a.applyEditorPrefs(st)
			st.LineNumbers = editor.LineNumbersOff
			editor.View(st).Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.MinWidth(0))
		} else {
			ui.Text(empty).Style(s.FontSize(12), s.TextColor(mutedColor), s.Padding(8))
		}
	})
}
