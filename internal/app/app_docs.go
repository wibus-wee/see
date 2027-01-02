package app

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/config"
	"see/internal/encoding"
	"see/internal/largedoc"
	"see/internal/lsp"
	"see/internal/syntaxhl"
	"see/internal/workspace"
	"see/locales"
)

// ----- Documents -----

type standalonePathOwner struct {
	app      *App
	doc      *doc
	inFlight bool
}

var standalonePathRegistry = struct {
	sync.Mutex
	owners map[string]standalonePathOwner
}{owners: make(map[string]standalonePathOwner)}

// standalonePathKey identifies the file a standalone path reaches rather than
// only the spelling used to reach it. Existing files resolve fully; for a new
// Save As destination the parent resolves so aliases such as /tmp and
// /private/tmp still share one owner.
func standalonePathKey(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return filepath.Clean(workspace.DiskSpelling(real))
	}
	if realParent, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		path = filepath.Join(realParent, filepath.Base(path))
	}
	return filepath.Clean(workspace.DiskSpelling(path))
}

// claimStandalonePath gives one document process-wide ownership of a saved
// path while it is open. Folderless windows share one recovery namespace, so
// two buffers must never write the same record.
func claimStandalonePath(a *App, d *doc, path string) bool {
	return claimStandalonePathForWrite(a, d, path, false)
}

// reserveStandalonePath gives a first save exclusive ownership until its
// asynchronous write completes, even if its window closes in the meantime.
func reserveStandalonePath(a *App, d *doc, path string) bool {
	return claimStandalonePathForWrite(a, d, path, true)
}

func claimStandalonePathForWrite(a *App, d *doc, path string, inFlight bool) bool {
	key := standalonePathKey(path)
	standalonePathRegistry.Lock()
	defer standalonePathRegistry.Unlock()
	if owner, ok := standalonePathRegistry.owners[key]; ok {
		if owner.app != a || owner.doc != d {
			return false
		}
		inFlight = inFlight || owner.inFlight
	}
	standalonePathRegistry.owners[key] = standalonePathOwner{app: a, doc: d, inFlight: inFlight}
	return true
}

// finishStandalonePathWrite turns a completed first-save reservation into the
// ordinary ownership held by its now-saved document.
func finishStandalonePathWrite(a *App, d *doc, path string) {
	key := standalonePathKey(path)
	standalonePathRegistry.Lock()
	defer standalonePathRegistry.Unlock()
	if owner, ok := standalonePathRegistry.owners[key]; ok && owner.app == a && owner.doc == d {
		owner.inFlight = false
		standalonePathRegistry.owners[key] = owner
	}
}

func releaseStandalonePath(a *App, d *doc, path string) {
	releaseStandalonePathWhen(a, d, path, true)
}

func releaseStandalonePathIfIdle(a *App, d *doc, path string) {
	releaseStandalonePathWhen(a, d, path, false)
}

func releaseStandalonePathWhen(a *App, d *doc, path string, includeInFlight bool) {
	key := standalonePathKey(path)
	standalonePathRegistry.Lock()
	defer standalonePathRegistry.Unlock()
	if owner, ok := standalonePathRegistry.owners[key]; ok && owner.app == a && owner.doc == d && (includeInFlight || !owner.inFlight) {
		delete(standalonePathRegistry.owners, key)
	}
}

func releaseStandalonePaths(a *App) {
	standalonePathRegistry.Lock()
	defer standalonePathRegistry.Unlock()
	for path, owner := range standalonePathRegistry.owners {
		if owner.app == a && !owner.inFlight {
			delete(standalonePathRegistry.owners, path)
		}
	}
}

func standaloneDocForPath(a *App, path string) *doc {
	key := standalonePathKey(path)
	for _, d := range a.docs {
		if !d.untitled && standalonePathKey(d.path) == key {
			return d
		}
	}
	return nil
}

// openFile shows the document of path in the focused group, opening it
// if needed, at pos when given. When another group already shows the
// document it shows there instead, so jumps like Go Back never open a
// second tab of it.
func (a *App) openFile(path string, pos *editor.Pos) *doc {
	return a.openFileAt(path, goTo{pos: pos})
}

