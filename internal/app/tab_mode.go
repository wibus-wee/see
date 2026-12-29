package app

// tabMode classifies what a group's active tab renders so groupContent
// dispatches every diff, preview, and document mode exhaustively without
// falling through to the empty "No Editor" placeholder.
type tabMode int

const (
	tabModeEmpty tabMode = iota
	tabModeCommit
	tabModeSearchEdit
	tabModeBranchDiff
	tabModeUncommittedReview
	tabModePRReview
	tabModePRList
	tabModeGitLog
	tabModeRevision
	tabModeSelectionHistory
	tabModeLocalHistory
	tabModeGitConflict
	tabModeDiffLoading
	tabModeDiffNoChanges
	tabModeDiff
	tabModeDocument
)

func (a *App) resolveTabMode(g *group) (tabMode, *gitDiffTab, *doc) {
	if g == nil {
		return tabModeEmpty, nil, nil
	}
	if v := g.diffs[g.active]; v != nil {
		switch {
		case v.commit != nil:
			return tabModeCommit, v, nil
		case v.search != nil:
			return tabModeSearchEdit, v, nil
		case v.branch != nil:
			return tabModeBranchDiff, v, nil
		case v.uncommitted != nil:
			return tabModeUncommittedReview, v, nil
		case v.review != nil:
			return tabModePRReview, v, nil
		case v.prList:
			return tabModePRList, v, nil
		case v.log != nil:
			return tabModeGitLog, v, nil
		case v.revision != nil:
			return tabModeRevision, v, nil
		case v.selectionHistory != nil:
			return tabModeSelectionHistory, v, nil
		case v.localHistory != nil:
			return tabModeLocalHistory, v, nil
		case v.conflict != nil:
			return tabModeGitConflict, v, nil
		case v.state == nil:
			return tabModeDiffLoading, v, nil
		case v.change && v.patch.OldName == "" && v.patch.NewName == "":
			return tabModeDiffNoChanges, v, nil
		default:
			return tabModeDiff, v, nil
		}
	}
	if d := a.docs[tabPath(g.active)]; d != nil {
		return tabModeDocument, nil, d
	}
	return tabModeEmpty, nil, nil
}

// onDiffSettingsChanged propagates diff preference changes (such as
// HideWhitespaceChanges) to every open diff tab and triggers reactive refreshes.
func (a *App) onDiffSettingsChanged() {
	a.updateDiffWhitespace()
}

// onDocumentSaved invalidates file-backed preview caches after a document is
// written to disk so open hex views reload fresh bytes and size.
func (a *App) onDocumentSaved(d *doc) {
	if d == nil {
		return
	}
	a.resetHexView(d)
}

// onTabVisibilityChanged reconciles media lifecycle state whenever active tab
// visibility or preview mode changes across groups.
func (a *App) onTabVisibilityChanged() {
	a.pauseHiddenVideos()
	a.pruneInactivePaneInlays()
}
