package app

import (
	"path/filepath"

	"github.com/egoist/mygo"

	"see/internal/langserver"
	"see/internal/lsp"
	"see/internal/workspace"
)

type docSyncOptions struct {
	// skipWorkspaceCovered drops events whose resolved path already belongs to
	// a workspace folder watcher, preventing duplicate reloads when a linked
	// worktree overlaps a workspace folder through symlinks.
	skipWorkspaceCovered bool
}

// canonicalPathForMatch resolves symlinks and disk spelling so paths from
// workspace watchers, outside linked worktrees, and symlinked folders match
// reliably even after the leaf file has been removed or renamed away.
func canonicalPathForMatch(path string) string {
	if path == "" {
		return ""
	}
	clean := filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return workspace.DiskSpelling(resolved)
	}
	dir := filepath.Dir(clean)
	if dir != clean {
		if resolvedDir, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(workspace.DiskSpelling(resolvedDir), filepath.Base(clean))
		}
	}
	return workspace.DiskSpelling(clean)
}

// canonicalParentPathForMatch resolves symlinks on parent directories (such as
// a symlinked worktree root or /var -> /private/var) while keeping the leaf
// entry's own name so an interior file symlink retains its distinct logical
// document identity.
func canonicalParentPathForMatch(path string) string {
	if path == "" {
		return ""
	}
	clean := filepath.Clean(path)
	dir := filepath.Dir(clean)
	if dir == clean {
		return canonicalPathForMatch(clean)
	}
	return workspace.DiskSpelling(filepath.Join(canonicalPathForMatch(dir), filepath.Base(clean)))
}

func withinDiskPath(root, target string) bool {
	if root == "" || target == "" {
		return false
	}
	if workspace.Within(root, target) {
		return true
	}
	return workspace.Within(canonicalPathForMatch(root), canonicalPathForMatch(target))
}

func withinDocumentPath(root, target string) bool {
	if root == "" || target == "" {
		return false
	}
	if workspace.Within(root, target) {
		return true
	}
	return workspace.Within(canonicalPathForMatch(root), canonicalParentPathForMatch(target))
}

func (a *App) isCoveredByWorkspaceWatch(path string) bool {
	if path == "" {
		return false
	}
	canon := canonicalPathForMatch(path)
	for _, folder := range a.workspaceFolderPaths() {
		if workspace.Within(folder, path) || workspace.Within(canonicalPathForMatch(folder), canon) {
			return true
		}
	}
	return false
}

func (a *App) matchingOpenDocs(path string) []*doc {
	if path == "" || len(a.docs) == 0 {
		return nil
	}
	canon := canonicalParentPathForMatch(path)
	var out []*doc
	seen := map[*doc]bool{}
	if d := a.docs[path]; d != nil {
		out = append(out, d)
		seen[d] = true
	}
	for docPath, d := range a.docs {
		if d == nil || seen[d] {
			continue
		}
		if docPath == path || canonicalParentPathForMatch(docPath) == canon {
			out = append(out, d)
			seen[d] = true
		}
	}
	return out
}

