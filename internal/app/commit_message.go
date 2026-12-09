package app

import (
	"slices"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/git"
	"see/locales"
)

const (
	commitMessageSubjectSize = 18
	commitMessageBodySize    = 13
)

// commitDetailsBlock is what every commit detail shows: the message,
// who made it and when, and the same meta rows. The files below it are
// the caller's, as each place shows them.
func (a *App) commitDetailsBlock(v *commitView, openInTab bool) {
	a.commitMessageHeader(v, openInTab)
	a.commitMeta(v)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if v.message.Body != "" {
		ui.Text(v.message.Body).Style(s.FontSize(commitMessageBodySize), s.Width(s.Fill)).Selectable()
	}
}

// commitDetailContent is what both details draw below their scroll:
// the message and meta, then the files, or what is loading or failed.
func (a *App) commitDetailContent(g *group, v *commitView, openInTab bool) {
	a.commitDetailsBlock(v, openInTab)
	// TODO(mygo 1.0): .Background(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(colors().Separator))
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case v.loading:
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Spinner()
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.MsgReadingTheCommit()).Style(s.FontSize(12), s.TextColor(colors().Muted))
		})
	case v.err != "":
		// TODO(mygo 1.0): .TextColor(colors().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(v.err).Style(s.FontSize(12), s.TextColor(colors().Err))
	default:
		if !v.filesLoaded {
			if !v.filesLoading {
				a.loadCommitFilesView(v)
			}
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Spinner()
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.MsgReadingTheCommit()).Style(s.FontSize(12), s.TextColor(colors().Muted))
			})
			return
		}
		a.commitFilesBlock(g, v)
	}
}

// commitMessageHeader draws a commit's subject and its author and
// co-authors.
func (a *App) commitMessageHeader(v *commitView, openInTab bool) {
	cm, msg := v.commit, v.message
	// The log line's subject is the one lists show, and a stash replaces
	// it with the stash's message; the raw message only fills it in when
	// the log line has none.
	subject := cm.Subject
	if subject == "" {
		subject = msg.Subject
	}
	// Not read yet: the log line already tells the co-authors.
	coAuthors := cm.CoAuthors
	if !v.loading && v.err == "" {
		coAuthors = msg.CoAuthors
	}
	ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Text(subject).Style(s.FontSize(commitMessageSubjectSize), s.FontWeight(s.Bold), s.Grow(1), s.Shrink(1)).Selectable()
		if openInTab {
			a.commitOpenInTabButton(cm)
		}
		a.commitHostButton(cm)
	})
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		a.personLine(git.Person{Name: cm.Author, Email: cm.Email}, "", commitWhen(cm, v.details))
		for _, p := range coAuthors {
			// TODO(mygo 1.0): personLine no longer takes a context: give the key to the element it makes with .Key
			a.personLine(p, locales.MsgCoAuthor(), p.Email)
		}
	})
}

func commitWhen(cm git.Commit, d git.CommitDetails) string {
	when := fullDate(cm.Date)
	if d.Committer != "" && d.Committer != cm.Author {
		when += " · " + locales.Catalog.Format(i18n.Locale(), "gitCommittedBy", map[string]any{"name": d.Committer})
	}
	return when
}

// commitMeta is the short hash, signature and refs under every commit
// message.
func (a *App) commitMeta(v *commitView) {
	c := ui.Current()
	cm, d := v.commit, v.details
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(cm.Short).Style(s.FontSize(12), s.TextColor(colors().Muted)).Selectable().Tooltip(cm.Hash)
		glyphButton(icons.Copy, locales.MsgCopyCommitHash(), locales.MsgCopyCommitHash(), false, false).OnClick(func() {
			// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
			c.Services().WriteClipboard(cm.Hash)
			a.flash(locales.MsgCopied() + cm.Short + ".")
		})
		a.commitSignatureBadge(d.Signature)
		a.commitRefs(cm)
	})
}

