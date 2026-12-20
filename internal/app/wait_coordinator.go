package app

import (
	"sync"

	"see/internal/ipc"
)

// waitHandleID is an opaque identifier for an awaited document, diff tab,
// pending async diff batch, or workspace window.
type waitHandleID uint64

type waitHandleKind uint8

const (
	waitHandleDoc waitHandleKind = iota + 1
	waitHandleDiff
	waitHandlePending
	waitHandleWorkspace
)

type waitHandle struct {
	id   waitHandleID
	kind waitHandleKind
	app  *App
	doc  *doc
	diff *gitDiffTab
}

// WaitCoordinator is the process-wide coordinator for IPC --wait sessions.
// It is owned by the host lifecycle in Main() and backed by the single shared
// ipc.Server, tracking awaited documents and diff tabs by pointer identity
// rather than mutable file paths.
type WaitCoordinator struct {
	mu          sync.Mutex
	server      *ipc.Server
	nextID      waitHandleID
	handles     map[waitHandleID]*waitHandle
	docHandles  map[*doc]waitHandleID
	diffHandles map[*gitDiffTab]waitHandleID
	sessions    map[string]map[waitHandleID]struct{}
	handleSess  map[waitHandleID]map[string]struct{}
}

// NewWaitCoordinator constructs a WaitCoordinator backed by srv (which may be nil
// initially and attached later via SetServer).
func NewWaitCoordinator(srv *ipc.Server) *WaitCoordinator {
	return &WaitCoordinator{
		server:      srv,
		handles:     make(map[waitHandleID]*waitHandle),
		docHandles:  make(map[*doc]waitHandleID),
		diffHandles: make(map[*gitDiffTab]waitHandleID),
		sessions:    make(map[string]map[waitHandleID]struct{}),
		handleSess:  make(map[waitHandleID]map[string]struct{}),
	}
}

// SetServer attaches or replaces the backing ipc.Server.
func (w *WaitCoordinator) SetServer(srv *ipc.Server) {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.server = srv
	w.mu.Unlock()
}

func (w *WaitCoordinator) allocLocked(h *waitHandle) waitHandleID {
	w.nextID++
	h.id = w.nextID
	w.handles[h.id] = h
	return h.id
}

