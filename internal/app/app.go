package app

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"see/internal/approval"
	"see/internal/config"
	"see/internal/encoding"
	"see/internal/fileobs"
	"see/internal/formatter"
	"see/internal/git"
	"see/internal/grammar"
	"see/internal/ipc"
	"see/internal/langserver"
	"see/internal/languages"
	"see/internal/largedoc"
	"see/internal/localhistory"
	"see/internal/logs"
	"see/internal/lsp"
	"see/internal/nav"
	"see/internal/platform"
	"see/internal/preview"
	"see/internal/staticnav"
	"see/internal/syntaxhl"
	"see/internal/uiguard"
	"see/internal/uri"
	"see/internal/workspace"
	"see/locales"
)

// App is the reader's state. It lives on the UI thread: background work
// hands its results back through post, which runs them there.
type App struct {
	wakaTime             *wakaTimeIntegration
	mobile               mobileState
	post                 *poster // runs fn on the UI thread, then redraws
	trustHub             *trustHub
	trustChanged         func()
	keymapRev            *ui.Signal[int]
	editorPrefsChanged   func()
	gitDiscoveryChanged  func()
	vibrancyChanged      func()
	configReloaded       func(configReloadDiff)
	host                 platform.Desktop // the window and the desktop around it
	windowWidth          int
	windowHeight         int
	startLSP             func(logf func(string, ...any)) langserver.Starter
	loadingAfterFunc     func(time.Duration, func()) stoppableTimer
	cfg                  *config.Config
	removeRecentHook     func()
	ipcServer            *ipc.Server
	ipcEndpoint          string
	waitCoord            *WaitCoordinator
	modal                modalState
	diffWhitespaceHidden bool

	logf func(string, ...any)

	// The workspace.
	root                string // the first folder root
	realRoot            string // with symlinks resolved, as servers may report it
	workspaceID         string // folder or .code-workspace path used for saved state
	windowSessionID     string // per-window session slot ID within Workspaces[workspaceID].Windows
	workspaceFolders    []workspace.Folder
	workspaceChanged    bool
	workspaceSettings   workspace.Settings
	folderSettings      map[string]workspace.Settings // a folder's own .vscode settings, where it has any
	offeredNests        map[string]bool               // nests opening has shown, so a collapse stays closed
	workspaceRootsEpoch uint64
	gen                 int // bumped when the workspace changes; late results of an old one are dropped
	wsCtx               context.Context
	wsCancel            context.CancelFunc
	dirs                map[string]*dirState
	dirsRevision        *ui.Signal[uint64]
	treeOpen            *ui.Set[string] // the folders the Files navigator shows open
	outline             outlineState
	calls               calls
	treeRow             int
	reveal              string // a path to choose in the tree once its row shows
	suppressReveal      int    // >0 while a tree-open transaction is activating its file: its row is already in view, so activation must not reveal (scroll) the tree again
	filter              treeFilter
	watchers            watchManager
	watchCancels        map[string]context.CancelFunc
	workspaceFileCancel context.CancelFunc
	workspaceFileStamp  fileStamp
	ignored             map[string]*git.Ignored // what Git ignores under each folder root
	git                 gitState
	github              githubAppState

	// Documents, by path, and the editor groups showing them.
	docs              map[string]*doc
	localHistoryStore *localhistory.Store
	localHistoryErr   error
	// localHistoryWrites counts the captures whose store writes are in
	// flight. Tests drain it before their temporary directories go away:
	// a write landing in the teardown window can recreate a removed
	// directory, which the harness cannot see and the cleanup cannot
	// remove.
	localHistoryWrites       sync.WaitGroup
	testBeforeWorkspaceWrite func(path string)
	layout                   *layout
	layoutRev                *ui.Signal[uint64]
	maximized                *group
	dropActions              []func()
	recents                  []string // the files activated lately, across groups, most recent last
	focus                    *group
	focusRev                 *ui.Signal[uint64]
	focusGroupTarget         *group
	nextGroup                int
	focusEditor              *editor.State // an editor to give the keyboard to
	focusPreview             string        // a preview to give the keyboard to once loaded
	closed                   []closedTab   // tabs Reopen Closed Tab can bring back, most recent last
	quickHelp                quickHelpState
	rightSidebar             rightSidebarState
	rightSidebarLayoutRev    *ui.Signal[uint64]
	rightNavRev              *ui.Signal[uint64]

	editorSettingsRevision *ui.Signal[uint64]
	// editorStatusRev follows multi-cursor chrome that MyGo's change
	// hash can miss, as a caret at offset 0 leaving the hash unchanged.
	editorStatusRev       *ui.Signal[uint64]
	editorStatusScheduled bool

	// Navigation.
	hist              nav.History
	bookmarks         nav.Bookmarks // the workspace's waypoints, by path and line
	navSeq            uint64        // bumped by every navigation the user asks for
	navCancel         context.CancelFunc
	navTimer          *time.Timer
	grammarReg        *grammar.Registry
	finding           bool // a navigation request is on its way
	findingLabel      string
	activityRev       *ui.Signal[uint64]
	scopeEdit         scopeEditState
	selCancel         context.CancelFunc // a selection range request on its way
	selStack          []editor.Selection // the selections Expand Selection grew, for Shrink Selection
	choices           *defChoices        // several definitions to choose from
	counterpartMiss   counterpartFeedback
	counterpartRev    *ui.Signal[uint64]
	peek              *peekState         // a definition peeked at from an editor
	overlayRev        *ui.Signal[uint64] // remakes the editor's peeks as choices or peek change
	regexPlayground   *regexPlayground
	regexToolRevision *ui.Signal[uint64]
	regexToolWindow   regexToolWindowState
	references        referenceList
	referencesEmpty   bool                     // the last pin found no references
	codeActions       *codeActions             // the code actions a request found, for its menu
	codeActionsSig    *ui.Signal[*codeActions] // reactive mirror of codeActions for menu and lightbulb
	rename            *renameState             // the symbol rename prompt, if open
	renameSeq         uint64
	renameCancel      context.CancelFunc

	lspPoolState
	trustState          trustLifecycle
	trustDismissed      bool
	trustAsk            bool               // asking whether to trust the workspace
	trustRev            *ui.Signal[uint64] // reactive revision bumped on trust state transitions
	afterTrust          func()             // what to do once trusted
	markdownImageClient *http.Client       // optional test override for markdown remote image loads
	feedback            feedbackState

	symbolHighlights symbolHighlightState

	hover       hoverState
	signature   signatureState
	completions map[int]*completionState
	taskCoordinator
	taskList               *ui.Signal[int] // the task output line chosen
	formatterCache         *formatter.ProbeCache
	approvalStore          *approval.Store
	repoSettingDiagnostics []string
	term                   termPanel
	logs                   logs.Store
	logState
	lspWorkerLog     lspWorkerLogger
	settings         settingsState
	find             findState
	problems         problemsState
	problemGroups    problemGroups // the Problems navigator's rows of the frame being built
	bookmarksUI      bookmarksState
	quick            quickOpen
	jumpDate         jumpToDate
	confirm          *ui.Signal[*confirmation]
	deleteConfirm    *ui.Signal[*confirmation]
	reviewHelpOpen   *ui.Signal[bool]
	reviewStateSaves int
	// recoveryWrites counts recovery caches in flight. Each write's completion
	// post on the UI thread counts it down, so tests can wait for a record to be
	// published and its old spelling removed before reading the drafts directory.
	recoveryWrites int
	// gitWorkers counts background Git mutations that write a checkout. Each
	// worker's completion post on the UI thread counts it down, so tests can
	// wait for git restore to finish before TempDir cleanup removes the repo.
	gitWorkers      int
	activeDiffPaneW atomic.Uint32
	createEntry     *entryPrompt
	renameEntry     *renamePrompt
	allowDirty      bool
	quitApproved    bool

	navigator             *ui.Signal[int]    // the primary sidebar's navigator
	workspace             *ui.Signal[string] // root, for the views that follow it
	recentRev             *ui.Signal[uint64] // bumped as the recent folders change
	rightNavigator        int                // the view moved into the right sidebar, or navNone
	navigatorDragging     bool               // a primary navigator view is being dragged
	sidebarOff            *ui.Signal[bool]
	titleButton           ui.Element // the toolbar's project name, over which its menu shows
	titleOpen             *ui.Signal[bool]
	avatars               map[string]*avatarEntry // authors' pictures, by email
	ctx                   *ui.Context             // the window of the app, for menus and work outside its view
	branchHandle          ui.Element              // the toolbar's branch, under which the branch picker shows
	welcomeNote           *ui.Signal[string]      // why a folder did not open, on the welcome window
	clone                 welcomeClone            // the welcome window's Clone Repository dialog
	showWelcome           *ui.Signal[bool]        // the welcome window over an open workspace
	hasWelcome            bool                    // this app owns the welcome window
	version               string                  // the app's, shown on the welcome window
	sidebarW              *ui.Signal[float32]
	saveTimer             *time.Timer // a settings save waiting for changes to stop
	restoringSession      bool
	ownsStandaloneSession bool                // the primary window alone restores the empty-root session
	standaloneSessionDocs map[string]struct{} // recovery entries this window owns in the shared empty-root session
	discardedSessionDocs  map[string]struct{} // documents approved for discard until their workspace is gone
	themeState
	configWatchCancel       context.CancelFunc
	gitFetchCancel          context.CancelFunc
	portableImportAvailable bool
	portableHostConfigDir   string
	frameDiag               *uiguard.FrameDiag
	release                 releaseLifecycleState
	// setAppearance forces light or dark, or "" the system's; the app's
	// windows follow it.
}

