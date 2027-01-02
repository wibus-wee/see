package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/filenesting"
	"see/internal/git"
	"see/internal/langserver"
	"see/internal/languages"
	"see/internal/nav"
	"see/internal/workspace"
	"see/locales"
)

// activePath is the focused group's active document.
func (a *App) activePath() string {
	if isDiffTab(a.focus.active) {
		return ""
	}
	return tabPath(a.focus.active)
}

// activeEditor is the editor of the focused group's active document.
func (a *App) activeEditor() *editor.State {
	if isMarkdownTab(a.focus.active) {
		return nil
	}
	return a.focus.eds[a.focus.active]
}

// ----- Workspace -----

// openFolderDialog asks for a folder, off the UI thread, and opens it.
func (a *App) openFolderDialog() {
	pick := a.host.PickFolder
	a.safeGo("app/app/openFolderDialog", func() {
		p, err := pick()
		a.post.Post(func() {
			switch {
			case err != nil:
				a.fail(locales.MsgCouldNotShowTheFolderDialog() + err.Error())
			case p != "":
				a.openProject(p)
			}
		})
	})
}

func (a *App) addWorkspaceFolderDialog() {
	if a.find.replacing || !a.multiRootWorkspacesEnabled() {
		return
	}
	pick := a.host.PickFolder
	a.safeGo("app/app/addWorkspaceFolderDialog", func() {
		p, err := pick()
		a.post.Post(func() {
			switch {
			case err != nil:
				a.fail(locales.MsgCouldNotShowTheFolderDialog() + err.Error())
			case p != "":
				a.addWorkspaceFolder(p)
			}
		})
	})
}

func (a *App) addWorkspaceFolder(path string) {
	if a.find.replacing || !a.multiRootWorkspacesEnabled() {
		return
	}
	root, err := workspace.CanonicalRoot(path)
	if err != nil {
		a.fail(locales.MsgCouldNotOpen() + path + ": " + describeErr(err))
		return
	}
	var folders []workspace.Folder
	if a.isCodeWorkspace() {
		folders, err = workspace.AddCodeWorkspaceFolder(a.workspaceID, workspace.Folder{Path: root, Name: filepath.Base(root)})
		if err != nil {
			a.fail(workspaceUpdateFailed(a.workspaceID, err))
			return
		}
	} else {
		for _, folder := range a.workspaceFolders {
			if folder.Path == root {
				return
			}
		}
		workspaceFile, created, convertErr := a.plainWorkspaceFile(a.workspaceFolders)
		if convertErr != nil {
			a.fail(locales.MsgCouldNotOpen() + workspaceFile + ": " + describeErr(convertErr))
			return
		}
		folders = nil
		for _, existing := range a.workspaceFolders {
			folders, err = workspace.AddCodeWorkspaceFolder(workspaceFile, existing)
			if err != nil {
				break
			}
		}
		if err == nil {
			folders, err = workspace.AddCodeWorkspaceFolder(workspaceFile, workspace.Folder{Path: root, Name: filepath.Base(root)})
		}
		if err != nil {
			if created {
				_ = os.Remove(workspaceFile)
			}
			a.fail(workspaceUpdateFailed(workspaceFile, err))
			return
		}
		a.adoptCodeWorkspace(workspaceFile)
	}
	a.syncWorkspaceFolders(folders)
}

// plainWorkspaceFile chooses or creates the VS Code workspace file a plain
// folder becomes when it gains a second root. An existing sibling that already
// contains the first root is reused; unrelated files are never overwritten.
func (a *App) plainWorkspaceFile(folders []workspace.Folder) (string, bool, error) {
	if len(a.workspaceFolders) == 0 {
		return "", false, errors.New("workspace has no folders")
	}
	first := a.workspaceFolders[0]
	base := filepath.Base(first.Path)
	for i := 0; i < 100; i++ {
		name := base
		if i > 0 {
			name += fmt.Sprintf("-%d", i+1)
		}
		candidate := filepath.Join(filepath.Dir(first.Path), name+".code-workspace")
		if _, err := os.Stat(candidate); errors.Is(err, fs.ErrNotExist) {
			if err := workspace.WriteNewCodeWorkspace(candidate, folders); err != nil {
				return candidate, false, err
			}
			return candidate, true, nil
		}
		parsed, err := workspace.ReadCodeWorkspace(candidate)
		if err == nil {
			for _, folder := range parsed.Folders {
				if folder.Path == first.Path {
					return candidate, false, nil
				}
			}
		}
	}
	return "", false, errors.New("no available workspace file name")
}

