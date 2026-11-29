package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"see/locales"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"see/internal/workspace"
)

type entryPrompt struct {
	dir, name, err string
	folder         bool
}

func (a *App) requestTrash(path string) {
	if a.isWorkspaceFolder(path) || !a.withinWorkspace(path) || a.deleteConfirm != nil {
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
	isRemote := a.isRemote()
	if isRemote {
		q.message = a.remoteText("remoteDeleteQuestion") + " " + filepath.Base(path) + "?"
	}
	confirmLabel := locales.MoveToTrash()
	if isRemote {
		confirmLabel = a.remoteText("remoteDelete")
	}
	q.actions = []action{
		{confirmLabel, func() {
			if a.deleteConfirm != q {
				return
			}
			a.deleteConfirm = nil
			gen, trash, post, ctx, backend := a.gen, a.host.TrashItem, a.post.Post, a.wsCtx, a.fs()
			go func() {
				err := backend.removeOrTrash(ctx, path, trash)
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
			if a.deleteConfirm == q {
				a.deleteConfirm = nil
			}
		}},
	}
	a.deleteConfirm = q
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
		a.tree.Open.Add(dir)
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

func (a *App) entryPanel(c *ui.Context) {
	q := a.createEntry
	title := "New File"
	if q.folder {
		title = "New Folder"
	}
	ui.Column(c).Grow(1).Gap(3).Children(func() {
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			if q.folder {
				folderGlyph(c, false, 16)
			} else {
				fileIcon(c, q.name, 16)
			}
			field := ui.TextInput(c, &q.name).Label(title+locales.MsgName()).Placeholder(locales.MsgPath()).Grow(1).Height(20).Padding(0, 4).FontSize(12).TextColor(colors(c).Text).AutoFocus()
			if field.Submitted() {
				a.submitEntry(q)
			}
			if field.Shortcut(0, ui.KeyEscape) {
				a.createEntry = nil
			}
		})
		if q.err != "" {
			ui.Text(c, q.err).TextColor(colors(c).Err).FontSize(12).Wrap()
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
	path, err := a.pathJoinRel(q.dir, name)
	if err != nil || path == q.dir {
		q.err = locales.MsgEnterARelativePathWithinThisFolder()
		return
	}
	gen, post, ctx, client, isRemote, parentDir := a.gen, a.post.Post, a.wsCtx, a.remoteClient(), a.isRemote(), a.pathDir(path)
	a.createEntry = nil
	go func() {
		var err error
		if client != nil {
			err = client.Mkdir(ctx, parentDir, true)
			if err == nil && q.folder {
				err = client.Mkdir(ctx, path, false)
			} else if err == nil {
				err = client.CreateFile(ctx, path, true)
			}
		} else if isRemote {
			err = errRemoteDisconnected
		} else {
			err = os.MkdirAll(parentDir, 0755)
			if err == nil && q.folder {
				err = os.Mkdir(path, 0755)
			} else if err == nil {
				var f *os.File
				f, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0666)
				if err == nil {
					err = f.Close()
				}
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
			a.tree.Open.Add(q.dir)
			a.revealInTree(path)
			if !q.folder {
				a.userOpen(path)
			}
		})
	}()
}

func (a *App) openDropped(g *group, zone side, paths []string) {
	if a.isRemote() {
		a.fail(a.remoteText("remoteDropLocalUnsupported"))
		return
	}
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

func (a *App) dropLocalFilesInto(dir string, paths []string) {
	if a.isRemote() {
		a.fail(a.remoteText("remoteDropLocalUnsupported"))
		return
	}
	a.copyInto(dir, paths)
}

func (a *App) copyInto(dir string, paths []string) {
	gen, post, ctx, client, isRemote := a.gen, a.post.Post, a.wsCtx, a.remoteClient(), a.isRemote()
	go func() {
		var failures []string
		for _, src := range paths {
			if client != nil {
				if _, err := client.Copy(ctx, src, dir); err != nil {
					failures = append(failures, fmt.Sprintf("%s: %v", filepath.Base(src), err))
				}
				continue
			}
			if isRemote {
				failures = append(failures, fmt.Sprintf("%s: remote host is disconnected", filepath.Base(src)))
				continue
			}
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
			a.tree.Open.Add(dir)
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
