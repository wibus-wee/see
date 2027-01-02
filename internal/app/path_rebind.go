package app

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/workspace"
)

// rebindPath migrates open-group tabs, previews, diffs, minimaps, cycle state,
// closed-tab history, and recents from oldPath to newPath. When exact is false,
// any path equal to or nested under oldPath is rebased onto newPath (for folder
// renames); when exact is true, only exact matches of oldPath are rebound (for
// untitled Save-As).
func (a *App) rebindPath(oldPath, newPath string, exact, applyPrefs bool) {
	if oldPath == "" || newPath == "" || oldPath == newPath {
		return
	}
	mapPath := func(p string) (string, bool) {
		if p == "" {
			return p, false
		}
		if exact {
			if p == oldPath {
				return newPath, true
			}
			return p, false
		}
		if !workspace.Within(oldPath, p) {
			return p, false
		}
		rel, err := filepath.Rel(oldPath, p)
		if err != nil {
			return p, false
		}
		return filepath.Join(newPath, rel), true
	}

	for i := range a.closed {
		if next, ok := mapPath(a.closed[i].path); ok {
			a.closed[i].path = next
		}
	}
	for i, p := range a.recents {
		if next, ok := mapPath(p); ok {
			a.recents[i] = next
		}
	}

	for _, g := range a.groups() {
		touched := false
		var diffRemap map[string]string

		if len(g.diffs) > 0 {
			type diffMove struct {
				oldKey string
				newKey string
				tab    *gitDiffTab
			}
			var moves []diffMove
			for key, v := range g.diffs {
				if v == nil {
					continue
				}
				switch {
				case v.localHistory != nil:
					if next, ok := mapPath(v.localHistory.path); ok {
						v.localHistory.path = next
						v.localHistory.name = filepath.Base(next)
						v.name = filepath.Base(next)
						newKey := localHistoryTab(next)
						if newKey != key {
							moves = append(moves, diffMove{oldKey: key, newKey: newKey, tab: v})
						}
						touched = true
					}
				case v.revision != nil:
					if next, ok := mapPath(v.revision.path); ok {
						v.revision.path = next
						v.name = filepath.Base(next)
						newKey := revisionPrefix + next
						if newKey != key {
							moves = append(moves, diffMove{oldKey: key, newKey: newKey, tab: v})
						}
						touched = true
					}
				case v.search != nil:
					searchChanged := false
					for _, f := range v.search.files {
						if f == nil {
							continue
						}
						if next, ok := mapPath(f.path); ok {
							f.path = next
							searchChanged = true
						}
					}
					if searchChanged {
						if v.search.revision != nil {
							v.search.revision.Set(v.search.revision.Peek() + 1)
						}
						touched = true
					}
				}
			}
			if len(moves) > 0 {
				diffRemap = make(map[string]string, len(moves))
				for _, mv := range moves {
					delete(g.diffs, mv.oldKey)
					diffRemap[mv.oldKey] = mv.newKey
				}
				for _, mv := range moves {
					g.diffs[mv.newKey] = mv.tab
				}
			}
		}

		remapTab := func(tab string) (string, bool) {
			if tab == "" {
				return tab, false
			}
			if diffRemap != nil {
				if next, ok := diffRemap[tab]; ok {
					return next, true
				}
			}
			if isMarkdownTab(tab) {
				if next, ok := mapPath(tabPath(tab)); ok {
					return markdownTab(next), true
				}
				return tab, false
			}
			if strings.HasPrefix(tab, localHistoryDiffPrefix) {
				if next, ok := mapPath(strings.TrimPrefix(tab, localHistoryDiffPrefix)); ok {
					return localHistoryTab(next), true
				}
				return tab, false
			}
			if strings.HasPrefix(tab, revisionPrefix) {
				if next, ok := mapPath(strings.TrimPrefix(tab, revisionPrefix)); ok {
					return revisionPrefix + next, true
				}
				return tab, false
			}
			if isDiffTab(tab) {
				return tab, false
			}
			return mapPath(tab)
		}

		for i, tab := range g.order {
			if next, ok := remapTab(tab); ok {
				g.order[i] = next
				touched = true
			}
		}
		for i, tab := range g.mru {
			if next, ok := remapTab(tab); ok {
				g.mru[i] = next
				touched = true
			}
		}
		for i, tab := range g.cycle {
			if next, ok := remapTab(tab); ok {
				g.cycle[i] = next
				touched = true
			}
		}
		if next, ok := remapTab(g.active); ok {
			g.active = next
			touched = true
		}
		if next, ok := remapTab(g.preview); ok {
			g.preview = next
			touched = true
		}
		if next, ok := remapTab(g.tabRevealPath); ok {
			g.tabRevealPath = next
			touched = true
		}

		if rebindMap(g.eds, mapPath, func(next string, st *editor.State) {
			if st != nil {
				st.Label = filepath.Base(next)
				if applyPrefs {
					a.applyEditorPrefs(st)
				}
				if d := a.docs[next]; d != nil {
					a.resetDocumentEditorConfig(d)
					a.applyEditorIndent(d, st)
				}
			}
		}) {
			touched = true
		}
		if rebindMap(g.minimaps, mapPath, nil) {
			touched = true
		}
		if rebindMap(g.pending, mapPath, nil) {
			touched = true
		}
		if rebindMap(g.markdownPreview, mapPath, nil) {
			touched = true
		}
		if rebindMap(g.splits, mapPath, nil) {
			touched = true
		}
		if rebindMap(g.hexPreview, mapPath, nil) {
			touched = true
		}
		if rebindMap(g.hexControls, mapPath, func(_ string, v *hexControl) {
			if v != nil && v.cancel != nil {
				v.cancel()
				v.cancel = nil
				v.searching = false
				v.seq++
			}
		}) {
			touched = true
		}
		if rebindMap(g.hexLists, mapPath, nil) {
			touched = true
		}
		if rebindMap(g.modalSessions, mapPath, nil) {
			touched = true
		}

		if touched {
			g.touch()
		}
	}
}

func rebindMap[V any](m map[string]V, mapPath func(string) (string, bool), onMove func(next string, v V)) bool {
	if len(m) == 0 {
		return false
	}
	type moved struct {
		oldKey string
		newKey string
		val    V
	}
	var moves []moved
	for k, v := range m {
		if next, ok := mapPath(k); ok {
			moves = append(moves, moved{oldKey: k, newKey: next, val: v})
		}
	}
	if len(moves) == 0 {
		return false
	}
	for _, mv := range moves {
		delete(m, mv.oldKey)
	}
	for _, mv := range moves {
		if onMove != nil {
			onMove(mv.newKey, mv.val)
		}
		m[mv.newKey] = mv.val
	}
	return true
}