func (a *App) openFileAt(path string, to goTo) *doc {
	g := a.focus
	docPath := a.docPath(path)
	if d := a.docs[docPath]; d != nil {
		docPath = d.path
	}
	if !g.hasDocument(docPath) {
		for _, other := range a.groups() {
			if other != g && other.hasDocument(docPath) {
				g = other
				break
			}
		}
	}
	return a.openIn(g, path, to)
}

// openIn shows path in g, at the place to says, if any.
func (a *App) openIn(g *group, path string, to goTo) *doc {
	return a.openInMode(g, path, to, true)
}

func (a *App) openRestoredIn(g *group, path, priorPath string, to goTo) *doc {
	return a.openInModeWithPrior(g, path, priorPath, to, true)
}

func (a *App) openInMode(g *group, path string, to goTo, addTab bool) *doc {
	return a.openInModeWithPrior(g, path, "", to, addTab)
}

func (a *App) openInModeWithPrior(g *group, path, priorPath string, to goTo, addTab bool) *doc {
	if a.root == "" && len(a.docs) == 0 {
		a.host.SetWorkspaceSize(config.DefaultWindowWidth, config.DefaultWindowHeight)
	}
	a.term.setLayout(a.term.open, false, a.term.view)
	a.git.diffSeq++
	a.setGitPeek(nil)
	path = a.docPath(path)
	// However the path reached here — typed, dragged, restored or reported
	// by a server — its identity is the disk's spelling, so that case and
	// Unicode variants of one file share one document rather than two
	// buffers editing the same bytes.
	path = workspace.DiskSpelling(path)
	d := a.docs[path]
	if d == nil && a.root == "" {
		d = standaloneDocForPath(a, path)
		if d != nil {
			path = d.path
		}
	}
	if d == nil {
		d = &doc{path: path, uri: uriOf(path), name: filepath.Base(path)}
		if priorPath != "" && priorPath != path {
			d.recoveryFallbackPath = priorPath
		}
		if a.root == "" && !claimStandalonePath(a, d, path) {
			a.host.RevealOpenFile(path)
			a.fail(locales.MsgThatFileIsAlreadyOpen())
			return nil
		}
		// A previously discarded document can be opened and edited again in
		// the same folderless window; it then owns fresh recovery state.
		delete(a.discardedSessionDocs, path)
		a.docs[path] = d
		a.loadDoc(d)
	}
	if addTab && !g.has(path) {
		// Open to the right of the active tab, as Xcode and VS Code do.
		at := len(g.order)
		if i := slices.Index(g.order, g.active); i >= 0 {
			at = i + 1
		}
		g.addTab(path, at)
	}
	if addTab && (to.pos != nil || to.lsp != nil) {
		delete(g.markdownPreview, path)
		g.pending[path] = to
	}
	if addTab {
		a.activateIn(g, path)
		a.showLoaded(g, d)
	}
	return d
}

// activate makes a tab of the focused group the active one.
func (a *App) activate(path string) { a.activateIn(a.focus, path) }

// closeDoc closes a tab of the focused group.
func (a *App) closeDoc(path string) { a.closeTab(a.focus, path) }

// showLoaded gives g an editor of d once d's text is there, and goes
// where g was asked to go in it.
func (a *App) showLoaded(g *group, d *doc) {
	if d.buf == nil || !g.hasDocument(d.path) {
		return
	}
	st := g.eds[d.path]
	if st == nil {
		defer g.touch()
		st = a.newEditor(g, d)
		g.eds[d.path] = st
		if d.focusOnLoad {
			d.focusOnLoad = false
			if g == a.focus {
				a.focusEditor = st
			}
		}
		if g.pending[d.path].folds == nil && a.cfg.EditorFoldImports {
			st.FoldImports()
		}
		if m := a.serverFor(d.path); m != nil && !a.workspaceTrusted() && !a.trustDismissed {
			a.setTrustAsk(true)
		}
		if m := a.serverFor(d.path); m != nil && a.workspaceTrusted() {
			wsCtx, docURI := a.wsCtx, d.uri
			a.safeGo("app/lsp-open", func() {
				a.openLanguageDocument(m, wsCtx, d, docURI)
			})
		}
	}
	to, ok := g.pending[d.path]
	if !ok {
		return
	}
	delete(g.pending, d.path)
	var p editor.Pos
	switch {
	case to.lsp != nil:
		line := min(max(to.lsp.Line, 0), d.buf.LineCount()-1)
		p = editor.Pos{Line: line, Col: lsp.ColumnFromLSP(d.buf.Line(line), to.lsp.Character, to.enc)}
	case to.pos != nil:
		p = clampPos(d.buf, *to.pos)
	default:
		return
	}
	st.GoTo(p)
	if to.folds != nil {
		st.Run(editor.UnfoldAll)
		for _, line := range to.folds {
			if line >= 0 && line < d.buf.LineCount() {
				st.Fold(line)
			}
		}
	}
	if to.endLine > 0 {
		end := d.buf.Snapshot().LineEnd(min(to.endLine, d.buf.LineCount()) - 1)
		st.Select(end, d.buf.Offset(p))
	} else if to.selLen > 0 {
		off := d.buf.Offset(p)
		st.Select(off, min(off+to.selLen, d.buf.Len()))
	}
	st.Refresh()
	if g == a.focus {
		a.focusEditor = st
	}
}

