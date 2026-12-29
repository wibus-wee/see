package app

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"see/locales"
	"strings"

	"github.com/egoist/mygo/ui/editor"
	"see/internal/atomicfile"
	"see/internal/config"
	"see/internal/datadir"
	"see/internal/encoding"
	"see/internal/fileobs"
	"see/internal/platform"
	"see/internal/safego"
	"see/internal/workspace"
)

// openFileDialog asks for a file, off the UI thread, and opens it.
func (a *App) openFileDialog() {
	pick := a.host.PickFile
	a.safeGo("app/editing/openFileDialog", func() {
		p, err := pick()
		a.post.Post(func() {
			switch {
			case err != nil:
				a.fail(locales.MsgCouldNotShowTheFileDialog() + err.Error())
			case p != "":
				if a.multiRootWorkspacesEnabled() && strings.EqualFold(filepath.Ext(p), ".code-workspace") {
					a.openWorkspace(p)
				} else if a.root == "" {
					a.showWelcome.Set(false)
					a.openFile(p, nil)
					if mobileUI {
						a.mobile.read.Set(true)
					}
				} else {
					a.openCLIPath(p)
				}
			}
		})
	})
}

func (a *App) newFile() {
	dir, err := draftDir()
	if err != nil {
		a.newFileError(locales.MsgCouldNotCreateRecoveryCache() + err.Error())
		return
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		a.newFileError(locales.MsgCouldNotCreateRecoveryCache() + err.Error())
		return
	}
	var path string
	for {
		var id [16]byte
		if _, err = rand.Read(id[:]); err != nil {
			a.newFileError(locales.MsgCouldNotCreateFile() + err.Error())
			return
		}
		path = filepath.Join(dir, fmt.Sprintf("%x", id))
		err = createDraft(path)
		if !os.IsExist(err) {
			break
		}
	}
	if err != nil {
		a.newFileError(locales.MsgCouldNotCacheUnsavedFile() + err.Error())
		return
	}
	name := a.untitledName()
	if a.root == "" && len(a.docs) == 0 {
		a.host.SetWorkspaceSize(config.DefaultWindowWidth, config.DefaultWindowHeight)
	}
	d := &doc{path: path, uri: uriOf(path), name: name, untitled: true, cache: &draftCache{}, buf: editor.NewBuffer(""), kind: workspace.Text}
	a.docs[path] = d
	a.openFile(path, nil)
	a.focusEditor = a.focus.eds[path]
	a.welcomeNote.Set("")
	a.showWelcome.Set(false)
	a.saveConfig()
}

// untitledName is what the next untitled document is called: the first
// of "Untitled", "Untitled-1" and so on no other has.
func (a *App) untitledName() string {
	name := "Untitled"
	for n := 1; ; n++ {
		used := false
		for _, d := range a.docs {
			if d.untitled && d.name == name {
				used = true
				break
			}
		}
		if !used {
			return name
		}
		name = fmt.Sprintf("Untitled-%d", n)
	}
}

func (a *App) newFileError(msg string) {
	a.fail(msg)
	if a.showWelcome.Get() {
		a.welcomeNote.Set(msg)
	}
}