// lspPoolState holds the app's managed built-in and custom language server
// instances, their lifecycle status, and tool installation job state.
type lspPoolState struct {
	lsp          *langserver.Server
	serverEpoch  uint64
	serverEpochs map[*langserver.Server]*ui.Signal[uint64]
	cmakeLSP     *langserver.Server
	cmakeState   langserver.State
	cmakeErr     error
	clangLSP     *langserver.Server
	clangState   langserver.State
	clangErr     error
	swiftLSP     *langserver.Server
	swiftState   langserver.State
	swiftErr     error
	tsLSP        *langserver.Server
	tsState      langserver.State
	tsErr        error
	tsEpoch      uint64
	// customLSPs are the configured language servers, by the index of
	// their config.LSP entry; customStates tracks each one's state.
	customLSPs     map[int]*langserver.Server
	customLSPSpecs []config.LSPConfig
	customCovers   map[int]func(path string) bool
	customStates   map[int]struct {
		state langserver.State
		err   error
	}
	serverJob     bool
	serverJobs    *ui.Signal[int] // bumped as a tool job starts and ends, for the rows showing it
	serverJobName string          // the tool an installation or a removal is of
	serverJobErr  string
	lspState      langserver.State
	lspErr        error
}

// themeState holds the active UI and editor themes.
type themeState struct {
	theme       *ui.Theme
	edTheme     *editor.Theme // a stable object: applyAppearance replaces its contents
	themeDark   bool
	themeAccent style.Color
	themeGen    int // bumped when the themes' contents are replaced
}