// loadDoc reads a document's file in the background.
func (a *App) loadDoc(d *doc) {
	d.loading, d.pendingReload, d.err = true, false, nil
	d.seq++
	seq, gen := d.seq, a.gen
	a.scheduleLoadingIndicator(d, seq, documentLoadingIndicatorDelay)
	force := d.forceReload
	lossy, needBuf, stamp, untitled := d.lossy, d.buf == nil, d.stamp, d.untitled
	checkStamp := !force && (!needBuf || d.video)
	path, root, name := d.path, a.root, d.name
	fallbackPath := d.recoveryFallbackPath
	langHint := ""
	if a.cfg != nil {
		langHint = a.cfg.Language
	}
	var snap editor.Snapshot
	if !needBuf {
		snap = d.buf.Snapshot() // cheap: a version of the rope
	}
	readDoc := readDocumentFile
	a.safeGo("app/app/loadDoc", func() {
		if checkStamp {
			// A reload: skip files whose size and time are as they were,
			// without reading them.
			if fi, err := os.Stat(path); err == nil && (fileStamp{fi.Size(), fi.ModTime()}) == stamp {
				a.post.Post(func() {
					if a.gen == gen && a.docs[d.path] == d && d.seq == seq {
						a.finishDocLoading(d)
						d.setDiskStatus(d.conflict, false)
						d.err = nil
						a.drainPendingReload(d)
					}
				})
				return
			}
		}
		f, err := readDoc(path)
		var recovery *recoveryRecord
		var recoveryFrom string
		if needBuf && !untitled {
			recovery, recoveryFrom = readRecoveryWithFallback(root, path, fallbackPath)
		}
		var picture *ui.Bitmap
		if err == nil && f.Kind != workspace.TooLarge && isImagePath(path) {
			picture, err = readImage(path)
		}
		var buf *editor.Buffer
		var decodedCharset encoding.Charset
		var openedLargeDoc *largedoc.Document
		if err == nil && f.Kind == workspace.TooLarge {
			if ld, cs := openLargeTextDoc(path, langHint); ld != nil {
				openedLargeDoc, decodedCharset = ld, cs
				f.Kind, f.Plain = workspace.Text, true
			}
		}
		if err == nil && f.Kind == workspace.BadEncoding && !lossy {
			if df, cs, ok := readEncodedDocument(path, f, langHint); ok {
				f = df
				decodedCharset = cs
			}
		}
		if err == nil && picture == nil && (f.Kind == workspace.BadEncoding || f.Kind == workspace.Binary) && lossy {
			f = readLossy(path, f)
		}
		var initialReader *readerCache
		if err == nil && picture == nil && openedLargeDoc == nil && f.Kind == workspace.Text && needBuf {
			// Build the buffer here, off the UI thread: it is safe from
			// any goroutine, and a big file takes a while.
			buf = editor.NewBuffer(f.Text)
			if untitled && f.Text != "" {
				buf = editor.NewBuffer("")
				buf.Set(f.Text)
			}
			if !f.Plain {
				lang := languageFor(name, f.Text)
				buf.SetLanguage(lang)
				if lang != nil {
					initialReader = &readerCache{
						version:  buf.Version(),
						language: lang.Name,
						blocks:   parseDocComments(f.Text, lang.Name),
					}
				}
			}
		}
		// Compare with what is shown here, off the UI thread, so the UI
		// thread replaces the text only when it changed.
		same := err == nil && openedLargeDoc == nil && f.Kind == workspace.Text && !needBuf && snapEquals(snap, f.Text)
		a.post.Post(func() {
			if a.gen != gen || a.docs[d.path] != d || d.seq != seq {
				if openedLargeDoc != nil {
					_ = openedLargeDoc.Close()
				}
				return
			}
			d.recoveryFallbackPath = ""
			if d.buf != nil && d.buf.Version() != snap.Version() {
				if openedLargeDoc != nil {
					_ = openedLargeDoc.Close()
				}
				a.finishDocLoading(d)
				a.reloadDoc(d)
				return
			}
			if d.video {
				a.closeDocumentVideos(d.path)
			}
			if picture != nil {
				f.Kind = workspace.Binary
			}
			if openedLargeDoc != nil {
				a.applyLargeDocLoaded(d, openedLargeDoc, decodedCharset, f)
				return
			}
			if d.largeDoc != nil {
				_ = d.largeDoc.Close()
				d.largeDoc = nil
			}
			if recovery != nil && err == nil && f.Kind == workspace.Text && recovery.Text == f.Text {
				a.removeRecovery(d)
				if recoveryFrom != "" && recoveryFrom != d.path {
					removeRecoveryAt(root, recoveryFrom)
				}
				recovery = nil
			}
			if recovery != nil {
				a.applyRecoveredDoc(d, name, f, buf, decodedCharset, err, recovery, recoveryFrom)
			} else {
				if d.buf == nil || !d.buf.Modified() || force {
					d.charset = decodedCharset
				}
				a.loaded(d, f, buf, same, err)
			}
			if err == nil && f.Kind == workspace.Text && f.Plain && d.syntaxEng == nil {
				d.syntaxEng = syntaxhl.New(f.Size, syntaxhl.DefaultExactLimit)
			}
			if initialReader != nil && d.buf != nil && d.buf.Version() == initialReader.version && d.buf.Language() != nil && d.buf.Language().Name == initialReader.language {
				d.readerCache = initialReader
				d.notifyReaderCache()
			}
			if err == nil && (d.buf == nil || !d.buf.Modified()) {
				a.resetHexView(d)
				d.image = picture
			}
		})
	})
}

