package app

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/config"
	"see/internal/git"
	"see/internal/nav"
	"see/internal/workspace"
	"see/locales"
)

type windowSlotKey struct {
	cfg         *config.Config
	workspaceID string
}

var windowSessionRegistry = struct {
	sync.Mutex
	byApp map[*App]windowSlotBinding
	slots map[windowSlotKey]map[string]*App
}{
	byApp: map[*App]windowSlotBinding{},
	slots: map[windowSlotKey]map[string]*App{},
}

type windowSlotBinding struct {
	key    windowSlotKey
	slotID string
}

func newWindowSessionID() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "win-default"
	}
	return "win-" + hex.EncodeToString(raw[:])
}

func (a *App) claimWindowSessionSlot() string {
	if a == nil || a.cfg == nil || a.workspaceID == "" {
		return ""
	}
	releaseWindowSessionSlot(a)
	key := windowSlotKey{cfg: a.cfg, workspaceID: a.workspaceID}
	windowSessionRegistry.Lock()
	defer windowSessionRegistry.Unlock()
	active := windowSessionRegistry.slots[key]
	if active == nil {
		active = map[string]*App{}
		windowSessionRegistry.slots[key] = active
	}
	var chosen string
	if ws, ok := a.cfg.Workspaces[a.workspaceID]; ok && len(ws.Windows) > 0 {
		ids := make([]string, 0, len(ws.Windows))
		for id := range ws.Windows {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			if owner, taken := active[id]; !taken || owner == a {
				chosen = id
				break
			}
		}
	}
	if chosen == "" {
		for {
			cand := newWindowSessionID()
			if _, taken := active[cand]; !taken {
				chosen = cand
				break
			}
		}
	}
	active[chosen] = a
	windowSessionRegistry.byApp[a] = windowSlotBinding{key: key, slotID: chosen}
	a.windowSessionID = chosen
	return chosen
}

func (a *App) ensureWindowSessionSlot() string {
	if a == nil || a.workspaceID == "" {
		return ""
	}
	if a.windowSessionID != "" {
		key := windowSlotKey{cfg: a.cfg, workspaceID: a.workspaceID}
		windowSessionRegistry.Lock()
		if b, ok := windowSessionRegistry.byApp[a]; !ok || b.key != key || b.slotID != a.windowSessionID {
			if ok {
				if prev := windowSessionRegistry.slots[b.key]; prev != nil {
					delete(prev, b.slotID)
					if len(prev) == 0 {
						delete(windowSessionRegistry.slots, b.key)
					}
				}
			}
			active := windowSessionRegistry.slots[key]
			if active == nil {
				active = map[string]*App{}
				windowSessionRegistry.slots[key] = active
			}
			active[a.windowSessionID] = a
			windowSessionRegistry.byApp[a] = windowSlotBinding{key: key, slotID: a.windowSessionID}
		}
		windowSessionRegistry.Unlock()
		return a.windowSessionID
	}
	return a.claimWindowSessionSlot()
}

func (a *App) moveWindowSessionSlot(oldWorkspaceID, newWorkspaceID string) {
	if a == nil || a.windowSessionID == "" || oldWorkspaceID == newWorkspaceID {
		return
	}
	windowSessionRegistry.Lock()
	defer windowSessionRegistry.Unlock()
	if b, ok := windowSessionRegistry.byApp[a]; ok {
		if prev := windowSessionRegistry.slots[b.key]; prev != nil {
			delete(prev, b.slotID)
			if len(prev) == 0 {
				delete(windowSessionRegistry.slots, b.key)
			}
		}
		delete(windowSessionRegistry.byApp, a)
	}
	if newWorkspaceID == "" {
		return
	}
	key := windowSlotKey{cfg: a.cfg, workspaceID: newWorkspaceID}
	active := windowSessionRegistry.slots[key]
	if active == nil {
		active = map[string]*App{}
		windowSessionRegistry.slots[key] = active
	}
	active[a.windowSessionID] = a
	windowSessionRegistry.byApp[a] = windowSlotBinding{key: key, slotID: a.windowSessionID}
}