const navNone = -1

const (
	navFiles = iota
	navFind
	navGit
	navProblems
	navOutline
	navBookmarks
	navPullRequests
)

// dirState is a directory of the tree: unread until opened.
type dirState struct {
	entries []workspace.Entry
	// nested are each nesting parent's children, the files the nesting
	// rules fold under it, by their paths; nil until entries are read.
	nested  map[string][]string
	loading bool
	loaded  bool
	err     error
	seq     int
	stamp   fileStamp
}

// doc is an open document, one per path, shared by the groups showing
// it: its buffer and how loading it went.
type doc struct {
	activityOnLoad       bool
	path, uri, name      string
	recoveryFallbackPath string
	untitled             bool
	pendingCreate        bool
	stdinStreamPath      string
	stdinCancel          context.CancelFunc
	cache                *draftCache
	saving               bool
	buf                  *editor.Buffer
	colorCache           colorLiteralCache
	docPreviewState

	previewOpened     bool // previewed open: the editor's birth does not take the keyboard
	focusOnLoad       bool // the opener asked the keyboard once its editor exists
	loading           bool
	pendingReload     bool
	forceReload       bool
	loadingVisible    bool
	loadingSeq        uint64
	loadingTimer      stoppableTimer
	err               error
	kind              workspace.Kind
	size              int64
	plain             bool
	gone              bool      // removed or moved away on disk
	seq               int       // of the latest load, so a stale one is dropped
	stamp             fileStamp // the file as last read, to skip reading it again
	lossy             bool      // invalid UTF-8 shown with replacement characters
	bom               bool
	charset           encoding.Charset // resolved encoding for round-trip save
	syntaxEng         *syntaxhl.Engine // bounded highlighting tracker for large docs
	diskText          string
	diskTextOmitted   bool
	expectation       fileobs.Observation // the on-disk bytes this buffer saves against
	conflict          bool
	diskStatus        *ui.Signal[documentDiskStatus]
	lspVersion        uint64
	diagnostics       []editor.Diagnostic
	diagnosticVersion uint64
	diagnosticServer  *langserver.Server
	diagnosticClient  langserver.Client
	diagnosticsRev    *ui.Signal[uint64]
	bufVersion        *ui.Signal[uint64]
	gitBase           *editor.Buffer
	gitChanges        *editor.DiffState
	gitBaseSeq        uint64
	gitBaseKey        string // what the committed version was read for; see loadGitBase
	docBlameState
	docInlayState
	docLinksState
	docFoldState
	baseLang         *editor.Language
	wrappedLang      *editor.Language
	wrappedInlays    bool
	wrappedFold      bool // wrappedLang folds by the server's ranges
	manualLanguage   *editor.Language
	languageManual   bool
	languageRevision *ui.Signal[uint64]
	detectedVersion  uint64
	detectedName     string
	languageChecked  bool
	docLocalHistoryState
	docIndentState
}

