package config

import (
	"maps"
	"reflect"
	"slices"
)

// StateMergeResult reports which domains changed during an external state.json
// reload so running windows can refresh reactive UI without overwriting state.
type StateMergeResult struct {
	Changed        bool
	TrustedChanged bool
	RecentChanged  bool
	ModalChanged   bool
}

type stateTombstones struct {
	removedRecent  map[string]struct{}
	removedTrusted map[string]struct{}
	removedPinned  map[string]struct{}
	clearedRecent  bool
}

func (t *stateTombstones) reset() {
	t.removedRecent = nil
	t.removedTrusted = nil
	t.removedPinned = nil
	t.clearedRecent = false
}

func (t *stateTombstones) markRecentRemoved(path string) {
	if path == "" {
		return
	}
	if t.removedRecent == nil {
		t.removedRecent = map[string]struct{}{}
	}
	t.removedRecent[path] = struct{}{}
}

func (t *stateTombstones) unmarkRecentRemoved(path string) {
	if t.removedRecent != nil {
		delete(t.removedRecent, path)
	}
}

func (t *stateTombstones) markTrustedRemoved(path string) {
	if path == "" {
		return
	}
	if t.removedTrusted == nil {
		t.removedTrusted = map[string]struct{}{}
	}
	t.removedTrusted[path] = struct{}{}
}

func (t *stateTombstones) unmarkTrustedRemoved(path string) {
	if t.removedTrusted != nil {
		delete(t.removedTrusted, path)
	}
}

type stateSnapshot struct {
	LastWorkspace   string
	Recent          []string
	Pinned          []string
	Trusted         []string
	Workspaces      map[string]Workspace
	ApprovedRuns    map[string]string
	ApprovedLSP     map[string]string
	ExtensionGrants map[string]ExtensionGrant
	TermEnvConsent  map[string]string
	ModalState      *ModalPersistedState
	LastVersion     string
	PDFPositions    map[string]PDFPosition
}

func snapshotFromState(s *State) *stateSnapshot {
	if s == nil {
		return &stateSnapshot{}
	}
	return &stateSnapshot{
		LastWorkspace:   s.LastWorkspace,
		Recent:          slices.Clone(s.Recent),
		Pinned:          slices.Clone(s.Pinned),
		Trusted:         slices.Clone(s.Trusted),
		Workspaces:      cloneWorkspaces(s.Workspaces),
		ApprovedRuns:    cloneStringMap(s.ApprovedRuns),
		ApprovedLSP:     cloneStringMap(s.ApprovedLSP),
		ExtensionGrants: cloneExtensionGrants(s.ExtensionGrants),
		TermEnvConsent:  cloneStringMap(s.TermEnvConsent),
		ModalState:      cloneModalState(s.ModalState),
		LastVersion:     s.LastVersion,
		PDFPositions:    clonePDFPositions(s.PDFPositions),
	}
}

func (s *State) applySnapshot(snap *stateSnapshot) {
	if s == nil || snap == nil {
		return
	}
	s.Version = CurrentStateVersion
	s.LastWorkspace = snap.LastWorkspace
	s.Recent = slices.Clone(snap.Recent)
	s.Pinned = slices.Clone(snap.Pinned)
	s.Trusted = slices.Clone(snap.Trusted)
	s.Workspaces = cloneWorkspaces(snap.Workspaces)
	s.ApprovedRuns = cloneStringMap(snap.ApprovedRuns)
	s.ApprovedLSP = cloneStringMap(snap.ApprovedLSP)
	s.ExtensionGrants = cloneExtensionGrants(snap.ExtensionGrants)
	s.TermEnvConsent = cloneStringMap(snap.TermEnvConsent)
	s.ModalState = cloneModalState(snap.ModalState)
	s.LastVersion = snap.LastVersion
	s.PDFPositions = clonePDFPositions(snap.PDFPositions)
}

