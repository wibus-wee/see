package app

import (
	"fmt"
	"strings"

	"see/internal/lsp"
)

const outlineMethodKind = 6
const outlineReceiverGroupKind = -1

type outlineTree struct {
	roots      []string
	nodes      map[string]outlineTreeNode
	children   map[string][]string
	symbolKeys []string
	open       []string
}

type outlineTreeNode struct {
	name, filterName, detail string
	kind, line               int
	symbolIndex, jumpIndex   int
}

func buildOutlineTree(symbols []lsp.DocumentSymbol, groupByType bool) outlineTree {
	tree := outlineTree{
		nodes:      make(map[string]outlineTreeNode, len(symbols)),
		children:   make(map[string][]string),
		symbolKeys: make([]string, len(symbols)),
	}
	type sibling struct {
		parent, name string
		kind         int
	}
	occurrences := make(map[sibling]int)
	var stack []string
	for i, symbol := range symbols {
		depth := min(max(symbol.Depth, 0), len(stack))
		stack = stack[:depth]
		parent := ""
		if depth > 0 {
			parent = stack[depth-1]
		}
		s := sibling{parent: parent, name: symbol.Name, kind: symbol.Kind}
		key := fmt.Sprintf("symbol:%s:%d:%q:%d", parent, symbol.Kind, symbol.Name, occurrences[s])
		occurrences[s]++
		tree.nodes[key] = outlineTreeNode{
			name:        symbol.Name,
			filterName:  strings.ToLower(symbol.Name),
			detail:      symbol.Detail,
			kind:        symbol.Kind,
			line:        symbol.Position.Line + 1,
			symbolIndex: i,
			jumpIndex:   i,
		}
		tree.symbolKeys[i] = key
		if parent == "" {
			tree.roots = append(tree.roots, key)
		} else {
			tree.children[parent] = append(tree.children[parent], key)
		}
		stack = append(stack, key)
	}
	if groupByType {
		tree.groupGoMethods()
	}
	return tree
}

func (tree *outlineTree) groupGoMethods() {
	typeKeys := make(map[string]string)
	for _, key := range tree.symbolKeys {
		node := tree.nodes[key]
		switch node.kind {
		case 5, 11, 23:
			if name := goTypeName(node.name); name != "" {
				typeKeys[name] = key
			}
		}
	}

	methods := make(map[string][]string)
	for _, key := range tree.roots {
		node := tree.nodes[key]
		receiver, shortName, ok := goReceiverMethod(node.name, node.kind)
		if !ok {
			continue
		}
		node.name = shortName
		node.filterName = strings.ToLower(node.filterName + " " + shortName)
		tree.nodes[key] = node
		methods[receiver] = append(methods[receiver], key)
	}
	if len(methods) == 0 {
		return
	}

	grouped := make(map[string]bool)
	firstSynthetic := make(map[string]string)
	for receiver, keys := range methods {
		parent, hasType := typeKeys[receiver]
		if !hasType {
			parent = "receiver:" + receiver
			first := tree.nodes[keys[0]]
			tree.nodes[parent] = outlineTreeNode{
				name:        receiver,
				filterName:  strings.ToLower(receiver),
				kind:        outlineReceiverGroupKind,
				line:        first.line,
				symbolIndex: -1,
				jumpIndex:   first.jumpIndex,
			}
			firstSynthetic[keys[0]] = parent
		}
		tree.children[parent] = append(tree.children[parent], keys...)
		for _, key := range keys {
			grouped[key] = true
		}
	}

	roots := make([]string, 0, len(tree.roots)-len(grouped)+len(firstSynthetic))
	for _, key := range tree.roots {
		if parent, first := firstSynthetic[key]; first {
			roots = append(roots, parent)
		}
		if !grouped[key] {
			roots = append(roots, key)
		}
	}
	tree.roots = roots
}

func goReceiverMethod(name string, kind int) (receiver, method string, ok bool) {
	if kind != outlineMethodKind || !strings.HasPrefix(name, "(") {
		return "", "", false
	}
	end := strings.Index(name, ").")
	if end < 0 {
		return "", "", false
	}
	receiver = strings.TrimSpace(name[1:end])
	receiver = strings.TrimSpace(strings.TrimPrefix(receiver, "*"))
	receiver = goTypeName(receiver)
	method = strings.TrimSpace(name[end+2:])
	return receiver, method, receiver != "" && method != ""
}

func goTypeName(name string) string {
	name = strings.TrimSpace(name)
	if i := strings.IndexByte(name, '['); i >= 0 {
		name = name[:i]
	}
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		name = name[i+1:]
	}
	return strings.TrimSpace(name)
}

func (tree outlineTree) filtered(query string) outlineTree {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return tree
	}
	filtered := outlineTree{
		nodes:      make(map[string]outlineTreeNode),
		children:   make(map[string][]string),
		symbolKeys: tree.symbolKeys,
	}
	var keep func(string) bool
	keep = func(key string) bool {
		node, ok := tree.nodes[key]
		if !ok {
			return false
		}
		var children []string
		for _, child := range tree.children[key] {
			if keep(child) {
				children = append(children, child)
			}
		}
		if !strings.Contains(node.filterName, query) && len(children) == 0 {
			return false
		}
		filtered.nodes[key] = node
		if len(children) > 0 {
			filtered.children[key] = children
			filtered.open = append(filtered.open, key)
		}
		return true
	}
	for _, root := range tree.roots {
		if keep(root) {
			filtered.roots = append(filtered.roots, root)
		}
	}
	return filtered
}