type stoppableTimer interface {
	Stop() bool
}

const documentLoadingIndicatorDelay = 800 * time.Millisecond

func (a *App) scheduleLoadingIndicator(d *doc, seq int, delay time.Duration) {
	stopLoadingIndicator(d)
	indicator := d.loadingSeq
	gen := a.gen
	afterFunc := a.loadingAfterFunc
	if afterFunc == nil {
		afterFunc = func(wait time.Duration, fn func()) stoppableTimer {
			return time.AfterFunc(wait, fn)
		}
	}
	d.loadingTimer = afterFunc(delay, func() {
		a.post.Post(func() {
			if a.gen != gen || a.docs[d.path] != d || d.seq != seq || d.loadingSeq != indicator || !d.loading {
				return
			}
			d.loadingVisible = true
			d.loadingTimer = nil
			for _, g := range a.groups() {
				if p := g.pendingPreview; p != nil && p.doc == d {
					g.touch()
				}
			}
		})
	})
}

func stopLoadingIndicator(d *doc) {
	d.loadingSeq++
	if d.loadingTimer != nil {
		d.loadingTimer.Stop()
		d.loadingTimer = nil
	}
	d.loadingVisible = false
}

func (a *App) finishDocLoading(d *doc) {
	d.loading = false
	stopLoadingIndicator(d)
}

type documentDiskStatus struct {
	conflict, gone bool
}

func (d *doc) diskStatusSignal() *ui.Signal[documentDiskStatus] {
	if d.diskStatus == nil {
		d.diskStatus = ui.NewSignal(documentDiskStatus{d.conflict, d.gone})
	}
	return d.diskStatus
}

