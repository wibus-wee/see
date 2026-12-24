package automation

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// NodeQuery selects accessibility nodes by their stable semantic contract.
// Empty exact-match fields are ignored. States and Actions must all be
// present. Focused only applies when true; false means focus does not matter.
// Within scopes the match to a descendant of another accessibility node.
type NodeQuery struct {
	Role          string     `json:"role,omitempty"`
	Key           any        `json:"key,omitempty"`
	Label         string     `json:"label,omitempty"`
	LabelContains string     `json:"labelContains,omitempty"`
	Value         string     `json:"value,omitempty"`
	ValueContains string     `json:"valueContains,omitempty"`
	Placeholder   string     `json:"placeholder,omitempty"`
	Description   string     `json:"description,omitempty"`
	States        []string   `json:"states,omitempty"`
	Actions       []string   `json:"actions,omitempty"`
	Focused       bool       `json:"focused,omitempty"`
	Within        *NodeQuery `json:"within,omitempty"`
}

var (
	errNoMatchingNode = errors.New("no accessibility node matches query")
	ErrAmbiguousNode  = errors.New("more than one accessibility node matches query")
)

func FindNodes(tree Tree, query NodeQuery) []Node {
	var out []Node
	for _, node := range tree.Nodes {
		if nodeMatches(tree, node, query) {
			out = append(out, node)
		}
	}
	return out
}

func FindNode(tree Tree, query NodeQuery) (Node, error) {
	matches := FindNodes(tree, query)
	switch len(matches) {
	case 0:
		return Node{}, fmt.Errorf("%w: %s", errNoMatchingNode, DescribeNodeQuery(query))
	case 1:
		return matches[0], nil
	default:
		return Node{}, fmt.Errorf("%w: %d matches for %s", ErrAmbiguousNode, len(matches), DescribeNodeQuery(query))
	}
}

func nodeMatches(tree Tree, node Node, query NodeQuery) bool {
	if query.Role != "" && node.Role != query.Role {
		return false
	}
	if query.Key != nil && !reflect.DeepEqual(node.Key, query.Key) {
		return false
	}
	if query.Label != "" && node.Label != query.Label {
		return false
	}
	if query.LabelContains != "" && !strings.Contains(node.Label, query.LabelContains) {
		return false
	}
	if query.Value != "" && node.Value != query.Value {
		return false
	}
	if query.ValueContains != "" && !strings.Contains(node.Value, query.ValueContains) {
		return false
	}
	if query.Placeholder != "" && node.Placeholder != query.Placeholder {
		return false
	}
	if query.Description != "" && node.Description != query.Description {
		return false
	}
	for _, state := range query.States {
		if !hasString(node.States, state) {
			return false
		}
	}
	for _, action := range query.Actions {
		if !hasString(node.Actions, action) {
			return false
		}
	}
	if query.Focused && node.ID != tree.Focus {
		return false
	}
	if query.Within != nil && !hasMatchingAncestor(tree, node, *query.Within) {
		return false
	}
	return true
}

func hasMatchingAncestor(tree Tree, node Node, ancestor NodeQuery) bool {
	byID := make(map[string]Node, len(tree.Nodes))
	for _, item := range tree.Nodes {
		byID[item.ID] = item
	}
	seen := map[string]bool{}
	for current := node; current.Parent != ""; {
		if seen[current.ID] {
			return false
		}
		seen[current.ID] = true
		parent, ok := byID[current.Parent]
		if !ok {
			return false
		}
		if nodeMatches(tree, parent, ancestor) {
			return true
		}
		current = parent
	}
	return false
}

func hasString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func DescribeNodeQuery(query NodeQuery) string {
	parts := make([]string, 0, 5)
	if query.Role != "" {
		parts = append(parts, "role="+query.Role)
	}
	if query.Label != "" {
		parts = append(parts, "label="+strconv.Quote(query.Label))
	}
	if query.LabelContains != "" {
		parts = append(parts, "labelContains="+strconv.Quote(query.LabelContains))
	}
	if query.Key != nil {
		if key, ok := query.Key.(string); ok {
			parts = append(parts, "key="+strconv.Quote(key))
		} else {
			parts = append(parts, "key=<typed>")
		}
	}
	if query.Focused {
		parts = append(parts, "focused")
	}
	if len(parts) == 0 {
		return "unconstrained query"
	}
	return strings.Join(parts, " ")
}