func releaseWindowSessionSlot(a *App) {
	if a == nil {
		return
	}
	windowSessionRegistry.Lock()
	defer windowSessionRegistry.Unlock()
	if b, ok := windowSessionRegistry.byApp[a]; ok {
		if active := windowSessionRegistry.slots[b.key]; active != nil {
			if active[b.slotID] == a {
				delete(active, b.slotID)
			}
			if len(active) == 0 {
				delete(windowSessionRegistry.slots, b.key)
			}
		}
		delete(windowSessionRegistry.byApp, a)
	}
}

func (a *App) hasSiblingWindowOnWorkspace() bool {
	if a == nil || a.cfg == nil || a.workspaceID == "" {
		return false
	}
	key := windowSlotKey{cfg: a.cfg, workspaceID: a.workspaceID}
	windowSessionRegistry.Lock()
	defer windowSessionRegistry.Unlock()
	active := windowSessionRegistry.slots[key]
	for _, owner := range active {
		if owner != a {
			return true
		}
	}
	return false
}

// closeWorkspaceSessionSlot removes this window's session slot when a sibling
// window remains open on the same workspaceID, without wiping sibling layouts.
func (a *App) closeWorkspaceSessionSlot() {
	configSaveMu.Lock()
	if a.saveTimer != nil {
		a.saveTimer.Stop()
		a.saveTimer = nil
	}
	wsID := a.workspaceID
	slotID := a.windowSessionID
	releaseWindowSessionSlot(a)
	a.windowSessionID = ""
	if a.cfg == nil || wsID == "" || slotID == "" {
		configSaveMu.Unlock()
		return
	}
	if ws, ok := a.cfg.Workspaces[wsID]; ok && len(ws.Windows) > 0 {
		if _, exists := ws.Windows[slotID]; exists {
			nextWindows := make(map[string]config.WindowSession, len(ws.Windows)-1)
			maps.Copy(nextWindows, ws.Windows)
			delete(nextWindows, slotID)
			ws.Windows = nextWindows
			if len(nextWindows) > 0 {
				ids := make([]string, 0, len(nextWindows))
				for id := range nextWindows {
					ids = append(ids, id)
				}
				sort.Strings(ids)
				ws.ApplyWindowSession(nextWindows[ids[0]])
			}
			a.cfg.Workspaces[wsID] = ws
		}
	}
	err := a.cfg.Save()
	configSaveMu.Unlock()
	if err != nil {
		a.logErrorf("saving settings: %v", err)
		a.fail(locales.MsgCouldNotSaveSettings() + err.Error())
	}
}

func (a *App) stopWorkspaceAsyncState() {
	for root, timer := range a.git.refreshTimers {
		if timer != nil {
			timer.Stop()
		}
		delete(a.git.refreshTimers, root)
	}
	if a.symbolHighlights.timer != nil {
		a.symbolHighlights.timer.Stop()
		a.symbolHighlights.timer = nil
	}
	if a.symbolHighlights.cancel != nil {
		a.symbolHighlights.cancel()
		a.symbolHighlights.cancel = nil
	}
	a.symbolHighlights.target = symbolHighlightTarget{}
	a.symbolHighlights.backgrounds = nil
	a.symbolHighlights.seq++
	bumpGitView(a.symbolHighlights.revision)
	if a.outline.cancel != nil {
		a.outline.cancel()
		a.outline.cancel = nil
	}
	a.outline.loading = false
	a.outline.requested = outlineKey{}
	a.outline.shown = outlineKey{}
	a.outline.symbols = nil
	a.outline.err = nil
	a.outline.followed = -1
	a.outline.seq++
	a.outline.refreshView()
}

func (a *App) workspaceSessionForWindow() (config.Workspace, bool) {
	if a.cfg == nil {
		return config.Workspace{}, false
	}
	s, ok := a.cfg.Workspaces[a.workspaceID]
	if !ok {
		return config.Workspace{}, false
	}
	if a.root == "" || len(s.Windows) == 0 {
		return s, true
	}
	if a.windowSessionID != "" {
		if slot, found := s.Windows[a.windowSessionID]; found {
			out := config.Workspace{Folders: s.Folders, Windows: s.Windows}
			out.ApplyWindowSession(slot)
			return out, true
		}
	}
	// When no saved slot matches this window's ID (for example, a newly opened
	// duplicate window whose sibling already holds the saved slot(s)), fall back
	// to the workspace's top-level session so it starts with the saved workspace
	// state while persisting future changes into its own windowSessionID slot.
	return s, true
}

