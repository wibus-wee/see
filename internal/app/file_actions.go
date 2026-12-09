package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"see/locales"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/workspace"
)

type entryPrompt struct {
	dir, name, err string
	folder         bool
}

func (a *App) requestTrash(path string) {
	if a.isWorkspaceFolder(path) || !a.withinWorkspace(path) || a.deleteConfirm.Get() != nil {
		return
	}
	var dirty []*doc
	for _, d := range a.dirtyDocs() {
		if workspace.Within(path, d.path) {
			dirty = append(dirty, d)
		}
	}
	if a.guardDirty(dirty, func() { a.requestTrash(path) }) {
		return
	}
	q := &confirmation{message: locales.TrashQuestion(filepath.Base(path))}
	q.actions = []action{
		{locales.MoveToTrash(), func() {
			if a.deleteConfirm.Get() != q {
				return
			}
			a.deleteConfirm.Set(nil)
			gen, trash, post := a.gen, a.host.TrashItem, a.post.Post
			go func() {
				err := trash(path)
				post(func() {
					if a.gen != gen {
						return
					}
					if err != nil {
						a.fail(locales.MsgCouldNotMoveToTrash() + err.Error())
						return
					}
					a.removed(path)
					a.refreshDir(filepath.Dir(path))
					a.refreshGit()
					a.quick.files, a.quick.err = nil, nil
					a.filter.forQuery = ""
				})
			}()
		}},
		{locales.Cancel(), func() {
			if a.deleteConfirm.Get() == q {
				a.deleteConfirm.Set(nil)
			}
		}},
	}
	a.deleteConfirm.Set(q)
}

func (a *App) entryTarget() string {
	if a.treeRow >= 0 && a.treeRow < a.tree.Rows() {
		p := a.tree.Item(a.treeRow)
		if !isPlaceholder(p) {
			if a.isTreeDir(p) {
				return p
			}
			return filepath.Dir(p)
		}
	}
	return a.root
}

func (a *App) beginEntry(dir string, folder bool) {
	a.filter.query = ""
	a.syncFilter()
	a.createEntry = &entryPrompt{dir: dir, folder: folder}
	if dir != a.root {
		a.revealInTree(dir)
		a.treeOpen.Add(dir)
	}
}

func (a *App) withEntryPrompt(dir string, entries []string) []string {
	if a.createEntry != nil && a.createEntry.dir == dir {
		at := 0
		if !a.createEntry.folder {
			for at < len(entries) && a.isTreeDir(entries[at]) {
				at++
			}
		}
		return slices.Insert(entries, at, dir+entrySuffix)
	}
	return entries
}

func (a *App) entryPanel() {
	q := a.createEntry
	title := "New File"
	if q.folder {
		title = "New Folder"
	}
	ui.Column().Style(s.Grow(1), s.Gap(3)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			if q.folder {
				folderGlyph(false, 16)
			} else {
				fileIcon(q.name, 16)
			}
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep q.name in a *ui.Signal and pass it
			// TODO(mygo 1.0): .TextColor(colors().Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			field := ui.TextInput(&q.name).Placeholder(locales.MsgPath()).Label(title+locales.MsgName()).Style(s.Grow(1), s.Height(20), s.Padding(0, 4), s.FontSize(12), s.TextColor(colors().Text)).AutoFocus()
			field.OnSubmit(func() {
				a.submitEntry(q)
			})
			// TODO(mygo 1.0): an element's shortcuts are .OnShortcut(mods, key, fn) in 1.0, or .OnKey(func(ev ui.KeyEvent) bool { … }) returning whether it took the key; window-wide, ui.Shortcut(mods, key, fn)
			if field.Shortcut(0, ui.KeyEscape) {
				a.createEntry = nil
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if q.err != "" {
			// TODO(mygo 1.0): .TextColor(colors().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(q.err).Style(s.TextColor(colors().Err), s.FontSize(12))
		}
	})
}

func (a *App) submitEntry(q *entryPrompt) {
	if a.createEntry != q {
		return
	}
	name := strings.TrimSpace(q.name)
	// The name is user input relative to q.dir: normalize it through the
	// same confined join the other root-relative inputs use, so nothing
	// absolute, nothing with a leading .. and nothing NUL-bearing can
	// create outside the folder it was typed in.
	path, err := workspace.JoinRel(q.dir, name)
	if err != nil || path == q.dir {
		q.err = locales.MsgEnterARelativePathWithinThisFolder()
		return
	}
	gen, post := a.gen, a.post.Post
	a.createEntry = nil
	go func() {
		var err error
		err = os.MkdirAll(filepath.Dir(path), 0755)
		if err == nil && q.folder {
			err = os.Mkdir(path, 0755)
		} else if err == nil {
			var f *os.File
			f, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0666)
			if err == nil {
				err = f.Close()
			}
		}
		post(func() {
			if a.gen != gen {
				return
			}
			if err != nil {
				q.err = fmt.Sprintf(locales.MsgCouldNotCreateV(), err)
				if a.createEntry == nil {
					a.createEntry = q
				} else {
					a.fail(q.err)
				}
				return
			}
			a.refreshDir(q.dir)
			a.quick.files, a.quick.err = nil, nil
			a.filter.forQuery = ""
			a.treeOpen.Add(q.dir)
			a.revealInTree(path)
			if !q.folder {
				a.userOpen(path)
			}
		})
	}()
}

func (a *App) openDropped(g *group, zone side, paths []string) {
	target := g
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			a.fail(locales.MsgCouldNotOpenDroppedFile() + path)
			continue
		}
		if zone != sideNone {
			target = a.splitBeside(g, zone)
			zone = sideNone
		}
		a.cancelNav()
		a.openIn(target, path, goTo{})
	}
}

func (a *App) copyInto(dir string, paths []string) {
	gen, post := a.gen, a.post.Post
	go func() {
		var failures []string
		for _, src := range paths {
			dst := filepath.Join(dir, filepath.Base(filepath.Clean(src)))
			if err := copyEntry(src, dst); err != nil {
				failures = append(failures, fmt.Sprintf("%s: %v", filepath.Base(src), err))
			}
		}
		post(func() {
			if a.gen != gen {
				return
			}
			a.refreshDir(dir)
			a.quick.files, a.quick.err = nil, nil
			a.filter.forQuery = ""
			a.treeOpen.Add(dir)
			if len(failures) > 0 {
				a.fail(locales.MsgCouldNotCopy() + strings.Join(failures, "; "))
			}
		})
	}()
}

func copyEntry(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.IsDir() {
		realSrc, err := filepath.EvalSymlinks(src)
		if err != nil {
			return err
		}
		realParent, err := filepath.EvalSymlinks(filepath.Dir(dst))
		if err != nil {
			return err
		}
		if workspace.Within(realSrc, realParent) {
			return fmt.Errorf("cannot copy a folder into itself")
		}
		if err = os.Mkdir(dst, info.Mode().Perm()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err = copyEntry(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(target, dst)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("unsupported file type")
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(dst)
	}
	return err
}
