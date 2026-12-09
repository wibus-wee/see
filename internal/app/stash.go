package app

import (
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/git"
	"see/locales"
)

// beginStash shows the field that names a stash under the commit field,
// as Xcode's Stash Changes sheet, in the navigator.
func (a *App) beginStash() {
	if a.git.root == "" || len(a.git.changes) == 0 {
		return
	}
	a.sidebarOff.Set(false)
	a.navigator.Set(navGit)
	a.git.changesClosed = false
	a.git.branchDiffMode, a.git.stashing = uncommittedMode, true
}

func (a *App) endStash() {
	a.git.stashing, a.git.stashMessage = false, ""
}

// stashBar is the message field directly under Changes while stashing,
// with Stash and Cancel at its end.
func (a *App) stashBar(level int) {
	can := !a.git.busy && len(a.git.changes) > 0
	stash := func() {
		if !can {
			return
		}
		ctx, root, message := a.wsCtx, a.git.root, a.git.stashMessage
		a.stashJob(locales.GitStashedChanges(), func() error { return git.StashPush(ctx, root, message) }, func() {
			a.git.stashesClosed = false
			a.endStash()
		})
	}
	ui.Row().Style(style.NoShrink(true), style.Width(style.Fill), style.Padding(gitSidebarEmptyInset, sidebarInset, gitSidebarEmptyInset, gitFoldInset(level))).Children(func() {
		// TODO(mygo 1.0): .Background(colors().Pill) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Width(style.Fill), style.Height(gitSidebarComposerHeight), style.Radius(4), style.Background(colors().Pill), style.Padding(0, 3, 0, gitSidebarTextOffset), style.Gap(2), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.git.stashMessage in a *ui.Signal and pass it
			in := ui.TextInput(&a.git.stashMessage).Placeholder(locales.MsgStashMessageOptional()).Key("git-stash-message").Label(locales.MsgStashMessage()).
				Style(style.FontSize(gitSidebarRowLabelSize), style.Grow(1), style.Background(style.Transparent), style.BorderWidth(0), style.Padding(0)).AutoFocus()
			// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
			// TODO(mygo 1.0): an element's shortcuts are .OnShortcut(mods, key, fn) in 1.0, or .OnKey(func(ev ui.KeyEvent) bool { … }) returning whether it took the key; window-wide, ui.Shortcut(mods, key, fn)
			switch {
			case in.Submitted():
				stash()
			case in.Shortcut(0, ui.KeyEscape):
				a.endStash()
			}
			glyphButton(icons.Close, locales.MsgCancelStash(), locales.Cancel(), false, false).OnClick(func() {
				a.endStash()
			})
			tip := locales.Catalog.Format(i18n.Locale(), "msgStashDChanges", map[string]any{"count": len(a.git.changes)})
			b := ui.ButtonBase().Label(locales.MsgStash()).Tooltip(tip).Style(style.Width(22), style.Height(22), style.Radius(11), style.Align(style.Center), style.Justify(style.Center)).Disabled(!can).KeepFocus()
			color := colors().Dim
			if can {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				b.Background(style.Palette.Accent)
				color = style.RGB(0xff, 0xff, 0xff)
			}
			b.Children(func() { symbolIcon(icons.Stash, 12, color) })
			b.OnClick(stash)
		})
	})
}

// stashRows are the stashes under the changes, as Xcode's Stashed
// Changes: newest first, each opening its changes as a commit does.
func (a *App) stashRows(level int) {
	if len(a.git.stashes) == 0 {
		return
	}
	a.gitCompactSectionHeader(locales.MsgStashedChanges(), len(a.git.stashes), &a.git.stashesClosed, level, func() {})
	if a.git.stashesClosed {
		return
	}
	now := time.Now()
	for _, s := range a.git.stashes {
		a.stashRow(s, now, level)
	}
}