// saveProjectsOnQuit persists every open project window's session slot during
// OnWillQuit so duplicate windows on the same workspace keep all active layouts.
func saveProjectsOnQuit(projects []*projectWindow) {
	for _, p := range projects {
		if p == nil || p.app == nil {
			continue
		}
		if p.win != nil && p.win.IsDestroyed() {
			continue
		}
		p.app.saveConfig()
	}
}

func (a *App) workspaceSizeForWindow() (int, int) {
	if s, ok := a.workspaceSessionForWindow(); ok {
		return config.WorkspaceSize(s)
	}
	if a.cfg != nil {
		return config.WorkspaceSize(a.cfg.Workspaces[a.workspaceID])
	}
	return config.DefaultWindowWidth, config.DefaultWindowHeight
}

var diskSpelling = workspace.DiskSpelling

func (a *App) resizedWorkspace(width, height int) {
	if a.root == "" || width < 480 || height < 320 || width > 10000 || height > 10000 {
		return
	}
	if a.windowWidth != width || a.windowHeight != height {
		a.windowWidth, a.windowHeight = width, height
		a.saveConfigSoon()
	}
}

func (a *App) captureSession() {
	var snapshot func(*layout) *config.Layout
	snapshot = func(n *layout) *config.Layout {
		if n == nil {
			return nil
		}
		if n.g == nil {
			return &config.Layout{Vertical: n.vertical, Percent: n.pct, First: snapshot(n.a), Second: snapshot(n.b)}
		}
		g := n.g
		s := &config.Layout{Active: tabPath(g.active), ActivePreview: isMarkdownTab(g.active), Preview: g.preview, Focused: g == a.focus}
		if isDiffTab(g.active) {
			if v := g.diffs[g.active]; v != nil && (v.localHistory != nil || v.revision != nil) {
				s.Active = ""
			} else {
				s.Active = g.active
			}
		}
		for _, key := range g.order {
			path := tabPath(key)
			if _, discarded := a.discardedSessionDocs[path]; discarded {
				continue
			}
			if a.root == "" {
				d := a.docs[path]
				_, recovering := a.standaloneSessionDocs[path]
				// A standalone session is crash recovery, not a recent-files
				// list: keep untitled drafts and saved files with unsaved edits.
				// Keep a restored entry while its recovery record is still loading.
				if d == nil || (!d.untitled && (d.buf == nil || !d.buf.Modified()) && !(recovering && d.loading)) {
					continue
				}
			}
			if isDiffTab(key) {
				if v := g.diffs[key]; v != nil && (v.localHistory != nil || v.revision != nil) {
					continue
				}
				if v := g.diffs[key]; v != nil && v.root != "" && v.root != a.git.root {
					continue
				}
				if spec := diffTabSpec(g.diffs[key]); spec != nil {
					s.Tabs = append(s.Tabs, config.Tab{Diff: spec})
				}
				continue
			}
			tab := config.Tab{Path: path, MarkdownPreview: !isMarkdownTab(key) && g.markdownPreview[path], PreviewTab: isMarkdownTab(key)}
			if d := a.docs[path]; d != nil && d.untitled {
				tab.Untitled, tab.Name = true, d.name
			}
			if ed := g.eds[path]; ed != nil {
				tab.Folds = append([]int{}, ed.Folded()...)
				p := ed.CursorPos()
				tab.Line, tab.Column = p.Line, p.Col
			} else if p := g.pending[path].pos; p != nil {
				tab.Line, tab.Column = p.Line, p.Col
				tab.Folds = g.pending[path].folds
			}
			s.Tabs = append(s.Tabs, tab)
		}
		return s
	}
	if a.cfg.Workspaces == nil {
		a.cfg.Workspaces = make(map[string]config.Workspace)
	}
	var rightNavigator *int
	if a.rightNavigator != navNone {
		n := a.rightNavigator
		rightNavigator = &n
	}
	workspace := config.Workspace{Layout: snapshot(a.layout), SidebarHidden: a.sidebarOff.Get(), Navigator: a.navigator.Get(), RightNavigator: rightNavigator, ChangesClosed: a.git.changesClosed, StashesClosed: a.git.stashesClosed, HistoryClosed: a.git.historyClosed, GitSplit: a.git.split, GitLogSplit: a.git.logSplit, WindowWidth: a.windowWidth, WindowHeight: a.windowHeight, Bookmarks: a.sessionBookmarks()}
	if a.workspaceChanged {
		workspace.Folders = savedWorkspaceFolders(a.workspaceFolders)
	}
	if a.regexToolWindow.initialized {
		workspace.RegexToolX, workspace.RegexToolY = a.regexToolWindow.rect.X, a.regexToolWindow.rect.Y
		workspace.RegexToolWidth, workspace.RegexToolHeight = a.regexToolWindow.rect.W, a.regexToolWindow.rect.H
	}
	workspace.Terminals, workspace.ActiveTerminal, workspace.PanelOpen = a.termSession()
	if a.root == "" {
		a.mergeStandaloneSession(workspace)
		return
	}
	rightSidebar := a.rightSidebar.layout
	workspace.RightSidebar = &rightSidebar
	existing := a.cfg.Workspaces[a.workspaceID]
	if len(workspace.Folders) == 0 && !a.workspaceChanged && !a.isCodeWorkspace() {
		workspace.Folders = slices.Clone(existing.Folders)
	}
	slotID := a.ensureWindowSessionSlot()
	nextWindows := make(map[string]config.WindowSession, len(existing.Windows)+1)
	maps.Copy(nextWindows, existing.Windows)
	nextWindows[slotID] = workspace.ToWindowSession()
	workspace.Windows = nextWindows
	a.cfg.Workspaces[a.workspaceID] = workspace
}

