package app

import (
	"path/filepath"
	"slices"
	"strings"

	"see/internal/search"
)

type findCompactNode struct {
	key          findKey
	label        string
	totalMatches int
	dirs         []*findCompactNode
	files        []string
}

func (n *findCompactNode) childrenKeys() []findKey {
	out := make([]findKey, 0, len(n.dirs)+len(n.files))
	for _, d := range n.dirs {
		out = append(out, d.key)
	}
	for _, p := range n.files {
		out = append(out, findKey{path: p, match: -1})
	}
	return out
}

type findRawFile struct {
	path, base string
	matches    int
}

type findRawDir struct {
	name, relKey string
	parent       *findRawDir
	children     map[string]*findRawDir
	childNames   []string
	files        []findRawFile
	dirty        bool
	cached       *findCompactNode
}

type findCompactTree struct {
	roots []findKey
	nodes map[findKey]*findCompactNode
	raw   *findRawDir
}

func compareFindRawFile(x, y findRawFile) int {
	if c := strings.Compare(x.base, y.base); c != 0 {
		return c
	}
	return strings.Compare(x.path, y.path)
}

func (r *findRawDir) markDirty() {
	for cur := r; cur != nil && !cur.dirty; cur = cur.parent {
		cur.dirty = true
	}
}

func (t *findCompactTree) dirForDisplay(display string, create bool) *findRawDir {
	dir := filepath.ToSlash(filepath.Dir(display))
	if dir == "." || dir == "" {
		return t.raw
	}
	cur := t.raw
	var prefix string
	for _, seg := range strings.Split(dir, "/") {
		if seg == "" || seg == "." {
			continue
		}
		if prefix == "" {
			prefix = seg
		} else {
			prefix += "/" + seg
		}
		child := cur.children[seg]
		if child == nil {
			if !create {
				return nil
			}
			child = &findRawDir{
				name:     seg,
				relKey:   prefix,
				parent:   cur,
				children: make(map[string]*findRawDir),
			}
			cur.children[seg] = child
			i, _ := slices.BinarySearch(cur.childNames, seg)
			cur.childNames = slices.Insert(cur.childNames, i, seg)
		}
		cur = child
	}
	return cur
}

func (t *findCompactTree) addRawFile(display, path string, matches int) {
	cur := t.dirForDisplay(display, true)
	entry := findRawFile{path: path, base: filepath.Base(path), matches: matches}
	i, found := slices.BinarySearchFunc(cur.files, entry, compareFindRawFile)
	if found {
		cur.files[i].matches = matches
	} else {
		cur.files = slices.Insert(cur.files, i, entry)
	}
	cur.markDirty()
}

func (t *findCompactTree) updateRawFile(display, path string, delta int) {
	cur := t.dirForDisplay(display, false)
	if cur == nil {
		return
	}
	entry := findRawFile{path: path, base: filepath.Base(path)}
	if i, found := slices.BinarySearchFunc(cur.files, entry, compareFindRawFile); found {
		cur.files[i].matches += delta
		cur.markDirty()
	}
}

func (t *findCompactTree) rebuild() []findKey {
	if !t.raw.dirty {
		return nil
	}
	var newDirs []findKey
	var build func(r *findRawDir) *findCompactNode
	build = func(r *findRawDir) *findCompactNode {
		if !r.dirty && r.cached != nil {
			return r.cached
		}
		label, keyRel, cur := r.name, r.relKey, r
		for len(cur.files) == 0 && len(cur.children) == 1 {
			only := cur.children[cur.childNames[0]]
			only.dirty, only.cached = false, nil
			label += "/" + only.name
			cur = only
		}
		node := &findCompactNode{
			key:   findKey{path: keyRel, match: -2, dir: true},
			label: label,
			dirs:  make([]*findCompactNode, 0, len(cur.childNames)),
			files: make([]string, 0, len(cur.files)),
		}
		for _, name := range cur.childNames {
			child := build(cur.children[name])
			node.dirs = append(node.dirs, child)
			node.totalMatches += child.totalMatches
		}
		for _, f := range cur.files {
			node.files = append(node.files, f.path)
			node.totalMatches += f.matches
		}
		if _, existed := t.nodes[node.key]; !existed {
			newDirs = append(newDirs, node.key)
		}
		t.nodes[node.key] = node
		r.cached, r.dirty = node, false
		return node
	}
	t.roots = make([]findKey, 0, len(t.raw.childNames)+len(t.raw.files))
	for _, name := range t.raw.childNames {
		t.roots = append(t.roots, build(t.raw.children[name]).key)
	}
	for _, f := range t.raw.files {
		t.roots = append(t.roots, findKey{path: f.path, match: -1})
	}
	t.raw.dirty = false
	return newDirs
}

func (t *findCompactTree) applyBatch(a *App, added []search.File, updated []findMatchDelta) []findKey {
	for _, f := range added {
		t.addRawFile(filepath.ToSlash(a.workspacePath(f.Path)), f.Path, len(f.Matches))
	}
	for _, u := range updated {
		t.updateRawFile(filepath.ToSlash(a.workspacePath(u.path)), u.path, u.delta)
	}
	return t.rebuild()
}

func (a *App) ensureCompactFindTree() *findCompactTree {
	if a.find.compactCache != nil {
		return a.find.compactCache
	}
	tree := &findCompactTree{
		nodes: make(map[findKey]*findCompactNode),
		raw:   &findRawDir{children: make(map[string]*findRawDir), dirty: true},
	}
	for _, f := range a.find.results {
		tree.addRawFile(filepath.ToSlash(a.workspacePath(f.Path)), f.Path, len(f.Matches))
	}
	tree.rebuild()
	a.find.compactCache = tree
	return tree
}

func (a *App) expandCompactFindDirs() {
	f := &a.find
	tree := a.ensureCompactFindTree()
	if f.manualFolded == nil {
		f.manualFolded = make(map[findKey]bool)
	}
	for k := range tree.nodes {
		if !f.manualFolded[k] {
			f.expanded.Add(k)
		}
	}
}
