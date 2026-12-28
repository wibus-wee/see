package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/atomicfile"
	"see/internal/encoding"
	"see/internal/fileobs"
	"see/internal/langserver"
	"see/internal/lsp"
	"see/internal/operr"
	"see/internal/uri"
	"see/internal/workspace"
	"see/locales"
)

// codeActionClient is a language client that answers code action
// requests, resolves the answers it left incomplete, and runs their
// commands.
type codeActionClient interface {
	HasCodeActions() bool
	CodeActionKinds() []string
	CodeActions(ctx context.Context, uri string, r lsp.Range, diagnostics []lsp.Diagnostic) ([]lsp.CodeAction, error)
	ResolveCodeAction(ctx context.Context, action lsp.CodeAction) (*lsp.CodeAction, error)
	SupportsCommand(string) bool
	ExecuteCommand(ctx context.Context, command lsp.Command) error
}

// codeActions is the actions of one request, kept on the App so the
// menu a later frame builds has them. The anchor is where the menu
// opens: the caret's, or the pointer's where the context menu asked.
type codeActions struct {
	doc     *doc
	server  *langserver.Server
	client  codeActionClient
	line    int
	version uint64
	anchor  ui.Point
	list    []lsp.CodeAction
	open    *ui.Signal[bool] // the menu of these is open
}

func (a *App) codeActionsSignal() *ui.Signal[*codeActions] {
	if a.codeActionsSig == nil {
		a.codeActionsSig = ui.NewSignal(a.codeActions)
	}
	return a.codeActionsSig
}

func (a *App) setCodeActions(cs *codeActions) {
	a.codeActions = cs
	a.codeActionsSignal().Set(cs)
}

// codeActionsEnabled reports whether the file's server answers code
// actions, for the menu item and the command's shortcut.
func (a *App) codeActionsEnabled(path string) bool {
	m := a.serverFor(path)
	if m == nil {
		return false
	}
	c := m.Current()
	if c == nil {
		return false
	}
	ca, ok := c.(codeActionClient)
	return ok && ca.HasCodeActions()
}

// showCodeActions asks for the code actions of the focused editor's
// caret line, from the command palette or its shortcut.
func (a *App) showCodeActions() {
	st := a.activeEditor()
	if st == nil {
		return
	}
	d := a.docs[a.activePath()]
	if d == nil {
		return
	}
	a.codeActionAtPoint(a.focus, d, st, true)
}

// codeActionAt asks for the code actions of the line the caret is on in
// the focused editor, the menu going at the caret. The diagnostics it
// passes are the ones the server published for that line, which is what
// fixes answer to.
func (a *App) codeActionAt(g *group, d *doc, st *editor.State) {
	a.codeActionAtPoint(g, d, st, true)
}