// mergeStandaloneSession merges this window's recovery tabs into the one
// schema slot available for folderless windows. Paths previously contributed
// by this window are replaced; paths belonging to other windows are retained.
// The merged session is deliberately one group so the primary can recover all
// documents after a restart.
func (a *App) mergeStandaloneSession(current config.Workspace) {
	previous := a.cfg.Workspaces[""]
	var merged []config.Tab
	seen := make(map[string]bool)
	appendTab := func(tab config.Tab) {
		key := tab.Path
		if tab.PreviewTab {
			key += "\x00preview"
		}
		if tab.Diff != nil || tab.Path == "" || seen[key] {
			return
		}
		seen[key] = true
		merged = append(merged, tab)
	}
	walkSessionTabs(previous.Layout, func(tab config.Tab) {
		_, owned := a.standaloneSessionDocs[tab.Path]
		_, discarded := a.discardedSessionDocs[tab.Path]
		if !owned && !discarded {
			appendTab(tab)
		}
	})
	var active string
	var activePreview bool
	walkSessionTabs(current.Layout, func(tab config.Tab) {
		a.standaloneSessionDocs[tab.Path] = struct{}{}
		appendTab(tab)
	})
	if current.Layout != nil {
		active, activePreview = standaloneActive(current.Layout)
	}

	if len(merged) == 0 {
		previous.Layout = nil
	} else {
		if active == "" {
			active, activePreview = standaloneActive(previous.Layout)
		}
		previous.Layout = &config.Layout{Tabs: merged, Active: active, ActivePreview: activePreview, Focused: true}
	}
	if current.Layout != nil {
		previous.SidebarHidden, previous.Navigator = current.SidebarHidden, current.Navigator
		previous.WindowWidth, previous.WindowHeight = current.WindowWidth, current.WindowHeight
	}
	previous.RegexToolX, previous.RegexToolY = current.RegexToolX, current.RegexToolY
	previous.RegexToolWidth, previous.RegexToolHeight = current.RegexToolWidth, current.RegexToolHeight
	a.cfg.Workspaces[""] = previous
}

func walkSessionTabs(layout *config.Layout, fn func(config.Tab)) {
	if layout == nil {
		return
	}
	for _, tab := range layout.Tabs {
		fn(tab)
	}
	walkSessionTabs(layout.First, fn)
	walkSessionTabs(layout.Second, fn)
}

