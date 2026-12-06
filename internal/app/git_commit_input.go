package app

import (
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"see/internal/git"
	"see/locales"
)

// gitCommitKind is what pressing the commit control does, as VSCode's
// commit does: the staged changes commit at once; none staged, the user
// is asked to stage everything first, or to make an empty commit when
// there is nothing to stage.
type gitCommitKind int

const (
	gitCommitNone gitCommitKind = iota // no message, or another action runs
	gitCommitReady                     // staged changes, or a merge in progress
	gitCommitConfirmStageAll           // unstaged changes, none staged
	gitCommitConfirmEmpty              // nothing to commit at all
)

// gitCommitKindOf decides what committing in a checkout does, from the
// changes its read shows.
func gitCommitKindOf(changes []git.Change, merging bool, message string, busy bool) gitCommitKind {
	if busy || strings.TrimSpace(message) == "" {
		return gitCommitNone
	}
	if merging {
		return gitCommitReady
	}
	if len(gitChangesInSection(changes, true)) > 0 {
		return gitCommitReady
	}
	if len(gitChangesInSection(changes, false)) > 0 {
		return gitCommitConfirmStageAll
	}
	return gitCommitConfirmEmpty
}

// commitBar is the fixed composer below the Git changes tree.
func (a *App) commitBar(c *ui.Context, staged int, conflicted bool) {
	if conflicted {
		return
	}
	kind := gitCommitKindOf(a.git.changes, a.git.merging, a.git.message, a.git.busy)
	commit := func() {
		a.commitGitChanges(kind)
	}
	a.gitComposer(c, "git-commit-message", &a.git.message, kind, staged, a.git.merging, 0, 12, commit)
}

// commitGitChanges is what the repository's composer does on commit: it
// commits the staged changes, or asks to stage everything first, as
// VSCode does, or to make an empty commit when nothing is left to stage.
func (a *App) commitGitChanges(kind gitCommitKind) {
	switch kind {
	case gitCommitReady:
		a.gitActions([][]string{{"commit", "-m", a.git.message}})
	case gitCommitConfirmStageAll:
		message := a.git.message
		a.askGitCommit(locales.GitCommitNoStaged(), locales.GitCommitStageAll(), func() {
			a.gitActions([][]string{{"add", "-A"}, {"commit", "-m", message}})
		})
	case gitCommitConfirmEmpty:
		message := a.git.message
		a.askGitCommit(locales.GitCommitEmpty(), locales.GitCommitEmptyYes(), func() {
			a.gitActions([][]string{{"commit", "--allow-empty", "-m", message}})
		})
	}
}

func (a *App) gitWorkingCopyCommitBar(c *ui.Context, root string, workingCopy *gitWorkingCopy, staged int, conflicted bool, level int) {
	if conflicted {
		return
	}
	busy := workingCopy.busy || root == a.git.root && a.git.busy
	kind := gitCommitKindOf(workingCopy.changes, workingCopy.merging, workingCopy.message, busy)
	commit := func() {
		a.commitGitWorkingCopyChanges(root, workingCopy, kind)
	}
	a.gitComposer(c, "git-commit-message:"+root, &workingCopy.message, kind, staged, workingCopy.merging, level, gitSidebarTreeIndent+gitSidebarTextOffset, commit)
}

func (a *App) commitGitWorkingCopyChanges(root string, workingCopy *gitWorkingCopy, kind gitCommitKind) {
	switch kind {
	case gitCommitReady:
		a.runGitWorkingCopyActions(root, [][]string{{"commit", "-m", workingCopy.message}})
	case gitCommitConfirmStageAll:
		message := workingCopy.message
		a.askGitCommit(locales.GitCommitNoStaged(), locales.GitCommitStageAll(), func() {
			a.runGitWorkingCopyActions(root, [][]string{{"add", "-A"}, {"commit", "-m", message}})
		})
	case gitCommitConfirmEmpty:
		message := workingCopy.message
		a.askGitCommit(locales.GitCommitEmpty(), locales.GitCommitEmptyYes(), func() {
			a.runGitWorkingCopyActions(root, [][]string{{"commit", "--allow-empty", "-m", message}})
		})
	}
}

// askGitCommit is the one modal the composer asks with, reusing the
// question shell discards and removals use: it cancels on Escape and a
// click outside, and commits only while nothing else runs.
func (a *App) askGitCommit(question, yes string, commit func()) {
	if a.deleteConfirm != nil {
		return
	}
	q := &confirmation{message: question}
	q.actions = []action{
		{yes, func() {
			if a.deleteConfirm != q || a.git.busy {
				return
			}
			a.deleteConfirm = nil
			commit()
		}},
		{locales.Cancel(), func() {
			if a.deleteConfirm == q {
				a.deleteConfirm = nil
			}
		}},
	}
	a.deleteConfirm = q
}

// gitComposer draws the commit message input and the commit control of
// one checkout. As VSCode's input, Enter adds a line and the field grows
// to eight of them before it scrolls, and only Cmd+Enter, or the control
// itself, commits. The control stays one keystroke away whatever it asks
// first: the question answers with a click, not the draft retyped.
func (a *App) gitComposer(c *ui.Context, key string, message *string, kind gitCommitKind, staged int, merging bool, level int, padLeft float32, commit func()) {
	can := kind != gitCommitNone
	tip := locales.Catalog.Format(i18n.Locale(), "msgCommitDStagedChanges", map[string]any{"count": staged})
	if merging {
		tip = gitConflictText("gitCommitMerge")
	}
	ui.Column(c).Shrink(0).FillWidth().Children(func() {
		ui.Box(c).FillWidth().Height(1).Background(colors(c).Separator)
		ui.Row(c).FillWidth().Padding(3, sidebarInset, 3, gitFoldInset(level)).AlignItems(ui.Center).Children(func() {
			ui.Row(c).FillWidth().Radius(14).Background(colors(c).Pill).
				Padding(3, 3, 3, padLeft).Gap(4).AlignItems(ui.End).Children(func() {
				in := ui.TextAreaBase(c.Key(key), message).Placeholder(locales.MsgCommitMessage()).Label(locales.MsgCommitMessage()).
					FontSize(12).Lines(1, 8).Grow(1).Padding(0)
				in.OnShortcut(ui.Cmd, ui.KeyEnter, commit)
				b := ui.ButtonBase(c).Label(locales.MsgCommit()).Tooltip(tip).Size(22, 22).Radius(11).Center().Disabled(!can).KeepFocus()
				color := colors(c).Dim
				if can {
					b.Background(c.Theme().Accent)
					color = ui.RGB(0xff, 0xff, 0xff)
				}
				b.Children(func() { symbolIcon(c, icons.CommitArrow, 12, color) })
				b.OnClick(commit)
			})
		})
	})
}