// codeActionAtPoint is codeActionAt at the caret or at the pointer:
// from a shortcut or the context menu of the line the pointer is on.
func (a *App) codeActionAtPoint(g *group, d *doc, st *editor.State, caret bool) {
	if d.buf == nil {
		return
	}
	a.observeFocusedGroup(g)
	m := a.serverFor(d.path)
	if m == nil {
		a.note(locales.MsgNoLanguageServerIsConfiguredForThisFile())
		return
	}
	if !a.workspaceTrusted() {
		a.requestTrustForLSP(g, d, st, func() { a.codeActionAtPoint(g, d, st, caret) })
		return
	}
	c := m.Current()
	if c == nil {
		a.note(locales.MsgCodeActionUnavailable())
		return
	}
	ca, ok := c.(codeActionClient)
	if !ok || !ca.HasCodeActions() {
		a.note(locales.CodeActionUnsupported())
		return
	}
	a.cancelNav()
	snap := d.buf.Snapshot()
	var line int
	var anchor ui.Point
	if caret {
		line = st.CursorPos().Line
		anchor = g.caretAnchor
	} else {
		line = snap.Pos(st.Cursor()).Line
		anchor = g.pointerAnchor
	}
	version := d.buf.Version()
	diagnostics := a.lineDiagnostics(d, snap, line)
	seq, gen := a.navSeq, a.gen
	ctx, cancel := context.WithTimeout(a.wsCtx, 20*time.Second)
	a.navCancel = cancel
	a.setFinding(true, locales.CodeActionFinding())
	a.safeGo("app/codeaction/codeActionAtPoint", func() {
		defer cancel()
		if err := m.Sync(ctx, c, d.uri, snap); err != nil {
			a.post.Post(func() {
				if a.gen == gen && a.navSeq == seq {
					a.setFinding(false, "")
					a.lspFailure(err)
				}
			})
			return
		}
		lineText := snap.Line(line)
		rng := lsp.Range{Start: lsp.Position{Line: line, Character: 0}, End: lsp.Position{Line: line, Character: lsp.ColumnToLSP(lineText, len(lineText), c.Encoding())}}
		actions, err := ca.CodeActions(ctx, d.uri, rng, diagnostics)
		a.post.Post(func() {
			if a.gen != gen || a.navSeq != seq || a.docs[d.path] != d || d.buf.Version() != version {
				return
			}
			a.setFinding(false, "")
			a.navCancel = nil
			if err != nil {
				a.lspFailure(err)
				return
			}
			if len(actions) == 0 {
				a.note(locales.CodeActionEmpty())
				return
			}
			a.setCodeActions(&codeActions{doc: d, server: m, client: ca, line: line, version: version, anchor: anchor, list: actions, open: ui.NewSignal(true)})
		})
	})
}

// lineDiagnostics is the diagnostics the server published for d that
// fall on line, re-mapped to LSP ranges of snap.
func (a *App) lineDiagnostics(d *doc, snap editor.Snapshot, line int) []lsp.Diagnostic {
	if d.diagnosticVersion != snap.Version() {
		return nil
	}
	m := a.serverFor(d.path)
	if m == nil {
		return nil
	}
	c := m.Current()
	if c == nil {
		return nil
	}
	enc := c.Encoding()
	var out []lsp.Diagnostic
	for _, e := range d.diagnostics {
		if e.Start < 0 || e.Start > snap.Len() {
			continue
		}
		p := snap.Pos(e.Start)
		if p.Line != line {
			continue
		}
		end := snap.Pos(e.End)
		out = append(out, lsp.Diagnostic{
			Range: lsp.Range{
				Start: lsp.Position{Line: p.Line, Character: lsp.ColumnToLSP(snap.Line(p.Line), p.Col, enc)},
				End:   lsp.Position{Line: end.Line, Character: lsp.ColumnToLSP(snap.Line(end.Line), end.Col, enc)},
			},
			Severity: severityLSP(e.Severity),
			Message:  e.Message,
			Source:   e.Source,
		})
	}
	return out
}

func severityLSP(s editor.Severity) int {
	switch s {
	case editor.SeverityWarning:
		return 2
	case editor.SeverityInfo:
		return 3
	case editor.SeverityHint:
		return 4
	default:
		return 1
	}
}

// wireApplyEdit makes m answer the workspace/applyEdit request of its
// server on the app's goroutine, where applying a WorkspaceEdit is
// safe: the request arrives on the client's, and only blocks it until
// the edit ran, not on its answer.
func (a *App) wireApplyEdit(m *langserver.Server) {
	if m == nil {
		return
	}
	m.SetApplyEdit(func(s *langserver.Server, edit *lsp.WorkspaceEdit) error {
		done := make(chan error, 1)
		a.post.Post(func() { done <- a.applyWorkspaceEdit(edit, s) })
		return <-done
	})
}

