package app

import (
	"context"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"see/internal/git"
	"see/internal/lsp"
	"see/internal/platform"
)

// gitOutput runs git in root with pinned test committer identity and returns
// its stdout verbatim.
func gitOutput(t *testing.T, root string, args ...string) string {
	t.Helper()
	pinGitEnv(t)
	full := append([]string{
		"-c", "user.name=See",
		"-c", "user.email=see@example.com",
		"-c", "commit.gpgsign=false",
		"-c", "tag.gpgSign=false",
	}, args...)
	out, err := git.Command(context.Background(), root, full...)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// fakeWatcher is a configurable test fileWatcher. A zero-value &fakeWatcher{}
// blocks in Next until ctx is cancelled; setting events, errs, nextReady, or
// closed enables scripted events, errors, step notifications, and close signals.
type fakeWatcher struct {
	events    chan []mygo.FileEvent
	errs      chan error
	nextReady chan struct{}
	closed    chan struct{}
	closeOnce sync.Once
}

func newFakeWatcher() *fakeWatcher {
	return &fakeWatcher{
		events: make(chan []mygo.FileEvent, 8),
		errs:   make(chan error, 1),
	}
}

func (w *fakeWatcher) Next(ctx context.Context) ([]mygo.FileEvent, error) {
	if w.nextReady != nil {
		select {
		case w.nextReady <- struct{}{}:
		default:
		}
	}
	select {
	case evs := <-w.events:
		return evs, nil
	case err := <-w.errs:
		return nil, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (w *fakeWatcher) Close() error {
	if w.closed != nil {
		w.closeOnce.Do(func() { close(w.closed) })
	}
	return nil
}

// fakeProjectWindowHost records projectWindowHost calls for multi-window tests.
type fakeProjectWindowHost struct {
	shown         bool
	focused       bool
	destroyed     bool
	updates       int
	vibrancyCalls int
	lastVibrancy  mygo.Vibrancy
}

func (f *fakeProjectWindowHost) Show()  { f.shown = true }
func (f *fakeProjectWindowHost) Focus() { f.focused = true }
func (f *fakeProjectWindowHost) Update(fn func()) {
	f.updates++
	if fn != nil {
		fn()
	}
}
func (f *fakeProjectWindowHost) IsDestroyed() bool { return f.destroyed }
func (f *fakeProjectWindowHost) SetVibrancy(v mygo.Vibrancy) {
	f.vibrancyCalls++
	f.lastVibrancy = v
}

type fakeClient struct {
	mu                   sync.Mutex
	enc                  string
	startErr             error
	def                  func(ctx context.Context, uri string, pos lsp.Position) ([]lsp.Location, error)
	implementation       func(context.Context, string, lsp.Position) ([]lsp.Location, error)
	typeDefinition       func(context.Context, string, lsp.Position) ([]lsp.Location, error)
	references           func(context.Context, string, lsp.Position) ([]lsp.Location, error)
	noNavigation         bool
	hover                func(ctx context.Context, uri string, pos lsp.Position) (string, *lsp.Range, error)
	inlayHints           func(ctx context.Context, uri string, r lsp.Range) ([]lsp.InlayHint, error)
	documentLinks        func(ctx context.Context, uri string) ([]lsp.DocumentLink, error)
	documentLinkResolve  func(ctx context.Context, link *lsp.DocumentLink) (*lsp.DocumentLink, error)
	foldingRanges        func(ctx context.Context, uri string) ([]lsp.FoldingRange, error)
	signature            func(ctx context.Context, uri string, pos lsp.Position) (*lsp.SignatureHelp, error) // nil: no signature help
	completion           func(ctx context.Context, uri string, pos lsp.Position) (*lsp.CompletionResult, error)
	completionResolve    func(context.Context, lsp.CompletionItem) (*lsp.CompletionItem, error)
	semanticTokens       func(ctx context.Context, uri string, first, last int) (*lsp.SemanticTokensData, error)
	semanticTypes        []string // the legend fake answers, when semanticTokens is set
	documentSymbols      func(ctx context.Context, uri string) ([]lsp.DocumentSymbol, error)
	workspaceSymbols     func(ctx context.Context, query string) ([]lsp.WorkspaceSymbol, error)
	documentHighlights   func(ctx context.Context, uri string, pos lsp.Position) ([]lsp.DocumentHighlight, error)
	noDocumentHighlights bool
	selectionRanges      func(ctx context.Context, uri string, positions []lsp.Position) ([]*lsp.SelectionRange, error)
	noSelectionRanges    bool
	callHier             callFake
	noCalls              bool
	codeActions          []lsp.CodeAction
	codeActionsErr       error
	codeActionsFn        func(context.Context, string, lsp.Range, []lsp.Diagnostic) ([]lsp.CodeAction, error)
	resolveCodeAction    func(context.Context, lsp.CodeAction) (*lsp.CodeAction, error)
	applyEditHandler     func(*lsp.WorkspaceEdit) error
	noCommands           bool
	lastCommand          lsp.Command
	rename               func(ctx context.Context, uri string, pos lsp.Position, newName string) (*lsp.WorkspaceEdit, error)
	prepareRename        func(ctx context.Context, uri string, pos lsp.Position) (*lsp.PrepareRenameResult, error)
	noRename             bool // server without renameProvider
	format               formatFake
	watched              []lsp.FileChange
	watchedCh            chan struct{}
	syncText             string
	log                  []string
	shutdown             bool
}

// formatFake answers the formatting requests tests give it: a nil
// document or range field is a server without that capability; a set
// one records what the request carried and answers its edits.
type formatFake struct {
	document *struct {
		opts  lsp.FormattingOptions
		edits []lsp.TextEdit
		err   error
	}
	rng *struct {
		r     lsp.Range
		opts  lsp.FormattingOptions
		edits []lsp.TextEdit
		err   error
	}
}

func (f *fakeClient) HasDocumentFormatting() bool      { return f.format.document != nil }
func (f *fakeClient) HasDocumentRangeFormatting() bool { return f.format.rng != nil }
func (f *fakeClient) DocumentFormatting(ctx context.Context, uri string, opts lsp.FormattingOptions) ([]lsp.TextEdit, error) {
	f.record("formatting")
	f.mu.Lock()
	f.format.document.opts = opts
	defer f.mu.Unlock()
	return f.format.document.edits, f.format.document.err
}
func (f *fakeClient) DocumentRangeFormatting(ctx context.Context, uri string, r lsp.Range, opts lsp.FormattingOptions) ([]lsp.TextEdit, error) {
	f.record("rangeFormatting")
	f.mu.Lock()
	f.format.rng.r, f.format.rng.opts = r, opts
	defer f.mu.Unlock()
	return f.format.rng.edits, f.format.rng.err
}

// callFake answers the hierarchy requests tests give it.
type callFake struct {
	items    []lsp.CallItem
	prepare  error
	incoming func(lsp.CallItem) ([]lsp.CallEdge, error)
	outgoing func(lsp.CallItem) ([]lsp.CallEdge, error)
}

func (f *fakeClient) DidChangeWatchedFiles(changes []lsp.FileChange) error {
	f.mu.Lock()
	f.watched = append(f.watched, changes...)
	ch := f.watchedCh
	f.mu.Unlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return nil
}

func (f *fakeClient) watchedFiles() []lsp.FileChange {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]lsp.FileChange(nil), f.watched...)
}

func (f *fakeClient) record(s string) {
	f.mu.Lock()
	f.log = append(f.log, s)
	f.mu.Unlock()
}

func (f *fakeClient) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.log)
}