func (d *doc) setDiskStatus(conflict, gone bool) {
	d.conflict, d.gone = conflict, gone
	if d.diskStatus != nil {
		d.diskStatus.Set(documentDiskStatus{conflict, gone})
	}
}

// loaded takes a document's file as read.
func (a *App) loaded(d *doc, f workspace.File, buf *editor.Buffer, same bool, err error) {
	if a.quick.filePath == d.path {
		defer a.quick.refreshView()
	}
	requested := d.activityOnLoad
	d.activityOnLoad = false
	force := d.forceReload
	d.forceReload = false
	a.finishDocLoading(d)
	defer a.drainPendingReload(d)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && d.buf != nil {
			d.setDiskStatus(d.conflict, true) // keep showing what it was
			a.failPendingPreview(d)
			return
		}
		d.err = err
		a.failPendingPreview(d)
		return
	}
	if !force && d.buf != nil && d.buf.Modified() {
		if f.Kind != workspace.Text || (d.diskTextOmitted && loadedDiskChanged(d, f)) || (!d.diskTextOmitted && (f.Text != d.diskText || f.BOM != d.bom)) {
			d.setDiskStatus(true, false)
		} else if d.gone {
			d.setDiskStatus(d.conflict, false)
		}
		return
	}
	wasModified := d.buf != nil && d.buf.Modified()
	d.err = nil
	d.setDiskStatus(false, false)
	d.bom, d.diskText, d.diskTextOmitted = f.BOM, f.Text, false
	expectOnDisk(d)
	d.kind, d.size, d.plain = f.Kind, f.Size, f.Plain
	d.video = isVideoPath(d.path) && f.Kind == workspace.Binary
	d.stamp = fileStamp{f.Size, f.ModTime}
	if f.Kind != workspace.Text {
		if force && wasModified {
			a.removeRecovery(d)
		}
		a.finishPendingPreview(d)
		return
	}
	if d.buf == nil {
		d.buf = buf
	} else if !same || wasModified {
		// Changed on disk: show the new text, each editor keeping its
		// place.
		type place struct {
			pos editor.Pos
			y   float64
		}
		places := map[*editor.State]place{}
		for _, g := range a.groups() {
			if st := g.eds[d.path]; st != nil {
				places[st] = place{st.CursorPos(), st.ScrollY()}
			}
		}
		d.buf.Reset(f.Text)
		d.lspVersion = d.buf.Version()
		d.notifyBufVersion(d.buf.Version())
		for st, p := range places {
			st.GoTo(clampPos(d.buf, p.pos))
			st.SetScrollY(p.y)
		}
		a.resetModalSessionsForDoc(d.path)
		if force && wasModified {
			a.removeRecovery(d)
		}
		if m := a.serverFor(d.path); m != nil {
			m.Changed(d.uri, d.buf.Snapshot())
		}
	}
	a.setDocumentLanguage(d)
	a.captureLoadedLocalHistory(d, f.Text)
	for _, g := range a.groups() {
		a.showLoaded(g, d)
	}
	a.rebindEditableDiffsForDoc(d)
	a.finishPendingPreview(d)
	if requested {
		a.recordSourceOpen(d)
	}
}

// snapEquals reports whether a snapshot holds text, a chunk at a time,
// without copying the snapshot into a string.
func snapEquals(s editor.Snapshot, text string) bool {
	if s.Len() != len(text) {
		return false
	}
	off, eq := 0, true
	s.Chunks(0, s.Len(), func(chunk string) bool {
		if text[off:off+len(chunk)] != chunk {
			eq = false
			return false
		}
		off += len(chunk)
		return true
	})
	return eq
}

// readEncodedDocument runs the deterministic SPEC-010 encoding chain when a
// file fails strict UTF-8 validation. Only full-file lossless decodes become
// writable Text documents; mostly-UTF-8 damaged files remain BadEncoding until
// the user requests read-only lossy replacement mode.
func readEncodedDocument(path string, base workspace.File, localeHint string) (workspace.File, encoding.Charset, bool) {
	data, err := os.ReadFile(path)
	if err != nil || int64(len(data)) > workspace.MaxSize {
		return base, "", false
	}
	res := encoding.DetectAndDecode(data, localeHint)
	if res.Binary {
		base.Kind = workspace.Binary
		return base, encoding.CharsetBinary, true
	}
	if res.Lossy || !res.Writable {
		return base, res.Spec.Charset, false
	}
	return workspace.File{
		Text:    res.Text,
		BOM:     res.Spec.BOM,
		Kind:    workspace.Text,
		Size:    base.Size,
		ModTime: base.ModTime,
		Plain:   base.Size > workspace.PlainLimit,
	}, res.Spec.Charset, true
}