// codeActionLightbulb floats the lightbulb that offers the caret
// line's fixes, at the end of the line's text: the line must hold a
// diagnostic, the file's server must answer code actions, and the menu
// the click opens is the one a.codeActions built.
func (a *App) codeActionLightbulb(g *group, d *doc, st *editor.State, bounds ui.Rect, gutter, fontSize, lineHeight float32) {
	if m := a.serverFor(d.path); m != nil {
		// The server is not current yet when the editor first mounts; follow
		// its readiness so the lightbulb appears once it can answer.
		a.serverEpochValue(m)
	}
	if a.codeActionsSignal().Get() != nil || !a.codeActionsEnabled(d.path) {
		return
	}
	d.diagnosticsRevision().Get()
	st.Version()
	pos := st.CursorPos()
	if bounds.W <= 0 || bounds.H <= 0 {
		bounds = g.textFocusHandle.Bounds()
	}
	lineHasDiag := false
	for _, e := range d.diagnostics {
		if d.diagnosticVersion != d.buf.Version() {
			break
		}
		if p := d.buf.Snapshot().Pos(e.Start); p.Line == pos.Line {
			lineHasDiag = true
			break
		}
	}
	if !lineHasDiag {
		return
	}
	size := fontSize * lineHeight
	// At the caret's line end, right of the text the caret is on.
	line := d.buf.Line(pos.Line)
	width := ui.ShapeText(strings.ReplaceAll(line, "\t", "    "), style.Of(style.Font(st.Font.Family), style.FontSize(fontSize)), 0).Width
	x := min(bounds.X+bounds.W-size-4, bounds.X+gutter+width+8)
	y := bounds.Y + float32(st.LineTop(pos.Line)-st.ScrollY()) + (size-size*0.8)/2
	g.caretAnchor = ui.Point{X: min(bounds.X+bounds.W-4, max(bounds.X+gutter, x)), Y: min(bounds.Y+bounds.H-4, max(bounds.Y, y+size))}
	if bounds.H > 0 && (y < bounds.Y || y+size > bounds.Y+bounds.H) {
		return
	}
	ui.Overlay(func() {
		b := ui.ButtonBase().Key(struct{ line int }{pos.Line}).Style(
			style.Position(style.Absolute),
			style.Left(x),
			style.Top(y),
			style.Width(size*0.8),
			style.Height(size*0.8),
			style.Radius(4),
			pressBackground(pillColor),
		).Label(commandLabel("codeAction.show")).Tooltip(commandLabel("codeAction.show"))
		b.OnClick(func() { a.codeActionAtPoint(g, d, st, true) })
		symbolIcon(icons.Lightbulb, size*0.7, style.Palette.Accent).Style(style.Position(style.Absolute), style.Left(x+size*0.05), style.Top(y+size*0.05)).PassThrough(true)
	})
}

// codeActionMenu builds the menu of a.codeActions's actions, grouped by
// kind: quick fixes first, then refactorings, then source actions, in
// that order inside the groups the server gave. Choosing one applies
// its workspace edit or runs its command.
func (a *App) codeActionMenu(cs *codeActions) {
	if cs == nil {
		return
	}
	if cs.open == nil {
		cs.open = ui.NewSignal(true)
	}
	ui.Watch(cs.open.Get, func(open, prev bool) {
		if !open && prev && a.codeActions == cs {
			a.setCodeActions(nil)
		}
	})
	m := ui.MenuBase(cs.open)
	m.Trigger.Style(style.Position(style.Absolute), style.Left(cs.anchor.X), style.Top(cs.anchor.Y), style.Width(0), style.Height(0))
	m.Popup(func(panel ui.Element) {
		panel.Style(style.Padding(4), style.Radius(8), style.BorderWidth(1), style.BorderColor(colors().PopoverEdge)).Material(popoverGlass())
		groups := codeActionGroups(cs.list)
		for gi, group := range groups {
			if gi > 0 {
				ui.Divider()
			}
			for _, action := range group {
				title := action.Title
				disabled := action.Disabled != ""
				if disabled {
					title += " — " + action.Disabled
				}
				item := m.Item().Style(
					style.Padding(6, 10),
					style.Radius(5),
					style.Dynamic(func() style.Attr { return style.Focused(style.Background(colors().Pill)) }),
				).Disabled(disabled)
				item.Children(func() { ui.Text(title).Style(style.FontSize(12), style.SingleLine(true)) })
				if !disabled {
					act := action
					item.OnClick(func() { a.runCodeAction(cs, act) })
				}
			}
		}
	})
}