func (a *App) adoptCodeWorkspace(workspaceFile string) {
	if a.workspaceID == workspaceFile {
		return
	}
	old := a.workspaceID
	a.workspaceID = workspaceFile
	a.moveWindowSessionSlot(old, workspaceFile)
	a.workspaceChanged = false
	if a.cfg.Workspaces != nil {
		if session, ok := a.cfg.Workspaces[old]; ok {
			if _, exists := a.cfg.Workspaces[workspaceFile]; !exists {
				session.Folders = nil
				a.cfg.Workspaces[workspaceFile] = session
			}
		}
	}
	a.cfg.AddRecent(workspaceFile)
	a.cfg.LastWorkspace = workspaceFile
	if parsed, err := workspace.ReadCodeWorkspace(workspaceFile); err == nil {
		a.applyWorkspaceSettings(parsed.Settings)
	}
	a.host.SetTitle(a.workspaceTitle())
	a.startWorkspaceFileWatch()
}

func (a *App) removeWorkspaceFolder(path string) {
	if a.find.replacing || len(a.workspaceFolders) <= 1 || !a.isWorkspaceFolder(path) {
		return
	}
	var folders []workspace.Folder
	if a.isCodeWorkspace() {
		var err error
		folders, err = workspace.RemoveCodeWorkspaceFolder(a.workspaceID, path)
		if err != nil {
			a.fail(workspaceUpdateFailed(a.workspaceID, err))
			return
		}
	} else {
		for _, folder := range a.workspaceFolders {
			if folder.Path != path {
				folders = append(folders, folder)
			}
		}
	}
	a.syncWorkspaceFolders(folders)
}

func (a *App) isCodeWorkspace() bool {
	return strings.EqualFold(filepath.Ext(a.workspaceID), ".code-workspace")
}

func (a *App) syncWorkspaceFolders(folders []workspace.Folder) {
	if slices.EqualFunc(a.workspaceFolders, folders, func(a, b workspace.Folder) bool { return a == b }) {
		return
	}
	previous := make(map[string]bool, len(a.workspaceFolders))
	next := make(map[string]bool, len(folders))
	for _, folder := range a.workspaceFolders {
		previous[folder.Path] = true
	}
	for _, folder := range folders {
		next[folder.Path] = true
	}
	for root := range previous {
		if next[root] {
			continue
		}
		if cancel := a.watchCancels[root]; cancel != nil {
			cancel()
			delete(a.watchCancels, root)
		}
		a.watchers.remove(watchKindWorkspace, root)
		delete(a.ignored, root)
		a.treeOpen.Delete(root)
	}
	a.workspaceFolders = slices.Clone(folders)
	a.reloadFolderSettings()
	a.reloadProjectGrammars()
	a.workspaceChanged = !a.isCodeWorkspace()
	a.root = folders[0].Path
	a.workspace.Set(a.root)
	a.realRoot = a.root
	if resolved, err := filepath.EvalSymlinks(a.root); err == nil {
		a.realRoot = resolved
	}
	a.refreshDiscoveredTasks()
	for dir := range a.dirs {
		if a.workspaceRootForPath(dir) == "" {
			delete(a.dirs, dir)
		}
	}
	if a.ignored == nil {
		a.ignored = map[string]*git.Ignored{}
	}
	for _, folder := range folders {
		if !previous[folder.Path] {
			a.loadDir(folder.Path)
			a.startWatchFolder(folder.Path)
		}
		if len(folders) > 1 || a.isCodeWorkspace() {
			a.treeOpen.Add(folder.Path)
		}
	}
	a.workspaceRootsEpoch++
	a.invalidateQuickFiles()
	a.filter.forQuery, a.filter.tree, a.filter.roots = "", nil, nil
	a.runFind()
	a.refreshGitDiscovery()
	if !a.workspaceTrusted() {
		a.enforceTrust()
	} else {
		a.trustState.knownTrusted = true
		a.syncTrustBanner()
		a.stopLanguageServers()
		a.initLanguageServers()
		a.openServerDocuments(nil)
		if a.navigator.Get() == navProblems && !a.sidebarOff.Get() {
			a.problems.started, a.problems.starting = false, 0
			a.startProjectDiagnostics()
		}
	}
	a.saveConfig()
}