type docPreviewState struct {
	video            bool
	image            *ui.Bitmap
	imageZoom        preview.ZoomState
	livePreview      *preview.LivePreviewState
	markdownOptions  *markdown.Options
	markdownPreviews []*markdownPreview
	markdownText     string
	markdownVersion  uint64
	markdownCached   bool
	hex              *hexState
	largeDoc         *largedoc.Document
}

type draftCache struct {
	mu      sync.Mutex
	version uint64
	removed bool
}

// fileStamp tells whether a file changed since it was read.
type fileStamp struct {
	size    int64
	modTime time.Time
}

// defChoices are the definitions a request found, to choose from.
type defChoices struct {
	g             *group
	from          nav.Entry
	enc           string
	locs          []target
	title         string
	navigation    string
	selected      int
	previewEditor *editor.State
	previewPath   string
	buffers       map[string]*editor.Buffer
	collapsed     map[string]bool
}

type target struct {
	name         string
	path         string
	pos          lsp.Position
	preview      []string
	previewStart int
	end          lsp.Position
}

func newApp(cfg *config.Config) *App {
	localHistoryStore, localHistoryErr := localhistory.NewCacheStore()
	a := &App{
		cfg:                    cfg,
		docs:                   map[string]*doc{},
		localHistoryStore:      localHistoryStore,
		localHistoryErr:        localHistoryErr,
		dirs:                   map[string]*dirState{},
		dirsRevision:           ui.NewSignal(uint64(0)),
		scopeEdit:              scopeEditState{revision: ui.NewSignal(uint64(0))},
		editorSettingsRevision: ui.NewSignal(uint64(0)),
		post:                   newPoster(nil),
		host:                   platform.NoDesktop{},
		startLSP:               languages.StartGopls,
		treeRow:                -1,
		sidebarW:               ui.NewSignal[float32](260),
		navigator:              ui.NewSignal(navFiles),
		workspace:              ui.NewSignal(""),
		recentRev:              ui.NewSignal(uint64(0)),
		welcomeNote:            ui.NewSignal(""),
		lspPoolState:           lspPoolState{serverJobs: ui.NewSignal(0)},
		clone:                  newWelcomeClone(),
		sidebarOff:             ui.NewSignal(false),
		titleOpen:              ui.NewSignal(false),
		showWelcome:            ui.NewSignal(false),
		confirm:                ui.NewSignal[*confirmation](nil),
		deleteConfirm:          ui.NewSignal[*confirmation](nil),
		treeOpen:               ui.NewSet[string](),
		quick:                  newQuickOpen(),
		taskList:               ui.NewSignal(-1),
		rightNavigator:         navNone,
		mobile:                 newMobileState(),
		ownsStandaloneSession:  true,
		standaloneSessionDocs:  make(map[string]struct{}),
		discardedSessionDocs:   make(map[string]struct{}),
	}
	if cfg != nil {
		a.removeRecentHook = cfg.AddRecentHook(func() { a.recentRev.Set(a.recentRev.Peek() + 1) })
	}
	if cfg.SidebarWidth >= 160 {
		a.sidebarW.Set(cfg.SidebarWidth)
	}
	a.initLogs()
	a.resetLayout()
	a.mobile.appearance.Set(cfg.Appearance)
	a.mobile.wrap.Set(cfg.SoftWrap)
	a.find.init()
	a.callsInit()
	return a
}