// codeActionGroups orders actions for the menu: quick fixes, then
// refactorings, then source actions, each in the server's order inside
// its kind. A preferred action leads its group.
func codeActionGroups(actions []lsp.CodeAction) [][]lsp.CodeAction {
	quickfix := filterKind(actions, "quickfix")
	refactor := filterKind(actions, "refactor")
	source := filterKind(actions, "source")
	rest := actions[:0]
	for _, a := range actions {
		if !strings.HasPrefix(a.Kind, "quickfix") && !strings.HasPrefix(a.Kind, "refactor") && !strings.HasPrefix(a.Kind, "source") {
			rest = append(rest, a)
		}
	}
	var out [][]lsp.CodeAction
	for _, g := range [][]lsp.CodeAction{quickfix, refactor, source, rest} {
		if len(g) == 0 {
			continue
		}
		sort.SliceStable(g, func(i, j int) bool { return g[i].IsPreferred && !g[j].IsPreferred })
		out = append(out, g)
	}
	return out
}

func filterKind(actions []lsp.CodeAction, prefix string) []lsp.CodeAction {
	var out []lsp.CodeAction
	for _, a := range actions {
		if strings.HasPrefix(a.Kind, prefix) {
			out = append(out, a)
		}
	}
	return out
}

// runCodeAction runs one picked action: an edit applies at once, a
// command goes to the server, and an action with neither is resolved
// first, the resolve running what it filled in.
func (a *App) runCodeAction(cs *codeActions, action lsp.CodeAction) {
	a.setCodeActions(nil)
	if action.NeedsResolve() && cs.client != nil {
		a.resolveCodeAction(cs, action)
		return
	}
	a.applyCodeAction(cs, &action)
}

// resolveCodeAction asks the server to fill an action in, then runs it.
func (a *App) resolveCodeAction(cs *codeActions, action lsp.CodeAction) {
	d := cs.doc
	seq, gen := a.navSeq, a.gen
	ctx, cancel := context.WithTimeout(a.wsCtx, 20*time.Second)
	a.navCancel = cancel
	a.setFinding(true, locales.CodeActionResolving())
	a.safeGo("app/codeaction/resolveCodeAction", func() {
		defer cancel()
		resolved, err := cs.client.ResolveCodeAction(ctx, action)
		a.post.Post(func() {
			if a.gen != gen || a.navSeq != seq || a.docs[d.path] != d {
				return
			}
			a.setFinding(false, "")
			a.navCancel = nil
			if err != nil {
				a.lspFailure(err)
				return
			}
			if d.buf == nil || d.buf.Version() != cs.version {
				return
			}
			a.applyCodeAction(cs, resolved)
		})
	})
}

// applyCodeAction applies the action's workspace edit across the docs
// it touches, then runs its command if it has one.
func (a *App) applyCodeAction(cs *codeActions, action *lsp.CodeAction) {
	if action.Command != nil && (cs.client == nil || !cs.client.SupportsCommand(action.Command.Command)) {
		a.note(locales.CodeActionNoCommands())
		return
	}
	if action.Edit != nil {
		if err := a.applyWorkspaceEdit(action.Edit, cs.server); err != nil {
			a.lspFailure(err)
			return
		}
	}
	if action.Command != nil {
		a.executeCommand(cs, *action.Command)
	}
}