// openWorkspace closes the current workspace and opens dir: its first
// level of entries loads in the background, and nothing else is read
// until the user opens it.
func (a *App) openWorkspace(dir string) {
	workspaceID, err := filepath.Abs(dir)
	if err != nil {
		a.welcomeNote.Set(locales.Catalog.Format(i18n.Locale(), "msgCouldNotOpenSPath", map[string]any{"path": dir, "reason": describeErr(err)}))
		return
	}
	workspaceID = filepath.Clean(workspaceID)
	var folders []workspace.Folder
	var settings workspace.Settings
	isCodeWorkspace := strings.EqualFold(filepath.Ext(workspaceID), ".code-workspace")
	if isCodeWorkspace {
		if !a.multiRootWorkspacesEnabled() {
			err = errors.New(locales.WorkspaceRequiresBeta())
		} else {
			var parsed *workspace.CodeWorkspace
			parsed, err = workspace.ReadCodeWorkspace(workspaceID)
			if err == nil {
				folders, settings = parsed.Folders, parsed.Settings
			}
		}
	} else {
		var root string
		root, err = workspace.CanonicalRoot(workspaceID)
		if err == nil {
			workspaceID = root
			folders = []workspace.Folder{{Path: root, Name: filepath.Base(root)}}
		}
	}
	var skippedFolders []skippedWorkspaceFolder
	if err == nil && !isCodeWorkspace {
		if saved := a.cfg.Workspaces[workspaceID]; a.multiRootWorkspacesEnabled() && len(saved.Folders) > 0 {
			persisted, skipped := loadSavedWorkspaceFolders(saved.Folders)
			skippedFolders = skipped
			if len(persisted) > 0 {
				folders = ensurePrimaryWorkspaceFolder(persisted, workspaceID)
			}
		}
		if len(folders) == 0 {
			err = errors.New("workspace has no folders")
		}
	}
	if err != nil {
		a.welcomeNote.Set(locales.Catalog.Format(i18n.Locale(), "msgCouldNotOpenSPath", map[string]any{"path": dir, "reason": describeErr(err)}))
		if errors.Is(err, fs.ErrNotExist) && slices.Contains(a.cfg.Recent, dir) {
			a.cfg.RemoveRecent(dir)
			a.saveConfig()
		}
		return
	}
	if a.guardDirtyAll(func() { a.openWorkspace(workspaceID) }) {
		return
	}
	a.closeWorkspace()
	a.workspaceID = workspaceID
	a.workspaceFolders = folders
	a.reloadFolderSettings()
	a.workspaceSettings = normalizedWorkspaceSettings(settings)
	a.workspaceChanged = !isCodeWorkspace && a.multiRootWorkspacesEnabled() && len(a.cfg.Workspaces[workspaceID].Folders) > 0 && len(skippedFolders) == 0
	a.workspaceRootsEpoch++
	a.invalidateQuickFiles()
	a.root = folders[0].Path
	a.workspace.Set(a.root)
	a.realRoot = a.root
	if r, err := filepath.EvalSymlinks(a.root); err == nil {
		a.realRoot = r
	}
	a.refreshDiscoveredTasks()
	a.welcomeNote.Set("")
	a.showWelcome.Set(false)
	a.wsCtx, a.wsCancel = context.WithCancel(context.Background())
	a.trustState.knownTrusted = a.workspaceTrusted()
	a.syncTrustBanner()
	a.initLanguageServers()
	for _, folder := range folders {
		a.loadDir(folder.Path)
		if len(folders) > 1 || a.isCodeWorkspace() {
			a.treeOpen.Add(folder.Path)
		}
	}
	a.startWatch()
	if a.cfg == nil || a.cfg.Modules.GitEnabled() {
		a.startGit()
	}
	a.claimWindowSessionSlot()
	a.restoreSession()
	if a.navigator.Get() == navProblems && !a.sidebarOff.Get() {
		a.startProjectDiagnostics()
	}
	a.windowWidth, a.windowHeight = a.workspaceSizeForWindow()
	a.host.SetWorkspaceSize(a.windowWidth, a.windowHeight)
	a.cfg.LastWorkspace = workspaceID
	a.cfg.AddRecent(workspaceID)
	a.saveConfig()
	if len(skippedFolders) > 0 {
		a.warnSkippedWorkspaceFolders(skippedFolders)
	}
	a.host.SetTitle(a.workspaceTitle())
	if mobileUI {
		a.mobile.reset(a.root)
	}
}