func uriOf(path string) string { return uri.FromPath(path) }

// ----- Navigation -----

// overlayRevision is the signal that remakes the editor's peeks: its
// definition peek and the choices of definitions, references or callers.
func (a *App) overlayRevision() *ui.Signal[uint64] {
	if a.overlayRev == nil {
		a.overlayRev = ui.NewSignal(uint64(0))
	}
	return a.overlayRev
}

// setChoices shows a list of definitions, references or callers over the
// editor, or none, and remakes the peek that shows it.
func (a *App) setChoices(ch *defChoices) {
	if a.choices != ch {
		a.choices = ch
		bumpGitView(a.overlayRevision())
	}
}

// setPeek shows or closes the definition peek in the editor.
func (a *App) setPeek(p *peekState) {
	if a.peek != p {
		a.peek = p
		bumpGitView(a.overlayRevision())
	}
}

// touchOverlay remakes the editor's peeks for a list's content that
// changed in place, as its previews arriving or its chosen row moving.
func (a *App) touchOverlay() {
	bumpGitView(a.overlayRevision())
}

// cancelNav makes the navigation on its way, if any, stale.
func (a *App) cancelNav() {
	a.navSeq++
	if a.navTimer != nil {
		a.navTimer.Stop()
		a.navTimer = nil
	}
	if a.navCancel != nil {
		a.navCancel()
		a.navCancel = nil
	}
	a.setFinding(false, "")
	if a.references.loading {
		a.references.loading = false
		a.references.refreshView()
	}
	a.setChoices(nil)
	a.setPeek(nil)
}

// here is the reading position of the focused group's document.
func (a *App) here() (nav.Entry, bool) {
	path := a.activePath()
	if path == "" {
		return nav.Entry{}, false
	}
	st := a.activeEditor()
	if st == nil {
		return nav.Entry{Path: path}, true
	}
	p := st.CursorPos()
	return nav.Entry{Path: path, Line: p.Line, ByteColumn: p.Col}, true
}

// userOpen opens a file because the user asked, as from the tree.
func (a *App) userOpen(path string) {
	a.cancelNav()
	d := a.openFile(path, nil)
	a.recordSourceOpen(d)
	if d != nil {
		d.previewOpened, d.focusOnLoad = false, false
	}
	a.focusPreview = ""
	if isImagePath(a.activePath()) {
		a.focusPreview = a.activePath()
	}
	if st := a.activeEditor(); st != nil {
		a.focusEditor = st
	}
}

