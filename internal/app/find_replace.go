package app

import (
	"errors"
	"os"
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/search"
	"see/locales"
)

func (a *App) findReplaceControls() {
	f := &a.find
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep f.replacement in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ui.TextInput(&f.replacement).Placeholder(locales.MsgReplaceWith()).Label(locales.MsgReplaceWith()).
			Tooltip(locales.MsgReplaceLiteralHint()).Style(s.Grow(1), s.Shrink(1)).Disabled(f.replacing).Changed() {
			f.confirm = false
			f.replaceNote = ""
		}
		ui.Button(locales.WorkspaceReplaceAll() + "…").Style(s.NoShrink(true)).
			Disabled(!f.canReplace() || f.stats.Truncated || f.confirm).
			Tooltip(locales.MsgReviewWorkspaceReplacement()).OnClick(func() {
			if f.canReplace() && !f.stats.Truncated {
				f.confirm = true
			}
		})
	})
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case f.confirm && f.canReplace():
		// TODO(mygo 1.0): .Background(colors().WarnBg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(8), s.Radius(6), s.Background(colors().WarnBg)).Children(func() {
			ui.Text(locales.MsgConfirmWorkspaceReplace(f.stats.Matches, f.stats.Files)).Style(s.FontSize(12), s.FontWeight(s.Bold))
			ui.Text(locales.MsgWorkspaceReplaceDiskHint()).Style(s.FontSize(11))
			ui.Row().Style(s.Gap(6)).Children(func() {
				ui.Button(locales.Cancel()).OnClick(func() { f.confirm = false })
				ui.PrimaryButton(locales.WorkspaceReplaceAll()).OnClick(func() { a.replaceFind(nil) })
			})
		})
	case f.replacing:
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(locales.MsgWorkspaceReplacing()).Style(s.FontSize(11), s.TextColor(colors().Muted)).Role(ui.RoleStatus)
	case f.replaceNote != "":
		color := colors().Muted
		if f.replaceErr {
			color = colors().Err
		}
		// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(f.replaceNote).Style(s.FontSize(11), s.TextColor(color)).Role(ui.RoleStatus)
	case f.stats.Truncated && f.canReplace():
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(locales.MsgReplaceSearchLimit()).Style(s.FontSize(11), s.TextColor(colors().Muted))
	}
}

func (f *findState) canReplace() bool {
	return f.showReplace && !f.running && !f.replacing && f.err == nil && f.opts == f.ran && f.stats.Matches > 0
}

func canonicalDiskPath(path string) string {
	clean := filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return resolved
	}
	return clean
}

func sameDiskPath(a, b string) bool {
	return canonicalDiskPath(a) == canonicalDiskPath(b)
}

func (a *App) docsForDiskPath(path string) []*doc {
	var out []*doc
	for docPath, d := range a.docs {
		if docPath == path || sameDiskPath(docPath, path) {
			out = append(out, d)
		}
	}
	return out
}

func (a *App) replaceProtected(path string) bool {
	for _, d := range a.docsForDiskPath(path) {
		if d.lossy || d.conflict || d.saving || d.buf != nil && d.buf.Modified() {
			return true
		}
	}
	return false
}

// replaceFind writes only the matches from the displayed search, not a new search.
func (a *App) replaceFind(one *findKey) {
	f := &a.find
	if !f.canReplace() || one == nil && (!f.confirm || f.stats.Truncated) {
		return
	}
	files := f.results
	if one != nil {
		file := a.findFile(one.path)
		if file == nil || one.match < 0 || one.match >= len(file.Matches) {
			return
		}
		files = []search.File{{Path: file.Path, Matches: file.Matches[one.match : one.match+1]}}
	}
	f.confirm, f.replacing, f.replaceNote = false, true, ""

	var targets []search.File
	skipped := 0
	var firstIssue string
	for _, file := range files {
		if a.replaceProtected(file.Path) {
			skipped++
			if firstIssue == "" {
				firstIssue = locales.MsgReplaceProtected(filepath.Base(file.Path))
			}
			continue
		}
		targets = append(targets, file)
	}
	ctx, gen, replacement := a.wsCtx, a.gen, f.replacement
	targetRoots := make([]string, len(targets))
	for i, file := range targets {
		targetRoots[i] = a.workspaceRootForPath(file.Path)
	}
	go func() {
		var updated []string
		roots := make(map[string]*os.Root)
		rootErrors := make(map[string]error)
		count := 0
		for i, file := range targets {
			if ctx.Err() != nil {
				break
			}
			root := targetRoots[i]
			if root == "" {
				skipped++
				if firstIssue == "" {
					firstIssue = replaceIssue(file.Path, os.ErrInvalid)
				}
				continue
			}
			dir := roots[root]
			if dir == nil && rootErrors[root] == nil {
				dir, rootErrors[root] = os.OpenRoot(root)
				if dir != nil {
					roots[root] = dir
				}
			}
			if dir == nil {
				err := rootErrors[root]
				skipped++
				if firstIssue == "" {
					firstIssue = replaceIssue(file.Path, err)
				}
				continue
			}
			rel, err := filepath.Rel(root, file.Path)
			var n int
			if err == nil {
				n, err = search.ReplaceFile(ctx, dir, rel, file.Matches, replacement)
			}
			if err != nil {
				skipped++
				if firstIssue == "" {
					firstIssue = replaceIssue(file.Path, err)
				}
			} else if n > 0 {
				updated = append(updated, file.Path)
				count += n
			}
		}
		for _, dir := range roots {
			_ = dir.Close()
		}
		a.post.Post(func() {
			if gen != a.gen {
				return
			}
			f.replacing = false
			f.replaceErr = skipped > 0
			f.replaceNote = locales.MsgWorkspaceReplaced(count)
			if skipped > 0 {
				f.replaceNote += " " + locales.MsgWorkspaceReplaceSkipped(skipped) + " " + firstIssue
			}
			for _, path := range updated {
				for _, d := range a.docsForDiskPath(path) {
					d.stamp = fileStamp{}
					a.loadDoc(d)
				}
			}
			if len(updated) > 0 {
				a.invalidateHover()
				a.refreshGit()
			}
			a.runFind()
		})
	}()
}

func replaceIssue(path string, err error) string {
	name := filepath.Base(path)
	switch {
	case errors.Is(err, search.ErrStaleMatches):
		return locales.MsgReplaceStale(name)
	case errors.Is(err, search.ErrNotText):
		return locales.MsgReplaceUnsupported(name)
	default:
		return locales.MsgWorkspaceReplaceFailed(err.Error())
	}
}