func standaloneActive(layout *config.Layout) (string, bool) {
	if layout == nil {
		return "", false
	}
	if layout.Focused && layout.Active != "" {
		return layout.Active, layout.ActivePreview
	}
	if active, preview := standaloneActive(layout.First); active != "" {
		return active, preview
	}
	if active, preview := standaloneActive(layout.Second); active != "" {
		return active, preview
	}
	return layout.Active, layout.ActivePreview
}

// sessionBookmarks is what of the workspace's waypoints the session
// keeps: those of files in it.
func (a *App) sessionBookmarks() []config.Bookmark {
	var out []config.Bookmark
	for _, bm := range a.bookmarks.List {
		if filepath.IsAbs(bm.Path) {
			out = append(out, config.Bookmark{Path: bm.Path, Line: bm.Line})
		}
	}
	return out
}

func (a *App) restoreSession() {
	if a.root == "" && !a.ownsStandaloneSession {
		return
	}
	s, ok := a.workspaceSessionForWindow()
	if !ok {
		return
	}
	a.restoreRegexToolWindow(s)
	if s.RightNavigator != nil && *s.RightNavigator >= navFiles && *s.RightNavigator <= navPullRequests {
		a.setRightNavigator(*s.RightNavigator)
	}
	if s.RightSidebar != nil {
		a.rightSidebar.layout = *s.RightSidebar
	} else if a.rightNavigator != navNone {
		a.rightSidebar.layout.Open = true
		a.rightSidebar.layout.Tab = rightSidebarNavigatorTab
	}
	bumpGitView(a.rightSidebarLayoutRev)
	if s.Layout == nil {
		return
	}
	a.restoringSession = true
	defer func() { a.restoringSession = false }()
	a.sidebarOff.Set(s.SidebarHidden)
	if s.Navigator >= navFiles && s.Navigator <= navPullRequests {
		a.navigator.Set(s.Navigator)
	}
	a.git.changesClosed, a.git.stashesClosed, a.git.historyClosed, a.git.split, a.git.logSplit = s.ChangesClosed, s.StashesClosed, s.HistoryClosed, s.GitSplit, s.GitLogSplit
	a.openRestoredTerminals(s)
	for _, bm := range s.Bookmarks {
		if filepath.IsAbs(bm.Path) && bm.Line >= 0 {
			a.bookmarks.Add(nav.Bookmark{Path: bm.Path, Line: bm.Line})
		}
	}
	var focused *group
	var restore func(*config.Layout, *layout, int) *layout
	restore = func(saved *config.Layout, parent *layout, depth int) *layout {
		if saved == nil || depth > 32 {
			return nil
		}
		if saved.First != nil && saved.Second != nil {
			n := &layout{parent: parent, vertical: saved.Vertical, pct: saved.Percent}
			if n.pct < 5 || n.pct > 95 {
				n.pct = 50
			}
			n.a, n.b = restore(saved.First, n, depth+1), restore(saved.Second, n, depth+1)
			if n.a == nil || n.b == nil {
				return nil
			}
			return n
		}
		g := a.newGroup()
		n := &layout{g: g, parent: parent}
		for _, tab := range saved.Tabs {
			if tab.Diff != nil {
				a.restoreDiffTab(g, *tab.Diff)
				continue
			}
			if !filepath.IsAbs(tab.Path) || (tab.PreviewTab && !isMarkdown(tab.Path) && !tab.Untitled) {
				continue
			}
			// A stored path is input like any other: the file may have been
			// renamed between sessions, so its identity is the disk's spelling
			// of it, as everywhere else — otherwise the restored document keys
			// by the stale spelling and reopening the file by its true spelling
			// splits it into two buffers of one file. Untitled drafts keep
			// their synthetic path: nothing on disk spells it.
			path := tab.Path
			if !tab.Untitled {
				path = diskSpelling(tab.Path)
			}
			key := path
			if tab.PreviewTab {
				key = markdownTab(path)
			}
			if g.has(key) {
				continue
			}
			if a.root == "" {
				a.standaloneSessionDocs[tab.Path] = struct{}{}
				a.standaloneSessionDocs[path] = struct{}{}
			}
			// Saved standalone tabs exist only to reach their recovery record.
			// If a save removed that record before the session update made it
			// to disk, do not turn the stale entry into a recent-files reopen.
			if a.root == "" && !tab.Untitled && pendingStandaloneRecovery(path, tab.Path) == nil {
				continue
			}
			pos := editor.Pos{Line: max(tab.Line, 0), Col: max(tab.Column, 0)}
			if tab.Untitled && a.docs[path] == nil {
				if !validDraftPath(path) {
					continue
				}
				d := &doc{path: path, uri: uriOf(path), name: tab.Name, untitled: true, cache: &draftCache{}}
				if d.name == "" {
					d.name = "Untitled"
				}
				a.docs[path] = d
				a.loadDoc(d)
			}
			if tab.PreviewTab {
				d := a.docs[path]
				if d == nil {
					d = &doc{path: path, uri: uriOf(path), name: filepath.Base(path)}
					if tab.Path != path {
						d.recoveryFallbackPath = tab.Path
					}
					a.docs[path] = d
					a.loadDoc(d)
				}
				g.addTab(key, len(g.order))
				a.activateIn(g, key)
				a.showLoaded(g, d)
			} else {
				a.openRestoredIn(g, path, tab.Path, goTo{pos: &pos, folds: tab.Folds})
			}
			if tab.MarkdownPreview && isMarkdown(path) {
				if g.markdownPreview == nil {
					g.markdownPreview = map[string]bool{}
				}
				g.markdownPreview[path] = true
			}
		}
		// Active and Preview are stored spellings too: they match the
		// restored tabs only under the same normalization. Diff tabs are
		// keys, not paths, and stand as stored.
		active := saved.Active
		if active != "" && !isDiffTab(active) {
			active = diskSpelling(active)
		}
		if saved.ActivePreview {
			active = markdownTab(active)
		}
		if g.has(active) {
			g.active = active
		}
		preview := saved.Preview
		if preview != "" && !isDiffTab(preview) {
			if isMarkdownTab(preview) {
				preview = markdownTab(diskSpelling(tabPath(preview)))
			} else {
				preview = diskSpelling(preview)
			}
		}
		if g.has(preview) {
			g.preview = preview
		}
		if g.active != "" {
			g.mru = slices.DeleteFunc(g.mru, func(p string) bool { return p == g.active })
			g.mru = append(g.mru, g.active)
		}
		g.touch()
		if saved.Focused {
			focused = g
		}
		return n
	}
	if restored := restore(s.Layout, nil, 0); restored != nil {
		if focused == nil {
			focused = restored.leaves(nil)[0]
		}
		a.setLayout(restored, focused)
		if p := a.tabFile(focused, focused.active); p != "" {
			a.revealInTree(p)
		}
	}
}

