package app

import (
	"see/locales"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/git"
)

// Jumping through the log, and the commit rows' actions: the
// files a commit changed, its comparison with its parent on the host,
// and the date of the history the log opens, as Fork's and Peek's.

// jumpToDate is the log's date field's overlay.
type jumpToDate struct {
	open, loading bool
	query, err    string
}

// showTheWholeHistory opens the log at the repository's history again,
// from a scope of one file's.
func (a *App) openWholeLog() {
	a.openGitLog()
	v := a.focus.diffs[gitLogTab].log
	if v.path == "" {
		return
	}
	v.path, v.pending, v.reading = "", "", false
	v.detail, v.selected = nil, ""
	a.git.history.stale = true
	a.syncHistory()
}

// canShowFileHistory reports whether the focused tab is a file of the
// repository, whose history there is to show.
func (a *App) canShowFileHistory() bool {
	if a.focus == nil || a.git.root == "" {
		return false
	}
	_, ok := a.gitRelPath(a.activePath())
	return ok
}

// showActiveFileHistory opens the log at the active file's history.
func (a *App) showActiveFileHistory() {
	if a.canShowFileHistory() {
		a.showFileHistory(a.activePath())
	}
}

// revealLogRef shows the commit revision names in the log: HEAD, a
// branch's tip.
func (a *App) revealLogRef(revision string) {
	if a.git.root == "" {
		return
	}
	gen, scopeSeq, ctx, root := a.gen, a.git.scopeSeq, a.wsCtx, a.git.root
	go func() {
		hash := git.Resolve(ctx, root, revision)
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq {
				return
			}
			if hash == "" {
				a.fail(logText("gitLogNoRevision") + revision + "”")
				return
			}
			a.revealLogCommit(hash)
		})
	}()
}

// openJumpToDate shows the date field of the log's Jump to Date.
func (a *App) openJumpToDate() {
	if a.git.root == "" {
		return
	}
	a.jumpDate = jumpToDate{open: true}
}

// jumpToDatePanel is the date field's overlay, as the command palette's.
func (a *App) jumpToDatePanel() {
	c := ui.Current()
	j := &a.jumpDate
	// TODO(mygo 1.0):  (left as it is: the if has an init, an else, or leaves the function)
	// TODO(mygo 1.0): c.Shortcut(mods, key) is gone: use ui.Shortcut(mods, key, func() { … })
	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
	if c.Shortcut(0, ui.KeyEscape) {
		j.open = false
		return
	}
	ui.Overlay(func() {
		backdrop := ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Align(s.Center), s.Background(s.RGBA(0, 0, 0, 0.18)))
		backdrop.OnClick(func() { j.open = false })
		backdrop.Children(func() {
			// TODO(mygo 1.0): .Border(colors().PopoverEdge) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			panel := ui.Column().Style(s.Margin(90, 0, 0, 0), s.Width(420), s.Radius(14), s.Padding(8), s.Gap(6), s.BorderWidth(1), s.BorderColor(colors().PopoverEdge), s.Shadow(s.BoxShadow{X: 0, Y: 18, Blur: 48, Spread: 0, Color: s.RGBA(0, 0, 0, 0.5)})).Material(popoverGlass())
			panel.OnClick(func() {}) // clicks on the panel stay on it
			panel.Children(func() {
				ui.Row().Style(s.Padding(4, 8), s.Gap(8), s.Align(s.Center)).Children(func() {
					symbolIcon(icons.Search, 16, colors().Muted)
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep j.query in a *ui.Signal and pass it
					in := ui.TextInput(&j.query).Placeholder("2006-01-02").Label(logText("gitLogJumpToDate")).
						Style(s.FontSize(16), s.Grow(1), s.Background(s.Transparent), s.BorderWidth(0)).AutoFocus()
					// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
					// TODO(mygo 1.0): an element's shortcuts are .OnShortcut(mods, key, fn) in 1.0, or .OnKey(func(ev ui.KeyEvent) bool { … }) returning whether it took the key; window-wide, ui.Shortcut(mods, key, fn)
					switch {
					case in.Submitted():
						a.jumpLogToDate()
					case in.Shortcut(0, ui.KeyEscape):
						j.open = false
					}
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if j.loading {
						ui.Spinner().Style(s.FontSize(12))
					}
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if j.err != "" {
					// TODO(mygo 1.0): .TextColor(colors().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(j.err).Style(s.TextColor(colors().Err), s.FontSize(12), s.Padding(8))
				}
			})
		})
	})
}

// jumpLogToDate finds the newest commit at or before the date typed and
// reveals it in the log.
func (a *App) jumpLogToDate() {
	j := &a.jumpDate
	date := strings.TrimSpace(j.query)
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		j.err = logText("gitLogNotADate")
		return
	}
	if j.loading {
		return
	}
	j.loading, j.err = true, ""
	gen, scopeSeq, ctx, root := a.gen, a.git.scopeSeq, a.wsCtx, a.git.root
	go func() {
		hash, err := git.CommitBefore(ctx, root, date)
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq {
				return
			}
			j.loading = false
			switch {
			case err != nil:
				j.err = gitErrLine(err)
			case hash == "":
				j.err = logText("gitLogNoCommitOnOrBefore") + date
			default:
				j.open = false
				a.revealLogCommit(hash)
			}
		})
	}()
}

