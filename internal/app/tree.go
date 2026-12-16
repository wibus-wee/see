package app

import (
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/workspace"
)

// treeRowStep is the indent each level adds in the project navigator and
// the changes tree. treeArrowSize is the width every row keeps for its
// disclosure arrow, whether or not it has one; the other folds in the app
// draw it at 9 to 10, so a row here reads as foldable too.
const (
	treeRowStep   = 12
	treeArrowSize = 9
)

// treeInset returns the leading inset of a tree row at depth.
func treeInset(base float32, depth int) float32 {
	return base + float32(depth)*treeRowStep
}

// treeChevron draws a tree row's disclosure arrow, turned toward the
// content when open, in the muted colour the app's other folds use: Dim is
// what ignored files read in, and a control that hides files must not look
// like one of them.
func treeChevron(open bool) {
	turn := float32(0)
	if open {
		turn = 90
	}

	symbolIcon(icons.Chevron, treeArrowSize, colors().Muted).Style(s.Rotate(turn))
}

// treeArrowSpace keeps a leaf's arrow column empty, so that files and
// folders share the same icon and name columns.
func treeArrowSpace() {
	ui.Box().Style(s.Width(treeArrowSize), s.Height(treeArrowSize), s.NoShrink(true))
}

// treeLabelOptions are what treeLabel draws: a workspace member's project
// icon or a folder's open or closed icon or file icon, then the name.
type treeLabelOptions struct {
	Name     string
	Dir      bool
	Open     bool
	IconSize float32
	FontSize float32
	Dim      bool
	Project  bool
}

// treeIcon draws a folder's open or closed icon, or a file's icon.
func treeIcon(name string, dir, open bool, size float32) {
	if dir {
		folderGlyph(open, size)
	} else {
		fileIcon(name, size)
	}
}

// treeLabel draws a row of a file tree and returns its name's text, for
// callers to decorate as their tree needs.
func treeLabel(o treeLabelOptions) ui.Element {
	if o.Project {
		symbolIcon(icons.Related, o.IconSize, colors().Muted)
	} else {
		treeIcon(o.Name, o.Dir, o.Open, o.IconSize)
	}
	t := ui.Text(o.Name).Style(s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1)).TruncateMiddle()
	if o.FontSize > 0 {
		t.Style(s.FontSize(o.FontSize))
	}
	if o.Dim {
		t.Style(s.TextColor(dimColor))
	}
	return t
}

// pathTreeNode is an item of a path tree, with the folders leading to it.
type pathTreeNode[T any] struct {
	name     string
	path     string
	item     T
	leaf     bool
	children []*pathTreeNode[T]
}

// buildPathTree arranges items into folders by their path, folders first
// and each level in natural name order.
func buildPathTree[T any](items []T, path func(T) string) []*pathTreeNode[T] {
	root := &pathTreeNode[T]{}
	for i := range items {
		itemPath := filepath.ToSlash(path(items[i]))
		parts := strings.Split(itemPath, "/")
		node := root
		for j, part := range parts {
			if j == len(parts)-1 {
				node.children = append(node.children, &pathTreeNode[T]{name: part, path: itemPath, item: items[i], leaf: true})
				break
			}
			dirPath := strings.Join(parts[:j+1], "/")
			var dir *pathTreeNode[T]
			for _, child := range node.children {
				if !child.leaf && child.name == part {
					dir = child
					break
				}
			}
			if dir == nil {
				dir = &pathTreeNode[T]{name: part, path: dirPath}
				node.children = append(node.children, dir)
			}
			node = dir
		}
	}
	sortPathTree(root.children)
	return root.children
}

func sortPathTree[T any](nodes []*pathTreeNode[T]) {
	slices.SortStableFunc(nodes, func(a, b *pathTreeNode[T]) int {
		if a.leaf != b.leaf {
			if !a.leaf {
				return -1
			}
			return 1
		}
		return workspace.Compare(a.name, b.name)
	})
	for _, node := range nodes {
		if !node.leaf {
			sortPathTree(node.children)
		}
	}
}

// pathTreeItems returns the leaves under node, at any depth.
func pathTreeItems[T any](node *pathTreeNode[T]) []T {
	if node.leaf {
		return []T{node.item}
	}
	var items []T
	for _, child := range node.children {
		items = append(items, pathTreeItems(child)...)
	}
	return items
}

// walkPathTree visits each row shown, skipping the children of the
// folders closed reports as folded.
func walkPathTree[T any](nodes []*pathTreeNode[T], closed func(path string) bool, visit func(node *pathTreeNode[T], depth int)) {
	var walk func([]*pathTreeNode[T], int)
	walk = func(nodes []*pathTreeNode[T], depth int) {
		for _, node := range nodes {
			visit(node, depth)
			if !node.leaf && !closed(node.path) {
				walk(node.children, depth+1)
			}
		}
	}
	walk(nodes, 0)
}

// outlinePrefix draws a tree row's indentation and disclosure arrow from
// the app icon set, so file, find, outline and call trees share the
// sidebar's fold chevron.
func outlinePrefix(indent float32) func(ui.TreeRow) {
	return func(r ui.TreeRow) {
		ui.Box().Style(s.Width(func() float32 { return float32(r.Depth()) * indent }), s.NoShrink(true))
		r.Arrow().Style(s.Width(16), s.Height(16), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Show(r.HasChildren, func() {
				ui.DynamicOn(r.Expanded, treeChevron)
			})
		})
	}
}

func treeKey[T comparable](item T) T { return item }

func selectedTreeRows[T comparable](roots []T, children func(T) []T, expanded *ui.Set[T]) []T {
	var rows []T
	var visit func([]T)
	visit = func(items []T) {
		for _, item := range items {
			rows = append(rows, item)
			if expanded.Has(item) {
				visit(children(item))
			}
		}
	}
	visit(roots)
	return rows
}