// diffTabSpec is what of a Git tab the session keeps, nil for one it
// cannot read again.
func diffTabSpec(v *gitDiffTab) *config.DiffTab {
	switch {
	case v == nil || v.review != nil || v.prList || v.localHistory != nil || v.log != nil || v.branch != nil || v.uncommitted != nil || v.selectionHistory != nil || v.revision != nil || v.conflict != nil || v.search != nil || v.cli:
		return nil
	case v.commit != nil || v.rev != "":
		if v.hash == "" {
			return nil
		}
		spec := &config.DiffTab{Commit: v.hash}
		if v.commit == nil {
			spec.Path, spec.OldPath = v.name, v.oldPath
		}
		return spec
	}
	return &config.DiffTab{Path: v.name, Staged: v.staged, Untracked: v.untracked}
}

// restoreDiffTab puts a Git tab of the last session in g, empty until
// the repository is read (loadPendingTabs).
func (a *App) restoreDiffTab(g *group, spec config.DiffTab) {
	if spec.Commit != "" && !isHash(spec.Commit) || spec.Path != "" && !relGitPath(spec.Path) || spec.OldPath != "" && !relGitPath(spec.OldPath) {
		return
	}
	var key string
	v := &gitDiffTab{name: spec.Path, staged: spec.Staged, untracked: spec.Untracked, hash: spec.Commit, oldPath: spec.OldPath, pending: true}
	switch {
	case spec.Commit != "" && spec.Path == "":
		key = commitTab(spec.Commit)
		v.rev, v.name = spec.Commit[:7], "Commit "+spec.Commit[:7]
		v.commit = newCommitView(git.Commit{Hash: spec.Commit, Short: v.rev, Subject: v.name})
	case spec.Commit != "":
		key, v.rev = commitFileTab(spec.Commit, spec.Path), spec.Commit[:7]
	case spec.Path != "":
		key = diffTab(spec.Path, spec.Staged)
		v.change = true
	default:
		return
	}
	if g.has(key) {
		return
	}
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	g.diffs[key] = v
	g.addTab(key, len(g.order))
	a.git.pendingTabs = append(a.git.pendingTabs, pendingTab{key: key, v: v})
}