// changedPaths are the paths a commit changed, one a line: the new
// path, and the old one before it when it renamed the file, as
// "old -> new".
func changedPaths(files []git.FileStat) string {
	var lines []string
	for _, f := range files {
		line := f.Path
		if f.OldPath != "" {
			line = f.OldPath + " -> " + line
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// compareLink is the page comparing a commit with its first parent on
// the repository's host, as hosts put it at compare/base...head; "" for
// a host whose comparison is elsewhere, as Bitbucket's.
func (a *App) compareLink(cm git.Commit) string {
	if len(cm.Parents) == 0 || a.git.web == "" {
		return ""
	}
	switch hostName(a.git.web) {
	case "GitHub", "GitLab", "Codeberg":
	default:
		return ""
	}
	return a.git.web + "/compare/" + cm.Parents[0] + "..." + cm.Hash
}

// copyChangedPaths copies a commit's changed paths, reading them when
// the row has them not yet.
func (a *App) copyChangedPaths(cm git.Commit) {
	if a.git.root == "" {
		return
	}
	gen, scopeSeq, ctx, root := a.gen, a.git.scopeSeq, a.wsCtx, a.git.root
	go func() {
		d, err := git.Show(ctx, root, cm.Hash)
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq {
				return
			}
			if err != nil {
				a.fail(locales.MsgGit() + gitErrLine(err))
				return
			}
			if len(d.Files) == 0 {
				a.note(locales.MsgTheCommitChangesNoFiles())
				return
			}
			text := changedPaths(d.Files)
			a.services.WriteClipboard(text)
			a.flash(locales.MsgCopied() + firstPath(text))
		})
	}()
}

// firstPath is a changed-paths text's first line, for the note.
func firstPath(text string) string {
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		return text[:i] + "…"
	}
	return text
}

// commitRowItems are the items of a commit row's menu, the log's and
// the navigator's: copies, and its pages on the repository's host.
func (a *App) commitRowItems(m *ui.Menu, cm git.Commit) {
	c := ui.Current()
	m.Item(locales.MsgCopyChangedFilePaths()).OnClick(func() {
		a.copyChangedPaths(cm)
	})
	if link := a.commitLink(cm.Hash); link != "" {
		m.Separator()
		m.Item(locales.Catalog.Format(i18n.Locale(), "editorContextOpenOnHost", map[string]any{"host": hostName(a.git.web)})).OnClick(func() {
			// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
			c.Services().OpenURL(link)
		})
	}
	if link := a.compareLink(cm); link != "" {
		m.Item(locales.MsgOpenCompareOn() + hostName(a.git.web)).OnClick(func() {
			c.Services().OpenURL(link)
		})
	}
	m.Separator()
	m.Item(locales.GitCreateTagAction()).Disabled(a.git.busy).OnClick(func() {
		a.openCreateTag(cm.Hash, cm.Short+" · "+cm.Subject)
	})
	m.Item(locales.GitCherryPick()).Disabled(a.git.busy).OnClick(func() {
		a.cherryPick(cm)
	})
}