func (a *App) initLanguageServers() {
	defer a.bumpActivity()
	if mobileUI || (a.cfg != nil && !a.cfg.Modules.LSPEnabled()) {
		a.lsp = nil
		a.lspState, a.lspErr = langserver.Off, nil
		return
	}
	a.serverEpoch++
	gen, epoch, root := a.gen, a.serverEpoch, a.root
	folders := lspWorkspaceFolders(a.workspaceFolders)
	a.lsp = langserver.New(langserver.Options{
		Name:    "gopls",
		Root:    root,
		Folders: folders,
		Start:   a.startLSP(a.serverLog("gopls")),
		OnState: func(s langserver.State, err error) {
			a.post.Post(func() {
				if a.gen == gen && a.serverEpoch == epoch {
					a.onServerState(a.lsp, "gopls", s, err, true)
				}
			})
		},
		OnDiagnostics: a.diagnosticsHandler(gen),
		Logf:          a.serverLog("gopls"),
	})
	a.serverEpochSignal(a.lsp)
	a.wireApplyEdit(a.lsp)
	a.resetTypeScriptServer()
	a.clangLSP = languages.NewClangdServer(root, folders, func(s langserver.State, err error) {
		a.post.Post(func() {
			if a.gen == gen && a.serverEpoch == epoch {
				a.onServerState(a.clangLSP, "clangd", s, err, true)
			}
		})
	}, a.diagnosticsHandler(gen), a.serverLog("clangd"))
	a.swiftLSP = languages.NewSwiftServer(root, folders, func(s langserver.State, err error) {
		a.post.Post(func() {
			if a.gen == gen && a.serverEpoch == epoch {
				a.onServerState(a.swiftLSP, "sourcekit-lsp", s, err, true)
			}
		})
	}, a.diagnosticsHandler(gen), a.serverLog("sourcekit-lsp"))
	a.cmakeLSP = languages.NewCMakeServer(root, folders, func(s langserver.State, err error) {
		a.post.Post(func() {
			if a.gen == gen && a.serverEpoch == epoch {
				a.onServerState(a.cmakeLSP, "cmake-language-server", s, err, true)
			}
		})
	}, a.diagnosticsHandler(gen), a.serverLog("cmake-language-server"))
	a.serverEpochSignal(a.clangLSP)
	a.serverEpochSignal(a.swiftLSP)
	a.serverEpochSignal(a.cmakeLSP)
	a.wireApplyEdit(a.clangLSP)
	a.wireApplyEdit(a.swiftLSP)
	a.wireApplyEdit(a.cmakeLSP)
	a.customLSPSpecs = languages.ConfiguredSpecs(a.cfg.LSP)
	a.customLSPs = map[int]*langserver.Server{}
	a.customCovers = map[int]func(string) bool{}
	a.customStates = map[int]struct {
		state langserver.State
		err   error
	}{}
	for i, spec := range a.customLSPSpecs {
		a.customCovers[i] = languages.ConfiguredCovers(spec)
		a.customLSPs[i] = a.newCustomLanguageServer(spec, root, folders, gen, epoch)
		a.serverEpochSignal(a.customLSPs[i])
	}
}