// executeCommand sends the command to the server; the edit it makes in
// return comes as a workspace/applyEdit request.
func (a *App) executeCommand(cs *codeActions, command lsp.Command) {
	d := cs.doc
	seq, gen := a.navSeq, a.gen
	ctx, cancel := context.WithTimeout(a.wsCtx, 20*time.Second)
	a.navCancel = cancel
	a.safeGo("app/codeaction/executeCommand", func() {
		defer cancel()
		err := cs.client.ExecuteCommand(ctx, command)
		a.post.Post(func() {
			if a.gen != gen || a.navSeq != seq || a.docs[d.path] != d {
				return
			}
			a.navCancel = nil
			if err != nil {
				a.lspFailure(err)
			}
		})
	})
}

// applyWorkspaceEdit applies edit to the documents it names: an open
// one through its buffer, which the undo history folds into one step;
// one that is not open through its file on disk, which the next open or
// the file watcher's reload picks up.
func (a *App) applyWorkspaceEdit(edit *lsp.WorkspaceEdit, m *langserver.Server) error {
	// Validate the whole edit before mutating the first buffer or file.
	for _, raw := range edit.DocumentChanges {
		var change lsp.TextDocumentEdit
		if json.Unmarshal(raw, &change) != nil || change.TextDocument.URI == "" || change.Edits == nil {
			return editRejected(operr.Unsupported)
		}
		for _, rawEdit := range change.Edits {
			var entry struct {
				Range        *lsp.Range
				NewText      *string
				AnnotationID *string
			}
			if json.Unmarshal(rawEdit, &entry) != nil || entry.Range == nil || entry.NewText == nil || entry.AnnotationID != nil {
				return editRejected(operr.Unsupported)
			}
		}
		if version := change.TextDocument.Version; version != nil {
			path, err := uri.ToPath(change.TextDocument.URI)
			if err != nil {
				return editRejected(operr.Unsupported)
			}
			path = workspace.DiskSpelling(a.docPath(path))
			openDocs := a.openBufDocsForDiskPath(path)
			if len(openDocs) == 0 || m == nil {
				return editRejected(operr.Conflict)
			}
			matched := false
			for _, d := range openDocs {
				if m.MatchesDocumentVersion(change.TextDocument.URI, *version, d.buf.Version()) ||
					m.MatchesDocumentVersion(d.uri, *version, d.buf.Version()) {
					matched = true
					break
				}
			}
			if !matched {
				return editRejected(operr.Conflict)
			}
		}
	}
	uris := edit.EditURIs()
	paths := make(map[string]string, len(uris))
	for _, docURI := range uris {
		path, err := uri.ToPath(docURI)
		if err != nil {
			return editRejected(operr.Unsupported)
		}
		// The server's spelling of the path is not the disk's; writing or
		// looking the document up by it unchanged would split one file
		// into two identities. The trusted server may legitimately edit
		// files outside the workspace, so the path is canonicalized, not
		// confined.
		paths[docURI] = workspace.DiskSpelling(a.docPath(path))
	}
	enc := lsp.UTF16
	if m != nil {
		if c := m.Current(); c != nil {
			enc = c.Encoding()
		}
	}

	type stagedBufferEdit struct {
		doc   *doc
		edits []editor.Edit
	}
	var stagedBuffers []stagedBufferEdit
	var stagedFiles []*stagedFileEdit
	stagedByDisk := map[string]*stagedFileEdit{}

	for _, docURI := range uris {
		path := paths[docURI]
		edits := edit.EditsFor(docURI)
		if len(edits) == 0 {
			continue
		}
		if openDocs := a.openBufDocsForDiskPath(path); len(openDocs) > 0 {
			for _, d := range openDocs {
				snap := d.buf.Snapshot()
				bufEdits := lsp.ApplyTextEdits(snap, edits, enc)
				if len(bufEdits) > 0 {
					stagedBuffers = append(stagedBuffers, stagedBufferEdit{doc: d, edits: bufEdits})
				}
			}
			continue
		}
		diskKey := canonicalDiskPath(path)
		if prev := stagedByDisk[diskKey]; prev != nil {
			if err := prev.applyMore(edits, enc); err != nil {
				return err
			}
			continue
		}
		sf, err := stageEditsToFile(path, edits, enc)
		if err != nil {
			return err
		}
		stagedByDisk[diskKey] = sf
		stagedFiles = append(stagedFiles, sf)
	}

	written := make([]*stagedFileEdit, 0, len(stagedFiles))
	rollbackFiles := func() {
		for i := len(written) - 1; i >= 0; i-- {
			prev := written[i]
			_ = atomicfile.WriteFile(prev.path, func(w io.Writer) error {
				_, err := w.Write(prev.origBytes)
				return err
			})
		}
	}
	for _, sf := range stagedFiles {
		if err := a.applyEditsToFile(sf); err != nil {
			rollbackFiles()
			return err
		}
		written = append(written, sf)
	}

	for _, sb := range stagedBuffers {
		sb.doc.buf.EditRemote(sb.edits...)
		if m != nil {
			m.Changed(sb.doc.uri, sb.doc.buf.Snapshot())
		}
	}
	return nil
}