// previewOpen previews path in the focused group. focus asks the
// keyboard for the document once it shows; without it the keyboard stays
// where it is, as in the tree the click came from.
func (a *App) previewOpen(path string, focus ...bool) {
	focusEditor := len(focus) > 0 && focus[0]
	g := a.focus
	path = a.docPath(path)
	if d := a.docs[path]; d != nil {
		path = d.path
	} else if a.root == "" {
		if d := standaloneDocForPath(a, path); d != nil {
			path = d.path
		}
	}
	if p := g.pendingPreview; p != nil {
		if p.doc.path == path {
			return
		}
		a.cancelPendingPreview(g)
	}
	if g.has(path) {
		if focusEditor {
			a.userActivateIn(g, path)
		} else {
			a.activateIn(g, path)
			a.recordSourceOpen(a.docs[path])
		}
		a.focusPreview = ""
		return
	}
	for _, other := range a.groups() {
		if other != g && other.hasDocument(path) {
			if focusEditor {
				a.userOpen(path)
			} else {
				a.recordSourceOpen(a.openIn(other, path, goTo{}))
			}
			a.focusPreview = ""
			return
		}
	}
	old := g.preview
	replaceable := old != ""
	if d := a.docs[tabPath(old)]; d != nil && d.buf != nil && d.buf.Modified() {
		g.preview = ""
		replaceable = false
	}
	at := -1
	if replaceable {
		at = slices.Index(g.order, old)
		if at < 0 {
			replaceable = false
		}
	}
	outgoing := g.active
	a.cancelNav()
	d := a.openInMode(g, path, goTo{}, false)
	a.focusPreview = "" // a single-click preview keeps focus in the tree
	if a.focus != g {
		return
	}
	if d == nil {
		return
	}
	path = d.path
	if d.loading && d.buf == nil && g.has(outgoing) {
		a.recordSourceOpen(d)
		g.pendingPreview = &previewTransition{doc: d, outgoing: outgoing, replaced: old, replaceable: replaceable, focusSeq: g.focusSeq, focusEditor: focusEditor, fromTree: a.suppressReveal > 0}
		if !focusEditor {
			d.previewOpened = true
		}
		return
	}
	if replaceable {
		g.addTab(path, at)
		a.closeTab(g, old)
	} else {
		at = len(g.order)
		if i := slices.Index(g.order, outgoing); i >= 0 {
			at = i + 1
		}
		g.addTab(path, at)
	}
	g.preview = path
	a.activateIn(g, path)
	a.recordSourceOpen(d)
	a.showLoaded(g, d)
	if focusEditor {
		if st := g.eds[path]; st != nil {
			a.focusEditor = st
		} else if d.loading {
			d.focusOnLoad = true
		}
	} else {
		d.previewOpened = true
	}
}

// userActivate switches tabs of the focused group because the user asked.
func (a *App) userActivate(path string) { a.userActivateIn(a.focus, path) }

func (a *App) userActivateIn(g *group, path string) {
	if p := g.pendingPreview; p != nil && p.doc.path == path && !g.has(path) {
		return
	}
	a.term.setLayout(a.term.open, false, a.term.view)
	a.git.diffSeq++
	a.setGitPeek(nil)
	if p := g.pendingPreview; p != nil {
		if p.doc.path == path {
			g.pendingPreview = nil
			g.preview = path
		} else {
			a.cancelPendingPreview(g)
		}
	}
	if path == g.active && g == a.focus {
		return
	}

	a.cancelNav()
	a.activateIn(g, path)
	a.recordActiveTab(g)
	a.focusPreview = ""
	if isImagePath(path) {
		a.focusPreview = path
	}
	if st := g.eds[path]; st != nil {
		a.focusEditor = st
	}
}

func (a *App) goBack() {
	a.setPeek(nil)
	cur, ok := a.here()
	if !ok {
		return
	}
	if to, ok := a.hist.GoBack(cur); ok {
		a.cancelNav()
		a.recordSourceOpen(a.openFile(to.Path, &editor.Pos{Line: to.Line, Col: to.ByteColumn}))
	}
}

func (a *App) goForward() {
	a.setPeek(nil)
	cur, ok := a.here()
	if !ok {
		return
	}
	if to, ok := a.hist.GoForward(cur); ok {
		a.cancelNav()
		a.recordSourceOpen(a.openFile(to.Path, &editor.Pos{Line: to.Line, Col: to.ByteColumn}))
	}
}

// cycleTab activates the tab dir places to the right (1) or left (-1)
// in the focused group.
func (a *App) activateTabNumber(n int) {
	g := a.focus
	if g == nil || n < 1 || len(g.order) == 0 {
		return
	}
	i := n - 1
	if n == 9 {
		i = len(g.order) - 1
	}
	if i < len(g.order) {
		a.userActivate(g.order[i])
	}
}

// findUsages requests references or incoming calls for the focused symbol.
func (a *App) findUsages(callers bool) {
	g := a.focus
	if g == nil {
		return
	}
	a.findUsagesAt(callers, g.caretAnchor, true)
}

