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
		ui.TextInput(f.replaceText).OnChange(func() {
			f.replacement = f.replaceText.Peek()
			f.confirm = false
			f.replaceNote = ""
			f.refreshView()
		}).Placeholder(locales.MsgReplaceWith()).Label(locales.MsgReplaceWith()).
			Tooltip(locales.MsgReplaceLiteralHint()).Style(s.Grow(1), s.Shrink(1)).Disabled(func() bool {
			f.revision.Get()
			return f.replacing
		})
		ui.Button(locales.WorkspaceReplaceAll() + "…").Style(s.NoShrink(true)).
			Disabled(func() bool { f.revision.Get(); return !f.canReplace() || f.stats.Truncated || f.confirm }).
			Tooltip(locales.MsgReviewWorkspaceReplacement()).OnClick(func() {
			if f.canReplace() && !f.stats.Truncated {
				f.confirm = true
				f.refreshView()
			}
		})
	})
	ui.Dynamic(func() {
		f.revision.Get()
		switch {
		case f.confirm && f.canReplace():
			ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(8), s.Radius(6), s.Background(colors().WarnBg)).Children(func() {
				ui.Text(locales.MsgConfirmWorkspaceReplace(f.stats.Matches, f.stats.Files)).Style(s.FontSize(12), s.FontWeight(s.Bold))
				ui.Text(locales.MsgWorkspaceReplaceDiskHint()).Style(s.FontSize(11))
				ui.Row().Style(s.Gap(6)).Children(func() {
					ui.Button(locales.Cancel()).OnClick(func() { f.confirm = false; f.refreshView() })
					ui.PrimaryButton(locales.WorkspaceReplaceAll()).OnClick(func() { a.replaceFind(nil) })
				})
			})
		case f.replacing:
			ui.Text(locales.MsgWorkspaceReplacing()).Style(s.FontSize(11), s.TextColor(mutedColor)).Role(ui.RoleStatus)
		case f.replaceNote != "":
			color := colors().Muted
			if f.replaceErr {
				color = colors().Err
			}
			ui.Text(f.replaceNote).Style(s.FontSize(11), s.TextColor(color)).Role(ui.RoleStatus)
		case f.stats.Truncated && f.canReplace():
			ui.Text(locales.MsgReplaceSearchLimit()).Style(s.FontSize(11), s.TextColor(mutedColor))
		}
	})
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
	defer f.refreshView()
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
	ctx, gen, replacement, regexpMode := a.wsCtx, a.gen, f.replacement, f.opts.Regexp
	targetRoots := make([]string, len(targets))
	for i, file := range targets {
		targetRoots[i] = a.workspaceRootForPath(file.Path)
	}
	a.safeGo("app/find_replace/replaceFind", func() {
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
				n, err = search.ReplaceFileWithMode(ctx, dir, rel, file.Matches, replacement, regexpMode)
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
			defer f.refreshView()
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
	})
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