// closeWorkspace forgets the workspace: its tabs, caches, searches, watch
// and language server.
func (a *App) closeWorkspace() {
	a.createEntry = nil
	a.renameEntry = nil
	a.cancelRename()
	a.deleteConfirm.Set(nil)
	// Persist the session before throwing its documents away. When a sibling
	// window remains open on the same workspace, drop only this window's slot
	// so active siblings keep their layouts intact.
	if a.root != "" && a.hasSiblingWindowOnWorkspace() {
		a.closeWorkspaceSessionSlot()
	} else {
		a.saveConfig()
		releaseWindowSessionSlot(a)
		a.windowSessionID = ""
	}
	a.regexPlayground = nil
	bumpGitView(a.regexToolRevision)
	a.regexToolWindow.resetWorkspace()
	a.rightSidebar.stopFollowing()
	a.rightSidebar = rightSidebarState{}
	a.setRightNavigator(navNone)
	bumpGitView(a.rightSidebarLayoutRev)
	for _, g := range a.groups() {
		a.cancelPendingPreview(g)
	}
	a.gen++
	a.workspaceRootsEpoch++
	a.invalidateQuickFiles()
	if a.wsCancel != nil {
		a.wsCancel()
	}
	a.clearGitHubClient()
	a.cancelNav()
	a.endTabCycle()
	a.taskCoordinator.resetForBoundary(a.taskList)
	a.closeTerminals()
	for _, g := range a.groups() {
		for path := range g.videos {
			g.closeVideo(path)
		}
	}
	a.stopLanguageServers()
	a.root, a.realRoot, a.workspaceID = "", "", ""
	a.workspace.Set("")
	a.workspaceFolders, a.workspaceChanged = nil, false
	a.workspaceSettings = workspace.Settings{}
	a.folderSettings = nil
	a.offeredNests = nil
	a.watchCancels = nil
	a.workspaceFileStamp = fileStamp{}
	a.recents = nil
	a.dirs = map[string]*dirState{}
	a.treeOpen.Clear()
	a.treeRow = -1
	a.callsStop()
	a.callsInit()
	a.reveal = ""
	a.filter = treeFilter{}
	for _, d := range a.docs {
		a.closeDocResources(d)
	}
	a.docs = map[string]*doc{}
	a.closed = nil
	a.resetLayout()
	a.releaseWaitApp()
	a.hist.Clear()
	a.setChoices(nil)
	a.setPeek(nil)
	a.setCodeActions(nil)
	a.resetTrustStateForWorkspace()
	a.lspState, a.lspErr = langserver.Off, nil
	a.watchers.clearWorkspace()
	a.closeBranchPicker()
	a.stopWorkspaceAsyncState()
	pickerVisible := a.git.picker.visible
	a.git = gitState{}
	a.git.picker.visible = pickerVisible
	a.ignored = nil
	a.feedback.events = nil
	a.hover = hoverState{}
	a.find.reset()
	a.closeQuickOpen()
	a.quick = quickOpen{open: a.quick.open, input: a.quick.input, revision: a.quick.revision}
	a.problems = problemsState{}
	a.bookmarksUI = bookmarksState{}
	a.bookmarks = nav.Bookmarks{}
	releaseStandalonePaths(a)
	a.standaloneSessionDocs = make(map[string]struct{})
	a.discardedSessionDocs = make(map[string]struct{})
	a.host.SetTitle(appName())
	if mobileUI {
		a.mobile.reset("")
	}
}

// saveConfigSoon saves the settings once they stop changing for a
// moment, as while the sidebar's divider is dragged.
func (a *App) saveConfigSoon() {
	if a.restoringSession {
		return
	}
	if a.saveTimer != nil {
		a.saveTimer.Stop()
	}
	a.saveTimer = time.AfterFunc(500*time.Millisecond, func() { a.post.Post(a.saveConfig) })
}

var configSaveMu sync.Mutex

func (a *App) saveConfig() {
	// All windows share Config. Keep capture-and-save atomic so standalone
	// windows can merge their recovery entries without losing one another's.
	configSaveMu.Lock()
	if a.saveTimer != nil {
		a.saveTimer.Stop()
		a.saveTimer = nil
	}
	if !a.restoringSession {
		a.captureSession()
	}
	err := a.cfg.Save()
	configSaveMu.Unlock()
	if err != nil {
		a.logErrorf("saving settings: %v", err)
		a.fail(locales.MsgCouldNotSaveSettings() + err.Error())
	}
}

