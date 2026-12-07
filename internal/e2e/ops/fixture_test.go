package ops

import (
	"context"
	"os"
	"path/filepath"
	"see/internal/e2e"
	"strings"
	"testing"
)

func TestFixtureOperationsMutateAndRecordEvidence(t *testing.T) {
	dir := t.TempDir()
	recorder, err := e2e.NewRecorder(filepath.Join(dir, "run"))
	if err != nil {
		t.Fatal(err)
	}
	runner := e2e.NewRunner(&fakeDriver{}, recorder)
	target := filepath.Join(dir, "workspace", "note.txt")

	write, err := e2e.Do(context.Background(), runner, FixtureWriteOp{Path: target, Content: "external edit"})
	if err != nil {
		t.Fatal(err)
	}
	if write.Atomic || write.Bytes != len("external edit") {
		t.Fatalf("write result = %+v", write)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "external edit" {
		t.Fatalf("target = %q, %v", data, err)
	}

	replaced, err := e2e.Do(context.Background(), runner, FixtureAtomicReplaceOp{Path: target, Content: "atomic revision"})
	if err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(target)
	if err != nil || string(data) != "atomic revision" {
		t.Fatalf("replaced target = %q, %v", data, err)
	}
	if !replaced.Atomic || replaced.SHA256 == write.SHA256 {
		t.Fatalf("replace result = %+v", replaced)
	}
	if err := recorder.Finish(nil); err != nil {
		t.Fatal(err)
	}
	events := readEvents(t, filepath.Join(dir, "run"))
	params := events[1]["params"].(map[string]any)
	if _, exists := params["content"]; exists {
		t.Fatalf("trace params include fixture content: %v", params)
	}
	report, err := os.ReadFile(filepath.Join(dir, "run", "report.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(report), "fixture.write") {
		t.Fatalf("report lacks fixture operation")
	}
}
