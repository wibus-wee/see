package ops

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"see/internal/e2e"
	"strings"
	"testing"
)

func TestDocumentOperationsUseAccessibilityContract(t *testing.T) {
	dir := t.TempDir()
	recorder, err := e2e.NewRecorder(filepath.Join(dir, "run"))
	if err != nil {
		t.Fatal(err)
	}
	driver := &fakeDriver{tree: Tree{
		Focus: "editor",
		Nodes: []Node{{
			ID:          "editor",
			Role:        "textField",
			Key:         "/run/drafts/untitled",
			Label:       "Untitled",
			Value:       "hello",
			Description: "Unsaved Changes",
			States:      []string{"focusable", "multiline"},
		}},
	}}
	runner := e2e.NewRunner(driver, recorder)

	created, err := e2e.Do(context.Background(), runner, DocumentNewOp{Window: 1})
	if err != nil {
		t.Fatal(err)
	}
	if created.Document.Key != "/run/drafts/untitled" || !created.Document.Dirty || created.Document.Value != "hello" {
		t.Fatalf("new document = %+v", created.Document)
	}
	edited, err := e2e.Do(context.Background(), runner, DocumentEditOp{Window: 1, Text: "secret content"})
	if err != nil {
		t.Fatal(err)
	}
	if !edited.Accepted || !edited.Settled || edited.Bytes != len("secret content") {
		t.Fatalf("edit = %+v", edited)
	}
	read, err := e2e.Do(context.Background(), runner, DocumentReadOp{Window: 1})
	if err != nil {
		t.Fatal(err)
	}
	if read.Document.Value != "hello" || read.Document.ValueBytes != 5 || read.Document.Lines != 1 {
		t.Fatalf("read = %+v", read.Document)
	}
	if err := recorder.Finish(nil); err != nil {
		t.Fatal(err)
	}

	if len(driver.inputs) != 2 || driver.inputs[0].Type != "key" || driver.inputs[1].Type != "text" {
		t.Fatalf("inputs = %+v", driver.inputs)
	}
	data, err := os.ReadFile(filepath.Join(dir, "run", "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "secret content") || strings.Contains(string(data), `"value":"hello"`) {
		t.Fatalf("durable events contain document text: %s", data)
	}
	artifact, err := os.ReadFile(filepath.Join(dir, "run", read.Artifact.Path))
	if err != nil {
		t.Fatal(err)
	}
	var tree Tree
	if err := json.Unmarshal(artifact, &tree); err != nil {
		t.Fatal(err)
	}
	if len(tree.Nodes) != 1 || tree.Nodes[0].Value != "hello" {
		t.Fatalf("artifact tree = %+v", tree.Nodes)
	}
}