func (f *fakeClient) synchronizedText() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.syncText
}

func (f *fakeClient) Encoding() string        { return f.enc }
func (f *fakeClient) HasDefinition() bool     { return true }
func (f *fakeClient) HasImplementation() bool { return !f.noNavigation }
func (f *fakeClient) HasTypeDefinition() bool { return !f.noNavigation }
func (f *fakeClient) Implementation(ctx context.Context, uri string, pos lsp.Position) ([]lsp.Location, error) {
	f.record("implementation")
	if f.implementation == nil {
		return nil, nil
	}
	return f.implementation(ctx, uri, pos)
}
func (f *fakeClient) TypeDefinition(ctx context.Context, uri string, pos lsp.Position) ([]lsp.Location, error) {
	f.record("typeDefinition")
	if f.typeDefinition == nil {
		return nil, nil
	}
	return f.typeDefinition(ctx, uri, pos)
}
func (f *fakeClient) References(ctx context.Context, uri string, pos lsp.Position) ([]lsp.Location, error) {
	f.record("references")
	if f.references == nil {
		return nil, nil
	}
	return f.references(ctx, uri, pos)
}
func (f *fakeClient) DidOpen(uri, lang string, v int, text string) error {
	f.mu.Lock()
	f.syncText = text
	f.mu.Unlock()
	f.record("open " + filepath.Base(uri))
	return nil
}
func (f *fakeClient) DidChange(uri string, v int, text string) error {
	f.mu.Lock()
	f.syncText = text
	f.mu.Unlock()
	f.record("change " + filepath.Base(uri))
	return nil
}
func (f *fakeClient) DidClose(uri string) error { f.record("close " + filepath.Base(uri)); return nil }
func (f *fakeClient) Definition(ctx context.Context, uri string, pos lsp.Position) ([]lsp.Location, error) {
	f.record("definition")
	if f.def == nil {
		return nil, nil
	}
	return f.def(ctx, uri, pos)
}
func (f *fakeClient) Hover(ctx context.Context, uri string, pos lsp.Position) (string, *lsp.Range, error) {
	f.record("hover")
	if f.hover == nil {
		return "", nil, nil
	}
	return f.hover(ctx, uri, pos)
}
func (f *fakeClient) HasInlayHints() bool { return f.inlayHints != nil }
func (f *fakeClient) InlayHints(ctx context.Context, uri string, r lsp.Range) ([]lsp.InlayHint, error) {
	f.record("inlayHint")
	if f.inlayHints == nil {
		return nil, nil
	}
	return f.inlayHints(ctx, uri, r)
}
func (f *fakeClient) SemanticTokensFull() bool { return f.semanticTokens != nil }
func (f *fakeClient) HasSemanticTokens() bool  { return f.semanticTokens != nil }
func (f *fakeClient) SemanticTokens(ctx context.Context, uri string, first, last int) (*lsp.SemanticTokensData, error) {
	f.record("semanticTokens")
	if f.semanticTokens == nil {
		return nil, nil
	}
	return f.semanticTokens(ctx, uri, first, last)
}
func (f *fakeClient) SemanticTokenTypes() []string { return f.semanticTypes }