func (a *App) stashRow(s git.Stash, now time.Time, level int) {
	c := ui.Current()
	gitInsetRow(gitFoldRowInset(level), func() {
		row := ui.Row().Key("stash:"+s.EntryKey()).Style(style.Width(style.Fill), style.Height(gitSidebarRowHeight), style.Radius(4), style.Align(style.Center))
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		hovered := row.Hovered()
		if a.focus.active == commitTab(s.Hash) {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			row.Background(colors().SelectedRow)
		} else if hovered {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			row.Background(colors().Pill)
		}
		row.ContextMenu(func(m *ui.Menu) {
			m.Item(locales.MsgShowStashedChanges()).OnClick(func() {
				a.openStash(s)
			})
			m.Separator()
			m.Item(locales.MsgApplyStashedChanges()).Disabled(a.git.busy).OnClick(func() {
				a.applyStash(s, false)
			})
			m.Item(locales.MsgApplyAndDropStash()).Disabled(a.git.busy).OnClick(func() {
				a.applyStash(s, true)
			})
			m.Separator()
			m.Item(locales.MsgCopyStashMessage()).OnClick(func() {
				// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
				c.Services().WriteClipboard(s.Message)
			})
			m.Separator()
			m.Item(locales.MsgDropStash()).Disabled(a.git.busy).OnClick(func() {
				a.dropStash(s)
			})
		})
		row.Children(func() {
			detail := s.Ref()
			if s.Branch != "" {
				detail += " · " + s.Branch
			}
			detail += " · " + relativeTime(s.Date, now)
			b := ui.ButtonBase().Label(locales.MsgStash()+": "+s.Message).Tooltip(s.Message+" · "+detail).Description(detail).
				Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Padding(0), style.Radius(4))
			b.Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(gitSidebarColumnGap), style.Align(style.Center)).Children(func() {
					symbolIcon(icons.Stash, gitSidebarIconColumn, colors().Muted)
					ui.Text(s.Message).Style(style.FontSize(gitSidebarRowLabelSize), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
				})
			})
			b.OnClick(func() { a.openStash(s) })
			ui.Box().Style(style.Width(gitSidebarStashActionWidth), style.Height(gitSidebarRowHeight), style.NoShrink(true)).Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if hovered {
					ui.Row().Style(style.Width(style.Fill), style.Height(gitSidebarRowHeight), style.Gap(2), style.Align(style.Center)).Children(func() {
						glyphButton(icons.Stash, locales.Catalog.Format(i18n.Locale(), "msgApplyStashS", map[string]any{"message": s.Message}), locales.MsgApplyStashedChanges(), false, a.git.busy).OnClick(func() {
							a.applyStash(s, false)
						})
						glyphButton(icons.Trash, locales.Catalog.Format(i18n.Locale(), "msgDropStashS", map[string]any{"message": s.Message}), locales.MsgDropStash(), false, a.git.busy).OnClick(func() {
							a.dropStash(s)
						})
					})
				}
			})
		})
	})
}

// openStash shows a stash's changes in a commit tab: a stash is a commit
// whose first parent is the commit it was taken on.
func (a *App) openStash(s git.Stash) {
	gen, scopeSeq, ctx, root := a.gen, a.git.scopeSeq, a.wsCtx, a.git.root
	go func() {
		cm, err := git.ReadCommit(ctx, root, s.Hash)
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq {
				return
			}
			if err != nil {
				a.fail(locales.MsgGit() + " " + gitErrLine(err))
				return
			}
			cm.Subject = s.Message
			a.openCommit(cm)
		})
	}()
}

func (a *App) applyStash(s git.Stash, drop bool) {
	ctx, root := a.wsCtx, a.git.root
	done := locales.MsgAppliedStashedChanges()
	if drop {
		done = locales.MsgAppliedAndDroppedTheStash()
	}
	a.stashJob(done, func() error { return git.StashApply(ctx, root, s, drop) }, nil)
}

// dropStash asks before a stash is dropped, as git keeps no way back.
func (a *App) dropStash(s git.Stash) {
	if a.git.busy || a.deleteConfirm.Get() != nil {
		return
	}
	q := &confirmation{message: locales.Catalog.Format(i18n.Locale(), "msgDropTheStashSItsChangesCannotBeRecovered", map[string]any{"message": s.Message})}
	q.actions = []action{
		{locales.MsgDropStashAction(), func() {
			if a.deleteConfirm.Get() != q {
				return
			}
			a.deleteConfirm.Set(nil)
			ctx, root := a.wsCtx, a.git.root
			a.stashJob(locales.MsgDroppedTheStash(), func() error { return git.StashDrop(ctx, root, s) }, nil)
		}},
		{locales.Cancel(), func() {
			if a.deleteConfirm.Get() == q {
				a.deleteConfirm.Set(nil)
			}
		}},
	}
	a.deleteConfirm.Set(q)
}

// stashJob runs a stash command as a branch switch is run, once no file
// has edits it would write over; ok runs when it succeeds.
func (a *App) stashJob(done string, job func() error, ok func()) {
	if a.git.busy || a.git.root == "" {
		return
	}
	if len(a.dirtyDocs()) > 0 {
		a.fail(locales.MsgSaveOrRevertUnsavedEditsFirst())
		return
	}
	a.runBranchJob(done, func() error {
		err := job()
		if err == nil && ok != nil {
			a.post.Post(ok)
		}
		return err
	})
}
