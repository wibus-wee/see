package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"see/internal/e2e/automation"
	"strings"
	"time"
)

// DocumentNewOp creates an untitled document through the app's New File
// command and waits until its editor is visible. The direct result identifies
// the document; it does not prove that later edits or recovery worked.
type DocumentNewOp struct {
	Window int `json:"window,omitempty"`
}

func (DocumentNewOp) Name() string { return "see.document.new" }

type DocumentNewResult struct {
	Document DocumentState `json:"document"`
	Artifact ArtifactRef   `json:"artifact"`
}

func (op DocumentNewOp) Run(ctx context.Context, c *OperationContext) (DocumentNewResult, error) {
	if err := c.Driver.Input(ctx, op.Window, []InputEvent{{Type: "key", Key: commandShortcut("N")}}); err != nil {
		return DocumentNewResult{}, err
	}
	document, artifact, err := waitForDocument(ctx, c, op.Window, activeEditorQuery())
	if err != nil {
		return DocumentNewResult{}, err
	}
	return DocumentNewResult{Document: document, Artifact: artifact}, nil
}

// DocumentEditOp types text into the focused document. Its direct result is
// input acceptance and frame settlement only; use DocumentReadOp to verify
// what the buffer contains.
type DocumentEditOp struct {
	Window int    `json:"window,omitempty"`
	Text   string `json:"text"`
}

func (DocumentEditOp) Name() string { return "see.document.edit" }

func (op DocumentEditOp) TraceParams() any {
	return fixtureTraceParams{Bytes: len(op.Text), SHA256: fixtureHash([]byte(op.Text))}
}

type DocumentEditResult struct {
	Accepted bool   `json:"accepted"`
	Settled  bool   `json:"settled"`
	Bytes    int    `json:"bytes"`
	SHA256   string `json:"sha256"`
}

func (op DocumentEditOp) Run(ctx context.Context, c *OperationContext) (DocumentEditResult, error) {
	if op.Text == "" {
		return DocumentEditResult{}, errors.New("document edit needs text")
	}
	if err := c.Driver.Input(ctx, op.Window, []InputEvent{{Type: "text", Text: op.Text}}); err != nil {
		return DocumentEditResult{}, err
	}
	if err := c.Driver.Idle(ctx, op.Window, 2*time.Second); err != nil {
		return DocumentEditResult{}, err
	}
	return DocumentEditResult{Accepted: true, Settled: true, Bytes: len(op.Text), SHA256: fixtureHash([]byte(op.Text))}, nil
}

// DocumentReadOp reads one editor through the accessibility tree. Without a
// key or name it reads the focused editor. The full tree is evidence; the
// document value is returned to the caller but omitted from durable operation
// results, which carry size and hash instead.
type DocumentReadOp struct {
	Window       int    `json:"window,omitempty"`
	Key          any    `json:"key,omitempty"`
	DocumentName string `json:"name,omitempty"`
}

func (DocumentReadOp) Name() string { return "see.document.read" }

type DocumentReadResult struct {
	Document DocumentState `json:"document"`
	Artifact ArtifactRef   `json:"artifact"`
}

type DocumentState struct {
	ID          string `json:"id"`
	Key         any    `json:"key,omitempty"`
	Name        string `json:"name"`
	Value       string `json:"-"`
	ValueBytes  int    `json:"valueBytes"`
	ValueSHA256 string `json:"valueSHA256"`
	Lines       int    `json:"lines"`
	Dirty       bool   `json:"dirty"`
	Focused     bool   `json:"focused"`
}

func (op DocumentReadOp) Run(ctx context.Context, c *OperationContext) (DocumentReadResult, error) {
	query := activeEditorQuery()
	if op.Key != nil || op.DocumentName != "" {
		query.Focused = false
		query.Key = op.Key
		query.Label = op.DocumentName
	}
	tree, err := c.Driver.Tree(ctx, op.Window)
	if err != nil {
		return DocumentReadResult{}, err
	}
	artifact, artifactErr := writeDocumentTreeArtifact(c, tree)
	if artifactErr != nil {
		return DocumentReadResult{}, artifactErr
	}
	node, err := automation.FindNode(tree, query)
	if err != nil {
		return DocumentReadResult{}, err
	}
	return DocumentReadResult{Document: documentState(tree, node), Artifact: artifact}, nil
}

func activeEditorQuery() NodeQuery {
	return NodeQuery{Role: "textField", States: []string{"focusable", "multiline"}, Focused: true}
}

func waitForDocument(ctx context.Context, c *OperationContext, window int, query NodeQuery) (DocumentState, ArtifactRef, error) {
	var last Tree
	for {
		tree, err := c.Driver.Tree(ctx, window)
		if err == nil {
			last = tree
			matches := automation.FindNodes(tree, query)
			if len(matches) == 1 {
				artifact, artifactErr := writeDocumentTreeArtifact(c, tree)
				if artifactErr != nil {
					return DocumentState{}, ArtifactRef{}, artifactErr
				}
				return documentState(tree, matches[0]), artifact, nil
			}
			if len(matches) > 1 {
				_, _ = writeDocumentTreeArtifact(c, tree)
				return DocumentState{}, ArtifactRef{}, fmt.Errorf("%w: %d matches for %s", automation.ErrAmbiguousNode, len(matches), automation.DescribeNodeQuery(query))
			}
		}
		select {
		case <-ctx.Done():
			if len(last.Nodes) != 0 {
				_, _ = writeDocumentTreeArtifact(c, last)
			}
			return DocumentState{}, ArtifactRef{}, fmt.Errorf("document editor did not appear: %w", ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func writeDocumentTreeArtifact(c *OperationContext, tree Tree) (ArtifactRef, error) {
	data, err := json.MarshalIndent(tree, "", "  ")
	if err != nil {
		return ArtifactRef{}, err
	}
	return c.WriteArtifact("document-tree", "json", "application/json", data)
}

func documentState(tree Tree, node Node) DocumentState {
	value := node.Value
	lines := 0
	if value != "" {
		lines = strings.Count(value, "\n") + 1
	}
	return DocumentState{
		ID:          node.ID,
		Key:         node.Key,
		Name:        node.Label,
		Value:       value,
		ValueBytes:  len(value),
		ValueSHA256: fixtureHash([]byte(value)),
		Lines:       lines,
		Dirty:       node.Description != "",
		Focused:     node.ID == tree.Focus,
	}
}

func commandShortcut(key string) string {
	if runtime.GOOS == "darwin" {
		return "Cmd+" + key
	}
	return "Ctrl+" + key
}