func (a *App) findUsagesAt(callers bool, anchor ui.Point, validAnchor bool) {
	g, d, path, buf, pos, ok := a.activeNavContext()
	if !ok || g == nil || buf == nil {
		return
	}
	if d == nil {
		// Active diff view uses in-process static navigation
		if !callers && staticnav.SupportsLanguage(path) {
			snap := buf.Snapshot()
			from := nav.Entry{Path: path, Line: pos.Line, ByteColumn: pos.Col}
			a.startStaticNavigation(g, from, path, snap, pos, staticnav.QueryReferences, "references", 0, a.gen, nil)
		}
		return
	}
	st := a.activeEditor()
	m := a.serverFor(d.path)
	snap := d.buf.Snapshot()
	from := nav.Entry{Path: d.path, Line: pos.Line, ByteColumn: pos.Col}
	version := snap.Version()
	if m == nil {
		if !callers && staticnav.SupportsLanguage(d.path) {
			a.startStaticNavigation(g, from, d.path, snap, pos, staticnav.QueryReferences, "references", 0, a.gen, nil)
			return
		}
		a.note(locales.MsgNoLanguageServerIsConfiguredForThisFile())
		return
	}
	if !a.workspaceTrusted() {
		a.requestTrust(func() { a.findUsagesAt(callers, anchor, validAnchor) })
		if !callers && staticnav.SupportsLanguage(d.path) {
			a.startStaticNavigation(g, from, d.path, snap, pos, staticnav.QueryReferences, "references", 0, a.gen, nil)
		}
		return
	}
	_ = st
	a.term.setLayout(a.term.open, false, a.term.view)
	a.cancelNav()
	ctx, cancel := context.WithTimeout(a.wsCtx, 20*time.Second)
	a.navCancel = cancel
	label := "Finding references…"
	if callers {
		label = "Finding callers…"
	}
	a.setFinding(true, label)
	seq, gen := a.navSeq, a.gen
	a.safeGo("app/app/findUsagesAt", func() {
		defer cancel()
		c, err := m.Get(ctx)
		var locations []lsp.Location
		enc := ""
		if err == nil {
			err = m.Sync(ctx, c, d.uri, snap)
		}
		if err == nil {
			enc = c.Encoding()
			at := lsp.Position{Line: pos.Line, Character: lsp.ColumnToLSP(snap.Line(pos.Line), pos.Col, enc)}
			if callers {
				if client, ok := c.(interface {
					Callers(context.Context, string, lsp.Position) ([]lsp.Location, error)
				}); ok {
					locations, err = client.Callers(ctx, d.uri, at)
				} else {
					err = errors.New("this language server does not support finding callers")
				}
			} else {
				if client, ok := c.(interface {
					References(context.Context, string, lsp.Position) ([]lsp.Location, error)
				}); ok {
					locations, err = client.References(ctx, d.uri, at)
				} else {
					err = errors.New("this language server does not support references")
				}
			}
		}
		targets, skipped := targetsOf(locations)
		a.post.Post(func() {
			if a.gen != gen || a.navSeq != seq {
				return
			}
			a.setFinding(false, "")
			a.navCancel = nil
			if a.docs[d.path] != d || d.buf == nil || d.buf.Version() != version {
				return
			}
			if (err != nil || (len(targets) == 0 && skipped == 0)) && !callers && !errors.Is(err, context.Canceled) && staticnav.SupportsLanguage(d.path) {
				a.startStaticNavigation(g, from, d.path, snap, pos, staticnav.QueryReferences, "references", seq, gen, err)
				return
			}
			if err != nil {
				a.lspFailure(err)
				return
			}
			name := "references"
			if callers {
				name = "callers"
			}
			if len(targets) == 0 {
				if skipped > 0 {
					a.note(locales.MsgResultsAreNotInLocalFiles())
				} else {
					display := referenceTitle(name)
					a.note(locales.Catalog.Format(i18n.Locale(), "msgNoSFound", map[string]any{"name": display}))
				}
				return
			}
			ch := &defChoices{g: g, from: from, enc: enc, locs: targets, title: name}
			a.setChoices(ch)
			a.setGitPeek(nil)
			a.loadRelatedPreviews(ch)
		})
	})
}