func (f *fakeClient) DocumentSymbols(ctx context.Context, uri string) ([]lsp.DocumentSymbol, error) {
	if f.documentSymbols == nil {
		return nil, nil
	}
	return f.documentSymbols(ctx, uri)
}

func (f *fakeClient) WorkspaceSymbols(ctx context.Context, query string) ([]lsp.WorkspaceSymbol, error) {
	if f.workspaceSymbols == nil {
		return nil, nil
	}
	return f.workspaceSymbols(ctx, query)
}

func (f *fakeClient) HasDocumentHighlights() bool {
	return !f.noDocumentHighlights && f.documentHighlights != nil
}
func (f *fakeClient) DocumentHighlights(ctx context.Context, uri string, pos lsp.Position) ([]lsp.DocumentHighlight, error) {
	f.record("documentHighlight")
	if f.documentHighlights == nil {
		return nil, nil
	}
	return f.documentHighlights(ctx, uri, pos)
}

func (f *fakeClient) HasSelectionRanges() bool {
	return !f.noSelectionRanges && f.selectionRanges != nil
}
func (f *fakeClient) SelectionRanges(ctx context.Context, uri string, positions []lsp.Position) ([]*lsp.SelectionRange, error) {
	f.record("selectionRange")
	if f.selectionRanges == nil {
		return nil, nil
	}
	return f.selectionRanges(ctx, uri, positions)
}