func mergeSnapshots(base, local, disk *stateSnapshot, tombs stateTombstones) *stateSnapshot {
	if base == nil {
		base = &stateSnapshot{}
	}
	if local == nil {
		local = &stateSnapshot{}
	}
	if disk == nil {
		disk = &stateSnapshot{}
	}
	out := &stateSnapshot{
		LastWorkspace:   mergeScalar(base.LastWorkspace, local.LastWorkspace, disk.LastWorkspace),
		LastVersion:     mergeScalar(base.LastVersion, local.LastVersion, disk.LastVersion),
		Recent:          mergeRecent(base.Recent, local.Recent, disk.Recent, tombs.removedRecent, tombs.clearedRecent),
		Pinned:          mergeOrderedSet(base.Pinned, local.Pinned, disk.Pinned, tombs.removedPinned),
		Trusted:         mergeOrderedSet(base.Trusted, local.Trusted, disk.Trusted, tombs.removedTrusted),
		Workspaces:      mergeWorkspaces(base.Workspaces, local.Workspaces, disk.Workspaces),
		ApprovedRuns:    mergeMap(base.ApprovedRuns, local.ApprovedRuns, disk.ApprovedRuns),
		ApprovedLSP:     mergeMap(base.ApprovedLSP, local.ApprovedLSP, disk.ApprovedLSP),
		ExtensionGrants: mergeExtensionGrants(base.ExtensionGrants, local.ExtensionGrants, disk.ExtensionGrants),
		TermEnvConsent:  mergeMap(base.TermEnvConsent, local.TermEnvConsent, disk.TermEnvConsent),
		ModalState:      mergeModalState(base.ModalState, local.ModalState, disk.ModalState),
		PDFPositions:    mergeMap(base.PDFPositions, local.PDFPositions, disk.PDFPositions),
	}
	return out
}

func mergeScalar(base, local, disk string) string {
	if local != base {
		return local
	}
	return disk
}

