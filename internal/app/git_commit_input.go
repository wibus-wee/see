package app

import (
	"strings"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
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
	gitCommitNone            gitCommitKind = iota // no message, or another action runs
	gitCommitReady                                // staged changes, or a merge in progress
	gitCommitConfirmStageAll                      // unstaged changes, none staged
	gitCommitConfirmEmpty                         // nothing to commit at all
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

// gitCommitBar draws the commit composer for a checkout (either the active
// repository when workingCopy is nil, or a grouped working copy).
func (a *App) gitCommitBar(root string, workingCopy *gitWorkingCopy, staged int, conflicted bool, level int) {
	if conflicted {
		return
	}
	checkout := a.gitCheckout(workingCopy)
	key := "git-commit-message"
	if workingCopy != nil {
		key += ":" + root
	}
	kind := func(message string) gitCommitKind {
		return gitCommitKindOf(checkout.changes, checkout.merging, message, a.gitCheckoutBusy(root, workingCopy))
	}
	commit := func() {
		a.commitGitCheckoutChanges(root, workingCopy, kind(checkout.message))
	}
	a.gitComposer(key, &checkout.message, kind, staged, checkout.merging, level, commit)
}

// commitGitCheckoutChanges is what a checkout's composer does on commit: it
// commits the staged changes, or asks to stage everything first, as VSCode
// does, or to make an empty commit when nothing is left to stage.
func (a *App) commitGitCheckoutChanges(root string, workingCopy *gitWorkingCopy, kind gitCommitKind) {
	checkout := a.gitCheckout(workingCopy)
	// The question's yes answers for this checkout: the main repository's
	// own busy covers a working copy that is the active one too.
	busy := func() bool {
		return a.gitCheckoutBusy(root, workingCopy)
	}
	switch kind {
	case gitCommitReady:
		a.runGitCheckoutActions(root, workingCopy, [][]string{{"commit", "-m", checkout.message}})
	case gitCommitConfirmStageAll:
		message := checkout.message
		a.askGitCommit(locales.GitCommitNoStaged(), locales.GitCommitStageAll(), busy, func() {
			a.runGitCheckoutActions(root, workingCopy, [][]string{{"add", "-A"}, {"commit", "-m", message}})
		})
	case gitCommitConfirmEmpty:
		message := checkout.message
		a.askGitCommit(locales.GitCommitEmpty(), locales.GitCommitEmptyYes(), busy, func() {
			a.runGitCheckoutActions(root, workingCopy, [][]string{{"commit", "--allow-empty", "-m", message}})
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
	if a.deleteConfirm.Get() != nil {
		return
	}
	q := &confirmation{message: question}
	q.actions = []action{
		{yes, func() {
			if a.deleteConfirm.Get() != q {
				return
			}
			if busy() {
				a.flash(locales.MsgGitBusyTryAgain())
				return
			}
			a.deleteConfirm.Set(nil)
			commit()
		}},
		{locales.Cancel(), func() {
			if a.deleteConfirm.Get() == q {
				a.deleteConfirm.Set(nil)
			}
		}},
	}
	a.deleteConfirm.Set(q)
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
func (a *App) gitComposer(key string, message *string, kind func(string) gitCommitKind, staged int, merging bool, level int, commit func()) {
	tip := locales.Catalog.Format(i18n.Locale(), "msgCommitDStagedChanges", map[string]any{"count": staged})
	if merging {
		tip = gitConflictText("gitCommitMerge")
	}
	ui.Column().Style(s.NoShrink(true), s.Width(s.Fill)).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(separatorColor))
		ui.Row().Style(s.Width(s.Fill), s.Padding(3, sidebarInset, 3, gitFoldInset(level)), s.Align(s.Center)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Radius(gitComposerControlSize/2+gitComposerInset), s.Background(pillColor), s.Padding(gitComposerInset, gitComposerInset, gitComposerInset, gitComposerTextInset), s.Gap(4), s.Align(s.End)).Children(func() {
				input := ui.NewSignal(*message)
				can := func() bool { return kind(input.Get()) != gitCommitNone }
				in := ui.TextAreaBase(input).OnChange(func() { *message = input.Get() }).Placeholder(locales.MsgCommitMessage()).
					Lines(1, 8).Key(key).Label(locales.MsgCommitMessage()).
					Style(s.FontSize(12), s.FixedLineHeight(gitComposerLineHeight), s.Grow(1), s.Padding((gitComposerControlSize-gitComposerLineHeight)/2, 0))
				in.OnShortcut(ui.Cmd, ui.KeyEnter, commit)
				b := ui.ButtonBase().Label(locales.MsgCommit()).Tooltip(tip).Style(s.Width(gitComposerControlSize), s.Height(gitComposerControlSize), s.Radius(gitComposerControlSize/2), s.Align(s.Center), s.Justify(s.Center)).Disabled(func() bool { return !can() }).KeepFocus()
				b.Style(s.When(can, s.Background(s.Palette.Accent)))
				b.Children(func() {
					ui.Show(can, func() { symbolIcon(icons.CommitArrow, 12, s.RGB(0xff, 0xff, 0xff)) }, func() {
						symbolIcon(icons.CommitArrow, 12, colors().Dim)
					})
				})
				b.OnClick(commit)
			})
		})
	})
}