// syncDocumentEvents applies filesystem events to open documents, formatter
// caches, disk problems, and language servers. Both workspace watchers and
// outside linked-worktree watchers route through this shared service so open
// tabs stay synchronized without polluting workspace folder trees or Open
// Quickly scans.
func (a *App) syncDocumentEvents(root string, evs []mygo.FileEvent, opts docSyncOptions) {
	if root == "" || len(evs) == 0 {
		return
	}
	a.invalidateHover()
	changes := map[*langserver.Server][]lsp.FileChange{}
	notified := map[string]bool{}
	notify := func(p string, kind lsp.FileChangeType) {
		server := a.serverFor(p)
		if name := filepath.Base(p); name == "go.mod" || name == "go.work" {
			server = a.lsp
		}
		if server == nil {
			return
		}
		key := string(uriOf(p)) + "\x00" + string(rune(kind))
		if notified[key] {
			return
		}
		notified[key] = true
		changes[server] = append(changes[server], lsp.FileChange{URI: uriOf(p), Type: kind})
	}
	reloaded := map[*doc]bool{}
	reloadMatching := func(p string) {
		for _, d := range a.matchingOpenDocs(p) {
			if reloaded[d] {
				continue
			}
			reloaded[d] = true
			a.reloadDoc(d)
		}
	}
	clearDiskProblemsAt := func(p string) {
		delete(a.problems.disk, p)
		canon := canonicalParentPathForMatch(p)
		for path := range a.problems.disk {
			if path == p || canonicalParentPathForMatch(path) == canon {
				delete(a.problems.disk, path)
			}
		}
	}
	for _, ev := range evs {
		p, err := workspace.JoinRel(root, ev.Path)
		if err != nil {
			continue
		}
		skipTarget := opts.skipWorkspaceCovered && a.isCoveredByWorkspaceWatch(p)
		if !skipTarget && a.formatterCache != nil {
			a.formatterCache.Invalidate(p)
		}
		switch ev.Op {
		case mygo.FileHint:
			if skipTarget {
				continue
			}
			notify(p, lsp.FileChanged)
			for _, d := range a.docs {
				if d == nil || reloaded[d] {
					continue
				}
				if withinDocumentPath(p, d.path) {
					reloaded[d] = true
					a.reloadDoc(d)
				}
			}
		case mygo.FileRename:
			old, err := workspace.JoinRel(root, ev.OldPath)
			if err != nil {
				continue
			}
			skipOld := opts.skipWorkspaceCovered && a.isCoveredByWorkspaceWatch(old)
			if !skipOld {
				if a.formatterCache != nil {
					a.formatterCache.Invalidate(old)
				}
				// A rename closes the old identity: documents at the old path
				// are marked gone where they stand, never silently retargeted.
				a.markDocsRemoved(old)
				notify(old, lsp.FileDeleted)
			}
			if !skipTarget {
				// Atomic saves rename a temp file onto an existing destination;
				// reload any open document at the destination path.
				clearDiskProblemsAt(p)
				notify(p, lsp.FileCreated)
				reloadMatching(p)
			}
		case mygo.FileRemove:
			if skipTarget {
				continue
			}
			a.markDocsRemoved(p)
			notify(p, lsp.FileDeleted)
		case mygo.FileCreate, mygo.FileWrite:
			if skipTarget {
				continue
			}
			clearDiskProblemsAt(p)
			if ev.Op == mygo.FileCreate {
				notify(p, lsp.FileCreated)
			} else {
				notify(p, lsp.FileChanged)
			}
			reloadMatching(p)
		}
	}
	for server, serverChanges := range changes {
		server.WatchedFiles(serverChanges)
	}
}

// markDocsRemoved marks open documents at or under p as gone without mutating
// workspace directory caches or bookmarks.
func (a *App) markDocsRemoved(p string) {
	if p == "" {
		return
	}
	for path := range a.problems.disk {
		if withinDocumentPath(p, path) {
			delete(a.problems.disk, path)
		}
	}
	for _, d := range a.docs {
		if d != nil && withinDocumentPath(p, d.path) {
			if d.buf != nil {
				d.setDiskStatus(d.conflict, true)
			} else {
				a.reloadDoc(d) // shows why it cannot be read
			}
		}
	}
}

// onDocBufferEdited runs the shared post-edit hooks for a document buffer:
// version notification, blame sync, recovery/draft caching, language server
// change notifications, and preview tab pinning. Called both from the mounted
// editor watcher and from unmounted buffer mutations such as Local History
// restores.
func (a *App) onDocBufferEdited(d *doc, captureLocalHistory bool) {
	if d == nil || d.buf == nil {
		return
	}
	v := d.buf.Version()
	d.notifyBufVersion(v)
	a.syncBlame(d)
	if v == d.lspVersion {
		return
	}
	a.invalidateHover()
	d.lspVersion = v
	a.dropStaleReferences()
	if d.buf.Language() == nil && !d.languageManual {
		a.detectDocumentLanguage(d)
	}
	if d.untitled && d.hex != nil {
		// The hex view of an untitled draft pins a snapshot of the
		// buffer; an edit supersedes it.
		a.resetHexView(d)
	}
	if captureLocalHistory {
		a.captureEditedLocalHistory(d)
	}
	if a.root == "" {
		// Make a saved file's recovery record reachable from the shared
		// standalone session if the process crashes.
		a.saveConfigSoon()
	}
	if d.untitled {
		a.cacheDraft(d)
	} else if !d.lossy {
		a.cacheRecovery(d)
	}
	if m := a.serverFor(d.path); m != nil {
		m.Changed(d.uri, d.buf.Snapshot())
	}
	if d.buf.Modified() {
		for _, g := range a.groups() {
			if g != nil && g.preview == d.path {
				a.pinPreview(g, d.path)
			}
		}
	}
}
