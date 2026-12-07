package automation

import "testing"

func TestFindNodeMatchesSemanticFieldsAndScope(t *testing.T) {
	tree := Tree{
		Focus: "field",
		Nodes: []Node{
			{ID: "panel", Role: "group", Label: "Editor group 1"},
			{ID: "field", Parent: "panel", Role: "textField", Key: "/tmp/a.go", Label: "a.go", Value: "package a", States: []string{"focusable", "multiline"}, Actions: []string{"focus", "setValue"}},
			{ID: "other", Role: "textField", Label: "a.go", States: []string{"focusable"}},
		},
	}
	node, err := FindNode(tree, NodeQuery{
		Role:          "textField",
		LabelContains: "a.go",
		ValueContains: "package",
		States:        []string{"multiline"},
		Actions:       []string{"setValue"},
		Focused:       true,
		Within:        &NodeQuery{Role: "group", LabelContains: "Editor group"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if node.ID != "field" {
		t.Fatalf("node = %+v", node)
	}
}

func TestFindNodeRejectsZeroAndMultipleMatches(t *testing.T) {
	tree := Tree{Nodes: []Node{{ID: "one", Role: "button", Label: "Save"}, {ID: "two", Role: "button", Label: "Save"}}}
	if _, err := FindNode(tree, NodeQuery{Role: "button", Label: "Missing"}); err == nil {
		t.Fatal("missing node matched")
	}
	if _, err := FindNode(tree, NodeQuery{Role: "button", Label: "Save"}); err == nil {
		t.Fatal("ambiguous node matched")
	}
}