func (a *App) commitOpenInTabButton(cm git.Commit) {
	glyphButton(icons.OpenInTab, locales.MsgOpenInTab(), locales.MsgOpenInTab(), false, false).OnClick(func() {
		a.openCommit(cm)
	})
}

func (a *App) commitHostButton(cm git.Commit) {
	c := ui.Current()
	link := a.commitLink(cm.Hash)
	if link == "" {
		return
	}
	label := locales.Catalog.Format(i18n.Locale(), "editorContextOpenOnHost", map[string]any{"host": hostName(a.git.web)})
	glyphButton(icons.Link, label, label, false, false).OnClick(func() {
		// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
		c.Services().OpenURL(link)
	})
}

// visibleCommitRefs are the refs a commit shows: the checked-out
// branch when HEAD points at it, and one tag, or the first ref when
// neither. active is the branch to mark, "" for none.
func visibleCommitRefs(cm git.Commit, current string) (shown []string, active string) {
	refs := make([]string, 0, len(cm.Refs))
	for _, ref := range cm.Refs {
		if ref != "HEAD" {
			refs = append(refs, ref)
		}
	}
	if len(refs) == 0 {
		return nil, ""
	}
	if slices.Contains(cm.Refs, "HEAD") && current != "" && slices.Contains(refs, current) {
		shown = append(shown, current)
		active = current
	}
	for _, tag := range cm.Tags {
		if !slices.Contains(shown, tag) {
			shown = append(shown, tag)
			break
		}
	}
	if len(shown) == 0 {
		shown = append(shown, refs[0])
	}
	return shown, active
}

func (a *App) commitRefs(cm git.Commit) {
	shown, active := visibleCommitRefs(cm, a.git.branch)
	for _, ref := range shown {
		refBadge(ref, ref == active)
	}
}

type commitSubjectStyle int

const (
	commitSubjectRow commitSubjectStyle = iota
	commitSubjectPreview
	commitSubjectCaption
)

// commitSubject is a commit's subject where a list or a preview shows
// it on one line, with the sizes and truncation every such place shares.
func commitSubject(subject string, style commitSubjectStyle) ui.Element {
	text := ui.Text(subject)
	switch style {
	case commitSubjectRow:
		// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .FontSize is an attribute now: put s.FontSize(…) in the element's Style, given a signal or a function of the state
		text.FontSize(12).FontWeight(600)
	case commitSubjectPreview:
		// TODO(mygo 1.0): .FontSize is an attribute now: put s.FontSize(…) in the element's Style, given a signal or a function of the state
		text.FontSize(13)
	case commitSubjectCaption:
		// TODO(mygo 1.0): .FontSize is an attribute now: put s.FontSize(…) in the element's Style, given a signal or a function of the state
		text.FontSize(11)
	}
	if style == commitSubjectPreview {
		return text
	}
	// TODO(mygo 1.0): .Shrink is an attribute now: put s.Shrink(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .MinWidth is an attribute now: put s.MinWidth(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Ellipsis is an attribute now: put s.Ellipsis(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .SingleLine is an attribute now: put s.SingleLine(true) in the element's Style, given a signal or a function of the state
	return text.SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
}

// commitSignatureBadge is the key a commit was signed with; an
// unsigned commit shows none. It does not verify the signature.
func (a *App) commitSignatureBadge(sig git.CommitSignature) {
	if !sig.Present() {
		return
	}
	label := locales.MsgCommitSignatureKeyID(sig.Key)
	// TODO(mygo 1.0): .Background(colors().Pill) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	badge := ui.Row().Style(s.Height(18), s.Padding(0, 6), s.Radius(4), s.Gap(4), s.Align(s.Center), s.NoShrink(true), s.Background(colors().Pill)).Label(label)
	badge.Children(func() {
		symbolIcon(icons.Key, 11, colors().Muted)
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(s.FontSize(11), s.TextColor(colors().Muted), s.SingleLine(true), s.NoShrink(true))
	})
}