// TrackDoc returns the opaque wait handle for d, creating one if needed.
// Tracking by *doc identity preserves wait sessions across Save As and renames.
func (w *WaitCoordinator) TrackDoc(a *App, d *doc) waitHandleID {
	if w == nil || d == nil {
		return 0
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if id, ok := w.docHandles[d]; ok {
		if h := w.handles[id]; h != nil {
			h.app = a
			return id
		}
	}
	id := w.allocLocked(&waitHandle{
		kind: waitHandleDoc,
		app:  a,
		doc:  d,
	})
	w.docHandles[d] = id
	return id
}

// TrackDiff returns the opaque wait handle for diff tab v, creating one if needed.
func (w *WaitCoordinator) TrackDiff(a *App, v *gitDiffTab) waitHandleID {
	if w == nil || v == nil {
		return 0
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if id, ok := w.diffHandles[v]; ok {
		if h := w.handles[id]; h != nil {
			h.app = a
			return id
		}
	}
	id := w.allocLocked(&waitHandle{
		kind: waitHandleDiff,
		app:  a,
		diff: v,
	})
	w.diffHandles[v] = id
	return id
}

// TrackPending allocates a pending batch handle (for async directory diffs) owned by a.
func (w *WaitCoordinator) TrackPending(a *App) waitHandleID {
	if w == nil {
		return 0
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.allocLocked(&waitHandle{
		kind: waitHandlePending,
		app:  a,
	})
}

// TrackWorkspace allocates a workspace handle owned by a, completed when a closes
// its workspace or window.
func (w *WaitCoordinator) TrackWorkspace(a *App) waitHandleID {
	if w == nil || a == nil {
		return 0
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.allocLocked(&waitHandle{
		kind: waitHandleWorkspace,
		app:  a,
	})
}

// RegisterSession associates sessionID with handles. If no live handles are provided,
// sessionID completes immediately with exit code 0.
func (w *WaitCoordinator) RegisterSession(sessionID string, handles []waitHandleID) {
	if w == nil || sessionID == "" {
		return
	}
	w.mu.Lock()
	live := make(map[waitHandleID]struct{}, len(handles))
	for _, id := range handles {
		if id == 0 {
			continue
		}
		if _, ok := w.handles[id]; ok {
			live[id] = struct{}{}
		}
	}
	if len(live) == 0 {
		srv := w.server
		w.mu.Unlock()
		if srv != nil {
			srv.CompleteSession(sessionID, 0)
		}
		return
	}
	w.sessions[sessionID] = live
	for id := range live {
		if w.handleSess[id] == nil {
			w.handleSess[id] = make(map[string]struct{})
		}
		w.handleSess[id][sessionID] = struct{}{}
	}
	w.mu.Unlock()
}

// ReplaceHandle atomically replaces oldID with newIDs across all sessions waiting
// on oldID. If newIDs is empty (or none are live), sessions waiting only on oldID
// complete immediately with exit code 0.
func (w *WaitCoordinator) ReplaceHandle(oldID waitHandleID, newIDs []waitHandleID) {
	if w == nil || oldID == 0 {
		return
	}
	w.mu.Lock()
	completed, srv := w.replaceLocked(oldID, newIDs)
	w.mu.Unlock()
	completeServerSessions(srv, completed, 0)
}

func (w *WaitCoordinator) replaceLocked(oldID waitHandleID, newIDs []waitHandleID) ([]string, *ipc.Server) {
	h := w.handles[oldID]
	delete(w.handles, oldID)
	if h != nil {
		if h.doc != nil && w.docHandles[h.doc] == oldID {
			delete(w.docHandles, h.doc)
		}
		if h.diff != nil && w.diffHandles[h.diff] == oldID {
			delete(w.diffHandles, h.diff)
		}
	}
	sessSet := w.handleSess[oldID]
	delete(w.handleSess, oldID)
	if len(sessSet) == 0 {
		return nil, w.server
	}

	var liveNew []waitHandleID
	for _, nid := range newIDs {
		if nid == 0 || nid == oldID {
			continue
		}
		if _, ok := w.handles[nid]; ok {
			liveNew = append(liveNew, nid)
		}
	}

	var completed []string
	for sid := range sessSet {
		set := w.sessions[sid]
		if set == nil {
			continue
		}
		delete(set, oldID)
		for _, nid := range liveNew {
			set[nid] = struct{}{}
			if w.handleSess[nid] == nil {
				w.handleSess[nid] = make(map[string]struct{})
			}
			w.handleSess[nid][sid] = struct{}{}
		}
		if len(set) == 0 {
			delete(w.sessions, sid)
			completed = append(completed, sid)
		}
	}
	return completed, w.server
}

// ReleaseHandle releases an opaque handle and completes any sessions now empty.
func (w *WaitCoordinator) ReleaseHandle(id waitHandleID) {
	w.ReplaceHandle(id, nil)
}

// ReleaseDoc releases the wait handle bound to d once no editor group holds d.
func (w *WaitCoordinator) ReleaseDoc(d *doc) {
	if w == nil || d == nil {
		return
	}
	w.mu.Lock()
	id, ok := w.docHandles[d]
	if !ok {
		w.mu.Unlock()
		return
	}
	completed, srv := w.replaceLocked(id, nil)
	w.mu.Unlock()
	completeServerSessions(srv, completed, 0)
}

// ReleaseDiff releases the wait handle bound to diff tab v.
func (w *WaitCoordinator) ReleaseDiff(v *gitDiffTab) {
	if w == nil || v == nil {
		return
	}
	w.mu.Lock()
	id, ok := w.diffHandles[v]
	if !ok {
		w.mu.Unlock()
		return
	}
	completed, srv := w.replaceLocked(id, nil)
	w.mu.Unlock()
	completeServerSessions(srv, completed, 0)
}

// ReleaseApp releases all wait handles owned by a (called on closeWorkspace / window close).
func (w *WaitCoordinator) ReleaseApp(a *App) {
	if w == nil || a == nil {
		return
	}
	w.mu.Lock()
	var ids []waitHandleID
	for id, h := range w.handles {
		if h.app == a {
			ids = append(ids, id)
		}
	}
	var completed []string
	var srv *ipc.Server
	for _, id := range ids {
		c, s := w.replaceLocked(id, nil)
		completed = append(completed, c...)
		srv = s
	}
	w.mu.Unlock()
	completeServerSessions(srv, completed, 0)
}

// CompleteAll completes every active wait session across all windows with exitCode.
func (w *WaitCoordinator) CompleteAll(exitCode int) {
	if w == nil {
		return
	}
	w.mu.Lock()
	ids := make([]string, 0, len(w.sessions))
	for sid := range w.sessions {
		ids = append(ids, sid)
	}
	clear(w.sessions)
	clear(w.handleSess)
	clear(w.handles)
	clear(w.docHandles)
	clear(w.diffHandles)
	srv := w.server
	w.mu.Unlock()
	completeServerSessions(srv, ids, exitCode)
	if srv != nil {
		srv.CompleteAll(exitCode)
	}
}

func completeServerSessions(srv *ipc.Server, sessionIDs []string, exitCode int) {
	if srv == nil {
		return
	}
	for _, id := range sessionIDs {
		srv.CompleteSession(id, exitCode)
	}
}

func (a *App) waitCoordinator() *WaitCoordinator {
	if a.waitCoord == nil {
		a.waitCoord = NewWaitCoordinator(a.ipcServer)
	} else if a.ipcServer != nil {
		a.waitCoord.SetServer(a.ipcServer)
	}
	return a.waitCoord
}

func (a *App) trackWaitDoc(d *doc) waitHandleID {
	return a.waitCoordinator().TrackDoc(a, d)
}

func (a *App) trackWaitDiff(v *gitDiffTab) waitHandleID {
	return a.waitCoordinator().TrackDiff(a, v)
}

func (a *App) trackWaitPending() waitHandleID {
	return a.waitCoordinator().TrackPending(a)
}

func (a *App) trackWaitWorkspace() waitHandleID {
	return a.waitCoordinator().TrackWorkspace(a)
}

func (a *App) registerWaitSession(sessionID string, handles []waitHandleID) {
	if sessionID == "" {
		return
	}
	a.waitCoordinator().RegisterSession(sessionID, handles)
}

func (a *App) replaceWaitHandle(oldID waitHandleID, newIDs []waitHandleID) {
	if a.waitCoord == nil || oldID == 0 {
		return
	}
	a.waitCoord.ReplaceHandle(oldID, newIDs)
}

func (a *App) releaseWaitHandle(id waitHandleID) {
	if a.waitCoord == nil || id == 0 {
		return
	}
	a.waitCoord.ReleaseHandle(id)
}

func (a *App) releaseWaitDoc(d *doc) {
	if a.waitCoord == nil || d == nil {
		return
	}
	a.waitCoord.ReleaseDoc(d)
}

func (a *App) releaseWaitDiff(v *gitDiffTab) {
	if a.waitCoord == nil || v == nil {
		return
	}
	a.waitCoord.ReleaseDiff(v)
}

func (a *App) releaseWaitApp() {
	if a.waitCoord == nil {
		return
	}
	a.waitCoord.ReleaseApp(a)
}

func (a *App) hasDiffTab(v *gitDiffTab) bool {
	if v == nil {
		return false
	}
	for _, g := range a.groups() {
		for _, existing := range g.diffs {
			if existing == v {
				return true
			}
		}
	}
	return false
}