func (a *App) openBufDocsForDiskPath(path string) []*doc {
	var out []*doc
	for _, d := range a.docsForDiskPath(path) {
		if d != nil && d.buf != nil {
			out = append(out, d)
		}
	}
	return out
}

func editRejected(kind operr.Kind) error {
	e := operr.New(kind, operr.Permanent, nil)
	e.Operation = "workspace/applyEdit"
	e.Finality = operr.NoEffect
	return e
}

type stagedFileEdit struct {
	path        string
	origBytes   []byte
	origText    string
	spec        encoding.Spec
	buf         *editor.Buffer
	newBytes    []byte
	expectation fileobs.Observation
}

func stageEditsToFile(path string, edits []lsp.TextEdit, enc string) (*stagedFileEdit, error) {
	origBytes, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	expectation := fileobs.ExpectContent(fileobs.SourceRead, path, origBytes)
	decoded := encoding.DetectAndDecode(origBytes, i18n.Locale())
	if decoded.Binary || decoded.Lossy || !decoded.Writable {
		return nil, errors.New("cannot edit binary or lossy-encoded file")
	}
	sf := &stagedFileEdit{
		path:        path,
		origBytes:   origBytes,
		origText:    decoded.Text,
		spec:        decoded.Spec,
		buf:         editor.NewBuffer(decoded.Text),
		expectation: expectation,
	}
	if err := sf.applyMore(edits, enc); err != nil {
		return nil, err
	}
	return sf, nil
}

func (sf *stagedFileEdit) applyMore(edits []lsp.TextEdit, enc string) error {
	snap := sf.buf.Snapshot()
	sortEdits := lsp.ApplyTextEdits(snap, edits, enc)
	n := snap.Len()
	for _, e := range sortEdits {
		if e.Start < 0 || e.End < 0 || e.Start > n || e.End > n || e.Start > e.End {
			return errors.New("an edit falls outside the file's text")
		}
	}
	if len(sortEdits) > 0 {
		sf.buf.EditRemote(sortEdits...)
	}
	var out bytes.Buffer
	if err := writeBufferEncoded(sf.buf.Snapshot(), sf.spec.Charset, sf.spec.BOM, &out); err != nil {
		return err
	}
	sf.newBytes = out.Bytes()
	return nil
}

// applyEditsToFile commits a staged closed-file edit: it records a pre-edit
// Local History snapshot and writes conditionally with writeFileIfUnchanged.
func (a *App) applyEditsToFile(sf *stagedFileEdit) error {
	if a.localHistoryStore != nil && localHistoryTextSupported(sf.origText) {
		_, _, _ = a.localHistoryStore.Add(sf.path, sf.origText, time.Now())
	}
	if a.testBeforeWorkspaceWrite != nil {
		a.testBeforeWorkspaceWrite(sf.path)
	}
	return writeFileIfUnchanged(sf.path, sf.expectation, false, func(w io.Writer) error {
		_, err := w.Write(sf.newBytes)
		return err
	})
}