// readLossy reads a file that is not valid UTF-8 (or contains NUL bytes) with
// invalid and NUL bytes shown as replacement characters. UTF-16 stays unsupported.
func readLossy(path string, f workspace.File) workspace.File {
	data, err := os.ReadFile(path)
	if err != nil || len(data) > workspace.MaxSize || bytes.HasPrefix(data, []byte{0xff, 0xfe}) || bytes.HasPrefix(data, []byte{0xfe, 0xff}) {
		return f
	}
	text := strings.ReplaceAll(strings.ToValidUTF8(string(data), "\uFFFD"), "\x00", "\uFFFD")
	f.Text, f.Kind = text, workspace.Text
	f.Plain = len(data) > workspace.PlainLimit
	return f
}

// reloadDoc reads an open document's file again, coalescing concurrent reload
// requests while a load is already in flight into a single follow-up pass.
func (a *App) reloadDoc(d *doc) {
	if d == nil {
		return
	}
	if d.loading {
		d.pendingReload = true
		return
	}
	a.loadDoc(d)
}

// reloadDocFromDisk discards unsaved edits on a conflicted document and loads
// the current on-disk contents.
func (a *App) reloadDocFromDisk(d *doc) {
	if d == nil {
		return
	}
	d.forceReload = true
	if d.loading {
		d.pendingReload = true
		return
	}
	a.loadDoc(d)
}

func (a *App) drainPendingReload(d *doc) {
	if d == nil || !d.pendingReload || d.loading || a.docs[d.path] != d {
		return
	}
	d.pendingReload = false
	a.loadDoc(d)
}

func clampPos(b *editor.Buffer, p editor.Pos) editor.Pos {
	if p.Line >= b.LineCount() {
		p.Line = max(0, b.LineCount()-1)
	}
	if p.Line < 0 {
		p.Line = 0
	}
	p.Col = min(max(p.Col, 0), len(b.Line(p.Line)))
	return p
}

// newEditor makes an editor of a document in a group.
func (a *App) newEditor(g *group, d *doc) *editor.State {
	st := &editor.State{
		Buffer:       d.buf,
		ReadOnly:     d.lossy,
		Label:        d.name,
		Bindings:     editorBindings(),
		Theme:        a.edTheme,
		DiffBase:     d.gitBase,
		ChangeColumn: true,
	}
	a.applyEditorPrefs(st)
	a.applyEditorIndent(d, st)
	if d.buf.Version() == d.diagnosticVersion {
		st.SetDiagnostics(d.diagnosticVersion, d.diagnostics)
	}
	a.bindEditor(g, d, st)
	a.loadGitBase(d)
	return st
}

// bindEditor points an editor's callbacks at g, the group that shows it.
// An editor travels with its tab when the tab moves to another group, so
// the callbacks must be bound again there: otherwise Cmd+click, the
// context menu and completions act on the group the tab came from.
func (a *App) bindEditor(g *group, d *doc, st *editor.State) {
	st.OnDefinition = func(offset int) {
		a.observeFocusedGroup(g)
		a.goToDefinition(g, d, offset)
	}
	st.OnCompletion = func(req editor.CompletionRequest) { a.requestCompletions(g, d, st, req) }
	st.ContextMenu = func(menu *ui.Menu) { a.editorContextMenu(menu, g, d, st) }
	st.OnHover = func(r editor.HoverRequest) { a.hoverAt(d, st, r) }
	st.RenderHover = func(panel ui.Element, h *editor.HoverCard) {
		a.renderHover(st, panel, h)
	}
	pinHeight := g.pinHeightSignal()
	st.RenderFindBar = func(bar ui.Element, f *editor.FindBar) {
		editor.DefaultFindBar(bar, f)
		bar.Style(style.MarginTop(func() float32 { return pinHeight.Get() }))
	}
	a.attachModalToEditor(g, d, st)
}