func (f *fakeClient) HasDocumentLinks() bool           { return f.documentLinks != nil }
func (f *fakeClient) DocumentLinkResolveSupport() bool { return f.documentLinkResolve != nil }
func (f *fakeClient) DocumentLinks(ctx context.Context, uri string) ([]lsp.DocumentLink, error) {
	f.record("documentLink")
	if f.documentLinks == nil {
		return nil, nil
	}
	return f.documentLinks(ctx, uri)
}
func (f *fakeClient) DocumentLinkResolve(ctx context.Context, link *lsp.DocumentLink) (*lsp.DocumentLink, error) {
	f.record("documentLink/resolve")
	if f.documentLinkResolve != nil {
		return f.documentLinkResolve(ctx, link)
	}
	return link, nil
}
func (f *fakeClient) HasFoldingRange() bool { return f.foldingRanges != nil }
func (f *fakeClient) FoldingRanges(ctx context.Context, uri string) ([]lsp.FoldingRange, error) {
	f.record("foldingRange")
	if f.foldingRanges == nil {
		return nil, nil
	}
	return f.foldingRanges(ctx, uri)
}
func (f *fakeClient) HasSignatureHelp() bool { return f.signature != nil }
func (f *fakeClient) SignatureHelp(ctx context.Context, uri string, pos lsp.Position) (*lsp.SignatureHelp, error) {
	f.record("signatureHelp")
	return f.signature(ctx, uri, pos)
}
func (f *fakeClient) HasCompletion() bool { return f.completion != nil }
func (f *fakeClient) Completion(ctx context.Context, uri string, pos lsp.Position) (*lsp.CompletionResult, error) {
	f.record("completion")
	return f.completion(ctx, uri, pos)
}
func (f *fakeClient) HasCompletionItemResolve() bool { return f.completionResolve != nil }
func (f *fakeClient) CompletionItemResolve(ctx context.Context, item lsp.CompletionItem) (*lsp.CompletionItem, error) {
	f.record("completionItem/resolve")
	if f.completionResolve == nil {
		return nil, nil
	}
	return f.completionResolve(ctx, item)
}
func (f *fakeClient) Shutdown(time.Duration) {
	f.mu.Lock()
	f.shutdown = true
	f.mu.Unlock()
}

func (f *fakeClient) HasCodeActions() bool {
	return f.codeActions != nil || f.codeActionsErr != nil || f.codeActionsFn != nil
}
func (f *fakeClient) CodeActionKinds() []string {
	return []string{"quickfix"}
}
func (f *fakeClient) SupportsCommand(string) bool { return !f.noCommands }
func (f *fakeClient) CodeActions(ctx context.Context, uri string, r lsp.Range, ds []lsp.Diagnostic) ([]lsp.CodeAction, error) {
	f.record("codeActions")
	if f.codeActionsFn != nil {
		return f.codeActionsFn(ctx, uri, r, ds)
	}
	return f.codeActions, f.codeActionsErr
}
func (f *fakeClient) ResolveCodeAction(ctx context.Context, action lsp.CodeAction) (*lsp.CodeAction, error) {
	f.record("resolveCodeAction " + action.Title)
	if f.resolveCodeAction != nil {
		return f.resolveCodeAction(ctx, action)
	}
	return &action, nil
}
func (f *fakeClient) SetApplyEditHandler(fn func(*lsp.WorkspaceEdit) error) {
	f.mu.Lock()
	f.applyEditHandler = fn
	f.mu.Unlock()
}
func (f *fakeClient) ExecuteCommand(ctx context.Context, command lsp.Command) error {
	f.record("executeCommand " + command.Command)
	f.mu.Lock()
	f.lastCommand = command
	f.mu.Unlock()
	return nil
}

func (f *fakeClient) HasCallHierarchy() bool { return !f.noCalls }

func (f *fakeClient) HasRename() bool        { return !f.noRename && f.rename != nil }
func (f *fakeClient) HasPrepareRename() bool { return f.prepareRename != nil }

func (f *fakeClient) PrepareRename(ctx context.Context, uri string, pos lsp.Position) (*lsp.PrepareRenameResult, error) {
	f.record("prepareRename")
	if f.prepareRename == nil {
		return nil, lsp.ErrNoRename
	}
	return f.prepareRename(ctx, uri, pos)
}

func (f *fakeClient) Rename(ctx context.Context, uri string, pos lsp.Position, newName string) (*lsp.WorkspaceEdit, error) {
	f.record("rename " + newName)
	return f.rename(ctx, uri, pos, newName)
}

func (f *fakeClient) PrepareCallHierarchy(ctx context.Context, uri string, pos lsp.Position) ([]lsp.CallItem, error) {
	f.record("prepareCallHierarchy")
	if f.callHier.prepare != nil {
		return nil, f.callHier.prepare
	}
	return f.callHier.items, nil
}

func (f *fakeClient) IncomingCalls(ctx context.Context, item lsp.CallItem) ([]lsp.CallEdge, error) {
	f.record("incomingCalls " + item.Name)
	if f.callHier.incoming == nil {
		return nil, nil
	}
	return f.callHier.incoming(item)
}

func (f *fakeClient) OutgoingCalls(ctx context.Context, item lsp.CallItem) ([]lsp.CallEdge, error) {
	f.record("outgoingCalls " + item.Name)
	if f.callHier.outgoing == nil {
		return nil, nil
	}
	return f.callHier.outgoing(item)
}

