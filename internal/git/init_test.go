package git

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestInitCreatesRepository(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Init(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	s, err := Sync(context.Background(), dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if s.Root == "" {
		t.Fatal("Sync found no repository after Init")
	}
	if len(s.Changes) != 1 || s.Changes[0].Path != "a.txt" {
		t.Fatalf("changes = %+v", s.Changes)
	}
}
