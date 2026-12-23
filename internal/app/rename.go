package app

import (
	"fmt"
	"os"
	"path/filepath"
	"see/locales"
	"strings"
	"unicode/utf8"

	"see/internal/nav"
	"see/internal/workspace"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type renamePrompt struct {
	path, name, err string
	nameSig         *ui.Signal[string]
	selected        bool
}

func (a *App) beginRename(path string) {
	if a.isWorkspaceFolder(path) || !a.withinWorkspace(path) || isPlaceholder(path) {
		return
	}
	name := filepath.Base(path)
	a.renameEntry = &renamePrompt{path: path, name: name, nameSig: ui.NewSignal(name)}
	a.filter.refreshView()
}

func (a *App) renameField(q *renamePrompt) {
	ui.Effect(func() {
		q.name = q.nameSig.Get()
	})
	ui.Column().Style(s.Grow(1)).Children(func() {
		field := ui.TextInput(q.nameSig).OnSubmit(func() {
			a.submitRename(q)
		})
		if !q.selected {
			q.selected = true
			stem := strings.TrimSuffix(q.name, filepath.Ext(q.name))
			if stem == "" {
				stem = q.name
			}
			field.SetTextSelection(0, utf8.RuneCountInString(stem))
		}
		field.Label(locales.MsgRename()+filepath.Base(q.path)).Style(s.Grow(1), s.Height(20), s.Padding(0, 4), s.FontSize(12), s.TextColor(textColor)).AutoFocus().OnShortcut(0, ui.KeyEscape, func() {
			a.endRename()
		})
		if q.err != "" {
			ui.Text(q.err).Style(s.TextColor(errColor), s.FontSize(11))
		}
	})
}

func (a *App) endRename() {
	a.renameEntry = nil
	a.filter.focusTree = true
	a.filter.refreshView()
}

func (a *App) submitRename(q *renamePrompt) {
	if a.renameEntry != q {
		return
	}
	name := q.name
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") {
		q.err = "Enter a file name without path separators."
		a.filter.refreshView()
		return
	}
	dst := filepath.Join(filepath.Dir(q.path), name)
	if dst == q.path {
		a.endRename()
		return
	}
	gen := a.gen
	a.endRename()
	a.safeGo("app/rename/submitRename", func() {
		target, err := os.Lstat(dst)
		if err == nil {
			source, sourceErr := os.Lstat(q.path)
			if sourceErr == nil && strings.EqualFold(filepath.Base(q.path), name) && os.SameFile(source, target) {
				err = os.Rename(q.path, dst)
			} else {
				err = fmt.Errorf("an item with that name already exists")
			}
		} else if os.IsNotExist(err) {
			err = os.Rename(q.path, dst)
		}
		a.post.Post(func() {
			if a.gen != gen {
				return
			}
			if err != nil {
				q.err = "Could not rename: " + err.Error()
				a.renameEntry = q
				a.filter.refreshView()
				return
			}
			a.renamed(q.path, dst)
		})
	})
}

func (a *App) renamed(old, dst string) {
	for path := range a.problems.disk {
		if workspace.Within(old, path) {
			delete(a.problems.disk, path)
		}
	}
	a.problems.refreshView()
	for _, entries := range [][]nav.Entry{a.hist.Back, a.hist.Forward} {
		for i := range entries {
			if workspace.Within(old, entries[i].Path) {
				rel, _ := filepath.Rel(old, entries[i].Path)
				entries[i].Path = filepath.Join(dst, rel)
			}
		}
	}
	for path, d := range a.docs {
		if !workspace.Within(old, path) {
			continue
		}
		rel, _ := filepath.Rel(old, path)
		next := filepath.Join(dst, rel)
		pendingTarget := a.cancelPendingPreviewForRename(d, path)
		if m := a.serverFor(path); m != nil {
			m.Close(d.uri)
		}
		if !d.untitled {
			a.removeRecovery(d)
		}
		delete(a.docs, path)
		d.seq++
		a.finishDocLoading(d)
		mediaChanged := isVideoPath(path) != isVideoPath(next)
		a.closeDocumentVideos(path)
		d.path, d.uri, d.name = next, uriOf(next), filepath.Base(next)
		d.setDiskStatus(d.conflict, false)
		d.markdownOptions = nil
		a.updateMarkdownPreviewPaths(d)
		a.resetHexView(d)
		if d.buf != nil {
			a.setDocumentLanguage(d)
		}
		a.docs[next] = d
		if mediaChanged && (d.buf == nil || !d.buf.Modified()) {
			d.stamp = fileStamp{}
		}
		for _, g := range a.groups() {
			touched := false
			for i, p := range g.order {
				if p == path {
					g.order[i] = next
					touched = true
				} else if p == markdownTab(path) {
					g.order[i] = markdownTab(next)
					touched = true
				}
			}
			for i, p := range g.mru {
				if p == path {
					g.mru[i] = next
					touched = true
				} else if p == markdownTab(path) {
					g.mru[i] = markdownTab(next)
					touched = true
				}
			}
			if g.active == path {
				g.active = next
				touched = true
			} else if g.active == markdownTab(path) {
				g.active = markdownTab(next)
				touched = true
			}
			if g.preview == path {
				g.preview = next
				touched = true
			}
			if st := g.eds[path]; st != nil {
				delete(g.eds, path)
				g.eds[next] = st
				st.Label = d.name
				touched = true
			}
			if sess := g.modalSessions[path]; sess != nil {
				delete(g.modalSessions, path)
				g.modalSessions[next] = sess
			}
			if v, ok := g.pending[path]; ok {
				delete(g.pending, path)
				g.pending[next] = v
			}
			if v, ok := g.hexPreview[path]; ok {
				delete(g.hexPreview, path)
				g.hexPreview[next] = v
			}
			if v, ok := g.hexControls[path]; ok {
				if v.cancel != nil {
					v.cancel()
					v.cancel = nil
					v.searching = false
					v.seq++
				}
				delete(g.hexControls, path)
				g.hexControls[next] = v
			}
			if v, ok := g.hexLists[path]; ok {
				delete(g.hexLists, path)
				g.hexLists[next] = v
			}
			if v, ok := g.markdownPreview[path]; ok {
				delete(g.markdownPreview, path)
				g.markdownPreview[next] = v
				touched = true
			}
			if touched {
				g.touch()
			}
		}
		if pendingTarget {
			a.releaseIfUnused(next)
			if a.docs[next] != d {
				continue
			}
		}
		if d.buf == nil || mediaChanged && !d.buf.Modified() {
			a.loadDoc(d)
		} else {
			if d.buf.Modified() {
				a.cacheRecovery(d)
			}
			if m := a.serverFor(next); m != nil && a.workspaceTrusted() {
				wsCtx, docURI := a.wsCtx, d.uri
				a.safeGo("app/lsp-open", func() {
					a.openLanguageDocument(m, wsCtx, d, docURI)
				})
			}
		}
	}
	for dir := range a.dirs {
		if workspace.Within(old, dir) {
			delete(a.dirs, dir)
		}
	}
	a.bookmarks.Renamed(old, dst)
	a.refreshDir(filepath.Dir(old))
	a.quick.files, a.quick.err = nil, nil
	a.filter.forQuery = ""
	a.revealInTree(dst)
	a.refreshGit()
	a.saveConfigSoon()
}