// loadDir reads a directory's entries in the background.
func (a *App) loadDir(dir string) {
	d := a.dirs[dir]
	if d == nil {
		d = &dirState{}
		a.dirs[dir] = d
	}
	if d.loading {
		return
	}
	d.loading = true
	d.seq++
	seq, gen, ctx := d.seq, a.gen, a.wsCtx
	if ctx == nil {
		ctx = context.Background()
	}
	a.safeGo("app/app/loadDir", func() {
		es, err := workspace.ReadDir(ctx, dir)
		var stamp fileStamp
		if err == nil {
			if fi, serr := os.Stat(dir); serr == nil {
				stamp = fileStamp{fi.Size(), fi.ModTime()}
			}
		}
		a.post.Post(func() {
			if a.gen != gen || a.dirs[dir] != d || d.seq != seq {
				return
			}
			d.loading = false
			defer a.filter.refreshView()
			defer bumpGitView(a.dirsRevision)
			if err != nil {
				d.err = err
				return
			}
			d.entries, d.err, d.loaded, d.stamp = es, nil, true, stamp
			a.computeNested(d, dir)
		})
	})
}

// children lists a tree item's children: nil for a file, an empty list
// for a closed directory, and for an open one its entries, or a
// placeholder while they load or when reading them failed. Opening a
// directory is what reads it.
func (a *App) children(p string) []string {
	if a.filtering() {
		return a.filter.tree[p]
	}
	if isPlaceholder(p) {
		return nil
	}
	if e, ok := a.entry(p); !ok || !e.Dir {
		if ok && !e.Dir {
			// A file the nesting rules give children is expandable,
			// as a folder is; the outline shows them while it is open.
			if d := a.dirs[filepath.Dir(p)]; d != nil {
				if kids := d.nested[p]; len(kids) > 0 {
					return kids
				}
			}
		}
		return nil
	}
	d := a.dirs[p]
	if !a.treeOpen.Has(p) {
		if d != nil && d.loaded {
			return a.entryPaths(d)
		}
		return []string{}
	}
	if d == nil || (!d.loaded && !d.loading && d.err == nil) {
		a.loadDir(p)
		d = a.dirs[p]
	}
	if !d.loaded {
		if d.err != nil {
			return a.withEntryPrompt(p, []string{p + errorSuffix})
		}
		return a.withEntryPrompt(p, []string{p + loadingSuffix})
	}
	out := a.entryPaths(d)
	if d.err != nil {
		out = append(out, p+errorSuffix) // a refresh failed: keep the old list
	}
	return a.withEntryPrompt(p, out)
}

func (a *App) entryPaths(d *dirState) []string {
	nestedChild := map[string]bool{}
	for _, kids := range d.nested {
		for _, k := range kids {
			nestedChild[k] = true
		}
	}
	out := make([]string, 0, len(d.entries))
	for _, e := range d.entries {
		// A nested workspace root is owned by its own top-level branch. Showing
		// it inside the enclosing root too would give one filesystem node two
		// tree identities and duplicate every scan under it.
		if a.isWorkspaceFolder(e.Path) {
			continue
		}
		if !a.hiddenPath(e.Path) && !nestedChild[e.Path] {
			out = append(out, e.Path)
		}
	}
	return out
}

// computeNested groups the directory's files under their parents, by the
// rules in force: a component's tests and styles, a manifest's lockfile.
func (a *App) computeNested(d *dirState, dir string) {
	names := make([]string, 0, len(d.entries))
	byName := map[string]workspace.Entry{}
	for _, e := range d.entries {
		if e.Dir || a.hiddenPath(e.Path) {
			continue
		}
		names = append(names, e.Name)
		byName[e.Name] = e
	}
	mode, expand, patterns := a.nestingSettings(dir)
	d.nested = map[string][]string{}
	for child, parent := range a.nestedFiles(names, mode, patterns) {
		pe, ce := byName[parent], byName[child]
		if pe.Path == "" || ce.Path == "" {
			continue
		}
		d.nested[pe.Path] = append(d.nested[pe.Path], ce.Path)
	}
	if a.nestExpands(expand) {
		a.openNests(d)
	}
	if filepath.Dir(a.reveal) == dir {
		a.expandRevealNest(a.reveal)
	}
}