func (f *fakeClient) HasTypeHierarchy() bool { return !f.noCalls }
func (f *fakeClient) PrepareTypeHierarchy(ctx context.Context, uri string, pos lsp.Position) ([]lsp.TypeHierarchyItem, error) {
	items, err := f.PrepareCallHierarchy(ctx, uri, pos)
	out := make([]lsp.TypeHierarchyItem, len(items))
	for i, item := range items {
		out[i] = lsp.TypeHierarchyItem(item)
	}
	return out, err
}
func (f *fakeClient) Supertypes(ctx context.Context, item lsp.TypeHierarchyItem) ([]lsp.TypeHierarchyItem, error) {
	edges, err := f.IncomingCalls(ctx, lsp.CallItem(item))
	return testTypes(edges), err
}
func (f *fakeClient) Subtypes(ctx context.Context, item lsp.TypeHierarchyItem) ([]lsp.TypeHierarchyItem, error) {
	edges, err := f.OutgoingCalls(ctx, lsp.CallItem(item))
	return testTypes(edges), err
}
func testTypes(edges []lsp.CallEdge) []lsp.TypeHierarchyItem {
	out := make([]lsp.TypeHierarchyItem, len(edges))
	for i, edge := range edges {
		out[i] = lsp.TypeHierarchyItem(edge.Item)
	}
	return out
}

// fakeHost is a desktop without a window, as platform.NoDesktop, but for what a test
// gives it to see what the app asks.
type fakeHost struct {
	platform.NoDesktop
	newFile     func(root, name string) (string, error)
	pickFile    func() (string, error)
	openFile    func() (string, error)
	confirm     func(message string) (int, error)
	trash       func(path string) error
	preview     func(path string) error
	copy        func(paths ...string) error
	copyPNG     func(png []byte) error
	revealFile  func(path string) bool
	openProject func(path string) bool
	resize      func(width, height int)
	appearance  func(string)
	fontPopover func(anchor ui.Rect, terminal bool)
	closed      int  // CloseWindow calls
	focused     bool // this window has the keyboard
}

func (f *fakeHost) CloseWindow() { f.closed++ }

func (f *fakeHost) Focused() bool { return f.focused }

func (f *fakeHost) PickNewFile(root, name string) (string, error) {
	if f.newFile == nil {
		return f.NoDesktop.PickNewFile(root, name)
	}
	return f.newFile(root, name)
}

func (f *fakeHost) ConfirmDirty(message string) (int, error) {
	if f.confirm == nil {
		return f.NoDesktop.ConfirmDirty(message)
	}
	return f.confirm(message)
}

func (f *fakeHost) TrashItem(path string) error {
	if f.trash == nil {
		return f.NoDesktop.TrashItem(path)
	}
	return f.trash(path)
}

func (f *fakeHost) PreviewItem(path string) error {
	if f.preview == nil {
		return f.NoDesktop.PreviewItem(path)
	}
	return f.preview(path)
}

func (f *fakeHost) CopyFiles(paths ...string) error {
	if f.copy == nil {
		return f.NoDesktop.CopyFiles(paths...)
	}
	return f.copy(paths...)
}

func (f *fakeHost) CopyImage(png []byte) error {
	if f.copyPNG == nil {
		return f.NoDesktop.CopyImage(png)
	}
	return f.copyPNG(png)
}

func (f *fakeHost) RevealOpenFile(path string) bool {
	return f.revealFile != nil && f.revealFile(path)
}

func (f *fakeHost) OpenProjectWindow(path string) bool {
	return f.openProject != nil && f.openProject(path)
}

func (f *fakeHost) PickFile() (string, error) {
	if f.pickFile != nil {
		return f.pickFile()
	}
	if f.openFile != nil {
		return f.openFile()
	}
	return f.NoDesktop.PickFile()
}

func (f *fakeHost) SetWorkspaceSize(width, height int) {
	if f.resize != nil {
		f.resize(width, height)
	}
}

func (f *fakeHost) SetAppearance(appearance string) {
	if f.appearance != nil {
		f.appearance(appearance)
	}
}

func (f *fakeHost) OpenFontPopover(anchor ui.Rect, terminal bool) {
	if f.fontPopover != nil {
		f.fontPopover(anchor, terminal)
	}
}
