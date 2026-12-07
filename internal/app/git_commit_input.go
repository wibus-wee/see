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
	a.gitComposer(c, "git-commit-message", &a.git.message, kind, staged, a.git.merging, 0, commit)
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
		a.askGitCommit(locales.GitCommitNoStaged(), locales.GitCommitStageAll(), func() bool { return a.git.busy }, func() {
			a.gitActions([][]string{{"add", "-A"}, {"commit", "-m", message}})
		})
	case gitCommitConfirmEmpty:
		message := a.git.message
		a.askGitCommit(locales.GitCommitEmpty(), locales.GitCommitEmptyYes(), func() bool { return a.git.busy }, func() {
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
	a.gitComposer(c, "git-commit-message:"+root, &workingCopy.message, kind, staged, workingCopy.merging, level, commit)
}

func (a *App) commitGitWorkingCopyChanges(root string, workingCopy *gitWorkingCopy, kind gitCommitKind) {
	// The question's yes answers for this checkout: the main repository's
	// own busy covers a working copy that is the active one too.
	workingCopyBusy := func() bool {
		return workingCopy.busy || root == a.git.root && a.git.busy
	}
	switch kind {
	case gitCommitReady:
		a.runGitWorkingCopyActions(root, [][]string{{"commit", "-m", workingCopy.message}})
	case gitCommitConfirmStageAll:
		message := workingCopy.message
		a.askGitCommit(locales.GitCommitNoStaged(), locales.GitCommitStageAll(), workingCopyBusy, func() {
			a.runGitWorkingCopyActions(root, [][]string{{"add", "-A"}, {"commit", "-m", message}})
		})
	case gitCommitConfirmEmpty:
		message := workingCopy.message
		a.askGitCommit(locales.GitCommitEmpty(), locales.GitCommitEmptyYes(), workingCopyBusy, func() {
			a.runGitWorkingCopyActions(root, [][]string{{"commit", "--allow-empty", "-m", message}})
		})
	}
}

// committedSubject is the commit's first line, for the flash telling a
// commit of any kind — staged, staged first, or empty — in the same
// words: what was committed, not how it was staged.
func committedSubject(steps [][]string) string {
	last := steps[len(steps)-1]
	if len(last) >= 3 && last[len(last)-2] == "-m" {
		subject, _, _ := strings.Cut(last[len(last)-1], "\n")
		return strings.TrimSpace(subject)
	}
	return ""
}

// askGitCommit is the one modal the composer asks with, reusing the
// question shell discards and removals use: it cancels on Escape and a
// click outside, and commits only while nothing else runs in the
// checkout it confirms for, which busy reports: answering yes while it
// is busy keeps the question there rather than closing it over a commit
// that does not run.
func (a *App) askGitCommit(question, yes string, busy func() bool, commit func()) {
	if a.deleteConfirm != nil {
		return
	}
	q := &confirmation{message: question}
	q.actions = []action{
		{yes, func() {
			if a.deleteConfirm != q {
				return
			}
			if busy() {
				a.flash(locales.MsgGitBusyTryAgain())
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

// A one-line draft is as tall as the commit control, so its text sits
// centred in the capsule, and every line after it grows the field below.
const (
	gitComposerControlSize = 22
	gitComposerLineHeight  = 16
	gitComposerInset       = 3
	gitComposerTextInset   = 12
)

// gitComposer draws the commit message input and the commit control of
// one checkout. As VSCode's input, Enter adds a line and the field grows
// to eight of them before it scrolls, and only Cmd+Enter, or the control
// itself, commits. The control stays one keystroke away whatever it asks
// first: the question answers with a click, not the draft retyped.
func (a *App) gitComposer(c *ui.Context, key string, message *string, kind gitCommitKind, staged int, merging bool, level int, commit func()) {
	can := kind != gitCommitNone
	tip := locales.Catalog.Format(i18n.Locale(), "msgCommitDStagedChanges", map[string]any{"count": staged})
	if merging {
		tip = gitConflictText("gitCommitMerge")
	}
	ui.Column(c).Shrink(0).FillWidth().Children(func() {
		ui.Box(c).FillWidth().Height(1).Background(colors(c).Separator)
		ui.Row(c).FillWidth().Padding(3, sidebarInset, 3, gitFoldInset(level)).AlignItems(ui.Center).Children(func() {
			ui.Row(c).FillWidth().Radius(gitComposerControlSize/2+gitComposerInset).Background(colors(c).Pill).
				Padding(gitComposerInset, gitComposerInset, gitComposerInset, gitComposerTextInset).Gap(4).AlignItems(ui.End).Children(func() {
				in := ui.TextAreaBase(c.Key(key), message).Placeholder(locales.MsgCommitMessage()).Label(locales.MsgCommitMessage()).
					FontSize(12).FixedLineHeight(gitComposerLineHeight).Lines(1, 8).Grow(1).
					Padding((gitComposerControlSize-gitComposerLineHeight)/2, 0)
				in.OnShortcut(ui.Cmd, ui.KeyEnter, commit)
				b := ui.ButtonBase(c).Label(locales.MsgCommit()).Tooltip(tip).Size(gitComposerControlSize, gitComposerControlSize).Radius(gitComposerControlSize / 2).Center().Disabled(!can).KeepFocus()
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