// nestedFiles groups a directory's filenames under their parents with the
// rules in force. A project's explorer.fileNesting.patterns win over the
// setting's tier, and an explicit off on either side wins over both: hiding a
// file the project meant to see is the mistake worth guarding against.
func (a *App) nestedFiles(names []string, mode filenesting.Mode, patterns map[string]string) map[string]string {
	if mode == filenesting.Off {
		return nil
	}
	if len(patterns) > 0 {
		return filenesting.FromPatterns(names, patterns)
	}
	return filenesting.Parents(names, mode)
}

// nestingSettings resolves the rules in force in dir: the tier the setting
// picks, a project's say on whether files nest at all and whether nests open,
// and its own patterns where it lists any. A folder's own .vscode settings
// come over the workspace file's, as VS Code resolves its settings.
func (a *App) nestingSettings(dir string) (filenesting.Mode, *bool, map[string]string) {
	folder := a.folderSettings[a.workspaceRootForPath(dir)]
	enabled, expand, patterns := folder.FileNestingEnabled, folder.FileNestingExpand, folder.FileNestingPatterns
	if enabled == nil {
		enabled = a.workspaceSettings.FileNestingEnabled
	}
	if expand == nil {
		expand = a.workspaceSettings.FileNestingExpand
	}
	if len(patterns) == 0 {
		patterns = a.workspaceSettings.FileNestingPatterns
	}
	mode := filenesting.Related
	switch a.cfg.FileNesting {
	case "off":
		mode = filenesting.Off
	case "full":
		mode = filenesting.Full
	}
	if enabled != nil && !*enabled {
		mode = filenesting.Off
	}
	return mode, expand, patterns
}

// nestExpands reports whether a nest opens as it appears, the project's say
// over the setting's.
func (a *App) nestExpands(project *bool) bool {
	if project != nil {
		return *project
	}
	return a.cfg.FileNestingExpanded()
}

// openNests shows the nests of a directory the first time it lists them, so a
// nested file is in the tree rather than a chevron away. A nest the user
// closed stays closed: only one never offered opens.
func (a *App) openNests(d *dirState) {
	if len(d.nested) == 0 {
		return
	}
	if a.offeredNests == nil {
		a.offeredNests = map[string]bool{}
	}
	for parent := range d.nested {
		if a.offeredNests[parent] {
			continue
		}
		a.offeredNests[parent] = true
		a.treeOpen.Add(parent)
	}
}

// reloadFolderSettings reads each workspace folder's own .vscode settings. A
// project carries its nesting rules with it, and its silence about them stays
// See's to fill.
func hasFolderSettings(s workspace.Settings) bool {
	return s.FileNestingEnabled != nil || s.FileNestingExpand != nil || len(s.FileNestingPatterns) > 0 ||
		len(s.FilesExclude) > 0 || len(s.FilesExcludeWhen) > 0 ||
		len(s.SearchExclude) > 0 || len(s.SearchExcludeWhen) > 0 ||
		len(s.FilesWatcherExclude) > 0 || len(s.FilesWatcherExcludeWhen) > 0 ||
		s.SearchUseIgnoreFiles != nil || s.SearchUseGlobalIgnoreFiles != nil || s.SearchUseParentIgnoreFiles != nil ||
		s.ExplorerExcludeGitIgnore || len(s.DisallowedFields) > 0
}

func (a *App) reloadFolderSettings() {
	a.folderSettings = map[string]workspace.Settings{}
	a.repoSettingDiagnostics = nil
	for _, folder := range a.workspaceFolders {
		s := workspace.ReadFolderSettings(folder.Path)
		if len(s.DisallowedFields) > 0 {
			diag := fmt.Sprintf("security: ignored disallowed repository configuration keys in %s: %s",
				filepath.Join(folder.Path, ".vscode", "settings.json"),
				strings.Join(s.DisallowedFields, ", "))
			a.repoSettingDiagnostics = append(a.repoSettingDiagnostics, diag)
			a.logf("%s", diag)
		}
		if hasFolderSettings(s) {
			a.folderSettings[folder.Path] = s
		}
	}
}

// regroup works out the nesting of every directory listed again, so a rule
// that changed shows without reading the folders from disk.
func (a *App) regroup() {
	for dir, d := range a.dirs {
		if d.loaded {
			a.computeNested(d, dir)
		}
	}
}

// nestingSettingChanged applies a new nesting setting to what is on screen.
func (a *App) nestingSettingChanged() {
	a.regroup()
	a.settingsChanged()
}

