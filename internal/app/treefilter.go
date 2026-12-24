package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"see/internal/treefilter"
)

// treeFilter is the file tree's filter, as Xcode's navigator filter: the
// files whose paths hold every word of the query, and the folders they are
// in, open. It filters the workspace's file list, so it finds files in
// folders the tree has not opened yet.
type treeFilter struct {
	query     string // what the field holds
	input     *ui.Signal[string]
	selected  *ui.Signal[string]
	list      *ui.TreeElement[string, string]
	revision  *ui.Signal[int]
	rows      []string
	listQuery string
	tree      map[string][]string // a folder's matching entries, by path
	roots     []string            // the root's entries
	forQuery  string              // the query tree is built for
	matches   int                 // the files that match, not counting their folders
	field     ui.Element          // the field, which Filter Files focuses
	focus     bool                // the field is to take the keys
	focusTree bool
	modalNav  PanelModalNavigator
	savedOpen []string // the folders open before filtering began
	saved     bool
}

func (f *treeFilter) initView() {
	if f.input == nil {
		f.input = ui.NewSignal(f.query)
		f.selected = ui.NewSignal("")
		f.revision = ui.NewSignal(0)
	}
}

func (f *treeFilter) refreshView() {
	if f.revision != nil {
		f.revision.Set(f.revision.Peek() + 1)
	}
}

func (f *treeFilter) clearQuery() {
	f.query = ""
	if f.input != nil {
		f.input.Set("")
	}
}

// filtering reports whether the tree shows a filter's matches.
func (a *App) filtering() bool { return strings.TrimSpace(a.filter.query) != "" }

// syncFilter builds the tree of the filter's matches when the query or the
// file list changed, and puts the tree back as it was when the filter
// clears.
func (a *App) syncFilter() {
	f := &a.filter
	q := strings.TrimSpace(f.query)
	if q == "" {
		if f.saved {
			a.treeOpen.Clear()
			for _, dir := range f.savedOpen {
				a.treeOpen.Add(dir)
			}
			f.saved = false
		}
		f.forQuery, f.tree, f.roots, f.matches = "", nil, nil, 0
		return
	}
	if f.forQuery == q {
		return
	}
	if a.quick.files == nil {
		a.ensureFiles()
		f.forQuery, f.tree, f.roots, f.matches = q, nil, nil, 0
		return
	}
	f.forQuery = q
	files := slices.DeleteFunc(slices.Clone(a.quick.files), a.hiddenPath)
	if len(a.workspaceFolders) > 1 {
		f.tree, f.roots, f.matches = treefilter.BuildWorkspaceTree(a.workspaceFolderPaths(), files, q)
	} else {
		f.tree, f.roots, f.matches = treefilter.BuildTree(a.root, files, q)
	}
	if !f.saved {
		f.saved = true
		f.savedOpen = a.treeOpen.PeekKeys()
	}
	// Every folder a match is in opens, as a filter's outline shows its
	// matches at once; clearing the filter puts back the folders that
	// were open before.
	a.treeOpen.Clear()
	for dir := range f.tree {
		a.treeOpen.Add(dir)
	}
}