func mergeMap[V comparable](base, local, disk map[string]V) map[string]V {
	if maps.Equal(local, base) {
		return cloneComparableMap(disk)
	}
	out := cloneComparableMap(disk)
	for k := range base {
		if _, ok := local[k]; !ok {
			delete(out, k)
		}
	}
	for k, lv := range local {
		bv, inBase := base[k]
		if !inBase || lv != bv {
			if out == nil {
				out = make(map[string]V, len(local))
			}
			out[k] = lv
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mergeExtensionGrants(base, local, disk map[string]ExtensionGrant) map[string]ExtensionGrant {
	if reflect.DeepEqual(local, base) {
		return cloneExtensionGrants(disk)
	}
	out := cloneExtensionGrants(disk)
	for k := range base {
		if _, ok := local[k]; !ok {
			delete(out, k)
		}
	}
	for k, lv := range local {
		bv, inBase := base[k]
		if !inBase || !reflect.DeepEqual(lv, bv) {
			if out == nil {
				out = make(map[string]ExtensionGrant, len(local))
			}
			out[k] = cloneExtensionGrant(lv)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mergeOrderedSet(base, local, disk []string, explicitRemoved map[string]struct{}) []string {
	if slices.Equal(local, base) && len(explicitRemoved) == 0 {
		return slices.Clone(disk)
	}
	localSet := make(map[string]struct{}, len(local))
	for _, v := range local {
		localSet[v] = struct{}{}
	}
	baseSet := make(map[string]struct{}, len(base))
	for _, v := range base {
		baseSet[v] = struct{}{}
	}
	removed := make(map[string]struct{}, len(explicitRemoved))
	for v := range explicitRemoved {
		if _, readded := localSet[v]; !readded {
			removed[v] = struct{}{}
		}
	}
	for _, v := range base {
		if _, ok := localSet[v]; !ok {
			removed[v] = struct{}{}
		}
	}

	var out []string
	seen := make(map[string]struct{}, len(disk)+len(local))
	for _, v := range disk {
		if _, del := removed[v]; del {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	for _, v := range local {
		if _, wasInBase := baseSet[v]; wasInBase {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func mergeRecent(base, local, disk []string, explicitRemoved map[string]struct{}, cleared bool) []string {
	if slices.Equal(local, base) && len(explicitRemoved) == 0 && !cleared {
		return slices.Clone(disk)
	}
	localSet := make(map[string]struct{}, len(local))
	for _, v := range local {
		localSet[v] = struct{}{}
	}
	baseIdx := make(map[string]int, len(base))
	for i, v := range base {
		baseIdx[v] = i
	}
	removed := make(map[string]struct{}, len(explicitRemoved))
	for v := range explicitRemoved {
		if _, readded := localSet[v]; !readded {
			removed[v] = struct{}{}
		}
	}
	for _, v := range base {
		if _, ok := localSet[v]; !ok {
			removed[v] = struct{}{}
		}
	}

	// Items added locally or promoted ahead of their base position go to the front
	// in their local order so recent AddRecent calls stay newest-first.
	var promoted []string
	minRemainingBase := len(base)
	// Walk local in reverse to detect items moved earlier than a following base item.
	promotedFlag := make([]bool, len(local))
	for i := len(local) - 1; i >= 0; i-- {
		v := local[i]
		bi, inBase := baseIdx[v]
		if !inBase {
			promotedFlag[i] = true
		} else {
			if bi > minRemainingBase {
				promotedFlag[i] = true
			} else if bi < minRemainingBase {
				minRemainingBase = bi
			}
		}
	}
	for i, v := range local {
		if promotedFlag[i] {
			promoted = append(promoted, v)
		}
	}

	var out []string
	seen := make(map[string]struct{}, len(disk)+len(local))
	for _, v := range promoted {
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	for _, v := range disk {
		if _, del := removed[v]; del {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	if len(out) > MaxRecent && len(local) <= MaxRecent && len(disk) <= MaxRecent {
		out = out[:MaxRecent]
	}
	return out
}

func mergeModalState(base, local, disk *ModalPersistedState) *ModalPersistedState {
	if reflect.DeepEqual(local, base) {
		return cloneModalState(disk)
	}
	if local == nil && base != nil {
		return nil
	}
	if disk == nil {
		return cloneModalState(local)
	}
	b := base
	if b == nil {
		b = &ModalPersistedState{}
	}
	return &ModalPersistedState{
		Registers:   mergeMap(b.Registers, local.Registers, disk.Registers),
		GlobalMarks: mergeMap(b.GlobalMarks, local.GlobalMarks, disk.GlobalMarks),
		CmdHistory:  mergeOrderedSet(b.CmdHistory, local.CmdHistory, disk.CmdHistory, nil),
		FindHistory: mergeOrderedSet(b.FindHistory, local.FindHistory, disk.FindHistory, nil),
	}
}

func mergeWorkspaces(base, local, disk map[string]Workspace) map[string]Workspace {
	if reflect.DeepEqual(local, base) {
		return cloneWorkspaces(disk)
	}
	out := cloneWorkspaces(disk)
	for id := range base {
		if _, ok := local[id]; !ok {
			delete(out, id)
		}
	}
	for id, lw := range local {
		bw, inBase := base[id]
		if inBase && reflect.DeepEqual(lw, bw) {
			continue
		}
		if out == nil {
			out = make(map[string]Workspace, len(local))
		}
		if dw, inDisk := disk[id]; inDisk {
			out[id] = mergeWorkspace(bw, lw, dw)
		} else {
			out[id] = cloneWorkspace(lw)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mergeWorkspace(base, local, disk Workspace) Workspace {
	if reflect.DeepEqual(local, base) {
		return cloneWorkspace(disk)
	}
	if reflect.DeepEqual(disk, base) {
		return cloneWorkspace(local)
	}
	out := cloneWorkspace(disk)
	if !slices.Equal(local.Folders, base.Folders) {
		out.Folders = slices.Clone(local.Folders)
	}
	if !reflect.DeepEqual(local.Windows, base.Windows) {
		if out.Windows == nil && len(local.Windows) > 0 {
			out.Windows = make(map[string]WindowSession, len(local.Windows))
		}
		for slotID := range base.Windows {
			if _, ok := local.Windows[slotID]; !ok {
				delete(out.Windows, slotID)
			}
		}
		for slotID, lws := range local.Windows {
			bws, inBase := base.Windows[slotID]
			if !inBase || !reflect.DeepEqual(lws, bws) {
				if out.Windows == nil {
					out.Windows = make(map[string]WindowSession, len(local.Windows))
				}
				out.Windows[slotID] = cloneWindowSession(lws)
			}
		}
		if len(out.Windows) == 0 {
			out.Windows = nil
		}
	}
	if !reflect.DeepEqual(local.ToWindowSession(), base.ToWindowSession()) {
		out.ApplyWindowSession(cloneWindowSession(local.ToWindowSession()))
	}
	return out
}

func cloneStringMap(m map[string]string) map[string]string {
	return cloneComparableMap(m)
}

func cloneComparableMap[V comparable](m map[string]V) map[string]V {
	if m == nil {
		return nil
	}
	out := make(map[string]V, len(m))
	maps.Copy(out, m)
	return out
}

func clonePDFPositions(m map[string]PDFPosition) map[string]PDFPosition {
	return cloneComparableMap(m)
}

func cloneExtensionGrant(g ExtensionGrant) ExtensionGrant {
	g.Capabilities = slices.Clone(g.Capabilities)
	return g
}

func cloneExtensionGrants(m map[string]ExtensionGrant) map[string]ExtensionGrant {
	if m == nil {
		return nil
	}
	out := make(map[string]ExtensionGrant, len(m))
	for k, v := range m {
		out[k] = cloneExtensionGrant(v)
	}
	return out
}

func cloneModalState(m *ModalPersistedState) *ModalPersistedState {
	if m == nil {
		return nil
	}
	return &ModalPersistedState{
		Registers:   cloneStringMap(m.Registers),
		GlobalMarks: cloneComparableMap(m.GlobalMarks),
		CmdHistory:  slices.Clone(m.CmdHistory),
		FindHistory: slices.Clone(m.FindHistory),
	}
}

func cloneWorkspaces(m map[string]Workspace) map[string]Workspace {
	if m == nil {
		return nil
	}
	out := make(map[string]Workspace, len(m))
	for k, v := range m {
		out[k] = cloneWorkspace(v)
	}
	return out
}

func cloneWorkspace(w Workspace) Workspace {
	out := Workspace{
		Folders: slices.Clone(w.Folders),
	}
	out.ApplyWindowSession(cloneWindowSession(w.ToWindowSession()))
	if len(w.Windows) > 0 {
		out.Windows = make(map[string]WindowSession, len(w.Windows))
		for k, ws := range w.Windows {
			out.Windows[k] = cloneWindowSession(ws)
		}
	}
	return out
}

func cloneWindowSession(ws WindowSession) WindowSession {
	out := ws
	out.Layout = cloneLayout(ws.Layout)
	if ws.RightNavigator != nil {
		n := *ws.RightNavigator
		out.RightNavigator = &n
	}
	if ws.RightSidebar != nil {
		rs := *ws.RightSidebar
		out.RightSidebar = &rs
	}
	if len(ws.Terminals) > 0 {
		out.Terminals = make([]TermTab, len(ws.Terminals))
		for i, tt := range ws.Terminals {
			out.Terminals[i] = cloneTermTab(tt)
		}
	}
	out.Bookmarks = slices.Clone(ws.Bookmarks)
	return out
}

func cloneLayout(l *Layout) *Layout {
	if l == nil {
		return nil
	}
	out := *l
	if len(l.Tabs) > 0 {
		out.Tabs = make([]Tab, len(l.Tabs))
		for i, tab := range l.Tabs {
			t := tab
			t.Folds = slices.Clone(tab.Folds)
			if tab.Diff != nil {
				d := *tab.Diff
				t.Diff = &d
			}
			out.Tabs[i] = t
		}
	}
	out.First = cloneLayout(l.First)
	out.Second = cloneLayout(l.Second)
	return &out
}

func cloneTermTab(tt TermTab) TermTab {
	out := tt
	out.Panes = slices.Clone(tt.Panes)
	out.Root = cloneTermLayout(tt.Root)
	return out
}

func cloneTermLayout(tl *TermLayout) *TermLayout {
	if tl == nil {
		return nil
	}
	out := *tl
	out.First = cloneTermLayout(tl.First)
	out.Second = cloneTermLayout(tl.Second)
	return &out
}