func (a *App) hiddenPath(p string) bool {
	if !filepath.IsAbs(p) {
		p = filepath.Join(a.root, p)
	}
	root := a.workspaceRootForPath(p)
	if root == "" {
		return false
	}
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	if a.cfg == nil {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		for _, name := range strings.Split(a.cfg.HiddenNames, ",") {
			if name = strings.TrimSpace(name); name != "" && part == name {
				return true
			}
		}
	}
	slashRel := filepath.ToSlash(rel)
	settings := a.settingsForRoot(root)
	filesRules := workspaceExcludeRules{patterns: settings.FilesExclude, clauses: settings.FilesExcludeWhen}
	excepted := workspace.ExceptedWithSiblings(filesRules.patterns, filesRules.clauses, slashRel, siblingChecker(root))
	info, statErr := os.Stat(p)
	isDir := statErr == nil && info.IsDir()
	if root != "" && excludedByRules(filesRules, root, slashRel) {
		if isDir && workspace.ExceptionMayReveal(exceptionRevealPatterns(filesRules), slashRel) {
			return false
		}
		return true
	}
	return settings.ExplorerExcludeGitIgnore && !excepted && (a.gitIgnores(p) || nestedGitIgnored(root, slashRel, isDir))
}

const (
	loadingSuffix = "\x00loading"
	errorSuffix   = "\x00error"
	entrySuffix   = "\x00new-entry"
)

func isPlaceholder(p string) bool {
	return strings.HasSuffix(p, loadingSuffix) || strings.HasSuffix(p, errorSuffix) || strings.HasSuffix(p, entrySuffix)
}

// entry finds the tree entry of a path in its loaded parent.
func (a *App) entry(p string) (workspace.Entry, bool) {
	if a.isWorkspaceFolder(p) {
		return workspace.Entry{Name: a.workspaceFolderLabel(p), Path: p, Dir: true}, true
	}
	d := a.dirs[filepath.Dir(p)]
	if d == nil {
		return workspace.Entry{}, false
	}
	for _, e := range d.entries {
		if e.Path == p {
			return e, true
		}
	}
	return workspace.Entry{}, false
}

// retryDir reads a directory that failed to read, again; one the state
// of which is gone by now is read afresh.
func (a *App) retryDir(dir string) {
	if d := a.dirs[dir]; d != nil {
		d.loading = false
	}
	a.loadDir(dir)
	a.filter.refreshView()
}

// refreshDir reads a loaded directory again, as after a change on disk.
func (a *App) refreshDir(dir string) {
	if d := a.dirs[dir]; d != nil && (d.loaded || d.err != nil) {
		d.loading = false
		a.loadDir(dir)
	}
}

// refreshAll reads every loaded directory and open document again, for
// when watching is not possible, and restarts any failed watchers.
func (a *App) refreshAll() {
	a.retryFailedWatchers()
	a.refreshGitForUser()
	a.invalidateHover()
	for dir := range a.dirs {
		a.refreshDir(dir)
	}
	for _, d := range a.docs {
		if !d.untitled {
			a.reloadDoc(d)
		}
	}
	a.quick.files, a.quick.err = nil, nil // listed again when next opened
	a.quick.scanGen++
	a.filter.forQuery, a.filter.tree, a.filter.roots = "", nil, nil
}

// revealInTree opens the directories above p and chooses its row.
func (a *App) revealInTree(p string) {
	if a.suppressReveal > 0 {
		return
	}
	if a.root == "" || !a.withinWorkspace(p) || a.isWorkspaceFolder(p) {
		return
	}
	root := a.workspaceRootForPath(p)
	a.treeOpen.Add(root)
	for dir := filepath.Dir(p); dir != root && workspace.Within(root, dir); dir = filepath.Dir(dir) {
		a.treeOpen.Add(dir)
	}
	a.reveal = p
	a.expandRevealNest(p)
	a.filter.refreshView()
}

func (a *App) expandRevealNest(path string) {
	if a.filtering() {
		return
	}
	if d := a.dirs[filepath.Dir(path)]; d != nil {
		for parent, children := range d.nested {
			if slices.Contains(children, path) {
				a.treeOpen.Add(parent)
				return
			}
		}
	}
}