func isHash(s string) bool {
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}

// relGitPath reports whether p is a path in a repository, as git writes
// one: relative, with slashes, and not out of it.
func relGitPath(p string) bool {
	return workspace.ValidRel(p)
}

// pendingTab is a Git tab of the last session waiting to be read.
type pendingTab struct {
	key string
	v   *gitDiffTab
}

// loadPendingTabs reads the Git tabs of the last session once the
// repository is known. A change that is no longer there, or a commit no
// longer in the repository, closes its tab quietly; without a
// repository, they all close.
func (a *App) loadPendingTabs(repo bool) {
	pending := a.git.pendingTabs
	a.git.pendingTabs = nil
	for _, p := range pending {
		if !repo {
			a.dropPendingTab(p, "no Git repository")
			continue
		}
		v := p.v
		gen, scopeSeq, ctx, root, hideWhitespace := a.gen, a.git.scopeSeq, a.gitCtx(), a.git.root, a.cfg.HideWhitespaceChanges
		change := git.Change{Path: v.name, Index: ' ', Work: ' '}
		if v.untracked {
			change.Index = '?'
		}
		for _, ch := range a.git.changes {
			if ch.Path == v.name {
				change = ch
				break
			}
		}
		a.safeGo("app/session/loadPendingTabs", func() {
			var (
				cm      git.Commit
				details git.CommitDetails
				message git.Message
				out     []byte
				view    gitChangeView
				state   *editor.DiffState
				patch   editor.FilePatch
				err     error
			)
			switch {
			case v.commit != nil:
				if cm, err = git.ReadCommit(ctx, root, v.hash); err == nil {
					details, message, err = a.readCommitSummary(ctx, root, v.hash, cm.Email)
				}
			case v.hash != "":
				out, err = git.CommitFileDiff(ctx, root, v.hash, git.FileStat{Path: v.name, OldPath: v.oldPath})
			default:
				view, err = readGitChangeView(ctx, root, change, v.staged)
				if err == nil && view.file.OldName == "" && view.file.NewName == "" {
					err = errors.New("no text diff")
				}
				if err == nil {
					state = prepareGitChangeState(view, hideWhitespace)
				}
			}
			if err == nil && v.hash != "" && v.commit == nil {
				var patches []editor.FilePatch
				patches, err = editor.ParsePatch(string(out))
				if err == nil && (len(patches) == 0 || patches[0].Binary) {
					err = errors.New("no text diff")
				} else if err == nil {
					patch = patches[0]
				}
			}
			a.post.Post(func() {
				if a.gen != gen || a.git.scopeSeq != scopeSeq {
					return
				}
				if err != nil {
					a.dropPendingTab(p, gitErrLine(err))
					return
				}
				v.pending = false
				if v.commit != nil {
					v.name = cm.Subject
					v.commit.commit, v.commit.details, v.commit.loading = cm, details, false
					v.commit.message = message
				} else if v.change {
					a.setGitChangeViewState(v, view, state, 0)
				} else {
					nv := a.newGitDiffTab(patch, v.name, v.staged)
					v.state, v.patch = nv.state, nv.patch
				}
				for _, g := range a.groups() {
					if g.diffs[p.key] != v {
						continue
					}
					g.touch()
					if g == a.focus && g.active == p.key {
						if f := a.tabFile(g, p.key); f != "" {
							a.revealInTree(f)
						}
					}
				}
			})
		})
	}
}

// dropPendingTab closes a Git tab of the last session that cannot be
// read again.
func (a *App) dropPendingTab(p pendingTab, why string) {
	a.logf("session: dropping %q: %s", strings.TrimPrefix(p.key, diffTabPrefix), why)
	for _, g := range a.groups() {
		if g.diffs[p.key] == p.v {
			a.closeTab(g, p.key)
		}
	}
}