func (a *App) loadRelatedPreviews(ch *defChoices) {
	// Snapshots preserve unsaved edits without reading editor state in a worker.
	snapshots := make(map[string]editor.Snapshot)
	for _, t := range ch.locs {
		path := a.docPath(t.path)
		if d := a.docs[path]; d != nil && d.buf != nil {
			snapshots[t.path] = d.buf.Snapshot()
		}
	}
	targets := slices.Clone(ch.locs)
	ctx, gen := a.wsCtx, a.gen
	a.safeGo("app/app/loadRelatedPreviews", func() {
		files := make(map[string][]string)
		buffers := make(map[string]*editor.Buffer)
		for i := range targets {
			if ctx.Err() != nil {
				return
			}
			t := &targets[i]
			if snap, ok := snapshots[t.path]; ok {
				if buffers[t.path] == nil {
					buffers[t.path] = editor.NewBuffer(snap.String())
					buffers[t.path].SetLanguage(languageFor(t.path, snap.Line(0)))
				}
				if t.pos.Line >= 0 && t.pos.Line < snap.LineCount() {
					t.previewStart = max(0, t.pos.Line-2)
					for line := t.previewStart; line < min(snap.LineCount(), t.pos.Line+3); line++ {
						t.preview = append(t.preview, snap.Line(line))
					}
				}
				continue
			}
			lines, ok := files[t.path]
			if !ok {
				if f, err := workspace.ReadFile(t.path); err == nil && f.Kind == workspace.Text {
					lines = strings.Split(f.Text, "\n")
					buffers[t.path] = editor.NewBuffer(f.Text)
					buffers[t.path].SetLanguage(languageFor(t.path, f.Text))
				}
				files[t.path] = lines
			}
			if t.pos.Line >= 0 && t.pos.Line < len(lines) {
				t.previewStart = max(0, t.pos.Line-2)
				t.preview = slices.Clone(lines[t.previewStart:min(len(lines), t.pos.Line+3)])
			}
		}
		a.post.Post(func() {
			if a.gen != gen {
				return
			}
			if a.choices != ch {
				// The list left the peek: a pinned run may still own it.
				run := a.references.activeRun()
				if run == nil || run.choices != ch {
					return
				}
			}
			ch.locs = targets
			ch.buffers = buffers
			a.selectRelated(ch, ch.selected)
			if a.choices == ch {
				a.touchOverlay()
			}
		})
	})
}

func (a *App) selectRelated(ch *defChoices, index int) {
	if index < 0 || index >= len(ch.locs) {
		return
	}
	defer func() {
		if a.choices == ch {
			a.touchOverlay()
		}
	}()
	ch.selected = index
	t := ch.locs[index]
	buf := ch.buffers[t.path]
	if buf == nil {
		ch.previewEditor = nil
		ch.previewPath = ""
		return
	}
	if ch.previewEditor == nil || ch.previewPath != t.path {
		label := "Reference code preview"
		if ch.title == "definitions" {
			label = "Definition code preview"
		}
		if ch.navigation != "" {
			label = navigationText(ch.navigation, "Preview")
		}
		ch.previewEditor = &editor.State{Buffer: buf, ReadOnly: true, Label: label, Theme: a.edTheme}
		a.applyEditorPrefs(ch.previewEditor)
		ch.previewPath = t.path
	}
	line := min(max(t.pos.Line, 0), buf.LineCount()-1)
	col := lsp.ColumnFromLSP(buf.Line(line), t.pos.Character, ch.enc)
	ch.previewEditor.LineBackgrounds = []editor.LineBackground{{First: line, Last: line, Color: a.colors().Pill}}
	ch.previewEditor.GoTo(editor.Pos{Line: line, Col: col})
	if t.end.Line == t.pos.Line && t.end.Character > t.pos.Character {
		end := lsp.ColumnFromLSP(buf.Line(line), t.end.Character, ch.enc)
		ch.previewEditor.TextBackgrounds = []editor.TextBackground{{Start: buf.Offset(editor.Pos{Line: line, Col: col}), End: buf.Offset(editor.Pos{Line: line, Col: end}), Color: a.colors().Match}}
	} else {
		ch.previewEditor.TextBackgrounds = nil
	}
}
