package app

import (
	"context"

	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
	"see/locales"
)

// commitFilesAtOnce is how many of a commit's files show as diffs
// before the rest wait for a click, so that a large commit opens
// quickly.
const commitFilesAtOnce = 20

// commitFile is a file of a commit, and its diff unless git has no
// lines of it to show.
type commitFile struct {
	path, oldPath  string
	commit         string // a stash's untracked file lives in a commit of its own
	added, deleted int    // -1 each for a binary file
	diff           *editor.DiffState
	patch          editor.FilePatch
}

// readCommitFiles reads the files of a commit and their diffs. A
// stash's untracked files are in commits of their own, whose diffs come
// with them. Files stay listed when a patch cannot be read.
func (a *App) readCommitFiles(ctx context.Context, root, hash string, d git.CommitDetails) []commitFile {
	var patches []editor.FilePatch
	if out, err := git.CommitPatch(ctx, root, hash); err == nil {
		patches, _ = editor.ParsePatch(string(out))
	}
	for _, f := range d.Files {
		if f.Commit == "" {
			continue
		}
		diff, err := git.CommitFileDiff(ctx, root, f.Commit, f)
		if err != nil {
			continue
		}
		p, _ := editor.ParsePatch(string(diff))
		patches = append(patches, p...)
	}
	return a.commitFilesFromPatches(d.Files, patches)
}

// readCommitSummary is a commit's message and the files it changed,
// before their patches.
func (a *App) readCommitSummary(ctx context.Context, root, hash, email string) (git.CommitDetails, git.Message, error) {
	d, err := git.Show(ctx, root, hash)
	if err != nil {
		return d, git.Message{}, err
	}
	return d, git.ParseMessage(d.Body, email), nil
}

// readCommitDetails is what every commit detail loads: its message,
// and its files with their diffs.
func (a *App) readCommitDetails(ctx context.Context, root, hash, email string) (git.CommitDetails, git.Message, []commitFile, error) {
	d, msg, err := a.readCommitSummary(ctx, root, hash, email)
	if err != nil {
		return d, msg, nil, err
	}
	return d, msg, a.readCommitFiles(ctx, root, hash, d), nil
}

// commitFilesFromPatches are a commit's files in git's order, each with
// the diff of its patch.
func (a *App) commitFilesFromPatches(stats []git.FileStat, patches []editor.FilePatch) []commitFile {
	byName := map[string]editor.FilePatch{}
	for _, p := range patches {
		name := p.NewName
		if name == "" {
			name = p.OldName
		}
		byName[name] = p
	}
	files := make([]commitFile, 0, len(stats))
	for _, f := range stats {
		cf := commitFile{path: f.Path, oldPath: f.OldPath, commit: f.Commit, added: f.Added, deleted: f.Deleted}
		if p, ok := byName[f.Path]; ok && !p.Binary && len(p.Hunks) > 0 {
			d := &editor.DiffState{Theme: a.edTheme, FitContent: true}
			a.setDiffPatch(d, p, false)
			a.applyDiffPrefs(d)
			cf.diff = d
			cf.patch = p
		}
		files = append(files, cf)
	}
	return files
}

// commitFilesBlock is a commit's files: a summary line, then each file
// under a head that folds its diff away, the first ones unfolded.
func (a *App) commitFilesBlock(g *group, v *commitView) {
	files, cm := v.files, v.commit
	type fileStat struct{ add, del int }
	stats := make([]fileStat, len(files))
	added, deleted := 0, 0
	for i, f := range files {
		plus, minus := a.diffStats(f.diff, f.added, f.deleted)
		stats[i] = fileStat{plus, minus}
		added += max(plus, 0)
		deleted += max(minus, 0)
	}
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.MsgDFileSChanged(len(files))).Style(s.FontSize(13), s.FontWeight(s.Bold))
		// TODO(mygo 1.0): .TextColor(a.gitStatusColor('A')) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Textf("+%d", added).Style(s.FontSize(12), s.TextColor(a.gitStatusColor('A')))
		// TODO(mygo 1.0): .TextColor(a.gitStatusColor('D')) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Textf("−%d", deleted).Style(s.FontSize(12), s.TextColor(a.gitStatusColor('D')))
	})
	if v.collapsed == nil {
		v.collapsed = map[string]bool{}
	}
	if v.shown <= 0 {
		v.shown = commitFilesAtOnce
	}
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for i, f := range files {
		if i >= v.shown {
			rest := len(files) - v.shown
			// TODO(mygo 1.0): this handler changes v.shown, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.MsgShowDMoreFileS(rest)).Style(s.FontSize(12)).OnClick(func() {
				v.shown += commitFilesAtOnce
			})
			return
		}
		folded, stat := v.collapsed[f.path], stats[i]
		// TODO(mygo 1.0): .BorderColor(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		a.activityRegion(ui.Column().Key(f.path), filepath.Join(v.root, f.path), true).Style(s.Width(s.Fill), s.Radius(6), s.BorderWidth(1), s.BorderColor(colors().Separator)).Children(func() {
			// TODO(mygo 1.0): .Background(colors().Pill) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			head := ui.Row().Style(s.Width(s.Fill), s.Height(30), s.Padding(0, 10), s.Gap(8), s.Align(s.Center), s.Background(colors().Pill), s.Cursor(s.CursorPointer)).Label(f.path).Tooltip(commitFileHint(folded))
			head.OnClick(func() { v.collapsed[f.path] = !v.collapsed[f.path] })
			head.ContextMenu(func(m *ui.Menu) {
				m.Item(locales.MsgCommitFileOpenDiff()).OnClick(func() {
					a.openCommitFile(g, cm, git.FileStat{
						Path: f.path, OldPath: f.oldPath, Added: f.added, Deleted: f.deleted, Commit: f.commit,
					})
				})
			})
			head.Children(func() {
				fileIcon(filepath.Base(f.path), 14)
				name := filepath.ToSlash(f.path)
				if f.oldPath != "" {
					name = filepath.ToSlash(f.oldPath) + " → " + name
				}
				ui.Text(name).Style(s.FontSize(12), s.FontWeight(s.Bold), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
				ui.Box().Style(s.Grow(1))
				if f.added < 0 {
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.MsgBinary()).Style(s.FontSize(11), s.TextColor(colors().Muted))
				} else {
					// TODO(mygo 1.0): .TextColor(a.gitStatusColor('A')) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf("+%d", stat.add).Style(s.FontSize(11), s.TextColor(a.gitStatusColor('A')))
					// TODO(mygo 1.0): .TextColor(a.gitStatusColor('D')) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf("−%d", stat.del).Style(s.FontSize(11), s.TextColor(a.gitStatusColor('D')))
				}
				if folded {
					symbolIcon(icons.ChangeDown, 10, colors().Muted)
				} else {
					symbolIcon(icons.ChangeUp, 10, colors().Muted)
				}
			})
			if folded {
				return
			}
			if f.diff == nil {
				what := locales.MsgNoChangesToShow()
				if f.added < 0 {
					what = locales.MsgBinaryFileNotShown()
				}
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(what).Style(s.FontSize(12), s.TextColor(colors().Muted), s.Padding(10, 12))
				return
			}
			if a.diffChangesHidden(f.diff) {
				a.hiddenWhitespaceDiff()
			} else {
				editor.DiffView(f.diff).FillWidth()
			}
		})
	}
}

func commitFileHint(folded bool) string {
	if folded {
		return locales.MsgCommitFileUnfoldHint()
	}
	return locales.MsgCommitFileFoldHint()
}