// createDraft makes the initial recovery cache before the welcome window is
// dismissed. Later edits replace this file through cacheDraft.
func createDraft(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

// writeFileIfUnchanged publishes through atomicfile like writeFileAtomically
// and additionally guards the publish with the document's save condition:
// unless overwrite is explicit, the target is replaced only while its
// content still matches expectation — digest-strength, built from the
// bytes the buffer was read from. The condition evaluates inside the
// publish boundary, after the staging file is durable and closed and
// immediately before the rename. POSIX cannot compare-and-rename in one
// step, so this is best-effort conflict detection whose race window is
// the rename boundary (documented per REQ-COND-070), never an atomic
// compare-and-publish — and it shrinks the window from the entire
// staging write to that boundary. Both ends of the condition are
// digest-carrying observations: the re-observation is ObserveContent,
// never ObservePath, so a weakened comparison cannot assemble silently.
func writeFileIfUnchanged(path string, expectation fileobs.Observation, overwrite bool, write func(io.Writer) error) error {
	s, err := atomicfile.Begin(path)
	if err != nil {
		return err
	}
	defer func() { _ = s.Abort() }()
	if err := write(s); err != nil {
		return err
	}
	if overwrite {
		return s.Commit()
	}
	return s.CommitIf(func() error {
		current, err := fileobs.ObserveContent(fileobs.SourceRead, path)
		if err != nil {
			return err
		}
		return fileobs.Check(expectation, current)
	})
}

// writeFileAtomically writes to a sibling and only moves it into place after
// the contents are complete and durable. Rename deliberately replaces an
// existing destination: the native save panel has already asked the user to
// approve that overwrite.
func writeFileAtomically(path string, write func(io.Writer) error) error {
	return atomicfile.WriteFile(path, write)
}

func draftDir() (string, error) {
	r, err := datadir.Resolve()
	if err != nil {
		return "", err
	}
	dir := r.DraftsDir()
	if dir == "" {
		return "", errors.New("cannot locate cache directory")
	}
	return dir, nil
}

func validDraftPath(path string) bool {
	dir, err := draftDir()
	return err == nil && filepath.Dir(filepath.Clean(path)) == dir && len(filepath.Base(path)) == 32 && !strings.ContainsAny(filepath.Base(path), "/\\")
}

func (a *App) cacheDraft(d *doc) {
	cache, path, snap := d.cache, d.path, d.buf.Snapshot()
	post := a.post.Post
	a.safeGo("app/editing/cacheDraft", func() {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		if cache.removed || snap.Version() < cache.version {
			return
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			post(func() { a.fail(locales.MsgCouldNotCacheUnsavedFile() + err.Error()) })
			return
		}
		tmp, err := os.CreateTemp(filepath.Dir(path), ".draft-")
		if err != nil {
			post(func() { a.fail(locales.MsgCouldNotCacheUnsavedFile() + err.Error()) })
			return
		}
		name := tmp.Name()
		defer os.Remove(name)
		_, err = snap.WriteTo(tmp)
		if e := tmp.Close(); err == nil {
			err = e
		}
		if err == nil {
			err = os.Rename(name, path)
		}
		if err == nil {
			cache.version = snap.Version()
		}
		post(func() {
			if err != nil {
				a.fail(locales.MsgCouldNotCacheUnsavedFile() + err.Error())
			}
		})
	})
}

func removeDraft(d *doc) {
	cache, path := d.cache, d.path
	safego.Go("app/editing/removeDraft", func() {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		cache.removed = true
		_ = os.Remove(path)
	})
}

type confirmation struct {
	message string
	actions []action
	// inWindow shows the question in the window, where the host has no
	// dialog to ask it in.
	inWindow bool
}

func (a *App) dirtyDocs() []*doc {
	var docs []*doc
	for _, d := range a.docs {
		if d.buf != nil && d.buf.Modified() {
			docs = append(docs, d)
		}
	}
	return docs
}

func (a *App) dirtySearchEdits() []*searchEditView {
	var views []*searchEditView
	for _, g := range a.groups() {
		if g == nil || !g.has(searchEditTab) {
			continue
		}
		if tab := g.diffs[searchEditTab]; tab != nil && tab.search != nil && tab.search.dirty() {
			views = append(views, tab.search)
		}
	}
	return views
}

func (a *App) hasUnsaved() bool {
	return len(a.dirtyDocs()) > 0 || len(a.dirtySearchEdits()) > 0
}

// guardDirty holds a destructive action until the user saves or discards.
func (a *App) guardDirty(docs []*doc, proceed func()) bool {
	return a.guardUnsaved(docs, nil, proceed)
}

// guardDirtyAll holds a destructive action until all dirty documents and
// Search Edit views are saved or discarded.
func (a *App) guardDirtyAll(proceed func()) bool {
	return a.guardUnsaved(a.dirtyDocs(), a.dirtySearchEdits(), proceed)
}

func (a *App) guardUnsaved(docs []*doc, searchEdits []*searchEditView, proceed func()) bool {
	if a.allowDirty || (len(docs) == 0 && len(searchEdits) == 0) {
		return false
	}
	if !a.cfg.ConfirmClose {
		if len(docs) > 0 {
			a.discardDocs(docs)
		}
		for _, v := range searchEdits {
			v.revert()
		}
		return false
	}
	if a.confirm.Get() != nil {
		return true
	}
	count := len(docs)
	for _, v := range searchEdits {
		count += v.dirtyCount()
	}
	a.showWelcome.Set(false)
	q := &confirmation{message: locales.UnsavedCount(count)}
	q.actions = []action{
		{locales.MsgSave(), func() {
			a.saveDocs(docs, func(ok bool) {
				if !ok || !a.saveSearchEdits(searchEdits) {
					if a.confirm.Get() == q {
						a.confirm.Set(nil)
					}
					return
				}
				if a.confirm.Get() == q {
					a.confirm.Set(nil)
				}
				proceed()
			})
		}},
		{locales.DiscardChanges(), func() {
			if a.confirm.Get() == q {
				a.confirm.Set(nil)
			}
			if len(docs) > 0 {
				a.discardDocs(docs)
			}
			for _, v := range searchEdits {
				v.revert()
			}
			a.allowDirty = true
			defer func() { a.allowDirty = false }()
			proceed()
		}},
		{locales.Cancel(), func() {
			if a.confirm.Get() == q {
				a.confirm.Set(nil)
			}
		}},
	}
	a.confirm.Set(q)
	ask, post := a.host.ConfirmDirty, a.post.Post
	a.safeGo("app/editing/guardDirty", func() {
		choice, err := ask(q.message)
		post(func() {
			if a.confirm.Get() != q {
				return
			}
			switch {
			case errors.Is(err, platform.ErrNoDialog):
				q.inWindow = true
			case err != nil:
				a.fail(locales.MsgCouldNotShowTheConfirmation() + err.Error())
				a.confirm.Set(nil)
			default:
				if choice < 0 || choice >= len(q.actions) {
					choice = 2
				}
				q.actions[choice].fn()
			}
		})
	})
	return true
}

func (a *App) discardDocs(docs []*doc) {
	for _, d := range docs {
		a.discardedSessionDocs[d.path] = struct{}{}
		if d.untitled {
			removeDraft(d)
		} else {
			a.removeRecovery(d)
		}
	}
	a.saveConfig()
}

func (a *App) saveActive() {
	if a.focus != nil {
		if v := a.focus.diffs[a.focus.active]; v != nil {
			if v.search != nil {
				a.saveSearchEdit(v.search)
				return
			}
			if a.saveEditableDiffTab(v) {
				return
			}
		}
	}
	if a.focus != nil {
		if d := a.docs[tabPath(a.focus.active)]; d != nil {
			a.saveDocs([]*doc{d}, nil)
		}
	}
}

func (a *App) saveAll() {
	a.saveDocs(a.dirtyDocs(), nil)
}

func (a *App) saveDocs(docs []*doc, done func(bool)) {
	finish := func(ok bool) {
		if done != nil {
			done(ok)
		}
	}
	if len(docs) == 0 {
		finish(true)
		return
	}
	d := docs[0]
	if d.untitled {
		a.saveUntitled(d, func(ok bool) {
			if !ok {
				finish(false)
				return
			}
			a.saveDocs(docs[1:], done)
		})
	} else if d.buf != nil && d.buf.Len() > largeSaveThreshold {
		a.saveDocAsync(d, false, func(ok bool) {
			if !ok {
				finish(false)
				return
			}
			a.saveDocs(docs[1:], done)
		})
	} else if a.saveDoc(d, false) {
		a.saveDocs(docs[1:], done)
	} else {
		finish(false)
	}
}

func (a *App) saveUntitled(d *doc, done func(bool)) {
	finish := func(ok bool) {
		if done == nil {
			return
		}
		fn := done
		done = nil
		fn(ok)
	}
	if d.saving {
		finish(false)
		return
	}
	d.saving = true
	root, name, gen, pick := a.root, d.name, a.gen, a.host.PickNewFile
	a.safeGo("app/editing/saveUntitled", func() {
		path, err := pick(root, name)
		a.post.Post(func() {
			if a.gen != gen || a.docs[d.path] != d {
				finish(false)
				return
			}
			if err != nil || path == "" {
				d.saving = false
				if err != nil {
					a.fail(locales.MsgCouldNotShowTheSaveDialog() + err.Error())
				}
				finish(false)
				return
			}
			path = a.docPath(path)
			alreadyOpen := a.docs[path]
			if alreadyOpen == nil && a.root == "" {
				alreadyOpen = standaloneDocForPath(a, path)
			}
			if alreadyOpen != nil {
				d.saving = false
				a.fail(locales.MsgThatFileIsAlreadyOpen())
				finish(false)
				return
			}
			claimed := a.root == ""
			if claimed && !reserveStandalonePath(a, d, path) {
				d.saving = false
				a.host.RevealOpenFile(path)
				a.fail(locales.MsgThatFileIsAlreadyOpen())
				finish(false)
				return
			}
			// write is the save's write, its own step so the Retry of a
			// failed one runs it again, without the dialog another
			// saveUntitled would show. var, not :=, as retry refers to
			// write and write registers retry in the failure report.
			var write func()
			retry := func() {
				if a.gen != gen || a.docs[d.path] != d || d.buf == nil || d.saving {
					return
				}
				alreadyOpen := a.docs[path]
				if alreadyOpen == nil && claimed {
					alreadyOpen = standaloneDocForPath(a, path)
				}
				if alreadyOpen != nil {
					a.fail(locales.MsgThatFileIsAlreadyOpen())
					return
				}
				if claimed && !reserveStandalonePath(a, d, path) {
					a.host.RevealOpenFile(path)
					a.fail(locales.MsgThatFileIsAlreadyOpen())
					return
				}
				d.saving = true
				write()
			}
			write = func() {
				d.saving = true
				snap := d.buf.Snapshot()
				a.safeGo("app/editing/saveUntitled", func() {
					err := writeFileAtomically(path, func(w io.Writer) error {
						_, err := snap.WriteTo(w)
						return err
					})
					a.post.Post(func() {
						if a.gen != gen || a.docs[d.path] != d {
							if claimed {
								releaseStandalonePath(a, d, path)
							}
							finish(false)
							return
						}
						d.saving = false
						if err != nil {
							if claimed {
								releaseStandalonePath(a, d, path)
							}
							msg := locales.MsgCouldNotSaveFile() + err.Error()
							if d.buf != nil {
								a.failAction(msg, action{locales.Retry(), retry})
							} else {
								a.fail(msg)
							}
							finish(false)
							return
						}
						if claimed {
							finishStandalonePathWrite(a, d, path)
						}
						a.recordWakaTime(path, false, true)
						old := d.path
						removeDraft(d)
						delete(a.docs, old)
						d.path, d.uri, d.name, d.untitled, d.cache = path, uriOf(path), filepath.Base(path), false, nil
						d.diskText = snap.String()
						expectOnDisk(d)
						if d.buf.Version() == snap.Version() {
							d.buf.MarkSaved()
							d.bufVersionSignal().Notify()
						} else {
							a.cacheRecovery(d)
						}
						a.setDocumentLanguage(d)
						if fi, e := os.Stat(path); e == nil {
							d.stamp = fileStamp{fi.Size(), fi.ModTime()}
						}
						a.docs[path] = d
						d.blameKey = ""
						a.syncBlame(d)
						a.rebindPath(old, path, true, true)
						a.resetHexView(d)
						if m := a.serverFor(path); m != nil {
							if a.workspaceTrusted() {
								wsCtx, docURI := a.wsCtx, d.uri
								a.safeGo("app/lsp-open", func() {
									a.openLanguageDocument(m, wsCtx, d, docURI)
								})
							} else if !a.trustDismissed {
								a.setTrustAsk(true)
							}
						}
						a.refreshDir(filepath.Dir(path))
						a.saveConfig()
						finish(!d.buf.Modified())
					})
				})
			}
			write()
		})
	})
}

// expectationBytes are the on-disk bytes a document's text represents:
// the decoded text with its BOM prepended when it had one. The save
// condition compares content, so the expectation is built from these
// bytes rather than re-observed — re-observing would race the file
// instead of measuring what the buffer was read from.
func expectationBytes(text string, bom bool) []byte {
	if !bom {
		return []byte(text)
	}
	return append([]byte{0xef, 0xbb, 0xbf}, text...)
}

// expectOnDisk rebuilds the document's save condition: the digest of the
// bytes last read from disk. The condition is content-strength by
// construction — digest only, never size+mtime — so an identical-content
// rewrite never conflicts and a same-length replacement always does.
const largeSaveThreshold = 2 << 20

func expectOnDisk(d *doc) {
	if d.charset != "" && d.charset != encoding.CharsetUTF8 {
		if obs, err := fileobs.ObserveContent(fileobs.SourceRead, d.path); err == nil {
			d.expectation = obs
			return
		}
	}
	d.expectation = fileobs.ExpectContent(fileobs.SourceRead, d.path, expectationBytes(d.diskText, d.bom))
}

func writeBufferEncoded(snap editor.Snapshot, charset encoding.Charset, bom bool, w io.Writer) error {
	if charset == "" || charset == encoding.CharsetUTF8 {
		if bom {
			if _, err := w.Write([]byte{0xef, 0xbb, 0xbf}); err != nil {
				return err
			}
		}
		_, err := snap.WriteTo(w)
		return err
	}
	pr, pw := io.Pipe()
	errCh := make(chan error, 1)
	safego.Go("app/editing/writeBufferEncoded", func() {
		errCh <- encoding.EncodeStream(pr, w, encoding.Spec{Charset: charset, BOM: bom})
		_ = pr.Close()
	})
	_, writeErr := snap.WriteTo(pw)
	_ = pw.CloseWithError(writeErr)
	encErr := <-errCh
	if writeErr != nil {
		return writeErr
	}
	return encErr
}

func writeFileIfMissing(path string, overwrite bool, write func(io.Writer) error) error {
	s, err := atomicfile.Begin(path)
	if err != nil {
		return err
	}
	defer func() { _ = s.Abort() }()
	if err := write(s); err != nil {
		return err
	}
	if overwrite {
		return s.Commit()
	}
	return s.CommitIf(func() error {
		_, err := os.Stat(path)
		if err == nil {
			return fileobs.ErrConditionMismatch
		}
		if os.IsNotExist(err) {
			return nil
		}
		return err
	})
}

func (a *App) checkDiskPrecondition(d *doc) (ok bool, readErr error) {
	if d.pendingCreate {
		if _, err := os.Stat(d.path); os.IsNotExist(err) {
			return true, nil
		} else if err != nil {
			return false, err
		}
		return false, nil
	}
	if !d.diskTextOmitted && d.buf.Len() <= largeSaveThreshold && (d.charset == "" || d.charset == encoding.CharsetUTF8) {
		current, err := os.ReadFile(d.path)
		if err != nil && !os.IsNotExist(err) {
			return false, err
		}
		return err == nil && bytes.Equal(current, expectationBytes(d.diskText, d.bom)), nil
	}
	cur, err := fileobs.ObserveContent(fileobs.SourceRead, d.path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if cerr := fileobs.Check(d.expectation, cur); cerr != nil {
		return false, nil
	}
	return true, nil
}

// loadedDiskChanged reports whether a reloaded text file differs from the
// document's last-saved expectation when d.diskText was omitted for a large
// or non-UTF-8 file.
func loadedDiskChanged(d *doc, f workspace.File) bool {
	if d.charset != "" && d.charset != encoding.CharsetUTF8 {
		cur, err := fileobs.ObserveContent(fileobs.SourceRead, d.path)
		return err != nil || fileobs.Check(d.expectation, cur) != nil
	}
	h := sha256.New()
	if f.BOM {
		_, _ = h.Write([]byte{0xef, 0xbb, 0xbf})
	}
	_, _ = io.WriteString(h, f.Text)
	var digest [32]byte
	copy(digest[:], h.Sum(nil))
	obs := fileobs.ExpectDigest(fileobs.SourceRead, d.path, digest)
	return fileobs.Check(d.expectation, obs) != nil
}

// saveDoc checks the last-read disk contents before writing, streaming directly
// to avoid duplicating large documents on the UI thread.
func (a *App) saveDoc(d *doc, overwrite bool) bool {
	if a.isConflictSaveLocked(d.path) {
		a.flash(gitConflictText("gitConflictSaving"))
		return false
	}
	if d.buf == nil || d.lossy {
		return false
	}
	if !d.buf.Modified() && !overwrite {
		return true
	}
	if !overwrite {
		ok, err := a.checkDiskPrecondition(d)
		if err != nil {
			a.fail(locales.MsgCouldNotSave() + d.name + ": " + err.Error())
			return false
		}
		if !ok {
			d.setDiskStatus(true, d.gone)
			a.reportConflict(d)
			return false
		}
	}
	a.formatOnSave(d)
	snap := d.buf.Snapshot()
	var err error
	h := sha256.New()
	writeFn := func(w io.Writer) error {
		h.Reset()
		return writeBufferEncoded(snap, d.charset, d.bom, io.MultiWriter(w, h))
	}
	if d.pendingCreate {
		err = writeFileIfMissing(d.path, overwrite, writeFn)
	} else {
		err = writeFileIfUnchanged(d.path, d.expectation, overwrite, writeFn)
	}
	if err != nil {
		if errors.Is(err, fileobs.ErrConditionMismatch) {
			d.setDiskStatus(true, d.gone)
			a.reportConflict(d)
			return false
		}
		if errors.Is(err, encoding.ErrUnrepresentable) {
			a.fail(locales.MsgCouldNotSave() + d.name + ": " + err.Error())
			return false
		}
		a.failAction(locales.MsgCouldNotSave()+d.name+": "+err.Error(), action{locales.Retry(), func() { a.saveDoc(d, overwrite) }})
		return false
	}
	var digest [32]byte
	copy(digest[:], h.Sum(nil))
	writtenObs := fileobs.ExpectDigest(fileobs.SourceRead, d.path, digest)
	a.finishSaveDoc(d, snap, writtenObs)
	return true
}

// saveDocAsync performs snapshot streaming and conditional atomic publish off the
// UI thread so large-document saves never block rendering.
func (a *App) saveDocAsync(d *doc, overwrite bool, done func(bool)) {
	finish := func(ok bool) {
		if done == nil {
			return
		}
		fn := done
		done = nil
		fn(ok)
	}
	if d.saving {
		finish(false)
		return
	}
	if a.isConflictSaveLocked(d.path) {
		a.flash(gitConflictText("gitConflictSaving"))
		finish(false)
		return
	}
	if d.buf == nil || d.lossy {
		finish(false)
		return
	}
	if !d.buf.Modified() && !overwrite {
		finish(true)
		return
	}
	d.saving = true
	snap := d.buf.Snapshot()
	path, charset, bom, expect, pendingCreate, gen := d.path, d.charset, d.bom, d.expectation, d.pendingCreate, a.gen
	a.safeGo("app/editing/saveDocAsync", func() {
		var err error
		h := sha256.New()
		writeFn := func(w io.Writer) error {
			h.Reset()
			return writeBufferEncoded(snap, charset, bom, io.MultiWriter(w, h))
		}
		if pendingCreate {
			err = writeFileIfMissing(path, overwrite, writeFn)
		} else {
			err = writeFileIfUnchanged(path, expect, overwrite, writeFn)
		}
		var writtenObs fileobs.Observation
		if err == nil {
			var digest [32]byte
			copy(digest[:], h.Sum(nil))
			writtenObs = fileobs.ExpectDigest(fileobs.SourceRead, path, digest)
		}
		a.post.Post(func() {
			if a.gen != gen || a.docs[path] != d {
				finish(false)
				return
			}
			d.saving = false
			if err != nil {
				if errors.Is(err, fileobs.ErrConditionMismatch) {
					d.setDiskStatus(true, d.gone)
					a.reportConflict(d)
					finish(false)
					return
				}
				if errors.Is(err, encoding.ErrUnrepresentable) {
					a.fail(locales.MsgCouldNotSave() + d.name + ": " + err.Error())
					finish(false)
					return
				}
				a.failAction(locales.MsgCouldNotSave()+d.name+": "+err.Error(), action{locales.Retry(), func() { a.saveDocAsync(d, overwrite, nil) }})
				finish(false)
				return
			}
			a.finishSaveDoc(d, snap, writtenObs)
			finish(!d.buf.Modified())
		})
	})
}

func (a *App) finishSaveDoc(d *doc, snap editor.Snapshot, writtenObs fileobs.Observation) {
	a.recordWakaTime(d.path, false, true)
	d.pendingCreate = false
	d.seq++ // an older asynchronous read must not replace the saved text
	a.finishDocLoading(d)
	if snap.Len() <= largeSaveThreshold && (d.charset == "" || d.charset == encoding.CharsetUTF8) {
		d.diskText = snap.String()
		d.diskTextOmitted = false
	} else {
		d.diskText = ""
		d.diskTextOmitted = true
	}
	d.expectation = writtenObs
	clean := d.buf.Version() == snap.Version()
	if clean {
		d.buf.MarkSaved()
		// Saving changes what readers of the buffer's version show, as the
		// unsaved-change description: wake them without a new revision.
		d.bufVersionSignal().Notify()
	}
	a.captureCurrentLocalHistory(d)
	if clean {
		a.removeRecovery(d)
	} else {
		a.cacheRecovery(d)
	}
	if fi, err := os.Stat(d.path); err == nil {
		d.size = fi.Size()
		d.stamp = fileStamp{fi.Size(), fi.ModTime()}
	}
	a.onDocumentSaved(d)
	d.setDiskStatus(false, false)
	d.blameKey = ""
	a.syncBlame(d)
	if clean && a.root == "" {
		// A clean saved file is no longer crash-recovery state.
		a.saveConfig()
	}
}

// reportConflict records the file-changed-on-disk conflict the save
// just found, the cheap pre-check's or the publish boundary's: the
// editor of the file carries it as its own banner while it shows, so
// the feedback one reports it only where that one cannot be seen, as a
// file Save All could not write in another group or behind a tab.
// Review goes to the file, where the editor banner's Overwrite resolves
// it. The message is the toast's ID however the conflict was found, so a
// conflict surfacing twice — pre-check, then publish — refreshes one
// toast, not two.
func (a *App) reportConflict(d *doc) {
	if a.conflictBannerVisible(d) {
		return
	}
	a.failAction(locales.MsgTheFileChangedOnDiskReviewItBefore(), action{locales.Review(), func() {
		a.openFile(d.path, nil)
	}})
}

// conflictBannerVisible reports whether d's file-changed-on-disk banner
// can show: its document is the active tab of some group, the only place
// the editor area builds one.
func (a *App) conflictBannerVisible(d *doc) bool {
	for _, g := range a.groups() {
		if tabPath(g.active) == d.path {
			return true
		}
	}
	return false
}
